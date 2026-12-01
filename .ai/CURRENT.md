# 当前研发上下文
当前功能：M0 可行性验证与工程骨架（feature ID `M0`，分支 `feature/m0-feasibility`）。
当前计划/基线：`.devkit/plan.json`，7 个任务：M0-DT、M0-UI、M0-MH、M0-XUI、M0-PX、M0-CI、M0-RP。
已完成：需求与方案确认；文档；ownership；MyGo 脚手架（apps/desktop）；3x-ui 契约（packages/contracts/xui）。
进行中/待审核：见 devctl status。
阻塞：Codex 工作进程在本机无法运行——bubblewrap 被 `kernel.apparmor_restrict_unprivileged_userns=1` 阻止，Codex 既不能执行命令也不能写文件。需产品经理以管理员权限放开后才能执行 M0-MH、M0-XUI、M0-PX。不得用 danger-full-access 绕过。
其他环境事实：本机无 Xvfb，真实窗口渲染与六目标安装自检只能在 GitHub Runner 验证；`gh` 未登录。Claude 工作进程没有 Bash，需要工具链的 Claude 任务由主控 prepare 后在独立 worktree 实现并 submit，再独立审核。
下一步：Claude 任务 M0-DT → M0-UI → M0-CI；Codex 恢复后 M0-MH、M0-XUI → M0-PX；最后 M0-RP 与最终验证。
状态以 devctl status --json 为准。
