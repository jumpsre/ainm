# 当前研发上下文
当前功能：M0 可行性验证与工程骨架，feature ID `M0b`（`M0` 已于 2026-12-01 经产品经理同意废弃并重新批准），分支 `feature/m0-feasibility`。
当前计划/基线：`.devkit/plan.json`，5 个任务：M0-UI、M0-XUI、M0-PX、M0-CI、M0-RP。M0-DT、M0-MH 已在 `M0` 中审核通过并合并。
审核口径：`docs/plan/REVIEW-STANDARD.md`（审核输出必须是不带代码围栏的纯 JSON）。
阻塞：无。Codex 沙箱已可用（产品经理已放开 `kernel.apparmor_restrict_unprivileged_userns`，重启后会恢复，需重新执行）。`gh` 已登录（账号 jumpsre）。
流程备注：Claude 工作进程没有 Bash，需要工具链的 Claude 任务由主控 prepare 后在独立 worktree 实现并 submit，再独立审核。
状态以 devctl status --json 为准。

## 工作进程环境提示（主控 2026-12-01 实测，事实而非指令）
- Codex 沙箱内：可执行命令、可写工作区与 /tmp；**没有网络、不能访问 Docker、Go 模块缓存只读**。请设置 `GOCACHE` 到 /tmp 下的目录后再运行 go；后端模块在 M0 只用标准库。需要网络或 Docker 的测试在沙箱内必然失败，这属预期：它们由 DevKit 在沙箱外执行，日志会回传。不要因此把测试改成跳过。
- Mihomo v1.19.34 官方发布包已预先下载到 `~/.cache/ainm-test/mihomo/v1.19.34/`（沙箱内只读可用）：
  - `mihomo-linux-amd64-v1.19.34.gz` SHA256 `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`
  - `mihomo-linux-arm64-v1.19.34.gz` SHA256 `daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f`
  - 下载地址 `https://github.com/MetaCubeX/mihomo/releases/download/v1.19.34/<文件名>`。哈希为主控经 HTTPS 从官方发布页下载后计算，并已与 GitHub 发布页（`/releases/expanded_assets/v1.19.34`）为这两个资产公布的 sha256 摘要逐一核对，完全一致（2026-12-01）。
  - 建议测试先查该缓存目录（可用环境变量覆盖位置），缺失时再下载；解压到 `t.TempDir()`。解压后 `mihomo -v` 输出 `Mihomo Meta v1.19.34 linux amd64`。
- 3x-ui 测试容器（镜像摘要见 `packages/contracts/xui/README.md`）实测：
  - `docker run -d -e XUI_ENABLE_FAIL2BAN=false -p 127.0.0.1:0:2053 <镜像>`，约数秒后面板以 HTTP 监听容器内 2053，基础路径 `/`；用 `docker port` 取宿主端口。同一容器内 Xray 26.11.9 已启动。
  - 取管理令牌：`docker exec <容器> /app/x-ui setting -getApiToken -tokenName <名称> -tokenScope admin`，输出一行 `apiToken: <令牌>`（同名再次执行会重新生成并使旧令牌失效；`-tokenScope` 还可为 `monitor`、`node-sync`）。
  - 带令牌 `GET /panel/api/server/status`、`/panel/api/inbounds/list` 返回 `{"success":true,"msg":"","obj":…}`；新容器入站列表为空数组。
  - 不带令牌访问 API 返回 404；错误令牌返回 401。
  - `GET /panel/api/server/getXrayVersion` 会访问 GitHub API，可能因限流返回 `success:false`，不要依赖它判断版本。
  - 代理入站端口需要另行用 `-p 127.0.0.1:<宿主端口>:<容器端口>` 映射，或让测试客户端与容器共用网络。
- 本机没有 Xvfb，但可以打开真实窗口（MyGo 以 CPU 渲染，llvmpipe），也能创建系统托盘图标；真实窗口测试在本机应真实运行。
- M0 范围说明：arm64 内核的实机执行、不同系统用户对控制 socket 的真实访问尝试、macOS/Windows 上的控制通道权限，均不在 M0-MH 的验收条件内（本机为 linux/amd64 单用户环境），由 M0-RP 在能力矩阵中列为未验证项，留待原生 Runner 或真机验证。
- 审核输出格式提示：独立审核的最终输出必须是不带 Markdown 代码围栏的纯 JSON，否则 DevKit 无法解析。

## 待在 M0b 结束后落入文档的已确认变更（产品经理 2026-12-01）
- 对 3x-ui **只读同步**：本平台只从 3x-ui 同步入站与客户端信息，不在 3x-ui 中创建、修改、禁用或删除客户端；同步有问题时支持管理员手动添加节点与凭据。
- 回收、停用、到期时：本平台只从用户的客户端配置中移除，并提醒管理员到 3x-ui 中禁用或删除该客户端；本平台通过同步看到该客户端已禁用或不存在后，才把 IP 标为空闲。
- 影响：`docs/architecture/05-proxy-node-management.md`、06、08、09、11、12、15、16 及 `.ai/DECISIONS.md` 需在 M0b 结束（文档解锁）后改写；M0 的实测结论仍然有效；连接器产品代码只保留只读接口，可改用权限较低的令牌（实测 `node-sync` 可读入站列表、流量、在线，但不能回读单个客户端，`monitor` 只能读状态——只读同步所需的最小范围需按新设计重新核对）。
- Q24（撤销踢线方式）随之不再由本平台执行；3x-ui 默认设置下运维手动禁用或删除客户端时，实测约 25 秒后该用户断开，且同服务器其他用户会闪断一次。
