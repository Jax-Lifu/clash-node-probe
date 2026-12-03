package main

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	mihomoReleasesBase     = "https://github.com/MetaCubeX/mihomo/releases"
	maxMihomoArchiveBytes  = 100 * 1024 * 1024
	maxMihomoExtractedSize = 200 * 1024 * 1024
)

func mihomoAssetCandidates(goos, goarch, tag string) []string {
	ext := ".gz"
	if goos == "windows" {
		ext = ".zip"
	}
	if goarch == "amd64" {
		return []string{
			fmt.Sprintf("mihomo-%s-amd64-compatible-%s%s", goos, tag, ext),
			fmt.Sprintf("mihomo-%s-amd64-%s%s", goos, tag, ext),
			fmt.Sprintf("mihomo-%s-amd64-v1-%s%s", goos, tag, ext),
		}
	}
	return []string{
		fmt.Sprintf("mihomo-%s-%s-%s%s", goos, goarch, tag, ext),
	}
}

func resolveLatestMihomoTag(ctx context.Context, cli *http.Client) (string, error) {
	// 通过 github.com/MetaCubeX/mihomo/releases/latest 的 302 Location 提取最新 tag，不受 GitHub API 60次/小时限流影响
	noRedirCli := &http.Client{
		Transport: cli.Transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mihomoReleasesBase+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)
	resp, err := noRedirCli.Do(req)
	if err == nil {
		defer resp.Body.Close()
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if idx := strings.LastIndex(loc, "/tag/"); idx >= 0 {
			tag := strings.TrimSpace(loc[idx+len("/tag/"):])
			if tag != "" {
				return tag, nil
			}
		}
	}

	// 兜底：走 GitHub REST API
	rel, apiErr := fetchLatestRelease(ctx, cli, "MetaCubeX/mihomo")
	if apiErr != nil {
		if err != nil {
			return "", fmt.Errorf("获取最新 mihomo 版本失败: %v / %v", err, apiErr)
		}
		return "", fmt.Errorf("获取最新 mihomo 版本失败: %w", apiErr)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return "", errors.New("未获取到有效的 mihomo Release 版本号")
	}
	return strings.TrimSpace(rel.TagName), nil
}

func extractGzipToFile(r io.Reader, dstPath string) (int64, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	defer gz.Close()

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, io.LimitReader(gz, maxMihomoExtractedSize+1))
	closeErr := f.Close()
	if copyErr != nil {
		return n, copyErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	if n > maxMihomoExtractedSize {
		return n, errors.New("mihomo 解压文件超出大小限制")
	}
	return n, nil
}

func extractZipExeToFile(zipFilePath string, dstPath string) (int64, error) {
	zr, err := zip.OpenReader(zipFilePath)
	if err != nil {
		return 0, err
	}
	defer zr.Close()

	var target *zip.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		lower := strings.ToLower(zf.Name)
		if strings.HasSuffix(lower, ".exe") || strings.Contains(lower, "mihomo") {
			target = zf
			break
		}
	}
	if target == nil {
		return 0, errors.New("zip 压缩包中未找到 mihomo 可执行文件")
	}

	rc, err := target.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, io.LimitReader(rc, maxMihomoExtractedSize+1))
	closeErr := f.Close()
	if copyErr != nil {
		return n, copyErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	if n > maxMihomoExtractedSize {
		return n, errors.New("mihomo 解压文件超出大小限制")
	}
	return n, nil
}

func isDirWritable(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".clash-node-probe-writecheck-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func isPackageManagerManagedExe(exePath string, goos string) bool {
	pm, _ := detectPackageManager(exePath, goos)
	return pm != ""
}

func resolveMihomoDownloadDir() (string, error) {
	managed := false
	if exePath, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
			exePath = resolved
		}
		managed = isPackageManagerManagedExe(exePath, runtime.GOOS)
	}
	if !managed {
		if exeDir := executableDir(); exeDir != "" && isDirWritable(exeDir) {
			return exeDir, nil
		}
	}
	if cacheDir := defaultMihomoCacheDir(); cacheDir != "" {
		if err := os.MkdirAll(cacheDir, 0o755); err == nil && isDirWritable(cacheDir) {
			return cacheDir, nil
		}
	}
	if isDirWritable(".") {
		return ".", nil
	}
	return "", errors.New("未找到可写目录保存 mihomo（程序目录与缓存目录均不可写）")
}

