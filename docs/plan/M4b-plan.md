# M4a 与 M4b 计划：保护能力第一步——文档修订、helper 契约、Linux helper 与 TUN 模式

> 状态：已批准（第 3 版，已按架构与安全两轮独立审查修订）。产品经理 2026-12-14："批准 M4b，决定 7 选 A"。
> 修订（2026-12-14，feature `M4b2`）：M4b-HP 发现契约无法表达带端口的测速地址，产品经理同意加 `StartCoreParams.probe_port`（契约 1.0.1-m4b）；feature `M4b` 废弃，M4b-MH 已合入（0ac5fcf）不再重做，其余任务原样转入 `M4b2`（D-025）。
> 修订（2026-12-29，feature `M4b3`）：原测试机 192.168.0.108 停用（产品经理："192.168.0.108 这个不用了"），改用两台公网测试机（产品经理："按这个分工继续"）；第 6 节 E2E 与第 8 节随之修订（D-026）。HP、CC、SH、PK、UI 已在 `M4b2` 合入，不重做；`M4b3` 只含 E2E 与 RP。
> 修订（2026-12-29，feature `M4b4`）：E2E 在测试机发现 helper 停止内核后留下路由规则（内核被 SIGKILL，清理只认表 2042 或 `ainm0`，留下 IPv6 `unreachable` 等规则），以及设置页顶栏透明、滚动时与内容重叠；Windows 节点访问不了 Ubuntu 公网地址，探测服务无法放在 Ubuntu。产品经理 2026-12-29："批准 M4b4，按 B"。新增 M4b-HPfix（Codex）与 M4b-UIfix（Claude），探测服务改用 `https://ipinfo.io/`，契约 README 的"Lifetime"说明随之修订（消息格式不变，版本不变）（D-027）。`M4b3` 废弃，E2E 与 RP 转入 `M4b4`。
> 修订（2026-12-29，feature `M4b5`）：E2E 在测试机发现决定 7 A 未生效：systemd-resolved 向挂在 eth0 上的上游发查询时套接字绑定 eth0，绕过 9041 规则，域名查询明文走物理网卡。产品经理 2026-12-29："批准 M4b5"。新增 M4b-DNSfix（Codex）：解析器进隧道时由 helper 经 systemd-resolved 把 `ainm0` 设为全部查询的去处（DNS 地址由内核接管，路由域 `~.`），契约 README 决定 7 说明随之修订（消息格式与版本不变）（D-028）。HPfix、UIfix 已在 `M4b4` 合入；`M4b4` 废弃，E2E 与 RP 转入 `M4b5`。
> 修订（2026-12-29，feature `M4b6`）：M4b5 的任务全部合入，最终验证中 `tests/backend` 全部通过但用时 634 秒，超过 `go test` 默认 10 分钟时限（开发机虚拟机整体变慢约 1.5 倍，M3n 时 420 秒；M4b 未改后端）。产品经理 2026-12-29："批准"。该检查加 `-timeout 30m`，测试内容不变；只含一个任务 M4b-RP2，在报告中补记此修订（D-029）。
> 修订（2026-12-29，feature `M4b7`）：M4b6 本地最终验证通过，首次 GitHub CI（run 52518189538）中 helper 特权测试失败于测试脚本本身：命名空间里以 `systemd-resolve` 身份启动的 systemd-resolved 无法再丢弃权限而退出；arm64 上 systemd 安装后立即检查 `/run/ainm` 的时序问题。产品经理 2026-12-29："批准 M4b7"。新增 M4b-PVfix（Codex）修 `apps/helper/testdata/privileged.py`，验证内容不减（D-030）。
> 修订（2026-12-30，feature `M4b8`）：M4b7 本地最终验证通过，第二次 GitHub CI（run 52539151711）中 systemd 安装测试与 TUN 主体都通过，两个 Linux 平台都失败于"内网解析器"一项：登记用户发往 10.77.0.1:53 的查询没有进隧道。原因是产品缺陷：9041 规则查的表 2042 是内核的表，不含被排除的内网网段，查询落回主表从物理网卡发出（不用 systemd-resolved、DNS 指向家里路由器的系统单用户也会泄露）。产品经理 2026-12-30："好，继续"（答复 M4b8 提议）。新增 M4b-RTfix（Codex）：helper 自建表 2041，只含经 `ainm0` 的默认路由（IPv4 与 IPv6），9041 规则改查 2041；清理一并删除表 2041；特权测试补残留检查，脚本出错时输出子进程的错误输出。契约 README 随之修订（消息格式与版本不变）；M4b-RP3（Claude）在报告中补记 M4b7 与 M4b8（D-031）。
> 修订（2026-12-30，feature `M4b9`）：M4b8 本地最终验证通过，CI run 52584025478 四次尝试中 helper 特权测试在两个 Linux 平台上全部通过（D-031 已证明），但没有一次六个平台同时通过：macOS Runner 多次排不上，另有与 M4b8 无关的偶发失败——管理后台浏览器测试的颜色对比度检查（两次，位置不同；列表刷新时行被调暗到 70% 不透明度，扫描恰在此时）、Windows 上 `TestConnectCancellationAndHealthMonitor`（CONNECT_FAILED 早于出口验证）、macOS arm64 上 `TestKernelDirect/management`（HTTP 502），以及本地见过的 TestApp 第 6 步（经 403 得知停用时没有原因）。产品经理 2026-12-30："批准 M4b9"。新增 M4b-FKweb（Claude）、M4b-FKcc（Codex）、M4b-FKdg（Codex）修偶发失败，检查项一项不少；M4b-RP4（Claude）报告补记（D-032）。
> 修订（2026-12-30，feature `M4b10`）：M4b9 中 FKweb、FKcc 已合入；FKdg 四次尝试未过审核——它查明 macOS arm64 上的 502 来自产品竞态：内核控制接口在初始化最后阶段（加载 provider 等，隧道仍只接受内部连接）就已能回答，`packages/mihomo` 的就绪检查（版本、模式、端口、节点选择）此时全部成立，第一次外来连接被关闭并映射为 502；修复要改 `packages/mihomo`，超出 FKdg 的写入范围。产品经理 2026-12-30："批准 M4b10"。新增 M4b-KRfix（Codex，`packages/mihomo`、`packages/diagnostics`）：内核完成初始化、接受外来连接后才算就绪，接出内核启动输出供失败诊断，系统代理与 TUN 两种模式都覆盖；M4b-RP4 转入 M4b10（D-033）。
> 依据：
> - 产品经理 2026-12-14："安装linux跟windows的先做"；"按推荐来，写 M4a 和 M4b 的计划"（六项决定，见第 2 节）；"测试机授权按推荐来"（第 8 节）。
> - 里程碑 `docs/plan/12-milestones.md` M4；ADR-02（`docs/architecture/03-architecture.md`）；TUN 设计（`04-mihomo-integration.md` 4.1、5）；`docs/contracts/09-api-contract.md` 第 5 节；`docs/security/11-security.md` 第 4、7、8 条。
> - 只读可行性评估（2026-12-14）：`apps/helper` 尚无代码；系统代理模式下内核以用户身份运行。

