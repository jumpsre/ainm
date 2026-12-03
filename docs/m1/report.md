# M1 交付报告：控制面与管理后台核心

> 撰写时间：2026-12-02，2026-12-03 更新。范围：feature `M1`（BE1–BE6、FE1–FE4，已合并）、接续它的 feature `M1b`（FE、OPS、E2E、CI、本报告），以及补做默认网络策略页面的 feature `M1c`（FE、E2E、本报告的更新）。
> 本报告的每条结论都来自真实运行的测试输出与代码（标注为"实现者自述"或"主控自述"的几处除外）。GitHub 上各次 CI 运行的结果取自 GitHub，可凭运行编号复核；主控用 `gh` 取回的任务清单与日志，以及 DevKit 自己的交付记录，留存在 `.devkit/runtime/features/` 下（不入库），各处引用时写明文件。没有取得证据的事项写在"未验证项"里，不写成已通过。
> 各条依据的日志出自各任务自己的候选提交；在同一个最终提交上的重跑由 DevKit 最终验收与 DevKit CI 完成，后者见第 10 条。

## 1. 结论

M1 计划的 10 条验收条件在 feature `M1b` 的最终提交 `be2a62e` 上全部成立（其后 M1c 的最终提交上，第 10 条的 CI 尚未运行，见下一段）。第 1–9 条有本机真实测试的证据；第 10 条：DevKit CI 运行 46914086787 的第 4 次尝试六个目标全部成功，DevKit 核对了六份产物并把 M1b 记为完成。

其后 feature `M1c` 补做了默认网络策略的后台页面（产品经理 2026-12-03 决定，D-009）。M1c 只改了后台前端、端到端验收与本报告；**M1c 最终提交上的 DevKit CI 在撰写本次更新时尚未运行**，列为未验证。

交付物：

- 后端 `services/api`：管理 API（契约 `packages/contracts/openapi/admin-v1.yaml` 1.0.1-m1 的全部 70 个接口）、数据库迁移、命令行（`serve`、`migrate up|down`、`admin create-superadmin`）、到期处理任务。
- 管理后台 `apps/admin-web`：登录与双因素、运营控制台、用户、设备、IP 资源池与批量导入、节点与链接导入、凭据、IP 分配与回收、默认网络策略、审计日志、登录日志、管理员与角色、系统设置、我的账号。
- 部署 `deploy/compose`：Caddy、API、PostgreSQL、定时备份，密钥生成、备份与恢复脚本及说明。
- 验收 `tests/e2e`：端到端验收套件；`tests/backend`：跨模块后端测试；`ci/`：DevKit CI 适配。

## 2. 逐条对照 M1 验收条件

