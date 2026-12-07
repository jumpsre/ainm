# M3d.1 交付报告：macOS 内核签名后的哈希与 CI 修正

> 计划：`docs/plan/M3d1-plan.md`（产品经理 2026-12-07 批准）。
> 本报告写于最终验证与 GitHub CI 之前。第 4 节验收条件 5（CI 六个目标）在写作时**尚未验证**，结果以 `devctl` 的交付记录为准。

## 1. 起因

M3d 本地验证通过（`f24781c`）后推送，GitHub CI 运行 47814759540 中：

- **Windows、Linux 的四个目标：** 全部成功，包括安装、安装后启动自检、全链路验收与截图。
- **macOS amd64：** 打包检查失败。安装包内 `bin/mihomo` 的 SHA-256 为 `ad5236ae…`，不等于固定值 `47e7907a…`。原因是 MyGo 在 macOS 上会给应用包内未签名的可执行文件做 ad-hoc 签名，签名改写了文件。官方 arm64 内核本身已由链接器签名，MyGo 在 ad-hoc 构建中保留已有签名，所以 arm64 没有出问题。
  - 若不修正，Intel Mac 上的程序会因内核哈希不符而拒绝连接。PK 的安装包内容检查在启动自检之前发现了它。
- **两个 macOS 目标的 `TestKilledWriter/full`（M3c 的测试）失败：** 子进程向自己发送 SIGKILL 后就返回了。macOS 上信号可能晚于返回送达，子进程于是以 0 退出。
  - 只重跑失败的两个任务后，arm64 通过；amd64 停在上述打包检查。

## 2. 决定与方案

产品经理决定保留哈希校验，在 macOS 上改为"签名后的哈希"（D-012）：

1. **CI 的供应链校验不变：** 发布包按 `packages/mihomo` 的哈希校验，可执行文件按 M3d 4.1 表校验，六个目标相同。
2. **macOS 上 CI 自行签名：** CI 在 MyGo 构建之前对内核执行 `codesign --force --sign -` 与 `codesign --verify --strict`，计算签名后的 SHA-256。
3. **写进程序：** 该值经 `MYGO_LDFLAGS` 以 `-X …/internal/shell.signedKernelHash=<哈希>` 编译进程序。
4. **程序校验：**
   - darwin 上，写入有效值时用它；写入的值不是 SHA-256 时，拒绝启动内核；未写入时，用官方值（开发与测试构建）；
   - 其他平台始终用官方值。
5. **CI 核对：** macOS 的安装包、安装目录与安装后启动自检都按签名后的值核对。manifest 同时记录 `kernel.official_sha256` 与 `kernel.shipped_sha256`。
6. **测试时序：** 子进程发出 SIGKILL 后进入休眠循环，等待被结束。

M3d 在 DevKit 中标记为放弃，以便批准本阶段；它的提交、审核与交付报告（`docs/m3d/report.md`）保留。本阶段 CI 运行的是包含 M3d 全部内容的分支头，因此一并证明 M3d 的第 6、9 条验收条件。

## 3. 任务与过程

| 任务 | 负责 | 尝试 | 合并提交 | 说明 |
|---|---|---|---|---|
| 批准前 | 主控 | — | `0e996c3` | 计划、D-012、plan.json |
| M3d1-SX 测试时序 | Codex | 3 | `54fc1e9` | 见下方列表 |
| M3d1-SH 程序 | Claude | 1 | `f45ef07` | 自动审核一次通过 |
| M3d1-PK 打包与 CI | Claude | 1 | `fb36cdc` | 见下方列表 |
| M3d1-RP 报告 | Claude | 1 | 本提交 | — |

**M3d1-SX 的三次尝试：**
1. 第 1 次在 SIGKILL 后用 `select {}` 阻塞。子进程中没有其他 goroutine，信号迟到时，Go 运行时会报告 "all goroutines are asleep - deadlock!" 并以 2 退出，测试仍判为失败。Linux 上信号同步送达，所以检查通过了。主控读代码发现后退回。
2. 第 2 次改为 `for { time.Sleep(time.Hour) }`。检查因与 SH 的测试机运行同时进行，被 `stack.py` 的运行锁拒绝（"another stack.py run is in progress"），代码无误。
3. 第 3 次重跑检查后通过，自动审核通过。

**M3d1-PK 的登记：** 自动审核结论为 PASS，但把三类项目列为"未验证"，DevKit 因此拒绝登记：
- macOS Runner 上的真实签名、安装包内文件是否与签名后的文件一致、安装后自检，这些由 M3d1-PK 任务的第 3 条验收条件明确交给交付时的 CI；
- Windows 构建路径，除构建环境的参数外没有改动；
- 审核方式本身。

主控核对检查日志后，把依据写入审核摘要，再手工登记。依据包括：单元测试 94 个通过，`--build-only` 两次退出码为 0，并阅读了 MyGo v0.10.0 的 `keepsSignatures`、`signNestedCode`。

