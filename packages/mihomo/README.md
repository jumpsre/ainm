# Mihomo 内核接口

## 生成与启动

将已验签配置包的分配解码为 `[]mihomo.Allocation`，将策略的 `Mode`、`IPv6`、`DNS`、`Rules` 和控制面的 `APIHosts`、`ProbeHost` 填入 `mihomo.Config`。将用户当前选择的分配 ID 填入 `Selected`。每个节点的名称就是分配 ID，单选组名为常量 `mihomo.Group`。

`Generate(cfg)` 返回的 `Generated` 包含实际的 `MixedPort` 和 `DNSPort`。输入端口为零时，生成器在 IPv4 回环地址选择可用端口。需要预先生成时，可将这两个结果填回启动配置。`Generated.JSON()` 可读取生成内容，其中含有明文节点凭据。生成器、启动与热更新均可用 `errors.Is(err, mihomo.ErrConfigGenerate)` 识别应向上层报告为 `ProblemConfigGenerate` 的错误，包括 GEOIP 策略。

Linux helper 在每次启动和热更新时设置 `Config.TUN = &mihomo.TUNOptions{RegisteredUID: uid, ResolverUID: resolverUID}`。UID 取自本地登记与账户检查，`ResolverUID` 为 `nil` 时仅接管登记用户。TUN 形式的两个返回端口均为零。生成器解析并固定节点地址，校验 DNS 上游，并将管理 API 解析出的每个地址加入路由排除列表。三种策略模式都由内核的 `rule` 模式执行，`MATCH` 实现默认代理或直连，从而在全局和直连策略下也能执行 IPv6 拒绝规则。优先级 9041 的 DNS 路由规则由 helper 安装。

`StartBinary(ctx, opts, cfg)` 接收 `Options.Binary` 和 `Options.SHA256`（可执行文件的十六进制小写摘要）。调用方应提供自己控制的可执行文件路径。`Options.DataDir` 是已存在的数据目录，为空时使用系统临时目录。每个实例新建仅当前用户可访问的运行目录。启动时先校验摘要并运行 `-t`，再校验摘要并启动进程，确认版本、模式、监听器和选择项，再同步应用同一份配置并复核结果。内核继承调用方的 `SSL_CERT_FILE`。

### 就绪条件（v1.19.34）