| # | 验收条件 | 结果 | 依据 |
|---|---|---|---|
| 1 | 契约：全部接口与契约一致；端到端测试对真实 API 逐接口校验响应结构 | 成立 | `tests/e2e/api/contract.test.mjs`：对契约的 70 个接口逐一发出真实请求，用 JSON Schema（Ajv 2020）按契约校验每个响应，状态码必须是契约声明过的；最后一项测试要求每个接口都取得过成功响应，否则失败。后端各包另有"路由与契约一致"测试（`TestAuthAndAdminRoutesMatchContract`、`TestRegisteredRoutesMatchUsersAndDevicesContract`、`TestInventoryRoutesMatchContract`、allocation（含 policies 子用例）、reporting、settings 各包的 `TestRoutesMatchContract`）。 |
| 2 | 权限：每个接口、每种角色的实际结果与契约一致；未登录被拒；缺少 CSRF 令牌被拒 | 成立 | `tests/e2e/api/permissions.test.mjs`：62 个接口 × 5 种角色共 310 对，与契约 `x-permissions.grants` 逐一比对；退出登录对 5 种角色各用独立会话验证；全部需要会话的接口在无会话时返回 401；全部以会话认证的改写接口在缺少或带错 CSRF 令牌时返回 403 `CSRF_FAILED`。7 个不需要权限的接口（健康检查与 6 个登录步骤）不在角色矩阵内，由契约测试覆盖。 |
| 3 | 独享分配：100 个并发分配同一 IP 恰好 1 个成功；并发自动选取无重复无超发；直接写入冲突记录被数据库拒绝 | 成立 | `tests/backend` 的 `TestAllocationContention`：100 个并发请求分配同一 IP，恰好 1 个 201，其余 409 `IP_ALREADY_ALLOCATED`；21 个并发自动选取争 7 个 IP，成功 7 个且 IP 与凭据均不重复。`services/api/cmd/anm-api` 的 `TestPostgresLifecycle`：绕过应用直接插入冲突分配，被唯一索引 `uq_alloc_exclusive` 拒绝（SQLSTATE 23505）。100 个请求各用一个独立的管理员会话，因此不会被"同一管理员的请求串行"这一机制排成队（早先一轮只用了 12 个会话，审核指出后已改为 100 个，并经复审确认）。 |
| 4 | 回收：回收后为"待上游禁用"，IP 不可再分配；管理员确认后 IP 才空闲；确认写入审计 | 成立 | `TestAllocationLifecycle`（后端）：回收后分配为 `revoking`、IP 仍被占用；确认后分配为 `revoked`；审计中恰有一条 `allocation.confirm-upstream-disabled`，带确认人。`TestDisabledIPStaysDisabledAfterReplacement`：被标为停用的 IP 在确认后不会回到空闲。端到端契约测试与浏览器流程对同一过程在真实 API 上再次断言（回收后再分配同一 IP 返回 409；确认后 IP 为 `available`）。 |
| 5 | 认证：初始密码首次登录必须修改；未绑定双因素不能进入；验证码不可重放；恢复码一次性；停用管理员会话立即失效；最后一个超级管理员不能被停用或降级 | 成立 | `services/api/internal/auth` 的 `TestAdminAuthenticationAndManagement`、`TestProgressiveDelayByAccountAndAddress`、`TestCredentialDeadlineSurvivesDisconnectAndBoundsWait`、`TestPasswordVerification`。端到端契约测试在真实 API 上走完首次登录全流程，并断言：初始密码用过后失效；恢复码第二次使用返回 401；停用后登录返回 `ACCOUNT_DISABLED`；重置凭据后回到修改密码一步。 |
| 6 | 机密：凭据与 TOTP 密钥在库中为密文；响应、审计、日志中不出现明文；查看明文需重新验证并留审计 | 成立 | `TestEnvelopeAuthenticatesRowAndContents`（密文绑定所在行）；`TestInventoryAPI`（向各接口注入哨兵值后扫描响应、审计与服务日志）；`TestUserDeviceAdministration`（库中没有可还原出初始密码的列）。端到端：凭据在创建与列表响应中不含明文；查看明文在未重新验证时返回 403 `REAUTH_REQUIRED`；本次运行产生的密码、TOTP 密钥、恢复码在审计日志与登录日志中均未出现。 |
| 7 | 审计：需求 5.12 中属于 M1 的事件都有审计记录；审计表对应用账号不可改不可删 | 成立 | 逐项断言见 `TestAdminAuthenticationAndManagement`（登录、权限变更）、`TestUserDeviceAdministration`（用户创建修改停用、设备停用解绑）、`TestAllocationLifecycle`（分配与回收）、`TestInventoryAPI`（节点修改）。`TestPostgresLifecycle`：应用账号对 `audit_logs` 执行 UPDATE、DELETE、TRUNCATE 均被数据库以权限不足拒绝。 |
| 8 | 迁移与备份：迁移可升级可回滚；备份可恢复到空库并通过数据核对 | 成立 | `TestPostgresLifecycle`：`migrate up` 后表清单符合预期，`migrate down` 后清空，再次升级成功。`TestBackupRestore`：对运行中的库执行仓库的 `backup.sh`，把加密归档用 `restore.sh` 恢复到空库，逐表比对行数与全部行内容；对非空库恢复被拒绝。`TestComposeStartup`：用仓库的 Dockerfile 与 `compose.yaml` 真实起栈，迁移成功退出、API 健康、经 Caddy 访问成功、数据库不映射到宿主机、API 进程被终止后自动恢复、迁移前备份按保留数量清理。 |
| 9 | 前端：四种状态；浏览器测试覆盖关键流程；浅色、深色、手机宽度各跑一遍；无障碍扫描无严重问题；生产构建不含 Mock 数据 | 成立 | `apps/admin-web` 组件测试在 M1b 交付时为 187 项、M1c 加入策略页面后为 198 项（各页面的加载、空、错误、无权限状态；只读角色的按钮禁用与原因）。两个页面有例外：系统设置没有空状态的测试（它总有一份设置，空状态不适用）；我的账号只测了会话列表的加载与错误状态（当前会话总是存在，接口只要求已登录，空与无权限状态到达不了）。`tests/e2e/web/console.spec.mjs`：在真实 Chromium 中对真实 API 与数据库，以浅色、深色、手机宽度（390 像素）各跑一遍：首次登录（改密码、绑定双因素、恢复码）、添加节点与凭据、导入 IP、建用户、分配、回收、确认上游已禁用，M1c 起还包括修改并保存默认网络策略，关键状态同时对页面与真实 API 断言；每种布局用 axe 扫描页面与对话框状态（M1b 交付时 21 个，M1c 加入策略页面及其确认对话框后 23 个），严重与关键级别的问题为零。生产构建扫描无 Mock 标记（`contract.test.ts`）。 |
| 10 | CI：DevKit CI 在最终提交上六个目标全部成功，产物核对通过 | 成立（M1b 的最终提交 `be2a62e`）；M1c 的最终提交**未验证** | 经过如下，各次的任务清单留存在 `.devkit/runtime/features/M1b/ci-run-46906516444/` 与 `.devkit/runtime/features/M1c/ci-run-46914086787/`。**运行 46906516444**（提交 `9c69b06`）：Linux amd64 成功（任务总时长 13 分 40 秒，检查阶段 759 秒，预算 1680 秒，含全部 Go 测试、后台前端检查与端到端验收）；Linux arm64 成功；macOS 与 Windows 四个目标失败，失败步骤都是 `go -C services/api test`——API 的测试用 Docker 启动 PostgreSQL，两个 macOS 目标与 Windows arm64 的 Runner 上没有 docker，Windows amd64 上有 docker 但 PostgreSQL 镜像没有 Windows 版本，而 `ci/devkit_checks.py` 当时仍让所有目标运行 API 的测试。修正：API 的测试只在两个 Linux 目标上运行，macOS 与 Windows 上只做 `go vet`（产品经理 2026-12-03 确认，D-008）。**运行 46914086787**（提交 `be2a62e`，含上述修正）共四次尝试：第 1 次五个目标成功，macOS arm64 的结论为 cancelled——GitHub 对该任务的记录（留存为 `attempt-1-macos-arm64-job.json` 与 `attempt-1-macos-arm64-annotations.json`）是：没有分配 Runner（runner_id 为 0）、没有执行任何步骤（steps 为空）、任务在约 15 分钟后结束，并附有 GitHub 的说明"The job was not acquired by Runner of type hosted even after multiple attempts"和"Due to capacity constraints, jobs targeting macOS arm64 runners may experience longer queue times"；第 2 次只重跑该任务，记录相同（`attempt-2-…`）；第 3 次只重跑该任务，成功，但随后 `devctl ci verify` 报"Required artifact missing/expired/duplicated: devkit-macos-amd64-be2a62e…-3"而拒绝通过（主控自述：这条输出没有留存；与之相符的是产物名带尝试编号，而第 3 次只有 macOS arm64 一份产物属于该次尝试）；第 4 次六个任务全部重跑，**六个目标全部成功**，DevKit 下载并核对了六份产物（`devkit-<目标>-be2a62e…-4`），把 feature M1b 记为 DONE（`.devkit/runtime/features/M1b/delivery.json`：final_commit 为 `be2a62e`，带 CI 证据）。四次尝试之间代码没有任何改动。**M1c**：其最终提交上的 DevKit CI 在撰写本次更新时尚未运行，没有证据。另：实现者于 2026-12-02 在本机（Linux amd64）把 `ci/devkit_checks.py` 完整运行过一次，结果通过，用时约 7 分钟；这次运行的日志没有入库，属于实现者自述，不是经审核的证据。 |

