# 客户端设计稿源文件（v3 与 M3d 补充）

产品经理已确认（v3：2026-12-02；M3d 补充：2026-12-05）。规范文字以 `docs/design/10-ui-ux.md` 第 2.2.1 节与第 3 节为准；这里的文件供实现时对照布局、间距与颜色。

- 来源：设计画布 https://claude.ai/artifact/C8V57sUDgfhhW1FqKcRpeN （页面"v3 定稿与管理后台"与"客户端 M3d 补充设计"）。
- 文件是画布的组件格式（`<x-dc>` 模板 + `renderVals()` 数据），不能单独在浏览器中打开；各变体文件只是用属性引用组件（如 `ConsoleOffline.dc.html` 引用 `Console.dc.html` 并设 `banner="offline"`）。
- 画布中的 IP、用户名与数字均为示例数据（文档保留网段）。
- 规范的优先级见 `10-ui-ux.md` 第 3 节开头：第 3 节（行为与例外，偏差列在 3.12）> 这里的文件（布局、间距、文案原文）；颜色以 2.2.1 为准。
- `Main`、`ClientDark`、`ClientDisconnected`、`ClientSwitch` 是 v3 早期稿，已被 M3d 补充设计取代（其中的严格模式、通知、"应用""保护"导航与"时间与地区""流量"卡片不再适用），只有出口 IP 下拉的样式仍有效。

| 文件 | 画布页 | 内容 |
|---|---|---|
| `ClientDark.dc.html` | v3 | 桌面客户端 · 已连接（文件内 dark=false，实为浅色；早期稿） |
| `ClientDisconnected.dc.html` | v3 | （早期稿）桌面客户端 · 未连接（灰色按钮） |
| `ClientSwitch.dc.html` | v3 | （早期稿）桌面客户端 · 点击节点名称切换出口 IP |
| `Main.dc.html` | v3 | （早期稿）桌面客户端 · 已连接（深色，默认） |
| `Blocked.dc.html` | m3d | 账号已停用（深色） |
| `BlockedLight.dc.html` | m3d | 服务已到期（浅色） |
| `Console.dc.html` | m3d | 已连接 · 系统代理已设置 |
| `ConsoleConfigInvalid.dc.html` | m3d | 配置已失效 |
| `ConsoleConnecting.dc.html` | m3d | 正在连接（第 2/4 步） |
| `ConsoleDisconnecting.dc.html` | m3d | 正在断开 |
| `ConsoleEnv.dc.html` | m3d | 命令行工具的代理环境变量 |
| `ConsoleFailed.dc.html` | m3d | 连接失败 |
| `ConsoleLight.dc.html` | m3d | 正在重连（浅色） |
| `ConsoleMismatch.dc.html` | m3d | 出口与期望不符 |
| `ConsoleNarrow.dc.html` | m3d | 最小窗口 960×640 |
| `ConsoleOffline.dc.html` | m3d | 离线横幅 |
| `ConsoleReconnecting.dc.html` | m3d | 正在重连 |
| `ConsoleRevoked.dc.html` | m3d | 正在使用的 IP 被回收 |
| `ConsoleSwitchConfirm.dc.html` | m3d | 切换 IP 确认框 |
| `ConsoleSysproxyChanged.dc.html` | m3d | 系统代理被其他程序修改（浅色） |
| `ConsoleSysproxyFailed.dc.html` | m3d | 系统代理设置失败 |
| `Diagnostics.dc.html` | m3d | 诊断中心 · 出口（深色） |
| `DiagnosticsDirect.dc.html` | m3d | 诊断中心 · 发现未预期直连 |
| `DiagnosticsLight.dc.html` | m3d | 诊断中心 · 出口（浅色） |
| `Login.dc.html` | m3d | 登录 · 默认（深色） |
| `LoginDeviceLimit.dc.html` | m3d | 登录 · 设备已达上限 |
| `LoginEnded.dc.html` | m3d | 登录 · 会话已结束，无凭据库 |
| `LoginLight.dc.html` | m3d | 登录 · 默认（浅色） |
| `LoginRateLimited.dc.html` | m3d | 登录 · 尝试过多 |
| `LoginTrust.dc.html` | m3d | 登录 · 高级选项与新服务器公钥确认 |
| `Logs.dc.html` | m3d | 日志（深色） |
| `LogsExport.dc.html` | m3d | 导出诊断报告预览 |
| `LogsLight.dc.html` | m3d | 日志（浅色） |
| `Password.dc.html` | m3d | 首次登录强制改密（深色） |
| `PasswordLight.dc.html` | m3d | 首次登录强制改密（浅色，输入有误） |
| `Settings.dc.html` | m3d | 设置 · 通用（深色） |
| `SettingsAbout.dc.html` | m3d | 设置 · 关于与许可 |
| `SettingsAccount.dc.html` | m3d | 设置 · 账号 |
| `SettingsLight.dc.html` | m3d | 设置 · 通用（浅色） |
| `SettingsServer.dc.html` | m3d | 设置 · 服务器 |
| `Traffic.dc.html` | m3d | 流量与活跃连接（深色） |
| `TrafficLight.dc.html` | m3d | 流量与活跃连接（浅色） |
| `Tray.dc.html` | m3d | 托盘菜单与图标 |
