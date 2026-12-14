# API 接口契约

> 状态：**已确认（2026-12-01，产品经理按建议确认）**。本文件定义接口范围、通用约定和关键数据结构。机器可读的契约（OpenAPI 3.1、JSON Schema、proto）放在 `packages/contracts/`，按里程碑在批准前提交并冻结；实现与本文件不一致时以冻结的契约为准。

## 1. 通用约定

| 项 | 约定 |
|---|---|
| 命名空间 | `/client/v1`（终端用户）、`/admin/v1`（管理员） |
| 传输 | 仅 HTTPS；JSON；UTF-8 |
| 鉴权 | 客户端：`Authorization: Bearer <访问令牌>`。后台：会话 Cookie + `X-CSRF-Token` |
| ID | UUID 字符串 |
| 时间 | RFC 3339，UTC |
| 分页 | `?page_size=`（默认 20，最大 100）`&cursor=`；响应 `{"items":[…],"next_cursor":"…"}` |
| 筛选排序 | `?status=…&q=…&sort=-created_at` |
| 幂等 | 有副作用的 `POST` 支持 `Idempotency-Key` 请求头 |
| 并发控制 | 可编辑资源返回 `version`，更新时携带；不一致返回 409 |
| 请求追踪 | 响应头 `X-Request-Id`，错误界面显示该 ID |
| 限流 | 超限返回 429 与 `Retry-After` |

### 1.1 错误格式

```json
{
  "error": {
    "code": "IP_ALREADY_ALLOCATED",
    "message": "该 IP 已被占用",
    "request_id": "…",
    "details": { "ip_id": "…" }
  }
}
```

`code` 为稳定的机器可读枚举，客户端与后台据此映射本地化文案；`message` 仅用于调试。

| HTTP | 典型 code |
|---|---|
| 400 | `VALIDATION_FAILED` |
| 401 | `UNAUTHENTICATED`、`TOKEN_EXPIRED`、`SESSION_REVOKED`、`INVALID_CREDENTIALS`、`TOTP_REQUIRED`、`TOTP_INVALID` |
| 403 | `PERMISSION_DENIED`、`ACCOUNT_DISABLED`、`SERVICE_EXPIRED`、`DEVICE_LIMIT_REACHED`、`DEVICE_DISABLED`、`PASSWORD_CHANGE_REQUIRED`、`REAUTH_REQUIRED` |
| 404 | `NOT_FOUND`（含访问他人资源） |
| 409 | `VERSION_CONFLICT`、`IP_ALREADY_ALLOCATED`、`IP_NOT_AVAILABLE`、`INVALID_STATE_TRANSITION`、`RESOURCE_IN_USE`、`LAST_SUPER_ADMIN`、`SELF_PROTECTED`（M3i：管理员不能停用自己、去掉自己的超级管理员角色或重置自己的凭据） |
| 422 | `IMPORT_PARSE_FAILED`、`CONFIG_INVALID` |
| 429 | `RATE_LIMITED` |
| 503 | `PANEL_UNREACHABLE`、`PANEL_VERSION_UNSUPPORTED` |

## 2. 客户端 API `/client/v1`

所有接口的属主从令牌推导；路径和参数中没有 `user_id`。

> **机器可读契约**：`packages/contracts/openapi/client-v1.yaml`（M3a 起为准）。与下表相比，M3a 按 `docs/plan/M3-plan.md` 第 3 节的决定做了以下调整：
> - 去掉 `GET /devices`、`DELETE /devices/{id}`（设备管理在 M4）、`POST /traffic`、`GET /releases/latest`（M5）；SSE 去掉 `notice`。
> - 新增 `GET /signing-keys`（公开），用于改了服务端地址时显示配置签名公钥的指纹供用户确认。
> - 配置包的签名针对传输中的 `payload` 字节本身，客户端验签后解析同一份字节，无需规范化；`control_plane` 的字段为 `api_hosts` 与 `probe_host`；去掉 `protection`（M4）。