## 1. 目标与拆分

先做 Linux，再做 Windows，macOS 以后：

| 步骤 | 内容 | 本计划 |
|---|---|---|
| M4a | 文档修订：M4 前置条件、不签名时的调用方校验与残余风险、平台顺序 | 是（随本计划提交，无开发任务） |
| M4b | helper 通信契约；Linux helper（系统服务）；TUN 连接方式；服务的安装、更新与移除；界面 | 是 |
| M4c | Linux 严格保护：nftables 专属表、断开即阻断、恢复命令 | 否，另立计划 |
| M4d | Windows helper 与 TUN：服务、命名管道、wintun，标"实验性" | 否 |
| M4e | Windows 严格保护：WFP 持久过滤器，标"实验性" | 否 |

## 2. 已确认的决定（D-024）

1. 严格保护默认关闭，用户在设置里打开。M4b 不做严格保护。
2. 没有真机验证的 Windows TUN 与严格保护在界面标"实验性"，人工清单通过后去掉（M4d、M4e）。
3. 只在第一次开启 TUN（以后还有严格保护）时请求管理员权限，并说明原因；平时主程序不提权。
4. 移除服务时先恢复网络，再删除服务与程序；恢复失败就中止并提示。
5. TUN 与系统代理互斥：切换时先完全断开，再用新方式连接；helper 不可用时退回系统代理并提示。
6. M4 前置条件"签名证书"改为不签名（D-020），接受 Windows 上调用方校验较弱的风险。
7. **系统解析器是否进隧道：选 A**（产品经理 2026-12-14），见 4.1。只有一个普通用户的电脑进隧道，多用户电脑不进并提示。

## 3. M4a：文档修订（随本计划提交，已写好）

- `docs/plan/12-milestones.md` M4：前置条件改为不签名；平台顺序；M4a–M4e 拆分。
- `docs/architecture/03-architecture.md` ADR-02：补充不签名时的保护措施与残余风险。
- `docs/architecture/04-mihomo-integration.md` 4.1：补充 TUN 形式下的 DNS 设置（redir-host、respect-rules、sniffer）与解析器规则。
- `docs/security/11-security.md` 第 4 条：调用方校验改为对端 UID；写明残余风险。
- `docs/contracts/09-api-contract.md` 第 5 节：helper 操作集按 1.0.1-m4b 更新。
- `.ai/DECISIONS.md` D-024；`docs/design/10-ui-ux.md` 3.3 横幅与 3.8 连接方式。

## 4. M4b 设计

### 4.1 组成与安全取舍

```
桌面程序（用户身份）──helper IPC（/run/ainm/helper.sock，一行一个 JSON）──▶ ainm-helper（root，systemd 服务）
                                                                            │ 生成配置、校验、拉起、经内部控制接口操作
                                                                            ▼
                                                                    Mihomo 内核（TUN 网卡 ainm0）
```

