# 3x-ui 3.4.x 与 3.12.x 只读同步

连接器用 Bearer 令牌发送两种 GET 请求。它先从 `/panel/api/server/status` 的
`obj.panelVersion` 读取版本（可带 `v` 前缀），再从 `/panel/api/inbounds/list`
读取入站。其他版本返回 409 `PANEL_UNSUPPORTED`。连接器不跟随重定向。

| 行为 | 3.4.x | 3.12.x |
| --- | --- | --- |
| 登记令牌 | 单一、无范围的完整管理令牌 | 使用 `node-sync` 范围令牌，可与运维令牌分开 |
| 错误令牌 | 面板返回 404 | 面板返回 401 |
| `Panel.token_full_access` | `true` | `false` |
| 入站字段 | `settings`、`streamSettings` 为对象 | 同样支持对象，另有流量重置、`disableFlow` 等字段 |

两个版本都从 `settings.clients` 读取 email、UUID 或密码、启用状态、到期时间与配额，
从 `clientStats` 读取已用流量。同步不依赖 3.12.x 新增的字段。版本未知时
`token_full_access` 为 `false`。

面板拒绝令牌或秘密路径不正确时，登记、修改和同步均报 `PANEL_REJECTED`。
两个版本的 404 都按此处理。3.12.x 的 `monitor` 范围可读取版本，读取入站时
返回 403，也报 `PANEL_REJECTED`。网页、无法解析的 JSON 或缺失接口字段的响应报
`PANEL_BAD_RESPONSE`。

**3.4.x 的令牌泄露后可被用于完整管理面板。** 平台只读，但持有令牌的人可以修改或删除面板数据。
请妥善保管令牌，建议升级到 3.12.x 并使用独立的 `node-sync` 令牌。
该范围仍允许部分写操作，平台通过连接器只发 GET 保证只读。[M0 能力矩阵 §3.4](../../../../docs/m0/capability-matrix.md)