各任务的独立审核结论与真实检查日志保存在 `.devkit/runtime/features/M1/`、`.devkit/runtime/features/M1b/` 与 `.devkit/runtime/features/M1c/`（不入库）。

## 3. M1 为什么由 M1b 接续

端到端验收第一次在真实浏览器中运行时，axe 报告了严重级的无障碍问题：浅色主题下着色徽标与当前导航项的文字对比度低于 4.5:1（实现者在那次运行中看到 axe 报告的数值为 4.01、4.14 与 4.36；那次运行发生在端到端任务提交之前，没有 DevKit 日志，数值属实现者自述）；部分行内按钮的无障碍名称不包含其可见文字。修复需要改动已完成的前端任务，而 DevKit 不允许在后续任务已准备时重开已完成任务。产品经理于 2026-12-02 同意废弃 M1 的剩余部分并批准 M1b（决策 D-007）。M1 已合并的成果全部保留。

M1b 同时把 M1 期间契约维护者做出的解释写入契约（1.0.0-m1 → 1.0.1-m1），不增删接口，共七处，见 `docs/plan/M1b-plan.md` 第 4 节。其中一处是改正：`Policy` 模型原写法无法被任何响应满足。

## 4. 实现过程中被审核打回并修复的问题

为便于判断质量，列出独立审核判定不通过或在真实 CI 中失败的各次及原因（均已修复并复审通过）：

