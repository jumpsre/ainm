# 总体架构

> 状态：**已确认（2026-12-01，产品经理按建议确认）**。技术事实来自 2026-12-01 的调研与 M0 实测（`docs/m0/capability-matrix.md`）（MyGo v0.10.0、Mihomo v1.19.34、3x-ui v3.12.0 官方文档与仓库）；标"需实测"的结论要在 M0 验证。

## 1. 系统全景

```
┌──────────── 用户设备 ────────────┐        ┌────────── 运营方管理服务器 ────────┐
│ 桌面客户端 (MyGo Native UI, 非特权) │ HTTPS  │ 反向代理 (Caddy, TLS)              │
│  ├ UI / 视图模型                   │◄──────►│  ├ /client/v1  客户端 API          │
│  ├ clientcore (同步/状态机/诊断)   │  SSE   │  ├ /admin/v1   后台 API            │
│  └ Mihomo 子进程 (系统代理模式)    │        │  └ 管理后台静态站点                │
│                                    │        │ API 服务 (Go + Gin, 模块化单体)    │
│ 特权系统服务 helper (P1, M4)       │        │  └ xui 连接器                      │
│  └ TUN 模式下拉起 Mihomo、管理     │        │ PostgreSQL                         │
│    防火墙规则                      │        └────────────────┬───────────────────┘
└───────────────┬────────────────────┘          HTTPS + 令牌   │ API 主动访问面板
                │ 代理流量 (VLESS/Trojan/…)                    ▼
                │                               ┌──────── 代理服务器 (N 台) ───────┐
                └──────────────────────────────►│ 3x-ui 面板 ──管理──► Xray-core    │
                                                │ 出口 IP: X1, X2, …                │
                                                └────────────────────────────────────┘
```

三条相互独立的通道：

| 通道 | 路径 | 说明 |
|---|---|---|
| 管理面 | 客户端 → API（HTTPS，始终直连） | 登录、同步、通知。不经过代理，严格模式下放行 |
| 数据面 | 客户端 Mihomo → 代理服务器 → 出口 IP | 用户流量。API 服务不经手 |
| 节点控制面 | API 服务 → 各代理服务器的 3x-ui 面板（HTTPS + 令牌，只读） | 同步入站与客户端信息、读取流量与在线状态。面板端口只对管理服务器开放 |

出口 IP 探测必须走数据面，管理 API 必须走管理面，两者使用**不同主机名**（如 `api.` 与 `probe.`），避免分流规则互相干扰。

## 2. 技术选型

| 部分 | 选型 | 说明 |
|---|---|---|
| 桌面 UI | MyGo Native UI（MIT），锁定 v0.10.x | GPU 自绘、即时模式。已确认具备托盘、通知、开机自启、单实例、凭据存储、自动更新、无头 UI 测试、六目标打包。风险：框架仅发布约两个月，0.x 版本迭代快，需锁版本并在 M0 验证 |
| 网络引擎 | Mihomo（GPL-3.0），未修改的官方二进制，独立进程 | 见 `04-mihomo-integration.md` |
| 客户端存储 | SQLite（纯 Go 驱动 `modernc.org/sqlite`，保持免 cgo 交叉编译）；令牌放系统凭据库（MyGo `Secrets`） | |
| 管理后台 | React + TypeScript + Vite + Tailwind + shadcn/ui + TanStack Query + Zustand + ECharts | 与需求建议一致 |
| API 服务 | Go + Gin + PostgreSQL，模块化单体，OpenAPI 契约先行 | 与需求建议一致 |
| Redis | **首版不引入** | 单实例下会话在 PostgreSQL、限流在进程内、通知扇出用 `LISTEN/NOTIFY`。保留接口，多实例时再引入 |
| 代理服务端 | **3x-ui**（GPL-3.0，内含 Xray-core），锁定 v3.12.x；本平台通过其 HTTP 接口对接 | 产品经理决定。客户端由运维在 3x-ui 中创建，本平台只读同步。详见 `05-proxy-node-management.md` |
| 实时通知 | 客户端用 SSE | SSE 只推"有变更"信号，内容走带鉴权的拉取 |
| 部署 | Docker Compose + Caddy 自动 HTTPS | 见 `docs/plan/15-deployment.md` |

