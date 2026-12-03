package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpectedReleaseAssetName(t *testing.T) {
	cases := []struct {
		goos, goarch, want string
	}{
		{"darwin", "arm64", "clash-node-probe-darwin-arm64"},
		{"darwin", "amd64", "clash-node-probe-darwin-amd64"},
		{"linux", "amd64", "clash-node-probe-linux-amd64"},
		{"linux", "arm64", "clash-node-probe-linux-arm64"},
		{"windows", "amd64", "clash-node-probe-windows-amd64.exe"},
		{"windows", "arm64", "clash-node-probe-windows-arm64.exe"},
	}
	for _, tc := range cases {
		if got := expectedReleaseAssetName(tc.goos, tc.goarch); got != tc.want {
			t.Errorf("expectedReleaseAssetName(%s,%s)=%q want %q", tc.goos, tc.goarch, got, tc.want)
		}
	}
}

func TestCompareReleaseVersions(t *testing.T) {
	for _, tc := range []struct {
		current, release string
		order            int
	}{
		{"v1.2.3", "1.2.3", 0}, {"v1.10.0", "v1.2.0", 1}, {"v1.0.3", "v1.1.0", -1},
		{"v1.2.0-rc.10", "v1.2.0-rc.2", 1}, {"v1.2.0-rc.1", "v1.2.0", -1}, {"v1.0.0+b", "1.0.0+a", 0},
	} {
		if got, ok := compareReleaseVersions(tc.current, tc.release); !ok || got != tc.order {
			t.Errorf("%s vs %s = %d, %v", tc.current, tc.release, got, ok)
		}
	}
	if _, ok := compareReleaseVersions("dev", "v1.0.0"); ok {
		t.Error("invalid version accepted")
	}
}

func TestParseSHA256Sums(t *testing.T) {
	sample := `
aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  clash-node-probe-linux-amd64
bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb *clash-node-probe-windows-amd64.exe
`
	if got := parseSHA256Sums(sample, "clash-node-probe-linux-amd64"); got != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("unexpected linux sum: %q", got)
	}
	if got := parseSHA256Sums(sample, "clash-node-probe-windows-amd64.exe"); got != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("unexpected windows sum: %q", got)
	}
	if got := parseSHA256Sums(sample, "missing"); got != "" {
		t.Fatalf("expected empty sum, got %q", got)
	}
}

func TestMihomoAssetCandidates(t *testing.T) {
	win64 := mihomoAssetCandidates("windows", "amd64", "v1.19.34")
	if len(win64) == 0 || win64[0] != "mihomo-windows-amd64-compatible-v1.19.34.zip" {
		t.Fatalf("unexpected windows/amd64 candidates: %v", win64)
	}
	winArm := mihomoAssetCandidates("windows", "arm64", "v1.19.34")
	if len(winArm) != 1 || winArm[0] != "mihomo-windows-arm64-v1.19.34.zip" {
		t.Fatalf("unexpected windows/arm64 candidates: %v", winArm)
	}
	macArm := mihomoAssetCandidates("darwin", "arm64", "v1.19.34")
	if len(macArm) != 1 || macArm[0] != "mihomo-darwin-arm64-v1.19.34.gz" {
		t.Fatalf("unexpected darwin/arm64 candidates: %v", macArm)
	}
	lin64 := mihomoAssetCandidates("linux", "amd64", "v1.19.34")
	if len(lin64) == 0 || lin64[0] != "mihomo-linux-amd64-compatible-v1.19.34.gz" {
		t.Fatalf("unexpected linux/amd64 candidates: %v", lin64)
	}
}

