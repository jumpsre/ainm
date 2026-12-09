# M3i 交付报告：手机卡片列表、筛选栏、审计日志中文化、权限矩阵与自身保护

> **依据：**
> - 计划：`docs/plan/M3i-plan.md`，产品经理 2026-12-09 批准（D-017），采用主控的四项建议；
> - 设计：`docs/design/10-ui-ux.md` 第 4.2.2、4.2.3、4.3、4.5 节；设计稿图片见 `design-preview` 分支提交 `4038deb`。
>
> **写作时点：** 本报告写于最终验证、GitHub CI 与部署之前。第 3 节 5.5（CI、main 快进、部署）在写作时**尚未验证**，结果以 `devctl` 交付记录与部署核对为准。部署含 API 容器，须产品经理另行确认。
>
> **本报告依据的代码：** 集成后的提交 `fa73293`（后端 `f6a4049` + 前端）。截图取自在该提交上的一次完整端到端运行（含三项故障演练，结果 `PASSED`）。

## 1. 内容

### 1.1 后端（M3i-BE，`f6a4049`）

- `GET /audit-logs` 新增 `result=success|failure` 筛选；其他取值（包括空值、大写）返回 400 `VALIDATION_FAILED`。
- **自身保护**（`services/api/internal/auth/admins.go`）：管理员停用自己、去掉自己的 `super_admin` 角色、重置自己的凭据，返回 409 `SELF_PROTECTED`。
  - 检查在 `REAUTH_REQUIRED` 与请求体形状校验之后、`LAST_SUPER_ADMIN` 之前；
  - 被拒请求不改数据，也不写审计记录；
  - 路径中的 UUID 大小写不影响判断。
- `LAST_SUPER_ADMIN` 作为纵深防御保留。
- 契约（`admin-v1.yaml`）在批准前已更新：`result` 参数、`SELF_PROTECTED` 枚举，以及三个接口的 400。

### 1.2 手机卡片列表（计划 3.1，规范 4.5）

- 新增 `useMediaQuery`/`useWide`（768px）。没有 `matchMedia` 时按桌面处理。
- 小于 768px 时，5 页改为卡片或行，不再渲染表格（两者不同时出现）：
  - **IP 分配、IP 资源池、设备管理：** `ListCard`，标题与状态在第一行，下面最多两行信息，操作在右下；
  - **登录日志、审计日志：** `LogList` 紧凑行；审计的一整行是一个按钮，点开详情。
- **操作：** `RowActions` 新增 `layout="card"`。两个以内直接平铺（44px 按钮），更多时第一个平铺、其余收进"更多"。操作的无障碍名称与表格中相同。
- 卡片中的用户链接带下划线（见第 2 节偏差 2）。

### 1.3 筛选栏（计划 3.2，规范 4.2.2）

- **组件：** `FilterBar`、`FilterSelect`、`SearchBox`、`FilterTag`。
  - 标签在框内（"状态：全部"），至少 140px；生效时蓝色描边与浅蓝底；
  - 搜索框带图标，桌面宽 280px，手机占满一行；
  - 任一筛选生效时出现"清除筛选"。
- **手机：** 搜索框加"筛选（n）"按钮，打开底部面板。面板中的修改点"查看结果"才生效，关闭即放弃。
  - 没有搜索框且筛选不超过两个的页面（登录日志），在手机上直接并排显示；
  - 只有搜索框的页面（代理节点），只显示搜索框。
- **应用到 8 页：** 用户管理、设备管理、IP 资源池、IP 分配、代理节点、凭据、登录日志、审计日志。空状态在有筛选时提供"清除筛选"。

### 1.4 审计日志（计划 3.3）

- **中文化：** 冻结的 54 个动作（10 组）与 13 种对象类型，都有中英文名称。
  - 列表、详情显示名称，下方以小号等宽字写出代码；
  - `METHOD /路径` 形式的动作显示为"被拒绝的请求"；
  - 未知动作原样显示代码。
