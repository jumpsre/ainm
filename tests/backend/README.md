# 3x-ui v3.4.2 与 v3.12.0 后端集成验证

在仓库根目录运行以下命令。需要 Go、Docker 守护进程访问权限，以及所需的锁定镜像。夹具优先复用本机镜像，缺少镜像时需要联网拉取。镜像拉取或容器启动失败时测试会失败。

```sh
go -C tests/backend test -count=1 -v ./...
```

## 面板同步

`TestPanelSync` 使用真实 PostgreSQL、API 进程和 3x-ui，通过记录代理核对连接器的请求。3.12.0 的运维操作使用独立管理令牌，平台使用 `node-sync` 令牌读取版本、入站和客户端。3.4.2 的两方共用一个无范围令牌，记录代理只接收平台的读取请求。断言覆盖登记、同步、状态变化、调度、停机、只读保护和机密处理。宿主端口仅绑定回环地址。

`TestUnsupportedPanelVersion` 另起锁定摘要的 3.11.0 容器验证登记拒绝。`TestPanelTraffic` 向容器内的回显服务传输超过配额的真实流量，两个版本均验证回显。3.4.2 使用面板新建的数据库，经 `inbounds/add` 和 `clients/add` 创建计量用的入站和账号。若回显成功后 30 秒内客户端仍无计数，测试日志记录原因，只略过依赖计量的断言，并继续验证禁用和回收。有计数时须验证字节数和 `depleted` 状态。3.12.0 始终执行全部断言。M0 上游写操作与存量连接的历史测量见 [能力矩阵](../../docs/m0/capability-matrix.md)。

## Mihomo 与 Xray 协议互通矩阵

单独运行矩阵可用 `go -C tests/backend test -count=1 -v -run '^TestProtocolMatrix$' ./...`。需要 Linux amd64 或 arm64。管理器使用锁定 SHA256 的 Mihomo v1.19.34 发布包，先读取用户测试缓存，缺失时下载。

八行分别覆盖 VLESS TCP、WS、REALITY+Vision，VMess TCP、WS，Trojan TLS，以及 Shadowsocks 的 aes-128-gcm 与 2022-blake3-aes-128-gcm。每行在独立面板容器中创建带客户端的入站，回读客户端绑定，然后通过 Mihomo 的本机 TCP 入站发送 32 KiB 随机数据。隧道指定该行的代理为唯一出口，目标是容器内的回环回显服务。Trojan 使用临时证书并校验指纹，REALITY 启用 X25519MLKEM768 混合密钥交换并使用容器内独立的 TLS 目标，SS2022 使用独立的服务端和客户端密钥。

详细输出包含数据比对结果和汇总表。单行回显失败会使该子测试失败。若公共夹具启动失败，汇总表各行均记为“不通过”，具体原因见首条错误；这种结果不能用于判断协议兼容性。
