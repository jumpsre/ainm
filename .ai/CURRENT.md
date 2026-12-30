# 当前研发上下文
当前功能：M4b 保护能力第一步——helper 契约、Linux helper 与 TUN 模式（feature `M4b10`，D-024–D-033；M4a 文档修订随计划提交）。计划 `docs/plan/M4b-plan.md`，产品经理 2026-12-14 批准（决定 7 选 A）。
当前计划/基线：`.devkit/plan.json`，M4b10 含 M4b-KRfix（Codex，内核初始化完成后才算就绪，D-033）与 M4b-RP4（报告补记 M4b9、M4b10）；MH、HP、CC、SH、PK、UI、HPfix、UIfix、DNSfix、E2E、RP、RP2、PVfix、RTfix、RP3、FKweb、FKcc 已合入；后端集成测试检查时限 30 分钟（D-029）。特权测试只在 GitHub 托管 Linux Runner 运行，严禁在本机运行。提交前先 `git diff --cached --check`。
交付门禁：DevKit CI 已启用（`.devkit/ci.json`，custom profile，六个原生目标）。本地验证通过后需按 devkit-ci 流程推送并核对产物才算完成。
已完成：M0（04f65db）、M1/M1b/M1c、M2（8554733，CI 47058595605）、M2b（e5bed91，CI 47241284347）、M2c（c9cec6d，CI 47287018282）、M2d（37569dd，CI 47299444759）、M3a（2711492，CI 47337399484）、M3b（1241f47，CI 47462015072）、M3c（607662f，CI 47492194432）、M3d（f24781c，CI 由 M3d1 证明）、M3d1（7c243c9，CI 47852799041；已快进 main 并发布 v0.1.0）。M3e（ec8a50c，CI 48022188307；main 与 v0.1.1 正式 Release）。M3f（f0cd71e，CI 48064013592；main，已部署后台）。M3g（05f1efe，CI 48115726462；main，已部署后台）。M3h（92a4d1e，CI 48258830462；main，已部署后台）。M3i（9e54d71，CI 48332853389；main，已部署 API 与后台）。M3j（5ac41cd，CI 48493888412；main，已部署后台）。M3k（6c180d9，CI 48572861115；main，已部署后台）。M3l（3407eb4，CI 48706579539；main，已部署 API 与后台）。M3m（d76f221，CI 48750999345；main，已部署后台）。M3n（ea2bdf7，CI 48792964989；main，已部署后台；宽度档位 D-023）。服务端已于 2026-12-08 部署到 37.60.238.178（三个域名经 Cloudflare 代理）。自动化测试使用锁定摘要的本机 3x-ui 容器（3.12.0 与 3.4.2）；产品经理的已部署面板只做过一次只读实测，令牌已从会话临时目录删除。
环境提示（2026-12-03 实测）：本机 VMware Tools 定时对时与 systemd-timesyncd 同时生效，时钟约每分钟来回跳 30～90 秒，曾导致 PostgreSQL 测试容器 60 秒未就绪与镜像拉取失败；产品经理选择暂不修改。最终验收偶发失败时先查 `journalctl | grep 'Clock change'`。
审核口径：`docs/plan/REVIEW-STANDARD.md`。Claude 工作进程没有 Bash，需要工具链的 Claude 任务由主控 prepare 后在独立 worktree 实现并 submit，再独立审核。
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
- 本机没有 Xvfb，但可以打开真实窗口（MyGo 以 CPU 渲染，llvmpipe）。自 M3 起（M3 计划第 4 节、M3d 决定 3）本机**不再**运行开窗口、托盘或凭据库的测试：这类测试放在 `desktop` 构建标签下，只经 `stack.py --desktop` 在测试机运行（测试机 GNOME 46 Wayland，2026-12-05 实测可开真实窗口、创建托盘、读写 Secret Service）。
- M0 范围说明：arm64 内核的实机执行、不同系统用户对控制 socket 的真实访问尝试、macOS/Windows 上的控制通道权限，均不在 M0-MH 的验收条件内（本机为 linux/amd64 单用户环境），由 M0-RP 在能力矩阵中列为未验证项，留待原生 Runner 或真机验证。
- 审核输出格式提示：独立审核的最终输出必须是不带 Markdown 代码围栏的纯 JSON，否则 DevKit 无法解析。
- M1 后端依赖已预先下载到本机 Go 模块缓存（gin v1.12.0、pgx v5.13.0、x/crypto v0.59.0、pquerna/otp v1.5.0、google/uuid v1.6.0，及其间接依赖）。Codex 沙箱内解析依赖用 `GOFLAGS=-mod=mod GOPROXY=off`，已实测可从缓存离线解析并构建。
- PostgreSQL 测试镜像 `postgres@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73` 已拉取到本机。
- Windows 检出曾因 CRLF 使"生成物逐字节比对"失败；仓库已用 `.gitattributes` 统一为 LF。新增的生成物比对测试无需再处理换行。

