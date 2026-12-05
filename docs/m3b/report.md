# M3b 交付报告：客户端核心（无界面）

> 撰写时间：2026-12-05。
>
> **范围**：M3 第二阶段，计划见 `docs/plan/M3b-plan.md`（产品经理 2026-12-05 批准）。
> - 冻结接口：`apps/desktop/port`。
> - 测试平台：`tests/e2e/client`（`stack.py`、`seed.mjs`、`stackfix`）。
> - 服务端与客户端接口契约 `client-v1.yaml` 不变。
>
> **任务与集成提交**：
>
> | 任务 | 负责 | 尝试 | 集成提交 |
> |---|---|---|---|
> | M3b-MH 内核管理与配置生成 | Codex | 2 | `1e06162` |
> | M3b-DG 诊断 | Codex | 1 | `ae80e69` |
> | M3b-CC1 存储、会话、信任、同步 | Codex | 3 | `5d69a1c`（`4b09015` 上重新验证通过） |
> | M3b-CC2 连接状态机与装配 | Codex | 4 | `4b09015` |
> | M3b-E2E 全链路与 CI | Claude | 2 | `020963f` |
>
> **证据**：
> - 结论来自真实运行的测试输出与代码。
> - DevKit 的检查日志在 `.devkit/runtime/features/M3b/<任务>/round-0/` 下（不入库）。
> - 客户端测试全部经 `stack.py` 在测试机 `global-proxy@192.168.0.108` 上运行。每次运行都先暂停、后恢复测试机上的 Clash Verge 与 GNOME 代理，并有读回记录：暂停时 `tun=false proxy='none' rules=0`，恢复后 `tun=true proxy='manual' rules=4`。
> - 本机只编译、`go vet` 与运行服务端栈。
> - 最终验收与 DevKit CI 在撰写时尚未运行，见第 2 节第 9、10 条。

## 1. 结论

计划第 7 节的 10 条验收条件中：
- **第 1、3–8 条成立**，依据为各任务候选在测试机上的真实检查与独立审核。
- **第 2 条（内核）在 Linux 上成立**；该条要求默认测试在六个 Runner 上通过，macOS、Windows 与 Linux arm64 由交付 CI 验证。
- **第 9 条（回归）部分成立**：`tests/backend` 全部（含协议矩阵 16 项）在 M3b-MH 的检查中于本机通过；其余回归在最终验收中运行。
- **第 10 条（六目标 CI）撰写时尚未运行。**

**交付物**：

- **冻结接口 `apps/desktop/port`**：
  - 核心的全部操作（`Core`）与界面渲染所需的只读状态（`Snapshot`），只依赖 Go 标准库。
  - 8 个连接状态及其全部转换、服务端错误码的处理方式、配置被拒的回报方式。
  - 只读状态中的信任、离线、诊断总评等。
- **`packages/mihomo`**：
  - **三平台控制通道**：Unix socket 位于 0700 私有目录；Windows 用命名管道，限定当前用户；不监听 TCP。
  - **内核校验**：六个目标的内核归档 SHA-256 与上游发布的摘要逐一核对一致。每次启动和自动重启前都校验可执行文件。
  - **白名单配置生成器**：
    - 六种协议、三种传输、TLS 与 REALITY（含 `X25519MLKEM768`）；
    - 管理接口直连置顶、局域网直连、探测主机走代理；
    - global 模式下显式的 GLOBAL 组，不会经 DIRECT 出网；
    - 含 GEOIP 的策略直接拒绝。
  - **生命周期**：热更新失败回滚；重启预算按时间窗口；流量、连接、日志、延迟与 DNS 控制接口。
- **`packages/diagnostics`**：
  - 出口：经内核访问探测服务，与期望一致才通过。
  - DNS：fake-ip。
  - IPv6。
  - 未预期直连：按内核报告的命中规则判断。
  - 总评与有效期（注入时钟）；WebRTC 与时区为"即将提供"。
