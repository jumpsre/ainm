# 3x-ui 3.12.x 只读同步

登记与同步使用 `node-sync` 范围。连接器先用 `GET /panel/api/server/status` 的
`obj.panelVersion` 检查面板版本，再用 `GET /panel/api/inbounds/list` 读取入站。
列表内的 `settings.clients` 提供 email、UUID 或密码、启用状态、到期时间与配额，
`clientStats` 提供已用流量。两个请求均使用 Bearer 令牌；同步不调用单客户端详情接口。
`monitor` 能读版本，但读入站列表返回 403。`node-sync` 本身还授权部分写操作，
因此仍需妥善保护令牌。平台连接器只发送 GET，不跟随重定向。

真实容器检查位于 `tests/backend/xui_test.go`，覆盖受限令牌和经过记录代理的同步。

锁定版本的控制器将 `/list` 路由到完整入站列表，`/list/slim` 才裁剪客户端字段。
状态接口的版本字段见仓库内的 [3.12.0 OpenAPI](../../../../packages/contracts/xui/openapi-v3.12.0.json)；
受限范围的既有授权实测见 [M0 能力矩阵 §3.4](../../../../docs/m0/capability-matrix.md)。
[上游 3.12.0 入站控制器](https://github.com/MHSanaei/3x-ui/blob/v3.12.0/internal/web/controller/inbound.go)