func TestExtractReleaseTagFromLocation(t *testing.T) {
	cases := []struct {
		loc  string
		want string
	}{
		{"https://github.com/Jax-Lifu/clash-node-probe/releases/tag/v1.0.2", "v1.0.2"},
		{"https://github.com/Jax-Lifu/clash-node-probe/releases/tag/v1.0.2?foo=bar#top", "v1.0.2"},
		{"/Jax-Lifu/clash-node-probe/releases/tag/v1.0.2", "v1.0.2"},
		{"https://github.com/Jax-Lifu/clash-node-probe/releases", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := extractReleaseTagFromLocation(tc.loc); got != tc.want {
			t.Errorf("extractReleaseTagFromLocation(%q)=%q want %q", tc.loc, got, tc.want)
		}
	}
}

func TestDetectPackageManager(t *testing.T) {
	cases := []struct {
		path, goos, wantPM string
	}{
		{"/opt/homebrew/Cellar/clash-node-probe/1.0.3/bin/clash-node-probe", "darwin", "Homebrew"},
		{"/home/linuxbrew/.linuxbrew/Cellar/clash-node-probe/1.0.3/bin/clash-node-probe", "linux", "Homebrew"},
		{`C:\Users\demo\scoop\apps\clash-node-probe\1.0.3\clash-node-probe.exe`, "windows", "Scoop"},
		{`C:\ProgramData\chocolatey\lib\clash-node-probe\tools\clash-node-probe.exe`, "windows", "Chocolatey"},
		{`C:\Users\demo\AppData\Local\Microsoft\WinGet\Packages\Jax-Lifu.clash-node-probe_Microsoft.Winget.Source_8wekyb3d8bbwe\clash-node-probe.exe`, "windows", "WinGet"},
		{"/usr/bin/clash-node-probe", "linux", "系统包管理器"},
		{"/usr/local/bin/clash-node-probe", "darwin", ""},
	}
	for _, tc := range cases {
		gotPM, _ := detectPackageManager(tc.path, tc.goos)
		if gotPM != tc.wantPM {
			t.Errorf("detectPackageManager(%q, %q) = %q, want %q", tc.path, tc.goos, gotPM, tc.wantPM)
		}
		wantManaged := tc.wantPM != ""
		if gotManaged := isPackageManagerManagedExe(tc.path, tc.goos); gotManaged != wantManaged {
			t.Errorf("isPackageManagerManagedExe(%q, %q) = %v, want %v", tc.path, tc.goos, gotManaged, wantManaged)
		}
	}
}

func TestReleaseRequiresNamedChecksumBeforeReplacement(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	const asset = "clash-node-probe-linux-amd64"
	const payload = "synthetic update"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	rel := ghRelease{TagName: "v1.2.3", Assets: []ghAsset{{Name: asset, BrowserDownloadURL: "https://example.invalid/binary"}}}
	if _, _, err := rel.updateAssets(asset); err == nil {
		t.Fatal("release without a checksum asset was accepted")
	}
	for _, tc := range []struct {
		name, manifest string
		pass           bool
	}{
		{"valid", digest + "  " + asset + "\n", true},
		{"different_asset", digest + "  " + asset + ".deb\n", false},
		{"invalid_digest", "not-a-sha  " + asset + "\n", false},
		{"mismatch", strings.Repeat("0", 64) + "  " + asset + "\n", false},
		{"nested_name", digest + "  other/" + asset + "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/sums":
					fmt.Fprint(w, tc.manifest)
				case "/binary":
					fmt.Fprint(w, payload)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			rel := ghRelease{Assets: []ghAsset{{Name: asset, BrowserDownloadURL: srv.URL + "/binary"}, {Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/sums"}}}
			target, sums, err := rel.updateAssets(asset)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			exe := filepath.Join(dir, "test-binary")
			if err := os.WriteFile(exe, []byte("original"), 0700); err != nil {
				t.Fatal(err)
			}
			_, err = installVerifiedRelease(context.Background(), srv.Client(), target, sums, exe)
			if (err == nil) != tc.pass {
				t.Fatalf("install error=%v", err)
			}
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			want := "original"
			if tc.pass {
				want = payload
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != want || len(files) != 1 {
				t.Fatalf("binary=%q files=%v", data, files)
			}
		})
	}
}
