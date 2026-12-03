# M1 实现约定

> 状态：**已确认**（随 M1 计划）。这些是让两个实现方不必互相猜测的工程约定。

## 1. 后端（`services/api`）

### 依赖

M0 的连接器只用标准库。M1 引入下列依赖，版本固定，已预先下载到开发机的 Go 模块缓存：

| 模块 | 版本 | 用途 |
|---|---|---|
| `github.com/gin-gonic/gin` | v1.12.0 | HTTP 路由 |
| `github.com/jackc/pgx/v5` | v5.13.0 | PostgreSQL 驱动与连接池 |
| `golang.org/x/crypto` | v0.59.0 | Argon2id、ChaCha20-Poly1305 |
| `github.com/pquerna/otp` | v1.5.0 | TOTP |
| `github.com/google/uuid` | v1.6.0 | UUID v7 |

不引入 ORM、迁移框架、日志框架或其他依赖；需要新增依赖时停下来报告。Codex 的沙箱没有网络：解析依赖时使用 `GOFLAGS=-mod=mod GOPROXY=off`，从本机模块缓存读取。

### 布局

```
services/api/
  cmd/anm-api/          入口：serve、migrate up|down、admin create-superadmin
  internal/
    config/             环境变量配置
    db/                 连接池、事务辅助、迁移执行
    db/migrations/      NNNN_name.up.sql / NNNN_name.down.sql，随二进制嵌入
    httpx/              错误格式、请求 ID、分页游标、JSON 严格解码
    auth/ rbac/ admins/ users/ devices/ ippool/ nodes/ credentials/
    allocation/ policy/ audit/ dashboard/ settings/ jobs/ secret/
    xui/                M0 的连接器原型，M1 不改动
```

### 配置（环境变量）

| 变量 | 说明 |
|---|---|
| `ANM_DATABASE_URL` | PostgreSQL 连接串 |
| `ANM_LISTEN` | 监听地址，默认 `127.0.0.1:8080` |
| `ANM_MASTER_KEY_FILE` | 数据加密主密钥文件（32 字节，Base64） |
| `ANM_COOKIE_SECURE` | 默认 `true`；仅本机测试可设为 `false` |
| `ANM_TRUSTED_PROXIES` | 反向代理地址，用于取真实来源 IP；默认不信任任何转发头 |

### 约定

- 路由前缀 `/admin/v1`；`/healthz` 在根路径也可访问。
- 每个接口的权限以契约中的 `x-permission` 为准；角色与权限的对应以契约的 `x-permissions` 为准，代码中的权限表必须与之一致（端到端测试会核对）。
- 请求体严格解码：未知字段返回 400 `VALIDATION_FAILED`。
- 可编辑资源使用 `version` 乐观锁，不一致返回 409 `VERSION_CONFLICT`。
- 带 `Idempotency-Key` 的请求：相同键与相同请求体返回首次结果；相同键不同请求体返回 409。
- 分页为游标式，游标对调用方不透明。
- 机密：密码与恢复码只存哈希；凭据与 TOTP 密钥用主密钥信封加密，密文绑定所在行的 ID；任何日志、审计、错误信息不得包含明文。
- 审计：改写类操作在同一事务内写审计；`before` / `after` 经字段白名单脱敏。
- 时间一律 UTC；ID 为 UUID v7。
- 会话：`anm_admin_session` 与 `anm_admin_preauth` 两个 Cookie，`HttpOnly`、`SameSite=Strict`；空闲 30 分钟、绝对 12 小时；重新验证有效 5 分钟。
- 限流在进程内实现，按账号与来源 IP 两个维度渐进延迟，不锁定账号。

### 测试

- 单元测试与包内集成测试放在 `services/api`；需要数据库的测试启动真实 PostgreSQL 容器，镜像固定为 `postgres@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73`（17-alpine），端口只绑定 `127.0.0.1`，结束后清理。
- Docker 不可用时测试失败而不是跳过。Codex 沙箱内无法访问 Docker，这些测试由 DevKit 在沙箱外执行。
- 并发分配、权限、机密扫描等跨模块测试放在 `tests/backend`。
- 不使用 Mock 数据库。

## 2. 前端（`apps/admin-web`）

- React 19、TypeScript、Vite、Tailwind CSS、TanStack Query、Zustand、React Router；组件按 shadcn/ui 的方式放在仓库内。M1 没有图表，不引入 ECharts。
- 版本由 `package-lock.json` 固定。
- 接口类型由 `packages/contracts/openapi/admin-v1.yaml` 生成并入库，测试校验无漂移。
- 颜色与尺寸来自 `packages/design-tokens/css/tokens.css`。
- 文案全部走国际化资源，中英文各一份，测试校验键一致。
- 开发时的 Mock 数据只在开发模式加载；生产构建产物中不得出现 Mock 标记（测试校验）。
- 脚本：`npm run typecheck`、`npm run lint`、`npm run test`、`npm run build`。

## 3. 端到端（`tests/e2e`）

`python3 tests/e2e/run.py` 负责：启动 PostgreSQL 容器 → 构建并启动真实 API → 创建超级管理员 → 运行契约一致性与权限矩阵测试 → 构建前端并由 API 之外的静态服务提供 → 运行 Playwright（Chromium）→ 清理。任一步失败即非零退出。

## 实现后的修订记录

- M1 实现时，IP 资源、节点、凭据三组接口合并在 `services/api/internal/inventory` 一个包内，而不是上文布局中的 `ippool/`、`nodes/`、`credentials/` 三个包。
- 测试直接依赖 `github.com/goccy/go-yaml`（读取契约文件），它原本已作为间接依赖存在。
- `proxy_credentials` 增加了软删除列 `deleted_at`（迁移 0004），用于在凭据被删除后保留分配历史；分配逻辑排除已软删除的凭据。
- 运行前端与端到端工具需要的 Node.js：22.22.2 及以上的 22.x、24.15 及以上的 24.x，或 26 及以上（以两个锁文件声明的范围为准）。