- **词表单一来源：** `audit-vocabulary.json`，单元测试保证它与 `auditActions.ts` 和文案键一致；端到端读取同一份 JSON。
- **筛选：** 时间（全部时间、今天、最近 7 天、最近 30 天、自定义）、动作（分组下拉）、对象类型、操作人、结果，加对象 ID 搜索。
  - "今天"从本地 0 点起；7 天、30 天在选中时按当前时间计算，之后不会因重新渲染而变化；
  - 操作人下拉只对有 `admin:manage` 的管理员显示（会请求 `GET /admins`）；其他管理员点表格中的操作人名字筛选，显示为可移除的标签。
- **导出说明** 放在筛选栏下方。

### 1.5 管理员与角色（计划 3.4）

- **权限矩阵：** 取代原来的角色卡片。
  - 列为 5 个角色，行为 23 项权限，分 5 组（概览、人员、资源、分配、系统）；数据中出现的未知权限归入"其他"组；
  - 单元格是对勾加读屏文字"是"，或"—"加"否"；
  - 表格放在可横向滚动、有名称的区域中。
  - 手机上改为每个角色一张卡片（见第 2 节偏差 1）。
- **自身保护：**
  - 自己那一行的"停用"和"重置凭据"禁用，并写明原因；
  - 编辑自己的角色时，"超级管理员"开关锁定，并说明原因；
  - 服务端拒绝时显示 `error.SELF_PROTECTED` 的文案。

### 1.6 实现中额外修的问题

都是端到端运行发现的：

1. **卡片中的链接只靠颜色区分**（axe `link-in-text-block`）：加下划线。
2. **审计手机行的无障碍名称与可见文字不符**（axe `label-content-name-mismatch`）：改为不设 `aria-label`，见偏差 3。
3. **权限矩阵在手机上需要横向滚动**（宽 646px，屏幕 322px）：手机改为按角色的卡片。
4. **测试脚本：** 手机筛选面板在不截图的运行中仍开着，遮住了下一次点击。改为面板未打开时才打开。

## 2. 与设计、计划字面的偏差

1. **手机上的权限矩阵：** 设计只画了桌面矩阵。6 列在手机上放不下，改为每个角色一张卡片，按分组列出该角色拥有的权限（例如"审计与系统：查看审计日志、导出审计日志"）。冒号与分隔符随界面语言。
2. **卡片中的用户链接带下划线：** 设计稿是蓝字无下划线，axe 要求文字中的链接不能只靠颜色区分。
3. **审计手机行的无障碍名称：** 计划 3.3 写"沿用 `audit.details.of`"。那样名称会取代可见文字，axe 报 `label-content-name-mismatch`。实际做法：一个仅读屏可见的"详情: "前缀，后接整行可见内容。中文下前缀也用半角冒号（P3）。
4. **手机审计行不显示动作代码：** 桌面列表与详情在名称下方显示代码，手机行只显示名称；被拒绝的请求在手机行只显示"被拒绝的请求"，`METHOD /路径` 要点开详情才看到（第 3 次审核的 P3）。
5. **文案键的写法：** 动作代码中的"."、权限中的":"在文案键中写为"-"（例如 `audit.action.allocation-revoke`、`permission.user-read`），因为合约测试只允许模板键使用 `[\w-]+`。
6. **时间的默认值是"全部时间"：** 计划的四个快捷项之外加了默认项，与原来不按时间筛选的行为一致。
7. **桌面审计筛选栏折行：** 1440 宽度下，"结果"下拉折到第二行（见 `after-light-audit-filter-bar-zh`），与设计稿的一行有差别。
8. **断言替换：** 除计划 5.2/5.3 的替换清单外，旧角色卡片的两条断言（文本 `admin:manage user:write` 与三级标题 `Read-only auditor`）随 3.4 的改版换成了矩阵断言，新断言更强（审核记为 P3）。

## 3. 验收对照（计划第 5 节）

### 5.1 后端 — 通过

