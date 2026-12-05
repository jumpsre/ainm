# M3c 交付报告：系统代理与平台层

> 计划：`docs/plan/M3c-plan.md`（产品经理 2026-12-05 批准，决定 1–5 按建议）。
> 本报告写于最终验证与 GitHub CI 之前。第 7 节验收条件 6（CI 六个目标）在写作时**尚未验证**，结果以 `devctl` 的交付记录为准。

## 1. 结果摘要

连接后，遵循系统代理的应用经内核出网；断开、退出、异常退出后，系统代理恢复为连接前的样子。

| 平台 | 实现 | 本阶段的验证 |
|---|---|---|
| Linux GNOME | 用户级 gsettings 写入，dconf 判断"未设置" | 测试机真实 GNOME 会话：平台层与核心全链路 |
| Linux KDE | 直接写 `kioslaverc`（INI），D-Bus 通知 | 临时 `XDG_CONFIG_HOME` 读回文件；真实 KDE 程序列入人工验收 |
| Windows | WinINet 局域网连接设置（`INTERNET_OPTION_PER_CONNECTION_OPTION`） | 仅在 GitHub CI 的 Windows Runner 上（交付时） |
| macOS | `networksetup`，不用 sudo | 实测可行（决定 1）；运行时测试仅在 GitHub CI 的 macOS Runner 上（交付时） |

只有桌面程序设置 `port.Options.ManageSystemProxy` 后核心才改系统代理。M3b 及以前的测试都不设置它，因此不会改动 Runner 与测试机。

## 2. 任务与过程

| 任务 | 负责 | 尝试 | 合并提交 | 说明 |
|---|---|---|---|---|
| 批准前 | 主控 | — | `cdbbbaf` | 见下方列表 |
| M3c-SP 平台层 | Codex | 3 | `86a5196` | 见下方列表 |
| M3c-CC 接入核心 | Codex | 1 | `a3a3204` | 自动审核一次通过 |
| M3c-CI CI 与全链路 | Claude | 2 | `e7488b2` | 见下方列表 |
| M3c-RP 报告 | Claude | 1 | 本提交 | — |

**批准前（主控）：**

- macOS 实测：GitHub 运行 47482574248。第一次用的 Runner 标签已被 GitHub 停用，改为 `macos-15` 与 `macos-15-intel` 后重跑。
- 接口扩展经三轮独立审查：必须修复的问题依次为 8、3、1 条，均已修正后才冻结。
- 测试平台改为记录与恢复 GNOME 的全部代理设置。

**M3c-SP 的三次尝试：**

1. 第 1 次：检查全部通过，但 GNOME 读取经内嵌 Python（ctypes 调 libgio）。发布的客户端不应依赖 Python，主控退回。
2. 第 2 次：改用 dconf，KDE 通知注明了 KF5/KF6 源码出处。主控发现 macOS 的归属判断违反决定 4：原来关闭且为空的协议被他人启用后，仍会被当作本程序的而在断开时关掉，于是再次退回。
3. 第 3 次：修正为仅在协议仍关闭时忽略主机与端口，补了纯函数测试。

**M3c-CI 的两次尝试：** 第 1 次全链路测试中，GLib 程序的 `SocketClient.connect` 参数类型错误（传了字符串）。第 2 次修正后通过。

**登记：** SP 与 CI 的自动审核结论都是 PASS，但把计划明确交给其他环节的项目（Windows/macOS 运行时交给 CI 门禁，KDE 实际效果交给人工验收）列为"未验证"，DevKit 因此拒绝登记。主控核对候选与日志后，把这些项写入审核摘要，再手工登记。

## 3. 验收条件逐条对照（计划第 7 节）

### 1. 平台层

**结论：** 测试机成立；六个 Runner 待 CI。

**依据：** 测试机真实 GNOME 会话上，`stack.py packages/sysproxy --tags sysproxy` 的 38 个测试全部通过，覆盖：

- 设置后逐键读回：端口、`mode`，例外与第 2 节表一致，包括不被固定例外覆盖的主机名与 IPv6 字面量；
- 恢复后全部键与原值一致，原来未设置的键仍未设置；
- 子进程只写入一部分或全部写入后被强杀，新进程按记录恢复；
- 包装的 gsettings 在中途失败时，已改动的部分被恢复；
- PATH 中没有 gsettings 时失败且不留改动。

