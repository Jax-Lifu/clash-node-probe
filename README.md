# clash-node-probe

[![Release](https://img.shields.io/github/v/release/Jax-Lifu/clash-node-probe?sort=semver)](https://github.com/Jax-Lifu/clash-node-probe/releases)
[![CI](https://github.com/Jax-Lifu/clash-node-probe/actions/workflows/ci.yml/badge.svg)](https://github.com/Jax-Lifu/clash-node-probe/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go)](go.mod)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

一个轻量、跨平台的 Clash / Mihomo 节点批量测速与真实出口合规探测 CLI 工具，支持 macOS、Linux 与 Windows。查看完整版本记录请前往 [更新日志](CHANGELOG.md)。

## 核心特性

- **双模式运行**：优先复用本机运行中的 Clash Verge 控制接口（Unix Socket / HTTP Controller）；未启动 Clash Verge、Windows 环境或传入 `--sub` 时自动启动临时隔离的 `mihomo` 内核，不污染现有代理配置。
- **自动获取内核**：若本机未安装 Clash Verge 或 `mihomo`，可自动从 `MetaCubeX/mihomo` 最新 Release 下载并缓存（程序同目录只读时自动回退至用户缓存目录）。
- **多协议订阅解析**：支持标准 Clash YAML、Base64 编码订阅与明文 URI 列表（`vless://`、`vmess://`、`ss://`、`trojan://`、`hysteria2://`、`hy2://`），支持多次传入 `--sub` 自动合并并去重命名。
- **多源真实出口合规校验**：
  - 并发校验 AWS CheckIP、Cloudflare Trace、本地 `Country.mmdb` 与备用 GeoIP 接口，拦截内网 / FakeIP / CGNAT / 中国出口 / 分流含中国 IP。
  - 默认自动排除香港、澳门、台湾名称及出口节点（可通过 `--allow-hk-mo-tw` 放行）。
  - 模拟浏览器探测 `gemini.google.com`，提取 Google 视角国家码，精准识别“送中 / 送港”节点。
- **业务可用性实测**：并发实测 Gemini 网页、Gemini API 与 Maven Central 可用性，输出中文宽字符对齐表格或结构化 JSON，并给出综合切换推荐。
- **一键自更新**：内置 `update` / `upgrade` 子命令，自动拉取 GitHub Releases 对应平台二进制并强制执行 `SHA256SUMS.txt` 校验。

## 安装

### 方式一：包管理器安装

**macOS / Linux：**

- **Homebrew**（支持 macOS Apple Silicon / Intel 与 Linux x86_64 / ARM64）：
  ```bash
  brew install qytech/tap/clash-node-probe
  # 如尚未同步至 qytech/tap，也可直接从本仓库 Formula 安装：
  # brew tap jax-lifu/clash-node-probe https://github.com/Jax-Lifu/clash-node-probe && brew install jax-lifu/clash-node-probe/clash-node-probe
  ```
- **Debian / Ubuntu**（从 [GitHub Releases](https://github.com/Jax-Lifu/clash-node-probe/releases) 下载 `.deb`，支持 `amd64` 与 `arm64`）：
  ```bash
  sudo apt install ./clash-node-probe_1.0.3_amd64.deb   # 或 clash-node-probe_1.0.3_arm64.deb
  ```
- **Arch Linux**（使用 [packaging/aur/PKGBUILD](packaging/aur/PKGBUILD) 或 Release 附带的 `PKGBUILD`）：
  ```bash
  makepkg -si
  ```

**Windows：**

- **Scoop**（支持 Windows x64 / ARM64，仓库自带 [bucket/clash-node-probe.json](bucket/clash-node-probe.json)）：
  ```powershell
  scoop install https://raw.githubusercontent.com/Jax-Lifu/clash-node-probe/main/bucket/clash-node-probe.json
  # 如需通过 bucket 追踪更新，也可使用:
  # scoop bucket add clash-node-probe https://github.com/Jax-Lifu/clash-node-probe && scoop install clash-node-probe/clash-node-probe
  ```
- **WinGet**（清单位于 [packaging/winget/](packaging/winget/)）：
  ```powershell
  winget install --id Jax-Lifu.clash-node-probe --exact --source winget
  ```
- **Chocolatey**（包定义位于 [packaging/chocolatey/](packaging/chocolatey/)）：
  ```powershell
  choco install clash-node-probe
  ```

### 方式二：一键安装脚本

自动识别系统与 CPU 架构，从 GitHub Releases 下载并校验 `SHA256SUMS.txt` 后安装：

**macOS / Linux：**

```bash
curl -fsSL https://raw.githubusercontent.com/Jax-Lifu/clash-node-probe/main/install.sh | sh
```

**Windows (PowerShell)：**

```powershell
irm https://raw.githubusercontent.com/Jax-Lifu/clash-node-probe/main/install.ps1 | iex
```

支持通过环境变量自定义安装版本或目录：

```bash
# macOS / Linux 指定版本或安装目录
curl -fsSL https://raw.githubusercontent.com/Jax-Lifu/clash-node-probe/main/install.sh | VERSION=v1.0.3 INSTALL_DIR="$HOME/.local/bin" sh
```

```powershell
# Windows 指定版本或安装目录
$env:VERSION="v1.0.3"; $env:INSTALL_DIR="C:\Tools\clash-node-probe"; irm https://raw.githubusercontent.com/Jax-Lifu/clash-node-probe/main/install.ps1 | iex
```

### 方式三：下载预编译二进制

前往仓库 [GitHub Releases](https://github.com/Jax-Lifu/clash-node-probe/releases) 下载对应平台的可执行文件：

- macOS Apple Silicon：`clash-node-probe-darwin-arm64`
- macOS Intel：`clash-node-probe-darwin-amd64`
- Linux x86_64 / ARM64：`clash-node-probe-linux-amd64` / `clash-node-probe-linux-arm64`
- Windows x64 / ARM64：`clash-node-probe-windows-amd64.exe` / `clash-node-probe-windows-arm64.exe`

macOS / Linux 赋予执行权限后即可使用：

```bash
chmod +x clash-node-probe-darwin-arm64
mv clash-node-probe-darwin-arm64 /usr/local/bin/clash-node-probe
clash-node-probe --version
```

### 方式四：源码编译

需要 Go 1.23+：

```bash
git clone https://github.com/Jax-Lifu/clash-node-probe.git
cd clash-node-probe
make build
./dist/clash-node-probe --version
```

> 若通过 Homebrew / Scoop / WinGet / Chocolatey / apt / pacman 安装，建议优先使用对应包管理器升级（如 `brew upgrade clash-node-probe`、`scoop update clash-node-probe`、`winget upgrade Jax-Lifu.clash-node-probe`、`choco upgrade clash-node-probe`）；使用一键脚本或预编译二进制安装时可直接使用 `clash-node-probe update`。

## 快速开始

```bash
# 1. 自动连接本机 Clash Verge（若未启动则自动回退至独立隔离内核）
clash-node-probe

# 2. 直接测试一个或多个订阅链接 / 本地订阅文件
clash-node-probe --sub "https://example.com/sub?token=xxx"
clash-node-probe --sub ./sub1.yaml --sub ./sub2.txt

# 3. 仅测试日本/新加坡节点，取前 10 个做 5 轮稳定性测试
clash-node-probe --filter '日本|新加坡' --top 10 --rounds 5

# 4. 允许测试港澳台节点，并以 JSON 格式输出（方便脚本集成）
clash-node-probe --allow-hk-mo-tw --json

# 5. 仅做延迟测速，跳过真实出口 IP 与 Gemini/Maven HTTP 探测
clash-node-probe --skip-http

# 6. 检查或执行自更新
clash-node-probe update --check
clash-node-probe update
```

## 子命令与常用参数

### 子命令

| 命令 | 说明 |
| --- | --- |
| `clash-node-probe [flags]` | 执行节点初筛、多轮测速与真实出口深度探测 |
| `clash-node-probe update [flags]` | 从 GitHub Releases 检查并更新当前二进制（别名 `upgrade`） |
| `clash-node-probe version` | 显示当前版本号与运行平台（别名 `-v` / `--version`） |

### 探测参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--sub` | 空 | 订阅 URL 或本地文件路径，可重复传入多次 |
| `--config` | Clash Verge 默认配置路径 | 本地 Clash YAML 或 Base64/URI 订阅文件 |
| `--controller` | 空 | HTTP External Controller 地址（如 `http://127.0.0.1:9097`） |
| `--secret` | 空 | HTTP External Controller 鉴权密钥 |
| `--socket` | 系统默认路径 | `verge-mihomo` Unix Socket 路径（仅 macOS/Linux） |
| `--standalone` | `false` | 强制使用临时隔离 `mihomo` 内核完成全部测速 |
| `--mihomo-bin` | 自动探测 | 指定 `verge-mihomo` / `mihomo` 可执行文件路径 |
| `--no-auto-download` | `false` | 未找到 `mihomo` 内核时禁止自动下载 |
| `--mmdb` | 自动探测 | 指定 MaxMind `Country.mmdb` 路径 |
| `--filter` | 空 | 仅测试匹配正则的节点名称 |
| `--exclude` | `官网\|剩余\|到期\|套餐\|流量\|重置\|网址` | 排除匹配正则的节点名称 |
| `--allow-hk-mo-tw` | `false` | 允许测试香港/澳门/台湾节点（别名 `--allow-hk-mo`） |
| `--top` | `15` | 初筛后进入多轮测速和深度检测的节点数量 |
| `--rounds` | `3` | 候选节点稳定性测速轮数 |
| `--timeout` | `4000` | `mihomo` 单次延迟测速超时（毫秒） |
| `--http-timeout` | `10` | 真实出口 IP 与服务探测超时（秒，别名 `--curl-timeout`） |
| `--workers` | `20` | 最大并发探测数 |
| `--skip-http` | `false` | 跳过真实 HTTP 与出口 IP 探测 |
| `--hide-ip` | `false` | 输出表格中隐藏真实出口 IP 列 |
| `--json` | `false` | 以 JSON 格式输出结果 |

### `update` 参数

| 参数 | 说明 |
| --- | --- |
| `--repo owner/repo` | 指定 GitHub 仓库（GitHub Actions 发布版已内置，也可通过 `CLASH_NODE_PROBE_REPO` 设置） |
| `--proxy url` | 指定下载代理（如 `http://127.0.0.1:7897`，默认遵循 `HTTPS_PROXY`） |
| `--check` | 仅检查是否有新版本，不执行替换 |
| `--force` | 即使版本一致也强制重新下载替换 |

## 本地构建与发布

```bash
# 运行测试与静态检查
make test
make vet

# 构建当前平台二进制
make build

# 构建全平台产物（Linux 与 Windows 使用 upx 5.x 压缩，macOS 可通过 brew install upx 安装；macOS 不做 UPX 压缩）
make build-all
```

推送版本标签后，GitHub Actions（`.github/workflows/release.yml`）会自动完成测试、6 平台构建、`.deb` 打包、`SHA256SUMS.txt` 生成、Release 发布及包管理器清单同步：

```bash
git tag v1.1.0
git push origin v1.1.0
```

## 更新日志

详细版本变更记录请查看 [CHANGELOG.md](CHANGELOG.md) 与 [GitHub Releases](https://github.com/Jax-Lifu/clash-node-probe/releases)。

## License

本项目采用 [MIT License](LICENSE) 开源。
