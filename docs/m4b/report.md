# M4b 交付报告：helper 契约、Linux helper 与 TUN 模式

> **依据：**
> - 计划：`docs/plan/M4b-plan.md`，产品经理 2026-12-14 批准（"批准 M4b，决定 7 选 A"），后经九次修订（D-025 至 D-033）；
> - 契约：`packages/contracts/helper`（1.0.1-m4b）；决策：`.ai/DECISIONS.md` D-024 至 D-033。
>
> **写作时点：** 本报告初稿写于最终验证与 GitHub CI 之前，M4b7、M4b8 的内容补记于第二次 GitHub CI（run 52539151711）之后，M4b9、M4b10 的内容（第 5 节等）补记于第三次 GitHub CI（run 52584025478，四次尝试）之后、M4b-KRfix 合入（`28bc64c`）之后、M4b10 最终验证与下一次 CI 之前。六个平台同时通过的 CI 是整个 feature 的交付门禁，写作时**还没有过**这样的一次运行；M4b9、M4b10 的修复合入后的 CI 写作时**尚未运行**，结果以 `devctl` 交付记录为准。
>
> **本报告依据的代码：** E2E 部分依据集成后的提交 `34474e7`；M4b7、M4b8 的修复依据 `d7a95ed`（PVfix）与 `1cbc3c0`（RTfix）；M4b9、M4b10 的修复依据 `19a3bc8`（FKweb）、`ee3a86a`（FKcc）与 `28bc64c`（KRfix）。E2E 结果和截图取自独立审核在候选提交 `bd048b3` 上的完整运行 `6e9b03eb38c7`（`PASSED`）；`bd048b3` 集成后即为 `34474e7`，两者的树相同。

## 1. 任务与提交

| 任务 | 负责 | 提交 | feature |
|---|---|---|---|
| M4b-MH 生成器的 TUN 形式 | Codex | `0ac5fcf` | M4b（已废弃，任务结果保留） |
| M4b-HP helper 服务、生命周期、install/uninstall/restore | Codex | `87d2f0f` | M4b2 |
| M4b-CC 客户端核心与诊断 | Codex | `f627d87` | M4b2 |
| M4b-SH 桌面壳 | Claude | `aa472c3` | M4b2 |
| M4b-PK 打包与 CI 特权测试 | Claude | `80f7de3` | M4b2 |
| M4b-UI 界面 | Claude | `612bcb4` | M4b2 |
| M4b-HPfix 停止内核与规则清理 | Codex | `e7cfccb` | M4b4 |
| M4b-UIfix 顶栏不透明 | Claude | `86956a7` | M4b4 |
| M4b-DNSfix 经 systemd-resolved 让解析器进隧道 | Codex | `3ad87c6` | M4b5 |
| M4b-E2E 测试机全链路 `tests/e2e/client/tun.py` | Claude | `34474e7` | M4b5 |
| M4b-RP 本报告 | Claude | `cd065fd` | M4b5 |
| M4b-RP2 报告补记 M4b6 | Claude | `d7b7f8a` | M4b6 |
| M4b-PVfix 修 helper 特权测试脚本 | Codex | `d7a95ed` | M4b7 |
| M4b-RTfix 9041 规则改查 helper 自建的表 2041 | Codex | `1cbc3c0` | M4b8 |
| M4b-RP3 报告补记 M4b7 与 M4b8 | Claude | `1e71064` | M4b8 |
| M4b-FKweb 管理后台浏览器测试等页面静止后再做无障碍扫描 | Claude | `19a3bc8` | M4b9 |
| M4b-FKcc 客户端核心：启动选端口、403 与关闭事件、回执时会话结束 | Codex | `ee3a86a` | M4b9 |
| M4b-FKdg 诊断：`TestKernelDirect/management` 的 502 | Codex | 未合入（候选 `219f28a`） | M4b9 |
| M4b-KRfix 内核完成初始化后才算就绪；接出内核启动输出 | Codex | `28bc64c` | M4b10 |
| M4b-RP4 报告补记 M4b9 与 M4b10 | Claude | 本提交 | M4b10 |

计划提交：`452fb0a`（M4b）、`71e7015`（M4b2）、`6f3f817`（M4b3）、`121f93e`（M4b4）、`e6f7734`（M4b5）、`396bb6d`（M4b6）、`01e37fb`（M4b7）、`fc5a9c9`（M4b8）、`25049b0`（M4b9）、`b650b4d`（M4b10）。合入的每个任务都经独立审核后合并；FKdg 四次尝试都未过审核，没有合入（见第 5 节）。