## 3. 代码仓库结构（Monorepo）

Go 模块边界即所有权边界；每个模块有自己的 `go.mod`，由该模块的所有者维护。根目录 `go.work` 把它们串起来。

```
apps/
  desktop/            Claude   MyGo 客户端：main.go、internal/ui、internal/viewmodel、internal/app
    port/             Claude   UI 与业务核心之间的 Go 接口与数据结构（批准前冻结）
  admin-web/          Claude   管理后台
  helper/             Codex    特权系统服务（M4）
services/
  api/                Codex    API 服务（含数据库迁移）
                               （不再有 node-agent 模块；3x-ui 连接器在 services/api 内）
packages/
  contracts/          Claude   OpenAPI、JSON Schema（配置包、SSE 事件、helper IPC）、3x-ui 接口的锁定子集与样例，及生成代码
  design-tokens/      Claude   设计令牌单一来源，生成 Go 常量与 CSS 变量
  clientcore/         Codex    客户端业务核心：会话、同步、连接状态机、平台适配；实现 port 接口
  mihomo/             Codex    内核进程管理、配置生成、控制接口客户端
  diagnostics/        Codex    网络检测
deploy/               Codex    Compose、Caddy、备份脚本
tests/
  e2e/                Claude   跨系统端到端与验收脚本（列入 locked_checks）
  backend/            Codex    后端集成测试
docs/、.github/、go.work        Claude
```

要点：

- **契约由 Claude 主导并在每个里程碑批准前提交**，任务执行中不得改动。契约共四类：REST（OpenAPI）、配置包结构、SSE 事件、helper IPC；另有进程内的 `port` 接口，以及对 3x-ui 接口的锁定子集（外部契约，用于连接器的契约测试）。
- `apps/desktop` 只做界面与装配，不含业务逻辑；业务逻辑全部在 Codex 的 `packages/clientcore` 等模块，通过 `port` 接口被 UI 调用。
- 现有 `.devkit/ownership.json` 是模板内容，批准前按上表重写。
- 检查命令按模块写（`go -C services/api test ./...`），根目录的 `go test ./...` 覆盖不到各模块。

## 4. 客户端内部结构

```
UI 视图 (即时模式, 每帧由状态渲染)
   │ 只读视图模型
视图模型 (apps/desktop/internal/viewmodel)
   │ port 接口
clientcore ── session    登录、令牌、设备密钥
           ── sync       拉取/验签/租约/SSE
           ── connection 连接状态机（8 状态）
           ── mihomo     子进程、配置、控制接口
           ── diagnostics 检测与汇总
           ── platform   系统代理、凭据库、自启、应用探测
           ── store      SQLite
```

- 耗时操作在后台 goroutine 执行，结果通过 `win.Update` 回到主线程刷新界面。
- Mock 数据只存在于带 `mock` 构建标签的独立包，发布构建的依赖图中不得出现（CI 检查）。

## 5. 服务端内部结构（模块化单体）

| 模块 | 职责 |
|---|---|
| auth | 密码、令牌、会话、TOTP、限流 |
| rbac | 角色、权限判定中间件 |
| users / devices | 用户、用户组、设备、设备上限 |
| ippool / allocation | IP 资源、状态机、分配与回收、更换流程 |
| nodes / servers | 节点配置、导入解析、服务器资产 |
| xui | 3x-ui 连接器（只读）：面板登记、入站与客户端同步、流量与在线采集、状态核对与告警 |
| configgen | 按用户授权资源 + 策略生成配置包并签名 |
| policy | 策略与模板 |
| notify | SSE 扇出 |
| traffic / alerts | 流量聚合、配额、告警 |
| release | 版本与更新元数据 |
| audit | 只追加审计日志 |
| probe | 节点连通性与出口 IP 探测（隔离执行，禁止访问内网段） |

API 分两个命名空间，使用不同的令牌受众：`/client/v1`（终端用户）、`/admin/v1`（管理员）。客户端接口**不接受** `user_id` 参数，属主一律从令牌推导，数据访问层强制按属主过滤。

## 6. 关键架构决策（已确认，同步记录在 `.ai/DECISIONS.md`）