- **`packages/clientcore`**（`clientcore.New` 实现 `port.Core`）：
  - **存储与机密**：SQLite 与迁移；设备密钥与刷新令牌存凭据库；配置缓存加密，没有凭据库时不写缓存。
  - **会话与刷新**：带设备签名挑战的刷新轮换。
  - **服务端信任**：内置地址直接受信；改地址需确认指纹；之后密钥变化即拒绝。
  - **配置包**：验签；拒绝篡改、未固定的 kid、他人的配置、回滚与未知 schema，并保留旧配置、回报 `/config/ack`。
  - **离线租约**：时钟回拨不延长。
  - **同步**：事件流为主，Last-Event-ID 续传；事件流静默超时后重连或转轮询；租约将尽时主动续租。
  - **连接**：8 状态连接状态机；健康检查要求远端应答；重连不切换出口。
  - **服务端变化的响应**：回收后立即停止使用；禁用、到期、吊销后停止内核并删除令牌、缓存与配置文件。
  - **崩溃恢复**：`system_changes`，异常退出后下次启动结束遗留内核并删除遗留配置文件。
- **测试平台 `tests/e2e/client`**（批准前在测试机上验证并冻结）：
  - **服务端栈**：本机 Docker 中的真实服务端栈。
  - **出口主机**：2N 个 3x-ui 出口主机，每台有独立的真实出口地址。
  - **探测服务**：在 Caddy 之后，用本次运行的 CA 提供 TLS；测试进程只经 `SSL_CERT_FILE` 信任它。
  - **隧道**：SSH 反向隧道。
  - **Clash Verge**：自动暂停与恢复。
  - **运行约束**：每次运行不超过 28 分钟；本机与测试机都加锁防并行；遗留进程视为失败。
- **全链路测试 `tests/e2e/client/chain`** 与 CI：新模块在六个目标上运行默认测试（含真实内核）；CI 单元测试断言发布依赖中没有测试专用的包。

## 2. 逐条对照 M3b 验收条件

