# M3i 计划：管理后台第三批：手机卡片列表、筛选栏、审计中文化、权限矩阵与自身保护

> 状态：**已确认**（2026-12-09）。产品经理确认了设计稿（`design-preview` 分支 `4038deb`，画布 https://claude.ai/artifact/5R1RPmz9FZERWfh9Hb4fsu），桌面左侧菜单按反馈修正后答复"同意批准开始干活"。
>
> **依据：**
> - M3h 审查中列为"需先出设计稿或先确认"的部分（审查编号 B1 正式方案、G1、C1、C2、G3、权限矩阵、禁止停用自己）；
> - 只读核对：哪些只靠前端就能做，哪些需要后端改动，哪些缺少数据。
> - 计划与契约草稿另经一次独立审查（2 条 P1、7 条 P2、若干 P3），意见已全部并入。
>
> **待确认的 4 点，按建议执行：**
> 1. 审计日志的"操作人"下拉只对超级管理员显示。列出管理员需要 `admin:manage` 权限，其他角色可以点表格里的操作人名字来筛选。
> 2. 时间快捷项：今天、最近 7 天、最近 30 天、自定义。另有默认的"全部时间"，与现在的行为一致。
> 3. 自身保护：不能停用自己，不能去掉自己的超级管理员角色，也不能对自己执行"重置密码与双因素验证"。改自己的密码，在"我的账号"里进行。
> 4. 各页卡片的字段按设计稿。

## 1. 目标

1. 手机上，IP 分配、IP 资源池、设备管理、登录日志、审计日志 5 页由表格改为卡片列表，或紧凑的行列表。
2. 所有列表页使用同一个筛选栏：
   - 桌面：一行筛选；
   - 手机：搜索框占满一行，其余筛选在底部面板里。
3. 审计日志：
   - 动作和对象类型显示中文名，筛选改为下拉；
   - 加时间快捷项；
   - 加"结果"筛选；
   - 超级管理员可以按操作人筛选。
4. 管理员页：
   - 显示角色 × 权限矩阵；
   - 管理员不能停用自己、不能降低自己的权限、不能重置自己的凭据。服务端也拦截这些请求。

**不改：** 客户端、IP 分配逻辑、其余接口的形状；不新增依赖。

**不在本批（M3j 或以后）：**
- 控制台改版：缺少节点健康和统计口径的数据；
- 用户详情：两栏概况、"操作记录"标签页；"用量"标签页没有接口；
- 网络策略的规则编辑器和固定保存栏；
- 批量导入的步骤条；
- 标签徽标的描边样式；
- 分页计数；
- 其余列表页（用户、代理节点、3x-ui 面板、凭据、管理员、会话）的手机卡片。这几页仍用 M3h 的三列表格。

## 2. 契约变更（批准前提交，由 Claude 负责）

文件：`packages/contracts/openapi/admin-v1.yaml`。

1. **`GET /audit-logs`** 新增查询参数 `result`，取值 `success` 或 `failure`，精确匹配。不传时与现在一样返回全部。导出接口 `/audit-logs/export` 不变。
2. **新错误码 `SELF_PROTECTED`**（409）：管理员对自己的账号做以下操作时返回：
   - `POST /admins/{id}/disable`；
   - `PUT /admins/{id}/roles`，新角色中去掉了 `super_admin`；只增减其他角色、保留 `super_admin` 不受影响；
   - `POST /admins/{id}/reset-credentials`。
3. **检查顺序：**
   - CSRF、权限和"需要再次确认身份"的检查照旧在前（`wrap`）；
   - 然后是请求体形状的校验（400）；
   - 然后是自身检查（409 `SELF_PROTECTED`），放在任何写操作（`replaceRoles`、`revokeAll`、改密码）之前；
   - 然后是未知角色等业务校验，最后是"至少保留一个超级管理员"（`LAST_SUPER_ADMIN`）；
   - "自己"按 UUID 值比较调用者与目标，路径中大写的 UUID 也算本人。
   - 请求被拒绝时，不改动任何数据，不吊销会话，**不写审计记录**（与 `LAST_SUPER_ADMIN` 等业务拒绝一致：事务整体回滚）。
