# Mihomo 集成方案

> 状态：**已确认（2026-12-01，产品经理按建议确认）**。基于 Mihomo v1.19.34 官方文档；标"需实测"的在 M0 验证。

## 1. 集成形态

- **独立子进程**：客户端启动官方未修改的 Mihomo 二进制，通过其本机控制接口管理。不以 Go 库方式链接（GPL-3.0，见 `03-architecture.md` ADR-01）。
- **两种运行方式**：

| 模式 | 谁拉起内核 | 权限 | 里程碑 |
|---|---|---|---|
| 系统代理模式 | 客户端主进程 | 普通用户 | M3 |
| TUN 模式 | 特权系统服务 helper | 管理员 / root | M4 |

## 2. 内核分发与完整性

- 每个客户端版本**内置**对应平台与架构的内核，并在构建时把内核的 SHA256 写入客户端内置清单。启动前校验哈希，不匹配则拒绝启动。
- Mihomo 官方 Release 不提供校验文件或签名，只有 GitHub 的资产摘要。因此由我方在构建流水线中固定版本与哈希，随客户端一起签名分发。
- 内核在线升级（P1）：服务端只登记版本元数据；升级清单由离线私钥签名；客户端验签 + 校验哈希 + 防降级后替换，保留上一版本用于回滚。
- 禁止使用 Mihomo 自带的 `/upgrade`、`/restart` 接口；该 API 没有关闭开关，靠控制通道的访问控制保证只有客户端能调用。
- 随安装包附 GPL-3.0 许可证文本和对应版本源码的获取方式。

## 3. 控制通道

| 平台 | 通道 | 访问控制 |
|---|---|---|
| macOS / Linux | `external-controller-unix`（Unix Domain Socket） | 该通道**不校验 secret**，且 socket 默认权限为 0666。因此 socket 放在仅当前用户可进入的 0700 私有目录中 |
| Windows | `external-controller-pipe`（命名管道） | 同样不校验 secret；通过 `LISTEN_NAMEDPIPE_SDDL` 限定为当前用户 SID（TUN 模式下限定为 helper 与当前用户） |
| 回退 | `127.0.0.1` 随机端口 + 每次启动随机生成的 secret | 仅在上述通道不可用时使用；关闭 CORS，不启用 external-ui |

任何情况下控制接口都不监听非回环地址。验收测试会断言：无 secret 的 TCP 请求被拒；带浏览器 `Origin` 的请求被拒；socket 目录对其他用户不可访问。

## 4. 配置生成

```
签名配置包 (结构化 JSON)
   │ 验签、检查用户/设备/版本/过期时间
   ▼
白名单生成器 (packages/mihomo)  ── 只输出允许的字段
   ▼
config.yaml (0600, 私有目录)
   │ mihomo -t 校验
   ▼
PUT /configs 热加载
```

- 客户端从不把服务端的原始文本当作 Mihomo 配置加载。生成器只认识固定的字段集合：代理节点、代理组、DNS、分流规则、TUN 参数、入站端口。
- 不生成的内容：`proxy-providers` / `rule-providers` 的外部 URL、`external-ui`、脚本、任意外部下载地址。规则集由平台托管并签名后随配置包下发（P1）。
- 配置文件含代理凭据，权限 0600；断开连接且未开启自动连接时删除。

### 4.1 生成内容要点

| 部分 | 设计 |
|---|---|
| 代理节点 | 每个已分配 IP 对应一个节点，名称用稳定的内部 ID |
| 代理组 | 一个 `select` 组，成员为用户的已分配 IP；**不使用** `url-test` / `fallback`，保证专属 IP 不会被自动切换 |
| 规则 | 管理 API 主机名 → `DIRECT`（置顶）；出口探测主机名 → 代理；其余按模式：规则 / 全局 / 直连 |
| DNS | 默认 `fake-ip` + `respect-rules`，DNS 请求随规则走代理；`dns.ipv6` 按策略 |
| IPv6 | 节点不支持 IPv6 时关闭 `ipv6`，避免 IPv6 绕过代理 |
| 入站 | `mixed-port` 绑定 `127.0.0.1` 的随机端口 |
| TUN（M4） | 显式指定 `stack`，开启 `auto-route`、`strict-route`、`dns-hijack`。M4b 起由 helper 生成：`include-uid` 只接管登记用户（单用户电脑上加系统解析器）；DNS 固定 `redir-host` 与 `respect-rules`（覆盖策略的 `enhanced_mode` 并记日志）；sniffer 按域名匹配规则；不开本机监听；固定路由表 2042、规则 9041/9042（`packages/contracts/helper/README.md`） |
| 进程规则（M4） | `PROCESS-NAME` / `PROCESS-PATH`，`find-process-mode: strict` |

## 5. 生命周期与状态机

```
未连接 ─连接→ 正在连接 ─成功→ 已连接 ─断开→ 正在断开 → 未连接
                 │失败             │内核退出/节点不可用
                 ▼                 ▼
              连接失败          正在重连 ─超过次数→ 连接失败
已连接/正在重连 ──严格模式且隧道不可用──→ 流量阻断
任意状态 ──配置验签失败/授权撤销/租约到期──→ 配置已失效
```

- **启动**：校验内核哈希 → 生成配置 → `-t` 校验 → 启动进程 → 等待控制接口就绪（`/version`）→ 设置系统代理 → 触发出口 IP 检测。
- **监控**：监视进程退出；订阅 `/traffic`、`/connections`、`/logs`。
- **异常恢复**：内核意外退出时自动重启，次数与间隔有上限；超过后进入"连接失败"并恢复系统代理设置。
- **热更新**：新配置先 `-t` 校验，再 `PUT /configs`；加载失败或加载后连接验证失败，回滚到上一份已知可用配置。
- **停止**：恢复系统代理 → 关闭连接 → 结束进程 → 清理配置文件。
- **残留清理**：客户端记录"已修改的系统设置"日志；下次启动时若发现上次未正常退出，先恢复再继续。

## 6. 用到的控制接口

| 用途 | 接口 |
|---|---|
| 就绪与版本 | `GET /version` |
| 加载配置 | `PUT /configs?force=true` |
| 切换 IP | `PUT /proxies/{组名}` |
| 延迟检测 | `GET /proxies/{name}/delay` |
| 实时速率 | `/traffic`（流式） |
| 活跃连接与流量路径 | `/connections`（流式），`DELETE /connections` |
| 日志 | `/logs?format=structured` |
| DNS 检测 | `GET /dns/query` |

"未预期直连流量"的检测方式：读取 `/connections` 中每条连接的出站链，除白名单（管理 API、局域网）外出现 `DIRECT` 即记为未预期直连。

## 7. 协议支持

首版：VLESS、VMess、Trojan、Shadowsocks、SOCKS5、HTTP/HTTPS——Mihomo 均支持。Hysteria2、TUIC、WireGuard 内核已支持，产品侧列为 P2。REALITY、XTLS Vision、SS2022 等子特性在 M0 的协议矩阵测试中逐项验证后再承诺。

## 8. 自动化验收

在 Linux 开发机上，用真实 Mihomo 二进制（非 Mock）即可验证：

- 配置生成的快照测试 + `mihomo -t` 校验。
- 进程生命周期：启动、就绪、强杀后自动恢复、停止后无残留进程。
- 热更新失败回滚：下发非法配置后，内核仍运行旧配置。
- 控制通道访问控制。
- 各协议经 Mihomo → 3x-ui 管理的 Xray 的真实连通（Docker 中）。

系统代理设置与恢复、TUN、三平台权限行为需要原生 Runner 或真机验证。
