package main

import "testing"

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

func TestIsSameVersion(t *testing.T) {
	if !isSameVersion("v1.2.3", "1.2.3") {
		t.Error("expected v1.2.3 == 1.2.3")
	}
	if !isSameVersion("1.2.3", "v1.2.3") {
		t.Error("expected 1.2.3 == v1.2.3")
	}
	if isSameVersion("dev", "v1.0.0") {
		t.Error("expected dev != v1.0.0")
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