4. **描述文字：** 三个接口的 `description` 写明这条规则，以及"拒绝时不写审计"。
5. **`LAST_SUPER_ADMIN` 的地位：** `admin:manage` 只授予超级管理员，调用者本身就是启用的超级管理员，所以加上自身检查后，正常 API 不会再走到 `LAST_SUPER_ADMIN`。它保留为纵深防御，不删除。
6. **400 响应：** `GET /audit-logs`、`GET /login-logs` 和 `PUT /admins/{id}/roles` 在契约中补上 400（参数或请求体不合法），与服务端的实际行为一致。
7. 契约的 `info.version` 不变。

## 3. 设计

规范写入 `docs/design/10-ui-ux.md`：
- 新增 4.2.2"筛选栏"；
- 修订 4.5"手机卡片列表"；
- 4.3 的"审计日志"一节加中文化与筛选的说明。

### 3.1 手机卡片列表（宽度 < 768px）

**实现要点：**
- `Dialog` 的 `side` 由布尔值改为 `"left" | "bottom"`，`Drawer` 相应修改。
- `RowActions` 的 `layout="card"` 不带 `hidden md:flex` / `md:hidden` 这类断点类，按钮用 44px 的尺寸。

**切换方式：**
- 新增 `useMediaQuery("(min-width: 768px)")`：桌面渲染表格，手机渲染卡片，同一时刻只渲染一种。
- 环境中没有 `matchMedia` 时按桌面处理，所以单元测试默认看到表格。
- 卡片另有单元测试，通过替换 `matchMedia` 进入手机模式。

**卡片规则（5 页通用）：**
- 第一行：主标识在左，600 字重；状态徽标在右。
- 第二、三行：最多两行次要信息，12–13px，灰色，空值写"—"。
- 右下角操作：
  - 最多 2 个时全部显示；
  - 超过 2 个时显示最常用的一个，再加"更多"菜单（⋯）；
  - 危险项排在菜单末尾，用红字。
  - 实现：`RowActions` 新增 `layout="card"`，在卡片中使用桌面的排列方式，按钮高 44px。
- 尺寸：卡片间距 12px，内边距 16px，圆角 8px，触控目标不小于 44px。
- 日志类（登录日志、审计日志）用紧凑的行列表，不放按钮。审计日志整行可点，打开详情。

**各页卡片字段：**

| 页面 | 第一行 | 第二行 | 第三行 | 操作 |
|---|---|---|---|---|
| IP 分配 | IP（等宽）+ 默认徽标；状态 | 用户（链接）· 节点 | 凭据 · 到期 | 与 M3h 的行操作相同；待上游禁用的说明写在第三行之下 |
| IP 资源池 | 地址（等宽）；状态 | 标签 | 地区 · 节点；底部写"分配给 用户/—" | 编辑 + ⋯ |
| 设备管理 | 设备名；状态 | 用户（链接） | 系统 · 客户端版本 · 最后在线 | 停用或启用、解绑；已解绑的设备没有操作 |
| 登录日志 | 登录名；结果 | 时间（到秒）· 账号类型 · 来源 IP | 失败原因（红字，有失败原因时才显示） | 无 |
| 审计日志 | 动作中文名；结果 | 对象（类型 · 短 ID） | 操作人 · 时间（到秒） | 整行打开详情 |

### 3.2 筛选栏（所有列表页）

**桌面：**
- 搜索框宽 280px，在最左；带放大镜图标，没有可见标签，只有 `aria-label`。
- 下拉最小宽度 140px，标签写在控件里，例如"状态：全部"。
  - 实现：新组件 `FilterSelect`。`<label>` 在边框内左侧，后面是原生 `<select>`。
- 有筛选生效时：
  - 该控件高亮：主色边框，浅主色底；
  - 末尾出现"清除筛选"，点击后所有筛选回到默认值。
- 控件放不下时换行。
- 页面的列表为空、并且有筛选生效时，空状态附带"清除筛选"按钮。

