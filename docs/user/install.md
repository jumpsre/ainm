# 安装 AI Network Manager 桌面客户端

客户端目前**没有**做苹果和微软的代码签名（D-020），第一次打开时系统会拦截。拦截不代表文件有问题，按下面的步骤手动信任一次即可，之后打开不再提示。

## 1. 下载与核对

只从 GitHub Release 页面下载：<https://github.com/jumpsre/ainm/releases/latest>。

| 系统 | 文件 |
|---|---|
| Windows x64 | `ai-network-manager-setup-<版本>-amd64.exe` |
| Windows ARM64 | `ai-network-manager-setup-<版本>-arm64.exe` |
| macOS Apple 芯片（M 系列） | `ai-network-manager-<版本>-arm64.dmg` |
| macOS Intel | `ai-network-manager-<版本>-amd64.dmg` |
| Linux x64 / ARM64 | `ai-network-manager_<版本>_amd64.deb` / `_arm64.deb`，或 `ai-network-manager-<版本>-linux-<架构>.tar.gz` 加 `install.sh` |

**下面的手动信任会绕过系统检查，所以先确认文件可靠。** 同一页面的 `SHA256SUMS` 列出每个文件的校验值，核对方法：

- macOS、Linux：在下载目录执行 `shasum -a 256 <文件名>`（Linux 也可用 `sha256sum <文件名>`）。
- Windows：在 PowerShell 执行 `Get-FileHash <文件名> -Algorithm SHA256`。

输出的值与 `SHA256SUMS` 中同名文件那一行一致才继续。来源不明、或校验值对不上的安装包，不要信任，也不要打开。

## 2. macOS

1. 双击 `.dmg`，把应用拖进"应用程序"文件夹。
2. 在"应用程序"里双击打开。系统提示"无法验证开发者"或"Apple 无法检查其是否包含恶意软件"，点"完成"或"取消"关闭提示。
3. 打开"系统设置 → 隐私与安全性"，滚动到"安全性"一节，可以看到"已阻止使用 AI Network Manager"，点旁边的"仍要打开"。
4. 输入本机登录密码（或用触控 ID）确认，再在弹出的提示中点"仍要打开"。

说明：

- "仍要打开"只在第 2 步被拦截后约一小时内出现。没有看到就重新做第 2 步。
- macOS 15（Sequoia）起，按住 Control 点按应用再选"打开"已经不能绕过拦截，只能走系统设置。
- 客户端第一次设置系统代理时，可能还会请求管理员密码，这是正常的。

## 3. Windows

1. 双击 `ai-network-manager-setup-<版本>-<架构>.exe`。
2. 出现蓝色的"Windows 已保护你的电脑"（SmartScreen）提示时，点"更多信息"，确认应用名称后点"仍要运行"。
3. 用户帐户控制询问是否允许更改时，"已验证的发布者"一栏显示"未知"，确认文件已核对过，点"是"。
4. 按安装向导完成安装。

## 4. Linux

Linux 不涉及签名拦截。

- **deb 包**（Ubuntu、Debian 等）：`sudo apt install ./ai-network-manager_<版本>_<架构>.deb`
- **tar.gz**（不需要管理员权限，安装到当前用户的 `~/.local`）：把 `install.sh` 和压缩包放在同一目录，执行 `sh install.sh ai-network-manager-<版本>-linux-<架构>.tar.gz`

## 5. 打开之后

客户端内置正式服务器，直接用管理员发给你的账号登录。首次登录需要修改密码。账号由管理员在后台创建；后台网页只供管理员登录，普通用户不要在网页上登录。

---

本说明中 macOS、Windows 的提示文字和步骤依据苹果、微软的官方文档整理，项目尚未在 Mac 和 Windows 实机上逐步验证；系统版本不同，按钮文字可能略有差异。
