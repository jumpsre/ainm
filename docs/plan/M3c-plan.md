# M3c 计划：系统代理与平台层

> 状态：**已确认**（2026-12-05，产品经理答复"批准，按建议推进，先做 macOS 实测"：第 5 节决定 1–5 均按建议；决定 1 的实测结果出来后再确认 macOS 的做法；实测结果为不需要授权，见第 5 节）。
> 依据：
> - `docs/plan/M3-plan.md`：M3c 行、第 3 节的决定、第 4 节的测试环境；
> - `docs/m3b/report.md`：M3b 已交付于 `1241f47`；
> - `docs/architecture/04-mihomo-integration.md` 第 5 节：启动时设置系统代理、停止时恢复、残留清理；
> - `docs/plan/M3b-plan.md` 第 3.3 节：`system_changes` 预留给系统代理；
> - 冻结接口 `apps/desktop/port`：按"只增加、不修改"扩展。

## 1. 目标

连接后，系统里遵循系统代理设置的应用（浏览器、多数桌面应用）自动经内核出网；断开、退出或程序崩溃后，系统代理恢复到连接之前的样子。管理接口与本机、局域网地址始终直连。

本阶段只做系统代理模式。TUN、严格模式、按进程分流在 M4。

## 2. 平台与做法

| 平台 | 设置方式 | 需要的权限 | 自动验证 |
|---|---|---|---|
| Linux GNOME | 用户级 `gsettings`（`org.gnome.system.proxy` 的 mode、use-same-proxy、http、https、socks、ignore-hosts） | 普通用户 | 测试机的真实 GNOME 会话；CI 的 Linux Runner（`dbus-run-session` 中的 dconf） |
| Linux KDE | 用户级 `kioslaverc`（程序直接写 INI）并通知 KDE 重新读取 | 普通用户 | CI 的 Linux Runner 只能读回配置文件；KDE 程序是否生效列入人工验收 |
| Windows | 当前用户的 WinINet 局域网连接设置（`INTERNET_OPTION_PER_CONNECTION_OPTION`）并通知系统设置已变 | 普通用户 | CI 的 Windows Runner（amd64、arm64）读回 |
| macOS | `networksetup` 设置每个已启用的网络服务的 HTTP、HTTPS、SOCKS 代理与例外 | 管理员组用户，不用 sudo、不弹密码（已实测，见第 5 节决定 1）；非管理员用户报告"设置失败" | CI 的 macOS Runner（amd64、arm64）读回 |

**共同规则**：

- **端口**：代理地址为内核的 `127.0.0.1:<mixed-port>`，HTTP、HTTPS 与 SOCKS 都指向它。
- **例外列表**（始终直连）：
  - `localhost`、`127.0.0.0/8`、`::1`；
  - 局域网与链路本地地址段；
  - `*.local`；
  - 配置包中的管理接口主机 `control_plane.api_hosts`。
- **自动配置一并关闭**：PAC 与自动探测优先于手动代理，所以设置时一并关闭、恢复时一并写回（GNOME 的 `mode`；Windows 的自动配置 URL 与自动检测标志；macOS 每个服务的自动代理 URL 状态与自动发现）。
- **各平台写入的确切值**（固定例外 + 设置时所用配置包的 `api_hosts`；之后的配置包不重写例外，内核本就让这些主机直连）：

  | 平台 | 写入的键 | 例外的写法 |
  |---|---|---|
  | GNOME | `mode='manual'`；`http`、`https`、`socks` 的 `host='127.0.0.1'`、`port`；`ignore-hosts`；`use-same-proxy=false` | 字符串数组：`localhost`、`127.0.0.0/8`、`::1`、`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`169.254.0.0/16`、`fc00::/7`、`fe80::/10`、`*.local`，再加各 `api_hosts`（IPv6 字面量原样） |
  | KDE（kioslaverc 的 `[Proxy Settings]`） | `ProxyType=1`；`httpProxy`、`httpsProxy` 为 `http://127.0.0.1 <端口>`，`socksProxy` 为 `socks://127.0.0.1 <端口>`（空格分隔端口，KDE 5 与 6 都接受）；`NoProxyFor`；`ReversedException=false` | 与 GNOME 相同的各项，以逗号分隔 |
  | Windows（当前用户的局域网连接设置，经 WinINet 的 `InternetQueryOption`/`InternetSetOption` 与 `INTERNET_OPTION_PER_CONNECTION_OPTION` 读写，不直接改注册表；之后通知 `SETTINGS_CHANGED` 与 `REFRESH`） | 标志 `PROXY_TYPE_DIRECT\|PROXY_TYPE_PROXY`（关闭自动配置与自动检测）；代理服务器 `http=127.0.0.1:<端口>;https=127.0.0.1:<端口>;socks=127.0.0.1:<端口>`；例外；自动配置 URL 清空 | 分号分隔：`localhost;127.*;10.*;172.16.*`…`172.31.*`（16 项）`;192.168.*;169.254.*;[::1];*.local;<local>`，再加各 `api_hosts`（IPv6 加方括号）。WinINet 不能表达 IPv6 网段，`fc00::/7`、`fe80::/10` 不写 |
  | macOS（每个设置时已启用的服务） | `-setwebproxy`、`-setsecurewebproxy`、`-setsocksfirewallproxy` 为 `127.0.0.1 <端口>` 并启用；`-setautoproxystate off`；`-setproxyautodiscovery off`；`-setproxybypassdomains` | 与 GNOME 相同的各项；记录为空时以 `Empty` 写回 |