| 任务 | 原因 |
|---|---|
| M1-BE2 | 登录渐进延迟可因客户端断开而绕过；限流可被第三方用来让合法管理员无法登录；没有请求体的绑定双因素接口在缺少内容类型时返回契约未声明的 400，首次绑定会卡住 |
| M1-BE3 | 按主控最初的裁定，幂等重放会把初始密码以可还原的密文落库，违反"密码只存哈希"；裁定已撤回并改正 |
| M1-BE5 | 确认上游已禁用后，被管理员标为异常或停用的 IP 会被改回空闲 |
| M1-BE6 | 部署文件中 API 与 Caddy 的内网地址冲突，全新部署起不来；此前没有任何检查真实起栈 |
| M1-FE1 | 尺寸与颜色未全部来自设计令牌；对话框焦点处理等 |
| M1-FE2 | 乐观锁冲突后再次保存会用旧表单覆盖他人修改 |
| M1-FE3 | 幂等键在请求得到明确答复后不作废，相同请求的第二次操作被当作重放 |
| M1b-E2E | 失败演练对"非零退出"的断言不可能触发；退出登录只验证了一种角色而标题声称全部 |
| M1b-CI | 为 CI 选择 Node.js 时只设了一个下限（20.19），而前端测试工具只接受 22.22.2 起的 22.x、24.15 起的 24.x 或 26 以上；合并后因进度输出不即时刷新重开修复一次；真实 CI 运行中 macOS 与 Windows 四个目标失败后又重开修复一次（见验收条件 10），修正后的脚本已在运行 46914086787 中六个目标上通过 |

## 5. 遗留的改进项（不影响验收条件成立）