## 2. 偏差与修订

| 修订 | 原因 | 处理 |
|---|---|---|
| M4b → M4b2（D-025） | 契约无法表达带端口的测速地址 | 契约 1.0.1-m4b 加 `StartCoreParams.probe_port` |
| M4b2 → M4b3（D-026） | 原测试机 192.168.0.108 停用 | 改用 Ubuntu 47.96.142.70（客户端）和 Windows 118.31.65.98（临时节点） |
| M4b3 → M4b4（D-027） | E2E 发现 helper 用 SIGKILL 停止内核，清理只认表 2042 或 `ainm0`，留下 `goto`、`nop` 和 IPv6 `unreachable` 规则（会断开所有用户的 IPv6，且每次连接累积）；设置页顶栏透明；同一专有网络内节点访问不了 Ubuntu 的公网地址 | HPfix：先 SIGTERM，最多等 5 秒再强杀，清理删除 9041–9052 的全部规则；UIfix；探测服务改用 `https://ipinfo.io/` |
| M4b4 → M4b5（D-028） | E2E 发现只有一个用户时 DNS 仍以明文走 eth0：systemd-resolved 把发往 eth0 上游的查询绑定到 eth0，绕过 9041 规则 | DNSfix：解析器进隧道时 helper 给 `ainm0` 设 DNS 地址 198.18.0.2、路由域 `~.` 和 default-route |
| M4b5 → M4b6（D-029） | 任务全部合入后，最终验证中 `tests/backend` 全部通过但用时 634 秒，超过 `go test` 默认 10 分钟时限。与 M3n（420 秒）逐项对比，几乎每个测试多约 6 秒，慢在共用准备步骤（PostgreSQL 初始化、编译与启动 API），CPU 基准慢约 1.5 倍；开发机是 VMware 虚拟机，宿主机繁忙时虚拟机内不显示 steal。M4b 未改后端 | 该检查加 `-timeout 30m`，测试内容不变；本报告补记此项（M4b-RP2） |
| M4b6 → M4b7（D-030） | M4b6 本地最终验证通过后，首次 GitHub CI（run 52518189538）中 helper 特权测试第一次真正运行，在 amd64 与 arm64 上都失败，原因在测试脚本：DNSfix 新增的命名空间 systemd-resolved 以 `systemd-resolve` 身份启动，报 "Failed to drop remaining caps: Operation not permitted" 后退出；arm64 上 systemd 安装测试在服务建好 `/run/ainm` 之前就检查。其余平台通过，macos-arm64 因无可用 Runner 被取消 | PVfix 修 `apps/helper/testdata/privileged.py`，验证内容不减 |
| M4b7 → M4b8（D-031） | M4b7 本地最终验证通过后，第二次 GitHub CI（run 52539151711）中 systemd 安装测试与 TUN 主体都通过，两个 Linux 平台都失败于"内网解析器"一项：登记用户发往 10.77.0.1:53 的查询没有进隧道。这是产品缺陷：9041 规则查的表 2042 是内核的表，不含被排除的内网网段，查询落回主表从物理网卡发出。不用 systemd-resolved、DNS 指向家里路由器的单用户系统也会因此泄露 | RTfix：helper 自建表 2041，只含经 `ainm0` 的默认路由（IPv4 与 IPv6），9041 规则改查 2041；清理一并删除表 2041；特权测试补表 2041 的残留检查，脚本中子进程失败时输出其标准输出与错误输出。契约 README 随之修订，消息格式与版本不变 |
| M4b8 → M4b9（D-032） | M4b8 本地最终验证通过（`7bb8b02`）后，第三次 GitHub CI（run 52584025478）四次尝试中 helper 特权测试全部通过，但没有一次六个平台同时通过：macOS Runner 多次排不上，另有与 M4b8 无关的偶发失败（管理后台浏览器测试的颜色对比度、Windows 上 `TestConnectCancellationAndHealthMonitor`、macOS arm64 上 `TestKernelDirect/management` 的 502），加上本地见过的 TestApp 第 6 步 | FKweb、FKcc、FKdg 找到并消除原因，不放宽断言、不删检查、不靠重试掩盖；详见第 5 节 |
| M4b9 → M4b10（D-033） | FKweb、FKcc 已合入。FKdg 查明 502 来自内核启动的就绪竞态，修复须改 `packages/mihomo`，超出它的写入范围（`packages/diagnostics`），四次尝试都未过审核 | KRfix（`packages/mihomo`、`packages/diagnostics`）：启动与重载在内核完成初始化后才返回成功，接出内核启动输出；FKdg 的候选不合入；详见第 5 节 |