- **先记录再修改**：平台层分两步，先只读取并生成记录，调用方把记录写入 `system_changes` 之后才写入系统。记录包含**将要写入的那些键**的原值（原来未设置的记为未设置，恢复时删除该键而不是写默认值）与将要写入的值；GNOME、KDE、WinINet 各一条，macOS 每个服务一条，每条注明所用后端。不记录认证字段，记录内容不写日志。每次设置与恢复后逐键读回，不一致即失败（例如 GNOME 在连不上 dconf 时会静默写入内存）。各平台命令有时间限制，超时即失败；工具在每次调用时按 `PATH` 查找。
- **管理接口主机的校验**：`api_hosts` 中只接受主机名或 IP 字面量，其他内容跳过并记录日志；任何平台都不经 shell 拼接命令。
- **macOS 的"恢复原样"**：`networksetup` 不能清空代理的主机与端口，所以恢复后每个协议的启用状态与原来一致；原来启用或有主机的协议，主机与端口也一致；例外列表、自动代理状态与自动发现完全一致。原来未启用且为空的协议，恢复后主机与端口留下 `127.0.0.1:<端口>`（未启用，不生效），判断归属与读回时不比较这两项，列入已知限制。原来使用认证代理的服务不修改（无法在不记录凭据的情况下恢复），记录日志；全部服务都是这样时报告"设置失败"。
- **KDE** 一律由程序直接按 INI 写 `kioslaverc`（保留其他键、遵守 KConfig 的转义与 `[$i]` 锁定标记，锁定时报告"设置失败"），写后经 D-Bus 通知（KF5 与 KF6 的通知都发送）。
- **只恢复自己的修改**（按条判断）：断开、退出、异常退出后的下次启动，都把系统代理恢复到记录的样子。恢复前先读当前设置：
  - **仍属本程序**：一条记录中每个值都等于"本程序写入的值"或"记录的原值"之一（写入或恢复中途中断会留下这种混合）。此时把仍为写入值的键写回原值，已是原值的键不动；全部已是原值时只删除记录。
  - **被他人改动**：任何一个值两者都不是，整条不动，只记录日志并在快照中说明（见第 5 节决定 4）。例如另一个代理软件改了 GNOME 的 `http.host`，本程序不会把 `mode` 改回去而关掉对方的代理。
