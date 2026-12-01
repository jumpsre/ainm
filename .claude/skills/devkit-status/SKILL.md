---
name: devkit-status
description: "根据 SQLite、Git 和证据展示真实研发状态。"
argument-hint: "[需求或任务编号]"
---

# devkit-status

当前任务：$ARGUMENTS

运行 status --json、history、必要 info。区分 ACTIVE、PAUSING、PAUSED、VERIFYING、BLOCKED、REVIEW_RUNNING、STALE、REVIEW、REVIEWED、DONE 与已失效交付。显示任务、责任人、依赖、尝试次数、修复世代、会话与阻塞、最终提交。不要仅凭 Markdown 或 Agent 自述估算进度。没有状态时明确未批准。