KDE（临时配置目录）与不支持的桌面也有测试。CI 在六个 Runner 上以 `-tags sysproxy` 运行（Linux 在 `dbus-run-session` 中）。Windows、macOS 与 Runner 上 GNOME 的运行时结果在写作时尚未产生。

### 2. 只恢复自己的修改

**结论：** 成立。

**依据：**

- **平台层 `TestExternalChange`：** 他人改动的那条记录整条不被覆盖，状态为 changed。
- **平台层 macOS 归属的纯函数测试：** 他人主机、他人端口、本程序的端点、关闭后残留四种情形。
- **核心 `TestSystemProxyJournal`、`TestSystemProxyLifecycle`：** 恢复失败时记录保留并重试；再次设置前先判断保留的记录是否仍属本程序。

### 3. 核心与全链路

**结论：** 成立。环境为测试机真实 GNOME 会话，`ManageSystemProxy` 为真。

**依据：** `stack.py packages/clientcore --stack --users 8` 共 53 个测试通过，`stack.py tests/e2e/client --stack --users 6` 共 6 个测试通过。逐项对应：

1. **连接后的设置：** `TestSystemProxy` 断言 `Connect` 返回时 GNOME 各键指向 LocalProxy，例外为固定各项加管理接口主机。测试机上的真实 GLib 程序（python3 + PyGObject）确认默认解析器为 `GProxyResolverGnome`，探测主机经内核端口、以本次运行的 CA 校验 TLS 后取得出口，结果与期望一致；管理接口直连。
2. **何时保持、何时恢复：** 核心的 `TestSystemProxyStackSession`（真实服务端栈：切换分配时保持，登出、账号禁用、断开后恢复）、`TestSystemProxyLifecycle`（关闭、取消了 ctx 的断开、注入时钟使租约到期进入 config_invalid 后恢复）、`TestSystemProxyReconnect`（强杀内核后重连期间保持）。全链路的断开后读回与原样一致。
3. **强杀后恢复：** `TestSystemProxyAfterKill` 用 SIGKILL 强杀子进程中已连接的客户端，下次 `New` 恢复系统代理并结束遗留内核；核心的 `TestSystemProxyCrash` 同样覆盖。
4. **偏好开关：** `TestSystemProxyPreferenceOff` 验证偏好关闭时连接不改系统代理。`TestSystemProxy` 验证连接中关闭即恢复、再开启即设置，且内核端口不变。
5. **设置失败：** PATH 中去掉 gsettings 后开启，状态为 failed，连接与本机端口照常。
6. **未开启管理：** `TestChain`（M3b 的全链路，`ManageSystemProxy` 为假）断言连接后 GNOME 设置未变；核心的 `TestSystemProxyUnmanagedAndUnsupported` 同样覆盖。

### 4. 不支持的桌面

**结论：** 成立。

**依据：** 平台层 `TestUnsupportedDesktop`：PATH 为空、配置目录为空，没有任何修改。核心 `TestSystemProxyUnmanagedAndUnsupported` 报告 unsupported。

### 5. 回归与本机安全

**结论：** 成立。

**依据：**

- M3b 的 clientcore 与全链路测试都在上述两次运行中通过。
- 本机只运行 vet 与编译：`stack.py` 在本机只做 vet 与 `go test -c`，测试在测试机运行。
- 带 sysproxy 标签的测试没有 `AINM_SYSPROXY_TEST=1` 时直接失败；`ManageSystemProxy` 为真的核心测试还需要 stack 标签与测试平台描述文件。
- `ci/gochecks.py` 只在 GitHub 托管 Runner 上运行带标签的测试。
- 每次测试机运行后，`stack.py` 都读回 GNOME 的 16 个代理键与 Clash Verge 的 TUN 状态，均与运行前一致。

### 6. CI 六个目标全部成功

**结论：** 写作时**未验证**。

**依据：** 由交付时的 GitHub CI 运行证明。DevKit 在全部目标成功并核对产物后才标记完成。

### 7. 人工验收清单

见第 5 节。

## 4. 决定与实现要点

- **两步接口：** 平台层先只读生成记录，调用方存入 `system_changes` 后才写入系统。记录包含原值与将写值，新进程据此即可判断与恢复。
- **逐键归属：** 每个值等于"写入值"或"原值"之一即仍属本程序，因此中途中断不会被误判为他人改动。任一值两者都不是即为被改动，整条不动。
- **读回：** 每次写入与恢复后逐键读回。GNOME 同时比对 dconf 值与 gsettings 的有效值，以发现 dconf 不可达时被静默写入内存的情况。
- **命令执行：** 每个平台命令限时 10 秒，工具每次调用时按 PATH 查找。
- **管理接口主机：** 只接受主机名与 IP 字面量；任何平台都不经 shell。
- **`system_changes`：** 迁移后区分内核行与系统代理行。`Close` 不删除未恢复的记录。

