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
- **业务可用性实测**：按需实测 Gemini 网页及 API、OpenAI、Claude 与 Maven Central 的网络可达性，输出中文宽字符对齐表格或结构化 JSON，并给出综合切换推荐。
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

# 2. 查看当前配置中的所有代理策略组，并按指定分组测速后自动切换
clash-node-probe --list-groups
clash-node-probe --group '节点选择' --auto-switch

# 3. 检测 Gemini/OpenAI/Claude/Maven 全服务解锁，并对 Top 3 合规节点测速且导出干净订阅
clash-node-probe --services all --speed-test --export clean.yaml

# 4. 每 30 分钟守护巡检并自动维持最佳合规节点
clash-node-probe --watch 30m --auto-switch

# 5. 直接测试一个或多个订阅链接 / 本地订阅文件
clash-node-probe --sub "https://example.com/sub?token=xxx"
clash-node-probe --sub ./sub1.yaml --sub ./sub2.txt

# 6. 预检订阅并显示跳过或重命名的条目
clash-node-probe validate --sub ./sub1.yaml --sub ./sub2.txt --json

# 7. 仅测试日本/新加坡节点，取前 10 个做 5 轮稳定性测试
clash-node-probe --filter '日本|新加坡' --top 10 --rounds 5

# 8. 允许测试港澳台节点，并以 JSON 格式输出（方便脚本集成）
clash-node-probe --allow-hk-mo-tw --json

# 9. 仅做延迟测速，跳过真实出口 IP 与 Gemini/Maven HTTP 探测
clash-node-probe --skip-http

# 10. 检查或执行自更新
clash-node-probe update --check
clash-node-probe update
```

## 子命令与常用参数

### 子命令

| 命令 | 说明 |
| --- | --- |
| `clash-node-probe [flags]` | 执行节点初筛、多轮测速与真实出口深度探测 |
| `clash-node-probe validate [flags]` | 预检订阅格式、重名节点和本地 provider 引用，输出逐源统计与诊断行号 |
| `clash-node-probe update [flags]` | 从 GitHub Releases 检查并更新当前二进制（别名 `upgrade`） |
| `clash-node-probe version` | 显示当前版本号与运行平台（别名 `-v` / `--version`） |

### 订阅预检

`validate` 与正式探测使用同一套解析规则。本地文件可通过 `--config` 或 `--sub` 读取。多源合并可重复使用 `--sub`，远程下载支持 `--proxy`。预检只解析输入，无需安装或启动 mihomo。

每个源报告接受、跳过和重命名的数量。诊断以源序号和行号定位问题，本地 provider 另附序号，Base64 订阅使用解码后的行号。`--json` 适用于脚本。完整解析返回 `0`，只有重名也返回 `0`。源读取失败、没有有效节点或有跳过项返回 `1`，参数错误返回 `2`。

### 探测参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--sub` | 空 | 订阅 URL 或本地文件路径，可重复传入多次 |
| `--proxy` | 空 | 拉取 `--sub` 远程订阅及自动下载 `mihomo` 时使用的代理地址（如 `http://127.0.0.1:7897`） |
| `--config` | Clash Verge 默认配置路径 | 本地 Clash YAML 或 Base64/URI 订阅文件 |
| `--controller` | 空 | HTTP External Controller 地址（如 `http://127.0.0.1:9097`） |
| `--secret` | 空 | HTTP External Controller 鉴权密钥 |
| `--group` | 自动探测 | 指定代理组名称（限定探测该分组成员并用于 `--auto-switch` 自动切换） |
| `--list-groups` | `false` | 列出当前代理配置中的所有策略组（名称、类型、成员数与当前节点）并退出 |
| `--auto-switch` | `false` | 探测完成后自动将目标代理组切换至综合推荐节点（需连接控制接口） |
| `--socket` | 系统默认路径 | `verge-mihomo` Unix Socket 路径（仅 macOS/Linux） |
| `--standalone` | `false` | 强制使用临时隔离 `mihomo` 内核完成全部测速 |
| `--mihomo-bin` | 自动探测 | 指定 `verge-mihomo` / `mihomo` 可执行文件路径 |
| `--no-auto-download` | `false` | 未找到 `mihomo` 内核时禁止自动下载 |
| `--dns` | `223.5.5.5,119.29.29.29` | 临时 `mihomo` 内核使用的 DNS 服务器（逗号分隔） |
| `--mmdb` | 自动探测 | 指定 MaxMind `Country.mmdb` 路径 |
| `--filter` | 空 | 仅测试匹配正则的节点名称 |
| `--exclude` | `官网\|剩余\|到期\|套餐\|流量\|重置\|网址` | 排除匹配正则的节点名称 |
| `--allow-hk-mo-tw` | `false` | 允许测试香港/澳门/台湾节点（别名 `--allow-hk-mo`） |
| `--top` | `15` | 初筛后进入深度检测的节点数量。守护切换时会额外复核落在 Top N 之外的可达当前节点 |
| `--rounds` | `3` | 候选节点稳定性测速轮数 |
| `--timeout` | `4000` | `mihomo` 单次延迟测速超时（毫秒） |
| `--http-timeout` | `10` | 真实出口 IP 与服务探测超时（秒，别名 `--curl-timeout`） |
| `--workers` | `20` | 最大并发探测数 |
| `--skip-http` | `false` | 跳过真实 HTTP 与出口 IP 探测 |
| `--services` | `gemini,maven` | 启用的服务探测项（逗号分隔：`gemini,openai,claude,maven` 或 `all`/`none`） |
| `--check-url` | 空 | 可选自定义 HTTP 探测 URL（检测各合规节点访问状态码） |
| `--speed-test` | `false` | 对通过合规校验的前 3 个节点执行 5MB 下载带宽测速 |
| `--export` | 空 | 将通过出口合规校验的节点导出为精简 Clash YAML 文件 |
| `--watch` | `0` | 守护巡检间隔（如 `30m`），按间隔循环探测并可配合 `--auto-switch` 自动切换 |
| `--switch-wins` | `2` | 守护模式下，同一候选取代健康节点所需的连续胜出轮数。设为 `1` 可当轮切换 |
| `--hide-ip` | `false` | 在表格、推荐摘要、校验原因和 JSON 中隐藏观测到的出口 IP |
| `--json` | `false` | 以 JSON 格式输出结果 |

