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