## 5. 人工验收清单（由产品经理或运维执行）

每一项都在真实桌面会话中，使用以 `ManageSystemProxy` 为真构建的客户端（M3d 的桌面程序）。

1. **KDE Plasma 5 与 Plasma 6：** 连接后，系统设置的代理页显示 `127.0.0.1:<端口>`。用 Firefox（遵循系统代理时）或 Konqueror 打开出口检测页，出口应为所选 IP；访问局域网地址与管理接口应直连。断开后代理页恢复原样。分别在 Plasma 5、6 上确认应用是否无需重启即生效（D-Bus 通知）。
2. **macOS（管理员账号）：** 连接后，"系统设置 → 网络 → 详细信息 → 代理"中 HTTP、HTTPS、SOCKS 指向本机端口，自动代理配置与自动发现关闭。Safari 与 Chrome 的出口为所选 IP。断开后与原来一致；原来为空的协议可能留下未启用的 `127.0.0.1` 主机，属已知限制。
3. **macOS（非管理员账号）：** 连接后客户端应显示"设置失败"，连接照常，没有密码弹窗。
4. **macOS 多网络服务：** 同时启用 Wi-Fi 与有线时两者都被设置；连接后才插入的网络服务不被设置。
5. **Windows 10 与 11：** 连接后，"设置 → 网络 → 代理"中手动代理指向本机端口，"自动检测设置"与"使用设置脚本"关闭。Edge 与 Chrome 的出口为所选 IP。断开后两项开关与原来一致。
6. **其他代理软件共存（任一平台）：** 连接后让另一个代理软件改写系统代理，客户端应提示"已被其他程序修改"；断开后对方的设置保持不变。
7. **异常退出：** 在任务管理器或活动监视器中强制结束客户端后，浏览器应连接失败（指向已关闭的端口）；再次启动客户端后系统代理恢复。

## 6. 已知限制与遗留

**已知限制**（计划第 2 节）：

- 记录属于数据目录，同一系统用户的另一个数据目录看不到。
- 异常退出后到下次启动之前，系统代理指向已关闭的端口。
- macOS 只改当前网络位置与设置时已启用的服务；原来为空的协议恢复后可能留下未启用的主机与端口。
- Windows 只改局域网连接设置，VPN 与拨号连接各有自己的设置。
- 测试环境的管理接口主机为 `127.0.0.1`，已被固定例外覆盖。`api_hosts` 的加入由平台层用其他主机名与 IPv6 字面量验证。

**审核遗留**（P2/P3）：

- **P2：** GNOME 后端需要 `dconf` 命令。少数发行版需单独安装 `dconf-cli`，缺少时安全失败（不做修改），客户端报告"设置失败"。M3d 的界面说明中应提示安装。
- **P2：** Windows 以 `INTERNET_PER_CONN_FLAGS_UI` 读取标志、以 `INTERNET_PER_CONN_FLAGS` 写入（微软建议的做法）。"自动检测设置"能否原样恢复，以 Windows Runner 的测试结果为准。
- **P3：** KDE 只发送一个 D-Bus 信号（KF5 与 KF6 源码中订阅的是同一个），实际效果列入人工验收。
- **P3：** `kioslaverc` 的系统级文件若含解析器不支持的写法（如 `[$e]`、重复键），KDE 后端拒绝修改（安全失败）。
- **P3：** `Disconnect` 在 ctx 已取消时仍完成恢复，但返回 `ctx.Err()`。
- **P3：** 数据库中损坏的系统代理记录会使状态长期停留在"恢复失败"。
- **P3：** `ci/gochecks.py` 判断是否设置 `AINM_SYSPROXY_TEST` 时只识别单独的 `-tags sysproxy`。

**未验证**（按 REVIEW-STANDARD 第 2 节的类别）：

- **平台：** Windows 与 macOS 的运行时行为，以及 Runner 上的 GNOME，依赖交付时的 CI。
- **真实桌面：** KDE 程序的实际生效，以及 macOS 非管理员账号，列入人工验收。
- **界面：** M3c 没有界面；系统代理开关与状态提示在 M3d 实现。
