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
| Linux GNOME | 用户级 `gsettings`（`org.gnome.system.proxy` 的 mode、http、https、socks、ignore-hosts） | 普通用户 | 测试机的真实 GNOME 会话；CI 的 Linux Runner（`dbus-run-session` 中的 dconf） |
| Linux KDE | 用户级 `kioslaverc`（`kwriteconfig5/6`）并通知 KDE 重新读取 | 普通用户 | CI 的 Linux Runner 只能读回配置文件；KDE 程序是否生效列入人工验收 |
| Windows | 当前用户的 WinINet 设置（注册表 `Internet Settings` 的 ProxyEnable、ProxyServer、ProxyOverride）并通知系统设置已变 | 普通用户 | CI 的 Windows Runner（amd64、arm64）读回 |
| macOS | `networksetup` 设置每个已启用的网络服务的 HTTP、HTTPS、SOCKS 代理与例外 | 管理员组用户，不用 sudo、不弹密码（已实测，见第 5 节决定 1）；非管理员用户报告"设置失败" | CI 的 macOS Runner（amd64、arm64）读回 |

**共同规则**：

- **端口**：代理地址为内核的 `127.0.0.1:<mixed-port>`，HTTP、HTTPS 与 SOCKS 都指向它。
- **例外列表**（始终直连）：
  - `localhost`、`127.0.0.0/8`、`::1`；
  - 局域网与链路本地地址段；
  - `*.local`；
  - 配置包中的管理接口主机 `control_plane.api_hosts`。
- **先记录再修改**：修改之前，把修改前的完整设置写入 `system_changes`（每个平台、每个网络服务一条）。
- **只恢复自己的修改**：断开、退出、异常退出后的下次启动，都把系统代理恢复到记录的样子。恢复前先读当前设置：
  - 仍是本程序写入的值，才恢复；
  - 已被用户或其他程序改过，不覆盖，只记录日志并在快照中说明（见第 5 节决定 4）。
- **系统代理也是改动的一部分**：重连、热更新期间端口不变（M3b 已保证），系统代理不需要重写。进入"配置已失效""连接失败"、账号被禁用等停止使用网络的状态时，系统代理与内核一起恢复。

## 3. 范围

### 3.1 平台层（M3c-SP，Codex）

新模块 `packages/sysproxy`：

- **接口**：读取、设置、恢复系统代理，各平台各一个实现；用构建约束区分平台，不在运行时猜测。
- **Linux 桌面识别**：GNOME 或 KDE 按 `XDG_CURRENT_DESKTOP` 判断；两者都不是时报告"不支持"，不做任何修改。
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

只增加，不修改已有内容：

- **`Snapshot.SystemProxy`**：
  - 状态：未启用、已启用、不支持（如非 GNOME、KDE 的 Linux 桌面）、失败、被他人改动；
  - 当前写入的代理地址；
  - 失败或被改动的说明。
- **`Core.SetSystemProxyEnabled(ctx, bool)`**：
  - 偏好"连接时设置系统代理"，默认开启；
  - 关闭后只走本机端口，界面可复制环境变量（M3 决定 9）；
  - 连接中切换立即生效。
- **新的 `ProblemCode`**：设置失败、恢复失败、被他人改动。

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
| M3c-CI CI 与全链路 | Claude | CC | `ci`、`.github`（如需）、`tests/e2e/client/chain` |
| M3c-RP 报告 | Claude | CI | `docs/m3c` |

**批准前由主控完成**：
- macOS 实测（决定 1，已完成，临时工作流已删除）；
- `port` 扩展与 `packages/sysproxy` 的空骨架；
- 测试平台中修改 GNOME 代理的部分：恢复逻辑与读回，与 Clash Verge 的暂停相同；
- 独立审查与"计划—任务文字—接口"交叉核对；
- `plan.json`。

## 7. 验收条件（草案）

1. **平台层**：在 CI 的六个 Runner 与测试机上，以下流程逐项读回一致：
   1. 设置；
   2. 读回指向内核端口，例外列表完整；
   3. 恢复后与原样完全一致；
   4. 强杀后再次启动恢复。

   macOS 已按决定 1 的实测纳入（CI 的两个 macOS Runner）。
2. **只恢复自己的修改**：被他人改动的设置不被覆盖，快照给出说明（有测试）。
3. **全链路（测试机）**：经 `port.Core` 连接后，GNOME 代理指向内核端口，遵循系统代理的程序实测出口与期望一致；断开、账号禁用、租约到期后恢复；强杀客户端后下次启动恢复；关闭偏好后不修改系统代理。
4. **不支持的桌面**：报告"不支持"，不做任何修改（有测试）。
5. **回归**：M3b 及此前全部验收测试仍通过；本机不运行任何修改系统设置的测试。
6. **CI**：六个目标全部成功。
7. **人工验收清单**：列出 KDE、macOS、Windows 上真实应用经过代理的检查步骤，由产品经理或运维执行。

## 8. 约束

- 与此前相同：真实实现、真实测试、不使用 Mock；只推送功能分支。
- 本机永远不修改系统代理。
- 测试机只在测试期间修改用户级设置，测试后恢复并读回。
- 不使用 sudo，不安装系统服务。
