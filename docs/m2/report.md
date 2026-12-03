# M2 交付报告：3x-ui 只读同步

> 撰写时间：2026-12-03。范围：feature `M2`（M2-BE1、M2-BE2、M2-FE、M2-E2E、本报告），计划 `docs/plan/M2-plan.md`，契约 `packages/contracts/openapi/admin-v1.yaml` 1.1.0-m2。
> 本报告的结论来自真实运行的测试输出与代码。DevKit 在沙箱外对每个任务候选运行规定检查，日志留存在 `.devkit/runtime/features/M2/<任务>/round-<修复世代>/` 下（不入库），各处引用时写明文件。标注为"主控自述"的内容没有另外的存证。没有取得证据的事项写在"未验证项"里，不写成已通过。
> 第一次 DevKit 最终验收失败后，M2-BE1、M2-BE2、M2-E2E 各经过一代修复（见第 4 节），本报告按修复后的状态更新；未改动的任务仍引用 round-0 的日志，修复过的任务引用 round-1 的日志。各条依据的日志出自各任务自己的候选提交。在同一个最终提交上的重跑由 DevKit 最终验收与 DevKit CI 完成；撰写本报告时两者都还没有运行，见第 9 条与第 6 节。

## 1. 结论

M2 计划第 5 节的 9 条验收条件中，第 1–8 条在各任务候选的真实检查中成立；第 9 条（最终提交上的 DevKit CI）在撰写时尚未运行，列为未验证。

交付物：

- 后端 `services/api`：
  - 面板登记与 6 个面板接口；
  - 只读连接器，只发送 `GET /panel/api/server/status` 与 `GET /panel/api/inbounds/list`，M0 留下的写方法已移除；
  - 同步引擎与按 `sync_interval_seconds` 运行的定时同步；
  - 同步来的节点与凭据只读（`409 SYNCED_READ_ONLY`）；
  - 只有上游状态为 `ok` 或 `unknown` 的凭据可以分配；
  - 回收闭环：同步发现客户端已禁用或已删除时，自动释放 IP 并写系统审计；
  - 控制台与系统设置的新字段；
  - 迁移 `0006_panels`。
- 管理后台 `apps/admin-web`：
  - 面板管理页；
  - 节点、凭据页显示来源与上游状态，同步来的条目只读；
  - 分配页对同步凭据不要求声明，显示应在 3x-ui 中禁用哪个客户端，并可立即同步；
  - 分配向导与更换对话框只提供可用的凭据；
  - 控制台提示同步失败的面板与等待超时的回收；
  - 系统设置加入同步周期。
- 验收：
  - `tests/backend` 的真实 3x-ui 容器测试；
  - `tests/e2e` 接入真实 3x-ui 与记录型代理。
- 文档：`packages/contracts/xui/README.md` 收敛为只读子集并写明令牌范围。

## 2. 逐条对照 M2 验收条件