D-027 与 D-028 两项是 CI 特权测试漏掉的真实缺陷，都由测试机上的 E2E 发现。HPfix 和 DNSfix 都补了对应的特权测试。D-030 是测试脚本自身的问题，不涉及产品代码。D-031 反过来是 E2E 漏掉、由 CI 特权测试发现的产品缺陷：测试机上解析器走 systemd-resolved，DNSfix 让查询经 `ainm0` 发往 198.18.0.2，不经过 9041 规则查表的路径。

## 3. 测试机全链路（E2E）

- **环境：**
  - Ubuntu 24.04（47.96.142.70），GNOME Xorg 会话，测试用户 `ainm-tester`；
  - Windows Server 2022（118.31.65.98），3x-ui 3.12.0；
  - 探测服务 `https://ipinfo.io/`。
- **方式：** 以 root `apt install` 由 `ci/desktop.py` 打出的 deb；界面操作由脚本经 AT-SPI 找控件、用 xdotool 模拟键鼠；每步截图。
- **运行 `6e9b03eb38c7` 的结果（全部通过）：**

| 步骤 | 结果 |
|---|---|
| 安装与登录 | apt 安装；核对公钥指纹后确认；登录并强制修改密码 |
| 安装服务 | 界面经 pkexec 安装；单元在运行，登记 UID 1000 |
| TUN 连接 | `ainm0` 已启用；不读系统代理的 curl 出口为 118.31.65.98（节点）；GNOME 代理为 none |
| 决定 7 A，一个普通用户 | 解析器（UID 992）在隧道里；eth0 上**0**个包带测试域名；诊断："Resolved by the kernel" |
| 决定 7 A，两个普通用户 | 解析器在隧道外；eth0 上 12 个包带测试域名（正对照）；设置页提示"有多个用户，域名查询不经过代理"；诊断 DNS 失败；另一个用户和 root 的出口为 47.96.142.70，`ainm-tester` 为 118.31.65.98；到开发机的 SSH 反向隧道不受影响 |
| 切换 | 切到系统代理后 `ainm0`、表 2042、规则 9041–9052 消失，GNOME 代理指向本机端口，出口仍为节点；切回 TUN 后恢复 |
| 强杀桌面程序 | helper 停止内核；`ainm0`、表 2042、IPv4 与 IPv6 规则 9041–9052 都消失；服务仍在运行 |
| 移除服务、卸载 | 没有单元、`/usr/lib/ainm`、`/etc/ainm`、`/var/lib/ainm`、`ainm0`、表 2042 或规则；`apt remove` 后包与 `/opt/ai-network-manager` 都不在 |
| 运行后 | Ubuntu 干净，只剩 `ainm-tester` 一个普通用户，GNOME 代理如初；Windows 保留 3x-ui，删除了本次入站 |

- **保底：** 运行期间有 15 分钟后执行 `ainm-helper restore` 的定时器，正常结束时删除；全程限时 1800 秒。
- **截图（`docs/m4b/screenshots/`）：**
  - `after-install-dialog.png`、`after-service-installed.png`：安装服务；
  - `after-tun-connected.png`：TUN 已连接；
  - `after-single-user-diagnostics.png`：一个用户时的诊断；
  - `after-multi-user-dns-note.png`、`after-multi-user-diagnostics.png`：两个用户时的提示与诊断；
  - `after-sigkill.png`：强杀后；
  - `after-remove-dialog.png`、`after-service-removed.png`：移除服务。

## 4. CI 特权测试

