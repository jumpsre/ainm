# 单机部署

在本目录执行命令。准备域名的 DNS 与 80、443 端口，分别设置管理域名 ADMIN_DOMAIN、客户端 API 域名 CLIENT_API_DOMAIN、出口探测域名 PROBE_DOMAIN，以及管理后台静态构建目录的绝对路径 ADMIN_DIST。默认 edge 子网为 172.28.71.0/24，Caddy 固定为 .2，API 固定为 .3，probe 固定为 .4。若与现有网络重叠，同时设置 EDGE_SUBNET、CADDY_IP、API_IP 和 PROBE_IP。API 仅信任 CADDY_IP 转发的来源地址。构建与运行所用基础镜像的版本和多架构摘要均已固定。

## 放在宿主机 nginx 后面

由宿主机 nginx 监听 80、443 并终止 TLS。在本目录的 `.env` 中加入以下配置，其余域名、静态目录和密钥目录沿用直连版。覆盖文件的 `!override` 端口语法需要 Docker Compose 2.24.4 或更高版本。

```dotenv
COMPOSE_FILE=compose.yaml:compose.nginx.yaml
CADDY_LOOPBACK_PORT=18480
EDGE_GATEWAY=172.28.71.1
```

Caddy 只发布 `127.0.0.1:18480`，通过 HTTP 按 Host 分发三个站点。它只信任来自 `EDGE_GATEWAY` 的客户端地址。自定义 `EDGE_SUBNET` 时，将 `EDGE_GATEWAY` 设为该 Docker 网络实际使用的宿主机网关地址。

将 [nginx 站点模板](../nginx/ainm.conf.example) 另存为宿主机 nginx 的 `http` 配置所包含的文件（如 `/etc/nginx/conf.d/ainm.conf`），替换三个域名和对应的证书、私钥路径。若更改回环端口，同步修改模板中的 `upstream ainm_caddy`。使用 Cloudflare 的站点可按模板中的官方地址更新可信网段并启用真实 IP 配置。nginx 向 Caddy 发送单个 `$remote_addr`，客户端 API 关闭响应缓冲以支持事件流。

执行 `bash check-config.sh` 可用临时示例配置离线检查两种编排。按下节启动服务，运行 `nginx -t` 检查宿主机配置，成功后用 `nginx -s reload` 加载。

## 初始化

设 SECRETS_DIR 为仓库外尚未存在的目录的绝对路径，父目录由部署账户控制。在宿主机执行：

```bash
sh init.sh
docker compose config --quiet
docker compose up -d --build
docker compose ps -a
docker compose exec -T api /bin/sh /app-entry.sh admin create-superadmin
```

init.sh 需要 OpenSSL。它创建归部署账户所有的 0700 目录及四个随机密钥文件，目录已存在时拒绝继续。文件逐个以只读方式挂载。为兼容 Compose 的本地文件挂载，文件使用 0444，宿主机依靠父目录的 0700 限制其他账户读取。保持目录私有，仅将每个文件挂给使用它的服务。

| 文件 | 容器内读取者 |
|---|---|
| db_owner_password | PostgreSQL 初始化 UID 70、迁移与备份 UID 65532 |
| db_api_password | PostgreSQL 初始化 UID 70、API UID 65532 |
| master_key | API UID 65532 |
| backup_key | 迁移与备份 UID 65532 |

master_key 和 backup_key 另存离线副本。首次初始化后更换数据库口令须同步更新对应数据库角色。迁移使用所有者账号，API 使用受限账号。在私密终端从运行中的 API 容器创建超级管理员，以免新容器争用 API 的固定 IP。命令输出一次性初始密码，用默认用户名 `admin` 通过 HTTPS 登录，修改密码并登记双因素后，删除初始密码的临时副本并清除剪贴板。通过管理域名的 /healthz 检查运行状态。

## 备份与恢复演练

migrate 每次执行迁移前都先将当前数据库加密全量备份到 backups 卷，备份失败时停止迁移。backup 启动时做一次全量备份，此后每 24 小时备份，成功后清理满 30 天的每日归档。每次成功写入迁移前归档后，按修改时间保留最近的 `PRE_MIGRATION_KEEP` 份（默认 7，可设为正整数），自动删除更早的迁移前归档。

用 docker compose cp 将归档复制到宿主机，定期同步到异地。也可使用宿主机 Bash、Docker 和 GnuPG 独立备份当前运行的数据库：

```bash
pg=$(docker compose ps -q postgres)
export BACKUP_KEY_FILE="$SECRETS_DIR/backup_key"
bash backup.sh "$pg" "${ANM_DB_NAME:-anm}" "/secure/backups/anm-$(date -u +%Y%m%dT%H%M%SZ).dump.gpg"
```

