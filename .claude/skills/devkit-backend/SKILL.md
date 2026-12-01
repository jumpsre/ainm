---
name: devkit-backend
description: "Codex 后端委派、修复及会话恢复。"
argument-hint: "[需求或任务编号]"
---

# devkit-backend

当前任务：$ARGUMENTS

读取 `devctl context ID`、info、任务依赖和契约。owner 必须为 codex。使用 prepare/run；review 后 FIX_REQUIRED 优先用 `devctl run ID --resume`；会话不可用时记录后采用 fresh。任务工作区、实际 diff、测试、错误日志、会话 ID 由程序记录。不得在主工作区编写后端或直接使用其他调度机制。达到尝试上限或权限/额度问题即阻塞，保留现场。
