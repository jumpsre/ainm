---
name: devkit-recover
description: "安全恢复中断任务和 Git 操作。"
argument-hint: "[需求或任务编号]"
---

# devkit-recover

当前任务：$ARGUMENTS

先 status/info/history；PAUSED/PAUSING 不得自行恢复，只有用户明确授权才 resume。核对工作区、进程及日志。存在 intent 则 reconcile，无法证明状态时停止并保留代码；不要 reset --hard。只有确认无残留进程后 recover ID --confirm-no-worker。READY/FIX_REQUIRED 用 run；BLOCKED 按原因处理后显式 run；REVIEW 用 auto_review；REVIEWED integrate；继续 drive。STALE 需 revalidate；最终测试失败定位责任任务后 reopen，再 drive，不允许绕过门禁。
