# M4b-FKcc 排查与验证

基线为 `19a3bc8`。改动只涉及 clientcore，未改 port 或 API，未增加连接重试。

## Windows 上出口验证前的失败

run 52584025478 第 2 次尝试只记录了 `CONNECT_FAILED`。旧版 `runConnect` 将问题放在 `port.Error.Problem`，但 `Error()` 只打印代码和非空 Message。无法从这一行反推当时失败的步骤。以下是能从代码确认的竞争路径，历史运行的归因仍待验证。

- 基线 `connection.go` 的 `validate` 把预检产生的 mixed 和 DNS 端口写回启动配置。`../mihomo/config.go:394` 的 `availablePort` 以端口 0 申请 TCP 监听，检查 UDP 后关闭二者。此时端口已可再次分配。随后有两轮哈希和配置检查。只去掉预检回写仍留下 `../mihomo/manager.go` 的 `start → stage → launch` 中从选端口到进程实际绑定的间隔。
- 如果 DNS 监听失败，`Manager.ready` 的 TCP 探测可能在 8 秒就绪期限内一直失败。混合端口只核对配置值，未在就绪阶段验证 SOCKS 握手，因此还可能在 `establish` 失败。两条路径都早于 HTTP 出口探测。
- 现在 `validate` 按值接收配置。Windows 的 `launch` 在进入 StartBinary 前从 32768–49151 中随机选出两个不同的、TCP 和 UDP 均可用的端口。`listenerPorts` 保留显式值。即使在内核校验期间有其他出站连接使用 [Windows 默认动态端口池](https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/default-dynamic-port-range-tcpip-chang) 49152–65535，也不会拿到这两个端口。手工调整的动态范围和其他进程主动指定相同端口仍可能冲突。跨进程原子移交监听套接字超出本任务范围。
- 第一轮调用 `Disconnect` 等待 `a.done` 并返回清理错误。`finish` 在 `stopManager` 后才关闭该通道。若第一轮清理失败，原测试会先在 `must(t, c.Disconnect(...))` 失败。新增断言检查每次取消后没有待清理的 manager。手动时钟在两轮取消期间都没有推进，内核就绪与 TLS 建连用真实时间，健康检查在连接成功后才启动。
- `TestLaunchAfterValidationPortsTaken` 在预检后实际占住两个端口直到启动结束。对照步骤向旧地址执行生产代码的 `establish`，要求竞争方收到 SOCKS 5 握手且建连返回 node_unreachable。随后启动真实内核并要求建连成功。非 Windows 机器额外执行 Windows 选端口分支，使用真实的回环 TCP 和 UDP 套接字。它能验证端口选择与内核启动之间的衔接，不能模拟 Windows 网络栈。`TestWindowsListenerPortsDuringStaging` 控制可用候选，核对生成器保留非动态端口和重连地址。失败消息区分清理、内核校验、启动、SOCKS 和 TLS 阶段，完整性错误与快照一致。

## 403 与关闭事件

旧代码在取 probe 配置之后才订阅事件。另一个窗口是服务端已接受订阅，但响应头还在途中，此时 Channel 还没有变成 events。并发 403 会取消流，晚到的成功响应还会被代际检查丢弃。关闭事件按契约不回放。

现在先订阅，再取 probe。403 立即阻止会话，在途和已打开的原流都受原有两秒期限约束。只有同一 worker、紧邻的阻止代际、匹配的事件类型才能通过 `awaitingBlock` 和 `finishSync`，替换阻止对象并发送变更通知。同步 worker 结束前会取消流并等待两秒期限对应的 goroutine 退出。未收到事件时原因仍为空。未建立订阅前已经发生的停用无法从 403 恢复原因。

## checks-2.log 中的过期竞态

第二次检查的 DevKit 日志开头记录了 `go -C packages/clientcore vet ./...` 退出码 0。Linux 测试机上 `root.test` 退出码 0，包括 `TestLaunchAfterValidationPortsTaken`、`TestConnectCancellationAndHealthMonitor` 和 `TestWindowsListenerPortsDuringStaging`。失败项为 `internal/client/stack_test.go:478` 的 `TestSessionErrorsAndRotation/expired`，期望 SERVICE_EXPIRED，得到 NOT_SIGNED_IN。

这个测试没有启动同步 worker。它把到期时间设为服务端 Date 加一秒，再用 Fetch 检查。GET /config 与 POST /config/ack 分别鉴权。若 GET 成功、回执时过期，`authorized → handle → blockFromResponse` 清除会话，原 `ack` 仅记录警告，Fetch 返回成功。下一次 Fetch 在本地检查登录状态就返回 NOT_SIGNED_IN。现在发出回执的 Fetch 会返回导致会话退出已登录状态的错误。普通回执投递失败仍只记录警告，旧会话的迟到响应也不会覆盖新会话。

新增 `TestFetchSessionEndsAtAck` 使用有效签名配置，强制第二个请求在 applied 回执时收到错误。修复前 SERVICE_EXPIRED 与 ACCOUNT_DISABLED 两例都错误地返回 nil。修复后原调用返回对应错误，清除配置和刷新令牌，阻止原因保持 nil。503 对照组保留有效配置。原 stack 测试及其断言未改动。

## 第三次检查与本轮增量

`checks-3.log` 第 1–4 行记录了 `go -C packages/clientcore vet ./...` 退出码 0。第 355、380、382 行记录 Linux 测试机上两个测试二进制合计 82 项通过、退出码 0。包括 `TestSessionErrorsAndRotation/expired`、`TestConnectCancellationAndHealthMonitor` 和 `TestFetchSessionEndsAtAck`。这份日志对应上一候选 `1fed250`，早于本轮对照测试、稳定性测试和定时器收尾改动。

批准的 stack 脚本把编译好的测试二进制送到测试机，使用 `-test.count=1`。本轮新增两个 stack 测试，各自启动一次当前测试二进制，以 Go 的 `-test.count` 在同一子进程内重复独立场景。原全量测试照常执行，使用真实账号的场景不重复消费账号。子进程使用 `-test.failfast`，遇到失败即停止并把失败传回父测试。详细命令和输出由父测试记录。

- `TestOfflineStability` 运行三轮连接取消、两种启动选端口路径、离线过期与 403 后关闭事件测试。
- `TestSessionStability` 运行十轮在途订阅和回执竞态测试。

## 本轮检查

以下命令在 packages/clientcore 下使用可写的临时 Go 缓存执行。每行通过的命令退出码均为 0。

| 命令 | 结果 |
| --- | --- |
| `go vet ./...` 和 `go vet -tags stack ./...` | 通过 |
| `GOOS=windows GOARCH=amd64 go test -c -o /tmp/fkcc-win.test.exe .` | 交叉编译通过，未在 Windows 执行 |
| `go test -count=20 ./internal/client` | 通过，4.676s |
| `go test -race -count=10 -run 'Test(FetchSessionEndsAtAck\|ForbiddenWhileOpeningStream\|WindowsListenerPortsDuringStaging\|ConnectionFailures\|DisconnectDuringEachStep)$' ./...` | 两包通过，9.395s 和 4.163s |
| `go test -tags stack -run ^TestSessionStability$ ./internal/client` | 十轮通过，1.401s，未连接测试栈 |
| `go test -count=3 ./...` | 根包 httptest 监听被沙箱拒绝，internal/client 通过 |

仓库根目录执行指定的 stack.py 检查时，stack.lock 所在目录只读，未启动测试栈。未取得沙箱外执行权限。本轮未在本地执行成功的项目包括全包重复、TestOfflineStability、Windows 原生测试与 TestApp 第 6 步。
