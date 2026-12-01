---
name: devkit-context
description: "版本化上下文、共享记忆与会话快照。"
argument-hint: "[需求或任务编号]"
---

# devkit-context

当前任务：$ARGUMENTS

用 status/context/history 查询事实；优先加载项目概要、当前任务、必要模块和契约，不复制整段会话或所有日志。验证技术结论后更新 .ai/CURRENT.md 或 LESSONS.md，若已批准则使用 devctl memory，仅能修改未锁定的两个文件。需要改动冻结决策或接口时重新取得批准。压缩前 checkpoint；重启从状态、Git 和任务证据恢复。禁止把凭据、模型猜测或未审查内容写入公共记忆。