- **ainm-helper：** 新的 Go 程序（`apps/helper`），只有 Linux 版，内嵌与桌面程序相同版本的 Mihomo 内核。Linux 安装包因此大约多出 10 MB。随包分发的内核仍是未修改的 Mihomo，许可证处理同 ADR-01，GPL 审查一并覆盖。
- **用户程序不直接访问内核。** 测速、切换 IP、速率、连接列表和日志都经 helper 的固定操作完成，内核的控制接口只在 helper 的私有目录里。契约见 `packages/contracts/helper/`。
- **只接管登记用户的流量。** TUN 使用 `include-uid`，其他本地用户和系统服务的流量不进隧道。
- **域名查询（决定 7，已选 A）。** 应用查域名通常交给系统解析器 systemd-resolved，而它是整台电脑共用的，不属于任何用户。有三种做法：
  - **A（已选）：** 电脑上只有一个普通用户（UID 1000–59999、有登录 shell）时，把解析器也放进隧道，用户的域名查询不会泄露给宽带运营商；有多个普通用户时不放进去，设置页和 DNS 诊断都提示"域名查询未经过代理"。由 helper 每次 `StartCore` 时自动判断，调用方不能指定。
  - **B：** 总是放进去。缺点是多用户电脑上其他用户的域名查询也会经过登记用户的节点，查询的域名还会出现在登记用户的连接列表里。
  - **C：** 总是不放进去。缺点是用户的域名查询总是走本地网络，DNS 诊断会报"未经过代理"。
- **DNS 设置：**
  - TUN 下固定用 `redir-host` 加 `respect-rules`，上游查询也经节点发出；
  - 应答是真实地址，隧道外的用户和系统服务照常可用；
  - 打开 sniffer，按 HTTP、TLS 的域名匹配规则。
  - 发往内网解析器（例如家里的路由器）的 53 端口查询，由 helper 加的专用规则（优先级 9041）引入隧道：规则查 helper 自建的表 2041（只有经 `ainm0` 的默认路由），而不是内核的表 2042，因为表 2042 不含被排除的内网网段（M4b8，D-031）。
  - 系统用 systemd-resolved 时（M4b5，D-028）：它向挂在物理网卡上的上游发查询会绑定该网卡，绕过路由规则；所以解析器进隧道时，helper 经 systemd-resolved 给 `ainm0` 设一个由内核接管的 DNS 地址和路由域 `~.`，让全部查询经 `ainm0` 发出；断开时恢复（网卡删除后设置随之消失）。没有 systemd-resolved 的系统只靠 9041 规则。
- **IPv6：** 隧道总是接管该用户的 IPv6。策略禁用 IPv6 时，内核拒绝 IPv6 连接和 AAAA 应答，IPv6 流量不会绕过隧道。
- **helper 不验证配置包签名。** 服务器公钥由每台客户端分别确认和固定，helper 拿不到可信的公钥；配置包签名照旧由桌面程序验证。helper 这一侧靠以下措施保护：
  - 白名单生成器；
  - 拒绝回环、内网和元数据地址的节点；
  - 不开本机监听端口；
  - 只服务登记用户；
  - 内核随桌面程序的连接一起停止。
- **残余风险（写入 ADR-02 与 11-security 第 4 条）：**
  - 同一用户下的恶意程序可以调用这些操作，把该用户自己的流量和 DNS 引到它指定的节点。效果和它改系统代理相当，只是还会覆盖不读系统代理的程序。
  - tar.gz 安装时，同一用户下的恶意程序可能在管理员授权之前替换随包的 helper。deb 安装没有这个问题，见 4.2。
  - 解析器在隧道里时（决定 7 的 A 或 B），系统服务的域名查询也经过登记用户的节点。A 只在单用户电脑上这样做，那些系统服务本来就属于这位用户。

### 4.2 安装、更新与移除（Linux）

- **安装：** 用户第一次选择"全局接管（TUN）"时，界面先说明需要管理员授权，用户点"安装服务"后执行 `pkexec <随包 helper> install --user <UID> --sha256 <构建时写入的哈希>`。
  - deb：随包 helper 在 `/opt/<slug>/`，属主是 root，被替换的风险由文件属主排除。
  - tar.gz：随包 helper 在用户目录，`--sha256` 只能发现文件损坏，挡不住替换（残余风险）。界面在安装说明里建议使用 deb。
  - install 的完整步骤见契约 README。要点：
    - 以 `PKEXEC_UID` 为准登记用户；
    - 拒绝符号链接和非 root 属主的目录；
    - 只读取一次自身文件，计算哈希与复制用同一个文件描述符；
    - 原子替换；
    - `helper.json` 记录哈希。
- **systemd 单元**，以下每一项都要在验收中核对：
  - 运行方式：`Type=simple`，`Restart=on-failure`；
  - 目录：`RuntimeDirectory=ainm`（0755）、`StateDirectory=ainm`（0700）、`UMask=0077`；
  - 文件系统与权限：`ProtectSystem=strict`、`ProtectHome=yes`、`PrivateTmp=yes`、`NoNewPrivileges=yes`；
  - 能力：`CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW`；
  - 设备：`DevicePolicy=closed`、`DeviceAllow=/dev/net/tun rw`；
  - 内核与命名空间：`ProtectKernelModules=yes`、`ProtectControlGroups=yes`、`RestrictNamespaces=yes`、`LockPersonality=yes`、`SystemCallArchitectures=native`；
  - 地址族与系统调用：`RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK`、`SystemCallFilter=@system-service @network-io`；
  - 资源：`TasksMax=128`、`MemoryMax=512M`，具体数值由 HP 实测后确定。

  如果 Mihomo 的 TUN 在某一项下不能工作，由 M4b-HP 在报告中给出实测依据后再放宽，不能悄悄删掉。
- **更新：** helper 的 `Status` 报告的版本或协议与桌面程序内置的不一致时，界面显示"需要更新服务"，经同一流程重新安装。
- **移除：** 设置里"移除服务"会执行 `pkexec /usr/lib/ainm/ainm-helper uninstall`，先恢复网络，失败则中止（决定 4）。
  - deb 的 `prerm` 只在 `remove` 或 `purge` 时调用 `uninstall`，升级时不调用。如果打包工具 MyGo 不支持维护脚本，M4b-SH 在报告和卸载说明中写明"卸载前先在设置中移除服务"。