| # | 验收条件 | 结果 | 依据 |
|---|---|---|---|
| 1 | 契约：实现与契约 1.1.0-m2 一致；端到端逐接口校验，面板接口全部覆盖 | 成立 | **后端**：`services/api/cmd/anm-api` 的 `TestAdminRouteContract` 双向比对契约中每个路径与方法和生产路由，并断言契约版本为 1.1.0-m2；该测试在 M2-BE2 的 `round-0/checks-2.log` 与修复后的 `round-1/checks-2.log` 中均为 PASS（主控登记的独立复审报告 `.devkit/runtime/features/M2/M2-BE2/round-0/review.md` 引用了该日志第 113 行）。**端到端**：`tests/e2e/api/contract.test.mjs` 对契约的全部接口发出真实请求，按 JSON Schema 校验每个响应；新增的"3x-ui panels"测试覆盖 `listPanels`、`createPanel`、`getPanel`、`updatePanel`、`syncPanel`、`deletePanel`；最后一项测试要求每个接口都取得过成功响应。M2-E2E 修复后的 `round-1/checks-1.log` 与 `round-1/review-checks.log` 中 22 项测试全部通过，0 失败，0 跳过。 |
| 2 | 权限：新增接口的权限与契约一致；五种角色的权限矩阵全部通过 | 成立 | `tests/e2e/api/permissions.test.mjs` 随契约自动扩展，本次共检查 340 对角色与接口（M2-E2E `round-1/checks-1.log`："340 role and operation pairs examined"），与 `x-permissions.grants` 逐一比对。需要重新验证的接口（含 `createPanel`、`deletePanel`）只向有权限的角色要求重新验证。全部需要会话的接口在无会话时返回 401，全部改写接口在缺少或带错 CSRF 令牌时返回 403。 |
| 3 | 只读：同步全过程平台只发出读取类请求；仓库中不再有调用 3x-ui 写接口的代码 | 成立 | **端到端**：平台只能经记录型代理（`tests/e2e/lib/recorder.mjs`）访问面板；全部套件结束后 `run.py` 读取记录，要求记录非空，且每个请求都是对这两个路径之一的 GET。M2-E2E `round-1/checks-1.log`："33 requests from the platform to the panel, all reads: GET /panel/api/inbounds/list, GET /panel/api/server/status"。**后端**：`TestPanelSync` 经记录代理同步真实 3x-ui 并断言请求方法；`TestConnectorReadOnly`（`services/api/internal/xui/client_test.go:53`）解析连接器源码，凡出现写接口路径即失败。两者在 M2-BE1 `round-1/checks-1.log` 中为 PASS。主控在集成后的工作树中搜索 `services/` 下非测试的 Go 代码，未发现 `clients/add`、`clients/update`、`clients/del`、`setEnable`、`inbounds/add`（主控自述）。 |
| 4 | 同步正确：上游新建、修改、禁用、删除客户端后平台同步相符；重复同步无变化；面板不可达时不改动并如实显示 | 成立 | `tests/backend` 的 `TestPanelSync` 使用锁定摘要的 3x-ui v3.12.0 容器，覆盖以下情形：新建客户端、轮换 UUID、禁用、删除后标为 `missing` 再新建、修改入站端口、禁用入站；第二次同步不产生变化；停掉面板后同步返回 `ok=false`，已有数据不变，控制台 `panels.failing` 为 1。该测试在 M2-BE2 `round-1/checks-2.log` 中为 PASS。不支持的入站（如 VLESS over XHTTP）按主控裁定整体跳过，计入 `inbounds_skipped`（见第 4 节）。 |
| 5 | 凭据可用：同步得到的凭据经 Mihomo 实际连通 | 成立 | `tests/backend/sync_reclamation_test.go` 的 `TestSyncedAllocationReclamation` 用接口返回的节点参数与同步来的凭据密钥启动真实 Mihomo，经面板的 Xray 入站访问测试目标成功；在面板禁用该客户端并同步后，新连接失败。该测试在 M2-BE2 `round-0/checks-2.log` 与修复后的 `round-1/checks-2.log` 中均为 PASS（round-0 的复审报告 `.devkit/runtime/features/M2/M2-BE2/round-0/review.md` 引用了前者第 503 行）。 |
| 6 | 回收闭环：上游建 → 同步 → 分配 → 回收（IP 占用、不可再分配）→ 上游禁用 → 同步后已回收、IP 可再分配；无需声明；释放写入审计 | 成立 | **后端** `TestSyncedAllocationReclamation`：全流程逐步断言，包括释放有一条 `actor_type=system` 的审计、`upstream_disabled_confirmed_by=sync`；并模拟审计写入失败，断言分配、IP、凭据状态全部回滚。修复后又补充两个场景：客户端先过期、或先流量用尽，之后运维才禁用；运维禁用前分配保持待上游禁用、IP 不可再分配，禁用后同步释放并写系统审计（M2-BE2 `round-1/checks-2.log` 为 PASS）。**端到端** `tests/e2e/api/sync.test.mjs` 在真实 API 上重复全流程，并断言该分配没有任何 `allocation.confirm-upstream-disabled` 审计；浏览器流程在三种布局下各走一遍（见第 8 条）。 |
| 7 | 机密：面板令牌与同步来的凭据在库中为密文；响应、审计、日志中无明文 | 成立 | **后端**：`TestPanelSync` 注入哨兵值（随机值、`node-sync` 令牌、客户端 UUID，轮换前后都有），扫描响应、审计与服务日志，M2-BE1 与 M2-BE2 的检查中均为 PASS；面板令牌与凭据密钥用信封加密写入（`services/api/internal/panels`）。**端到端**：面板接口的响应不含令牌；本次运行的 `node-sync` 与 `admin` 令牌、客户端 UUID 在审计日志中均未出现。 |
| 8 | 前端：各状态与只读角色的测试；三种布局走完浏览器流程；无障碍扫描无严重问题 | 成立 | **单元测试**：`apps/admin-web/src/pages/panels/panels.test.tsx` 与 `src/pages/sync.test.tsx` 覆盖加载、空、错误、无权限、只读角色、错误码提示、重新验证后自动重试、令牌不留在页面；M2-FE `round-0/checks-1.log` 为 15 个测试文件 218 项测试通过。**浏览器**：`tests/e2e/web/console.spec.mjs` 在浅色、深色、手机宽度下各走一遍：登记面板、立即同步、同步来的节点与凭据只读、分配同步凭据、回收、运维在 3x-ui 禁用、同步后显示已回收、停用面板；面板页与其对话框经 axe 扫描。M2-E2E `round-1/checks-1.log`："3 passed"。 |
| 9 | CI：最终提交上 DevKit CI 六个目标全部成功，产物核对通过 | **未验证** | 撰写时尚未推送与运行。 |

