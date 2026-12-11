# M3l 计划：审计按请求 ID 搜索、部署变体入库、未签名安装说明

> 状态：已确认（产品经理 2026-12-11 答复"批准，按计划执行 M3l"，D-020；同时授权本地测试、推送 CI 与 CI 通过后部署 API 和 admin-dist。3.3 节点切换与修改 v0.1.1 Release 说明另行授权）。
> 依据：产品经理 2026-12-11 答复："2、好，按照你的建议执行""3、被系统拦截就让用户手动去设置里面点击信任""5、建议增加按照ID搜索的功能"；M3k 计划第 3 节 B（搜索框占位"对象 ID 或请求 ID"，当时接口不支持）。

## 1. 范围

| 部分 | 内容 | 负责 | 写入路径 |
|---|---|---|---|
| A | 审计日志按请求 ID 搜索：契约、后端、后台界面 | 契约与界面 Claude，后端 Codex | `packages/contracts`、`docs/contracts`（批准前提交）；`services/api`、`tests/backend`；`apps/admin-web`、`tests/e2e/web` |
| B | 把节点上"宿主机 nginx 在前、Caddy 只听本机回环"的部署方式收进仓库，修正部署说明 | Codex | `deploy` |
| C | 客户端暂不做代码签名，写用户安装说明（被系统拦截时手动信任） | Claude | `docs/user`、`docs/m3l` |

不改客户端代码，不新增依赖。

## 2. A：审计日志按请求 ID 搜索

### 2.1 现状

- 每个 API 请求都有请求 ID：UUIDv7，写在响应头 `X-Request-ID` 和错误响应的 `request_id` 字段里。
- 审计记录保存产生它的请求 ID，后台界面的错误提示和审计详情里都显示请求 ID。
- 同步、到期处理这类后台任务也生成 UUIDv7 的请求 ID。
- 生产库现有 30 条审计记录，请求 ID 全是小写 UUID。
- `GET /audit-logs` 现在只能按对象 ID（`resource_id`）精确筛选，不能按请求 ID 筛选。

### 2.2 契约（`packages/contracts/openapi/admin-v1.yaml`，批准前提交）

`GET /audit-logs` 新增查询参数 `object_or_request_id`：

- 类型为 UUID，返回对象 ID **或**请求 ID 等于该值的记录。
- 不是合法 UUID 时返回 400 `VALIDATION_FAILED`。
- 可以和其他筛选同时用（AND），包括 `resource_id`。
- 大小写不敏感，按规范形式比较。

`resource_id` 保持不变，旧调用方不受影响。

**为什么用一个参数：** 设计稿画的是一个"对象 ID 或请求 ID"搜索框。管理员手里拿到的往往只是一串 ID，分不清是哪一种。两种 ID 都是随机 UUID，不会互相撞上。

导出接口（`/audit-logs/export`）这次不加这个参数，契约写明导出忽略它；界面带 ID 搜索时提示导出不按 ID 筛选。

### 2.3 后端（Codex）

- `reporting` 包解析 `object_or_request_id`，生成 `(resource_id = $n OR request_id = $n)`。
- 新迁移 `0011`：为 `audit_logs.resource_id` 和 `audit_logs.request_id` 各建一个索引，并写对应的 down 迁移。
  - 审计表只增不改，生产库数据量很小，建索引不会锁表很久。
  - 迁移前会自动做加密全量备份。
- 比较的列上不包任何函数（`lower()` 等会让索引失效）；索引用普通 `CREATE INDEX`。
- 后端测试：
  - 按请求 ID 命中；
  - 按对象 ID 命中；
  - 和 `result`、时间筛选组合；
  - 大写输入也能命中；
  - 非法值、空值、前后带空格返回 400；
  - 同时带 `resource_id` 且两值不同时取交集；
  - 分页游标照常工作；
  - 迁移 up、down、再 up。

### 2.4 后台界面（Claude）