审核定级为 P2 的：

- **CI 覆盖**：API（`services/api`）的测试不再在 macOS 与 Windows 的四个目标上运行，那里只做 `go vet`（类型检查，不链接、不运行）。API 只部署在 Linux 上，两个 Linux 目标仍完整测试；桌面客户端与设计令牌在六个目标上的测试不变。这是相对 M0 时 CI 覆盖的一次缩减，而且发生在 CI 失败之后；协议规定不得以降低覆盖率逃避失败。这些测试在那四个平台上本来就无法运行（没有可用的 Linux 容器环境）。产品经理已于 2026-12-03 确认接受这一调整（`.ai/DECISIONS.md` D-008）。
- **策略页面的规则数量**：契约允许最多 2000 条分流规则，页面把每条规则都直接渲染为输入控件，并在每次按键时重新校验整份表单；规则接近上限时输入可能明显卡顿。规则较少时没有问题，建议规则变多后改为分页或虚拟化。

- **部署**：迁移前备份的清理按文件修改时间排序，服务器时钟回拨时可能删掉本次刚生成的备份。
- **端到端套件**：失败演练的子进程被强制终止时，它启动的容器与临时目录可能残留；演练不核对失败原因的文字；环境中残留 `E2E_REPO` 或 `E2E_SKIP_DRILLS` 时不拒绝运行。
- **配置生成（后续里程碑必须遵守）**：保留期内被停用或到期用户的分配记录仍为"生效中"，为客户端生成配置时必须显式排除这些用户。

功能缺口：

- ~~默认网络策略没有后台页面~~ **已在 M1c 补做**：后台"策略"分组下的"网络策略"页面（路由 `/policy`）。依据：`apps/admin-web/src/pages/policy/policy.test.tsx`（11 项：与契约取值范围一致的校验、整份保存且只在确认后发送、规则增删与顺序、版本冲突后必须先载入最新内容且不覆盖他人修改、只读角色、加载/错误/无权限状态），M1c-FE 的 DevKit 检查日志中前端共 198 项通过；端到端浏览器流程在浅色、深色、手机宽度下各修改并保存一次策略，随后用真实 API 核对保存内容、版本递增与修改人，并对页面与确认对话框做无障碍扫描（M1c-E2E 的 DevKit 检查日志：19 项接口测试、3 项浏览器流程通过）。
- **导入报告的逐行失败原因不能本地化**：契约中它是服务器返回的自由文本，没有错误码。
- **审计导出只按时间范围与动作筛选**（契约如此），界面已说明其他筛选条件不作用于导出文件；一次最多 5000 条。
- **节点表单没有"粘贴链接回填"**，链接通过"导入链接"批量导入；地址区域只有服务器地址与出口 IP 数量两项（契约 M1 没有入口 IP 与实测出口字段）。
- **TOTP 绑定页没有二维码**，只有密钥文本与 `otpauth://` 链接。

审核定级为 P3 的（摘要，完整内容见各任务的审核报告）：登录的全局 18 个准入名额可被单一来源的并发请求占满，期间其他管理员登录返回 429；自动选取在候选 IP 全部被其他事务锁住时可能误报"没有可用 IP"；端到端套件的登录辅助函数对第一次"验证码无效"无条件重试一次，可能掩盖服务端的偶发拒绝；无障碍扫描只用 WCAG 2.0/2.1 的 A 与 AA 规则；权限矩阵用不存在的 ID 与空请求体发请求，发现不了接口处理函数内部按角色做的额外限制；控制台"即将到期"列表无条数上限、设备总数包含已解绑设备；审计导出在持有管理员行锁的事务内落盘；链接导入对部分现实变体偏严（带 plugin 的 Shadowsocks、VMess 的 HTTP 伪装等逐条报告失败）；`ReasonDialog` 等三个对话框在请求进行中仍可关闭；分配向导的部分步骤与次要对话框未做无障碍扫描；端到端套件的 `listens()` 依赖 `/proc`，只能在 Linux 上运行；Caddy 按来源 IP 限制的示例未经测试加载。

