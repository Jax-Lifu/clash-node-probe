# 更新日志

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范，版本号遵循 [语义化版本（SemVer）](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 新增
- 新增多平台包管理器清单与发布自动化：
  - Homebrew Formula（`Formula/clash-node-probe.rb`）及 Release 自动同步至 `homebrew-tap`
  - Scoop Bucket 清单（`bucket/clash-node-probe.json`）
  - Debian/Ubuntu `.deb` 打包（`amd64` / `arm64`）并纳入 `SHA256SUMS.txt`
  - Arch Linux AUR 构建清单（`packaging/aur/PKGBUILD`）
  - Chocolatey 包定义（`packaging/chocolatey/`）
  - WinGet 清单（`packaging/winget/`）及自动发布集成
- 新增 `CHANGELOG.md` 变更记录文件。

### 改进
- 优化 Windows 安装脚本 `install.ps1`，优先复用已在 `PATH` 中的用户级可执行目录。

### 文档
- 修正 `README.md` 与 `install.sh` 中的示例版本号（`v1.0.0` -> `v1.0.3`），补充各包管理器安装与升级指南。
- 完善 `AGENTS.md` 中的包管理器清单职责与发布流程说明。

## [1.0.3] - 2026-11-27

### 修复
- `clash-node-probe update` 与 `install.ps1` 优先通过 `releases/latest` HTTP 重定向解析最新版本，规避 GitHub API 未认证限流（403 Rate Limit），失败时自动回退至 API。

### 测试
- 补充重定向 Tag 解析单元测试（`TestExtractReleaseTagFromLocation`）。

## [1.0.2] - 2026-11-27

### 优化
- 在 `Makefile` 与 `.github/workflows/release.yml` 中启用 UPX 5.3.1 压缩 Windows（`amd64` / `arm64`）产物（体积由 ~6.0-6.5 MiB 降至 ~1.8-2.1 MiB），并在压缩后执行 `upx -t` 完整性校验。

## [1.0.1] - 2026-11-27

### 新增
- 提供 macOS/Linux 一键安装脚本 `install.sh` 与 Windows PowerShell 一键安装脚本 `install.ps1`，支持自动识别系统与 CPU 架构并强制校验 `SHA256SUMS.txt`。

### 修复
- 修复 Windows 发布构建：为 `windows/amd64` 指定 `GOAMD64=v1`，并移除当时不兼容 `windows/arm64` 的 UPX 4.x 压缩。

## [1.0.0] - 2026-11-25

### 新增
- 首个正式版本发布：
  - 支持连接本机 Clash Verge 控制接口（Unix Socket / HTTP Controller）或自动启动临时隔离 `mihomo` 内核进行双阶段并发测速。
  - 支持未检测到内核时自动从 `MetaCubeX/mihomo` 最新 Release 下载并缓存（只读目录自动回退用户缓存目录）。
  - 支持 Clash YAML、Base64 与明文多协议 URI（`vless`/`vmess`/`ss`/`trojan`/`hysteria2`/`hy2`）订阅解析及多源重名去重合并。
  - 支持 AWS CheckIP、Cloudflare Trace、本地 `Country.mmdb` 与 Google Gemini 页面地区码多源真实出口合规探测，默认过滤港澳台节点。
  - 支持 Gemini 网页、Gemini API 与 Maven Central 可用性实测，输出中文宽字符对齐表格、综合推荐与 JSON 结果。
  - 内置带 `SHA256SUMS.txt` 强制校验的 `update` / `upgrade` 自更新子命令，并配置 6 平台 GitHub Actions CI/Release 流水线。

[Unreleased]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.3...HEAD
[1.0.3]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.2...v1.0.3
[1.0.2]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/Jax-Lifu/clash-node-probe/releases/tag/v1.0.0