- **审计日志搜索框**：占位改为"对象 ID 或请求 ID"（桌面和手机面板都改），发送新参数。
  - 非法 ID 仍然不发请求，并提示格式不对。
  - 手机面板里，这个提示在输入时就显示，不用等点"查看结果"（顺带修掉 M3k 遗留的 P3）。
- **审计详情抽屉**：请求 ID 一行加"查看这个请求的全部记录"按钮，点了就用这个请求 ID 搜索。
  - 一次操作可能留下多条审计记录，例如一次同步改了好几个对象。
- 生效筛选标签显示为"对象 ID 或请求 ID：xxxxxxxx"。
- 中英文文案、单元测试和端到端测试都补上：
  - 桌面：粘贴请求 ID，只出现对应的记录；
  - 详情抽屉：按钮能跳到对应结果。
- 截图补：桌面按请求 ID 搜索的结果、手机面板。

### 2.5 不做

- 登录日志表没有请求 ID 列，不加。
- 错误提示里的请求 ID 也不做成可点击的链接，因为失败的请求大多不写审计。

## 3. B：部署变体收进仓库（Codex）

### 3.1 现状

节点 37.60.238.178 上有三份文件只在节点上：

- `compose.override.yaml`：Caddy 只监听 `127.0.0.1:18480`，换用另一份 Caddyfile；
- `Caddyfile.nginx`：不签证书，只信任 edge 网关 `172.28.71.1` 传来的客户端地址；
- 宿主机 nginx 站点配置：TLS、Cloudflare 真实 IP、客户端事件流不缓冲。

另外，部署说明里的 `docker compose run --rm api admin create-superadmin` 在这套编排上会失败，因为新容器和固定 IP 冲突。实际用的是 `docker compose exec`。

### 3.2 要做的

- **`deploy/compose/compose.nginx.yaml`**：nginx 变体的覆盖文件。
  - 回环端口可以配置，`CADDY_LOOPBACK_PORT` 默认 18480。
  - 挂载 `Caddyfile.nginx`。
  - 用 `COMPOSE_FILE=compose.yaml:compose.nginx.yaml` 启用。
- **`deploy/compose/Caddyfile.nginx`**：同节点版本。
  - 可信网关从 `EDGE_GATEWAY` 读取，默认 `172.28.71.1`，与 `EDGE_SUBNET` 对应。
  - 安全头、路由和直连版 `Caddyfile` 一致。
- **`deploy/nginx/ainm.conf.example`**：三个站点的 nginx 模板。
  - 域名用占位符。
  - 证书路径写成示例。
  - Cloudflare 真实 IP 是可选段，并注明 IP 段来源。
  - 客户端 API 不缓冲、长超时。
- **`deploy/compose/README.md`**：
  - 增加"放在宿主机 nginx 后面"一节；
  - `create-superadmin` 改成 `docker compose exec -T api /bin/sh /app-entry.sh admin create-superadmin`；
  - 写明初始密码登录、改密后删除；
  - 增加"原地升级"一节，就是 M3i 起实际用的步骤：
    - 先给镜像打 `pre-*` 标签、导出数据库、备份 `admin-dist`；
    - admin-dist 用 `rsync --delete` 原地替换，因为它是目录绑定挂载，改名会让 Caddy 继续读旧目录；
    - 用 `up -d --no-deps` 只重建 api 和 probe；
    - 写明回滚方法。
- **检查脚本 `deploy/compose/check-config.sh`**：
  - 用示例环境变量对直连版和 nginx 版各跑一次 `docker compose config --quiet`；
  - 确认 nginx 版 Caddy 只绑定 `127.0.0.1`；
  - 不拉镜像，不启动容器。

### 3.3 节点切换（需要你单独授权，可以不做）

把节点改成直接用仓库里的文件：`.env` 加 `COMPOSE_FILE`，原来的 `compose.override.yaml` 和 `Caddyfile.nginx` 改名留作备份。

