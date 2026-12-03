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
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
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

type ProbeServices struct {
	Gemini    bool
	OpenAI    bool
	Claude    bool
	Maven     bool
	CustomURL string
}

func parseServiceSelection(raw string) (ProbeServices, error) {
	selection := strings.ToLower(strings.TrimSpace(raw))
	switch selection {
	case "":
		return ProbeServices{Gemini: true, Maven: true}, nil
	case "all":
		return ProbeServices{Gemini: true, OpenAI: true, Claude: true, Maven: true}, nil
	case "none":
		return ProbeServices{}, nil
	}
	var s ProbeServices
	for _, token := range strings.Split(selection, ",") {
		switch strings.TrimSpace(token) {
		case "gemini":
			s.Gemini = true
		case "openai":
			s.OpenAI = true
		case "claude":
			s.Claude = true
		case "maven":
			s.Maven = true
		default:
			return ProbeServices{}, errors.New("--services 请填写 gemini、openai、claude、maven，或单独指定 all / none")
		}
	}
	return s, nil
}

func (s ProbeServices) passed(n *NodeResult) bool {
	return (!s.Gemini || n.IsGeminiReady()) &&
		(!s.OpenAI || n.OpenAIStatus == "OK") &&
		(!s.Claude || n.ClaudeStatus == "OK") &&
		(!s.Maven || n.MavenStatus == "200")
}

type NodeResult struct {
	Name               string
	ProxyType          string
	InitialDelay       *int
	RoundDelays        []*int
	EgressLoc          string
	EgressIP           string
	EgressObservations []EgressObservation
	GoogleCheck        string
	MmdbLoc            string
	GoogleLoc          string
	IPOK               bool
	IPCheck            string
	GeminiWeb          string
	GeminiAPI          string
	OpenAIStatus       string
	ClaudeStatus       string
	MavenStatus        string
	CustomStatus       string
	SpeedMBps          *float64
}