## 3. 令牌范围的结论

只读同步使用 3x-ui 的 `node-sync` 范围（`services/api/internal/xui/README.md`）：

- **`monitor` 不够用**：`tests/backend/xui_test.go:60-70` 断言 `monitor` 能读版本，但读入站列表返回 403，并且用它登记面板会被拒绝（`502 PANEL_REJECTED`）。
- **`node-sync` 足以完成同步**：`TestPanelSync` 用 `node-sync` 令牌完成全部同步。
- **`node-sync` 本身也授权部分写操作**：依据是 M0 的实测，`docs/m0/capability-matrix.md` 第 3.4 节（`TestPanel/scope`）记录 `node-sync` 允许客户端创建、更新、删除；M2 没有重新测试这一点。也就是说，3x-ui 3.12.0 没有"只能读入站"的范围。所以平台的只读由连接器只发 GET 保证（第 2 节第 3 条的两项测试），不由令牌保证。令牌泄露仍有写入风险，必须按机密保护：平台内信封加密，不回显，不写日志与审计。

## 4. 实现中的裁定与被打回的问题

- **不支持的入站（主控裁定）**：真实面板支持契约 `Transport` 无法表达的传输方式（如 XHTTP）。裁定为：整体跳过这类入站，计入 `inbounds_skipped`，不生成凭据；之前已同步、后来被改成不支持形态的入站，其节点与凭据标为 `missing`。支持更多传输方式留待后续契约修订。
- **M2-BE1**：
  - 第 2 次运行时，`TestUnsupportedPanelVersion` 把镜像拉取的进度输出当成了容器 ID 而失败。这是测试夹具的缺陷，改为先单独拉取后通过。
  - 自动审核为 PASS。
- **M2-BE2**：
  - 第 1 次运行时，`TestPanelSync` 中"禁用入站"的一步失败。原因是 3x-ui 3.12.0 的 `inbounds/update` 会保留已存储的启用状态，测试的禁用没有生效；改用 `inbounds/setEnable` 并在同步前回读确认后通过。只改了测试。
  - 自动审核为 PASS，但列出了验收外的未验证项，按规则不能登记；由独立审核子 Agent 读完整日志复审，结论为 PASS。