| # | 验收条件（摘要） | 结果 | 依据 |
|---|---|---|---|
| 1 | 接口：`clientcore.New` 实现 `port.Core`，全部操作有测试；`port` 只依赖标准库；发布依赖中没有 Mock 或测试专用包 | 成立 | CC2 `TestLifecycle`、`TestOptions` 及各连接测试；`ci/test_ci.py` 的 `ReleaseDependencies`：`go list -deps`（不含测试）断言 clientcore、diagnostics、mihomo 不引用 `tests/...`、`testing` 与 mock 包，port 只依赖标准库。 |
| 2 | 内核：六目标哈希固定并校验；控制通道不监听 TCP、目录 0700；白名单生成与 `-t`；热更新回滚、强杀重启按时间窗口、停止无残留 | 成立（Linux amd64）；macOS、Windows、Linux arm64 待 CI | MH `TestArchive`、`TestPrivateController`（读取 `/proc` 的监听套接字）、`TestGeneration`、`TestSupervision`、`TestGlobalInitialSelection`、`TestRollbackAfterApply`、`TestStackControl`。六个摘要已与 `gh api repos/MetaCubeX/mihomo/releases/tags/v1.19.34` 的资产摘要逐一核对。 |
| 3 | 配置包：篡改、未固定 kid、他人 user/device、较低版本、未知 schema 被拒；旧配置继续且不断线，回报 `/config/ack` | 成立 | CC1 `TestTrustBundleAndOfflineCache`：测试内的真实反向代理构造六种情形，断言错误码、旧配置不变、ack 的状态、代码与版本。CC2 `TestStackSwitchRejectRevoke`：连接中被拒时同一进程、同一文件、出口照常。E2E `TestMisbehavingServer`：篡改与重放旧配置被拒，内核端口不变，出口照常。 |
| 4 | 离线租约：不可达时按租约继续，到期后停止；时钟回拨不延长；无凭据库不写缓存 | 成立 | CC1：离线、到期、回拨与无凭据库的用例。CC2 `TestOfflineUnreadableProbeAndExpiry`。E2E `TestMisbehavingServer`：离线后仍连接，推进核心时钟越过租约后进入 `config_invalid`（`lease_expired`）、端口关闭、再连接被拒。 |
| 5 | 同步与事件：`config.changed` 拉取、续传、关闭事件后不重连、轮询退路；回收后停止且不切换；禁用、到期、吊销后停止并清除 | 成立 | CC1 `TestSynchronization/{events,poll}`：断开期间的事件在重连后补发并触发拉取。CC1 `TestSilentStreamAndSlowResponse`：服务端慢时 `State()` 不阻塞；事件流静默后转重连或轮询。CC2 `TestStackTerminalSessions/{disabled,expired,revoked}`。E2E `TestChain`：回收后旧端口拒绝连接、选中项清空。 |
| 6 | 连接与诊断：8 状态的每个转换；重连不切换；出口一致为"安全"，不一致指明出口项；未预期直连可识别 | 成立 | CC2 `TestDisconnectDuringEachStep`（四步）、`TestConnectionFailures`（六种问题）、`TestConnectCancellationAndHealthMonitor`（节点关闭后经两次失败进入重连）、`TestDisconnectAndCloseFromConnected`。DG `TestStackEgress`、`TestKernelDNSAndIPv6`、`TestKernelDirect/{management,LAN,policy,direct}`。E2E：分配 a 为 `safe`，decoy 为 `danger` 且出口项为 fail。 |
| 7 | 全链路：测试机无界面全链路；不改系统代理；Clash Verge 恢复且有读回 | 成立 | E2E `TestChain` 在测试机上通过，只经 `port.Core`：<br>1. 以占位内置地址启动，改为真实服务端，待确认的指纹等于公开的密钥，确认前登录被拒；<br>2. 首次改密，同步；<br>3. 连接后出口一致、诊断为 safe；<br>4. 切换后出口改变；<br>5. decoy 被标出；<br>6. 回收后停止使用；<br>7. 禁用后进入整页状态。<br>每次 `stack.py` 运行都有暂停与恢复的读回记录。 |
| 8 | 机密：哨兵扫描日志、SQLite 与测试输出；配置文件 0600，断开或退出后删除 | 成立 | CC1 与 CC2 的哨兵扫描：数据库文件、存储的日志、崩溃子进程的输出，覆盖密码、令牌、设备私钥、节点凭据。CC2 `TestDisconnectAndCloseFromConnected`：0600；断开后、退出后文件删除、端口拒绝连接。 |
| 9 | 回归：此前各里程碑的验收测试仍通过 | **部分** | `tests/backend` 全部测试（含协议矩阵：3x-ui 3.4.2 与 3.12.0 各 8 项）在 M3b-MH 两次检查中于本机通过。服务端、后台控制台与端到端验收在最终验收（`devctl finish`）中运行，撰写时尚未运行。 |
| 10 | CI：六目标全部成功，产物核对通过 | **未验证** | 撰写时尚未推送。新模块的内核测试首次在 macOS、Windows 与 Linux arm64 的原生 Runner 上运行。 |

## 3. 实现中的决定

产品层面的决定，均在已批准的计划与冻结接口内：

- **当前 IP 被回收**：立即停止使用并进入"配置已失效"，不自动换成其他 IP。
- **新配置被拒**：保留旧配置继续运行，不断线。
- **出口与期望不符**：仍为"已连接"，但标出不符，总评为 danger。M3 没有严格模式。
- **禁用、到期**：进入整页状态，只能登出。
- **吊销**：回到未登录并给出原因。
- **离线**：按租约继续；时钟回拨不延长租约。
- **没有系统凭据库时**：不提供"记住我"，也不写任何机密到磁盘。

M3b 中由主控作出的技术决定：

