---
name: devkit-review
description: "Claude 独立审核候选及逐项验收。"
argument-hint: "[需求或任务编号]"
---

# devkit-review

当前任务：$ARGUMENTS

首选 `devctl auto_review ID`。手动审核必须调用 devkit-independent-reviewer 或另一个独立只读 Claude；读取 info、实际 diff、完整任务、必要代码及真实检查日志。检查业务正确性、并发、安全、资源、契约、测试覆盖，按 P0/P1/P2/P3 分级。输出与 review.example.json 一致的 JSON，任务 ID、base、candidate、验收顺序与实际任务一致，每项附证据。禁止空泛 OK、虚构证据或将未验证项标为通过。运行 review ID pass/fail REPORT；拒绝后交给原执行人修复，不替 Codex 改后端。