## 契约解释
- 契约解释（契约维护者 Claude，2026-12-02，针对 M1-BE2 提出的问题）：`admin-v1.yaml` 开头"改写类请求必须携带 X-CSRF-Token"一句，适用范围是**以会话 Cookie 认证的接口**，即 `security` 为 `session` 的操作（含 x-permission 为 authenticated 或具体权限的全部改写接口，例如 /auth/logout、/auth/password、/auth/reauth、DELETE /auth/sessions/{id}）。`security` 为空（/auth/login）或为 `preauth`（/auth/password/initial、/auth/totp/setup、/auth/totp/confirm、/auth/totp、/auth/recovery）的登录流程接口**不要求** CSRF 令牌：此时还没有会话，令牌首次出现在登录完成后返回的 SessionInfo.csrf_token 中。这些接口的防护依靠：Cookie 为 SameSite=Strict；请求体必须是 `Content-Type: application/json`，否则返回 400（表单类跨站请求因此无法构造）；严格 JSON 解码。CSRF 令牌与会话绑定，随 SessionInfo 返回；缺少或不匹配时返回 403 CSRF_FAILED。前端（M1-FE1，已合并）即按此实现。这是对已冻结契约文字的解释，不改变任何接口的路径、请求体或响应结构；契约文字在下一次契约修订（M2）时改写得更明确。验收条件"改写类请求缺少或带错 X-CSRF-Token 返回 403 CSRF_FAILED"针对的是会话认证的接口。