- **离线恢复：** root 在终端执行 `ainm-helper restore`。只删除本产品的网卡和 2041、2042 路由表（2041 自 M4b8 起，D-031），以及优先级 9041–9052 内的全部规则（IPv4 与 IPv6，M4b4 起不论形式，D-027），不清空其他路由。

### 4.3 helper IPC 契约（批准前写好并经独立审核）

- 权威文本是 `packages/contracts/helper/helper-ipc.schema.json`（JSON Schema 2020-12，已用样例实例校验），说明在同目录的 `README.md`。
- **通道与防护：**
  - 连接建立时就核对对端 UID，不是登记用户立即断开；
  - 最多 4 个连接；
  - 单行最长 1 MiB，必须在 10 秒内收完；
  - 改变状态的操作串行执行；
  - 频率限制：每分钟 `StartCore` 10 次、`Delay` 60 次、`Connections` 和 `Logs` 各 120 次；
  - 响应也不超过 1 MiB。
- **地址检查：**
  - 节点和 DNS 服务器都必须是公网地址，回环、内网、链路本地、组播和元数据地址一律拒绝；
  - 节点主机名由 helper 解析一次，配置里改用解析出的地址，`sni` 保留原名；
  - DoH 地址只允许 `/dns-query` 路径。
- **日志：** 只保留 info 及以上级别；入库前把凭据和 REALITY 密钥替换为 `***`。
- **操作：**
  - `Status`、`StartCore`、`StopCore`、`RestoreNetwork`；
  - `ApplyPolicy`，M4c 实现，M4b 返回 `not_available`；
  - TUN 模式下代替内核控制接口的 `Select`、`Delay`、`Traffic`、`Connections`、`CloseConnections`、`DNSSeen`、`Logs`。`Delay` 的测试地址由 helper 用配置包的 `probe_host` 与 `probe_port`（`egress_url` 的端口，缺省 443）拼成 `https://<probe_host>[:<probe_port>]/`，与系统代理模式一致；`DNSSeen` 回答内核是否解析过某个域名，供 DNS 诊断使用。
- **生命周期：** 内核属于最后一次调用 `StartCore` 的连接。这个连接一断开，即桌面程序退出、崩溃或用户注销，helper 就停掉内核并删除网卡、路由和规则。离线租约因此不会被绕过。
- **TUN 配置：**
  - 网卡 `ainm0`，`stack: mixed`；
  - `auto-route`、`auto-detect-interface`、`strict-route` 打开；
  - 固定路由表 2042、规则优先级 9042，解析器规则优先级 9041（查 helper 自建的表 2041，M4b8）；
  - `dns-hijack: any:53`，`include-uid` 见 4.1；
  - 不开 `mixed-port` 和 DNS 监听，`find-process-mode: off`，`auto-redirect: false`；
  - `respect-rules` 需要的 `proxy-server-nameserver` 由生成器给出，取策略的 nameserver；
  - 局域网、回环和管理 API 不进隧道。
- **GEOIP：** 与系统代理模式一致，生成器拒绝 GEOIP 规则。这样也避免 root 内核去下载地理数据文件。

### 4.4 客户端核心（`packages/clientcore`）

- **两种连接方式：** `system_proxy`（现状）和 `tun`。选择存为偏好。已连接时切换，先完全断开，再用新方式连接。
- **TUN 下连接：**
  1. 调用 `Status`：服务就绪且版本、协议一致，才继续；
  2. 从已验签的配置包整理出 `StartCoreParams`，调用 `StartCore`，连接保持打开；
  3. 速率、连接列表、日志、测速、切换 IP 都改走 helper 的操作；
  4. 不设置系统代理，`LocalProxy` 为空（界面不显示本机代理端口和复制环境变量）；
  5. 出口 IP 检测照旧，经隧道访问探测服务；
  6. DNS 诊断在 TUN 下的做法：经系统解析器查询一个每次唯一的测试域名，再用 helper 的 `DNSSeen` 确认内核解析过它；没有解析过就报 `dns_not_proxied`。
- **实现方式：** 现在核心和诊断都直接使用具体的 `*mihomo.Manager`，以及本机的 SOCKS、HTTP、DNS 端口。M4b-CC 要抽出一个"内核后端"接口，把系统代理和 TUN 两种实现放在它后面。`packages/diagnostics` 一并改造，所以列入 CC 的写入路径。改动量中到大。
- **断开、退出、重连：**
  - 断开或退出：`StopCore`，并关闭连接；
  - 内核意外退出：helper 报 `failed`，核心按现有重连规则再次 `StartCore`。
- **退回与失败：**
  - helper 未安装、不可用或版本不符时，连接退回系统代理，并提示 `helper_unavailable`；
  - helper 已就绪但 `StartCore` 失败时，不退回，按连接失败处理：连接状态为失败，`Connection` 的问题和 `Helper.Problem` 都是 `tun_failed`。理由：用户明确选择了 TUN，不能悄悄换成较弱的方式。