- **测试拓扑**：每个 3x-ui 容器是一台出口主机，有真实且互不相同的期望出口。探测服务在 Caddy 之后经 TLS 提供，与生产部署相同。
- **测试面板的 Xray 模板**：3x-ui 默认的 Xray 模板阻止一切私有地址。测试平台像运维一样，在面板首次启动前写入模板，只放行探测服务。
- **测试机不访问外网**：暂停 Clash Verge 后测试机不能访问外网，内核归档由测试平台经 `AINM_MIHOMO_CACHE` 提供。
- **"未预期直连"的判定**：按内核报告的命中规则，而不是目的地址。
- **控制接口 `/dns/query`**：在 fake-ip 模式下返回 fake-ip 地址。这是 2026-12-05 在测试机上用锁定版本实测的结论，推翻了一位审核者的猜测。
- **GEOIP 规则**：需要内核下载数据库，M3b 不支持，生成失败。

## 4. 过程

### 冻结前的审查

冻结 `port` 与测试平台之前做了三轮独立审查，记入工作记忆的做法在本阶段执行：
1. **接口审查**：发现 13 个必须修正的问题。例如：
   - 没有写明 `/client/v1` 前缀；
   - 密钥变化后会再次请求确认，与决定 7 矛盾；
   - 若干服务端错误码没有处理方式；
   - "配置已失效"没有出口；
   - 出口不符是否失败未定义。
2. **计划、任务文字与测试平台的交叉核对**：发现 6 个必须修正的问题。例如：
   - 计划与接口在禁用后状态上的矛盾；
   - 内核包的接口要求不足；
   - "未预期直连"在无外网的机器上无法构造；
   - 夹具用户不够。
3. **复审**：又发现 2 个必须修正的问题。
   - 整页状态下的错误码不一致；
   - 热更新后本机端口与选中项可能改变。

批准后，任务执行中没有因契约或计划矛盾而重新批准。M3a 曾为此重新批准六次。

### 各任务

- **M3b-MH**：
  - 第 1 次检查全部通过，但独立审核发现 P1：global 模式在每次启动、重启、热更新后有一段时间内置 GLOBAL 组选中 DIRECT，新连接会直连出网，暴露真实 IP。
  - 第 2 次改为在配置中显式定义只含代理组的 GLOBAL，并增加测试：启动、强杀重启、热更新之后、在任何选择之前都检查。
- **M3b-DG**：第 1 次通过。
- **M3b-CC1**：
  - 第 1 次两项测试失败。
  - 第 2 次检查通过，但主控退回三处问题：
    - 网络请求期间持有锁，服务端慢时界面会被阻塞；
    - 事件流没有存活监测，挂起的连接会让配置变化无声丢失；
    - 续传只断言了请求头。
  - 第 3 次通过。CC2 改动同一包后，在新的集成提交上重新验证通过。
- **M3b-CC2**：
  - **第 1 次**：Codex 以"内核包缺少校验与启动之间的交接点"停止，未改文件。主控核实内核包已导出所需能力，给出具体做法：核心自己完成 `-t` 校验，再启动内核。不需要改计划。
  - **第 2 次**：两项测试失败，Codex 不能在本地运行这些测试，由主控读日志诊断：
    - Mihomo 的本机端口先接受 CONNECT 再拨上游，所以只建立 TCP 不能证明节点可达，健康检查须收到远端应答；
    - 离线刷新失败不应改动连接信息。
  - **第 3 次**：检查通过，但独立审核判定"从已连接状态断开、已连接时退出"这一最常见的操作没有测试。
  - **第 4 次**（最后一次）：只增加这一测试，并把失败的延迟测量明确置 0。通过。
- **M3b-E2E**（主控实施）：
  - **全链路测试的首次运行**：发现两处测试自身的时序假设并改正：
    - 回收事件先到、新配置包随后才到；
    - 禁用时可能由 403 先得知。
  - **第 1 次审核**：指出"更换服务端地址并确认指纹"没有端到端覆盖。第 2 次补上该流程，并断言被拒配置前后内核端口不变。

### DevKit 工具问题

DevKit 的内置审核步骤用 `json.loads` 直接解析审核者的回答。审核者常把 JSON 放在代码围栏中，于是本阶段多次出现 `Expecting value`：
- **处于审核状态的任务**：由独立审核子 Agent 出具报告后手工登记。
- **处于 STALE 状态的任务**（CC1 重新验证）：只能经内置审核步骤完成。