| 条目 | 依据 |
|---|---|
| 1 `result` 筛选与 400 | `tests/backend/reporting_test.go` `TestAuditResultFilter`：success、failure、不传三种情况的计数；`result=`（空）、`result=SUCCESS`（大写）、`result=other` 返回 400 `VALIDATION_FAILED` |
| 2–4 停用、改角色、重置自己 | `tests/backend/admin_protection_test.go` `TestAdminSelfProtection`（第 39 行起）：三种请求（含大写 UUID 路径）都 409 `SELF_PROTECTED`；`assertAdminRefusal` 断言账号状态、`admin_roles`、`version`、密码、双因素、恢复码不变，会话仍有效，该 `request_id` 无审计记录；同时含 `super_admin` 与其他角色的修改照常成功 |
| 5 对其他管理员照常 | `services/api/internal/auth/service_test.go` 既有用例（约第 362、374、382 行）；审核记为 P3：`tests/backend` 未另加用例 |
| 6 `LAST_SUPER_ADMIN` 仍有效 | `TestLastSuperAdminProtection`（第 73 行起），单独的测试函数，第 84–85 行断言停用与去角色都是 409 `LAST_SUPER_ADMIN` |
| 7 检查顺序 | 同一测试第 48 行起：五种形状错误的请求体先得到 400；`REAUTH_REQUIRED` 由既有 `checkRouteGuards` 覆盖 |
| 8 既有断言 | `service_test.go` 第 337–338 行由 `LAST_SUPER_ADMIN` 改为断言 `SELF_PROTECTED`，未删除 |

检查：`go vet` 与 `go test` 覆盖 `services/api` 和 `tests/backend`，真实 PostgreSQL，第 3 次运行全部通过（前两次失败于环境：第 1 次运行期间 Docker 因系统升级重启，第 2 次被会话中断，均非代码问题）。审核结论 PASS，3 条 P3。

### 5.2 前端单元测试 — 通过

- 19 个测试文件、305 个用例通过（`checks-3.log`）。
- **卡片列表：** `src/pages/m3i.test.tsx` 替换 `matchMedia` 进入手机模式，5 页没有 `table`，有命名列表，操作名与表格相同；桌面仍是表格。
- **筛选栏：** 同一文件：标签在框内、生效时高亮、清除筛选后重新请求只带 `page_size`、"Filters (1)"、关闭面板放弃、点 Show results 才生效、只有搜索框时手机不出现面板按钮。
- **审计日志：** 词表与 JSON、文案键一致；`PATCH /ips/:id` 显示为被拒绝的请求；`rangeStart("today")` 等于本地 0 点；`result`、`from` 参数；操作人下拉只对 `admin:manage`；点名字发送 `actor_id` 并显示可移除的标签；`system.test.tsx` 断言完整参数，并断言非法 ID 不进入请求。
- **权限矩阵：** 5 个角色列、23 行加"其他"、对勾位置与数据一致；手机为按角色的卡片。
- **自身保护：** 自己那一行的停用与重置禁用并带原因；超级管理员开关锁定；假服务端返回 409 `SELF_PROTECTED` 时显示对应文案。
- **全局：** 业务错误清单含 `SELF_PROTECTED`；合约测试中"无无用文案""中英文键一致""`error.*` 与契约一致""生成的类型与契约一致"通过；无障碍测试的断言数量未降。

### 5.3 端到端 — 通过

`python3 tests/e2e/run.py`，真实后端、PostgreSQL、3x-ui，light、dark、phone 三种布局都通过。

- **手机：**
  - 5 页没有 `table`，页面没有横向滚动，每张卡片都在屏幕宽度内，第一张卡片在视口中（`cardsFit`）；
  - 在卡片上完成 IP 编辑、分配回收、确认已禁用；
  - 审计日志打开筛选面板，选"结果：失败"，点"查看结果"，逐行断言都是失败的记录；
  - 卡片列表与底部面板通过 axe。
- **桌面：**
  - "动作：回收 IP"加"时间：今天"后找到本次运行的回收记录；"清除筛选"后下拉回到"全部"，其他动作的记录重新出现；
  - 筛选栏通过 axe。
- **管理员页：**
  - 矩阵中超级管理员一列全为"是"；
  - 自己那一行的"停用"是 `aria-disabled` 并带原因；
  - `POST /auth/reauth` 后带 CSRF 令牌请求 `POST /admins/<自己>/disable`，得到 409 `SELF_PROTECTED`，之后 `/auth/me` 仍为 200。
- **审计译名覆盖：** 读取 `audit-vocabulary.json`，分页检查全部审计记录：每个动作都在清单中或是 `METHOD /路径`，每种对象类型都有译名。

### 5.4 检查 — 通过