- **安装与移除：** 经 `Options.Helper.Elevate` 完成（默认用 pkexec）。用户取消授权时返回 `ErrHelperCancelled`，其他失败返回 `ErrHelperFailed`，并在 `Helper.Problem` 给出原因。开发构建没有随包 helper（`Options.Helper` 为零值），状态为 `unsupported`。

### 4.5 `port` 扩展（只增加，不修改；已写好，待独立审核）

- **方法：** `SetConnectionMode`、`InstallHelper`、`UninstallHelper`。
- **快照：** `Snapshot.ConnectionMode` 是用户的选择，`Snapshot.ActiveMode` 是实际生效的方式，`Snapshot.Helper` 是 `{State, Version, Problem}`。
- **类型：**
  - `ConnectionMode`：`system_proxy`、`tun`；
  - `HelperStatus`：`unsupported`、`not_installed`、`outdated`、`ready`、`unavailable`。
- **选项：** `Options.Helper`，包含 `Path`、`SHA256`、`Version`、`Socket`，以及测试注入用的 `Elevate`。
- **新问题码：** `helper_unavailable`、`helper_install`、`helper_uninstall`、`tun_failed`。
- **新错误码：** `HELPER_CANCELLED`、`HELPER_FAILED`。
- **批准时同一次提交还包括：**
  - `clientcore` 的占位实现：返回"暂不支持"；
  - 界面层的码表登记和中英文文案；
  - 空的 `apps/helper` 模块与 `go.work` 条目。

  这样批准时整个仓库能编译，现有测试全部通过（已在本机核对：clientcore 与 desktop 都通过 `go vet`，`internal/view`、`internal/ui` 的测试也通过）。

### 4.6 界面（`apps/desktop`）

按 `docs/design/10-ui-ux.md` 3.8 和 3.3 新增的条目实现：
- 设置 › 通用 › 连接方式；
- 安装服务对话框；
- 服务状态、更新与移除；
- "已退回系统代理"横幅；
- 主控制台显示当前连接方式。

中英文和三种主题都要覆盖；读屏名称完整。

### 4.7 打包与 CI

- **打包：**
  - 只有 Linux 的 deb 和 tar.gz 带 `ainm-helper`，其他平台不带；
  - 桌面程序在构建时写入随包 helper 的文件名、哈希和版本：M4b-SH 在 `internal/shell` 定义构建变量，运行时按 `os.Executable` 所在目录拼出路径，再传给 `Options.Helper`；M4b-PK 在打包脚本里用 `-ldflags` 填入；
  - helper 的内核用 `go:embed` 嵌入，只在构建标签 `ainm_kernel` 下生效：PK 在 `apps/helper` 的临时副本里放入内核文件，带上这个标签构建，不弄脏工作树；
  - 开发构建没有这个标签，helper 照样能编译，`StartCore` 返回 `not_available`，测试用注入的内核路径。
- **CI（`ci/gochecks.py`，沿用系统代理平台测试的做法）：**
  - 带 `helper` 构建标签的特权测试，只在 GitHub 托管的 linux-amd64、linux-arm64 Runner 上运行。做法是先编译测试二进制，再用 `sudo` 执行，因为直接 `sudo go test` 会丢失 Go 的 PATH，GOCACHE 也会变成 root 所有。
  - 脚本只在 `GITHUB_ACTIONS=true` 且 `RUNNER_ENVIRONMENT=github-hosted` 时运行这些测试，其他环境一律拒绝，确保开发机上从不运行；
  - helper 的 Linux 专用代码用构建标签隔开，其他平台只编译不运行；`ci/devkit_checks.py` 和 `test_ci.py` 的模块清单同步更新。
- **特权测试的隔离：**
  - TUN 相关测试在独立的网络命名空间里用 `ip netns exec` 直接运行 helper；
  - 只有安装和卸载测试经过 systemd，而且不启动内核，不碰 Runner 自身的网络。

## 5. 任务与顺序

