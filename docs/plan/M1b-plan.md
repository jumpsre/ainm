# M1b 计划：M1 收尾（前端修复、部署加固、端到端验收、CI、交付报告）

> 状态：**已确认**（2026-12-02，产品经理选择"同意，按 M1b 推进"）。M1b 接续被废弃的 feature `M1`：M1 的 BE1–BE6、FE1–FE4 已通过独立审核并合并，成果全部保留；M1 尚未完成的端到端验收、CI 接入、交付报告转入 M1b，并新增两个修复任务。

## 1. 为什么需要 M1b

端到端验收在真实浏览器中用 axe 扫描后台，发现了严重级的无障碍问题（浅色主题下着色徽标与当前导航项的文字对比度不足 4.5:1；部分行内按钮的无障碍名称不包含其可见文字）。这些只能通过修改 `apps/admin-web` 修复，而 DevKit 不允许在端到端任务已准备的情况下重开已完成的前端任务，端到端任务又必须等前端修好才能通过。按协议废弃 M1 的剩余部分并批准本计划。

同时把 M1 期间契约维护者做出的几条契约解释正式写入 `packages/contracts/openapi/admin-v1.yaml`（版本 1.0.1-m1），见第 4 节。

## 2. 任务

| 任务 | 负责 | 内容 | 依赖 |
|---|---|---|---|
| M1b-FE | Claude | 后台前端修复：按修订后的契约重新生成类型；无障碍问题；M1-FE4 审核遗留 | — |
| M1b-OPS | Codex | 部署加固与后端审核遗留：常驻服务重启策略、迁移前备份的保留与清理、密钥生成脚本的提示、Caddy 来源限制示例；更换分配时先确认旧分配存在 | — |
| M1b-E2E | Claude | 端到端验收（内容同 M1 计划的 M1-E2E） | M1b-FE、M1b-OPS |
| M1b-CI | Claude | DevKit CI 的 Linux amd64 目标加入后台前端检查与端到端验收（内容同 M1-CI） | M1b-E2E |
| M1b-RP | Claude | M1 交付报告（内容同 M1-RP，覆盖 M1 与 M1b 全部任务） | 以上全部 |

各任务的验收条件以 `.devkit/plan.json` 为准。M1 的 10 条里程碑验收条件（`docs/plan/M1-plan.md`）不变，由 M1b-RP 逐条对照。

## 3. 不变的约束

- 全部功能真实实现；使用真实 PostgreSQL；测试不得跳过或以空断言代替；生产构建不含 Mock 数据。
- 审核口径为 `docs/plan/REVIEW-STANDARD.md`；实现方不得修改审核结论。
- 测试在本机可信环境运行（含 Docker），授权范围与 M1 相同；不部署、不合并到默认分支、不公开发布。
- 交付门禁仍为 DevKit CI：最终提交须在 GitHub 上六个目标全部成功并校验产物。

## 4. 契约修订（1.0.0-m1 → 1.0.1-m1）

只把已确认的解释写成文字并改正一处无法满足的模型，不新增、不删除接口：

1. CSRF：`X-CSRF-Token` 只对以会话认证的改写接口强制；登录各步骤豁免；没有请求体的接口接受不带请求体与内容类型的请求。
2. 幂等：相同键与相同请求体返回首次结果，相同键不同请求体返回 409；`createUser` 例外——初始密码不以任何可还原的形式保存，重放返回 409 `ALREADY_EXISTS` 并在 `details.user_id` 给出用户 ID。
3. `disableUser`：停用后用户立即拿不到任何配置；其分配在 `user_ip_retention_days` 天后回收，为 0 时立即回收。
4. `confirmUpstreamDisabled`：只有 `allocated` 的 IP 变为 `available`（或 `expired`）；管理员标为 `abnormal`、`disabled`、`maintenance` 的 IP 保持原状态；凭据标为上游已禁用，手动凭据提交新密钥后恢复可分配。
5. `disableDevice`、`enableDevice`：对已解绑设备返回 409 `INVALID_STATE_TRANSITION`。
6. `exportAuditLogs`：一次最多 5000 条，超出返回 400 `VALIDATION_FAILED`。
7. `Policy` 模型：原写法（`allOf` 引用带 `additionalProperties: false` 的输入模型再追加字段）无法被任何响应满足，改为 `PolicyFields` 加 `unevaluatedProperties: false` 的写法；字段不变。

M1 已知但本计划不做的事项记入交付报告：默认网络策略没有后台页面；导入报告的逐行原因没有错误码（无法本地化）；登录全局准入名额可被单一来源占满；审计导出的事务与流式输出；控制台口径（即将到期列表上限、已解绑设备计数）。