**手机：**
- 搜索框占满一行，其余筛选收进"筛选（n）"按钮。n 是生效的筛选数。
- 点"筛选"打开底部面板：
  - 新增 `Dialog` 的 `side="bottom"` 形态；
  - 面板里是各项筛选，底部有"清除筛选"和"查看结果"两个按钮；
  - 筛选值在面板里先暂存，点"查看结果"后才生效；关闭面板则放弃改动。
- 页面没有搜索框、并且只有不超过 2 个筛选时（登录日志），直接并排显示，不用底部面板。

**适用页面：**
- 用户管理、设备管理、IP 资源池、IP 分配、代理节点、凭据、审计日志、登录日志；
- 只有搜索框的页面（代理节点），只统一搜索框的样式。

### 3.3 审计日志

**中文化：**
- 新增文案键：
  - `audit.action.<代码>`：中英文，覆盖下面的动作清单，按资源分组；
  - `audit.resource.<类型>`：中英文，覆盖下面的 13 种对象类型。
- 动作清单写在前端的 `auditActions.ts`，单元测试核对它与文案键一一对应。

**动作清单（依据后端代码，冻结）：**

| 对象 | 动作代码 |
|---|---|
| 登录与会话 | `auth.logout`、`auth.change_password`、`auth.reauth`、`auth.revoke`、`auth.password_accepted`、`auth.initial_password`、`auth.totp_setup`、`auth.totp_confirm`、`auth.totp`、`auth.recovery` |
| 管理员 | `admin.create_superadmin`、`admin.create`、`admin.set_roles`、`admin.enable`、`admin.disable`、`admin.reset_credentials` |
| 用户 | `user.create`、`user.update`、`user.enable`、`user.disable`、`user.reset-password`、`user.force-logout`、`user.expire` |
| 设备 | `device.enable`、`device.disable`、`device.unbind` |
| IP | `ip.create`、`ip.update`、`ip.status`、`ip.delete`、`ip.expire` |
| 节点 | `node.create`、`node.update`、`node.delete` |
| 凭据 | `credential.create`、`credential.update`、`credential.delete`、`credential.reveal-secret` |
| 3x-ui 面板 | `panel.create`、`panel.update`、`panel.delete`、`panel.sync` |
| IP 分配 | `allocation.create`、`allocation.auto`、`allocation.replace`、`allocation.update`、`allocation.revoke`、`allocation.set-default`、`allocation.confirm-upstream-disabled`、`allocation.clear-default`、`allocation.sync-release` |
| 系统 | `policy.replace`、`settings.update`、`audit.export` |

后端有部分动作是运行时拼接的，所以清单以端到端检查为准：端到端跑完后读出全部审计记录，凡是不在清单中、又不是 `METHOD /路径` 形式的动作，都算缺译名（见 5.3）。实现中补进清单的动作，写入报告。

**对象类型（13 种）：** `admin`、`admin_session`、`user`、`device`、`ip`、`node`、`credential`、`panel`、`allocation`、`policy`、`settings`、`audit`、`system`。其中 `system` 来自权限前缀：被拒绝的 `PATCH /settings` 记为 `system`。
- 列表、详情、手机行都显示中文名。动作代码以 11px 等宽小字写在名称下面，方便对照导出的 CSV。
- 没有译名的代码原样显示。其中，服务端在权限不足时记录的 `METHOD /路径` 形式，显示为"被拒绝的请求"，代码照样写在下面。

**筛选：**

| 筛选 | 控件 | 对应参数 |
|---|---|---|
| 时间 | 下拉：全部时间（默认）、今天、最近 7 天、最近 30 天、自定义 | `from`、`to`；"今天"从本地时间当天 0 点起算；选"自定义"时出现两个日期时间输入框（仍是原生控件，见第 6 节） |
| 动作 | 下拉，按对象分组的中文名 | `action` |
| 对象类型 | 下拉，中文名 | `resource_type` |
| 操作人 | 下拉，只对有 `admin:manage` 权限的管理员显示，数据来自 `GET /admins` | `actor_id` |
| 结果 | 下拉：全部、成功、失败 | `result`（新参数） |
| 搜索框 | 对象 ID（UUID 格式才生效，否则提示格式不对） | `resource_id` |