- 在 GitHub 托管的 Linux Runner 上以 sudo 运行 `helper` 标签的特权测试：网络命名空间中的内核、隧道与出口、其他 UID 不进隧道、内网解析器、IPv6 拒绝、各项操作、停止与强杀后的清理、systemd 安装与卸载；
- M4b4 新增：停止、强杀内核、restore、卸载后 IPv4 与 IPv6 在 9041–9052 没有规则，连续启停不累积；
- M4b5 新增：解析器套接字绑定物理网卡时登记用户的查询不以明文出现在物理网卡上；Runner 有 systemd-resolved 时验证经 resolved 的路径；
- M4b8 新增：停止、强杀、`RestoreNetwork`、卸载之后 IPv4 与 IPv6 的表 2041 都为空；脚本中子进程失败时输出其错误；
- **已有的运行：**
  - 首次（M4b6，run 52518189538）：amd64 与 arm64 失败于测试脚本（命名空间 systemd-resolved 无法丢弃权限；arm64 上 `/run/ainm` 检查过早），见 D-030；
  - 第二次（M4b7，run 52539151711）：systemd 安装测试与 TUN 主体通过，amd64 与 arm64 失败于内网解析器一项，见 D-031；
  - 第三次（M4b8，run 52584025478，四次尝试）：helper 特权测试在 amd64 与 arm64 上四次尝试全部通过，RTfix（D-031）由此得到证明；这次运行整体没有通过，原因与特权测试无关，见第 5 节；
- **M4b9、M4b10 的修复合入后的运行写作时尚未进行**（见开头）。RTfix 只由 CI 特权测试验证：测试机 E2E 走 systemd-resolved 路径，没有覆盖内网解析器经 9041 规则与表 2041 进隧道这一项，M4b7 至 M4b10 也没有重跑 E2E。特权测试从不在开发机上运行。

## 5. CI 的偶发失败（M4b9、M4b10）

### 5.1 run 52584025478 的四次尝试

- helper 特权测试在 amd64 与 arm64 上四次都通过；
- 没有一次尝试六个平台同时通过：
  - macOS Runner 多次排不上：作业等待 15 分钟后被取消，没有执行任何步骤。这是 Runner 供给问题，不是代码失败，M4b9、M4b10 没有针对它的改动；
  - 另有与 M4b8 无关的失败，每处只出现过一两次：

| 失败 | 出现位置 | 现象 |
|---|---|---|
| 管理后台浏览器测试的颜色对比度 | 第 2、3 次尝试，两次失败在页面上的位置不同 | 无障碍扫描报对比度不足 |
| `TestConnectCancellationAndHealthMonitor`（`packages/clientcore`） | Windows amd64，第 2 次尝试 | `CONNECT_FAILED`，早于出口验证 |
| `TestKernelDirect/management`（`packages/diagnostics`） | macOS arm64，第 1 次尝试；这是该平台第一次运行到 M4b 的代码 | `kernel_test.go:211`，"service not reached: HTTP 502" |

- 另有一项只在本地见过、不在这次运行里：TestApp 第 6 步，客户端经 403 得知账号停用时阻止页没有原因。

### 5.2 FKweb：颜色对比度（已合入，`19a3bc8`）

- **原因：** 列表刷新时，`ListState` 在加载超过 150 毫秒后显示进度条并把行调暗到 70% 不透明度，至少保持 300 毫秒（M3n 计划 2.2 的设计）。无障碍扫描恰好落在这段时间里，就按调暗后的颜色计算对比度。两次失败位置不同，与此相符。
- **修复（`tests/e2e/web/console.spec.mjs`）：** `scan()` 先等页面静止再扫描：没有 `aria-busy="true"` 的列表、没有进度条、没有会结束但尚未结束的动画与过渡（无限循环的占位行动画不算）；10 秒内没有静止则失败，并列出还在等什么。扫描的规则（WCAG 2 A/AA、2.1 A/AA）、范围和严重级别的门槛都没有变。产品代码没有改。

### 5.3 FKcc：客户端核心（已合入，`ee3a86a`）

排查记录在 `packages/clientcore/M4b-FKcc.md`。

