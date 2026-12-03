package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMihomoClientSelectProxy(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.EscapedPath()
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotName = body.Name
		if gotName == "BAD-NODE" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"proxy not found"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cli, err := NewMihomoClient("", srv.URL, "top-secret")
	if err != nil {
		t.Fatalf("NewMihomoClient failed: %v", err)
	}

	if err := cli.SelectProxy(context.Background(), "🔰 手动选择", "JP-01"); err != nil {
		t.Fatalf("SelectProxy unexpected error: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Errorf("method = %q, want PUT", gotMethod)
	}
	if gotPath != "/proxies/%F0%9F%94%B0%20%E6%89%8B%E5%8A%A8%E9%80%89%E6%8B%A9" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer top-secret" {
		t.Errorf("Authorization = %q, want Bearer top-secret", gotAuth)
	}
	if gotName != "JP-01" {
		t.Errorf("selected name = %q, want JP-01", gotName)
	}

	if err := cli.SelectProxy(context.Background(), "Proxy", "BAD-NODE"); err == nil {
		t.Fatal("expected error for HTTP 400 response, got nil")
	}
}

func TestResolveTargetGroup(t *testing.T) {
	px := &proxiesResponse{
		Proxies: map[string]proxyEntry{
			"GLOBAL": {Type: "Selector", Now: "主力节点", All: []string{"主力节点", "JP-01", "JP-02", "US-01", "SG-01"}},
			"AdBlock": {
				Type: "Selector",
				Now:  "REJECT",
				All:  []string{"REJECT", "DIRECT"},
			},
			"主力节点": {
				Type: "Selector",
				Now:  "JP-01",
				All:  []string{"自动选择", "故障转移", "JP-01", "JP-02", "SG-01"},
			},
			"自动选择": {
				Type: "URLTest",
				Now:  "SG-01",
				All:  []string{"JP-01", "SG-01"},
			},
			"故障转移": {
				Type: "Fallback",
				Now:  "JP-02",
				All:  []string{"JP-02", "US-01"},
			},
			"Proxy": {
				Type: "Selector",
				Now:  "JP-01",
				All:  []string{"JP-01"},
			},
			"JP-01":  {Type: "Vless"},
			"JP-02":  {Type: "Vless"},
			"SG-01":  {Type: "Trojan"},
			"US-01":  {Type: "Shadowsocks"},
			"DIRECT": {Type: "Direct"},
			"REJECT": {Type: "Reject"},
		},
	}

	g, gType, now := resolveTargetGroup(px, "自动选择")
	if g != "自动选择" || gType != "URLTest" || now != "SG-01" {
		t.Fatalf("explicit group got (%q, %q, %q), want (自动选择, URLTest, SG-01)", g, gType, now)
	}

	g, gType, now = resolveTargetGroup(px, "Missing")
	if g != "" || gType != "" || now != "" {
		t.Fatalf("missing group got (%q, %q, %q), want empty", g, gType, now)
	}

	g, gType, now = resolveTargetGroup(px, "")
	if g != "Proxy" || gType != "Selector" || now != "JP-01" {
		t.Fatalf("default priority got (%q, %q, %q), want (Proxy, Selector, JP-01)", g, gType, now)
	}

	// 若未命中常用固定名或名为 Proxy 的组不是 Selector，应排除 GLOBAL 与纯规则组，优先选择真实节点最多的 Selector 组（主力节点）
	px.Proxies["Proxy"] = proxyEntry{Type: "URLTest", Now: "JP-01", All: []string{"JP-01"}}
	g, gType, now = resolveTargetGroup(px, "")
	if g != "主力节点" || gType != "Selector" || now != "JP-01" {
		t.Fatalf("smart selector fallback got (%q, %q, %q), want (主力节点, Selector, JP-01)", g, gType, now)
	}

	groups := extractProxyGroups(px)
	if len(groups) != 5 {
		t.Fatalf("extractProxyGroups len = %d, want 5", len(groups))
	}
	if groups[0].Name != "主力节点" || groups[0].Total != 5 || groups[0].NodeCount != 3 {
		t.Fatalf("groups[0] = %+v, want 主力节点 total=5 nodeCount=3", groups[0])
	}
	if groups[1].Name != "AdBlock" || groups[1].NodeCount != 0 {
		t.Fatalf("groups[1] = %+v, want AdBlock nodeCount=0", groups[1])
	}
	if groups[2].Name != "自动选择" || groups[3].Name != "Proxy" || groups[4].Name != "故障转移" {
		t.Fatalf("unexpected group order: %+v", groups)
	}

	members := groupMemberSet(px, "主力节点")
	if !members["JP-01"] || !members["SG-01"] || members["US-01"] {
		t.Fatalf("unexpected groupMemberSet: %+v", members)
	}
}

