# 3x-ui 外部契约（锁定版本）

本目录保存本平台对接 3x-ui 时依据的接口定义。它是外部系统的契约，不由本项目定义；只在有计划地扩大支持版本时更新。

| 项 | 值 |
|---|---|
| 支持版本 | v3.12.0（v3.12.x） |
| 源码提交 | `0ed4e0355cf1fe94a396d60cb637745a2ded28ec`（github.com/MHSanaei/3x-ui，tag v3.12.0） |
| 接口定义 | `openapi-v3.12.0.json`，取自该 tag 的 `frontend/public/openapi.json`，未改动 |
| 测试镜像 | `ghcr.io/mhsanaei/3x-ui@sha256:5c7afa4188dcc2220b3f8a19993b0a8c8f9ff1804803259d3dad2595bc7c9ed5`（tag v3.12.0，多架构索引） |
| 认证 | `Authorization: Bearer <API 令牌>`；面板运行时也在 `GET /panel/api/openapi.json` 提供同一份定义 |

## 本平台使用的接口子集

平台对 3x-ui **只读**（决策 D-010，M2）：不创建、不修改、不禁用、不删除。连接器（`services/api/internal/xui`）只发送下列 GET 请求，不跟随重定向。调用其他接口属于契约变更。

| 用途 | 方法与路径 |
|---|---|
| 登记时与每次同步前核对版本（`obj.panelVersion`，须为 3.12.x） | `GET /panel/api/server/status` |
| 同步入站与其客户端（`settings.clients`、`clientStats`） | `GET /panel/api/inbounds/list` |

### 令牌范围

两个请求都使用 `Authorization: Bearer <API 令牌>`，令牌范围为 `node-sync`：

- `monitor` 能读版本，但读入站列表返回 403，不够用。
- `node-sync` 足以完成同步，但它本身**也授权部分写操作**；3x-ui 3.12.0 没有只能读取入站的范围。所以"平台只读"由连接器只发 GET 保证，而不是由令牌保证；令牌仍要按机密保护（平台内信封加密，不回显、不写日志）。
- 依据：`services/api/internal/xui/README.md` 与 `tests/backend/xui_test.go`（受限令牌的真实容器检查）。

### 如何证明只读

- 后端测试经记录型代理同步真实 3x-ui，并扫描连接器源码中的写方法调用（`tests/backend/xui_test.go`）。
- 端到端验收（`tests/e2e/run.py`）让平台只通过记录型代理访问面板；全部测试结束后，记录必须非空，并且只有上表两个 GET。

### 测试准备与运维操作

测试中扮演运维的脚本用 `admin` 范围令牌直接调用面板（不经过代理），例如 `POST /panel/api/inbounds/add`、`/panel/api/clients/add`、`/panel/api/clients/update/{email}`、`/panel/api/clients/del/{email}`、`/panel/api/inbounds/setEnable/{id}`。这些只代表运维在 3x-ui 中的操作，不进入产品代码。

## 约定

- 响应统一为 `{"success": bool, "msg": string, "obj": any}`。
- 入站的 `settings`、`streamSettings`、`sniffing` 字段是 JSON 编码的字符串，需要二次解析。
- 平台以"面板 + 入站 ID"标识节点，以"节点 + 客户端 `email`"标识凭据；重复同步不产生变化。
- 3x-ui 以 GPL-3.0 发布。本项目只通过 HTTP 调用它，不复制、不链接其源码。
