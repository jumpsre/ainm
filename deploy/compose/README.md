# 单机部署

在本目录执行命令。准备域名的 DNS 与 80、443 端口，分别设置管理域名 ADMIN_DOMAIN、客户端 API 域名 CLIENT_API_DOMAIN、出口探测域名 PROBE_DOMAIN，以及管理后台静态构建目录的绝对路径 ADMIN_DIST。默认 edge 子网为 172.28.71.0/24，Caddy 固定为 .2，API 固定为 .3。若与现有网络重叠，同时设置 EDGE_SUBNET、CADDY_IP、API_IP；API 仅信任 CADDY_IP 转发的来源地址。构建与运行所用基础镜像的版本和多架构摘要均已固定。

## 初始化

设 SECRETS_DIR 为仓库外尚未存在的目录的绝对路径，父目录由部署账户控制。在宿主机执行：

```bash
sh init.sh
docker compose config --quiet
docker compose up -d --build
docker compose ps -a
docker compose run --rm api admin create-superadmin
```

init.sh 需要 OpenSSL。它创建归部署账户所有的 0700 目录及四个随机密钥文件，目录已存在时拒绝继续。文件逐个以只读方式挂载。为兼容 Compose 的本地文件挂载，文件使用 0444，宿主机依靠父目录的 0700 限制其他账户读取。保持目录私有，仅将每个文件挂给使用它的服务。

| 文件 | 容器内读取者 |
|---|---|
| db_owner_password | PostgreSQL 初始化 UID 70、迁移与备份 UID 65532 |
| db_api_password | PostgreSQL 初始化 UID 70、API UID 65532 |
| master_key | API UID 65532 |
| backup_key | 迁移与备份 UID 65532 |

master_key 和 backup_key 另存离线副本。首次初始化后更换数据库口令须同步更新对应数据库角色。迁移使用所有者账号，API 使用受限账号。首次在私密终端读取超级管理员初始密码，通过 HTTPS 登录、改密并登记双因素。通过管理域名的 /healthz 检查运行状态。

## 备份、升级与恢复

migrate 每次执行迁移前都先将当前数据库加密全量备份到 backups 卷，备份失败时停止迁移。backup 启动时做一次全量备份，此后每 24 小时备份，成功后清理满 30 天的每日归档。每次成功写入迁移前归档后，按修改时间保留最近的 `PRE_MIGRATION_KEEP` 份（默认 7，可设为正整数），自动删除更早的迁移前归档。升级时运行 docker compose up -d --build --force-recreate；留存已验证的旧版镜像与静态文件。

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

比对备份时点的各表行数、管理员角色、设置与凭据密文。回滚时停止对外写入，使用兼容版本的镜像及静态文件、对应的 master_key，在 Compose 环境文件中设置 ANM_DB_NAME=anm_drill，再执行 docker compose up -d --force-recreate。迁移、定时备份及 API 都会连接该恢复库。通过 /healthz 和后台登录验证后恢复流量。