- **恢复失败时保留记录**：下次恢复（断开、关闭、开关、下次启动）时重试；在此之前再次设置时，若保留的记录仍属本程序，以它为原值，否则按被改动处理并记录当前值——从不把本程序自己的值当作原值。
- **异常退出后的恢复**：在 `New` 中、在一切其他工作之前，按每条记录注明的后端恢复（不管当前桌面）；失败不使 `New` 失败，在快照中报告。
- **只由桌面程序管理**：`port.Options.ManageSystemProxy` 为真时核心才设置系统代理（桌面程序设置它）；为假（默认值）时从不读写系统代理，只恢复以往的记录。这样 M3b 及以前的测试不会改动 Runner 与测试机的系统代理；只有带 `sysproxy` 标签的平台层测试与明确打开该选项的核心测试、全链路测试会改动。
- **已知限制**（列入报告）：记录属于数据目录，同一系统用户的另一个数据目录看不到；异常退出后到下次启动之前，浏览器指向已不存在的端口；设置之后才启用的 macOS 网络服务不在其中，macOS 只改当前网络位置；macOS 恢复后可能留下未启用的主机与端口（见上）；Windows 只改局域网连接设置，VPN 与拨号连接各有自己的设置，不在其中；测试环境的管理接口主机为 `127.0.0.1`，已被固定例外覆盖，`api_hosts` 的加入由平台层测试用不被覆盖的主机名与 IPv6 字面量验证。
- **系统代理也是改动的一部分**：重连、热更新期间端口不变（M3b 已保证），系统代理不需要重写。进入"配置已失效""连接失败"、账号被禁用等停止使用网络的状态时，系统代理与内核一起恢复。

## 3. 范围

### 3.1 平台层（M3c-SP，Codex）

新模块 `packages/sysproxy`：

- **接口**：读取、设置、恢复系统代理，各平台各一个实现；用构建约束区分平台，不在运行时猜测。
- **Linux 桌面识别**：在 `New` 时按 `XDG_CURRENT_DESKTOP` 判断一次，以冒号分隔的任一项等于 GNOME 或 KDE（不分大小写）即支持，两者都有时用 GNOME；两者都不是时报告"不支持"，不做任何修改。GNOME 缺少 gsettings 或设置模式、KDE 设置被锁定时，设置时报告"设置失败"。KDE 按第 2 节直接写 INI，通知失败只记录。
- **记录格式**：可以序列化，供 `system_changes` 保存与恢复。
- **测试约束**：会修改系统设置的测试带构建标签 `sysproxy`，只在 CI 的 Runner 与测试机上运行，本机永远不运行。

### 3.2 接入核心（M3c-CC，Codex）

`packages/clientcore`：

- **何时设置**：连接成功后（进入 `connected`）设置系统代理，停止使用网络时恢复。
- **记录与崩溃恢复**：使用 `system_changes`。崩溃恢复在 `New` 中、在一切其他工作之前完成。
- **对外暴露**：经 `port` 的新增部分（第 4 节）暴露系统代理的状态与开关。

### 3.3 CI 与全链路（M3c-CI，Claude）

- **CI**：
  - 在六个 Runner 上以 `-tags sysproxy` 运行平台层测试：设置 → 读回 → 强杀进程 → 再次启动 → 读回为原样。
  - Linux Runner 用 `dbus-run-session`。
- **测试机**：在真实 GNOME 会话中运行同一组测试，以及经 `port.Core` 的全链路：
  1. 连接后 GNOME 代理指向内核端口；
  2. 用遵循 GNOME 代理的程序实测出口；
  3. 断开后恢复；
  4. 强杀客户端后下次启动恢复。
- **人工验收清单**：KDE、macOS、Windows 上真实应用（浏览器）是否经过代理。

### 3.4 报告（M3c-RP，Claude）

交付报告 `docs/m3c/report.md` 与人工验收清单。

## 4. 接口扩展（`port`，批准前写好并经独立审查与交叉核对）

只增加，不修改已有内容。权威文本是 `apps/desktop/port` 中的注释，此处为摘要：

- **`Snapshot.SystemProxy`**（`SystemProxyState`）：
  - `Enabled`：偏好"连接时设置系统代理"，默认开启，重启后保留；
  - `Status`：`off`（未设置）、`applied`（已指向内核端口）、`unsupported`（如非 GNOME、KDE 的 Linux 桌面）、`failed`（设置或恢复失败）、`changed`（被他人改动）；
  - `Address`：已设置时为 `127.0.0.1:<端口>`；
  - `Problem`：不支持、失败、被改动时的说明。