## 4. 验收条件逐条对照（计划第 4 节）

### 1. 签名后的哈希写入程序

**结论：** 成立（本机）。

**依据：** `apps/desktop/internal/shell`：
- `TestKernelHashFor` 对六个目标逐一检查：未写入时为官方值；写入有效值时 darwin 用写入值，其他平台仍为官方值；写入五种无效值时 darwin 为空，其他平台为官方值。
- `TestLinkerWritesSignedHash`（带工具链的测试文件）真的以 `-ldflags=-X …signedKernelHash=<值>` 构建测试程序并读回。主控把变量路径故意写错，验证该测试会失败。
- `TestKernelHashes`（与 4.1 表一致）及发布依赖的既有断言照常通过。

SH 的检查（vet 含 desktop、e2e 标签；`test -short` 无跳过；`GOWORK=off` 构建；测试机 `stack.py apps/desktop --desktop --tags desktop`）全部通过。

### 2. CI 的签名与核对

**结论：** 本机部分成立；macOS 上的实际签名在写作时**未验证**。

**依据：** `ci/test_ci.py` 的 `MacOSKernel`：
- `test_sign_kernel`：先签名、再 `--verify --strict`；任一失败即失败；返回的是签名后文件的哈希；
- `test_ldflags`：变量路径固定；保留已有 `MYGO_LDFLAGS`；拒绝非 SHA-256；
- `test_build_environment`：只有给出签名哈希时才写入；
- `test_build_signs_only_on_macos_and_builds_with_the_signed_hash`：macOS 两个目标签名一次，构建环境带该值，期望哈希为签名后的值；Linux 不签名、不写入，期望官方值；
- `test_the_installation_is_checked_against_the_shipped_kernel`：安装目录按签名后的值核对，按官方值核对则被拒绝。

`python3 -m unittest discover -s ci` 共 94 个测试通过；`ci/desktop.py linux-amd64 --build-only` 连续两次通过，输出与 M3d 相同的 linux/amd64 内核哈希与四个许可文件。

**未覆盖：** Windows 目标的 `build()` 没有单元测试覆盖（NSIS 查找）；除构建环境函数的新参数外没有改动，上一次 CI 中两个 Windows 目标均通过。

### 3. 测试时序

**结论：** 成立（测试机）；macOS 上的结果在写作时**未验证**。

**依据：** `packages/sysproxy/integration_test.go` 的 `proxyChild` 在 SIGKILL 之后进入休眠循环，不再返回；`TestKilledWriter` 的断言未改。测试机 `stack.py packages/sysproxy --tags sysproxy` 通过。

### 4. 回归

**结论：** 写作时部分成立，最终验证时全部重跑。

**依据：** SH 的检查包含测试机组装测试。本任务的检查包含测试机全链路 `TestApp`。`devctl` 的最终验证重跑全部检查。

### 5. CI

**结论：** 写作时**未验证**。

**依据：** 由交付时的 GitHub CI 运行证明：
- 六个目标全部成功；
- 两个 macOS 目标的安装后启动自检输出 "kernel hash and mihomo -t passed"，manifest 中 `kernel.shipped_sha256` 为签名后的值；
- linux-amd64 的产物含 `screenshots/`。

## 5. 遗留

- **正式 Developer ID 签名（发布前必须处理）：** MyGo 的正式构建会在编译之后，带时间戳重签应用包内全部代码，届时内核的哈希无法在编译程序时得知。需在建立签名与公证流程时另定做法：
  - 让 MyGo 保留预先签好的内核；
  - 或在 macOS 上改为校验团队签名，并与哈希并用。
- **P3：** manifest 的字段名为 `kernel.official_sha256`、`kernel.shipped_sha256` 与 `kernel.signed_for_macos`，与任务目标中写的 `official_kernel_sha256` 不同，含义一致；`ci/README.md` 说明了前两个字段，`signed_for_macos` 只在 `ci/desktop.py` 中。
- **P3：** `main()` 把签名后的哈希传给安装包与安装目录核对这一段由阅读代码确认，没有单独的单元测试。
- **P3：** 校验用 `codesign --verify --strict`，比计划写的 `--verify` 更严格；若被拒绝，目标失败且原因见日志。
- M3d 报告中的全部遗留照旧有效（`docs/m3d/report.md` 第 6 节），包括内置服务器为占位地址、GPL-3.0 的法务复核。

**未验证**（按 REVIEW-STANDARD 第 2 节的类别）：

- **平台：** macOS Runner 上的真实签名、安装包内内核与签名后文件一致、macOS 安装后启动自检、`TestKilledWriter` 在 macOS 上的结果；Windows 与 Linux arm64 的运行。这些依赖交付时的 CI。
- **真实桌面交互、真实公网：** 同 M3d 报告，列入人工验收。