- 表格中，管理员类型的操作人名字是一个按钮，点击即按这位操作人筛选。系统操作人不可点。
- 没有"操作人"下拉的角色点名字筛选后，筛选栏中显示"操作人：<名字> ×"标签，它计入"筛选（n）"，也会被"清除筛选"清掉；点 × 单独去掉。
- 时间快捷项在**选中时**计算一次起止时间并存入状态，不在每次渲染时取当前时间（避免查询键不断变化）。
- 手机上的审计行整行是一个按钮（无障碍名称沿用 `audit.details.of`），行内不再放其他可点元素（避免嵌套的可交互元素）。
- 原有的"动作""对象类型""对象 ID""操作人 ID"四个文本框去掉。
- 导出仍按时间和动作导出。

### 3.4 管理员与角色

**权限矩阵：**
- 原"各角色的权限"一节（只列权限代码）改为矩阵：
  - 行：23 项权限，分为概览、用户与设备、资源、分配与策略、审计与系统五组；
  - 列：5 个角色；
  - 单元格：有权限是绿色对勾，没有是"—"。
- 新增文案键：`permission.<代码>`（中英文）和 `permission.group.<组>`。分组如下：

| 分组 | 权限 |
|---|---|
| 概览 | `dashboard:read` |
| 用户与设备 | `user:read`、`user:write`、`device:read`、`device:write` |
| 资源 | `ip:read`、`ip:write`、`node:read`、`node:write`、`credential:read`、`credential:write`、`credential:reveal`、`panel:read`、`panel:write` |
| 分配与策略 | `allocation:read`、`allocation:write`、`policy:read`、`policy:write` |
| 审计与系统 | `audit:read`、`audit:export`、`system:read`、`system:write`、`admin:manage` |

不在表中的权限代码，归入"其他"组并原样显示。
- 数据来自 `GET /roles`；没有译名的权限代码原样显示。
- 矩阵只读；修改角色仍在"编辑角色"对话框中。

**自身保护（前端部分）：**
- 自己那一行的"更多"菜单里，"重置密码与双因素验证"和"停用"禁用。原因显示一次："不能对自己的账号执行此操作，需要时请另一位超级管理员操作。"
- "编辑角色"对话框中，如果编辑的是自己，"超级管理员"复选框不能取消勾选，并写明原因。
- 新增 `error.SELF_PROTECTED` 中英文文案，与契约中的枚举一致（合约测试要求如此）。

## 4. 任务

| 任务 | 负责 | 依赖 | 写入路径 | 内容 |
|---|---|---|---|---|
| M3i-BE 后端 | Codex | — | `services/api`、`tests/backend` | 第 2 节：`result` 筛选、`SELF_PROTECTED` 的三种情况，以及后端测试 |
| M3i-FE 前端 | Claude | BE | `apps/admin-web`、`tests/e2e/web` | 第 3 节；按新契约重新生成 `schema.d.ts`；单元测试、合约测试与端到端测试（第 5 节） |
| M3i-RP 报告 | Claude | FE | `docs/m3i` | 交付报告；截图（含中文），与设计稿对照 |

## 5. 验收条件

### 5.1 后端（M3i-BE）

`go vet` 和 `go test` 覆盖 `services/api` 与 `tests/backend`，测试使用真实的 PostgreSQL。以下各条都由测试断言：