- **M2-E2E**：本机迭代中修正了三处测试自身的问题，均不涉及产品行为：失败信息处理空响应、提示条选择器不唯一、手机宽度下隐藏的列。
- **第一次 DevKit 最终验收失败及修复**（每项都按协议由主控依据日志重开责任任务，修复后重新审核、集成，并在新提交上重新验证其余任务）：
  - **M2-BE1，第 1 代（测试夹具）**：最终验收中 `TestUnsupportedPanelVersion` 报 PostgreSQL 60 秒内未就绪（`.devkit/runtime/features/M2/final-c1885953d6904ed4a26a71a8c97a2de9.log`），根因未能证实。修复：数据库夹具每次连接尝试限 3 秒，失败时输出容器日志与最后一次连接错误；3x-ui 夹具在创建容器前就登记清理。自动审核列出验收外的未验证项，由独立审核子 Agent 复审 PASS。另有一个由 M2-BE1 第 2 次运行（拉取进度被当成容器 ID 那次）留下、从未启动的 3x-ui v3.11 测试容器，主控确认来源后删除。
  - **M2-BE2，第 1 代（功能缺陷）**：上述复审发现，一个先过期或先流量用尽、之后才被运维禁用的客户端，同步仍记为过期或流量用尽，而自动释放只认"禁用"或"已删除"；面板启用时管理员声明又被拒绝，这类回收会一直卡住。这违反 M2 计划第 1 节与第 2 节第 5 项，主控按功能缺陷重开 M2-BE2。修复：释放判定改为客户端在面板设置中被禁用（`upstream_enabled` 为假）或已不存在，与过期、流量用尽状态无关；契约不变。补充真实 3x-ui 的回归测试。修复的第 1 次运行中，新增的流量用尽场景因计量时序失败，Codex 调整测试后第 2 次运行通过。
  - **M2-E2E，第 1 代（测试缺陷）**：在新提交上重新验证时，浏览器流程新建入站报端口已占用。原因是 `tests/e2e/lib/xui.mjs` 在各进程中随机取端口段，契约、全链路与浏览器测试是不同进程。修复：新建入站前向面板查询已用端口。自动审核列出验收外的未验证项，由独立审核子 Agent 复审 PASS。

## 5. 遗留的改进项（不影响验收条件成立）

来自各任务的独立审核：

- **P2，M2-BE1**：
  - 面板返回的任何非认证、非版本类错误都报为 `PANEL_UNREACHABLE`，包括响应格式错误、单个畸形客户端、本地令牌解密失败。
  - 一个畸形客户端会让整个面板的同步失败。
  - 建议后续隔离畸形入站，并区分错误原因。
- **P2，M2-FE**：已停用的面板只显示"已停用"，看不到上次同步时间，管理员无法判断数据有多旧。
- **P2，M2-BE2**：`revoking_overdue` 只测了超时情形，缺少"告警时限内计为 0"的反例。
- **P3（安全，建议修订契约），M2-BE1**：只修改面板地址时，平台会把已保存的令牌发往新地址验证，有 `panel:write` 的管理员可借此把令牌导到自己控制的主机。建议改为更换主机时必须重新填写令牌。
- **P3，M2-BE1**：
  - 定时同步逐个串行，且在持有面板行锁的事务内发网络请求（最长 20 秒），可能让声明接口被慢面板阻塞；
  - 定时同步不写审计；
  - `last_synced_at` 只在插入时写入，面板字符串未校验 NUL 与长度；
  - 客户端 flow 或 security 不一致的入站整体跳过，且不给出原因；
  - 连接器保留了同步不用、需要 `admin` 范围的读取方法（只有测试调用）；
  - 哨兵扫描未包含 `monitor` 令牌；
  - 不可达用例经代理的 502，而非直接拨号失败。
- **P3，M2-BE2**：
  - 自动分配区分 `CREDENTIAL_NOT_AVAILABLE` 与 `IP_NOT_AVAILABLE` 的二次查询忽略已尝试的节点，竞争失败时可能答错错误码；
  - 定时同步触发的自动释放没有直接测试（与手动同步共用同一段代码）；
  - 同步释放的审计 `request_id` 与触发它的手动同步请求不关联；
  - 释放规则修复后，3x-ui 只在流量计数里停用、但客户端设置仍为启用的客户端，平台显示为"已禁用"却不会自动释放，需要运维在 3x-ui 中正式禁用或删除；这样更安全，但界面没有说明；
  - 流量用尽场景的测试依赖 3x-ui 流量采集的时序（30 秒轮询上限），换用其他镜像可能不稳定。
