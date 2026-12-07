# M3d.1 计划：macOS 内核签名后的哈希与 CI 修正

> 状态：**已确认**（2026-12-07，产品经理答复"批准，按计划推进"）。
> 起因：M3d 本地验证通过（`f24781c`），推送后 GitHub CI 运行 47814759540 中：
> - **macOS amd64 的打包检查失败：** 安装包内 `bin/mihomo` 的 SHA-256 为 `ad5236ae…`，不等于固定值 `47e7907a…`；
> - **两个 macOS 目标的 M3c 测试失败：** `packages/sysproxy` 的 `TestKilledWriter/full` 判为失败，重跑后 arm64 通过。
>
> 产品经理已决定：保留哈希校验，macOS 上改为"签名后的哈希"（2026-12-07）。

## 1. 问题

**内核哈希：**
- MyGo 在 macOS 上打包时，会给应用包里没有签名的可执行文件做 ad-hoc 签名。签名会改写文件，于是官方 amd64 内核的哈希变了。
- 程序启动内核前要比对 M3d 4.1 表中的哈希，在 Intel Mac 上会因此拒绝连接。PK 在 CI 中检查安装包内容时，抢在启动自检之前发现了这个问题。
- arm64 通过，是因为官方 arm64 内核本身已由链接器签名，MyGo 在 ad-hoc 构建中会保留已有签名，不再改动。

**测试时序：** 子进程向自己发送 SIGKILL 后就返回了。macOS 上信号可能晚于返回送达，子进程于是从 `TestMain` 正常退出（退出码 0），测试据此判为失败。这是测试自身的缺陷，与 M3d 的改动无关。

## 2. 方案

### 2.1 macOS：签名后定哈希

1. **两级校验不变：** CI 照旧按 `packages/mihomo` 的哈希校验发布包，按 4.1 表校验可执行文件，各平台都一样。这一层校验供应链。
2. **CI 自己签名：** macOS Runner 上，在 MyGo 构建之前，CI 用 `codesign --force --sign -` 给内核签名，再用 `codesign --verify` 确认签名有效，然后计算签名后的 SHA-256。MyGo 在 ad-hoc 构建中会保留已有的有效签名，所以安装包里的内核就是这一份文件。
3. **写进程序：** 签名后的哈希经 `MYGO_LDFLAGS="-X …/internal/shell.signedKernelHash=<哈希>"` 编译进本次构建的程序。
4. **程序校验：**
   - darwin 上 `KernelHash()` 优先返回编译时写入的值；未写入时，返回 4.1 表中的官方值，供开发与测试构建使用未签名的官方内核；
   - 其他平台不变。
5. **CI 核对：**
   - macOS 安装包与安装目录中的内核，应等于签名后的哈希；
   - 安装后的启动自检用同一个值校验内核并运行 `mihomo -t`，这一步证明程序里写入的值与随包内核一致。

**仍未解决的部分：** 正式发布时若用 Developer ID 签名，MyGo 的正式构建会在编译之后，带时间戳重新签名应用包里的全部代码，内核的哈希届时无法预知。这属于签名与公证的发布流程，不在本阶段做，记入遗留。届时可选的做法：
- 让 MyGo 保留预先签好的内核；
- 或在 macOS 上改为校验团队签名。

### 2.2 测试时序

`TestKilledWriter` 的子进程发送 SIGKILL 后一直阻塞等待被结束，不再返回。测试意图不变：写入后不经过任何收尾就死亡。

## 3. 任务与顺序

| 任务 | 负责 | 依赖 | 写入路径 | 内容 |
|---|---|---|---|---|
| M3d1-SX 测试时序 | Codex | — | `packages/sysproxy/integration_test.go` | 第 2.2 节 |
| M3d1-SH 程序 | Claude | — | `apps/desktop/internal/shell`、`apps/desktop/VERIFICATION.md` | 第 2.1 节第 4 步：`signedKernelHash`、`KernelHash()` 的取值规则与测试；VERIFICATION.md 说明 macOS 的哈希来源 |
| M3d1-PK 打包与 CI | Claude | SH | `ci` | 第 2.1 节第 2、3、5 步：darwin 签名、`codesign --verify`、注入、期望哈希随之改变；单元测试（签名失败即失败、只在 darwin 签名、注入值与核对值一致、其他平台不变）；README |
| M3d1-RP 报告 | Claude | SX、PK | `docs/m3d1` | 交付报告。M3d 的 CI 门禁由本阶段的 CI 一并证明 |

**DevKit 状态：** M3d 本地已验证，但 CI 门禁没有通过。DevKit 同一时间只允许一个进行中的功能，所以批准本计划时，先把 M3d 标记为放弃。这只是一个状态标记，它的提交、审核与日志都保留，代码已在分支上。本阶段 CI 运行的是包含 M3d 全部内容的分支头，因此一并证明 M3d 的第 6、9 条验收条件。

## 4. 验收条件

1. **签名后的哈希写入程序：**
   - darwin 上写入签名后的值时，`KernelHash()` 返回该值；未写入时返回 4.1 表的官方值；
   - 其他平台始终返回 4.1 表的值；
   - 写入的值不是 64 位小写十六进制时视为无效，返回空并拒绝启动内核；
   - 测试覆盖以上取值规则（本机）。
2. **CI 的签名与核对：**
   - 只在 darwin 签名并注入，其他平台的构建与核对不变；
   - 签名或 `codesign --verify` 失败时目标失败；
   - 安装包与安装目录中的内核等于注入值；
   - `ci` 单元测试覆盖以上各点；
   - `python3 ci/desktop.py linux-amd64 --build-only` 连续两次通过。
3. **测试时序：** `TestKilledWriter` 的子进程在发出 SIGKILL 后不再返回。测试机上 `stack.py packages/sysproxy --tags sysproxy` 通过。
4. **回归：** 测试机上组装与全链路测试通过（`stack.py apps/desktop --desktop --tags desktop`、`stack.py tests/e2e/client … --run TestApp --users 2`）。
5. **CI：** 六个目标全部成功。两个 macOS 目标的安装后启动自检输出 "kernel hash and mihomo -t passed"。linux-amd64 的产物含 `screenshots/`。

## 5. 约束

与 M3d 相同：
- 本机不开窗口、不改系统代理、不写钥匙串；
- 测试机在测试后恢复设置并读回核对；
- 只推送功能分支，不合并，不发布。