| 编号 | 决策 | 备选 | 理由 |
|---|---|---|---|
| ADR-01 | Mihomo 以未修改的独立二进制运行，不作为 Go 库链接 | 库嵌入 | GPL-3.0：链接会使客户端整体受 GPL 约束；独立进程也隔离了崩溃。分发时附许可证与源码获取方式。需法务复核 |
| ADR-02 | 特权操作集中在一个最小化系统服务（helper）中，TUN 模式下由它拉起内核 | 每次操作弹提权；Linux setcap | 内核与配置放在 root 属主目录并校验哈希；helper 只接受白名单操作并校验调用方身份。**不签名时（M4a 补充，D-024）：**<br>• Linux 按 `SO_PEERCRED` 只服务安装时登记的用户，Windows 按命名管道 ACL 与 SID（M4d）；<br>• helper 只运行 root 属主目录里、哈希与安装记录一致的自身与内核；<br>• 只接受结构化的节点与策略，用白名单生成器生成内核配置，拒绝指向本机与内网的节点；<br>• TUN 只接管登记用户的流量（`include-uid`），不开本机监听端口；<br>• 用户程序不直接访问内核，只经 helper 的固定操作（`packages/contracts/helper/README.md`）；内核随发起连接的桌面程序退出而停止。<br>残余风险：同一用户下的恶意程序可以调用这些操作，把该用户自己的流量与 DNS 导向它指定的节点（与它改系统代理相当，但覆盖不读系统代理的程序）；tar.gz 安装时，同一用户的恶意程序可能在管理员授权前替换随包的 helper（deb 安装没有此问题） |
| ADR-03 | 代理服务端使用 3x-ui，本平台对它**只读同步**：同步入站与客户端信息供分配，不在 3x-ui 中创建、修改或删除；同步有问题时支持手动添加；回收时由运维在 3x-ui 中手动禁用，本平台核对并告警 | 自研 Node Agent（原建议）；由本平台经 3x-ui 接口自动创建与撤销客户端（曾确认，后改） | 产品经理决定。实现最简单，本平台不持有改动代理服务器的能力；代价是回收的可靠性与时效依赖运维操作 |
| ADR-04 | 3x-ui 同步节点签发 VLESS、Trojan、VMess、Shadowsocks 凭据；SOCKS5、HTTP 只作为低保障节点 | — | 3x-ui 的 SOCKS / HTTP 入站没有每用户客户端，无法按用户计量和撤销 |
| ADR-05 | 契约先行：OpenAPI + JSON Schema，生成的类型入库，CI 校验无漂移 | 代码优先 | 契约在批准时被哈希冻结，Claude 与 Codex 才能并行 |
| ADR-06 | 配置包为结构化数据并用 Ed25519 签名，绑定用户、设备、版本、过期时间；客户端按白名单生成 Mihomo 配置 | 直接下发 YAML | 杜绝下发任意命令、外部 provider URL；支持离线租约与防回滚 |
| ADR-07 | 首版不引入 Redis | 引入 | 降低运维面；单实例足够 |
| ADR-08 | 客户端通知用 SSE，只发变更信号 | WebSocket | 单向通知足够，重连简单，信号本身不含敏感内容 |
| ADR-09 | 更新包与内核清单的签名私钥独立于 API 服务，不放在线上服务器 | 后台直接签名 | 后台或 API 被攻陷时不能推送恶意更新 |
| ADR-10 | 桌面端 SQLite 用纯 Go 驱动 | cgo 驱动 | 保持 MyGo 的免 cgo 交叉编译 |

## 7. 需在 M0 实测确认的技术点

1. MyGo 在六个目标上的构建、安装、启动自检；Linux 各桌面环境的托盘表现；Windows ARM64 Runner 可用性。
2. Mihomo 控制通道在三平台的权限收紧方式（UDS 与命名管道不校验 secret）。
3. （M0 已实测，见 `docs/m0/capability-matrix.md`）3x-ui 删除客户端后存量连接的行为；启停专属入站不能断开存量连接；各令牌范围的权限。
4. Mihomo 被强杀后，系统代理与（后续）TUN 规则的残留情况。
5. MyGo 按用户安装的 NSIS 安装器如何与"安装系统服务"配合（M4 前给出方案）。