[控制器在首次应用配置前启动](https://github.com/MetaCubeX/mihomo/blob/0455d0d28c4526937380505153e65a843d8612e8/hub/hub.go#L54-L65)。[ApplyConfig](https://github.com/MetaCubeX/mihomo/blob/0455d0d28c4526937380505153e65a843d8612e8/hub/executor/executor.go#L84-L120) 更新监听器后还要加载 provider、执行 GC，才调用 OnRunning。此时之前的 [Inner 状态只允许内部连接](https://github.com/MetaCubeX/mihomo/blob/0455d0d28c4526937380505153e65a843d8612e8/tunnel/tunnel.go#L270-L273)。

系统代理和 TUN 启动及自动重启时，先确认首次应用已走到监听器更新，再发送一次 [PUT /configs?force=true](https://github.com/MetaCubeX/mihomo/blob/0455d0d28c4526937380505153e65a843d8612e8/hub/route/configs.go#L452-L454)。该请求同步调用同一互斥锁保护的 ApplyConfig，因而会等首次应用结束，并在本次 OnRunning 之后返回。启动为此多应用一次配置，沿用 8 秒启动期限。重载和回滚直接使用各自的同步 PUT。三条路径均在响应成功后复核就绪条件。升级内核时应复核上述顺序和互斥范围。

`TestKernelDuringProviderInit` 仅在测试中向生成结果加入回环 HTTP provider。启动和重载都等到 provider 请求挂起且控制器配置请求已发出，确认 Manager 尚未返回，再放行 provider，要求首次经 mixed 的 GET 得到目标服务的 204。

`StartupLog()` 返回最近一次启动的标准输出和错误输出摘要。每行最多处理前 4096 字节，只保留最后 32 行匹配的固定事件和错误短语，丢弃节点、凭据、路径等动态内容。启动及 `-t` 失败时错误附带可用摘要。就绪后停止收集，仍排空管道。

独立的归档入口 `Unpack(ctx, cache, dir)` 读取当前平台锁定的官方归档，校验后解压到调用方准备好的空私有目录，返回可执行文件路径。`Start(ctx, cache, cfg)` 将归档解压到实例目录并启动。缓存布局为 `<cache>/v1.19.34/<官方文件名>`。空缓存路径优先采用 `AINM_MIHOMO_CACHE`，其次为用户缓存中的 `ainm-test/mihomo`。设置该环境变量后，缺少归档即返回错误。其余环境缺少归档时可从官方发布页下载。

## 生命周期与恢复记录

`StartBinary` 的上下文约束启动操作。成功后由调用方负责 `Stop()`。它取消重启等待、结束子进程、等待回收并删除实例拥有的文件，包括因 Unix socket 路径过长而单独创建的短路径目录。macOS 与 Linux 使用 Unix socket。Windows 使用命名管道，其访问控制表仅允许当前进程用户的 SID。

`Options.Notify` 同步接收有序的 `Event`。在回调中记录元数据或将事件排入调用方队列，然后返回。需要调用 Manager 的操作应在回调返回后执行。

| Kind | 时机与字段 |
| --- | --- |
| started | 每次子进程启动成功，含 PID、Binary 绝对路径和 ConfigPath，可登记到 system_changes。首次 Attempt 为 0。 |
| config-applied | 切换节点或热更新提交了新文件，更新当前进程的配置路径记录。 |
| exited | 子进程意外退出，含退出进程的 PID 和 Wait 错误。 |
| restarting | 即将等待退避时间，Attempt 从 1 开始计数。 |
| restarted | 重启后的版本、配置及选中项已经确认。 |
| exhausted | 时间窗口内预算耗尽，含最近的错误。调用方仍须 Stop。 |

默认预算为一分钟内三次，依次等待 100ms、300ms 和一秒。可将策略的 reconnect.max_attempts 与 backoff_seconds 转成 `RestartPolicy.MaxAttempts` 和 `Backoff`（time.Duration 切片）。后续次数重复最后一个退避值。MaxAttempts 为零时，首次意外退出即通知预算耗尽。可指定 `Window` 长度，零值采用一分钟。`Options.Clock` 控制预算窗口与退避计时。版本探测、DNS 和控制 I/O 使用真实超时。

`Reload(ctx, cfg)` 复用当前两个端口。传入已选分配，或将 Selected 留空以延续选择。配置文件先以 0600 暂存，通过 `-t` 后交给控制器。控制器应用或就绪检查失败时，恢复上次提交的文件和选择项。恢复无法确认时，监督器从已提交的文件重启。`Select(ctx, id)` 提交新的选择，重启沿用该分配。global 模式的配置将 GLOBAL 的唯一成员设为 PROXY，PROXY 的首项是当前分配。首次启动、自动重启和热更新都由内核从文件初始化这两层选择，就绪检查只读回选中项。

## 诊断与控制

- `MixedAddress()` 返回可供 HTTP 或 SOCKS 客户端使用的回环 host:port。`DNSAddress()` 返回 DNS 监听地址。
- `Connections(ctx)` 返回快照。每条连接含 ID、Metadata 的 Network、Host、DestinationIP 和 DestinationPort（内核使用十进制字符串），以及 Chains、Rule、RulePayload、Start、Upload、Download。域名经节点解析时，本地目的 IP 可为空。
- `StreamConnections`、`StreamTraffic` 和 `StreamLogs` 在私有控制通道上读取 WebSocket 数据。传入上下文与消费回调；函数阻塞到上下文取消、回调返回错误或传输结束。流量 Up/Down 单位为字节每秒。日志提供 Time、Level、Message 和结构化键值 Fields。持久化前由调用方脱敏。
- `CloseConnection(ctx, id)` 关闭指定活跃连接。`Delay(ctx, id, probeURL, timeout)` 使用该分配通过节点请求探测 URL，返回 time.Duration。
- `QueryDNS(ctx, name, "A")` 与 `QueryDNS(ctx, name, "AAAA")` 通过实例的 dns.listen 以 TCP 查询，返回内核实际应答中的 IP。无相应类型记录时返回空列表。

`errors.Is(err, mihomo.ErrIntegrity)` 标识归档或可执行文件摘要不匹配。`errors.Is(err, mihomo.ErrConfigKernelReject)` 标识内核拒绝候选配置。这两个错误分别对应 `ProblemKernelIntegrity` 与 `ProblemConfigKernelReject`。
