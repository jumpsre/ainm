# Claude 与 Codex 的任务分工

> 状态：**已确认（2026-12-01，产品经理按建议确认）**。

## 1. 角色

| 角色 | 职责 |
|---|---|
| 产品经理 | 提出需求、确认方案与验收标准、里程碑验收、发布授权 |
| Claude（研发负责人） | 需求分析、架构、契约、UI/UX、客户端界面、Web 前端、任务拆分与调度、独立审核、安全审核、集成、端到端验收、CI/CD、项目记忆 |
| Codex（后端工程师） | 客户端业务逻辑、Mihomo 集成、网络检测与保护、系统适配、API 服务（含 3x-ui 连接器）、数据库、后端测试、部署配置 |

产品经理只与 Claude 沟通；Claude 通过 DevKit 调度 Codex。

## 2. 文件所有权

DevKit 要求两个角色的可写路径不交叉。批准 M0 前，把 `.devkit/ownership.json` 从模板改为：

| Claude | Codex |
|---|---|
| `apps/desktop` | `apps/helper` |
| `apps/admin-web` | `services/api` |
| `packages/contracts` | `packages/clientcore` |
| `packages/design-tokens` | `packages/mihomo` |
| `tests/e2e` | `packages/diagnostics` |
| `docs` | `deploy` |
| `.github` | `tests/backend` |
| `ci` | |
| `go.work` | |

规则：

- 每个 Go 模块的 `go.mod` / `go.sum` 属于该模块的所有者。
- 契约（`packages/contracts`）与进程内接口（`apps/desktop/port`）只由 Claude 修改，并在里程碑批准前冻结。Codex 发现契约问题时停下来报告，不自行修改。
- 需要改动已冻结的契约属于重大变化：停止、向产品经理说明、重新批准。

## 3. 协作方式

```
产品经理确认里程碑
      │
Claude：写契约与计划（任务、路径、验收条件、真实检查命令）→ 提交 → devctl approve
      │
devctl drive：按依赖逐个任务
   ├ Codex 任务：独立 worktree 中实现 → 程序运行检查
   ├ Claude 任务：独立 worktree 中实现 → 程序运行检查
   ├ 独立的只读 Claude 审核进程：逐项核对验收证据
   │     不通过 → 退回原执行者修复（每任务有重试上限）
   └ 通过 → 合并
      │
最终验证：在干净的 worktree 重跑全部检查 →（启用 CI 时）GitHub 上全部目标成功
      │
Claude：交付报告（含未验证项清单）→ 产品经理验收
```

## 4. 典型任务的归属

| 工作 | 归属 | 说明 |
|---|---|---|
| OpenAPI、配置包结构、SSE 事件、helper IPC、3x-ui 接口的锁定子集 | Claude | 先于实现 |
| 3x-ui 连接器（同步、客户端管理、对账、流量） | Codex | 位于 `services/api` 内 |
| 数据库表结构与迁移 | Codex | 以 `08-database.md` 为准 |
| API 处理器、业务服务、数据访问 | Codex | |
| 后端单元、集成、并发测试 | Codex | |
| 后台页面、组件、前端测试 | Claude | |
| 客户端视图、视图模型、界面测试 | Claude | |
| 客户端会话、同步、状态机、内核管理、诊断 | Codex | 通过 `port` 接口供界面调用 |
| 客户端装配（把 Codex 的实现注入界面）、Mock 移除 | Claude | 集成任务，依赖双方任务 |
| 跨系统端到端验收脚本 | Claude | 独立于被测实现，列入锁定检查 |
| Dockerfile、Compose、备份脚本 | Codex | |
| GitHub Actions 工作流、构建脚本 | Claude | |
| 代码审核、安全审核 | Claude（独立只读进程） | 审核者不是实现者 |
| CI 失败分析 | Claude 定位责任任务，退回原执行者修复 | |

## 5. 需求阶段已完成的协作

本轮需求分析中：

- Claude 组织了架构、安全、UI/UX、QA 四项专项评估，以及 MyGo、Mihomo / Xray、3x-ui 三项技术调研。
- Codex 以只读方式完成了后端可行性评估（12 个议题）。其结论已并入各设计文档，主要影响：
  - 区分"撤销凭据 / 终止存量连接 / 释放 IP"三个完成条件。
  - 独享约束覆盖所有占用态，而不只是"有效"状态。
  - 里程碑顺序调整为先3x-ui 同步节点数据面、后桌面客户端。
  - 严格保护按"平台 × 保护对象"逐项开放。

## 6. 何时会打断产品经理

只在以下情况停下来询问，其余自动推进：

- 需求或契约需要重大变化。
- 涉及系统权限风险的决定。
- 无法恢复的阻塞：额度耗尽、无法验证的平台功能、达到修复次数上限。
- 推送代码、发布版本等需要授权的对外操作。
- 一个里程碑结束、下一个里程碑开始之前。