| 任务 | 负责 | 写入路径 | 依赖 |
|---|---|---|---|
| M4b-MH 生成器的 TUN 形式：include-uid、DNS 设置、IPv6、无监听、固定路由表与规则、地址检查、排除地址 | Codex | `packages/mihomo` | — |
| M4b-HP helper：IPC 服务、生命周期、限速与脱敏、install/uninstall/restore、单元测试与特权测试代码 | Codex | `apps/helper` | MH |
| M4b-CC 客户端核心与诊断：内核后端接口、连接方式、helper 客户端（用替身开发）、Elevate、退回与失败、TUN 下的诊断 | Codex | `packages/clientcore`、`packages/diagnostics` | MH |
| M4b-SH 桌面壳：构建变量与 `Options.Helper`、deb 维护脚本或说明 | Claude | `apps/desktop/main.go`、`app.go`、`mygo.json`、`resources`、`internal/shell` 及其测试 | CC |
| M4b-PK 打包与 CI：带标签构建 helper 并嵌入内核、Linux 包带 helper、写入哈希、CI 跑特权测试、模块清单 | Claude | `ci` | HP、SH |
| M4b-UI 界面：连接方式、服务对话框、状态与移除、横幅、截图 | Claude | `apps/desktop/internal/view`、`apps/desktop/internal/ui` | CC |
| M4b-E2E 测试机全链路：新脚本 `tests/e2e/client/tun.py` 与说明 | Claude | `tests/e2e/client/tun.py`、`tests/e2e/client/TUN.md` | PK、UI（M4b4 起：HPfix、UIfix） |
| M4b-HPfix（M4b4）停止内核先 SIGTERM、限时等待再强杀；清理改为删除优先级 9041–9052 的全部规则（IPv4 与 IPv6）；特权测试补残留检查 | Codex | `apps/helper`、`packages/mihomo` | — |
| M4b-UIfix（M4b4）设置页等滚动页面的顶栏改为不透明 | Claude | `apps/desktop/internal/ui`、`apps/desktop/internal/view` | — |
| M4b-DNSfix（M4b5）解析器进隧道时经 systemd-resolved 把 `ainm0` 设为全部查询的去处；单元与特权测试 | Codex | `apps/helper`、`packages/mihomo` | — |
| M4b-RTfix（M4b8）9041 规则改查 helper 自建的表 2041（经 `ainm0` 的默认路由）；清理删除表 2041；特权测试补残留检查并输出子进程错误 | Codex | `apps/helper` | — |
| M4b-RP3（M4b8）报告补记 M4b7 与 M4b8 | Claude | `docs/m4b` | RTfix |
| M4b-FKweb（M4b9）管理后台浏览器测试的无障碍扫描等列表与动画静止后再扫 | Claude | `tests/e2e/web` | — |
| M4b-FKcc（M4b9）客户端核心：Windows 上连接取消测试的偶发失败；经 403 得知停用时补上原因 | Codex | `packages/clientcore` | — |
| M4b-FKdg（M4b9）诊断：macOS arm64 上 `TestKernelDirect/management` 的 502 | Codex | `packages/diagnostics` | — |
| M4b-KRfix（M4b10）内核完成初始化后才算就绪；接出内核启动输出（代替未合入的 FKdg） | Codex | `packages/mihomo`、`packages/diagnostics` | — |
| M4b-RP4（M4b9，M4b10 起）报告补记 M4b9 与 M4b10 | Claude | `docs/m4b` | FKweb、FKcc、KRfix |
| M4b-RP 报告与人工清单 | Claude | `docs/m4b` | E2E |

- `tests/e2e/client/stack.py` 已冻结，不改动。
- **本地检查不跑特权测试。** HP 在本地只跑非特权测试，netlink 和 systemd 用替身。特权测试作为整个 feature 的 CI 门禁（第 6 节末尾），不作为任何单个任务的验收项。

## 6. 验收

- **MH：** TUN 形式的单元测试覆盖：
  - include-uid，以及解析器进不进隧道两种情况；redir-host、respect-rules、sniffer；
  - 策略禁用 IPv6 时拒绝 IPv6；
  - DNS 服务器的地址检查与 DoH 路径；
  - 没有 `mixed-port` 和 DNS 监听，`find-process-mode: off`；
  - 固定的路由表与规则优先级，排除地址包含 `::1/128`；
  - 回环、内网、链路本地、组播、未指定地址和元数据地址的节点被拒；
  - GEOIP 被拒；`ws_host` 和 `sni` 格式校验；
  - 系统代理形式的现有测试全部通过。
- **HPfix（M4b4）：**
  - 停止内核（`StopCore`、连接断开、`RestoreNetwork`、helper 退出）先发 SIGTERM，等待至多 5 秒让内核自行清理，超时才强杀；有单元测试（替身进程忽略 SIGTERM 时仍能在限时内强杀）；
  - 清理（启动时、内核意外退出后、`StopCore`、`RestoreNetwork`、`restore`、卸载）删除优先级 9041–9052 内的全部规则，IPv4 与 IPv6 都删，不论形式（`goto`、`nop`、`unreachable`、`suppress_prefixlength` 等）；这一段是产品专用的；有单元测试（替身 netlink 列出 E2E 实测到的残留规则形式）；
  - 特权测试补充：`StopCore`、强杀内核、`RestoreNetwork`、卸载之后，IPv4 与 IPv6 在 9041–9052 都没有规则；连续两次 `StartCore`/`StopCore` 后规则不累积；
  - HP 原有本地检查全部通过。
- **DNSfix（M4b5）：**
  - 解析器进隧道且系统运行 systemd-resolved 时，内核起来后 helper 给 `ainm0` 设 DNS 地址（经 `ainm0` 路由、由内核 `dns-hijack` 接管，不是网卡自身地址）、路由域 `~.` 与 default-route；解析器不进隧道时不设；
  - `StopCore`、连接断开、内核意外退出、`RestoreNetwork`、`restore` 后 `ainm0` 不再带这些设置，系统 DNS 恢复原状；设置失败时 `StartCore` 失败并清理（不留"以为进了隧道其实没进"的状态）；
  - 没有 systemd-resolved 时保持只用 9041 规则，`resolver_in_tunnel` 语义不变；
  - 单元测试用替身（不碰真实 resolvectl/D-Bus）；特权测试补充：在命名空间里让解析器的套接字绑定物理网卡，登记用户的查询仍不以明文出现在物理网卡上（运行器有 systemd-resolved 时也验证经 resolved 的路径）；
  - HP 与 MH 原有测试全部通过。
