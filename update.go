package main

import (
	"bufio"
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
	"runtime"
	"strings"
	"time"
)

// 可在编译时通过 -ldflags "-X main.AppVersion=v1.0.0 -X main.GitHubRepo=owner/repo" 注入。
var (
	AppVersion = "v1.0.3"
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

func isSameVersion(current, latest string) bool {
	c := normalizeVersionTag(current)
	l := normalizeVersionTag(latest)
	return c != "" && l != "" && c == l
}

func parseSHA256Sums(content string, assetName string) string {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			sum := strings.ToLower(strings.TrimSpace(fields[0]))
			file := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
			if file == assetName || filepath.Base(file) == assetName {
				return sum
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
			return nil, fmt.Errorf("无效的 --proxy 地址: %w", err)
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
	force := fs.Bool("force", false, "即使当前版本与最新 Release 一致也强制重新下载替换")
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

	assetName := expectedReleaseAssetName(runtime.GOOS, runtime.GOARCH)
	var targetAsset, checksumAsset *ghAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if a.Name == assetName {
			targetAsset = a
		} else if a.Name == "SHA256SUMS.txt" {
			checksumAsset = a
		}
	}

	fmt.Printf("当前版本: %s | 最新版本: %s (%s)\n", AppVersion, rel.TagName, rel.HTMLURL)
	if !*force && isSameVersion(AppVersion, rel.TagName) {
		fmt.Println("当前已是最新版本，无需更新。")
		return 0
	}

	if targetAsset == nil {
		fmt.Fprintf(os.Stderr, "[错误] 最新 Release (%s) 中未找到适配当前平台的文件: %s\n", rel.TagName, assetName)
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
	if !isDirWritable(filepath.Dir(exePath)) {
		fmt.Fprintf(os.Stderr, "[错误] 目标目录 %s 不可写，无法原地替换二进制（请使用 sudo 或以管理员身份重试）。\n", filepath.Dir(exePath))
		return 1
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(exePath + ".old")
	}
	tmpPath := filepath.Join(filepath.Dir(exePath), fmt.Sprintf(".%s.update.tmp", filepath.Base(exePath)))
	defer os.Remove(tmpPath)

	if targetAsset.Size > 0 {
		fmt.Fprintf(os.Stderr, "正在下载 %s (%.2f MB)...\n", targetAsset.Name, float64(targetAsset.Size)/(1024*1024))
	} else {
		fmt.Fprintf(os.Stderr, "正在下载 %s...\n", targetAsset.Name)
	}
	gotSHA, nBytes, err := downloadToFileWithSHA256(ctx, cli, targetAsset.BrowserDownloadURL, tmpPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[错误] 下载更新失败: %v\n", err)
		return 1
	}

	if checksumAsset != nil {
		sumText, sumErr := fetchTextAsset(ctx, cli, checksumAsset.BrowserDownloadURL)
		if sumErr != nil {
			fmt.Fprintf(os.Stderr, "[错误] 下载校验文件 SHA256SUMS.txt 失败: %v，已中止替换。\n", sumErr)
			return 1
		}
		expectedSHA := parseSHA256Sums(sumText, targetAsset.Name)
		if expectedSHA == "" {
			fmt.Fprintf(os.Stderr, "[错误] SHA256SUMS.txt 中未找到 %s 的校验记录，已中止替换。\n", targetAsset.Name)
			return 1
		}
		if !strings.EqualFold(gotSHA, expectedSHA) {
			fmt.Fprintf(os.Stderr, "[错误] SHA256 校验失败！期望 %s，实际 %s，已中止替换。\n", expectedSHA, gotSHA)
			return 1
		}
		fmt.Fprintf(os.Stderr, "SHA256 校验通过 (%s)。\n", gotSHA[:12])
	}

	if err := replaceExecutable(tmpPath, exePath); err != nil {
		fmt.Fprintf(os.Stderr, "[错误] 替换二进制失败: %v\n", err)
		return 1
	}
	fmt.Printf("更新成功！已将 %s 更新至 %s (%.2f MB)。\n", exePath, rel.TagName, float64(nBytes)/(1024*1024))
	return 0
}
