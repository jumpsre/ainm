# M4b 交付报告：helper 契约、Linux helper 与 TUN 模式

> **依据：**
> - 计划：`docs/plan/M4b-plan.md`，产品经理 2026-12-14 批准（"批准 M4b，决定 7 选 A"），后经四次修订（D-025 至 D-028）；
> - 契约：`packages/contracts/helper`（1.0.1-m4b）；决策：`.ai/DECISIONS.md` D-024 至 D-028。
>
> **写作时点：** 本报告写于最终验证与 GitHub CI 之前。第 4 节的 CI 特权测试是整个 feature 的交付门禁，写作时**尚未运行**，结果以 `devctl` 交付记录为准。
>
> **本报告依据的代码：** 集成后的提交 `34474e7`。E2E 结果和截图取自独立审核在候选提交 `bd048b3` 上的完整运行 `6e9b03eb38c7`（`PASSED`）；`bd048b3` 集成后即为 `34474e7`，两者的树相同。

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
| M4b-RP2 报告补记 M4b6 | Claude | 本提交 | M4b6 |

计划提交：`452fb0a`（M4b）、`71e7015`（M4b2）、`6f3f817`（M4b3）、`121f93e`（M4b4）、`e6f7734`（M4b5）、`396bb6d`（M4b6）。每个任务都经独立审核后合并。

## 2. 偏差与修订

| 修订 | 原因 | 处理 |
|---|---|---|
| M4b → M4b2（D-025） | 契约无法表达带端口的测速地址 | 契约 1.0.1-m4b 加 `StartCoreParams.probe_port` |
| M4b2 → M4b3（D-026） | 原测试机 192.168.0.108 停用 | 改用 Ubuntu 47.96.142.70（客户端）和 Windows 118.31.65.98（临时节点） |
| M4b3 → M4b4（D-027） | E2E 发现 helper 用 SIGKILL 停止内核，清理只认表 2042 或 `ainm0`，留下 `goto`、`nop` 和 IPv6 `unreachable` 规则（会断开所有用户的 IPv6，且每次连接累积）；设置页顶栏透明；同一专有网络内节点访问不了 Ubuntu 的公网地址 | HPfix：先 SIGTERM，最多等 5 秒再强杀，清理删除 9041–9052 的全部规则；UIfix；探测服务改用 `https://ipinfo.io/` |
| M4b4 → M4b5（D-028） | E2E 发现只有一个用户时 DNS 仍以明文走 eth0：systemd-resolved 把发往 eth0 上游的查询绑定到 eth0，绕过 9041 规则 | DNSfix：解析器进隧道时 helper 给 `ainm0` 设 DNS 地址 198.18.0.2、路由域 `~.` 和 default-route |
| M4b5 → M4b6（D-029） | 任务全部合入后，最终验证中 `tests/backend` 全部通过但用时 634 秒，超过 `go test` 默认 10 分钟时限。与 M3n（420 秒）逐项对比，几乎每个测试多约 6 秒，慢在共用准备步骤（PostgreSQL 初始化、编译与启动 API），CPU 基准慢约 1.5 倍；开发机是 VMware 虚拟机，宿主机繁忙时虚拟机内不显示 steal。M4b 未改后端 | 该检查加 `-timeout 30m`，测试内容不变；本报告补记此项（M4b-RP2） |

D-027 与 D-028 两项是 CI 特权测试漏掉的真实缺陷，都由测试机上的 E2E 发现。HPfix 和 DNSfix 都补了对应的特权测试。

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
- **写作时尚未运行**（见开头）。特权测试从不在开发机上运行。

## 5. 残余风险

- **E2E 单用户抓包的判别力（审核 P3）：** tcpdump 的错误输出被丢弃，抓包没有启动时计数也会是 0。同一次运行中两个用户的情形用同一机制抓到了 12 个包，可以作为正对照，所以本次结论成立。以后可以为单用户情形另加一个正对照。
- **systemd-resolved 的设置依赖 `resolvectl` 与 `busctl`：** 不存在 systemd-resolved 时退回只用 9041 规则；系统里有 resolved 但调用失败时，`StartCore` 失败而不是静默降级。
- **严格保护未做（M4c）：** 内核没有运行时流量直连。
- **测试机没有 IPv6：** IPv6 只由 CI 特权测试覆盖。
- **开发机性能波动：** 后端集成测试的时长随开发机虚拟机的可用 CPU 波动（420 秒到 634 秒）；时限放宽到 30 分钟后仍有余量，但持续变慢会拖长每次最终验证。

## 6. 未验证项与人工清单

- Wayland 会话（E2E 需要 Xorg 才能模拟键鼠和截图）；
- KDE 等 GNOME 以外的桌面；
- 休眠唤醒后的连接与规则；
- 真实重启后服务自启、残留清理；
- 实际有多个用户登录的机器（E2E 只增加了一个有登录 shell 的用户，没有让两人同时登录）；
- 使用 NetworkManager 自带 dnsmasq 或其他解析器、不用 systemd-resolved 的发行版；
- 家庭路由器作为内网解析器的真实网络（CI 在命名空间中覆盖）。
