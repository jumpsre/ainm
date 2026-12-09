# AI Network Manager 界面设计稿（预览）

这个分支只用于查看设计稿截图，不含代码，不会合并。画面中的 IP、用户名和数字均为示例数据。

可交互的画布版本：https://claude.ai/artifact/C8V57sUDgfhhW1FqKcRpeN

## 桌面客户端（第三版）

按反馈调整：
- 连接按钮：已连接为绿色光环并带光晕，未连接为灰色光环、无光晕。
- 按钮下方是节点选择框，显示当前节点的名称。这个名称是管理员在 Web 管理后台为分配给该用户的 IP 设置的"客户端显示名称"。点击展开可以看到分配给该用户的全部出口 IP，点击某一条即切换。
- 底部六张检测卡片为纯色底、无边线：浅色主题下是白色，深色主题下是比背景亮一级的深蓝色，文字为浅色。"通过"前是绿色圆底对钩，"未检测"前是圆圈（浅色主题为黑色，深色主题为浅色），"不一致"前是黄色警告图标。

### 已连接（深色，默认）
![已连接，深色](design-preview/client-connected-dark.png)

### 未连接（深色）
![未连接，深色](design-preview/client-disconnected-dark.png)

### 点击节点名称，切换出口 IP
![切换出口 IP](design-preview/client-switch-dark.png)

### 已连接（浅色）
![已连接，浅色](design-preview/client-connected-light.png)

### 未连接（浅色）
![未连接，浅色](design-preview/client-disconnected-light.png)

## Web 管理后台（M1）

### 运营控制台
![管理后台运营控制台](design-preview/admin-dashboard.png)

### IP 资源池
![管理后台 IP 资源池](design-preview/admin-ip-pool.png)

### IP 分配与回收
回收后进入"待上游禁用"，需运维到 3x-ui 中禁用对应客户端；手动添加的凭据由管理员确认。

![管理后台 IP 分配与回收](design-preview/admin-allocations.png)

## Web 管理后台 M3i（设计稿，待确认）

手机卡片列表、筛选栏模板、审计日志中文化、不能停用自己、权限矩阵。画面中的数据均为示例。

可交互的画布版本：https://claude.ai/artifact/5R1RPmz9FZERWfh9Hb4fsu

**卡片规则（5 页通用）：**
- 第一行是主标识（左）和状态徽标（右）。
- 第二、三行最多写两行次要信息，空值写"—"。
- 右下角放操作：最多 2 个时全部显示；超过 2 个时只显示最常用的一个，其余收进 ⋯，危险项排在末尾、用红字。
- 日志类页面（登录日志、审计日志）用紧凑的行列表，不放按钮。
- 搜索框占满一行，其余筛选收进"筛选（n）"按钮，点开是底部面板。
- 768px 以上仍显示表格。

### 手机 · IP 分配
![手机 IP 分配](design-preview/m3i-phone-allocations.png)

### 手机 · IP 资源池
![手机 IP 资源池](design-preview/m3i-phone-ips.png)

### 手机 · 设备管理
![手机 设备管理](design-preview/m3i-phone-devices.png)

### 手机 · 登录日志
![手机 登录日志](design-preview/m3i-phone-login-logs.png)

### 手机 · 审计日志
![手机 审计日志](design-preview/m3i-phone-audit.png)

### 手机 · 审计日志的筛选面板
![手机 审计日志筛选面板](design-preview/m3i-phone-audit-filter-sheet.png)

### 桌面 · 审计日志筛选栏
下拉框的标签写在框内，生效的筛选会高亮，末尾出现"清除筛选"。动作显示中文名，下面用小字保留动作代码，方便和导出的 CSV 对照。

![桌面 审计日志筛选栏](design-preview/m3i-desktop-audit-filters.png)

### 桌面 · 管理员：不能停用自己，以及权限矩阵
在自己那一行的"更多"菜单里，"停用"和"重置"不可用，并写明原因。后端也会拒绝这两种请求。权限矩阵按 5 个角色、23 项权限列出，只读。

![桌面 管理员与权限矩阵](design-preview/m3i-desktop-admins-roles.png)

**待确认：**
1. 审计日志的"操作人"下拉只对超级管理员显示，因为列出管理员需要 admin:manage 权限。
2. 时间的快捷选项是：今天、最近 7 天、最近 30 天、自定义。
3. 除了不能停用自己，是否也不能去掉自己的超级管理员角色。
4. 各页卡片上显示的字段是否合适。