## 界面设计反馈（产品经理 2026-12-02）
- Web 管理后台的设计稿：已确认，没有问题。
- 桌面客户端：第一版颜色偏单调，要求美化并增加科技感。已出第二版（深色为默认：深蓝底与细网格、青蓝紫渐变连接环与光晕、等宽数字出口 IP、分色指标、速率曲线、带状态色条的诊断卡），截图在 GitHub 分支 `design-preview`，画布 https://claude.ai/artifact/C8V57sUDgfhhW1FqKcRpeN 。待产品经理确认。客户端界面在 M3 实现，届时需要为客户端增加相应的设计令牌（青、紫强调色，面板与网格色），并更新 `docs/design/10-ui-ux.md`（M1 期间该文档被锁定）。
- M1-FE1 审核遗留、需在 M1-FE2 中处理：间距改用令牌刻度并加约束测试；预认证过期时登录各步骤提供回到密码步骤的入口；退出时会话已过期不应提示"退出失败"；圆角语义按设计（输入 4、卡片 8、面板 12）；README 关于尺寸约束的说法改准确。
- 客户端设计第三版（产品经理 2026-12-02 反馈后）：连接按钮已连接为绿色、未连接为灰色；按钮下方为节点选择框，显示管理员在后台为该 IP 设置的"客户端显示名称"（即 IP 资源的 `label` 字段，配置包中的 `allocations[].label`），点击展开列出该用户被分配的全部出口 IP，点击条目切换；底部检测卡片为白底无边线，通过=绿色圆底对钩，未检测=黑色圆圈，不一致=黄色警告图标。后台 IP 表单中 `label` 的界面名称应为"客户端显示名称"（M1-FE3 实现时采用）。
- M1-FE2 审核遗留、需在 M1-FE3 中处理：重置密码后的一次性密码对话框要放在不会因查询出错而被卸载的层级，并先关闭确认对话框；编辑表单对未改动的流量配额原样回传（不经 GB 四舍五入）；幂等键按请求体变化而更换（同一请求体重试才复用）；`useCursorList` 在占位数据期间禁用"下一页"、筛选变化时重置游标轨迹；空状态标题用防抖后的搜索词；控制台"待上游禁用"标题的对比度不足，改用正文色。
- M1-BE2 审核遗留（P2/P3，后续后端任务顺带处理，最迟 M1-BE6）：登录限流对同一账号或同一来源 IP 的并发在途尝试没有串行准入，延迟只加在各自的失败响应上，需按账号/IP 串行准入或对在途尝试计数；未认证密码校验的排队长度要设上限，超限返回 429 RATE_LIMITED；弱密码名单扩充并拒绝与用户名相同的密码；管理员管理类审计补充 before/after 白名单字段；`goccy/go-yaml` 作为测试直接依赖登记到实现说明（文档在 M1 结束后更新）。
- 创建用户的幂等重试（契约解释，不改契约文件；2026-12-02 独立审核指出原裁定违反"密码只存哈希"的已确认约定，原裁定作废，以本条为准）：初始密码在任何形式下都不落库（包括加密后的密文），只在首次 `201` 响应中返回一次。`POST /users` 以相同 `Idempotency-Key` 重试时不再创建用户，也不返回密码：相同键相同请求体返回 409 `ALREADY_EXISTS`，`details` 中带已创建用户的 `user_id`；相同键不同请求体按原约定返回 409。幂等记录使用数据库设计文档中的 `idempotency_keys` 表，只存键、管理员 ID、接口、请求摘要和资源 ID，不新增表。丢失首次响应的管理员改用重置密码。其他带幂等键的接口（不含机密）按原约定返回首次结果。
- M1-FE3 审核遗留（P3），在 M1-FE4 中处理：结果未知而保留的幂等键在对话框关闭或重新打开时作废；链接导入对话框在请求进行中不可关闭；分配向导的选择器在搜索或翻页后仍要显示已选的用户与 IP；节点辅助列表加载失败时在表单中说明，而不是显示空下拉。导入报告的行级原因目前是服务器的自由文本，下次契约修订时增加行级错误码（M2）。`useReauth`（`src/components/app/Reauth.tsx`）与 `FormDialog` 可直接用于 FE4 中需要重新验证的操作。
- 客户端设计定稿（产品经理 2026-12-02 确认"其他地方没有问题"）：在第三版基础上，底部检测卡片随主题变化——浅色主题白底，深色主题用比背景亮一级的深蓝色底、浅色文字，均无边线；"未检测"的圆圈在深色主题下为浅色。M3 实现客户端时以 `design-preview` 分支的截图和设计稿为准。
- M1-BE3 审核遗留：(P2) 创建用户的幂等重放语义（409 `ALREADY_EXISTS` + `details.user_id`）需在下次契约修订时写入契约（M2）；(P3，后续后端任务顺带处理，最迟 M1-BE6) `user.update` 的审计 before/after 增加非敏感字段白名单（device_limit、expires_at、display_name 等）；越权改写的失败审计 action 与成功审计统一命名（如 `user.disable`）；对已处于目标状态的用户或设备重复停用/启用应为空操作，不递增 version、不覆盖 disabled_reason。
- M1-FE4 审核遗留，计划在端到端验收暴露的前端问题一并通过 `devctl reopen M1-FE4` 修复：(P2) 创建管理员与修改角色表单中取消重新验证会显示"服务器出错"的假错误——`FormDialog` 应忽略 `Cancelled`；(P3) 导出使用防抖前的动作筛选值；`ConfirmDialog` 在请求进行中仍可关闭；CSV 导出的真实 text/csv 路径缺测试。默认网络策略接口（BE5 实现）在 M1 没有前端页面，交付报告中列出，由产品经理决定是否补做。
- M1-BE4 验收项中的"凭据详情"（契约解释，不改契约文件）：指创建、修改接口返回的单条 `Credential` 以及列表中的条目，均只带固定掩码。契约没有 `GET /credentials/{id}`，本任务不实现该接口；前端已按此实现（需要最新值时从列表中查找）。明文只通过 `POST /credentials/{id}/reveal-secret` 返回。
- M1-BE4 审核遗留，**M1-BE5 必须处理**：(P2) 凡是改变已分配用户下发配置的变更都要递增配置版本——节点的 server_address、server_port、transport、status，凭据的 username 与密钥；分配逻辑必须排除 `deleted_at` 非空的凭据。顺带处理（最迟 M1-BE6）：`GET /ips/{id}/history` 不要用 `FOR UPDATE` 做存在性判断；同一幂等键并发提交时主键冲突要映射为契约内的结果而不是 500，键相同请求体不同与地址重复要能区分；凭据审计不要把 source 写进 status；`expired` 的 IP 在延长到期时间后要能离开该状态，非法 status 返回 400；带软删除凭据的节点删除行为与 credential_count 保持一致。文档同步（M1 结束后）：`proxy_credentials.deleted_at`、实现合并为 `inventory` 包。
- `Policy` 响应模型（契约解释，不改契约文件）：契约把 `Policy` 写成 `allOf [PolicyInput, {updated_at, updated_by}]`，而 `PolicyInput` 带 `additionalProperties: false`，按严格 JSON Schema 无法同时满足，这是契约的表达缺陷，意图明确：`GET` 与 `PUT /policies/default` 的 200 响应包含 `PolicyInput` 的全部字段，外加必填的 `updated_at`（date-time）与 `updated_by`，不含其他字段。请求体仍按 `PolicyInput` 严格解码，未知字段返回 400。端到端契约一致性测试按此解释校验响应。契约文件在下次修订（M2）时改正写法。
- M1-BE5 相关的契约解释（不改契约文件，M2 修订契约时写明）：(1) 停用用户与保留期：停用或到期的用户立即拿不到任何配置（凭据立即从其配置中消失），其分配在 `user_ip_retention_days` 天后才转为 `revoking`，为 0 时立即转；契约 disableUser 描述中的"reclaims its allocations"按此理解。(2) 确认上游已禁用后，IP 只有在当前状态为 `allocated` 时才改为 `available`（或已到期则 `expired`）；管理员已标为 `abnormal`、`disabled`、`maintenance` 的 IP 保持原状态，只解除占用。(3) 手动凭据在确认上游已禁用后标为 `disabled` 且不可分配；管理员通过 `PATCH /credentials/{id}` 提交新的 `secret`（表示已在代理服务器上重新启用或重建该账号）后，状态恢复为 `unknown` 并可再次分配。
- M1-BE5 审核遗留：(P2，M2/M3 生成用户配置时必须遵守) 保留期内停用或到期用户的分配仍为 `active`，配置生成必须显式排除停用与到期用户，不能只看分配状态；(P3) replace 先查旧分配再校验新 IP（未知分配应返回 404）；自动选取在候选全部被锁时可能误报无可用 IP；xui 来源凭据确认禁用后的恢复依赖同步（M2）。
- M1-BE6 审核遗留：(P2) compose 中 postgres、api、caddy 没有重启策略（宿主机或 Docker 重启后不会自动恢复），需加 `restart: unless-stopped`；(P3) 登录的全局准入名额可被单一来源占满；审计导出超 5000 行返回 400 需写入契约（M2）；迁移前备份归档无自动清理；`init.sh` 在相对路径或缺少 openssl 时的提示与残留；Caddyfile 缺少按来源 IP 限制后台访问的示例；控制台 expiring 列表无条数上限、devices.total 含已解绑设备。这些记入 M1 交付报告的改进项。
- **2026-12-02：feature `M1` 已废弃并由 `M1b` 接续**（D-007）。M1 的 BE1–BE6、FE1–FE4 已合并保留。契约已修订为 1.0.1-m1，上文各条"契约解释（不改契约文件）"现已写入契约文件，以契约为准。M1b 任务：M1b-FE、M1b-OPS、M1b-E2E、M1b-CI、M1b-RP，见 `docs/plan/M1b-plan.md`。端到端验收的草稿（run.py、契约一致性、权限矩阵、浏览器流程）已在真实后端上跑通功能部分，待前端修复后提交。
- **2026-12-03：M1 已交付**。feature `M1b` 为 DONE，最终提交 `be2a62e`，DevKit CI 运行 46914086787（第 4 次尝试）六个目标全部成功、产物核对通过。交付报告与全部遗留项见 `docs/m1/report.md`（报告写于最终 CI 之前，其中验收条件 10 写作未验证，实际已成立）。GitHub 默认分支为 `main`（只含初始提交），代码仍只在 `feature/m0-feasibility`，未合并、未发布。CI 覆盖调整已获确认（D-008）。
- 待产品经理决定：是否补做默认网络策略的后台页面；M2 范围（3x-ui 只读同步）确认前不启动 M2。
- 上线前建议处理：迁移前备份清理在时钟回拨时可能误删本次备份；尚无人按 `deploy/compose/README.md` 手工部署过；`tests/e2e/README.md` 中 Node.js 版本要求过时（应为 22.22.2+ 的 22.x、24.15+ 的 24.x 或 26+）。
- **2026-12-03：M1c 已交付**（默认网络策略后台页面，D-009）。feature `M1c` 为 DONE，最终提交 `aa110ee`，DevKit CI 运行 47014958264 第 1 次尝试六个目标全部成功、产物核对通过。`docs/m1/report.md` 已更新（其中写 M1c 的 CI 未验证，是因为报告写于该次运行之前；实际已通过）。
- M2 范围已确认（D-010），尚未制定任务计划；制定后须经产品经理确认才能 `devctl approve`。
- **2026-12-03：M2 已批准并开始**（3x-ui 只读同步，计划 `docs/plan/M2-plan.md`，契约 1.1.0-m2）。任务：M2-BE1、M2-BE2（Codex），M2-FE、M2-E2E、M2-RP（Claude）。本文件在 M2 期间不作为任务上下文，可继续用 `devctl memory` 记录。
- M2 同步对入站的取舍（契约解释，不改契约文件）：`SyncResult.inbounds_skipped` 的说明是"没有每客户端账号的协议，或平台不支持的入站"。"平台不支持"包括：协议受支持但传输方式或安全层无法用契约的 `Transport` 表达的入站（例如 VLESS over XHTTP、mKCP、HTTPUpgrade 等，`network` 只有 tcp、ws、grpc；`security` 只有 none、tls、reality）。这类入站整体跳过、计入 `inbounds_skipped`，其客户端不生成凭据；不得改写或省略传输参数来硬塞进现有模型。此前已同步、后来在面板上被改成不支持形态的入站，其节点标为上游 `missing`、凭据标为 `missing`。支持更多传输方式留待后续契约修订。
- M2-FE 已集成（469c0a4，独立审核 PASS）。审核遗留（写入 M2 报告）：P2 已停用的面板不显示上次同步时间；P3 面板或节点列表查询失败时，已停用面板上的待上游禁用分配既无声明按钮也无同步按钮；P3 更换对话框未单独测试上游状态过滤（与向导共用同一选择器）；P3 从未成功同步的失败面板显示"数据截至 —"；P3 已停用面板的"立即同步"禁用但未说明原因；P3 `nodes.upstream.ok`、`nodes.upstream.unknown` 两个文案未使用；P3 登记成功后令牌仍留在已关闭对话框的内存状态中直到下次打开。
- M2-BE1 已集成（独立审核 PASS，第 3 次运行）。最小令牌范围：Codex 记录为 `node-sync`（`services/api/internal/xui/README.md`）。审核遗留（写入 M2 报告）：P2 面板返回的任何非认证、非版本错误（含单个畸形客户端、响应格式错误、本地令牌解密失败）都报为 PANEL_UNREACHABLE，且一个畸形客户端会使整个面板同步失败；P3 只改面板地址时会把已保存的令牌发往新地址验证（有 panel:write 的管理员可借此把令牌导出到自己控制的主机，建议改主机时必须重新填写令牌，需修订契约）；P3 不可达用例经记录代理的 502 而非直接拨号失败；P3 定时同步逐个串行且在持有行锁的事务内发 HTTP 请求（最长 20 秒），定时同步不写审计；P3 `last_synced_at` 只在插入时写入，面板字符串未校验 NUL 与长度；P3 客户端 flow 或 security 不一致的入站整体跳过且不给出原因；P3 连接器保留了同步不用、需要 admin 范围的读取方法（仅测试调用）；P3 哨兵扫描未包含 monitor 令牌与随机无效令牌；P3 `allocation/change.go:64` 声明时直接写 upstream_state（属 M2-BE2 范围）。
- M2-BE2 已集成（第 2 次运行；自动审核因列出验收外的未验证项不能登记，由独立审核子 Agent 读完整日志复审 PASS）。审核遗留（写入 M2 报告）：P2 `revoking_overdue` 只测了超时情形，缺少告警窗口内计为 0 的反例；P3 自动分配区分 CREDENTIAL_NOT_AVAILABLE 与 IP_NOT_AVAILABLE 的二次查询忽略已尝试节点，竞争失败时可能答错码，上游已过期但状态仍为 ok 的凭据答 IP_NOT_AVAILABLE；P3 自动释放只经手动同步测试，定时任务路径共用代码未直接测；P3 "全程未调用声明接口"靠构造保证，未断言不存在声明审计；P3 同步在持有面板行锁时发网络请求，声明接口可能被慢面板阻塞最长 20 秒；P3 同步释放的审计 request_id 与手动同步请求不关联；P3 TestPanelSync 用 SQL 解除 IP 关联（另一测试经 API 覆盖）。
- M2-E2E 已集成（独立审核 PASS；本机完整验收含失败演练通过，平台发往 3x-ui 的 33 个请求全部为两种 GET）。审核遗留（写入 M2 报告）：P3 契约测试未断言契约版本号为 1.1.0-m2（覆盖与权限矩阵仍随契约文件自动扩展）；P3 登记面板时可能出现的重新验证对话框在 3x-ui 部分未做无障碍扫描；P3 手机宽度下来源与上游状态列被隐藏，未断言其文字；P3 run.py 启动面板时 StepFailed 以外的异常会打印堆栈而不是 FAILED 行（仍清理并非零退出）。
- 2026-12-03：第一次 `devctl finish` 失败（TestUnsupportedPanelVersion 的 PostgreSQL 60 秒未就绪，根因未证实）。修复世代：M2-BE1 第 1 代（夹具单次连接超时与诊断）；M2-BE2 第 1 代（先过期或流量用尽后被禁用的客户端不能自动释放——违反 M2 回收需求的功能缺陷，释放改为看 upstream_enabled 或 missing）；M2-E2E 第 1 代（入站端口跨进程冲突）；M2-RP 第 1 代（报告更新）。经验：自动审核常把"只读审核"或验收外事项列为未验证项而不能登记，需用独立审核子 Agent 复审；DevKit 容器测试不要并行运行。
- **2026-12-03：M2 已交付**。feature `M2` DONE，最终提交 `8554733`，GitHub CI 运行 47058595605 六个目标全部成功，DevKit 核对了六份产物（证据存于 `.devkit/runtime/features/M2/ci-run-47058595605/`）。报告 `docs/m2/report.md`（第 9 条 CI 在报告撰写时尚未运行，报告如实写为未验证，结果见本条）。待产品经理决定：推迟的 M2 内容（流量与配额告警、在线监控、告警中心、出口探测、换 IP 进度、3x-ui 安装加固文档、Mihomo 配置导入）是否以及何时做；是否修订契约使更换面板主机时必须重新填写令牌；报告第 5 节的 P2 遗留项。