| 方法与路径 | 说明 |
|---|---|
| `POST /auth/login` | 登录并注册设备。入：`login`、`password`、`device{install_id, public_key, name, os, arch, client_version}`、`remember`。出：访问令牌、刷新令牌、用户摘要 |
| `POST /auth/refresh/challenge` | 取刷新挑战值 |
| `POST /auth/refresh` | 入：刷新令牌、对挑战值的设备签名。出：新令牌对 |
| `POST /auth/logout` | 撤销当前会话 |
| `POST /auth/password` | 修改密码 |
| `GET /me` | 用户信息、账号状态、有效期、设备上限与已用数、流量配额与用量 |
| `GET /devices`、`DELETE /devices/{id}` | 查看、解绑自己的设备 |
| `GET /config` | 取签名配置包。支持 `If-None-Match`；未变化返回 304（不延长租约） |
| `POST /config/ack` | 上报配置应用结果：`version`、`status`、`measured_egress_ip`、`error` |
| `GET /events` | SSE 事件流，支持 `Last-Event-ID` |
| `POST /heartbeat` | 在线心跳：连接状态、当前分配 ID、客户端版本 |
| `POST /traffic` | 客户端侧流量上报（仅展示用途） |
| `GET /releases/latest?os=&arch=&channel=&current=` | 检查更新（客户端与内核） |
| `GET /probe/config` | 取检测服务地址：出口探测、DNS 检测域、STUN |

### 2.1 配置包

`GET /config` 的响应：

```json
{
  "payload": "<base64url，下方 JSON 的规范化字节>",
  "signature": "<base64url，Ed25519>",
  "kid": "cfg-2026-01"
}
```

`payload` 解码后：

```json
{
  "schema": 1,
  "user_id": "…", "device_id": "…",
  "version": 42,
  "issued_at": "…", "lease_expires_at": "…",
  "account": { "status": "active", "expires_at": "…", "device_limit": 3 },
  "allocations": [{
    "allocation_id": "…", "is_default": true, "exclusive": true, "expires_at": "…",
    "label": "US-West-01",
    "ip": { "address": "203.0.113.10", "version": 4, "country": "US", "region": "CA",
            "city": "…", "asn": 64500, "isp": "…", "type": "residential" },
    "node": { "id": "…", "name": "…", "assurance": "managed",
              "protocol": "vless", "server": "…", "port": 443,
              "transport": { "…": "按协议的白名单字段" },
              "credential": { "…": "按协议的白名单字段" } }
  }],
  "policy": {
    "mode": "rule",
    "dns": { "…": "…" },
    "rules": [ { "type": "DOMAIN-SUFFIX", "value": "…", "target": "PROXY" } ],
    "ipv6": false,
    "protection": { "strict_available": true, "strict_default": false },
    "reconnect": { "max_attempts": 5, "backoff_seconds": [1, 2, 5, 10, 30] },
    "diagnostics": { "critical": ["egress", "dns", "ipv6", "direct", "webrtc"], "ttl_seconds": 600 }
  },
  "control_plane": { "hosts": ["api.example.com"], "probe_host": "probe.example.com" },
  "sync": { "poll_seconds": 300 }
}
```

客户端规则：

1. 用内置公钥按 `kid` 验签；`user_id`、`device_id` 必须与本机会话一致。
2. `version` 不得低于本机已应用的版本（防回滚）。
3. `lease_expires_at` 之后不得使用该配置建立连接。
4. 只按白名单字段生成 Mihomo 配置；未知字段忽略；出现无法识别的 `schema` 时拒绝。
5. 配置包中不存在命令、脚本、可执行路径或外部下载地址类字段。

### 2.2 SSE 事件

事件只携带"发生了什么"，不含凭据；客户端收到后调用相应接口拉取。

| event | data | 客户端动作 |
|---|---|---|
| `config.changed` | `{version, reason}` | 拉取 `/config` |
| `allocation.revoked` | `{allocation_id, reason}` | 立即停止使用该分配，再拉取配置 |
| `account.disabled` | `{reason}` | 断开、清除授权、显示原因 |
| `account.expired` | `{expired_at}` | 同上 |
| `session.revoked` | `{reason}` | 回到登录页 |
| `notice` | `{id, level, title_key, params}` | 写入通知中心 |
| `ping` | — | 保活 |

SSE 断开不代表授权失效；客户端按 `poll_seconds` 定期拉取兜底。

## 3. 后台 API `/admin/v1`

每个接口在 OpenAPI 中用扩展字段 `x-permission` 声明所需权限（如 `ip:write`），测试据此自动生成"角色 × 接口"矩阵。

