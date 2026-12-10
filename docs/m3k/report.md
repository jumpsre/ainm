# M3k 交付报告：M3i 界面对齐设计稿

> **依据：** `docs/plan/M3k-plan.md`（产品经理 2026-12-10 批准，D-019）；设计稿 `docs/m3i/screenshots/design-*`（`design-preview` 分支 `4038deb` 的副本）。
>
> **写作时点：** 写于最终验证、GitHub CI 与部署之前；第 5 节的 CI、main 快进、部署在写作时**尚未验证**，以 `devctl` 交付记录与部署核对为准。部署已在批准时一并授权，只替换节点上的 `admin-dist`。
>
> **本报告依据的代码：** 集成后的提交 `67b077a`。截图取自该提交上的一次完整端到端运行（含三项故障演练，结果 `PASSED`）。

## 1. 改动范围

只改 `apps/admin-web` 与 `tests/e2e/web`；接口、后端、客户端不变，不新增依赖。

## 2. 逐项对照（计划第 2 节）

| # | 内容 | 结果 | 依据（截图在 `docs/m3k/screenshots/`；单元测试在 `apps/admin-web/src/pages/m3k.test.tsx`） |
|---|---|---|---|
| 1 | 手机审计：时间下拉在页面上、与"筛选"并排；对象 ID 搜索进面板 | 已对齐 | `after-phone-audit-rows-zh`（对照 `design-phone-audit`）；单元测试"has the time on the page next to the button…"；端到端在页面上断言时间为 today |
| 2 | 面板：时间胶囊快捷项、结果分段按钮 | 已对齐，含一处偏差 | `after-phone-audit-filters-panel-zh`（对照 `design-phone-audit-filter-sheet`）。原生单选按钮（fieldset + legend），方向键可用；查询参数与 M3i 相同。偏差见第 3 节 1 |
| 3 | 面板里的"操作人" | 按批准保留 | 只对有 `admin:manage` 的管理员显示，手机面板里在最后；桌面仍按设计稿在"结果"之前（单元测试"keep "Who" before the result, as drawn"） |
| 4 | 手机：生效筛选显示为可移除标签 | 已对齐 | `after-phone-allocations-waiting-zh`："状态：待上游禁用 ×"（对照 `design-phone-allocations`）；单元测试：移除标签即清掉该筛选并重新请求；端到端断言"Remove the filter Result: Failed" |
| 5 | IP 资源池卡片"分配给"单独一行 | 已对齐 | `after-phone-ips-cards-zh`（对照 `design-phone-ips`）；`ListCard` 新增 `aside` |
| 6 | 卡片"更多"只显示图标 | 已对齐 | 同上；无障碍名称仍为"更多操作：…" |
| 7 | IP 分配卡片"凭据"前缀 | 已对齐 | `after-phone-allocations-waiting-zh` |
| 8 | 设备卡片"客户端"前缀、系统名大小写 | 已对齐 | `after-phone-devices-cards-zh`（对照 `design-phone-devices`），如"Linux amd64 · 客户端 e2e"；`systemName`：darwin/macos→macOS、windows→Windows、linux→Linux，其余原样 |
| 9 | 日志列表当年省略年份 | 已对齐 | 审计、登录日志的列表与手机行（如"12月10日 23:16:37"）；详情和悬停提示仍是完整时间；跨年仍写年份（单元测试） |
| 10 | 桌面 1440 审计筛选栏一行 | 已对齐 | `after-light-audit-filter-bar-zh`（对照 `design-desktop-audit-filters`）。下拉按所选项定宽（CSS `field-sizing: content`），搜索框可收窄到 200px；端到端断言 6 个控件顶边相差不超过 4px |
| 11 | 自己那一行"更多"菜单原因只显示一次 | 已对齐 | M3i 的菜单组件已是如此，本次补单元测试；端到端截图 `after-light-admins-roles-zh` |
| 12 | 补截图 | 已补 | 权限矩阵 `after-light-admins-matrix*`、`after-dark-admins-matrix*`；手机角色卡片 `after-phone-admins-role-cards*`；手机审计行 `after-phone-audit-rows*` |

第 3 节 A（桌面审计保留"详情"按钮）、B（不加请求 ID 搜索）按批准保持现状。

## 3. 与设计稿的偏差

1. **时间快捷项多了"全部时间"：** 设计稿只有"今天 / 最近 7 天 / 最近 30 天 / 自定义"。单选组选中后无法取消，没有"全部时间"就不能在面板里撤掉时间筛选。加上后"自定义"在 390 宽度下折到第二行。
2. **手机面板多了"操作人"、对象 ID：** 前者按批准保留（第 2 节 3）；后者是从页面移进来的搜索框，放在面板最上面。
3. **截图数据不同：** 截图来自端到端测试生成的数据（如 `web.phone`、`e2e-…`），与设计稿的示例数据不同；只对照布局与字段。

## 4. 验收（计划第 4 节）

1. **单元测试：** 20 个文件、317 个用例通过（M3k 新增 11 个，全部在 `m3k.test.tsx`）；M3i 测试中只有一处定位调整（搜索框宽度类 `.w-70` → `.max-w-70`）。
2. **端到端：** light、dark、phone 三种布局通过，axe 扫描全部保留；手机审计用快捷项"今天"与分段按钮"失败"完成筛选并逐行断言；唯一替换的操作是手机上"结果"由下拉改为点分段按钮。
3. **检查：** `npm ci`、`typecheck`、`lint`、`test`、`build`、`tests/e2e/run.py`（含故障演练）全部 exit 0（DevKit 第 3 次检查）。

**审核过程：** 第 1 次提交在端到端失败（截矩阵时滚动了页面，不截图的运行中没有复位，后面"标题高度一致"的检查失败），修正后第 2 次通过检查；独立审核 PASS，但指出桌面"操作人"被挪到"结果"之后，是本任务新引入的设计偏差。主控退回修正（同时统一面板标题字重），第 3 次独立审核 PASS。

## 5. 遗留与未验证

### 5.1 审核的 P3（不阻断）

- 对象 ID 进面板后，非法 ID 要点"查看结果"才在页面上提示；面板输入框本身不标红、不关联错误。请求不受影响（非法 ID 不进入请求）。
- 1440 一行的端到端断言只测了没有生效筛选的状态；筛选生效、末尾有"清除筛选"时没有测量。
- "操作人"筛选项在代码中写了两次（宽屏、手机各一处），修改时易漏改一处。

### 5.2 未验证（按 REVIEW-STANDARD 第 2 节）

- **平台：** CI 六个目标交付时才能证明；后台前端检查与端到端只在 linux-amd64 的无头 Chromium 上运行。
- **生产部署：** 写作时未进行。
- **延后验证类别：** `field-sizing: content` 目前只有 Chromium 系浏览器支持，Safari 和 Firefox 上下拉会按最长选项定宽，桌面审计筛选栏可能折行；真机手机的触控、读屏对单选组的朗读，都没有实测。