- 切换前后对比 `docker compose config` 的输出，只允许来源路径不同。
- 只重建 caddy 容器，中断约几秒。
- nginx 站点配置不动。

不切换也可以：节点照旧运行，仓库从此有一份与之等价的、可复用的版本。

## 4. C：客户端不签名，用户手动信任

- 记录决定 D-020：暂不购买 Apple Developer ID 和 Windows 代码签名证书。用户被系统拦截时，按说明手动信任。同时更新 `docs/OPEN-QUESTIONS.md` 的 Q6。
- 新增 `docs/user/install.md`（中文）：
  - **macOS**：第一次打开被拦截时，到"系统设置 → 隐私与安全性"，点"仍要打开"，再输入密码确认。macOS 15 起右键"打开"已经不能绕过拦截，只能走系统设置。
  - **Windows**：SmartScreen 提示时，点"更多信息 → 仍要运行"。
  - **Linux**：deb 或 tar.gz 加 `install.sh`，不涉及签名拦截。
  - **安全提醒**：只从 GitHub Release 页面下载；可以用 `SHA256SUMS` 核对文件；来源不明的安装包不要信任。
- 下次发布时，Release 说明加一段"安装时被系统拦截怎么办"，链接到这份说明。

改已经发布的 v0.1.1 Release 说明属于对外发布，需要你另外点头。

**未验证：** 我们没有 Mac 和 Windows 测试机，无法实测这些截图和点击路径，说明按苹果和微软的官方文档写。客户端里的提权助手（helper）第一次安装时，可能还会额外请求管理员密码，这一点同样没有实机验证。

## 5. 任务与检查

| 任务 | 负责 | 依赖 | 写入路径 | 检查 |
|---|---|---|---|---|
| M3l-BE | Codex | — | `services/api`、`tests/backend` | `go vet`、`go test`（api 与 backend，真实 PostgreSQL） |
| M3l-DP | Codex | — | `deploy` | `bash deploy/compose/check-config.sh` |
| M3l-FE | Claude | M3l-BE | `apps/admin-web`、`tests/e2e/web` | `npm ci`、typecheck、lint、test、build；`python3 tests/e2e/run.py` |
| M3l-RP | Claude | M3l-FE、M3l-DP | `docs/user`、`docs/m3l` | 说明与报告非空；有 `after-*` 截图 |

契约变更在批准前先做一次独立审核再冻结。

## 6. 验收

1. 后端测试覆盖 2.3 列出的情况。
2. 后台：
   - 桌面和手机搜索框都能用请求 ID 或对象 ID 找到记录；
   - 详情抽屉的按钮能跳到同一请求的记录；
   - 手机面板里 ID 格式错误时立即提示；
   - 既有断言全部保留；
   - axe 通过。
3. 部署：
   - `check-config.sh` 通过；
   - nginx 版渲染出的配置与节点现行配置等价（只有路径不同）；
   - README 的命令可以照着执行。
4. 安装说明覆盖 macOS、Windows、Linux 三个平台，并写明来源核对。
5. GitHub CI 六个目标全部通过。

## 7. 上线（批准本计划时一并授权；3.3 节点切换另行授权）

1. 节点先备份：数据库导出、`api`/`probe` 镜像打 `pre-m3l` 标签、备份 `src/services/api` 和 `admin-dist`。
2. 更新 API 源码，重建 api 和 probe。迁移 0011 自动执行，执行前会自动备份。
3. 替换 admin-dist。
4. 从测试机经 Cloudflare 验证：
   - `/healthz` 正常；
   - 未登录访问 `/admin/v1/audit-logs?object_or_request_id=bad` 返回 401；
   - 页面加载的是新版本。
5. 登录后的实际搜索请你在后台验证，生产上没有测试管理员。

## 8. 不在本次范围

- 购买证书、签名、公证。
- GPL 审查。
- 桌面审计筛选栏在 Safari、Firefox 上可能折成两行（M3k 遗留 P3）：没有这两种浏览器的验证环境，暂不处理。