- **何时设置与恢复**：首次进入 `connected` 时设置，`reconnecting` 期间与切换分配时保持（端口不变），离开这两个状态时恢复，不论原因（断开、关闭、登出、失败、配置失效、会话结束、被吊销或被封禁等）。
- **先后顺序**（测试的同步点）：`Connect` 在系统代理设置完成或失败之后才返回，快照也在那之后才显示 `connected`；离开时先恢复系统代理再停止内核，`Disconnect`、`Close` 在恢复完成后才返回；核心自行转换时，快照中的新状态在写入系统之后才出现。
- **设置失败不使连接失败**：内核与本机端口照常工作，偏好不变，状态为 `failed`（已恢复改动了的部分）；不自动重试，下次连接或再次开启时重试；离开连接状态后变为 `off`。
- **被他人改动的检测**：设置后按真实时间（不是注入时钟）至少每 30 秒读回一次，恢复前再读一次；读取失败只记录，不算改动；被改动的那条不再管，其余各条照常检查与恢复。
- **`Core.SetSystemProxyEnabled(ctx, bool)`**：保存偏好（每个安装一个，任何会话状态都可调用）并立即生效：连接中开启即设置（状态为 `failed` 或 `changed` 时也重新设置，这是用户的明确选择），关闭即恢复；正在连接时以进入 `connected` 时的值为准；其他状态只保存，关闭时顺带重试恢复失败的记录。关闭后只走本机端口，界面可复制环境变量（M3 决定 9）。设置或恢复的失败写在快照中，不作为返回错误。
- **`Options.ManageSystemProxy`**：见第 2 节"只由桌面程序管理"。
- **新的 `ProblemCode`**：`system_proxy_unsupported`、`system_proxy_set`、`system_proxy_restore`、`system_proxy_changed`。

在 `Core` 上新增方法后，`packages/clientcore` 要到 M3c-CC 实现该方法才能再次编译；M3c-SP 的检查只涉及 `packages/sysproxy`。

## 5. 需要产品经理决定的问题（附建议）

| # | 问题 | 建议 |
|---|---|---|
| 1 | macOS 修改系统代理可能需要管理员授权。普通程序没有 helper 时，`networksetup` 也许会要求输入密码。 | **批准前先在 GitHub 的 macOS Runner 上实测**：在功能分支上临时加一个只做这项实测的工作流，用后删除（推送功能分支已获授权）。<br>- **不需要授权**：按上表实现。<br>- **需要授权**：macOS 的系统代理推迟到 M4 的 helper；M3 的 macOS 版只提供本机端口与可复制的环境变量，界面说明原因。实测结果出来后再请您确认。<br><br>**实测结果（2026-12-05，GitHub 运行 47482574248，提交 92aa5d1）：不需要授权，按上表实现。**<br>- 环境：`macos-15`（arm64，macOS 15.8.2）与 `macos-15-intel`（x86_64，macOS 15.7.9），即 DevKit CI 的两个 macOS 目标；Runner 用户 `runner` 属于 `admin` 组。<br>- 不用 sudo、标准输入为空（无法输入密码）时，`networksetup -setwebproxy`、`-setsecurewebproxy`、`-setsocksfirewallproxy`、`-setproxybypassdomains` 与各 `...state off` 的退出码全部为 0。<br>- `scutil --proxy`（应用实际读取的设置）读回 HTTP、HTTPS、SOCKS 均为 `127.0.0.1:17890` 且已启用，例外列表与写入一致；关闭后读回均为未启用。<br>- 授权规则 `system.preferences.network`：`class user`、`group admin`、`shared true`。<br>- **因此**：非管理员用户可能被拒绝，客户端报告"设置失败"并给出说明，不弹窗、不重试；真实桌面会话与非管理员账号列入人工验收清单。<br>- **注意**：两台 Runner 原有例外列表为 `*.local`、`169.254/16`，实测脚本用 `Empty` 关闭后没有还原它。实现必须按"先记录再修改"还原记录下来的原值，平台层测试须逐项核对。 |
| 2 | 在测试机的真实 GNOME 会话中运行会修改 GNOME 代理设置的测试 | **同意**。<br>- 修改方式与暂停 Clash Verge 时相同（用户级 `gsettings`），测试结束无论成败都恢复，并读回核对。<br>- 测试期间 Clash Verge 照旧暂停。<br>- 本机永远不运行这类测试。 |
| 3 | M3 计划中的"macOS 与 Windows 的速率计数"（网卡计数） | **不做**。界面的实时速率改用内核的流量数据（`port.Traffic`，M3b 已提供，三平台一致），它就是经代理的流量，比网卡总流量更准确。M0 的 Linux 网卡计数在 M3d 中移除。 |
| 4 | 连接期间用户或其他程序（例如另一个代理软件）改了系统代理 | **不抢回、不覆盖**。<br>- 快照显示"系统代理已被其他程序修改"，界面提示用户；<br>- 断开时不恢复这一项，以免覆盖对方的设置。 |
| 5 | 例外列表 | 按第 2 节的共同规则，不提供自定义例外（M4 可加）。 |

