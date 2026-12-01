# 项目概况

> 由 Claude 维护。需求与方案已于 2026-12-01 获产品经理确认（见 `.ai/DECISIONS.md`）；M0 尚未批准启动，尚无代码。

## 产品定位（来自 require.md）
AI Network Manager（工作名称）：商业级、跨平台的 AI 应用网络环境管理平台。管理员在后台创建用户、维护静态出口 IP 资源池与代理节点并分配给用户；用户登录桌面客户端后自动获得授权的 IP、节点与策略，一键通过 Mihomo 连接，并获得真实的网络检测结果。

组成：桌面客户端、Web 管理后台、API 服务、代理节点与 IP 资源管理（对接代理服务器上的 3x-ui）。

## 技术栈（已确认）
- 桌面：Go + MyGo Native UI（MIT，调研时最新 v0.10.0）+ Mihomo 独立进程 + SQLite。
- 后台：React + TypeScript + Vite + Tailwind + shadcn/ui + TanStack Query + Zustand + ECharts。
- 服务端：Go + Gin + PostgreSQL，模块化单体；首版建议不引入 Redis。
- 代理服务端：3x-ui（锁定 v3.12.x，内含 Xray-core），API 服务内的 xui 连接器通过其 HTTP 接口同步入站、管理每用户客户端。不自研 Node Agent。
- 平台：macOS / Windows / Linux × AMD64 / ARM64。

## 仓库结构（已确认，尚未创建）
见 `docs/architecture/03-architecture.md` 第 3 节。真实后端路径、UI 路径在 M0 建立骨架后填写。
`.devkit/ownership.json` 已按 `docs/plan/13-division-of-work.md` 重写。

## 开发与测试命令
尚无代码，尚无命令。

## 文档索引
- 原始需求：`require.md`
- 文档总索引：`docs/README.md`
- 决定记录与待确认问题：`docs/OPEN-QUESTIONS.md`
- M0 计划：`docs/plan/M0-plan.md`
- PRD 与优先级：`docs/prd/`
- 架构、数据库：`docs/architecture/`
- API 契约：`docs/contracts/`
- UI/UX：`docs/design/`
- 安全：`docs/security/`
- 里程碑、分工、CI/CD、部署、测试验收：`docs/plan/`

## 环境事实（2026-12-01 核实）
- 开发机：Linux amd64，Go 1.27.1、Node 24、Docker、codex-cli 0.172.0、DevKit 2.2.2。
- 远端：`origin` = github.com/jumpsre/ainm（已确认为本项目仓库，公开仓库）；本机 `gh` 未登录。
- 没有 macOS / Windows 真机，没有真实多公网 IP 测试服务器。
