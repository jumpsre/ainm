---
name: devkit-github
description: "GitHub 仓库认证检查、受控 feature 分支推送、PR 和草稿发布。"
---

# GitHub 管理
确认用户指定的 owner/repo 和 `origin`，使用 GitHub CLI 现有登录，禁止读取/复制 Token。`devctl ci doctor` 检查。默认不得推送、开 PR、取消云端任务或发布。取得对相应操作的明确授权后，CI 本地通过再 `devctl ci push --authorize-push`；需要 PR 时用 `devctl ci pr --base main --authorize-pr`。禁止强推、绕过分支保护或自动合并。建议仓库设置规则保护默认分支、要求所有选中平台检查、禁止未审核 workflow 变更；规则设置需管理员确认，本工具不自动修改。正式发行仅允许经过 CI 验收且已进入默认分支历史的精确 commit 创建新草稿 `devctl ci draft vX.Y.Z --authorize-draft`。人工核对签名、公证、标签与发布内容后发布，禁止宣称草稿已公开发布。