func TestNodeResultJitterAndReadiness(t *testing.T) {
	d1, d2, d3 := 100, 145, 110
	n := NewNodeResult("JP-01", "vless")
	n.RoundDelays = []*int{&d1, nil, &d2, &d3}

	jitter, ok := n.Jitter()
	if !ok || jitter != 45 {
		t.Fatalf("Jitter() = (%d, %v), want (45, true)", jitter, ok)
	}

	n.GeminiWeb = "OK(JP)"
	n.GeminiAPI = "OK"
	if !n.IsGeminiReady() || (ProbeServices{Gemini: true, Maven: true}).passed(n) {
		t.Fatalf("unexpected readiness: gemini=%v all=%v", n.IsGeminiReady(), (ProbeServices{Gemini: true, Maven: true}).passed(n))
	}
	n.MavenStatus = "200"
	if !(ProbeServices{Gemini: true, Maven: true}).passed(n) {
		t.Fatal("expected IsAllReady() to be true")
	}
}

func TestSortCandidatesAndRecommendBestNode(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	blockedFast := NewNodeResult("BlockedFast", "vless")
	blockedFast.IPOK = true
	blockedFast.RoundDelays = []*int{intPtr(50), intPtr(55)}
	blockedFast.GeminiWeb = "BLOCKED(CN)"
	blockedFast.GeminiAPI = "BLOCKED"
	blockedFast.MavenStatus = "200"

	highJitter := NewNodeResult("AllReadyJitter", "vless")
	highJitter.IPOK = true
	highJitter.RoundDelays = []*int{intPtr(80), intPtr(160)} // avg 120, jitter 80
	highJitter.GeminiWeb = "OK(JP)"
	highJitter.GeminiAPI = "OK"
	highJitter.MavenStatus = "200"

	lowJitter := NewNodeResult("AllReadyLowJitter", "vless")
	lowJitter.IPOK = true
	lowJitter.RoundDelays = []*int{intPtr(115), intPtr(125)} // avg 120, jitter 10
	lowJitter.GeminiWeb = "OK(JP)"
	lowJitter.GeminiAPI = "OK"
	lowJitter.MavenStatus = "200"

	gemOnly := NewNodeResult("GemOnlyFast", "vless")
	gemOnly.IPOK = true
	gemOnly.RoundDelays = []*int{intPtr(70), intPtr(75)}
	gemOnly.GeminiWeb = "OK(US)"
	gemOnly.GeminiAPI = "OK"
	gemOnly.MavenStatus = "403"

	list := []*NodeResult{blockedFast, highJitter, gemOnly, lowJitter}
	services := ProbeServices{Gemini: true, Maven: true}
	sortCandidates(list, false, services)

	gotOrder := []string{list[0].Name, list[1].Name, list[2].Name, list[3].Name}
	wantOrder := []string{"AllReadyLowJitter", "AllReadyJitter", "BlockedFast", "GemOnlyFast"}
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("sorted order = %v, want %v", gotOrder, wantOrder)
	}

	best := RecommendBestNode(list, services)
	if best == nil || best.Name != "AllReadyLowJitter" {
		t.Fatalf("RecommendBestNode = %v, want AllReadyLowJitter", best)
	}
}