func NewNodeResult(name, ptype string) *NodeResult {
	return &NodeResult{
		Name:         name,
		ProxyType:    ptype,
		EgressLoc:    "-",
		EgressIP:     "-",
		MmdbLoc:      "-",
		GoogleLoc:    "-",
		IPOK:         false,
		IPCheck:      "-",
		GeminiWeb:    "-",
		GeminiAPI:    "-",
		OpenAIStatus: "-",
		ClaudeStatus: "-",
		MavenStatus:  "-",
		CustomStatus: "-",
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

// Jitter 返回多轮成功测速延迟的极差（max - min，毫秒）。
func (n *NodeResult) Jitter() (int, bool) {
	vals := n.SuccessDelays()
	if len(vals) == 0 {
		if len(n.RoundDelays) == 0 && n.InitialDelay != nil {
			return 0, true
		}
		return 0, false
	}
	minVal, maxVal := vals[0], vals[0]
	for _, v := range vals[1:] {
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
	}
	return maxVal - minVal, true
}

func (n *NodeResult) IsGeminiReady() bool {
	return strings.HasPrefix(n.GeminiWeb, "OK(") && n.GeminiAPI == "OK"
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

type proxyEntry struct {
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

type proxiesResponse struct {
	Proxies map[string]proxyEntry `json:"proxies"`
}

type ProxyGroupInfo struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Now       string `json:"now"`
	NodeCount int    `json:"node_count"`
	Total     int    `json:"total"`
}

func isProxyGroupType(t string) bool {
	switch t {
	case "Selector", "URLTest", "Fallback", "LoadBalance":
		return true
	default:
		return false
	}
}

func groupTypeOrder(t string) int {
	switch t {
	case "Selector":
		return 0
	case "URLTest":
		return 1
	case "Fallback":
		return 2
	case "LoadBalance":
		return 3
	default:
		return 4
	}
}

func extractProxyGroups(pxData *proxiesResponse) []ProxyGroupInfo {
	if pxData == nil {
		return []ProxyGroupInfo{}
	}
	groups := make([]ProxyGroupInfo, 0)
	for name, info := range pxData.Proxies {
		if name == "GLOBAL" || !isProxyGroupType(info.Type) {
			continue
		}
		nodeCount := 0
		for _, member := range info.All {
			if m, ok := pxData.Proxies[member]; ok && !skipProxyTypes[m.Type] {
				nodeCount++
			}
		}
		groups = append(groups, ProxyGroupInfo{
			Name:      name,
			Type:      info.Type,
			Now:       info.Now,
			NodeCount: nodeCount,
			Total:     len(info.All),
		})
	}
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if oa, ob := groupTypeOrder(a.Type), groupTypeOrder(b.Type); oa != ob {
			return oa < ob
		}
		if a.NodeCount != b.NodeCount {
			return a.NodeCount > b.NodeCount
		}
		if a.Total != b.Total {
			return a.Total > b.Total
		}
		return a.Name < b.Name
	})
	return groups
}

func groupMemberSet(pxData *proxiesResponse, groupName string) map[string]bool {
	if pxData == nil || groupName == "" {
		return nil
	}
	g, ok := pxData.Proxies[groupName]
	if !ok || len(g.All) == 0 {
		return nil
	}
	set := make(map[string]bool, len(g.All))
	for _, m := range g.All {
		set[m] = true
	}
	return set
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32*1024*1024)).Decode(&out); err != nil {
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
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	var payload struct {
		Delay *int `json:"delay"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil {
		return nil
	}
	if payload.Delay != nil && *payload.Delay > 0 {
		v := *payload.Delay
		return &v
	}
	return nil
}

// resolveTargetGroup 解析当前用于展示和 --auto-switch 切换的目标代理组、类型及当前选中节点。
func resolveTargetGroup(pxData *proxiesResponse, explicitGroup string) (string, string, string) {
	if pxData == nil {
		return "", "", ""
	}
	if explicitGroup != "" {
		if g, ok := pxData.Proxies[explicitGroup]; ok {
			return explicitGroup, g.Type, g.Now
		}
		return "", "", ""
	}
	for _, groupName := range []string{"🔰 手动选择", "Proxy", "PROXY", "节点选择"} {
		if g, ok := pxData.Proxies[groupName]; ok && g.Type == "Selector" && g.Now != "" {
			return groupName, g.Type, g.Now
		}
	}
	for _, g := range extractProxyGroups(pxData) {
		if g.Type == "Selector" && g.Now != "" {
			return g.Name, g.Type, g.Now
		}
	}
	if g, ok := pxData.Proxies["GLOBAL"]; ok && g.Type == "Selector" && g.Now != "" {
		return "GLOBAL", g.Type, g.Now
	}
	return "", "", ""
}

// SelectProxy 调用 mihomo 控制接口切换指定 Selector 代理组的当前节点。
func (c *MihomoClient) SelectProxy(ctx context.Context, groupName, nodeName string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	bodyBytes, err := json.Marshal(map[string]string{"name": nodeName})
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/proxies/%s", c.baseURL, url.PathEscape(groupName))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPut, u, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("切换代理失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
}

// 探测可能持续数十秒，提交切换前再次确认组内成员和用户当前选择。
func (c *MihomoClient) selectIfCurrent(ctx context.Context, group, observedCurrent, winner string) (bool, error) {
	data, err := c.FetchProxies(ctx)
	if err != nil {
		return false, err
	}
	g := data.Proxies[group]
	if g.Type != "Selector" || g.Now != observedCurrent || !containsStr(g.All, winner) {
		return false, nil
	}
	if err := c.SelectProxy(ctx, group, winner); err != nil {
		return false, err
	}
	return true, nil
}

// exportCompliantProxiesYAML 将通过出口合规校验的节点按当前顺序导出为精简 Clash YAML。
func exportCompliantProxiesYAML(dstPath string, candidates []*NodeResult, proxyDefs map[string]map[string]any) (int, error) {
	proxies := make([]map[string]any, 0, len(candidates))
	for _, c := range candidates {
		if !c.IPOK {
			continue
		}
		if def, ok := proxyDefs[c.Name]; ok {
			proxies = append(proxies, def)
		}
	}
	if len(proxies) == 0 {
		return 0, errors.New("没有通过出口合规校验的节点可导出")
	}
	data, err := yaml.Marshal(map[string]any{"proxies": proxies})
	if err != nil {
		return 0, err
	}
	// 巡检可能重复导出，读者应只看到完整文件。临时文件由 CreateTemp 以 0600 创建。
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "."+filepath.Base(dstPath)+"-*.tmp")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp.Name(), dstPath); err != nil {
		return 0, err
	}
	return len(proxies), nil
}

func normalizeDNSServers(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"223.5.5.5", "119.29.29.29"}
	}
	return out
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
	dnsServers []string,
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
	if len(dnsServers) == 0 {
		dnsServers = normalizeDNSServers("")
	}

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
			"nameserver": dnsServers,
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
		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			lastResp = httpProbeResp{Err: readErr}
			if ctx.Err() != nil {
				return lastResp
			}
			continue
		}
		return httpProbeResp{
			Code:     resp.StatusCode,
			Location: strings.TrimSpace(resp.Header.Get("Location")),
			Body:     string(bodyBytes),
		}
	}
	return lastResp
}

func collectFallbackGeoIP(ctx context.Context, cli *http.Client, timeout time.Duration, evidence *egressEvidence, mmdb *MmdbReader) {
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
		evidence.record(ipVal, ccVal, mmdb)
		if !evidence.needsFallback() {
			return
		}
	}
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
	services ProbeServices,
) {
	cli := newNodeProxyClient(port, httpTimeout, false)
	cliFollow := newNodeProxyClient(port, httpTimeout, true)
	if tr, ok := cli.Transport.(*http.Transport); ok {
		defer tr.CloseIdleConnections()
	}
	if tr, ok := cliFollow.Transport.(*http.Transport); ok {
		defer tr.CloseIdleConnections()
	}

	probeNodeWithClients(ctx, node, cli, cliFollow, httpTimeout, mmdb, allowHKMOTW, services)
}

func probeNodeWithClients(ctx context.Context, node *NodeResult, cli, cliFollow *http.Client,
	httpTimeout time.Duration, mmdb *MmdbReader, allowHKMOTW bool, services ProbeServices) {
	// 第一步：并发执行 AWS CheckIP、Cloudflare Trace 与Google 地区探测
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
		gemWebResp = fetchViaProxy(ctx, cliFollow, "https://gemini.google.com", httpTimeout, browserUA, 2*1024*1024)
	}()
	wg.Wait()

	var evidence egressEvidence
	var cfCountry string
	if awsResp.Err == nil && awsResp.Code == http.StatusOK {
		evidence.record(awsResp.Body, "", mmdb)
	}
	if cfResp.Err == nil && cfResp.Code == http.StatusOK {
		ip := cfIPRe.FindStringSubmatch(cfResp.Body)
		loc := cfLocRe.FindStringSubmatch(cfResp.Body)
		var addr string
		if len(ip) > 1 {
			addr = ip[1]
		}
		if len(loc) > 1 {
			cfCountry = NormalizeCountryCode(loc[1])
		}
		evidence.record(addr, cfCountry, mmdb)
	}
	if len(evidence.invalid) == 0 && (evidence.needsFallback() || !IsISORegionCode(cfCountry)) {
		collectFallbackGeoIP(ctx, cli, httpTimeout, &evidence, mmdb)
	}
	googleLoc, gemWebStatus := parseGeminiPage(gemWebResp)
	switch {
	case errors.Is(gemWebResp.Err, context.DeadlineExceeded):
		node.GoogleCheck = "TIMEOUT"
	case googleLoc == "":
		node.GoogleCheck = "UNAVAILABLE"
	default:
		node.GoogleCheck = "OBSERVED"
	}
	verdict := EvaluateEgressCompliance(evidence, googleLoc, allowHKMOTW)
	node.EgressObservations = evidence.exits
	node.EgressLoc = verdict.DisplayLoc
	node.EgressIP = verdict.DisplayIP
	node.MmdbLoc = verdict.MmdbLoc
	node.GoogleLoc = verdict.GoogleLoc
	node.IPOK = verdict.OK
	node.IPCheck = verdict.CheckLabel
	if services.Gemini {
		node.GeminiWeb = gemWebStatus
	}

	// 若未通过非中国/非港澳台公网 IP（含 Google 视角送中/送港）校验，短路跳过后续业务服务探测
	if !verdict.OK {
		if services.Gemini {
			node.GeminiAPI = "SKIP"
		}
		if services.OpenAI {
			node.OpenAIStatus = "SKIP"
		}
		if services.Claude {
			node.ClaudeStatus = "SKIP"
		}
		if services.Maven {
			node.MavenStatus = "SKIP"
		}
		if services.CustomURL != "" {
			node.CustomStatus = "SKIP"
		}
		return
	}

	// 第二步：按启用项并发实测 Gemini API / OpenAI / Claude / Maven / 自定义 URL
	var gemAPIResp, openAIResp, claudeResp, mavenResp, customResp httpProbeResp
	var svcWG sync.WaitGroup
	if services.Gemini {
		svcWG.Add(1)
		go func() {
			defer svcWG.Done()
			gemAPIResp = fetchViaProxy(ctx, cli, "https://generativelanguage.googleapis.com/v1beta/models?key=test", httpTimeout, "curl/8.7.1", 64*1024)
		}()
	}
	if services.OpenAI {
		svcWG.Add(1)
		go func() {
			defer svcWG.Done()
			openAIResp = fetchViaProxy(ctx, cli, "https://api.openai.com/v1/models", httpTimeout, "curl/8.7.1", 64*1024)
		}()
	}
	if services.Claude {
		svcWG.Add(1)
		go func() {
			defer svcWG.Done()
			claudeResp = fetchViaProxy(ctx, cli, "https://claude.ai/login", httpTimeout, browserUA, 256*1024)
		}()
	}
	if services.Maven {
		svcWG.Add(1)
		go func() {
			defer svcWG.Done()
			mavenResp = fetchViaProxy(ctx, cli, "https://repo1.maven.org/maven2/org/jetbrains/kotlin/kotlin-gradle-plugin/maven-metadata.xml", httpTimeout, "curl/8.7.1", 64*1024)
		}()
	}
	if services.CustomURL != "" {
		svcWG.Add(1)
		go func() {
			defer svcWG.Done()
			customResp = fetchViaProxy(ctx, cliFollow, services.CustomURL, httpTimeout, "curl/8.7.1", 64*1024)
		}()
	}
	svcWG.Wait()

	if services.Gemini {
		node.GeminiAPI = parseGeminiAPIResponse(gemAPIResp)
	}
	if services.OpenAI {
		node.OpenAIStatus = parseOpenAIAPIResponse(openAIResp)
	}
	if services.Claude {
		node.ClaudeStatus = parseClaudeResponse(claudeResp)
	}
	if services.Maven {
		if mavenResp.Err != nil {
			node.MavenStatus = "ERR"
		} else {
			node.MavenStatus = fmt.Sprintf("%d", mavenResp.Code)
		}
	}
	if services.CustomURL != "" {
		if customResp.Err != nil {
			node.CustomStatus = "ERR"
		} else {
			node.CustomStatus = fmt.Sprintf("%d", customResp.Code)
		}
	}
}

func parseOpenAIAPIResponse(resp httpProbeResp) string {
	if resp.Err != nil {
		return "FAIL(ERR)"
	}
	lower := strings.ToLower(resp.Body)
	if strings.Contains(lower, "unsupported_country_region_territory") || strings.Contains(lower, "not supported") {
		return "BLOCKED"
	}
	if resp.Code == 401 || resp.Code == 200 {
		return "OK"
	}
	if resp.Code == 403 {
		return "BLOCKED(403)"
	}
	return fmt.Sprintf("FAIL(%d)", resp.Code)
}

func parseClaudeResponse(resp httpProbeResp) string {
	if resp.Err != nil {
		return "FAIL(ERR)"
	}
	combined := strings.ToLower(resp.Location + " " + resp.Body)
	if strings.Contains(combined, "app-unavailable") ||
		strings.Contains(combined, "unavailable-in-your-region") ||
		strings.Contains(combined, "claude is not available") {
		return "BLOCKED"
	}
	if resp.Code == 403 {
		return "CF(403)"
	}
	if resp.Code == 200 || resp.Code == 302 || resp.Code == 307 {
		return "OK"
	}
	return fmt.Sprintf("FAIL(%d)", resp.Code)
}

func probeNodeSpeedMBps(ctx context.Context, port int, timeout time.Duration) *float64 {
	cli := newNodeProxyClient(port, timeout, true)
	if tr, ok := cli.Transport.(*http.Transport); ok {
		defer tr.CloseIdleConnections()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=5000000", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "curl/8.7.1")

	start := time.Now()
	resp, err := cli.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	nBytes, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 5*1024*1024))
	elapsed := time.Since(start).Seconds()
	if nBytes < 64*1024 || elapsed <= 0 {
		return nil
	}
	mbps := math.Round((float64(nBytes)/elapsed/(1024*1024))*100) / 100
	return &mbps
}

func parseGeminiAPIResponse(resp httpProbeResp) string {
	if resp.Err != nil {
		return "FAIL(ERR)"
	}
	var apiErr struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &apiErr); err == nil && apiErr.Error.Message != "" {
		msg := apiErr.Error.Message
		if strings.Contains(msg, "API key not valid") {
			return "OK"
		}
		if strings.Contains(strings.ToLower(msg), "location is not supported") {
			return "BLOCKED"
		}
		return fmt.Sprintf("%d:%s", resp.Code, truncateRunes(msg, 32))
	}
	if resp.Code == 200 {
		return "OK"
	}
	return fmt.Sprintf("FAIL(%d)", resp.Code)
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
	dnsServers []string,
	services ProbeServices,
	speedTest bool,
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

	if len(dnsServers) == 0 {
		dnsServers = normalizeDNSServers("")
	}
	probeCfg := map[string]any{
		"mode":      "direct",
		"log-level": "silent",
		"ipv6":      false,
		"dns": map[string]any{
			"enable":     true,
			"ipv6":       false,
			"nameserver": dnsServers,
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

	portsReady := true
	if len(ports) == 1 {
		portsReady = waitForPort(ctx, ports[0], 6*time.Second)
	} else {
		var firstOK, lastOK bool
		var portWG sync.WaitGroup
		portWG.Add(2)
		go func() {
			defer portWG.Done()
			firstOK = waitForPort(ctx, ports[0], 6*time.Second)
		}()
		go func() {
			defer portWG.Done()
			lastOK = waitForPort(ctx, ports[len(ports)-1], 6*time.Second)
		}()
		portWG.Wait()
		portsReady = firstOK && lastOK
	}
	if !portsReady {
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

	portMap := make(map[string]int, len(targets))
	for i, n := range targets {
		portMap[n.Name] = ports[i]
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
			probeNodeHTTPServices(ctx, node, port, httpTimeout, mmdb, allowHKMOTW, services)
		}(n, ports[i])
	}
	wg.Wait()

	if speedTest && ctx.Err() == nil {
		var compliant []*NodeResult
		for _, n := range targets {
			if n.IPOK {
				compliant = append(compliant, n)
			}
		}
		sortCandidates(compliant, false, services)
		topCount := 3
		if len(compliant) < topCount {
			topCount = len(compliant)
		}
		if topCount > 0 {
			fmt.Fprintf(os.Stderr, "正在对前 %d 个合规节点执行 5MB 下载带宽测速...\n", topCount)
			for _, n := range compliant[:topCount] {
				if ctx.Err() != nil {
					break
				}
				n.SpeedMBps = probeNodeSpeedMBps(ctx, portMap[n.Name], 15*time.Second)
			}
		}
	}
}
