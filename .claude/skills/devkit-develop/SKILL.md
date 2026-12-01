---
name: devkit-develop
description: "在产品经理明确批准需求与本地测试后，自动完成全研发闭环。"
argument-hint: "[需求或任务编号]"
---

# devkit-develop

当前任务：$ARGUMENTS

读取公共协议和状态。若无明确用户授权，转需求讨论而不开发。授权后根据真实项目冻结需求、设计、接口和验收，配置 ownership.json，构建 plan.json 并提交。确认工作区干净、检查命令真实且安全。`devctl approve --trust-local-checks` 后默认调用 `devctl drive`，程序自行启动 Claude/Codex 工作进程与 Claude 独立审核。不要递归启动本 Skill。若权限弹窗、认证、测试或平台验证阻塞，根据真实日志处理；修复任务用 reopen/drive（最多两个世代），不可更改批准计划。必要时 prepare Claude 独立 worktree、手动编辑后 submit，再独立审核；不得使用旧内联模式。暂停意图立即执行 pause，不得自行 resume。完成后用 devctl-release 验收，报告实际状态、提交、测试、未验证项。

如项目采用 GitHub CI，批准前使用 devkit-ci/build 生成并锁定配置。`drive` 返回 LOCAL_VERIFIED 后按 devkit-ci 获取真实 CI/产物结果；只有明确授权才推送、建 PR 或取消远端工作。CI 失败由 Claude 分析后 ci repair → drive → 再 push/wait（最多三轮），不得自行绕过平台检查或批准范围。
