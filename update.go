package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// 可在编译时通过 -ldflags "-X main.AppVersion=v1.0.0 -X main.GitHubRepo=owner/repo" 注入。
var (
	AppVersion = "v1.1.0"
	GitHubRepo = ""
)

type ghRelease struct {
	TagName string    `json:"tag_name"`
	HTMLURL string    `json:"html_url"`
	Assets  []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

func expectedReleaseAssetName(goos, goarch string) string {
	name := fmt.Sprintf("clash-node-probe-%s-%s", goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func normalizeVersionTag(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

var releaseVersionRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func compareVersionNumber(a, b string) int {
	if n := cmp.Compare(len(a), len(b)); n != 0 {
		return n
	}
	return strings.Compare(a, b)
}

// compareReleaseVersions 按 SemVer 比较，构建元数据不参与优先级。
func compareReleaseVersions(a, b string) (int, bool) {
	x := releaseVersionRE.FindStringSubmatch(normalizeVersionTag(a))
	y := releaseVersionRE.FindStringSubmatch(normalizeVersionTag(b))
	if x == nil || y == nil {
		return 0, false
	}
	for _, pre := range []string{x[4], y[4]} {
		for _, part := range strings.Split(pre, ".") {
			if len(part) > 1 && part[0] == '0' && strings.Trim(part, "0123456789") == "" {
				return 0, false
			}
		}
	}
	for i := 1; i <= 3; i++ {
		if n := compareVersionNumber(x[i], y[i]); n != 0 {
			return n, true
		}
	}
	if x[4] == "" || y[4] == "" {
		return cmp.Compare(len(y[4]), len(x[4])), true
	}
	left, right := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := 0; i < min(len(left), len(right)); i++ {
		l, r := left[i], right[i]
		if l == r {
			continue
		}
		lNum := strings.Trim(l, "0123456789") == ""
		rNum := strings.Trim(r, "0123456789") == ""
		switch {
		case lNum && rNum:
			return compareVersionNumber(l, r), true
		case lNum:
			return -1, true
		case rNum:
			return 1, true
		default:
			return strings.Compare(l, r), true
		}
	}
	return cmp.Compare(len(left), len(right)), true
}

func parseSHA256Sums(content string, assetName string) string {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 {
			sum := strings.ToLower(strings.TrimSpace(fields[0]))
			file := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
			if strings.TrimPrefix(file, "./") == assetName {
				if digest, err := hex.DecodeString(sum); err == nil && len(digest) == sha256.Size {
					return sum
				}
				return ""
			}
		}
	}
	return ""
}

func newUpdateHTTPClient(proxyAddr string, timeout time.Duration) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxyAddr != "" {
		u, err := url.Parse(proxyAddr)
		if err != nil {
			return nil, fmt.Errorf("无效的 --proxy 地址")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}, nil
}

func extractReleaseTagFromLocation(loc string) string {
	idx := strings.LastIndex(loc, "/tag/")
	if idx < 0 {
		return ""
	}
	tag := strings.TrimSpace(loc[idx+len("/tag/"):])
	if cut := strings.IndexAny(tag, "?#"); cut >= 0 {
		tag = tag[:cut]
	}
	return strings.TrimSpace(tag)
}

func resolveLatestReleaseByRedirect(ctx context.Context, cli *http.Client, repo string) (*ghRelease, error) {
	cleanRepo := strings.Trim(repo, "/")
	noRedirCli := &http.Client{
		Transport: cli.Transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	latestURL := fmt.Sprintf("https://github.com/%s/releases/latest", cleanRepo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)

	resp, err := noRedirCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	tag := extractReleaseTagFromLocation(resp.Header.Get("Location"))
	if tag == "" {
		return nil, fmt.Errorf("未从重定向响应中解析到 %s 的最新 Release 版本", cleanRepo)
	}

	assetName := expectedReleaseAssetName(runtime.GOOS, runtime.GOARCH)
	baseDL := fmt.Sprintf("https://github.com/%s/releases/download/%s", cleanRepo, tag)
	return &ghRelease{
		TagName: tag,
		HTMLURL: fmt.Sprintf("https://github.com/%s/releases/tag/%s", cleanRepo, tag),
		Assets: []ghAsset{
			{
				Name:               assetName,
				BrowserDownloadURL: baseDL + "/" + assetName,
			},
			{
				Name:               "SHA256SUMS.txt",
				BrowserDownloadURL: baseDL + "/SHA256SUMS.txt",
			},
		},
	}, nil
}

func fetchLatestRelease(ctx context.Context, cli *http.Client, repo string) (*ghRelease, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", strings.Trim(repo, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("未找到仓库 %s 的 Release（请确认仓库已公开且已发布 v* 标签）", repo)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("查询 GitHub Release 失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func downloadToFileWithSHA256(ctx context.Context, cli *http.Client, downloadURL string, dstPath string) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := cli.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("下载失败 (HTTP %d)", resp.StatusCode)
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", 0, err
	}
	const maxUpdateBytes = 100 * 1024 * 1024
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, maxUpdateBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return "", n, copyErr
	}
	if closeErr != nil {
		return "", n, closeErr
	}
	if n > maxUpdateBytes {
		return "", n, fmt.Errorf("下载文件超出大小限制 (%d MB)", maxUpdateBytes/(1024*1024))
	}
	return hex.EncodeToString(hasher.Sum(nil)), n, nil
}

func fetchTextAsset(ctx context.Context, cli *http.Client, downloadURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	return string(b), err
}

func replaceExecutable(tmpPath, targetPath string) error {
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return err
		}
		return os.Rename(tmpPath, targetPath)
	}

	// Windows 运行中的 .exe 不能直接覆盖，但允许先重命名为 .old 再移入新文件
	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(targetPath, oldPath); err != nil {
		return fmt.Errorf("重命名旧可执行文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Rename(oldPath, targetPath)
		return fmt.Errorf("替换新可执行文件失败: %w", err)
	}
	_ = os.Remove(oldPath)
	return nil
}

func detectPackageManager(exePath string, goos string) (string, string) {
	p := strings.ReplaceAll(strings.ToLower(exePath), "\\", "/")
	if strings.Contains(p, "/cellar/clash-node-probe/") || strings.Contains(p, "/homebrew/cellar/") || strings.Contains(p, "/linuxbrew/cellar/") {
		return "Homebrew", "brew upgrade clash-node-probe"
	}
	if strings.Contains(p, "/scoop/apps/clash-node-probe/") {
		return "Scoop", "scoop update clash-node-probe"
	}
	if strings.Contains(p, "/chocolatey/lib/clash-node-probe/") {
		return "Chocolatey", "choco upgrade clash-node-probe"
	}
	if strings.Contains(p, "/winget/packages/jax-lifu.clash-node-probe") {
		return "WinGet", "winget upgrade Jax-Lifu.clash-node-probe"
	}
	if goos == "linux" && p == "/usr/bin/clash-node-probe" {
		return "系统包管理器", "对应的系统包管理器命令（如 apt / pacman）"
	}
	return "", ""
}

// runUpdateCommand 处理 `clash-node-probe update` / `upgrade` 子命令。
func runUpdateCommand(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	defaultRepo := GitHubRepo
	if envRepo := strings.TrimSpace(os.Getenv("CLASH_NODE_PROBE_REPO")); envRepo != "" {
		defaultRepo = envRepo
	}
	repo := fs.String("repo", defaultRepo, "GitHub 仓库，格式为 owner/repo（也可通过环境变量 CLASH_NODE_PROBE_REPO 设置）")
	proxy := fs.String("proxy", "", "可选下载代理地址，如 http://127.0.0.1:7897（默认读取 HTTPS_PROXY）")
	checkOnly := fs.Bool("check", false, "仅检查是否有新版本，不执行下载替换")
	force := fs.Bool("force", false, "强制安装目标版本（允许降级，仍校验 SHA256）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoStr := strings.TrimSpace(*repo)
	if repoStr == "" || !strings.Contains(repoStr, "/") {
		fmt.Fprintln(os.Stderr, "[错误] 未配置 GitHub 仓库地址。请通过 --repo owner/repo 指定，或在通过 GitHub Actions Release 构建的二进制中自动内置。")
		return 1
	}

	cli, err := newUpdateHTTPClient(*proxy, 90*time.Second)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[错误] %v\n", err)
		return 1
	}

	fmt.Fprintf(os.Stderr, "正在检查 GitHub Release (%s)...\n", repoStr)
	rel, err := resolveLatestReleaseByRedirect(ctx, cli, repoStr)
	if err != nil {
		rel, err = fetchLatestRelease(ctx, cli, repoStr)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[错误] %v\n", err)
		return 1
	}

	fmt.Printf("当前版本: %s | 最新版本: %s (%s)\n", AppVersion, rel.TagName, rel.HTMLURL)
	if !*force {
		order, comparable := compareReleaseVersions(AppVersion, rel.TagName)
		switch {
		case !comparable:
			fmt.Fprintln(os.Stderr, "[错误] 无法比较版本号，如需安装该版本请使用 --force。")
			return 1
		case order > 0:
			fmt.Println("当前版本高于最新发布版，保留当前版本。")
			return 0
		case order == 0:
			fmt.Println("当前已是最新版本，无需更新。")
			return 0
		}
	}

	targetAsset, checksumAsset, err := rel.updateAssets(expectedReleaseAssetName(runtime.GOOS, runtime.GOARCH))
	if err != nil {
		fmt.Fprintln(os.Stderr, "[错误]", err)
		return 1
	}

	if *checkOnly {
		fmt.Printf("发现可用更新: %s -> %s\n下载地址: %s\n", AppVersion, rel.TagName, targetAsset.BrowserDownloadURL)
		return 0
	}

	exePath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[错误] 获取当前程序路径失败: %v\n", err)
		return 1
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	if !*force {
		if pmName, pmCmd := detectPackageManager(exePath, runtime.GOOS); pmName != "" {
			fmt.Printf("检测到当前程序由 %s 托管 (%s)，建议使用 `%s` 进行升级（如需强行原地替换，请附加 --force）。\n", pmName, exePath, pmCmd)
			return 0
		}
	}
	if !isDirWritable(filepath.Dir(exePath)) {
		fmt.Fprintf(os.Stderr, "[错误] 目标目录 %s 不可写，无法原地替换二进制（请使用 sudo 或以管理员身份重试）。\n", filepath.Dir(exePath))
		return 1
	}
	nBytes, err := installVerifiedRelease(ctx, cli, targetAsset, checksumAsset, exePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[错误]", err)
		return 1
	}
	fmt.Printf("更新成功！已将 %s 更新至 %s (%.2f MB)。\n", exePath, rel.TagName, float64(nBytes)/(1024*1024))
	return 0
}

func (rel *ghRelease) updateAssets(assetName string) (ghAsset, ghAsset, error) {
	var target, sums ghAsset
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			target = a
		case "SHA256SUMS.txt":
			sums = a
		}
	}
	if target.BrowserDownloadURL == "" {
		return target, sums, fmt.Errorf("Release %s 缺少平台文件 %s", rel.TagName, assetName)
	}
	if sums.BrowserDownloadURL == "" {
		return target, sums, fmt.Errorf("Release %s 缺少 SHA256SUMS.txt，已中止更新", rel.TagName)
	}
	return target, sums, nil
}