// EnsureMihomoBinary 检查指定 mihomo 路径是否存在；若不存在且允许自动下载，
// 则自动从 MetaCubeX/mihomo 最新 Release 下载并解压到当前程序同目录（包管理器托管或不可写时回退到用户缓存目录）。
func EnsureMihomoBinary(ctx context.Context, configuredPath string, autoDownload bool, proxyAddr string) (string, error) {
	if configuredPath != "" {
		if st, err := os.Stat(configuredPath); err == nil && !st.IsDir() {
			return configuredPath, nil
		}
	}
	if !autoDownload {
		return configuredPath, fmt.Errorf("未找到 mihomo 可执行文件 (%s)，且已禁用自动下载 (--no-auto-download)", configuredPath)
	}

	binName := "mihomo"
	if runtime.GOOS == "windows" {
		binName = "mihomo.exe"
	}

	// 优先检查程序同目录与用户缓存目录是否已有之前下载好的内核
	for _, dir := range []string{executableDir(), defaultMihomoCacheDir()} {
		if dir == "" {
			continue
		}
		existing := filepath.Join(dir, binName)
		if st, err := os.Stat(existing); err == nil && !st.IsDir() {
			return existing, nil
		}
	}

	targetDir, err := resolveMihomoDownloadDir()
	if err != nil {
		return "", err
	}
	dstPath := filepath.Join(targetDir, binName)

	cli, err := newUpdateHTTPClient(proxyAddr, 180*time.Second)
	if err != nil {
		return "", err
	}

	fmt.Fprintf(os.Stderr, "[提示] 未检测到 Clash Verge 或 mihomo 内核，正在自动获取 MetaCubeX/mihomo 最新版本...\n")
	tag, err := resolveLatestMihomoTag(ctx, cli)
	if err != nil {
		return "", fmt.Errorf("%w（若国内无法直连 GitHub，可配置 HTTPS_PROXY 后重试，或手动将 %s 放入 %s）", err, binName, targetDir)
	}

	candidates := mihomoAssetCandidates(runtime.GOOS, runtime.GOARCH, tag)
	var lastErr error
	for _, assetName := range candidates {
		dlURL := fmt.Sprintf("%s/download/%s/%s", mihomoReleasesBase, tag, assetName)
		fmt.Fprintf(os.Stderr, "正在下载 %s ...\n", assetName)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "clash-node-probe/"+AppVersion)
		resp, err := cli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d (%s)", resp.StatusCode, assetName)
			continue
		}

		tmpOut := filepath.Join(targetDir, "."+binName+".download.tmp")
		var written int64
		if strings.HasSuffix(assetName, ".zip") {
			tmpZip := filepath.Join(targetDir, "."+binName+".download.zip")
			zf, zErr := os.OpenFile(tmpZip, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if zErr != nil {
				_ = resp.Body.Close()
				return "", zErr
			}
			writtenZip, copyErr := io.Copy(zf, io.LimitReader(resp.Body, maxMihomoArchiveBytes+1))
			closeErr := zf.Close()
			_ = resp.Body.Close()
			if copyErr != nil || closeErr != nil || writtenZip > maxMihomoArchiveBytes {
				_ = os.Remove(tmpZip)
				if copyErr != nil {
					lastErr = copyErr
				} else if closeErr != nil {
					lastErr = closeErr
				} else {
					lastErr = errors.New("mihomo zip 压缩包超出大小限制")
				}
				continue
			}
			written, err = extractZipExeToFile(tmpZip, tmpOut)
			_ = os.Remove(tmpZip)
		} else {
			written, err = extractGzipToFile(resp.Body, tmpOut)
			_ = resp.Body.Close()
		}

		if err != nil {
			_ = os.Remove(tmpOut)
			lastErr = err
			continue
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(tmpOut, 0o755)
		}
		if err := os.Rename(tmpOut, dstPath); err != nil {
			_ = os.Remove(tmpOut)
			return "", fmt.Errorf("保存 mihomo 到 %s 失败: %w", dstPath, err)
		}
		fmt.Fprintf(os.Stderr, "已自动下载并保存 mihomo %s -> %s (%.2f MB)\n", tag, dstPath, float64(written)/(1024*1024))
		return dstPath, nil
	}

	return "", fmt.Errorf("自动下载 mihomo 失败: %v（可配置 HTTPS_PROXY 重试，或手动将 %s 放入 %s）", lastErr, binName, targetDir)
}