文档需要同步（docs 在本 feature 中被锁定，留待下一次计划修订）：`docs/architecture/17-m1-implementation-notes.md` 约定的 `ippool/`、`nodes/`、`credentials/` 三个包实际合并为 `inventory`；`proxy_credentials.deleted_at` 软删除列未写入 `docs/architecture/08-database.md`；测试直接依赖 `github.com/goccy/go-yaml`；`docs/design/10-ui-ux.md` 的客户端设计需更新为产品经理确认的第三版（`design-preview` 分支）。

## 6. 未验证项

与 `docs/plan/REVIEW-STANDARD.md` 第 2 节的延后验证类别对应：

| 未验证项 | 类别 |
|---|---|
| feature `M1c` 最终提交上的 DevKit CI：六个目标全部成功、产物下载与哈希核对（M1b 的最终提交 `be2a62e` 上已成立，见验收条件 10） | 第 2 节列举类别"六目标安装包的构建、安装与安装后启动自检（只能在 GitHub 原生 Runner 上进行）" |
| 后台前端检查与端到端验收（含 M1c 新增的策略页面流程）在 M1c 最终提交上、GitHub 的 Linux amd64 Runner 上的运行 | 不在五个列举类别之内；属于第 2 节总则所说"需要本项目当前没有的环境才能验证"（只能在 GitHub Runner 上确认）。不含策略页面的版本已在提交 `be2a62e` 上通过（依据是运行 46914086787 第 4 次尝试中 Linux amd64 任务的结论为 success，以及 `ci/devkit_checks.py` 在该目标上运行这些检查；该次任务的日志没有留存，留存了日志的是运行 46906516444）；含策略页面的版本在本机（Linux amd64）已真实运行并通过 |
| 真实域名下的自动 HTTPS 证书、443 端口、公网反向代理后的后台；默认内网子网与现网是否重叠 | 第 2 节列举类别"真实公网环境：HTTPS 与反向代理后的面板、跨主机网络路径" |
| 后端服务在 macOS、Windows 上的运行（CI 在这两个平台上只对它做 `go vet`）；在 Linux arm64 上，API 的测试在 CI 中通过，但部署栈与端到端验收只在 Linux amd64 上运行 | 第 2 节列举类别"在 macOS、Windows 或 Linux arm64 上的实际运行行为" |
| Safari 与真实手机浏览器上的表现（自动化只运行 Chromium，手机宽度为模拟） | 不在五个列举类别之内；第 2 节总则，并已在 M1 计划"延后验证"登记 |
| Firefox 上的表现 | 已在 M1 计划"延后验证"登记。审核指出它其实可以在本机用 Playwright 验证，并不需要额外环境；本里程碑没有做，建议后续补上 |
| 生产规模数据量下的性能（列表、导出、并发分配） | 不在五个列举类别之内；第 2 节总则，并已在 M1 计划"延后验证"登记 |

另有一项不属于延后类别、需要人工确认的事项：部署说明 `deploy/compose/README.md` 的步骤由自动测试执行了起栈、迁移、备份与恢复，但没有人按文档从头手工部署过一遍。

## 7. 如何复核

```
go -C services/api test -count=1 -v ./...
go -C tests/backend test -count=1 -v ./...        # 需要 Docker
npm --prefix apps/admin-web ci && npm --prefix apps/admin-web run test
python3 tests/e2e/run.py                           # 需要 Docker、Go、Node.js（见下）
python3 -m unittest discover -s ci -p 'test_*.py' -v
```

Node.js 的版本要同时被两个锁文件里的全部工具接受：22.22.2 及以上的 22.x、24.15 及以上的 24.x，或 26 及以上（`tests/e2e/README.md` 已在 M1c 中改为同样的说法）。