1. `GET /audit-logs?result=failure` 只返回失败的记录，`result=success` 只返回成功的记录，不传 `result` 时返回全部；`result` 取其他值时返回 400 `VALIDATION_FAILED`。
2. 超级管理员停用自己，返回 409 `SELF_PROTECTED`。账号仍然是启用状态，会话仍然有效；这次请求的 `request_id` 没有任何审计记录。
3. 超级管理员把自己的角色改成不含 `super_admin`，返回 409 `SELF_PROTECTED`，`admin_roles` 和 `version` 都不变。改成同时含 `super_admin` 和其他角色，照常成功。路径中用大写 UUID 指向自己，同样被拒。
4. 超级管理员重置自己的凭据，返回 409 `SELF_PROTECTED`：密码、双因素绑定、恢复码数量都不变，会话仍然有效，没有审计记录。
5. 对其他管理员做上面三种操作，行为不变，照常成功。
6. `LAST_SUPER_ADMIN` 作为纵深防御仍然有效：在单独的测试函数（或单独的数据库）中，用 SQL 临时给另一个角色授予 `admin:manage`，让第二个账号对唯一的超级管理员执行停用和去掉超级管理员角色，断言 409 `LAST_SUPER_ADMIN` 且数据不变，测试后恢复。不能放进 `checkGrants` 会比对 `/roles` 的那个测试中。
7. 检查顺序：没有再次确认身份时，先得到 `REAUTH_REQUIRED`（既有的 `checkRouteGuards` 已用 root 自己的 id 覆盖，可作为证据）；请求体形状错误先得到 400（仅 `PUT /roles`，另两个接口没有请求体）；然后才是 `SELF_PROTECTED`。
8. 既有测试全部通过。`internal/auth/service_test.go` 中用 root 停用自己、改自己角色并断言 `LAST_SUPER_ADMIN` 的两处（约第 337–338 行），改为断言 `SELF_PROTECTED`，不删除断言。

### 5.2 前端单元测试（M3i-FE）

- **卡片列表：** 替换 `matchMedia` 进入手机模式后，5 页渲染卡片或行列表，不渲染表格；字段与 3.1 的表一致；操作的无障碍名称与表格中相同。桌面模式下仍渲染表格。
- **筛选栏：**
  - `FilterSelect` 的标签与选择框关联；
  - 生效时高亮；
  - "清除筛选"把所有筛选重置，并重新请求；
  - 手机上，"筛选（n）"的 n 正确；底部面板暂存筛选值，点"查看结果"才生效，关闭面板则放弃。
- **审计日志：**
  - 动作和对象类型显示中文名；
  - `auditActions.ts` 与 `audit.action.*` 一一对应；
  - `METHOD /路径` 显示为"被拒绝的请求"；
  - 各个筛选发出的查询参数符合 3.3 的表，"今天"的起点是本地 0 点；
  - 操作人下拉只对 `admin:manage` 显示；
  - 点击操作人名字即按该操作人筛选。
- **权限矩阵：** 根据 `GET /roles` 的数据渲染出 5 列、23 行，对勾的位置与数据一致。
- **自身保护：**
  - 自己那一行的两个危险项禁用并带原因；
  - 编辑自己的角色时，"超级管理员"复选框锁定；
  - 409 `SELF_PROTECTED` 显示对应文案。
- **全局：**
  - 既有测试只调整定位方式和改名的文案，不删除断言，以下按新规范**替换**的除外：
    - `pages/system.test.tsx` 中验证 `LAST_SUPER_ADMIN` 文案的用例（约第 359–385 行）原本对当前会话本人操作，改为对另一位超级管理员（新增夹具）操作，断言保留；
    - 原审计日志四个文本框（动作、对象类型、对象 ID、操作人 ID）的用例，改为对应的下拉、搜索框和点击操作人，断言的请求参数保留。
  - `pages/system.test.tsx` 中"每个业务错误都有自己的文案"的清单加入 `SELF_PROTECTED`。
  - 语言包没有无用文案；中英文键一致；`error.*` 与契约枚举一致；"可见文字包含在无障碍名称中"的最低数量不降。

### 5.3 端到端（真实后端，light、dark、phone 三种布局）

- **手机（phone）：**
  - IP 分配、IP 资源池、设备管理、登录日志、审计日志 5 页没有 `table` 元素，只有卡片或行；
  - 页面没有横向滚动；
  - 在卡片上完成一次 IP 编辑、一次分配的回收与确认；
  - 在审计日志打开筛选面板，选择"结果：失败"，点"查看结果"，列表中只剩失败的记录；
  - 卡片列表与底部面板通过 axe 扫描。