经产品经理批准（2026-12-05），主控在 `devctl.py` 的解析处加了两行：解析前去掉可选的 ```json 围栏。审核门禁不变，仍须 PASS，且没有失败或未验证项。原文件备份在会话临时目录。

## 5. 遗留项

- **P2，用户可见**：账号被禁用时，如果核心先因某个请求得到 403 再收到 `account.disabled` 事件，就不显示管理员填写的原因。冻结接口允许这样，但两次全链路运行都是这种情况，用户通常看不到原因。建议在 M3d 中，403 之后先等待事件流片刻再定原因。
- **P2，CI**：新模块的内核测试与 linux-amd64 的总时长（预算 28 分钟）在交付 CI 中首次验证，见第 6 节。
- **P3，`packages/mihomo`**：
  - 选端口与绑定端口之间存在竞争，失败时等满 8 秒才报错；
  - 校验可执行文件与执行之间按路径分两步；
  - 重启退避期间 `Reload`/`Select` 的错误与停止后相同；
  - 通知回调在持锁时调用；
  - `go.mod` 引用了测试模块（发布依赖不受影响，CI 已断言）。
- **P3，`packages/clientcore`**：
  - 可信时间只在前进满一分钟时落盘：崩溃加时钟回拨时，租约最多可多约一分钟；
  - 多行 `data:` 的事件只保留最后一行（契约目前只有单行）；
  - 内核完整性问题显示在 `validate_config` 步骤而不是 `start_kernel`；
  - 重连期间 `Problem` 保留最初的原因；
  - `SelectAllocation` 的租约判断用时钟而不是可信时间（另有 `Config.Valid` 兜底）。
- **P3，`packages/diagnostics`**：
  - 没有内核时直接调用 `Run` 的结果与接口文字不同（核心不会这样调用）；
  - 规则按逗号拆分；
  - fake-ip 范围写死。
- **P3，测试与 CI**：
  - `ci/README.md` 对各目标所测模块的描述已过时；
  - 全链路测试按顺序比较待确认的密钥；
  - 测试内的篡改函数对格式变化只会报错不清，不会误判通过。

## 6. 未验证项

| 项 | `docs/plan/REVIEW-STANDARD.md` 第 2 节的延后验证类别 | 说明 |
|---|---|---|
| 最终提交上的 DevKit CI（第 10 条），含新客户端模块在 macOS、Windows、Linux arm64 上的运行 | 六目标在 GitHub 原生 Runner 上的构建与运行 | 撰写时尚未推送。其中包括：<br>- Windows 命名管道的访问限制；<br>- macOS socket 路径；<br>- 各平台的内核下载与崩溃恢复。 |
| 系统凭据库（macOS 钥匙串、Windows 凭据管理器、Linux Secret Service） | 不在 M3b 范围（M3d 的 MyGo 凭据库适配） | M3b 只经 `port.SecretStore` 接口测试（内存实现）；真实凭据库在 M3d 的桌面程序中接入并验证。 |
| 真实公网中的出口与 HTTPS 服务端 | 真实公网环境 | 测试中的服务端经 SSH 隧道在测试机的回环地址上提供；探测服务的 TLS 由本次运行的 CA 签发。 |

## 7. 如何复核

- **客户端模块**（需要 SSH 访问测试机与本机 Docker），逐个运行：
  - `python3 tests/e2e/client/stack.py packages/mihomo --stack`
  - `python3 tests/e2e/client/stack.py packages/diagnostics --stack`
  - `python3 tests/e2e/client/stack.py packages/clientcore --stack --users 8`
  - `python3 tests/e2e/client/stack.py tests/e2e/client --stack --users 6`

  每次最后一行应为 `PASSED`，其前有 `PAUSED`、`RESTORED` 的读回记录。
- **CI 单元测试**：`python3 -m unittest discover -s ci -p "test_*.py"`。
- **回归**：`go -C tests/backend test -count=1 -v ./...`、`python3 tests/e2e/run.py` 等，即计划中的全部检查。
- **本机时钟提示**：本机时钟会跳动，偶发失败先查 `journalctl | grep 'Clock change'`。