## 6. 任务与顺序

| 任务 | 负责 | 依赖 | 写入路径 |
|---|---|---|---|
| M3c-SP 平台层 | Codex | — | `packages/sysproxy` |
| M3c-CC 接入核心 | Codex | SP | `packages/clientcore` |
| M3c-CI CI 与全链路 | Claude | CC | `ci`、`tests/e2e/client/chain` |
| M3c-RP 报告 | Claude | CI | `docs/m3c` |

**批准前由主控完成**：
- macOS 实测（决定 1，已完成，临时工作流已删除）；
- `port` 扩展与 `packages/sysproxy` 的空骨架；
- 测试平台中修改 GNOME 代理的部分（已完成）：`stack.py` 在暂停前记录 `org.gnome.system.proxy` 及其子项的全部设置，结束时逐项写回并整体读回核对（不一致即失败）；测试进程获得 GNOME 会话的 D-Bus 地址与 `XDG_CURRENT_DESKTOP`；新增 `--tags`（例如 `--tags sysproxy`）。在测试机上实测：修改 4 项后恢复，16 项读回与原样一致，Clash Verge 的 TUN 恢复；
- 独立审查与"计划—任务文字—接口"交叉核对；
- `plan.json`。

## 7. 验收条件（草案）

1. **平台层**：在 CI 的六个 Runner 与测试机上，以下流程逐项读回一致：
   1. 设置；
   2. 读回指向内核端口，例外列表完整；
   3. 恢复后与原样完全一致（macOS 按第 2 节的恢复语义）；
   4. 强杀后再次启动恢复。

   macOS 已按决定 1 的实测纳入（CI 的两个 macOS Runner）。
2. **只恢复自己的修改**：被他人改动的那条记录整条不被覆盖，快照给出说明；恢复失败时记录保留并在下次重试（有测试）。例外列表与第 2 节表中该平台的写法逐项一致。
3. **核心与全链路（测试机真实 GNOME 会话，`ManageSystemProxy` 为真）**：
   1. `Connect` 返回时 GNOME 代理已指向内核端口，例外含管理接口主机；遵循 GNOME 代理的程序（GLib 的代理解析器）实测出口与期望一致，管理接口主机直连；
   2. 切换分配时保持；断开、关闭、登出、账号禁用、租约到期后恢复原样；
   3. 强杀客户端后下次启动恢复；
   4. 关闭偏好后连接不修改系统代理；连接中关闭立即恢复、再开启立即设置；
   5. 设置失败（例如测试中让 gsettings 不可用）时连接照常、状态为 `failed`；
   6. `ManageSystemProxy` 为假时连接不读写系统代理（M3b 的全部测试即如此）。
4. **不支持的桌面**：报告"不支持"，不做任何修改（有测试）。
5. **回归**：M3b 及此前全部验收测试仍通过；本机不运行任何修改系统设置的测试。
6. **CI**：六个目标全部成功。
7. **人工验收清单**：列出 KDE、macOS、Windows 上真实应用经过代理的检查步骤，由产品经理或运维执行。

## 8. 约束

- 与此前相同：真实实现、真实测试、不使用 Mock；只推送功能分支。
- 本机永远不修改系统代理。
- 测试机只在测试期间修改用户级设置，测试后恢复并读回。
- 客户端与测试机上不使用 sudo，不安装系统服务。例外：GitHub CI 的 Linux Runner 可在 `ci/devkit_setup.py` 中用 `sudo apt-get` 安装 dconf 与 GNOME 设置模式（Runner 是一次性的）。