- **桌面（light、dark）：**
  - 审计日志选择"动作：回收 IP"和"时间：今天"后，出现本次运行的回收记录，"清除筛选"恢复全部；
  - 筛选栏通过 axe 扫描。
- **管理员页（桌面）：**
  - 矩阵中"超级管理员"一列全是对勾；
  - 自己那一行的"停用"不可用并有原因；
  - 用密码 `POST /auth/reauth`，再带上从 `/auth/me` 取得的 CSRF 令牌请求 `POST /admins/<自己的 id>/disable`，得到 409 `SELF_PROTECTED`；之后 `/auth/me` 仍返回 200。
- **审计译名覆盖：** 在浏览器流程的末尾（每种布局各跑一次；三种布局共用一个数据库，最后一个跑完的布局看到的是全部记录），分页读出 `/audit-logs`。其中每个不同的 `action` 要么在已知动作清单中，要么是 `METHOD /路径` 形式；每个 `resource_type` 都有译名。已知清单的来源：FE 把 `auditActions.ts` 的动作与对象类型导出为 `apps/admin-web/src/pages/audit/audit-vocabulary.json`（单元测试保证它与 TS 源和文案键一致），e2e 读取这份 JSON。
- **全局：** 既有断言保留，只调整定位方式，以下按新规范**替换**的除外（审核以此清单为准）：
  - `console.spec.mjs` 的 `act` 辅助函数（约第 55–64 行）：手机上"行内不显示按钮、只用'操作'菜单"改为：卡片页面上操作与桌面同名、直接可点；其余页面保持原样。
  - 手机上断言设备管理、登录日志是表格（约第 659–661 行），以及断言 IP 资源池、IP 分配、审计日志表格可见并做宽度检查（约第 675–678 行）：改为断言这 5 页没有 `table`、卡片完整在视口内、页面无横向滚动。
  - 依赖手机"操作：…"菜单或 `row`、`table` 角色来定位 IP 分配、IP 资源池、审计日志行的步骤，例如约第 269、281–282、289、351–352、367、370、377、388、403、418、423、540–559 行，以及同类的定位：改为在卡片中定位，断言的内容保留。
  - 手机上原本直接操作的筛选控件（例如约第 387、391 行的"Status"）：改为先打开"筛选"底部面板再选择、点"查看结果"。
  - 审计日志"Action"文本框（约第 412 行）：改为在"动作"下拉中选择。

### 5.4 检查

- **M3i-BE：** `go -C services/api vet ./...`、`go -C services/api test -count=1 -v ./...`、`go -C tests/backend vet ./...`、`go -C tests/backend test -count=1 -v ./...`。
- **M3i-FE：** `npm ci`、`typecheck`、`lint`、`test`、`build`，以及 `python3 tests/e2e/run.py`。
- **M3i-RP：**
  - `docs/m3i/report.md` 存在；
  - `docs/m3i/screenshots/after-*.png` 至少有一张。

### 5.5 CI 与上线

- GitHub CI 六个目标通过后，main 快进到交付提交。
- **部署：** 本批含后端改动，部署需要同时更新节点上的 API 容器，而不只是替换 `admin-dist`。交付时由主控先报告部署步骤和回退方案，**产品经理另行确认后再部署**。

## 6. 约束

- 只用设计令牌和 `contract.test.ts` 允许的刻度；不加阴影，类名中不写任意值。
- 自定义时间范围仍用原生 `datetime-local`，它的文字跟随浏览器语言。自绘日期控件不在本批。
- 遇到必须突破约束或改动契约的情况，停下来报告，不在任务中改动。
- 从计划提交到 M3i-FE 完成之前，`apps/admin-web` 的合约测试会因 `schema.d.ts` 过期和缺少 `error.SELF_PROTECTED` 而失败（由 FE 任务修复）。这期间不推送、不触发 CI。
- **环境：**
  - 本机不开窗口，不改系统代理；
  - 不涉及客户端测试机；
  - 节点部署另行确认。
