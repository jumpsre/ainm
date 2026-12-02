# AI Network Manager 界面设计稿（预览）

这个分支只用于查看设计稿截图，不含代码，不会合并。画面中的 IP、用户名和数字均为示例数据。

可交互的画布版本：https://claude.ai/artifact/C8V57sUDgfhhW1FqKcRpeN

## 桌面客户端（第二版：增加色彩与科技感）

深色为默认主题：深蓝底色与细网格、青蓝紫渐变的连接环与光晕、等宽数字的出口 IP、分色的延迟与上下行指标、最近 60 秒的速率曲线、带状态色条的诊断卡片。浅色主题保持同一套配色语言。

### 主控制台（深色，默认）
![桌面客户端主控制台，深色](design-preview/client-dark.png)

### 主控制台（浅色）
![桌面客户端主控制台，浅色](design-preview/client-light.png)

## Web 管理后台（M1）

### 运营控制台
![管理后台运营控制台](design-preview/admin-dashboard.png)

### IP 资源池
![管理后台 IP 资源池](design-preview/admin-ip-pool.png)

### IP 分配与回收
回收后进入"待上游禁用"，需运维到 3x-ui 中禁用对应客户端；手动添加的凭据由管理员确认。

![管理后台 IP 分配与回收](design-preview/admin-allocations.png)
