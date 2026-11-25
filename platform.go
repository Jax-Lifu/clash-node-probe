package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func defaultMihomoCacheDir() string {
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		return filepath.Join(cacheDir, "clash-node-probe")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cache", "clash-node-probe")
	}
	return ""
}

func defaultClashDir() string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "io.github.clash-verge-rev.clash-verge-rev")
		}
		return filepath.Join(home, "AppData", "Roaming", "io.github.clash-verge-rev.clash-verge-rev")
	case "linux":
		p := filepath.Join(home, ".local", "share", "io.github.clash-verge-rev.clash-verge-rev")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return filepath.Join(home, ".config", "clash-verge")
	default: // darwin
		return filepath.Join(home, "Library", "Application Support", "io.github.clash-verge-rev.clash-verge-rev")
	}
}

// defaultMihomoBinPath 按优先级查找 mihomo 内核：
// 1. 当前 CLI 可执行文件同目录（方便无 Clash Verge 环境绿色便携使用）；
// 2. 当前用户缓存目录（当可执行文件位于只读系统目录时自动下载于此）；
// 3. 本机已安装的 Clash Verge 内置内核；
// 4. 系统 PATH 中的 verge-mihomo / mihomo。
func defaultMihomoBinPath() string {
	var candidates []string
	exeDir := executableDir()
	cacheDir := defaultMihomoCacheDir()

	switch runtime.GOOS {
	case "windows":
		if exeDir != "" {
			candidates = append(candidates,
				filepath.Join(exeDir, "mihomo.exe"),
				filepath.Join(exeDir, "verge-mihomo.exe"),
			)
		}
		if cacheDir != "" {
			candidates = append(candidates, filepath.Join(cacheDir, "mihomo.exe"))
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			candidates = append(candidates, filepath.Join(pf, "Clash Verge", "verge-mihomo.exe"))
		}
		if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
			candidates = append(candidates,
				filepath.Join(localApp, "Programs", "Clash Verge", "verge-mihomo.exe"),
				filepath.Join(localApp, "Clash Verge", "verge-mihomo.exe"),
			)
		}
		candidates = append(candidates, `C:\Program Files\Clash Verge\verge-mihomo.exe`)
		for _, bin := range []string{"verge-mihomo.exe", "mihomo.exe"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	case "linux":
		if exeDir != "" {
			candidates = append(candidates,
				filepath.Join(exeDir, "mihomo"),
				filepath.Join(exeDir, "verge-mihomo"),
			)
		}
		if cacheDir != "" {
			candidates = append(candidates, filepath.Join(cacheDir, "mihomo"))
		}
		candidates = append(candidates, "/usr/bin/verge-mihomo", "/usr/local/bin/verge-mihomo")
		for _, bin := range []string{"verge-mihomo", "mihomo"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	default: // darwin
		if exeDir != "" {
			candidates = append(candidates,
				filepath.Join(exeDir, "mihomo"),
				filepath.Join(exeDir, "verge-mihomo"),
			)
		}
		if cacheDir != "" {
			candidates = append(candidates, filepath.Join(cacheDir, "mihomo"))
		}
		candidates = append(candidates, "/Applications/Clash Verge.app/Contents/MacOS/verge-mihomo")
		for _, bin := range []string{"verge-mihomo", "mihomo"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "mihomo"
}

func defaultSocketPath() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return filepath.Join("/var/run/clash-verge-service/users", strconv.Itoa(os.Getuid()), "verge-mihomo.sock")
}