| 分组 | 接口 | 权限 |
|---|---|---|
| 认证 | `POST /auth/login`、`/auth/totp`、`/auth/logout`、`/auth/password`、`/auth/reauth`；`POST /auth/totp/setup`、`/auth/totp/confirm`；`GET/DELETE /auth/sessions` | 登录即可 |
| 控制台 | `GET /dashboard/summary`、`/dashboard/traffic`、`/dashboard/expiring` | `dashboard:read` |
| 用户 | `GET/POST /users`；`GET/PATCH /users/{id}`；`POST /users/{id}/enable`、`/disable`、`/reset-password`、`/force-logout`；`GET /users/{id}/devices`、`/allocations`、`/traffic`、`/audit` | `user:read` / `user:write` |
| 用户组（P1） | `GET/POST /groups`；`GET/PATCH/DELETE /groups/{id}`；`PUT /groups/{id}/members`；`POST /users/batch` | `user:write` |
| 设备 | `GET /devices`；`POST /devices/{id}/disable`、`/enable`、`/unbind`、`/revoke-sessions` | `device:read` / `device:write` |
| IP 资源 | `GET/POST /ips`；`GET/PATCH/DELETE /ips/{id}`；`POST /ips/import`（`?dry_run=true` 预检）；`POST /ips/{id}/check`、`/status`；`GET /ips/{id}/checks`、`/history` | `ip:read` / `ip:write` |
| 分配 | `GET/POST /allocations`；`POST /allocations/auto`（按地区自动选取）；`POST /allocations/{id}/revoke`、`/replace`、`/set-default`；`PATCH /allocations/{id}`；`POST /allocations/batch`、`/batch-revoke`（P1） | `allocation:read` / `allocation:write` |
| 节点 | `GET/POST /nodes`；`GET/PATCH/DELETE /nodes/{id}`；`POST /nodes/import/links`、`/import/mihomo`（P1）（均支持 `dry_run`）；`POST /nodes/{id}/probe`、`/enable`、`/disable`；`POST /nodes/{id}/reveal-secret` | `node:read` / `node:write` / `node:reveal`（需重新验证，写审计） |
| 服务器 | `GET/POST /servers`；`GET/PATCH/DELETE /servers/{id}`；`PUT /servers/{id}/panel`（登记或更换 3x-ui 面板地址与令牌，需重新验证）；`POST /servers/{id}/panel/test`；`POST /servers/{id}/sync`（立即同步入站）；`GET /servers/{id}/status`；`GET /servers/{id}/mismatches`（分配状态与上游状态不一致的项） | `server:read` / `server:write` |
| 策略 | `GET/POST /policies`；`GET/PATCH/DELETE /policies/{id}`；`PUT /policies/{id}/bindings`；`POST /policies/validate` | `policy:read` / `policy:write` |
| 模板（P1） | `GET/POST /templates`；`GET /templates/{id}/versions`；`POST /templates/{id}/versions`、`/rollback` | `policy:write` |
| 监控 | `GET /online`；`GET /traffic?group_by=user|ip|node&granularity=day|month` | `monitor:read` |
| 告警 | `GET /alerts`；`POST /alerts/{id}/ack`、`/resolve` | `alert:read` / `alert:write` |
| 版本（P1） | `GET/POST /releases`；`PATCH /releases/{id}`；`POST /releases/{id}/publish`、`/withdraw`；`POST /releases/{id}/artifacts` | `release:read` / `release:write`（发布需重新验证） |
| 审计 | `GET /audit-logs`；`GET /audit-logs/export`；`GET /login-logs` | `audit:read` / `audit:export` |
| 管理员 | `GET/POST /admins`；`PATCH /admins/{id}`；`PUT /admins/{id}/roles`；`POST /admins/{id}/reset-totp`、`/disable`；`GET /roles` | `admin:manage` |
| 系统 | `GET/PATCH /settings` | `system:read` / `system:write` |

关键行为：