- **RTfix（M4b8）：**
  - 内核起来、`ainm0` 启用后，helper 在表 2041 加经 `ainm0` 的默认路由（IPv4 与 IPv6）；9041 规则（udp 与 tcp 的 53 端口，IPv4 与 IPv6）查表 2041；
  - 清理（启动时、内核意外退出后、`StopCore`、连接断开、`RestoreNetwork`、`restore`、卸载）删除表 2041 的全部路由；表不存在不算错误；
  - 单元测试用替身（不碰真实 netlink）覆盖规则所查的表与清理；
  - 特权测试：内网解析器一项（登记用户发往 10.77.0.1:53 的查询进隧道、由内核回答）通过；停止、强杀、`RestoreNetwork`、卸载之后 IPv4 与 IPv6 的表 2041 都为空；脚本里的子进程失败时输出其标准输出与错误输出；
  - HP 原有本地检查全部通过。
- **偶发失败（M4b9）：** 找到并消除原因，不靠放宽断言、删检查、加重试掩盖；修后用重复运行证明（本地能复现的平台）：
  - FKweb：`scan()` 在列表不忙（无 `aria-busy`、无进度条）且页面动画结束后再扫描；扫描范围与规则不变；
  - FKcc：`TestConnectCancellationAndHealthMonitor` 在 Windows 上失败的原因查明并修复（产品或测试，按实际原因）；经 403 得知停用、而事件流随后送来 `account.disabled` 时，阻止页显示原因（`port.AccountBlock.Reason` 的说明不变：事件始终没到时仍为 nil）；有单元测试复现竞态；
  - FKdg：`TestKernelDirect/management` 返回 502 的原因查明并修复；
  - KRfix（M4b10）：`Manager` 的启动与重载在内核完成初始化、隧道接受外来连接之后才返回成功（系统代理与 TUN 两种形式）；有对照测试证明人为延长初始化时不再出现 502；内核启动阶段的输出被接出，失败时可用于诊断；生成器与现有测试全部通过；
  - 特权测试与 CI 六个平台由 feature 级 CI 门禁证明。
- **UIfix（M4b4）：** 设置页（及其他可滚动页面）顶栏有不透明背景，滚动时内容不从顶栏后透出；界面测试或截图在 960×690 下证明。
- **HP，本地（非特权）：**
  - schema 的正反例：未知字段、缺参数、超长、`selected` 不在列表里；
  - 帧在 10 秒内没收完、连接数超限；
  - 非登记 UID 在 accept 时就被断开（用替身对端凭据）；
  - 生命周期：发起 `StartCore` 的连接断开后停止内核（用替身内核）；
  - install 的路径检查：符号链接、非 root 属主、`PKEXEC_UID` 不一致都被拒（在临时根目录下做）；
  - systemd 单元文本包含 4.2 列出的每一项。
- **HP，本地补充：**
  - 解析器判断（单个或多个普通用户）、限速、日志脱敏、`DNSSeen` 都有单元测试；
  - 特权测试代码在 `helper` 标签下能编译（`go vet -tags helper`）；
  - Windows、macOS 目标能编译；
  - 不带 `helper` 标签的测试只用替身，不碰真实的 netlink 和 systemctl（有防护测试）；
  - `go.mod` 用 replace 引用仓库内的 `packages/mihomo`，`GOWORK=off` 时也能构建。
- **CI 门禁（feature 级，CI 的两个 Linux Runner 运行 `helper` 标签的特权测试，全部通过才算交付）：**
  - 在独立网络命名空间里，用测试配置启动内核：
    - `ainm0` 出现；
    - 登记用户经隧道访问测试服务，出口等于预期节点；
    - 另一个 UID 的流量不进隧道，在 strict-route 下仍能上网；
    - 解析器放在内网地址时，登记用户的 53 端口查询也被引入隧道，在物理网卡上抓不到这些查询；
    - 策略禁用 IPv6 时，登记用户的 IPv6 连接不会直连；
  - `Select`、`Delay`、`Traffic`、`Connections`、`Logs` 都可用；
  - `StopCore` 和 `RestoreNetwork` 之后，路由表、规则和网卡与启动前一致；
  - 强杀内核后状态变为 `failed`，残留被清理；强杀 helper 后重新启动时清理残留；
  - 经 systemd 安装后，单元、文件属主与权限正确；卸载后不留单元、文件、网卡、路由表或规则。
- **CC：**
  - 切换连接方式时先断开再连接；
  - helper 不可用时退回系统代理，`ActiveMode` 和 `Problem` 正确；
  - `StartCore` 失败时不退回，连接失败，提示 `tun_failed`；
  - 内核后端接口：现有系统代理路径的全部测试照常通过；TUN 路径用 helper 替身测试连接、重连、切换 IP、测速、速率、连接列表；
  - 诊断：TUN 下的出口检测和 DNS 检测（解析器进或不进隧道两种）用替身测试；
  - 用户取消授权返回 `ErrHelperCancelled`，用 `Elevate` 替身测；
  - TUN 下 `LocalProxy` 为空；
  - 现有核心测试全部通过。
- **SH：**
  - 构建变量为空时（开发构建）`Options.Helper` 为零值，有测试；
  - 构建变量有值时，按 `os.Executable` 所在目录找到随包 helper（构建变量只写文件名，deb 和 tar.gz 用同一个二进制），有测试；
  - deb 的维护脚本按 4.2 处理，或写明 MyGo 不支持并补卸载说明。
- **PK：**
  - 打包脚本的测试覆盖：只有 Linux 包带 helper，其他平台不带；带 `ainm_kernel` 标签在临时副本中构建 helper，不弄脏工作树；哈希、版本、文件名写入桌面程序，并与包内文件一致；
  - 检查脚本的测试覆盖：在 GitHub 托管的 Linux Runner 上，先编译特权测试二进制，再以 sudo 运行；其他环境拒绝运行；
  - 本地的 CI 脚本测试（`test_ci.py`）通过。
