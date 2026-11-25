package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// limitedBuffer 是并发安全、带容量上限的内存缓冲区，用于捕获子进程 stderr 摘要。
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func newLimitedBuffer(maxBytes int) *limitedBuffer {
	return &limitedBuffer{max: maxBytes}
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	remain := l.max - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			l.buf.Write(p[:remain])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(l.buf.String())
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var skipProxyTypes = map[string]bool{
	"Selector":    true,
	"URLTest":     true,
	"Fallback":    true,
	"LoadBalance": true,
	"Direct":      true,
	"Reject":      true,
	"RejectDrop":  true,
	"Compatible":  true,
	"Pass":        true,
	"PassRule":    true,
}

var (
	cfIPRe          = regexp.MustCompile(`(?m)^ip=(\S+)`)
	cfLocRe         = regexp.MustCompile(`(?m)^loc=(\S+)`)
	geminiCountryRe = regexp.MustCompile(`,2,1,200,"([A-Z]{3})"`)
)

type NodeResult struct {
	Name         string
	ProxyType    string
	InitialDelay *int
	RoundDelays  []*int
	EgressLoc    string
	EgressIP     string
	MmdbLoc      string
	GoogleLoc    string
	IPOK         bool
	IPCheck      string
	GeminiWeb    string
	GeminiAPI    string
	MavenStatus  string
}

func NewNodeResult(name, ptype string) *NodeResult {
	return &NodeResult{
		Name:        name,
		ProxyType:   ptype,
		EgressLoc:   "-",
		EgressIP:    "-",
		MmdbLoc:     "-",
		GoogleLoc:   "-",
		IPOK:        false,
		IPCheck:     "-",
		GeminiWeb:   "-",
		GeminiAPI:   "-",
		MavenStatus: "-",
	}
}

func (n *NodeResult) SuccessDelays() []int {
	out := make([]int, 0, len(n.RoundDelays))
	for _, d := range n.RoundDelays {
		if d != nil {
			out = append(out, *d)
		}
	}
	return out
}

func (n *NodeResult) AvgDelay() (float64, bool) {
	vals := n.SuccessDelays()
	if len(vals) == 0 {
		if len(n.RoundDelays) == 0 && n.InitialDelay != nil {
			return float64(*n.InitialDelay), true
		}
		return 0, false
	}
	sum := 0
	for _, v := range vals {
		sum += v
	}
	return float64(sum) / float64(len(vals)), true
}

func (n *NodeResult) SuccessRate() float64 {
	if len(n.RoundDelays) == 0 {
		if n.InitialDelay != nil {
			return 1.0
		}
		return 0
	}
	return float64(len(n.SuccessDelays())) / float64(len(n.RoundDelays))
}

// MihomoClient 封装对 mihomo 控制接口（Unix Socket 或 HTTP + 可选 Secret）的复用访问。
type MihomoClient struct {
	baseURL string
	secret  string
	httpCli *http.Client
}

func NewMihomoClient(socketPath string, controller string, secret string) (*MihomoClient, error) {
	if controller != "" {
		base := strings.TrimRight(controller, "/")
		if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			base = "http://" + base
		}
		return &MihomoClient{
			baseURL: base,
			secret:  secret,
			httpCli: &http.Client{
				Transport: &http.Transport{
					MaxIdleConns:        64,
					MaxIdleConnsPerHost: 64,
					IdleConnTimeout:     30 * time.Second,
				},
			},
		}, nil
	}

	if socketPath == "" {
		return nil, errors.New("no unix socket or controller configured")
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     30 * time.Second,
	}
	return &MihomoClient{
		baseURL: "http://localhost",
		secret:  secret,
		httpCli: &http.Client{Transport: tr},
	}, nil
}

func (c *MihomoClient) newRequest(ctx context.Context, method, fullURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, fullURL, nil)
	if err != nil {
		return nil, err
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	return req, nil
}

type proxiesResponse struct {
	Proxies map[string]struct {
		Type string `json:"type"`
		Now  string `json:"now"`
	} `json:"proxies"`
}

