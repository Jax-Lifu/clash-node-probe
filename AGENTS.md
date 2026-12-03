# AGENTS.md

本文件为 AI Coding Agent 与协作者提供 `clash-node-probe` 仓库的架构说明、开发规范与验证约定。

## 项目概览

`clash-node-probe` 是一个零外部运行时依赖（仅依赖 `gopkg.in/yaml.v3` 与本机/自动下载的 `mihomo` 内核）的 Go 跨平台 CLI 工具，用于：

1. 通过 Clash Verge 控制接口（Unix Socket / HTTP Controller）或临时隔离的 `mihomo` 内核并发初筛节点延迟与稳定性。
2. 通过多端口隔离的临时 `mihomo` 实例并发探测每个候选节点的真实出口 IP、本地 `Country.mmdb` 归属地、Cloudflare Trace、Google/Gemini 真实地区视角（识别“送中/送港”）、Gemini API 与 Maven Central 可用性。
3. 支持 Clash YAML、Base64 与明文多协议 URI（`vless`/`vmess`/`ss`/`trojan`/`hysteria2`/`hy2`）订阅解析及多源合并。
4. 支持通过 GitHub Releases 执行带 SHA256 校验的 `update` 自更新。

## 目录与文件职责

| 文件 | 职责 |
| --- | --- |
| `main.go` | CLI 入口、子命令路由（`update`/`upgrade`/`version`）、参数解析、两阶段并发探测调度 |
| `probe.go` | `MihomoClient`、独立控制内核启动、多端口隔离 HTTP 探测、AWS/CF/Gemini/Maven 检测逻辑 |
| `compliance.go` | 港澳台节点名称识别、公网 IP 校验（排除内网/FakeIP/CGNAT/保留段）、多源出口合规综合判定 |
| `sub_parser.go` | Clash YAML / Base64 / 多协议 URI 订阅解析与重名去重合并 |
| `mmdb.go` | 纯 Go 只读 MaxMind `Country.mmdb` 解析器（并发安全） |
| `mihomo_download.go` | 未找到内核时自动从 `MetaCubeX/mihomo` 最新 Release 下载解压（只读目录自动回退用户缓存目录） |
| `update.go` | `update` / `upgrade` 自更新实现、GitHub Release 查询、SHA256 强制校验与跨平台原地替换 |
| `report.go` | 终端宽字符对齐表格渲染、综合推荐输出、JSON 输出 |
| `platform.go` | macOS / Linux / Windows 默认配置目录、Socket 路径、`mihomo` 查找优先级与缓存目录 |
| `proc_unix.go` / `proc_windows.go` | 分平台子进程优雅退出与强制终止（使用 `//go:build` 标签隔离） |
| `VERSION` | 默认版本号单一来源（例如 `v1.0.3`），本地未打 Git Tag 时由 `Makefile` 读取 |
| `CHANGELOG.md` | 遵循 Keep a Changelog 规范的版本变更记录，发版前需同步更新并同步至 GitHub Release 说明 |
| `install.sh` / `install.ps1` | macOS/Linux 与 Windows 一键安装脚本，自动识别架构并校验 `SHA256SUMS.txt` |
| `Formula/clash-node-probe.rb` | Homebrew Formula（macOS/Linux `arm64`/`amd64`） |
| `bucket/clash-node-probe.json` | Scoop Bucket 清单（Windows `64bit`/`arm64`） |
| `packaging/aur/PKGBUILD` | Arch Linux AUR (`clash-node-probe-bin`) 构建清单 |
| `packaging/chocolatey/` | Chocolatey `.nuspec` 与 `chocolateyinstall.ps1` 安装清单 |
| `packaging/winget/` | WinGet (`Jax-Lifu.clash-node-probe`) 多文件清单 |
| `Makefile` | 本地测试、`vet`、多平台交叉编译及 Linux/Windows UPX 压缩 |
| `.github/release.yml` | GitHub Release 自动生成变更分类配置 |
| `.github/workflows/ci.yml` | PR / Push 的格式检查、静态检查、竞态测试与 6 平台交叉编译校验 |
| `.github/workflows/release.yml` | 推送 `v*` 标签或手动触发的 6 平台构建、`.deb` 打包、`SHA256SUMS.txt` 生成、Release 发布及包管理器清单自动同步 |