- M3i-BE 四项 Go 检查通过；
- M3i-FE：`npm ci`、`typecheck`、`lint`、`test`、`build`、`tests/e2e/run.py`（含三项故障演练）全部 `exit=0`；
- M3i-RP：本报告与 `after-*` 截图。

### 5.5 CI 与上线 — 写作时未验证

- GitHub CI 六个目标与 main 快进在本报告之后进行。
- **部署**需要同时更新节点上的 API 容器与 `admin-dist`，须产品经理另行确认。

## 4. 截图对照

全部在 `docs/m3i/screenshots/`。`design-*` 是批准的设计稿，`after-*` 是本次真实运行的截图（无头 Chromium，手机 390 宽，桌面 1440 宽）。

| 内容 | 设计稿 | 实际（中文 / 英文） |
|---|---|---|
| 手机 IP 分配 | `design-phone-allocations.png` | `after-phone-allocations-waiting-zh.png` / `after-phone-allocations-waiting.png` |
| 手机 IP 资源池 | `design-phone-ips.png` | `after-phone-ips-cards-zh.png` / `after-phone-ips-cards.png` |
| 手机设备管理 | `design-phone-devices.png` | `after-phone-devices-cards-zh.png` / `after-phone-devices-cards.png` |
| 手机登录日志 | `design-phone-login-logs.png` | `after-phone-login-logs-zh.png` / `after-phone-login-logs.png` |
| 手机审计筛选面板 | `design-phone-audit-filter-sheet.png` | `after-phone-audit-filters-panel-zh.png` / `after-phone-audit-filters-panel.png` |
| 手机审计日志行 | `design-phone-audit.png` | 面板截图的背景中可见；行列表由端到端断言 |
| 桌面审计筛选栏 | `design-desktop-audit-filters.png` | `after-light-audit-filter-bar-zh.png` / `after-light-audit-filter-bar.png`，深色 `after-dark-audit-filter-bar*.png` |
| 管理员与角色 | `design-desktop-admins-roles.png` | `after-light-admins-roles-zh.png` / `after-light-admins-roles.png`，深色 `after-dark-admins-roles*.png` |

截图中的数据是端到端测试生成的（用户名如 `e2e-…`），与设计稿的示例数据不同。管理员页截图只到矩阵标题处；矩阵内容由端到端断言覆盖。

## 5. 遗留与未验证

### 5.1 审核意见（不阻断）

- **后端（3 条 P3）：** `tests/backend` 未另加"对其他管理员照常"的用例；角色请求体改为 `[]*string`，使 `[null]` 更早以形状错误拒绝；审核时日志截断。
- **前端（1 条 P2、8 条 P3）：**
  - P2：手机卡片的单元测试只断言了 3.1 字段表的一部分（分配的到期与默认徽标、IP 的地区与"分配给"、设备的系统/版本/最后在线、登录日志的时间/账号类型/来源 IP、审计的操作人与时间未断言）。代码已渲染，截图可见，但这些字段回归时单元测试发现不了。
  - P3：偏差 3、4、8；手机"结果：失败"后未等新请求就逐行断言；词表测试只检查代码到文案键一个方向；`resourceText` 只剩旧测试在用；"时间：自定义"未填日期时，空状态不带"清除筛选"；`FilterSelect` 同时有 `htmlFor` 与 `aria-label`，测试证明不了标签关联。
- 前端第 1 次审核的 4 条 P2（代理节点手机上出现空面板、`SELF_PROTECTED` 文案未经渲染测试、卡片未直接断言在视口内、桌面清除筛选后未断言恢复）已在第 3 次提交中修复并有测试。

### 5.2 未验证（按 REVIEW-STANDARD 第 2 节）

- **平台：** CI 六个目标要到交付时才能证明；后台前端检查与端到端只在 linux-amd64 上运行。
- **生产部署：** 未进行；API 容器与 `admin-dist` 的替换须产品经理确认后进行，再经 Cloudflare 核对。
- **真实人工使用（延后验证类别）：**
  - 截图来自无头 Chromium；
  - 真机手机的触控、底部面板与安全区、各浏览器原生 `datetime-local` 控件，都没有实测；
  - 中文界面的宽度只有截图，没有自动断言（端到端固定使用 en-US）。
