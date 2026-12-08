# M3e 交付报告：客户端内置正式服务器（v0.1.1）

> 计划：`docs/plan/M3e-plan.md`（产品经理 2026-12-08 批准，同时授权交付后快进 main 并发布 v0.1.1 正式 Release）。
> 本报告写于最终验证与 GitHub CI 之前。第 3 节验收条件 3 的六个目标、条件 5（CI 与发布）在写作时**尚未验证**，结果以 `devctl` 的交付记录与 GitHub Release 为准。

## 1. 目标与内容

用户安装 v0.1.1 后无需填写服务器，直接登录。

- **发布构建（无 `desktop`、`e2e` 标签，CI 打包的就是它）** 内置：
  - 地址：`https://ainm-client-api.aihubfun.com`；
  - 签名公钥：KID `54446a2a-621b-4848-ae57-10d8e30f5984`，Ed25519，公钥 `GrIKeixmgEjiEQIX-fLS2kigtsahXchSHwt8j7wTq0s`；
  - 指纹：`3dbb247532a5c361e580f502ddab6be1006a1aaea5a0fb2953d98ec5f130e97b`，产品经理已在管理后台核对。
- **测试构建（`desktop` 或 `e2e` 标签）：** 仍内置 `https://ainm.invalid` 与占位公钥 `placeholder-2026-12`（M3 决定 12）。
  - 占位值只在 `overrides_on.go` 中，发布构建不编译它。
  - `BuiltinServer = overrides.server(releaseServer)`：发布构建原样返回正式值，测试构建返回占位值。
- **版本：** `Version` 与 `mygo.json` 均为 `0.1.1`。
- **`apps/desktop/VERIFICATION.md`：** "内置服务器"一节改写为两种构建各自内置的服务器，并列出对应测试。

## 2. 任务与过程

| 任务 | 负责 | 尝试 | 合并提交 | 说明 |
|---|---|---|---|---|
| 批准前 | 主控 | — | `726da43` | 计划、D-013、plan.json |
| M3e-SV 内置服务器 | Claude | 1 | `f33d305` | 自动审核一次通过，未列缺陷 |
| M3e-RP 报告 | Claude | 1 | 本提交 | — |

**SV 实现中的一处修正：** 主控对测试做变异检查。第一次只改了公钥最后一个字符（`s`→`t`），测试仍通过。原因是 43 个字符的 base64url 最后 2 位不承载数据，Go 默认的解码器会忽略它们，所以解码出的公钥字节完全相同。之后作了两处处理：
- **改为严格解码：** 测试用 `base64.RawURLEncoding.Strict()`，非规范编码的公钥被拒绝。
- **重新变异检查：** 分别改错公钥中承载数据的字符、指纹、域名。三种情况下 `TestBuiltinServer` 与 `TestReleaseServer` 都失败；改回后通过。

## 3. 验收条件逐条对照（计划第 4 节）

### 1. 发布构建内置正式服务器

**结论：** 成立（本机）。

**依据（`apps/desktop/internal/shell`）：**
- **`TestReleaseServer`（带工具链的测试，只在发布构建运行）：** 用正则读取 `docs/plan/M3e-plan.md` 2.1 表的地址、KID、公钥、指纹，要求 `releaseServer` 与 `BuiltinServer` 都与之逐字相等。
- **`TestBuiltinServer`（两种构建都运行）：** 发布构建中 `BuiltinServer` 等于 `releaseServer`。正式公钥与内置公钥都要严格 base64url 解码为 32 字节，且 SHA-256 等于所写指纹。
- **`TestReleaseBuild`：** 真实构建发布程序并读取二进制。二进制必须含正式地址、KID 与公钥，不得含 `ainm.invalid` 与 `placeholder-2026-12`（此前已检查的测试变量名单照旧）。

### 2. 测试构建内置占位

**结论：** 成立。

