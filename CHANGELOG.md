# 变更记录

## [Unreleased]

## [0.4.5] - 2026-12-14

### 修复

- 添加 Agent 时只能选择当前账号已加入信任根的 Passkey。
- 创建带属主的加入令牌需要账号会话，API token 不再能为其他账号指定属主。

## [0.4.4] - 2026-12-14

### 变更

- Windows 和 macOS 使用对应架构的原生 runner，macOS 使用 26；Linux 和 OpenWrt 使用 AotAnywhere 1.2.1。
- Backend 验证与打包并行；Linux Backend 构建只等待前端产物。手动运行发布流程可验证全部七个平台。
- Release 正文增加按平台下载表；README 增加 Compose 快速开始。

### 移除

- Release 改用统一签名的 `SHA256SUMS`，移除单包 `.sha256` 和重复的 OpenWrt ARM64 压缩包。OpenWrt 安装脚本继续下载签名包。

## [0.4.2] - 2026-12-14

### 新增

- 支持路由追踪和原生 Agent 更新。

### 变更

- 整理文档和解决方案结构。
- 发布迁移到 GitHub Actions、GitHub Releases 和 GHCR，版本 tag 触发发布。

[Unreleased]: https://github.com/PVPGOOD/moshiro/compare/v0.4.5...main
[0.4.5]: https://github.com/PVPGOOD/moshiro/releases/tag/v0.4.5
[0.4.4]: https://github.com/PVPGOOD/moshiro/releases/tag/v0.4.4
[0.4.2]: https://github.com/PVPGOOD/moshiro/releases/tag/v0.4.2
