package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// 与 CLI 相同的 HTTP 探测和解析路径，全部响应由内存中的 Transport 提供。
func TestProbeEgressByIPAndGoogleRegion(t *testing.T) {
	for _, tc := range []struct {
		name, aws, cf, cfLoc, fallback, google string
		timeout, pass                          bool
		label, googleCheck                     string
	}{
		{"split_unknown", "8.8.8.8", "1.1.1.1", "JP", "1.1.1.1", "JPN", false, false, "UNVERIFIED", "OBSERVED"},
		{"split_resolved", "8.8.8.8", "1.1.1.1", "JP", "8.8.8.8", "JPN", false, true, "PASS", "OBSERVED"},
		{"restricted_google_without_gemini", "8.8.8.8", "8.8.8.8", "JP", "", "HKG", false, false, "FAIL(Google判定:HK)", "OBSERVED"},
		{"only_google_times_out", "8.8.8.8", "8.8.8.8", "JP", "", "", true, true, "PASS", "TIMEOUT"},
		{"unbound_region_cannot_locate_ip", "8.8.8.8", "", "JP", "", "JPN", false, false, "UNVERIFIED", "OBSERVED"},
		{"known_restricted_overrides_unknown", "8.8.8.8", "", "CN", "", "", true, false, "FAIL(", "TIMEOUT"},
		{"unknown_region_code", "8.8.8.8", "8.8.8.8", "ZZ", "", "JPN", false, false, "UNVERIFIED", "OBSERVED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var googleCalls, openAICalls atomic.Int32
			cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				status, body := 200, ""
				switch r.URL.Host {
				case "checkip.amazonaws.com":
					body = tc.aws + "\n"
				case "www.cloudflare.com":
					body = "ip=" + tc.cf + "\nloc=" + tc.cfLoc + "\n"
				case "gemini.google.com":
					googleCalls.Add(1)
					if tc.timeout {
						return nil, context.DeadlineExceeded
					}
					body = fmt.Sprintf(`,2,1,200,"%s",null BardChatUi`, tc.google)
				case "api.ip.sb", "ipinfo.io":
					body = fmt.Sprintf(`{"ip":%q,"country":"JP","country_code":"JP"}`, tc.fallback)
				case "api.openai.com":
					openAICalls.Add(1)
					status = 401
				default:
					t.Errorf("unexpected request to %s", r.URL.Host)
					status = 500
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			node := NewNodeResult("jp", "vless")
			probeNodeWithClients(context.Background(), node, cli, cli, time.Second, nil, false, ProbeServices{OpenAI: true})
			if node.IPOK != tc.pass || !strings.HasPrefix(node.IPCheck, tc.label) || node.GoogleCheck != tc.googleCheck {
				t.Fatalf("got pass=%v check=%s Google=%s observations=%+v", node.IPOK, node.IPCheck, node.GoogleCheck, node.EgressObservations)
			}
			if googleCalls.Load() == 0 || (openAICalls.Load() > 0) != tc.pass || node.GeminiWeb != "-" {
				t.Fatalf("Google calls=%d, OpenAI calls=%d, Gemini web=%s", googleCalls.Load(), openAICalls.Load(), node.GeminiWeb)
			}
		})
	}
}

func TestRequiredServicesForRecommendation(t *testing.T) {
	fast, usable := NewNodeResult("fast", "vless"), NewNodeResult("usable", "vless")
	low, high := 20, 70
	fast.RoundDelays, usable.RoundDelays = []*int{&low, &low}, []*int{&high, &high}
	for _, n := range []*NodeResult{fast, usable} {
		n.IPOK = true
		n.GeminiWeb = "OK(JP)"
		n.GeminiAPI = "OK"
		n.MavenStatus = "200"
	}
	fast.OpenAIStatus, usable.OpenAIStatus = "BLOCKED", "OK"
	for _, tc := range []struct {
		selection string
		want      *NodeResult
	}{
		{"openai", usable}, {"openai,maven", usable}, {"all", nil}, {"none", fast}, {"", fast},
	} {
		services, err := parseServiceSelection(tc.selection)
		if err != nil {
			t.Fatal(err)
		}
		nodes := []*NodeResult{fast, usable}
		sortCandidates(nodes, false, services)
		if best := RecommendBestNode(nodes, services); best != tc.want || (best != nil && best != nodes[0]) {
			t.Errorf("%q: recommended=%v order=%v", tc.selection, best, nodes)
		}
	}
	usable.MavenStatus = "403"
	services := ProbeServices{OpenAI: true, Maven: true}
	if RecommendBestNode([]*NodeResult{fast, usable}, services) != nil {
		t.Fatal("fallback to a node with a failed required service")
	}
	if _, err := parseServiceSelection("openai,cluade"); err == nil {
		t.Fatal("invalid service silently accepted")
	}
}

func TestWatchConsecutiveWins(t *testing.T) {
	s := watchSwitchState{required: 2}
	if s.observe("G", "A", "B", false) == "" || s.observe("G", "A", "C", false) == "" {
		t.Fatal("oscillating winners should be held")
	}
	if s.observe("G", "A", "C", false) != "" {
		t.Fatal("second consecutive win should switch")
	}
	if s.observe("Other", "A", "C", false) == "" || s.observe("Other", "manual", "C", false) == "" {
		t.Fatal("group/current change must reset streak")
	}
	s.reset()
	if s.observe("G", "A", "C", false) == "" {
		t.Fatal("a missed round must reset the streak")
	}
	if s.observe("G", "A", "B", true) != "" {
		t.Fatal("unavailable current node should switch immediately")
	}
	s = watchSwitchState{required: 1}
	if s.observe("G", "A", "B", false) != "" {
		t.Fatal("threshold 1 should switch immediately")
	}
}

