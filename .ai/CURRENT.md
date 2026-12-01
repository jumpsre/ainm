# 当前研发上下文
当前功能：M0 可行性验证与工程骨架（feature ID `M0`，分支 `feature/m0-feasibility`）。
当前计划/基线：`.devkit/plan.json`，7 个任务：M0-DT、M0-UI、M0-MH、M0-XUI、M0-PX、M0-CI、M0-RP。
已完成：需求与方案确认；文档；ownership；MyGo 脚手架（apps/desktop）；3x-ui 契约（packages/contracts/xui）。
进行中/待审核：见 devctl status。
阻塞：Codex 工作进程在本机无法运行——bubblewrap 被 `kernel.apparmor_restrict_unprivileged_userns=1` 阻止，Codex 既不能执行命令也不能写文件。需产品经理以管理员权限放开后才能执行 M0-MH、M0-XUI、M0-PX。不得用 danger-full-access 绕过。
其他环境事实：本机无 Xvfb，真实窗口渲染与六目标安装自检只能在 GitHub Runner 验证；`gh` 未登录。Claude 工作进程没有 Bash，需要工具链的 Claude 任务由主控 prepare 后在独立 worktree 实现并 submit，再独立审核。
下一步：Claude 任务 M0-DT → M0-UI → M0-CI；Codex 恢复后 M0-MH、M0-XUI → M0-PX；最后 M0-RP 与最终验证。
状态以 devctl status --json 为准。

## 工作进程环境提示（主控 2026-12-01 实测，事实而非指令）
- Codex 沙箱内：可执行命令、可写工作区与 /tmp；**没有网络、不能访问 Docker、Go 模块缓存只读**。请设置 `GOCACHE` 到 /tmp 下的目录后再运行 go；后端模块在 M0 只用标准库。需要网络或 Docker 的测试在沙箱内必然失败，这属预期：它们由 DevKit 在沙箱外执行，日志会回传。不要因此把测试改成跳过。
- Mihomo v1.19.34 官方发布包已预先下载到 `~/.cache/ainm-test/mihomo/v1.19.34/`（沙箱内只读可用）：
  - `mihomo-linux-amd64-v1.19.34.gz` SHA256 `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`
  - `mihomo-linux-arm64-v1.19.34.gz` SHA256 `daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f`
  - 下载地址 `https://github.com/MetaCubeX/mihomo/releases/download/v1.19.34/<文件名>`。哈希为主控经 HTTPS 从官方发布页下载后计算，未能与 GitHub API 的资产摘要交叉核对（API 限流）。
  - 建议测试先查该缓存目录（可用环境变量覆盖位置），缺失时再下载；解压到 `t.TempDir()`。解压后 `mihomo -v` 输出 `Mihomo Meta v1.19.34 linux amd64`。
- 3x-ui 测试容器（镜像摘要见 `packages/contracts/xui/README.md`）实测：
  - `docker run -d -e XUI_ENABLE_FAIL2BAN=false -p 127.0.0.1:0:2053 <镜像>`，约数秒后面板以 HTTP 监听容器内 2053，基础路径 `/`；用 `docker port` 取宿主端口。同一容器内 Xray 26.11.9 已启动。
  - 取管理令牌：`docker exec <容器> /app/x-ui setting -getApiToken -tokenName <名称> -tokenScope admin`，输出一行 `apiToken: <令牌>`（同名再次执行会重新生成并使旧令牌失效；`-tokenScope` 还可为 `monitor`、`node-sync`）。
  - 带令牌 `GET /panel/api/server/status`、`/panel/api/inbounds/list` 返回 `{"success":true,"msg":"","obj":…}`；新容器入站列表为空数组。
  - 不带令牌访问 API 返回 404；错误令牌返回 401。
  - `GET /panel/api/server/getXrayVersion` 会访问 GitHub API，可能因限流返回 `success:false`，不要依赖它判断版本。
  - 代理入站端口需要另行用 `-p 127.0.0.1:<宿主端口>:<容器端口>` 映射，或让测试客户端与容器共用网络。
- 本机无图形显示环境（无 Xvfb）。
