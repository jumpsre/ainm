# 项目概况

> 由 Claude 维护。需求与方案已于 2026-12-01 获产品经理确认（见 `.ai/DECISIONS.md`）；M0 已完成（feature `M0b`）。

## 产品定位（来自 require.md）
AI Network Manager（工作名称）：商业级、跨平台的 AI 应用网络环境管理平台。管理员在后台创建用户、维护静态出口 IP 资源池与代理节点并分配给用户；用户登录桌面客户端后自动获得授权的 IP、节点与策略，一键通过 Mihomo 连接，并获得真实的网络检测结果。

组成：桌面客户端、Web 管理后台、API 服务、代理节点与 IP 资源管理（对接代理服务器上的 3x-ui）。

## 技术栈（已确认）
- 桌面：Go + MyGo Native UI（MIT，调研时最新 v0.10.0）+ Mihomo 独立进程 + SQLite。
- 后台：React + TypeScript + Vite + Tailwind + shadcn/ui + TanStack Query + Zustand + ECharts。
- 服务端：Go + Gin + PostgreSQL，模块化单体；首版建议不引入 Redis。
- 代理服务端：3x-ui（锁定 v3.12.x，内含 Xray-core）。本平台对它**只读同步**入站与客户端信息，不写入；客户端由运维在 3x-ui 中创建与禁用；支持手动添加凭据。不自研 Node Agent。
- 平台：macOS / Windows / Linux × AMD64 / ARM64。

## 仓库结构（M0 后的实际状态）
- `apps/desktop`：MyGo 桌面客户端（Claude）。M0 为最小应用。
- `packages/design-tokens`：设计令牌与生成器（Claude）。
- `packages/contracts/xui`：3x-ui v3.12.0 接口定义与使用子集（Claude）。
- `packages/mihomo`：Mihomo 内核管理原型（Codex）。
- `services/api`：API 服务；目前只有 `internal/xui` 连接器原型（Codex）。
- `tests/backend`：后端集成测试，使用真实 3x-ui 容器（Codex）。
- `ci`、`.github/workflows/ci.yml`：组合式 CI（Claude）。
- `go.work`：纳入以上 5 个 Go 模块。
- 文件所有权见 `.devkit/ownership.json`。

## 开发与测试命令
- 各 Go 模块：`go -C <模块> vet ./...`、`go -C <模块> test -count=1 -v ./...`（`tests/backend` 需要 Docker；`packages/mihomo` 会用到 `~/.cache/ainm-test` 中的内核缓存或联网下载）。
- CI 脚本测试：`python3 -m unittest discover -s ci -p "test_*.py" -v`（需要 PyYAML）。
- 桌面端本地打包（仅构建与格式校验）：`python3 ci/desktop.py linux-amd64 --build-only`。
- 重新生成设计令牌：在 `packages/design-tokens` 下 `go run ./cmd/gen`。

## 文档索引
- 原始需求：`require.md`
- 文档总索引：`docs/README.md`
- 决定记录与待确认问题：`docs/OPEN-QUESTIONS.md`
- M0 计划：`docs/plan/M0-plan.md`；M0 结论：`docs/m0/capability-matrix.md`；审核口径：`docs/plan/REVIEW-STANDARD.md`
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
- 开发机可以打开真实窗口（CPU 渲染）。Codex 沙箱依赖 `kernel.apparmor_restrict_unprivileged_userns=0`，重启后需重新设置。