## 常用开发与验证命令

提交或交付任何改动前，必须确保以下命令全部通过：

```bash
# 格式检查（CI 会强制拦截未格式化文件）
gofmt -w . && test -z "$(gofmt -l .)"

# 静态检查与带竞态检测的单元测试
go vet ./...
go test -race -v ./...

# 本地编译并验证版本号
make build
./dist/clash-node-probe --version

# 6 平台完整构建（Linux/Windows 需要本机安装 upx）
make build-all
```

## 关键开发约定

1. **版本管理与发布流程**：
   - 发版前同步更新 `VERSION`、`update.go` 中的默认 `AppVersion` 以及 `CHANGELOG.md`（将 `[Unreleased]` 整理为对应版本并更新底部对比链接），再打 Git Tag（如 `v1.1.0`）并推送，由 `.github/workflows/release.yml` 自动构建发布。
   - 不要把 `AppVersion` 改回 `dev`。
   - `.github/workflows/release.yml` 可选使用仓库 Secrets/Variables：`HOMEBREW_TAP_TOKEN`（配合 `vars.HOMEBREW_TAP_REPO`，默认 `qytech/homebrew-tap`）与 `WINGET_TOKEN`；未配置时自动跳过对应外部仓库推送并打印提示。
   - 直接推送 `main`（未走 PR）时，GitHub 原生 `generate_release_notes` 仅会生成 `Full Changelog` 对比链接；发版后应使用 `gh release edit <tag> --notes-file ...` 从 `CHANGELOG.md` 同步完整中文更新日志。
2. **跨平台兼容性**：
   - 涉及 OS 信号、进程退出、路径或 `.exe` 替换的逻辑必须同时兼顾 `darwin`、`linux`、`windows`，必要时使用 `//go:build !windows` / `//go:build windows` 隔离。
   - 不要引入需要 CGO 的依赖，保持 `CGO_ENABLED=0` 可全平台静态交叉编译。
3. **产物命名与自更新契约**：
   - `Makefile`、`.github/workflows/release.yml` 与 `update.go` 中的 `expectedReleaseAssetName` 必须严格保持一致：
     `clash-node-probe-{darwin|linux|windows}-{amd64|arm64}[.exe]` 以及 `SHA256SUMS.txt`（`SHA256SUMS.txt` 中额外包含的 `clash-node-probe_{ver}_{amd64|arm64}.deb` 会被 `update.go` 的精确文件名查表安全忽略）。
   - `update.go` 与 `install.ps1` / `install.sh` 优先通过 `releases/latest` HTTP 重定向解析最新版本 Tag，以规避未认证 GitHub API 限流，并在失败时回退至 GitHub API。
   - macOS 二进制**不要**使用 UPX 压缩（会导致 Gatekeeper / 代码签名异常）；Linux 与 Windows 压缩需使用 UPX 5.x（UPX 4.x 不支持 `windows/arm64`），压缩后需执行 `upx -t` 校验。
4. **安全与隐私纪律**：
   - 严禁将真实订阅链接、机场配置文件（`clash-verge.yaml`、`config.yaml`、`sub.yaml`）、`Country.mmdb` 或编译产物提交到仓库。
   - 新增网络请求必须携带 `context.Context` 与合理超时，并限制响应体读取上限（`io.LimitReader`）。
   - 修改自更新逻辑时，不得弱化或静默跳过 `SHA256SUMS.txt` 完整性校验。
5. **保持精简**：
   - 优先使用 Go 标准库，避免为简单工具函数引入第三方依赖；改动聚焦需求本身，不顺带做无关重构。
