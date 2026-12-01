---
name: devkit-ui
description: "Claude 专职 UI/UX 及前端实现。"
argument-hint: "[需求或任务编号]"
---

# devkit-ui

当前任务：$ARGUMENTS

读取当前设计与接口，确定用户路径、状态机、主题、组件及可访问性。按实际框架及版本查阅真实 API，不虚构组件。用契约与 Mock 隔离后端，清晰标识模拟状态。任务 owner=claude 且路径由 ownership 限定。默认由 drive 启动工作进程；需要真实预览时可 prepare 独立 Claude worktree，手动编辑并 submit；仍需独立审核后 integrate。测试由程序执行；记录真实窗口/浏览器截图与未验证平台。不得自行实现后端。