在测试实例创建空库，跨集群时先初始化 anm_app、anm_service 角色。TMPDIR 应指向有足够空间的受保护卷。脚本先解密并校验归档，再在单个事务中恢复，退出时删除临时文件。

```bash
docker exec "$pg" createdb -U postgres -T template0 anm_drill
bash restore.sh "$pg" anm_drill /secure/backups/selected.dump.gpg
docker exec "$pg" psql -U postgres -d anm_drill -c 'TABLE schema_migrations'
```

比对备份时点的各表行数、管理员角色、设置与凭据密文。

## 原地升级与回滚

在维护窗口从本目录使用 Bash 操作。将 `SECRETS_DIR`、`ADMIN_DIST`、`ADMIN_DOMAIN` 和 `ANM_DB_NAME` 导出为与当前部署相同的值（默认数据库为 `anm`）。准备新版的 `services/api` 和已构建的后台静态目录，分别将它们的绝对路径导出为 `NEW_API_SRC`、`NEW_ADMIN_DIST`。这两个源目录应位于部署目录之外。以下各步使用同一个 shell。

先为当前 API、probe 和迁移镜像保留标签，记录 Compose 使用的镜像名，并保存构建源码和静态文件。示例使用部署账户私有的备份目录。

```bash
set -eu -o pipefail
umask 077
stamp=$(date -u +%Y%m%dT%H%M%SZ)
save="/secure/backups/pre-$stamp"
mkdir -p /secure/backups
mkdir "$save"
for service in api probe migrate; do
  container=$(docker compose ps -a -q "$service")
  docker inspect -f '{{.Config.Image}}' "$container" > "$save/$service.image"
  docker image tag "$(docker inspect -f '{{.Image}}' "$container")" "ainm-$service:pre-$stamp"
done
rsync -a ../../services/api/ "$save/api-src/"
rsync -a "${ADMIN_DIST:?}/" "$save/admin-dist/"
```

将入口切到维护状态。停止 API，让后台任务和外部写入都停下来，再导出加密数据库备份。确认备份命令成功后，更新源码、构建镜像并执行迁移。`up --no-deps` 会跳过依赖，所以要先单独运行新版 `migrate`，它还会在迁移前自动备份一次。

```bash
docker compose stop api
pg=$(docker compose ps -q postgres)
export BACKUP_KEY_FILE="${SECRETS_DIR:?}/backup_key"
bash backup.sh "$pg" "${ANM_DB_NAME:-anm}" "$save/database.dump.gpg"
rsync -a --delete "${NEW_API_SRC:?}/" ../../services/api/
docker compose build migrate api probe
docker compose up --no-deps --force-recreate --exit-code-from migrate migrate
docker compose up -d --no-deps api probe
rsync -a --delete "${NEW_ADMIN_DIST:?}/" "${ADMIN_DIST:?}/"
docker compose ps api probe
curl -fsS "https://${ADMIN_DOMAIN:?}/healthz"
```

`ADMIN_DIST` 是 Caddy 只读绑定挂载的目录。重命名旧目录、再将新目录移到同一路径，会让运行中的 Caddy 继续读取旧目录。`rsync -a --delete` 在原目录内更新文件，同时清除旧版本的静态资源。等待 API 健康，确认管理端首页加载新版资源、探测域名能回显客户端地址后再开放流量。

**回滚。** 保持维护状态。下面的命令将数据库恢复到升级前的快照，切换后看不到该快照之后的写入。如果已经开放过写流量，先保存当前库并核对需要保留的数据。恢复使用同一组数据库角色和原来的 `master_key`。若重新打开了 shell，先恢复上面的变量，特别是本次升级的 `stamp` 和 `save`。

```bash
docker compose stop api backup
for service in api probe migrate; do
  docker image tag "ainm-$service:pre-$stamp" "$(cat "$save/$service.image")"
done
rsync -a --delete "$save/api-src/" ../../services/api/
rsync -a --delete "$save/admin-dist/" "${ADMIN_DIST:?}/"
pg=$(docker compose ps -q postgres)
export BACKUP_KEY_FILE="${SECRETS_DIR:?}/backup_key"
restored="anm_rollback_$stamp"
docker exec "$pg" createdb -U postgres -T template0 "$restored"
bash restore.sh "$pg" "$restored" "$save/database.dump.gpg"
export ANM_DB_NAME="$restored"
docker compose up -d --no-deps --no-build --force-recreate api probe backup
docker compose ps api probe backup
curl -fsS "https://${ADMIN_DOMAIN:?}/healthz"
```

将本目录 `.env` 中的 `ANM_DB_NAME` 更新为上述 `$restored` 的实际值，使以后启动的 API、迁移与备份都指向恢复库。确认后台可登录、静态资源为旧版且探测正常后恢复流量。原数据库保留供核对。