- `POST /allocations`：并发冲突返回 409 `IP_ALREADY_ALLOCATED`；请求中指定要绑定的凭据（已同步且状态正常，或手动添加的）。
- `POST /allocations/{id}/revoke`：必须带 `reason`；返回 `revoking`（待上游禁用）以及需要运维在 3x-ui 中禁用的客户端标识；手动添加的凭据另需 `POST /allocations/{id}/confirm-upstream-disabled`（写审计）才转为 `revoked`。
- `POST /allocations/{id}/replace`：入参为新 IP 或地区条件；返回替换流程的状态，可轮询。
- 列表与详情中的凭据字段一律返回掩码；明文只能通过 `reveal-secret` 获取。
- 导出接口对以 `=`、`+`、`-`、`@` 开头的单元格转义，防止表格公式注入。
- `GET /audit-logs?object_or_request_id=`：返回对象 ID 或请求 ID 等于该 UUID 的记录（M3l，D-020）。服务端先把输入转成小写带连字符的规范形式再做等值比较（库中的对象 ID、请求 ID 一律是这种形式），所以输入大小写不影响结果。可与其他筛选组合；同时带 `resource_id=A` 时语义为 `resource_id=A AND (resource_id=X OR request_id=X)`；没有对象 ID 的记录只能按请求 ID 命中。空值、前后带空格或不是 UUID 时返回 400 `VALIDATION_FAILED`。导出接口只按 `from`、`to`、`action` 筛选，忽略该参数。列表的 `next_cursor` 只在筛选条件不变时有效。

## 4. 与 3x-ui 的对接（外部契约，只读）

本平台不定义这部分接口，而是调用 3x-ui v3.12.x 的 HTTP API，且**只调用读取类接口**。

- `packages/contracts/xui/` 保存锁定版本的接口定义与本平台使用的子集。按只读同步的决定，M2 开始时把子集收敛为读取类接口（服务器状态、入站列表、客户端信息、流量、在线），移除 M0 验证阶段用过的写接口。
- 认证：`Authorization: Bearer <面板令牌>`。响应为 `{success, msg, obj}` 封装；入站的 `settings`、`streamSettings`、`sniffing` 是 JSON 字符串，需要二次解析。
- 连接器对本平台其他模块暴露的内部接口：`Health`、`SyncInbounds`、`SyncClients`、`ReadTraffic`、`ReadOnline`。没有任何写操作。
- 契约测试对真实的 3x-ui 容器（锁定镜像摘要）运行，并断言连接器没有发出写请求。

后台另有凭据相关接口：`GET /credentials`（同步与手动的凭据及其上游状态）、`POST /credentials`（手动添加）、`POST /credentials/import/links`、`PATCH/DELETE /credentials/{id}`（仅手动凭据）、`POST /credentials/{id}/reveal-secret`。

## 5. 本机接口

- **helper IPC**（M4；1.0.0-m4b 见 `packages/contracts/helper/`）：JSON Schema 定义的固定操作集——`Status`、`StartCore`、`StopCore`、`RestoreNetwork`、`ApplyPolicy`，以及 TUN 模式下代替内核控制接口的 `Select`、`Delay`、`Traffic`、`Connections`、`CloseConnections`、`Logs`（M4b 修订：用户身份的程序不直接访问 root 运行的内核）。参数中没有路径、命令、URL 或防火墙表达式。
- **`port` 接口**：`apps/desktop/port` 中的 Go 接口与数据结构，是 UI 与业务核心之间的进程内契约。主要接口：`Session`、`Sync`、`Connection`、`Allocations`、`Diagnostics`、`Apps`、`Protection`、`Logs`、`Settings`、`Updater`。每个接口提供状态快照与变更订阅，UI 不直接访问数据库、内核或网络。

## 6. 契约测试

- OpenAPI 通过 lint；从 OpenAPI 生成 Go 服务端类型与 TypeScript 客户端类型，生成物入库，CI 校验"重新生成后无差异"。
- 对真实运行的 API 逐接口校验响应是否符合 schema。
- 配置包与 SSE 事件用 JSON Schema 校验；服务端生成的每个样例都必须能被客户端的解析器接受。
- 新增接口未声明 `x-permission` 或未登记到越权测试矩阵时，测试失败。

## 修订记录

- 2026-12-02，`admin-v1.yaml` 1.0.1-m1：把 M1 期间确认的解释写入契约，并改正 `Policy` 模型的写法；不新增、不删除接口。逐条内容见 `docs/plan/M1b-plan.md` 第 4 节。
- 2026-12-03，`admin-v1.yaml` 1.1.0-m2：新增面板（3x-ui 只读同步）一组接口与相关字段、权限、错误码。逐条内容见 `docs/plan/M2-plan.md` 第 7 节。
- 2026-12-04，`client-v1.yaml` 1.0.0-m3a：客户端接口的首个机器可读契约，含配置包与 SSE 事件的模式。与第 2 节的差异见该节开头。
