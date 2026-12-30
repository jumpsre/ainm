# V020 计划：客户端 0.2.0 发布（含 M4b）

> 状态：**已确认**（2026-12-30，产品经理："m4b请合并到main分支以及部署"；对发布方式答复"现在发 v0.2.0"）。授权：本地测试、推送 CI、交付后快进 main、建 `v0.2.0` 草稿 Release；草稿核对后由产品经理决定公开。
> 依据：M4b 已交付（feature `M4b10`，d919cb5，CI 52667373240）并已快进 main；服务端（`services/api`、`apps/admin-web`、`deploy`）自 M3n 以来没有改动，不重新部署（D-034）。

## 1. 内容

- **版本号：** `apps/desktop/internal/shell` 的 `Version` 与 `apps/desktop/mygo.json` 改为 `0.2.0`（二者由现有测试保证一致）；安装包文件名随之带 `0.2.0`。
- **发布说明：** 新增 `docs/releases/v0.2.0.md`，写明本版变化（Linux TUN 模式与 helper 服务、修复项）、各平台文件、未签名提示、Linux TUN 的使用前提（安装服务需要管理员授权；多用户电脑上域名查询不经过代理）、Windows 与 macOS 仍只有系统代理模式、尚未做的严格保护（M4c）。内容以 `docs/m4b/report.md` 为准，不写未发生的 CI 结果。

## 2. 任务

| 任务 | 负责 | 依赖 | 写入路径 | 内容 |
|---|---|---|---|---|
| V020-VER 版本号与发布说明 | Claude | — | `apps/desktop/internal/shell`、`apps/desktop/mygo.json`、`docs/releases` | 第 1 节 |

## 3. 验收

1. `Version` 与 `mygo.json` 均为 `0.2.0`；桌面程序现有测试全部通过。
2. 发布说明存在，内容与 M4b 报告一致。
3. 本地最终验证与 GitHub CI 六个目标全部通过；产物文件名带 `0.2.0`。
4. 交付后 main 快进到交付提交；`v0.2.0` 草稿 Release 含六个平台的安装包、`install.sh` 与 `SHA256SUMS`，各文件与 CI 记录的哈希一致。草稿由产品经理核对后公开。
