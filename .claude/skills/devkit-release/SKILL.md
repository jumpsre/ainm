---
name: devkit-release
description: "真实集成、质量门禁与交付报告。"
argument-hint: "[需求或任务编号]"
---

# devkit-release

当前任务：$ARGUMENTS

确认所有任务及验收证据。STALE 必须在集成提交重新验证，禁止使用主工作区残留文件充当验收条件。`devctl finish`（drive 已完成则读取 delivery.json）；最终测试失败先检查 final-checks.log，必要时 reopen 责任任务。逐项检查真实 UI、目标 OS、业务流程、异常、权限及安全，区分 Mock/单测/真实系统验证。报告最终 commit、日志哈希、可复现命令、产物及未验证项。未经授权不发布、推送或部署。

若已启用 CI，本地 LOCAL_VERIFIED 不是 DONE。使用 `devctl ci status`、`ci wait`/`ci verify`；精确 commit 全平台成功并校验产物后读取 delivery.json。获授权且提交已进入默认分支历史后，仅通过 `devctl ci draft TAG --authorize-draft` 创建草稿，公开发布/签名/公证由单独授权流程完成。

V2.2.2 MyGo 必须具备逐安装包格式、真实安装、已安装程序启动自检证据；仅哈希或文件扩展名、旧 schema 证据不能交付。