- **P3，M2-BE1 第 1 代**：PostgreSQL 测试容器没有固定名称，若 docker 命令超时时守护进程已建好容器，仍可能遗留；超时时报告的最后错误可能只是上下文超时。
- **P3，M2-FE**：
  - 面板或节点列表查询失败时，已停用面板上的待上游禁用分配既没有声明按钮也没有同步按钮；
  - 更换对话框未单独测试上游状态过滤；
  - 从未成功同步的失败面板显示"数据截至 —"；
  - 已停用面板的"立即同步"按钮禁用但不说明原因；
  - 两条节点状态文案未使用；
  - 令牌在关闭对话框后留在内存状态中，直到下次打开。
- **P3，M2-E2E**：
  - 契约测试未断言契约版本号；
  - 重新验证对话框在 3x-ui 部分未做无障碍扫描；
  - 手机宽度下来源与上游状态列被隐藏，未断言其文字；
  - `run.py` 启动面板时，`StepFailed` 以外的异常打印堆栈而不是 FAILED 行（仍会清理并以非零退出）；
  - 选择空闲端口依赖各测试进程依次执行（当前如此），并行执行时仍可能冲突；查询端口时未先检查 HTTP 状态。

本里程碑按计划推迟的内容：流量统计与配额告警、在线状态与"回收后仍在线"告警、告警中心、出口探测、更换 IP 的进度流程、3x-ui 安装与加固文档、Mihomo 配置文件导入。

## 6. 未验证项

| 项 | 对应 `docs/plan/REVIEW-STANDARD.md` 第 2 节第 2 项的延后验证类别 | 说明 |
|---|---|---|
| 最终提交上的 DevKit CI（第 9 条） | 六目标安装包的构建、安装与安装后启动自检（只能在 GitHub 原生 Runner 上进行） | 这是 M2 计划的验收条件，撰写时尚未推送与运行；结果以 DevKit CI 的运行记录为准。 |
| 3x-ui 3.12.0 以外的 3.12.x 补丁版本 | 锁定版本以外的第三方组件版本 | 测试只使用锁定摘要的 3.12.0 镜像；连接器接受 3.12.x，其他补丁版本没有实测。 |
| 经 HTTPS 访问的面板、面板与平台不在同一台主机 | 真实公网环境：HTTPS 与反向代理后的面板、跨主机网络路径 | 测试中的面板在本机回环地址上以 HTTP 访问（契约允许回环 HTTP）；HTTPS 与证书校验没有端到端实测。 |
| Chromium 以外的浏览器（Firefox、Safari） | **不属于**第 2 节的任何类别 | 只在 Chromium 上运行。M2 计划没有把其他浏览器列为验收条件；这里如实列出，不归入延后验证类别。 |

定时同步触发的自动释放没有直接测试，这属于验收条件之外的改进项，已列在第 5 节，不是未验证项。

## 7. 如何复核

- **后端**：
  - `go -C services/api test -count=1 -v ./...`
  - `go -C tests/backend test -count=1 -v ./...`
  - 需要 Docker 与网络（拉取锁定摘要的 PostgreSQL 与 3x-ui 镜像等）。
- **前端**：`npm --prefix apps/admin-web ci && npm --prefix apps/admin-web run test`。
- **端到端**：`python3 tests/e2e/run.py`。最后一行应为 `PASSED: … read-only record`，其前一行列出平台发往面板的请求数与种类。
- **DevKit 留存的检查日志**（`.devkit/runtime/features/M2/` 下）：`M2-BE1/round-1/checks-1.log`、`M2-BE2/round-1/checks-2.log`、`M2-FE/round-0/checks-1.log`、`M2-E2E/round-1/checks-1.log` 与 `review-checks.log`；第一次最终验收的日志 `final-c1885953d6904ed4a26a71a8c97a2de9.log`。
