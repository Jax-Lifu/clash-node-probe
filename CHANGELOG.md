# 更新日志

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范，版本号遵循 [语义化版本（SemVer）](https://semver.org/lang/zh-CN/)。

## [Unreleased]

## [1.1.0] - 2026-12-03

### 新增
- 新增 `validate` 订阅预检，支持逐源统计、诊断行号、JSON 输出和用于 CI 的退出码。
- 新增 `--switch-wins`。守护模式默认等待同一候选连续胜出两轮，当前节点确认不可用时立即切至合格候选。
- 新增 `--services`（支持 `gemini,openai,claude,maven` 与 `all`/`none`）及 `--check-url` 参数，支持按需探测 OpenAI、Claude 与自定义 URL。
- 新增 `--speed-test` 参数，对通过出口合规校验的前 3 个节点执行 Cloudflare 5MB 下载带宽测速（`MB/s`）。
- 新增 `--export <path>` 参数，将通过出口合规校验的节点按排序顺序导出为精简 Clash YAML。
- 新增 `--watch <duration>` 守护巡检模式，支持按固定周期循环探测并配合 `--auto-switch` 自动维持最佳合规节点。
- 新增 `--auto-switch` 与 `--group` 参数，支持限定探测目标分组成员并在探测完成后自动通过控制接口切换至组内综合推荐节点；智能识别默认 `Selector` 组（自动排除 `GLOBAL` 并优先选择真实节点最多的组）。
- 新增 `--list-groups` 参数，支持以表格或 `--json` 格式列出当前配置中的所有代理策略组（名称、类型、成员/节点数与当前选中节点）。
- 新增 `--proxy` 参数支持通过指定代理拉取 `--sub` 远程订阅及首次自动下载 `mihomo` 内核，新增 `--dns` 参数自定义临时 `mihomo` 内核 DNS 服务器。
- `PrintReport` 与 `--json` 输出补充策略组列表（`groups`）、抖动（`jitter_ms`）、速率（`speed_mbps`）、目标代理组（`target_group`）、综合推荐节点（`recommended_node`）与自动切换状态字段。
- 新增多平台包管理器清单与发布自动化：
  - Homebrew Formula（`Formula/clash-node-probe.rb`）及 Release 自动同步至 `homebrew-tap`
  - Scoop Bucket 清单（`bucket/clash-node-probe.json`）
  - Debian/Ubuntu `.deb` 打包（`amd64` / `arm64`）并纳入 `SHA256SUMS.txt`
  - Arch Linux AUR 构建清单（`packaging/aur/PKGBUILD`）
  - Chocolatey 包定义（`packaging/chocolatey/`）
  - WinGet 清单（`packaging/winget/`）及自动发布集成
- 新增 `CHANGELOG.md` 变更记录文件，并补充 `probe_test.go` 与包管理器检测单元测试。

### 改进
- 重构多轮稳定性测速调度为按节点独立并发执行多轮（轮间间隔 100ms），消除慢节点超时拖慢整轮测速的木桶效应。
- 推荐和自动切换要求出口合规且所选内置服务全部通过，再比较成功率、均延迟和抖动。自动切换按目标组筛选 Top N，提交切换前复核当前选择。独立探测并发等待首尾端口就绪。
- 交互终端（TTY）新增初筛单行实时进度与表格状态 ANSI 着色（遵循 `NO_COLOR`，管道与 `--json` 自动关闭）。
- `clash-node-probe update` 新增包管理器托管路径检测（Homebrew / Scoop / Chocolatey / WinGet / `/usr/bin`），提示用户优先使用对应包管理器升级（`--force` 可强制覆盖）。
- 优化 Windows 安装脚本 `install.ps1`，优先复用已在 `PATH` 中的用户级可执行目录。

### 修复
- 自更新要求 Release 校验清单内含当前平台文件的有效 SHA256，缺失或不符均中止替换。普通更新按语义化版本阻止降级。
- 修复分流出口之间误用地区证据的问题。逐个公网 IP 核验，归属未知时标为待核验。Google 地区观测独立于 Gemini 服务开关。
- 修复订阅请求错误可能输出完整 URL，以及 `--hide-ip` 仍在推荐摘要和失败原因显示 IP 的问题。
- 单份 YAML 内的同名节点可按原顺序保留。`--sub` 读取本地文件时和 `--config` 一样展开本地 provider，远程订阅只读取响应中的内联节点。
- 修复独立模式加载本地 Clash 配置时未读取 `proxy-providers` 本地节点文件的问题。
- 修复通过 Homebrew / Scoop / Chocolatey 等包管理器安装时，自动下载 `mihomo` 内核可能写入包管理器托管目录并在升级时被清除的问题（改为自动写入用户缓存目录）。
- 修复首次自动下载 `mihomo` 内核未复用 `--proxy` 代理配置的问题。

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

[Unreleased]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.3...v1.1.0
[1.0.3]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.2...v1.0.3
[1.0.2]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/Jax-Lifu/clash-node-probe/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/Jax-Lifu/clash-node-probe/releases/tag/v1.0.0