- **UI：**
  - 单元和界面测试覆盖：设置项在各个 `HelperStatus` 下的显示、安装对话框、取消授权不提示错误、移除前确认、横幅、主控制台的方式标识；
  - 中英文、三种主题的截图；读屏名称完整。
- **E2E**（第 8 节的测试机，真实 GNOME 会话；运行前后都核对测试机与节点的状态）：
  1. 准备：
     - 用 `ci/desktop.py linux-amd64` 打出的 deb，以 root `apt install` 正常安装（helper 随包在 `/opt/<slug>/`）；
     - Windows 节点上的 3x-ui 3.12（校验 SHA-256）按需安装，入站与客户由服务器同步，和真实部署一样；
     - 探测服务用 `https://ipinfo.io/`（M4b4，D-027）：同一专有网络内 Windows 节点访问不了 Ubuntu 的公网地址，探测服务不能放在 Ubuntu；ipinfo.io 返回含 `ip` 字段的 JSON，符合出口检测格式，已从节点实测返回节点公网 IP。不再需要测试 CA；`probe_port` 由 HP 与 CC 的单元测试覆盖；
  2. 以测试用户在 GNOME 会话里启动桌面程序，用界面"安装服务"（经 pkexec，授权见第 8 节）；
  3. 用 TUN 连接：
     - 不读系统代理的命令行程序，出口等于分配的 IP（Windows 节点的公网 IP）；
     - 只有一个普通用户时（决定 7 A）：解析器在隧道里，root 在 eth0 上抓包，测试域名的 DNS 查询不以明文离开本机；
     - 再加一个有登录 shell 的普通用户后重新连接：解析器不进隧道，界面和 DNS 诊断提示"域名查询未经过代理"；
     - 另一个本地用户的流量出口仍是 Ubuntu 自己的公网 IP；到开发机的 SSH 反向隧道不受影响；
  4. 切换到系统代理，再切回 TUN；
  5. 强杀桌面程序后，内核停止，路由和规则恢复；
  6. 界面"移除服务"后不留残余（单元、`/usr/lib/ainm`、`/etc/ainm`、`/var/lib/ainm`、`ainm0`、表 2042、规则 9041–9052），再 `apt remove` 卸载客户端；
  7. 全程有限时保底：超过 15 分钟没有完成，就自动执行 `restore`；整个运行限时 1800 秒；
  8. 界面操作由脚本模拟键鼠完成，每步截图存入运行目录；
  - 测试机没有 IPv6，IPv6 一项仍由 CI 特权测试覆盖。
- **报告：** 结果、截图，以及人工清单：Wayland 以外的桌面、休眠唤醒、真实重启、多用户机器。

## 7. 不做

- 严格保护（M4c）、Windows 与 macOS 的 helper（M4d、M4e、以后）、按应用代理、开机自动连接。
- 服务端接口不变。

## 8. 授权

1. **测试机（D-026，产品经理 2026-12-29 指定）：**
   - **Linux 客户端测试机** Ubuntu 24.04，47.96.142.70：
     - 装了 GNOME 桌面，测试用户 `ainm-tester`（UID 1000，无密码，自动登录 Xorg 会话：键鼠模拟和截图需要 Xorg；Wayland 列入人工清单）；
     - 主控以 root 密钥登录准备环境；客户端测试（`stack.py`）以 `ainm-tester` 登录；
     - polkit 规则（主控以 root 安装，交付后保留，规则全文见 `tests/e2e/client/TUN.md`）：只允许 `ainm-tester` 免密以 pkexec 运行 `/opt/<slug>/ainm-helper` 与 `/usr/lib/ainm/ainm-helper`。两处都由 root 拥有，测试用户无法替换，规则不让该用户获得其他 root 权限；
     - 原测试机上的 Clash Verge 暂停与恢复在这台机器上不适用（未安装），`stack.py` 照常记录与核对网络状态；
   - **临时测试节点** Windows Server 2022，118.31.65.98：
     - 主控以 Administrator 密钥 SSH 登录；3x-ui 面板只监听本机，服务器经 SSH 本地转发访问；节点入站用 9443 端口；
     - M4d 时改作 Windows 客户端测试机，节点移到 Ubuntu；
   - 阿里云主机访问不了自己的公网地址，所以节点、客户端、探测服务分在两台：客户端在 Ubuntu，流量经 Windows 节点出去，再访问 Ubuntu 上的探测服务；
   - 服务器（PostgreSQL、API）照旧在开发机的 Docker 里，经 SSH 反向隧道给 Ubuntu 用；
   - `tests/e2e/client/stack.py` 的默认测试机改为 `ainm-tester@47.96.142.70`（仍可用 `AINM_TEST_HOST` 指定）。
2. **批准时的授权范围：**
   - 运行计划中的本地测试；
   - 测试机上的全链路测试：会在 Ubuntu 上安装与卸载客户端 deb、安装与移除服务、临时信任测试 CA、增删测试用户；会在 Windows 节点上安装与配置 3x-ui；
   - 推送 GitHub CI，CI 的 Linux Runner 会以 sudo 运行特权测试；
   - 交付后快进 main。
   - 客户端新版本的 Release 发布另行授权。