- **Windows 上的 `CONNECT_FAILED`：**
  - 证据的限度：那次运行只留下 `CONNECT_FAILED` 一行，旧代码的错误文字不带失败步骤，**无法从日志确认当时失败在哪一步**。下面的原因是从代码确认的竞争路径，对那一次失败的归因没有得到证实。
  - 原因（代码中确认）：预检时选出 mixed 与 DNS 端口后即释放，到内核真正绑定之间还有两轮哈希与配置检查，其间端口可能被别的连接拿走。DNS 监听失败时就绪检查在 8 秒内一直失败；mixed 端口只核对配置值，被占用时要到建立连接一步才失败。两条路径都早于出口验证。
  - 修复：预检不再把端口写回启动配置；Windows 上在启动内核前从 32768–49151（默认动态端口池 49152–65535 之外）随机选两个 TCP 与 UDP 都可用的端口。没有增加连接重试。失败消息现在区分清理、内核校验、启动、SOCKS 和 TLS 阶段，再出现时可以定位。
  - 测试：`TestLaunchAfterValidationPortsTaken` 在预检后真实占住两个端口，证明旧地址上建连失败、新流程启动成功；`TestWindowsListenerPortsDuringStaging` 核对选端口逻辑。非 Windows 机器上也执行 Windows 的选端口分支，但不能模拟 Windows 的网络栈。
  - 仍可能冲突的情形：手工调整过动态端口范围，或其他进程主动指定同一端口。
- **经 403 得知停用时没有原因：**
  - 原因：旧代码取完探测配置后才订阅事件；订阅的响应头还在途中时来的 403 会取消事件流，晚到的 `account.disabled` 被丢弃，而关闭事件按契约不回放。
  - 修复：先订阅再取探测配置；403 立即阻止会话，原事件流在原有的两秒期限内若送来匹配的关闭事件，就补上原因并通知界面。事件始终没到时原因仍为空（`port.AccountBlock.Reason` 的含义不变）；订阅建立之前已经发生的停用无法从 403 得到原因。
- **审核过程中另外发现的竞态：** `TestSessionErrorsAndRotation/expired` 在检查中失败过一次（期望 `SERVICE_EXPIRED`，得到 `NOT_SIGNED_IN`）。原因是取配置成功、回执时会话恰好过期，旧代码只记警告并返回成功，下一次调用才报未登录。现在发出回执的那次调用返回使会话结束的错误；新增 `TestFetchSessionEndsAtAck`，原测试及断言未改。
- 新增 `TestOfflineStability`、`TestSessionStability` 在同一进程内重复运行上述场景。

### 5.4 FKdg：查明原因但未合入

- **查明的原因：** Mihomo v1.19.34 先启动控制接口；`ApplyConfig` 更新代理、规则、监听器之后还要加载 provider、执行 GC，最后才调用 `OnRunning`。在此之前隧道处于只接受内部连接的状态，外来连接在匹配规则前就被关闭，HTTP 代理返回 502。`packages/mihomo` 的就绪检查只看版本、模式、端口与节点选择，这些在该窗口内已全部成立，所以 `Manager` 过早返回。客户端连接的第一步经内核建立连接，同样可能落入这个窗口——这是产品竞态，不只是测试问题。
- **证据及其限度：** 在 Linux 上用人为挂起的 provider 延长初始化，能稳定复现 502（对照测试）。原始的 macOS 运行没有留下内核日志，**不能百分之百确认**那一次 502 就是这个原因。
- **未过审核的原因：** 消除原因必须改 `packages/mihomo`，而 FKdg 只允许写 `packages/diagnostics`。在允许范围内做不到既消除原因又不靠重试或等待掩盖，四次尝试都未过审核。候选 `219f28a` 不合入；它的分析、对照测试和失败时输出内核日志的做法由 KRfix 接手。

### 5.5 KRfix：内核完成初始化后才算就绪（已合入，`28bc64c`）

- **做法（依据写在 `packages/mihomo/README.md` "就绪条件"一节，引用锁定版本的源码）：** 原有检查确认首次应用已走到监听器更新之后，`Manager` 再向控制接口同步发送一次 `PUT /configs?force=true`。该请求与首次 `ApplyConfig` 受同一把互斥锁保护，所以会等首次应用结束，并在自己这一次的 `OnRunning` 之后才返回；返回成功后再复核一遍就绪条件。启动、自动重启、重载和回滚都走这条路径，系统代理与 TUN 两种形式相同。没有固定延时，也没有对失败请求重试。代价是启动多应用一次配置，仍在原有的 8 秒启动期限内；超时则启动失败，错误带出原因。
- **内核启动输出：** 子进程的标准输出与标准错误被接出，`StartupLog()` 返回最近一次启动的摘要：每行只处理前 4096 字节，只保留最后 32 行，且只保留匹配的固定事件与错误短语，节点、凭据、路径等动态内容全部丢弃；就绪后停止收集。启动失败和 `-t` 校验失败的错误附带摘要；`packages/diagnostics` 的内核测试失败时输出它。
- **测试：**
  - `TestKernelDuringProviderInit`（真实内核，系统代理形式）：启动和重载两种情形都让 provider 请求挂起，确认配置请求已发出而 `Manager` 尚未返回；放行后第一次经 mixed 的请求必须得到目标服务的 204；
  - `TestTUNStartupWaitsForApply`（TUN 形式，控制接口为测试替身）：应用配置的请求未完成时启动不返回，取消时报出初始化被取消；
  - `TestStartupOutput`、`TestRejectedConfigStartupLog`：输出的截取与脱敏、校验失败的错误不带密码。