### 推荐、切换与导出

- 每个观测到的公网出口 IP 都须有对应的地区依据。任何已知受限地区都会使节点被排除。尚有出口归属未知的节点标为 `UNVERIFIED`，保留在报告中，跳过自动切换和导出。
- 出口校验独立采集 Google 视角地区，即使本轮选择 `--services openai` 或 `none`。若仅 Google 地区请求超时，报告注明缺失，并依据各 IP 已有证据判定。JSON 的 `egress_observations` 提供逐 IP 依据，`google_check` 记录 `OBSERVED`、`TIMEOUT` 或 `UNAVAILABLE`。
- 推荐要求出口合规且本轮所选内置服务全部通过，再比较测速成功率、平均延迟和抖动。默认要求 Gemini 网页与 API、Maven 均通过。`--services none` 只要求出口合规。自定义 URL 的 HTTP 状态供查看，`--export` 按出口合规筛选。
- 自动切换先在目标组的直接节点中取 Top N。没有合格候选时保留当前节点。`--watch` 默认等待同一个候选连续胜出两轮，若当前节点已测为不可达、出口不合规或所选服务未通过，则可立即切换至合格节点。单次 `--auto-switch` 当轮执行。JSON 的 `switch_note` 给出暂缓切换的原因。

### `update` 参数

| 参数 | 说明 |
| --- | --- |
| `--repo owner/repo` | 指定 GitHub 仓库（GitHub Actions 发布版已内置，也可通过 `CLASH_NODE_PROBE_REPO` 设置） |
| `--proxy url` | 指定下载代理（如 `http://127.0.0.1:7897`，默认遵循 `HTTPS_PROXY`） |
| `--check` | 仅检查是否有新版本，不执行替换 |
| `--force` | 强制安装目标版本，可用于重装或降级，仍须通过 SHA256 校验 |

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
