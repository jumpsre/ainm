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

连接器只允许调用下列接口。调用其他接口属于契约变更。

| 用途 | 方法与路径 |
|---|---|
| 状态与版本 | `GET /panel/api/server/status`、`GET /panel/api/server/getXrayVersion` |
| 同步入站 | `GET /panel/api/inbounds/list`、`GET /panel/api/inbounds/get/{id}` |
| 入站启停（踢线） | `POST /panel/api/inbounds/setEnable/{id}` |
| 创建客户端 | `POST /panel/api/clients/add` |
| 更新、禁用客户端 | `POST /panel/api/clients/update/{email}` |
| 删除客户端 | `POST /panel/api/clients/del/{email}` |
| 回读客户端 | `GET /panel/api/clients/get/{email}`、`GET /panel/api/clients/list/paged` |
| 流量 | `GET /panel/api/clients/traffic/{email}`、`GET /panel/api/inbounds/trafficSnapshot` |
| 在线状态 | `POST /panel/api/clients/onlines`、`POST /panel/api/clients/lastOnline` |
| 读取 Xray 配置（核对出口绑定） | `GET /panel/api/server/getConfigJson` |
| 本机网卡地址 | `GET /panel/api/server/networkInterfaces` |

M0 验证阶段为搭建测试环境（创建入站、创建令牌、读取设置）可以额外调用 `POST /panel/api/inbounds/add`、`/panel/api/setting/*`；这些只用于测试准备，不进入产品代码。

## 约定

- 响应统一为 `{"success": bool, "msg": string, "obj": any}`。
- 入站的 `settings`、`streamSettings`、`sniffing` 字段是 JSON 编码的字符串，需要二次解析。
- 本平台创建的客户端，`email` 字段使用前缀 `anm-`，后接本平台的内部标识；不使用真实邮箱。
- 所有写操作必须可重复执行，并在写后回读校验。
- 3x-ui 以 GPL-3.0 发布。本项目只通过 HTTP 调用它，不复制、不链接其源码。