**依据：**
- **本机：** `go test -tags e2e -run TestBuiltinServer` 通过。测试构建中 `BuiltinServer` 为 `https://ainm.invalid`，有且只有一把 KID 为 `placeholder-2026-12` 的公钥，指纹按公钥核对。
- **测试机组装测试：** SV 审核时，测试机上的 `stack.py apps/desktop --desktop --tags desktop` 通过（运行 `5a580809b7f2`，4 个测试程序共 67 个测试，含 `TestBuiltinServer` 与真实窗口自检）。测试后：
  - 删除本次运行凭据库服务的 1 个测试条目，读回为 0 条，与记录一致；
  - Clash Verge 恢复为 `tun=true proxy='manual'`，GNOME 代理 16 个键与 4 条规则恢复；
  - 运行目录已删除，没有残留进程。
- **全链路测试：** `stack.py tests/e2e/client --stack --desktop --program apps/desktop --tags e2e --run TestApp --users 2` 是本任务（RP）的检查。它在审核与最终验证中运行，结果以 `devctl` 记录为准。

### 3. 启动自检不联网

**结论：** 本机与测试机成立；六个目标的安装后自检在写作时**未验证**。

**依据：**
- 自检路径（`smoke.go`）本阶段没有改动：真实核心在临时目录启动，检查内核哈希与 `mihomo -t`，渲染首帧并创建托盘，不登录，也不访问服务器。
- 自检的核心不连接服务器：
  - 临时目录里没有已保存的会话，自检也不传凭据库，核心以未登录状态启动（`packages/clientcore/internal/client/client.go` 的 `New`）；
  - 内置地址只作为界面"恢复内置"的值与核心的默认服务器传入；
  - 地址能解析之后，自检也不会访问它。
- 测试机组装测试中的自检输出 "kernel hash and mihomo -t passed"。
- 六个目标的安装后自检由交付时的 CI 证明。

### 4. 版本

**结论：** 成立（本机）。

**依据：**
- `Version` 与 `mygo.json` 均为 `0.1.1`，由既有测试核对二者一致。
- 安装包文件名由 MyGo 按 `mygo.json` 的版本生成。实际文件名在交付时的 CI 产物中核对。

### 5. CI 与发布

**结论：** 写作时**未验证**。

**依据：** 交付时将核对以下各项：
- GitHub CI 六个目标全部成功；
- main 快进到交付提交；
- `v0.1.1` 正式 Release 含六个平台的安装包与 `SHA256SUMS`，各文件与 CI manifest 中的哈希一致。

## 4. 遗留

- **macOS 与 Windows 的正式签名：** 包括 Developer ID 签名后内核哈希的做法，见 `docs/m3d1/report.md` 第 5 节。
- **GPL-3.0 分发的法务复核。**
- **节点部署方式整理进仓库：** 包括节点 nginx 前置的 Caddy 变体，以及 `create-superadmin` 在该栈上需改用 `docker compose exec`。
- **Cloudflare 代理：** 客户端 API 经 Cloudflare 代理是产品经理的选择（D-013），Cloudflare 能看到解密后的客户端流量。如果该域名启用 Bot Fight Mode 或 WAF 质询，客户端将无法使用。
- **P3：** `TestBuiltinServer` 用 `overrides.server(port.ServerDefaults{}).BaseURL == ""` 判断当前是否为发布构建。这依赖测试构建的占位地址非空，目前成立。

**未验证**（按 REVIEW-STANDARD 第 2 节的类别）：
- **平台：** 六个目标的构建、安装与安装后自检，以及 macOS、Windows、Linux arm64 上的运行。这些依赖交付时的 CI。
- **真实公网：** 发布版客户端连接正式服务器、登录与下发配置，本阶段没有自动化测试，按 M3 决定 12，测试程序不连正式服务器。列入人工验收：安装 v0.1.1 后用正式账号登录一次。
- **真实桌面交互：** 同 M3d 报告，列入人工验收。