func captureOutput(t *testing.T, f func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = old; file.Close() }()
	f()
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestReportPrivacy(t *testing.T) {
	n := NewNodeResult("ready", "test")
	delay := 42
	n.InitialDelay = &delay
	n.IPOK, n.IPCheck, n.EgressIP, n.EgressLoc = true, "PASS", "8.8.8.8", "JP"
	n.EgressObservations = []EgressObservation{{IP: n.EgressIP, Online: []string{"JP"}}}
	bad := NewNodeResult("bad", "test")
	bad.IPCheck = "FAIL(FakeIP(198.18.0.1))"
	for _, show := range []bool{false, true} {
		p := ReportParams{Results: []*NodeResult{n, bad}, ShowIP: show}
		for _, printJSON := range []bool{false, true} {
			out := captureOutput(t, func() {
				if printJSON {
					if err := PrintJSON(p); err != nil {
						t.Fatal(err)
					}
				} else {
					PrintReport(p)
				}
			})
			if strings.Contains(out, n.EgressIP) != show || strings.Contains(out, "198.18.0.1") != show || !strings.Contains(out, "FakeIP") {
				t.Fatalf("privacy mismatch (show=%v json=%v): %s", show, printJSON, out)
			}
		}
	}
}

func TestCLIScopesTopNBeforeTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/proxies":
			fmt.Fprint(w, `{"proxies":{"Proxy":{"type":"Selector","now":"inside","all":["inside"]},"Empty":{"type":"Selector","all":[]},"inside":{"type":"Vless"},"outside":{"type":"Vless"}}}`)
		case "/proxies/inside/delay":
			fmt.Fprint(w, `{"delay":70}`)
		case "/proxies/outside/delay":
			fmt.Fprint(w, `{"delay":20}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	opts := probeOptions{Controller: srv.URL, ConfigPath: filepath.Join(t.TempDir(), "none"), AutoSwitch: true, SkipHTTP: true, Workers: 1, TopN: 1, TimeoutMs: 1000, NoAutoDownload: true, JSONOut: true}
	for _, tc := range []struct {
		group       string
		filter      *regexp.Regexp
		exit, count int
	}{
		{"", nil, 0, 1}, {"Empty", nil, 0, 0}, {"Proxy", regexp.MustCompile("^missing$"), 0, 0}, {"missing", nil, 2, 0}, {"outside", nil, 2, 0},
	} {
		opts.GroupName, opts.FilterRe = tc.group, tc.filter
		out := captureOutput(t, func() {
			if code := runProbeOnce(context.Background(), opts); code != tc.exit {
				t.Fatalf("group %q: code %d", tc.group, code)
			}
		})
		if tc.exit != 0 {
			continue
		}
		var report struct{ Results []struct{ Name string } }
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		if len(report.Results) != tc.count || (tc.count == 1 && report.Results[0].Name != "inside") {
			t.Fatalf("wrong group selection: %s", out)
		}
	}
}

func TestSwitchRechecksLiveGroupAndMembership(t *testing.T) {
	for _, tc := range []struct {
		current string
		members []string
		want    bool
	}{
		{"A", []string{"A", "B"}, true},
		{"manual", []string{"A", "B", "manual"}, false},
		{"A", []string{"A"}, false},
	} {
		var puts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == "GET" && r.URL.Path == "/proxies":
				json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{"G": map[string]any{"type": "Selector", "all": tc.members, "now": tc.current}}})
			case r.Method == "PUT" && r.URL.Path == "/proxies/G":
				puts.Add(1)
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		cli, err := NewMihomoClient("", srv.URL, "")
		if err != nil {
			t.Fatal(err)
		}
		switched, err := cli.selectIfCurrent(context.Background(), "G", "A", "B")
		srv.Close()
		if err != nil || switched != tc.want || (puts.Load() > 0) != tc.want {
			t.Errorf("current=%s members=%v switched=%t err=%v writes=%d", tc.current, tc.members, switched, err, puts.Load())
		}
	}
}

func TestUnverifiedGroupKeepsSelection(t *testing.T) {
	var puts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PUT":
			puts.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/proxies":
			fmt.Fprint(w, `{"proxies":{"Proxy":{"type":"Selector","now":"A","all":["A","B"]},"A":{"type":"Vless"},"B":{"type":"Vless"}}}`)
		default:
			fmt.Fprint(w, `{"delay":20}`)
		}
	}))
	defer srv.Close()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opts := probeOptions{Controller: srv.URL, ConfigPath: filepath.Join(t.TempDir(), "missing"), MihomoBin: bin, AutoSwitch: true, Workers: 1, TopN: 1, TimeoutMs: 1000, NoAutoDownload: true, JSONOut: true, Watch: &watchSwitchState{required: 2, winner: "B", wins: 1}}
	out := captureOutput(t, func() {
		if code := runProbeOnce(context.Background(), opts); code != 0 {
			t.Fatal(code)
		}
	})
	var result struct {
		Recommended string `json:"recommended_node"`
		Note        string `json:"switch_note"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if puts.Load() != 0 || result.Recommended != "" || result.Note == "" || opts.Watch.wins != 0 {
		t.Fatalf("puts=%d result=%+v streak=%d", puts.Load(), result, opts.Watch.wins)
	}
}
