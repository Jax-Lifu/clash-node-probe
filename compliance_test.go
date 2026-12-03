package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsHKMOTWNodeName(t *testing.T) {
	mustMatch := []string{
		"香港 A01 联通优化",
		"澳门 01",
		"澳門 BGP",
		"台湾 A01 电信优化",
		"台灣 Hinet 01",
		"台北 专线",
		"高雄 02",
		"🇭🇰 节点01",
		"🇲🇴 01",
		"🇹🇼 01",
		"HK-01",
		"HK01",
		"[HKG] 02",
		"MO_01",
		"MAC-01",
		"TW-01",
		"TW01",
		"[TWN] 01",
		"TPE-02",
		"Hong Kong 01",
		"Macau 01",
		"Macao 02",
		"Taiwan 01",
		"Taipei 01",
		"深港专线 01",
	}
	for _, s := range mustMatch {
		if !IsHKMOTWNodeName(s) {
			t.Errorf("expected HK/MO/TW match for %q", s)
		}
	}

	mustNotMatch := []string{
		"日本 A01 中国优化",
		"美国 CN2 GIA",
		"新加坡 Mobile 01",
		"Tomorin Network",
		"Twitch 解锁节点",
		"Between 01",
		"MacOS 测试",
		"Tokyo Promo 01",
		"德国 A01 IEPL专线",
	}
	for _, s := range mustNotMatch {
		if IsHKMOTWNodeName(s) {
			t.Errorf("unexpected HK/MO/TW match for %q", s)
		}
	}
}

func TestValidatePublicIP(t *testing.T) {
	invalid := []string{
		"", "?", "not-an-ip", "127.0.0.1", "10.0.0.1",
		"172.16.5.4", "192.168.1.1", "198.18.0.10", "100.64.0.1", "::1", "fe80::1",
	}
	for _, raw := range invalid {
		if ip, _ := ValidatePublicIP(raw); ip != "" {
			t.Errorf("expected %q to be rejected, got %q", raw, ip)
		}
	}

	valid := map[string]string{
		"8.8.8.8":          "8.8.8.8",
		"::ffff:8.8.4.4":   "8.8.4.4",
		"2606:4700:4700::": "2606:4700:4700::",
	}
	for raw, want := range valid {
		got, reason := ValidatePublicIP(raw)
		if got != want {
			t.Errorf("ValidatePublicIP(%q) = (%q, %q), want %q", raw, got, reason, want)
		}
	}
}

func TestEvaluateEgressCompliance(t *testing.T) {
	// 1. Direct CN IP rejected
	v := EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "223.5.5.5", Online: []string{"CN"}, MMDB: "CN"}}}, "", false)
	if v.OK || v.CheckLabel != "FAIL(中国IP)" {
		t.Fatalf("expected FAIL(中国IP), got %+v", v)
	}

	// 2. Split egress (Cloudflare=JP via WARP, AWS=CN) rejected
	v = EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "223.5.5.5", MMDB: "CN"}, {IP: "104.28.1.1", Online: []string{"JP"}, MMDB: "CLOUDFLARE"}}}, "JP", false)
	if v.OK || v.CheckLabel != "FAIL(分流含中国IP)" {
		t.Fatalf("expected FAIL(分流含中国IP), got %+v", v)
	}

	// 3. Google "送港" (Cloudflare=JP, MMDB=US, Google=HKG) rejected!
	v = EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "104.251.237.14", Online: []string{"JP"}, MMDB: "US"}}}, "HKG", false)
	if v.OK || v.CheckLabel != "FAIL(Google判定:HK)" || v.GoogleLoc != "HK" {
		t.Fatalf("expected FAIL(Google判定:HK), got %+v", v)
	}

	// 4. Google "送中" (Cloudflare=JP, MMDB=JP, Google=CHN) rejected even with allowHKMOTW=true!
	v = EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "1.2.3.4", Online: []string{"JP"}, MMDB: "JP"}}}, "CHN", true)
	if v.OK || v.CheckLabel != "FAIL(Google送中:CN)" {
		t.Fatalf("expected FAIL(Google送中:CN), got %+v", v)
	}

	// 5. Disguised node exiting in TW rejected by default, allowed with allowHKMOTW=true
	vTW := EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "211.75.210.76", Online: []string{"TW"}, MMDB: "TW"}}}, "TWN", false)
	if vTW.OK || vTW.CheckLabel != "FAIL(港澳台IP:TW)" {
		t.Fatalf("expected FAIL(港澳台IP:TW), got %+v", vTW)
	}
	vAllow := EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "211.75.210.76", Online: []string{"TW"}, MMDB: "TW"}}}, "TWN", true)
	if !vAllow.OK || vAllow.CheckLabel != "PASS" {
		t.Fatalf("expected PASS when allowHKMOTW=true, got %+v", vAllow)
	}

	// 6. Clean JP node (CF=JP, MMDB=US, Google=JPN) passes!
	v = EvaluateEgressCompliance(egressEvidence{exits: []EgressObservation{{IP: "104.251.229.186", Online: []string{"JP"}, MMDB: "US"}}}, "JPN", false)
	if !v.OK || v.CheckLabel != "PASS" || v.DisplayLoc != "JP" || v.GoogleLoc != "JP" {
		t.Fatalf("expected PASS JP/JP, got %+v", v)
	}
}

func TestParseGeminiPage(t *testing.T) {
	loc, status := parseGeminiPage(httpProbeResp{Code: 200, Body: `...,2,1,200,"HKG",null...BardChatUi`})
	if loc != "HK" || status != "BLOCKED(HK)" {
		t.Fatalf("expected HK/BLOCKED(HK), got %q/%q", loc, status)
	}
	loc, status = parseGeminiPage(httpProbeResp{Code: 200, Body: `...,2,1,200,"JPN",null...BardChatUi`})
	if loc != "JP" || status != "OK(JP)" {
		t.Fatalf("expected JP/OK(JP), got %q/%q", loc, status)
	}
}

func TestLocalMmdbReaderIfPresent(t *testing.T) {
	p := filepath.Join(defaultClashDir(), "Country.mmdb")
	if _, err := os.Stat(p); err != nil {
		t.Skip("Country.mmdb not present on this machine")
	}
	r, err := LoadMmdbReader(p)
	if err != nil {
		t.Fatalf("LoadMmdbReader failed: %v", err)
	}
	if got := r.CountryCode("223.5.5.5"); got != "CN" {
		t.Errorf("expected 223.5.5.5 -> CN, got %q", got)
	}
	if got := r.CountryCode("103.147.200.14"); got != "HK" {
		t.Errorf("expected 103.147.200.14 -> HK, got %q", got)
	}
	if got := r.CountryCode("211.75.210.76"); got != "TW" {
		t.Errorf("expected 211.75.210.76 -> TW, got %q", got)
	}
}
