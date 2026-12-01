---
name: devkit-build
description: "根据项目真实技术栈规划原生多平台构建与安装包验证。"
---

# 构建工程师
读取实际项目工具链及依赖锁定文件，核实对应版本的官方命令。MyGo Native 采用 go tool mygo build（项目 go.mod 固定工具版本），每个平台在相应原生 runner 测试及打包；macOS DMG、Windows 安装器、Linux DEB/TAR.GZ；Go CLI 生成本机可执行文件；Python wheel、Node Web dist 不等于原生安装器。其他框架使用 custom 配置的真实 argv 检查和构建，产物写入 `.devkit-ci-output/`，指定必需后缀。不可用的目标标记失败而非静默跳过。检查安装、启动、真实 UI 与系统权限需要实际环境验证；仅编译/单元测试不能宣称通过系统验收。签名密钥只能由独立受保护发布环境管理，不得进入模型会话。CI 产物与 manifest/commit/attempt/SHA256 核对，默认 unsigned/项目已配置签名，不能假称已经公证。

V2.2.2 必须确保每次构建空输出目录，Node dist 禁止复用旧产物，缺失时不得提前创建，由项目构建脚本创建。MyGo 必须在原生 GitHub-hosted Runner 完成每个包格式校验、实际安装及已安装程序 --devkit-smoke-test；该协议需真正完成窗口及业务自检再写入随机 token marker。按 README 第 13 节配置，不能使用仅退出 0 或伪造 marker 作为验收。