- **限度：**
  - 依据是 v1.19.34 的源码顺序与互斥范围，升级内核时要复核；
  - TUN 形式下真实内核的这条路径在开发机上没有运行（特权测试只在 CI），由 CI 的 helper 特权测试覆盖，写作时尚未运行；
  - macOS arm64 上原来的失败是否就此消失，只能由 CI 证明。

## 6. 残余风险

- **E2E 单用户抓包的判别力（审核 P3）：** tcpdump 的错误输出被丢弃，抓包没有启动时计数也会是 0。同一次运行中两个用户的情形用同一机制抓到了 12 个包，可以作为正对照，所以本次结论成立。以后可以为单用户情形另加一个正对照。
- **systemd-resolved 的设置依赖 `resolvectl` 与 `busctl`：** 不存在 systemd-resolved 时退回只用 9041 规则；系统里有 resolved 但调用失败时，`StartCore` 失败而不是静默降级。
- **严格保护未做（M4c）：** 内核没有运行时流量直连。
- **测试机没有 IPv6：** IPv6 只由 CI 特权测试覆盖。
- **表 2041 只由 CI 特权测试覆盖（D-031）：** 不用 systemd-resolved、DNS 指向内网解析器的真实系统没有在测试机上验证；E2E 结果取自 RTfix 之前的运行 `6e9b03eb38c7`。
- **开发机性能波动：** 后端集成测试的时长随开发机虚拟机的可用 CPU 波动（420 秒到 634 秒）；时限放宽到 30 分钟后仍有余量，但持续变慢会拖长每次最终验证。
- **只能由 CI 证明的平台项（D-032、D-033）：** 下列修复都只在 Linux 开发机与测试机上验证过，写作时没有任何一次 CI 运行包含它们：
  - Windows 上 `TestConnectCancellationAndHealthMonitor` 的失败原因没有从原始日志得到证实；选端口的修复在 Windows 上只做过交叉编译，没有原生运行；
  - macOS arm64 上的 502 归因于就绪竞态，在 Linux 上对照复现，原始运行没有内核日志；
  - KRfix 改了 helper 所用的 TUN 启动路径，真实内核下只由 CI 特权测试覆盖。
- **偶发失败只出现过一两次：** 修复后单次 CI 通过不能证明原因已消除，只能说明没有再出现；失败消息与内核启动输出已补全，再出现时可以定位。
- **macOS Runner 供给：** 排不上 Runner 时作业被取消，整次运行不算通过；这不在代码能解决的范围内，只能重跑。
- **管理后台刷新时的调暗：** 列表刷新期间行的不透明度为 70%，这段时间内的对比度没有被无障碍扫描覆盖（设计如此，M3n 计划 2.2；扫描等页面静止后进行）。

## 7. 未验证项与人工清单

- M4b9、M4b10 的修复合入后六个平台的 GitHub CI（写作时尚未运行）；
- FKcc 的端口修复在 Windows 上的原生运行；KRfix 在 macOS 与 Windows 上的原生运行；

- Wayland 会话（E2E 需要 Xorg 才能模拟键鼠和截图）；
- KDE 等 GNOME 以外的桌面；
- 休眠唤醒后的连接与规则；
- 真实重启后服务自启、残留清理；
- 实际有多个用户登录的机器（E2E 只增加了一个有登录 shell 的用户，没有让两人同时登录）；
- 使用 NetworkManager 自带 dnsmasq 或其他解析器、不用 systemd-resolved 的发行版；
- 家庭路由器作为内网解析器的真实网络（CI 在命名空间中覆盖，M4b8 起经表 2041）。