func TestParseGeminiAPIResponse(t *testing.T) {
	cases := []struct {
		name string
		resp httpProbeResp
		want string
	}{
		{"err", httpProbeResp{Err: errors.New("eof")}, "FAIL(ERR)"},
		{"valid-key-err", httpProbeResp{Code: 400, Body: `{"error":{"message":"API key not valid. Please pass a valid API key."}}`}, "OK"},
		{"blocked", httpProbeResp{Code: 400, Body: `{"error":{"message":"User location is not supported for the API use."}}`}, "BLOCKED"},
		{"ok-200", httpProbeResp{Code: 200, Body: `{}`}, "OK"},
		{"fail-502", httpProbeResp{Code: 502, Body: `bad gateway`}, "FAIL(502)"},
	}
	for _, tc := range cases {
		if got := parseGeminiAPIResponse(tc.resp); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestNormalizeDNSServers(t *testing.T) {
	if got := normalizeDNSServers(""); !reflect.DeepEqual(got, []string{"223.5.5.5", "119.29.29.29"}) {
		t.Fatalf("empty got %v", got)
	}
	if got := normalizeDNSServers(" 1.1.1.1 , 8.8.8.8 , "); !reflect.DeepEqual(got, []string{"1.1.1.1", "8.8.8.8"}) {
		t.Fatalf("custom got %v", got)
	}
}

func TestParseServiceSelection(t *testing.T) {
	def, err := parseServiceSelection("")
	if err != nil {
		t.Fatal(err)
	}
	if !def.Gemini || !def.Maven || def.OpenAI || def.Claude {
		t.Fatalf("default services = %+v", def)
	}
	all, err := parseServiceSelection("all")
	if err != nil {
		t.Fatal(err)
	}
	if !all.Gemini || !all.OpenAI || !all.Claude || !all.Maven {
		t.Fatalf("all services = %+v", all)
	}
	none, err := parseServiceSelection("none")
	if err != nil {
		t.Fatal(err)
	}
	if none.Gemini || none.OpenAI || none.Claude || none.Maven {
		t.Fatalf("none services = %+v", none)
	}
	custom, err := parseServiceSelection(" openai , claude ")
	if err != nil {
		t.Fatal(err)
	}
	if custom.Gemini || custom.Maven || !custom.OpenAI || !custom.Claude {
		t.Fatalf("custom services = %+v", custom)
	}
}

func TestParseOpenAIAndClaudeResponse(t *testing.T) {
	if got := parseOpenAIAPIResponse(httpProbeResp{Code: 401, Body: `{"error":{"code":"invalid_api_key"}}`}); got != "OK" {
		t.Errorf("openai 401 = %q, want OK", got)
	}
	if got := parseOpenAIAPIResponse(httpProbeResp{Code: 403, Body: `{"error":{"code":"unsupported_country_region_territory"}}`}); got != "BLOCKED" {
		t.Errorf("openai blocked = %q, want BLOCKED", got)
	}
	if got := parseClaudeResponse(httpProbeResp{Code: 200, Body: `<html>Claude</html>`}); got != "OK" {
		t.Errorf("claude 200 = %q, want OK", got)
	}
	if got := parseClaudeResponse(httpProbeResp{Code: 302, Location: "https://claude.ai/app-unavailable"}); got != "BLOCKED" {
		t.Errorf("claude blocked = %q, want BLOCKED", got)
	}
	if got := parseClaudeResponse(httpProbeResp{Code: 403, Body: "Just a moment"}); got != "CF(403)" {
		t.Errorf("claude 403 = %q, want CF(403)", got)
	}
}

func TestLoadProxyDefinitionsFromFileWithProviders(t *testing.T) {
	dir := t.TempDir()
	provFile := filepath.Join(dir, "provider.yaml")
	if err := os.WriteFile(provFile, []byte("proxies:\n  - name: JP-Prov\n    type: trojan\n    server: jp.example.com\n    port: 443\n    password: p1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mainCfg := filepath.Join(dir, "config.yaml")
	cfgContent := "proxies:\n  - name: US-Direct\n    type: ss\n    server: us.example.com\n    port: 8388\n    cipher: aes-128-gcm\n    password: p2\nproxy-providers:\n  airport:\n    type: file\n    path: ./provider.yaml\n"
	if err := os.WriteFile(mainCfg, []byte(cfgContent), 0o600); err != nil {
		t.Fatal(err)
	}

	defs := make(map[string]map[string]any)
	summary := readSubscription(context.Background(), mainCfg, "", defs, 1)
	if summary.Error != "" {
		t.Fatal(summary.Error)
	}
	if len(defs) != 2 || defs["US-Direct"] == nil || defs["JP-Prov"] == nil {
		t.Fatalf("unexpected merged defs: %#v", defs)
	}
}

func TestExportCompliantProxiesYAML(t *testing.T) {
	dir := t.TempDir()
	outFile := filepath.Join(dir, "clean.yaml")
	defs := map[string]map[string]any{
		"JP-OK": {"name": "JP-OK", "type": "trojan", "server": "jp.example.com", "port": 443, "password": "p1"},
		"CN-NO": {"name": "CN-NO", "type": "ss", "server": "cn.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "p2"},
	}
	n1 := NewNodeResult("JP-OK", "trojan")
	n1.IPOK = true
	n2 := NewNodeResult("CN-NO", "ss")
	n2.IPOK = false

	count, err := exportCompliantProxiesYAML(outFile, []*NodeResult{n1, n2}, defs)
	if err != nil {
		t.Fatalf("exportCompliantProxiesYAML failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "JP-OK") || strings.Contains(text, "CN-NO") {
		t.Fatalf("unexpected exported YAML:\n%s", text)
	}
}

func TestColorizeTableCellPreservesRawWhenDisabled(t *testing.T) {
	if got := colorizeTableCell("PASS", "PASS  ", false); got != "PASS  " {
		t.Fatalf("disabled color = %q, want %q", got, "PASS  ")
	}
	if got := colorizeTableCell("PASS", "PASS  ", true); !strings.Contains(got, "\033[32mPASS  \033[0m") {
		t.Fatalf("enabled color = %q", got)
	}
}