func (c *MihomoClient) FetchProxies(ctx context.Context) (*proxiesResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := c.newRequest(reqCtx, http.MethodGet, c.baseURL+"/proxies")
	if err != nil {
		return nil, err
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out proxiesResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *MihomoClient) ProbeDelayOnce(ctx context.Context, nodeName string, timeoutMs int, delayURL string) *int {
	reqTimeout := time.Duration(timeoutMs)*time.Millisecond + 2*time.Second
	reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
	defer cancel()

	u := fmt.Sprintf(
		"%s/proxies/%s/delay?timeout=%d&url=%s",
		c.baseURL,
		url.PathEscape(nodeName),
		timeoutMs,
		url.QueryEscape(delayURL),
	)
	req, err := c.newRequest(reqCtx, http.MethodGet, u)
	if err != nil {
		return nil
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	var payload struct {
		Delay *int `json:"delay"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}
	if payload.Delay != nil && *payload.Delay > 0 {
		v := *payload.Delay
		return &v
	}
	return nil
}

func loadProxyDefinitionsFromBytes(raw []byte) (map[string]map[string]any, error) {
	var cfg struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	defs := make(map[string]map[string]any, len(cfg.Proxies))
	for _, p := range cfg.Proxies {
		if name, ok := p["name"].(string); ok && name != "" {
			defs[name] = p
		}
	}
	return defs, nil
}

func fetchSubscriptionYAML(ctx context.Context, subURL string, timeout time.Duration) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, subURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "clash-verge/v2.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("订阅下载失败: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
}

func randomControllerSecret() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("probe-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// StartStandaloneController 启动临时隔离的 mihomo 内核（仅监听本地随机空闲端口），
// 用于 Windows 无 Unix Socket、无运行中 Clash Verge、或 --sub/--standalone 模式下的第一阶段延迟测速。
func StartStandaloneController(
	ctx context.Context,
	mihomoBin string,
	proxyDefs map[string]map[string]any,
) (*MihomoClient, func(), error) {
	if _, err := os.Stat(mihomoBin); err != nil {
		return nil, nil, fmt.Errorf("未找到 mihomo 可执行文件 (%s): %w", mihomoBin, err)
	}
	ports, err := allocateFreePorts(1)
	if err != nil {
		return nil, nil, fmt.Errorf("申请控制端口失败: %w", err)
	}
	ctrlPort := ports[0]
	ctrlSecret := randomControllerSecret()

	proxies := make([]map[string]any, 0, len(proxyDefs))
	for _, def := range proxyDefs {
		proxies = append(proxies, def)
	}
	cfg := map[string]any{
		"mode":                "direct",
		"log-level":           "silent",
		"ipv6":                false,
		"external-controller": fmt.Sprintf("127.0.0.1:%d", ctrlPort),
		"secret":              ctrlSecret,
		"dns": map[string]any{
			"enable":     true,
			"ipv6":       false,
			"nameserver": []string{"223.5.5.5", "119.29.29.29"},
		},
		"proxies": proxies,
	}

	scratchDir, err := os.MkdirTemp("", "clash_node_probe_ctrl_*")
	if err != nil {
		return nil, nil, err
	}
	cfgBytes, err := yaml.Marshal(cfg)
	if err != nil {
		_ = os.RemoveAll(scratchDir)
		return nil, nil, err
	}
	cfgFile := filepath.Join(scratchDir, "config.yaml")
	if err := os.WriteFile(cfgFile, cfgBytes, 0o600); err != nil {
		_ = os.RemoveAll(scratchDir)
		return nil, nil, err
	}

	stderrBuf := newLimitedBuffer(4096)
	cmd := exec.Command(mihomoBin, "-d", scratchDir, "-f", cfgFile)
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(scratchDir)
		return nil, nil, fmt.Errorf("启动独立 mihomo 进程失败: %w", err)
	}

	cleanup := func() {
		terminateProcess(cmd)
		_ = os.RemoveAll(scratchDir)
	}

	if !waitForPort(ctx, ctrlPort, 8*time.Second) {
		cleanup()
		if detail := stderrBuf.String(); detail != "" {
			return nil, nil, fmt.Errorf("独立 mihomo 控制端口启动超时 (%s)", truncateRunes(detail, 200))
		}
		return nil, nil, errors.New("独立 mihomo 控制端口启动超时")
	}

	cli, err := NewMihomoClient("", fmt.Sprintf("http://127.0.0.1:%d", ctrlPort), ctrlSecret)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return cli, cleanup, nil
}

func allocateFreePorts(count int) ([]int, error) {
	listeners := make([]net.Listener, 0, count)
	ports := make([]int, 0, count)
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	for i := 0; i < count; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	return ports, nil
}

func waitForPort(ctx context.Context, port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(80 * time.Millisecond):
		}
	}
	return false
}

func newNodeProxyClient(port int, timeout time.Duration, followRedirects bool) *http.Client {
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   6,
		IdleConnTimeout:       15 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	cli := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
	if !followRedirects {
		cli.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return cli
}

type httpProbeResp struct {
	Code     int
	Location string
	Body     string
	Err      error
}

func fetchViaProxy(
	ctx context.Context,
	cli *http.Client,
	targetURL string,
	timeout time.Duration,
	ua string,
	maxBytes int64,
) httpProbeResp {
	if ua == "" {
		ua = "curl/8.7.1"
	}
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	var lastResp httpProbeResp
	for attempt := 0; attempt < 2; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			cancel()
			return httpProbeResp{Err: err}
		}
		req.Header.Set("User-Agent", ua)
		resp, err := cli.Do(req)
		if err != nil {
			cancel()
			lastResp = httpProbeResp{Err: err}
			if ctx.Err() != nil {
				return lastResp
			}
			// 对瞬时连接复位/EOF 重试一次，减少误报未知IP
			continue
		}
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		cancel()
		return httpProbeResp{
			Code:     resp.StatusCode,
			Location: strings.TrimSpace(resp.Header.Get("Location")),
			Body:     string(bodyBytes),
		}
	}
	return lastResp
}

func fetchFallbackGeoIP(ctx context.Context, cli *http.Client, timeout time.Duration) (string, string) {
	type endpoint struct {
		url   string
		ipKey string
		ccKey string
	}
	endpoints := []endpoint{
		{"https://api.ip.sb/geoip", "ip", "country_code"},
		{"https://ipinfo.io/json", "ip", "country"},
	}
	for _, ep := range endpoints {
		r := fetchViaProxy(ctx, cli, ep.url, timeout, "curl/8.7.1", 64*1024)
		if r.Err != nil || r.Code != 200 || strings.TrimSpace(r.Body) == "" {
			continue
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(r.Body), &data); err != nil {
			continue
		}
		ipVal, _ := data[ep.ipKey].(string)
		ccVal, _ := data[ep.ccKey].(string)
		ipVal = strings.TrimSpace(ipVal)
		ccVal = strings.ToUpper(strings.TrimSpace(ccVal))
		if ipVal != "" || ccVal != "" {
			return ipVal, ccVal
		}
	}
	return "", ""
}

var geminiBlockedRegions = map[string]bool{
	"CN": true,
	"HK": true,
	"MO": true,
	"RU": true,
	"BY": true,
	"IR": true,
	"KP": true,
	"SY": true,
	"CU": true,
}

// parseGeminiPage 按 Clash Verge 同款原理从 Gemini 主页 HTML 提取 Google 视角的 3 位国家码并判定是否支持。
func parseGeminiPage(resp httpProbeResp) (googleLocISO2 string, webStatus string) {
	if resp.Err != nil {
		return "", "FAIL(ERR)"
	}
	if resp.Code == 429 || strings.Contains(resp.Location, "/sorry/") || strings.Contains(resp.Body, "/sorry/index") {
		return "", "CAPTCHA(429)"
	}
	if resp.Code != 200 {
		return "", fmt.Sprintf("FAIL(%d)", resp.Code)
	}
	if m := geminiCountryRe.FindStringSubmatch(resp.Body); len(m) > 1 {
		googleLocISO2 = NormalizeCountryCode(m[1])
	}
	if googleLocISO2 != "" && geminiBlockedRegions[googleLocISO2] {
		return googleLocISO2, fmt.Sprintf("BLOCKED(%s)", googleLocISO2)
	}
	lowerBody := strings.ToLower(resp.Body)
	if strings.Contains(lowerBody, "not available in your country") || strings.Contains(lowerBody, "gemini isn't available") {
		if googleLocISO2 != "" {
			return googleLocISO2, fmt.Sprintf("BLOCKED(%s)", googleLocISO2)
		}
		return "", "BLOCKED"
	}
	if strings.Contains(resp.Body, "BardChatUi") || strings.Contains(resp.Body, "45631613") {
		if googleLocISO2 != "" {
			return googleLocISO2, fmt.Sprintf("OK(%s)", googleLocISO2)
		}
		return "", "OK(200)"
	}
	if googleLocISO2 != "" {
		return googleLocISO2, fmt.Sprintf("200(%s)", googleLocISO2)
	}
	return "", "200(?)"
}

func probeNodeHTTPServices(
	ctx context.Context,
	node *NodeResult,
	port int,
	httpTimeout time.Duration,
	mmdb *MmdbReader,
	allowHKMOTW bool,
) {
	cli := newNodeProxyClient(port, httpTimeout, false)
	cliFollow := newNodeProxyClient(port, httpTimeout, true)
	if tr, ok := cli.Transport.(*http.Transport); ok {
		defer tr.CloseIdleConnections()
	}
	if tr, ok := cliFollow.Transport.(*http.Transport); ok {
		defer tr.CloseIdleConnections()
	}

	// 第一步：并发执行 AWS CheckIP、Cloudflare Trace 与 Google Gemini 真实地区/解锁探测
	var awsResp, cfResp, gemWebResp httpProbeResp
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		awsResp = fetchViaProxy(ctx, cli, "https://checkip.amazonaws.com", httpTimeout, "curl/8.7.1", 4096)
	}()
	go func() {
		defer wg.Done()
		cfResp = fetchViaProxy(ctx, cli, "https://www.cloudflare.com/cdn-cgi/trace", httpTimeout, "curl/8.7.1", 16*1024)
	}()
	go func() {
		defer wg.Done()
		// 与 Clash Verge 解锁测试一致：携带浏览器 UA 跟随重定向抓取完整主页（读取上限 2MB），提取 ,2,1,200,"XXX" 与 45631613
		gemWebResp = fetchViaProxy(ctx, cliFollow, "https://gemini.google.com", httpTimeout, browserUA, 2*1024*1024)
	}()
	wg.Wait()

	var observedIPs []string
	var invalidReasons []string
	var onlineCodes []string

	recordIP := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return ""
		}
		if idx := strings.IndexAny(raw, "\r\n"); idx >= 0 {
			raw = strings.TrimSpace(raw[:idx])
		}
		if raw == "" {
			return ""
		}
		norm, errReason := ValidatePublicIP(raw)
		if norm != "" {
			if !containsStr(observedIPs, norm) {
				observedIPs = append(observedIPs, norm)
			}
			return norm
		} else if errReason != "" && errReason != "格式无效" {
			invalidReasons = append(invalidReasons, errReason)
		}
		return ""
	}

	if awsResp.Err == nil && awsResp.Code == 200 {
		recordIP(awsResp.Body)
	}

	cfLoc := ""
	if cfResp.Err == nil && cfResp.Code == 200 {
		if m := cfIPRe.FindStringSubmatch(cfResp.Body); len(m) > 1 {
			recordIP(m[1])
		}
		if m := cfLocRe.FindStringSubmatch(cfResp.Body); len(m) > 1 {
			cfLoc = NormalizeCountryCode(m[1])
			if IsISORegionCode(cfLoc) {
				onlineCodes = append(onlineCodes, cfLoc)
			}
		}
	}

	googleLoc, gemWebStatus := parseGeminiPage(gemWebResp)

	var mmdbCodes []string
	needOnlineFallback := len(observedIPs) == 0 || !IsISORegionCode(cfLoc)
	if mmdb != nil {
		for _, ipStr := range observedIPs {
			cc := mmdb.CountryCode(ipStr)
			if cc != "" {
				mmdbCodes = append(mmdbCodes, cc)
				if !IsISORegionCode(NormalizeCountryCode(cc)) && cc != "PRIVATE" && !IsISORegionCode(cfLoc) {
					needOnlineFallback = true
				}
			} else {
				needOnlineFallback = true
			}
		}
	} else if len(observedIPs) > 1 || !IsISORegionCode(cfLoc) {
		needOnlineFallback = true
	}

	if needOnlineFallback && len(invalidReasons) == 0 {
		fbIP, fbCC := fetchFallbackGeoIP(ctx, cli, httpTimeout)
		if fbIP != "" {
			normIP := recordIP(fbIP)
			if mmdb != nil && normIP != "" {
				if cc := mmdb.CountryCode(normIP); cc != "" && !containsStr(mmdbCodes, cc) {
					mmdbCodes = append(mmdbCodes, cc)
				}
			}
		}
		if fbCC != "" {
			normFB := NormalizeCountryCode(fbCC)
			if normFB != "" && !containsStr(onlineCodes, normFB) {
				onlineCodes = append(onlineCodes, normFB)
			}
		}
	}

	verdict := EvaluateEgressCompliance(observedIPs, invalidReasons, onlineCodes, mmdbCodes, googleLoc, allowHKMOTW)
	node.EgressLoc = verdict.DisplayLoc
	node.EgressIP = verdict.DisplayIP
	node.MmdbLoc = verdict.MmdbLoc
	node.GoogleLoc = verdict.GoogleLoc
	node.IPOK = verdict.OK
	node.IPCheck = verdict.CheckLabel
	node.GeminiWeb = gemWebStatus

	// 若未通过非中国/非港澳台公网 IP（含 Google 视角送中/送港）校验，短路跳过后续 API 与 Maven 探测
	if !verdict.OK {
		node.GeminiAPI = "SKIP"
		node.MavenStatus = "SKIP"
		return
	}

	// 第二步：并发实测 Gemini API 与 Maven Central
	var gemAPIResp, mavenResp httpProbeResp
	var svcWG sync.WaitGroup
	svcWG.Add(2)
	go func() {
		defer svcWG.Done()
		gemAPIResp = fetchViaProxy(ctx, cli, "https://generativelanguage.googleapis.com/v1beta/models?key=test", httpTimeout, "curl/8.7.1", 64*1024)
	}()
	go func() {
		defer svcWG.Done()
		mavenResp = fetchViaProxy(ctx, cli, "https://repo1.maven.org/maven2/org/jetbrains/kotlin/kotlin-gradle-plugin/maven-metadata.xml", httpTimeout, "curl/8.7.1", 64*1024)
	}()
	svcWG.Wait()

	// 解析 Gemini API
	if gemAPIResp.Err != nil {
		node.GeminiAPI = "FAIL(ERR)"
	} else {
		node.GeminiAPI = fmt.Sprintf("FAIL(%d)", gemAPIResp.Code)
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(gemAPIResp.Body), &apiErr); err == nil && apiErr.Error.Message != "" {
			msg := apiErr.Error.Message
			if strings.Contains(msg, "API key not valid") {
				node.GeminiAPI = "OK"
			} else if strings.Contains(strings.ToLower(msg), "location is not supported") {
				node.GeminiAPI = "BLOCKED"
			} else {
				node.GeminiAPI = fmt.Sprintf("%d:%s", gemAPIResp.Code, truncateRunes(msg, 32))
			}
		} else if gemAPIResp.Code == 200 {
			node.GeminiAPI = "OK"
		}
	}

	// 解析 Maven Central
	if mavenResp.Err != nil {
		node.MavenStatus = "ERR"
	} else {
		node.MavenStatus = fmt.Sprintf("%d", mavenResp.Code)
	}
}

func RunIsolatedHTTPProbes(
	ctx context.Context,
	candidates []*NodeResult,
	proxyDefs map[string]map[string]any,
	mmdbPath string,
	mihomoBin string,
	httpTimeout time.Duration,
	workers int,
	allowHKMOTW bool,
) {
	if len(proxyDefs) == 0 {
		fmt.Fprintln(os.Stderr, "[提示] 未加载到节点定义，无法验证真实出口 IP。")
		for _, n := range candidates {
			n.IPCheck = "UNVERIFIED"
		}
		return
	}

	var targets []*NodeResult
	for _, n := range candidates {
		if _, ok := proxyDefs[n.Name]; ok {
			targets = append(targets, n)
		} else {
			n.IPCheck = "UNVERIFIED"
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "[提示] 未找到匹配的节点定义，无法验证真实出口 IP。")
		return
	}
	if _, err := os.Stat(mihomoBin); err != nil {
		fmt.Fprintf(os.Stderr, "[提示] 未找到 mihomo 可执行文件 %s，无法验证真实出口 IP。\n", mihomoBin)
		for _, n := range targets {
			n.IPCheck = "UNVERIFIED"
		}
		return
	}

	mmdb, _ := LoadMmdbReader(mmdbPath)

	ports, err := allocateFreePorts(len(targets))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[警告] 申请本地空闲端口失败: %v\n", err)
		for _, n := range targets {
			n.IPCheck = "UNVERIFIED"
		}
		return
	}

	listeners := make([]map[string]any, 0, len(targets))
	proxies := make([]map[string]any, 0, len(targets))
	for i, n := range targets {
		listeners = append(listeners, map[string]any{
			"name":   fmt.Sprintf("probe-%d", i),
			"type":   "http",
			"port":   ports[i],
			"listen": "127.0.0.1",
			"proxy":  n.Name,
		})
		proxies = append(proxies, proxyDefs[n.Name])
	}

	probeCfg := map[string]any{
		"mode":      "direct",
		"log-level": "silent",
		"ipv6":      false,
		"dns": map[string]any{
			"enable":     true,
			"ipv6":       false,
			"nameserver": []string{"223.5.5.5", "119.29.29.29"},
		},
		"listeners": listeners,
		"proxies":   proxies,
	}

	markUnverified := func() {
		for _, n := range targets {
			n.IPCheck = "UNVERIFIED"
		}
	}

	scratchDir, err := os.MkdirTemp("", "clash_node_probe_*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "[警告] 创建临时目录失败: %v\n", err)
		markUnverified()
		return
	}
	defer os.RemoveAll(scratchDir)

	cfgBytes, err := yaml.Marshal(probeCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[警告] 生成临时配置失败: %v\n", err)
		markUnverified()
		return
	}
	cfgFile := filepath.Join(scratchDir, "config.yaml")
	if err := os.WriteFile(cfgFile, cfgBytes, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "[警告] 写入临时配置失败: %v\n", err)
		markUnverified()
		return
	}

	stderrBuf := newLimitedBuffer(4096)
	cmd := exec.Command(mihomoBin, "-d", scratchDir, "-f", cfgFile)
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "[警告] 启动临时 mihomo 进程失败: %v\n", err)
		markUnverified()
		return
	}
	defer terminateProcess(cmd)

	if !waitForPort(ctx, ports[0], 6*time.Second) || !waitForPort(ctx, ports[len(ports)-1], 3*time.Second) {
		if !errors.Is(ctx.Err(), context.Canceled) {
			if detail := stderrBuf.String(); detail != "" {
				fmt.Fprintf(os.Stderr, "[警告] 临时 mihomo 端口启动超时 (%s)，无法完成真实出口 IP 校验。\n", truncateRunes(detail, 200))
			} else {
				fmt.Fprintln(os.Stderr, "[警告] 临时 mihomo 端口启动超时，无法完成真实出口 IP 校验。")
			}
		}
		markUnverified()
		return
	}

	concurrency := workers
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > len(targets) {
		concurrency = len(targets)
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
probeLoop:
	for i, n := range targets {
		select {
		case <-ctx.Done():
			break probeLoop
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(node *NodeResult, port int) {
			defer wg.Done()
			defer func() { <-sem }()
			probeNodeHTTPServices(ctx, node, port, httpTimeout, mmdb, allowHKMOTW)
		}(n, ports[i])
	}
	wg.Wait()
}