func installVerifiedRelease(ctx context.Context, cli *http.Client, target, sums ghAsset, exePath string) (int64, error) {
	sumText, err := fetchTextAsset(ctx, cli, sums.BrowserDownloadURL)
	if err != nil {
		return 0, fmt.Errorf("下载 SHA256SUMS.txt 失败: %w", err)
	}
	expected := parseSHA256Sums(sumText, target.Name)
	if expected == "" {
		return 0, fmt.Errorf("SHA256SUMS.txt 缺少 %s 的有效摘要", target.Name)
	}
	tmp, err := os.CreateTemp(filepath.Dir(exePath), "."+filepath.Base(exePath)+"-*.update.tmp")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	fmt.Fprintln(os.Stderr, "正在下载", target.Name)
	actual, size, err := downloadToFileWithSHA256(ctx, cli, target.BrowserDownloadURL, tmp.Name())
	if err != nil {
		return 0, fmt.Errorf("下载更新失败: %w", err)
	}
	if actual != expected {
		return 0, fmt.Errorf("SHA256 校验失败，已中止替换")
	}
	if err := replaceExecutable(tmp.Name(), exePath); err != nil {
		return 0, fmt.Errorf("替换程序失败: %w", err)
	}
	fmt.Fprintf(os.Stderr, "SHA256 校验通过 (%s)。\n", actual[:12])
	return size, nil
}
