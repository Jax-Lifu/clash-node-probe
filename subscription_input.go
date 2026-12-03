package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type subscriptionIssue struct {
	Provider int    `json:"provider,omitempty"`
	Line     int    `json:"line,omitempty"`
	Action   string `json:"action"`
	Reason   string `json:"reason"`
}

type subscriptionSummary struct {
	Source   int                 `json:"source"`
	Accepted int                 `json:"accepted"`
	Skipped  int                 `json:"skipped"`
	Renamed  int                 `json:"renamed"`
	Issues   []subscriptionIssue `json:"issues,omitempty"`
	Error    string              `json:"error,omitempty"`
}

type subscriptionReader struct {
	defs    map[string]map[string]any
	summary subscriptionSummary
}

func (r *subscriptionReader) skip(provider, line int, reason string) {
	r.summary.Skipped++
	r.summary.Issues = append(r.summary.Issues, subscriptionIssue{provider, line, "skipped", reason})
}

func (r *subscriptionReader) add(def map[string]any, provider, line int) {
	name, _ := def["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		r.skip(provider, line, "节点缺少名称")
		return
	}
	unique := deduplicateName(r.defs, name)
	if unique != name {
		r.summary.Renamed++
		r.summary.Issues = append(r.summary.Issues, subscriptionIssue{provider, line, "renamed", "同名节点已追加序号"})
	}
	def["name"] = unique
	r.defs[unique] = def
	r.summary.Accepted++
}

func (r *subscriptionReader) parse(raw []byte, dir string, provider int) {
	source := strings.TrimPrefix(string(raw), "\uFEFF")
	// Base64 订阅的行号相对于解码后的原文，YAML、URI 都使用同一套登记逻辑。
	if !strings.Contains(source, ":") {
		if decoded, ok := decodeBase64Flexible(source); ok && utf8.ValidString(decoded) {
			source = strings.TrimPrefix(decoded, "\uFEFF")
		}
	}
	var cfg struct {
		Proxies   yaml.Node `yaml:"proxies"`
		Providers yaml.Node `yaml:"proxy-providers"`
	}
	if err := yaml.Unmarshal([]byte(source), &cfg); err == nil && (cfg.Proxies.Kind != 0 || cfg.Providers.Kind != 0) {
		proxies := &cfg.Proxies
		if proxies.Kind == yaml.AliasNode {
			proxies = proxies.Alias
		}
		if proxies.Kind == yaml.SequenceNode {
			for _, entry := range proxies.Content {
				var def map[string]any
				if err := entry.Decode(&def); err != nil || def == nil {
					r.skip(provider, entry.Line, "节点定义不是有效的 YAML 映射")
					continue
				}
				kind, _ := def["type"].(string)
				if strings.TrimSpace(kind) == "" {
					r.skip(provider, entry.Line, "节点缺少协议类型")
					continue
				}
				if port, ok := def["port"]; ok {
					n, err := parsePortInt(port)
					if err != nil || n < 1 || n > 65535 {
						r.skip(provider, entry.Line, "节点端口无效")
						continue
					}
				}
				r.add(def, provider, entry.Line)
			}
		} else if proxies.Kind != 0 {
			r.skip(provider, proxies.Line, "proxies 应为节点列表")
		}
		if cfg.Providers.Kind != 0 {
			if dir != "" {
				r.readProviders(&cfg.Providers, dir)
			} else {
				r.skip(provider, cfg.Providers.Line, "此来源的 provider 引用无法展开")
			}
		}
		return
	}
	for i, rawLine := range strings.Split(source, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "://") {
			r.skip(provider, i+1, "无法识别节点格式")
			continue
		}
		def, err := parseProxyURI(line)
		if err != nil {
			// 解析库的原始错误可能包含密码、UUID 或完整 URI。
			r.skip(provider, i+1, "节点协议、地址、端口或必填字段无效")
			continue
		}
		if name, _ := def["name"].(string); strings.TrimSpace(name) == "" {
			def["name"] = fmt.Sprintf("%s-%s", def["type"], def["server"])
		}
		r.add(def, provider, i+1)
	}
}

func (r *subscriptionReader) readProviders(providers *yaml.Node, dir string) {
	if providers.Kind == yaml.AliasNode {
		providers = providers.Alias
	}
	if providers.Kind != yaml.MappingNode {
		r.skip(0, providers.Line, "proxy-providers 应为映射")
		return
	}
	for i := 0; i+1 < len(providers.Content); i += 2 {
		key, value := providers.Content[i], providers.Content[i+1]
		var config struct {
			Path string `yaml:"path"`
		}
		if err := value.Decode(&config); err != nil || strings.TrimSpace(config.Path) == "" {
			r.skip(0, key.Line, "provider 没有可读取的本地路径")
			continue
		}
		path := config.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			r.skip(0, key.Line, "无法读取 provider 本地文件")
			continue
		}
		r.parse(raw, "", i/2+1)
	}
}

func safeSourceError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "订阅请求已取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "订阅请求超时"
	case errors.Is(err, os.ErrNotExist):
		return "找不到订阅文件"
	case errors.Is(err, os.ErrPermission):
		return "没有权限读取订阅文件"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "订阅域名解析失败"
	}
	return "无法读取订阅，请检查地址和连接"
}

// 只对调用方指定的本地文件展开 provider。远程响应不会打开客户端上的文件。
func readSubscription(ctx context.Context, src, proxy string, defs map[string]map[string]any, index int) subscriptionSummary {
	lower := strings.ToLower(src)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return readLocalSubscription(src, defs, index)
	}
	raw, err := fetchSubscriptionYAML(ctx, src, proxy, 20*time.Second)
	if err != nil {
		return subscriptionSummary{Source: index, Error: err.Error()}
	}
	return parseSubscriptionSource(raw, "", defs, index)
}

func readLocalSubscription(path string, defs map[string]map[string]any, index int) subscriptionSummary {
	raw, err := os.ReadFile(path)
	if err != nil {
		return subscriptionSummary{Source: index, Error: safeSourceError(err)}
	}
	return parseSubscriptionSource(raw, filepath.Dir(path), defs, index)
}

func parseSubscriptionSource(raw []byte, dir string, defs map[string]map[string]any, index int) subscriptionSummary {
	r := subscriptionReader{defs: defs, summary: subscriptionSummary{Source: index}}
	r.parse(raw, dir, 0)
	if r.summary.Accepted == 0 {
		r.summary.Error = "订阅中没有可解析的节点"
	}
	return r.summary
}

func fetchSubscriptionYAML(ctx context.Context, src, proxy string, timeout time.Duration) ([]byte, error) {
	cli, err := newUpdateHTTPClient(proxy, timeout)
	if err != nil {
		return nil, errors.New("订阅代理地址无效")
	}
	defer cli.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, errors.New("订阅 URL 格式无效")
	}
	req.Header.Set("User-Agent", "clash-verge/v2.0")
	resp, err := cli.Do(req)
	if err != nil {
		return nil, errors.New(safeSourceError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("订阅下载失败 (HTTP %d)", resp.StatusCode)
	}
	const limit = 20 * 1024 * 1024
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New(safeSourceError(err))
	}
	if len(raw) > limit {
		return nil, errors.New("订阅超过 20 MiB 限制")
	}
	return raw, nil
}

func (s subscriptionSummary) print(w io.Writer, details bool) {
	fmt.Fprintf(w, "订阅源 %d：接受 %d，跳过 %d，重命名 %d", s.Source, s.Accepted, s.Skipped, s.Renamed)
	if s.Error != "" {
		fmt.Fprintf(w, "（%s）", s.Error)
	}
	fmt.Fprintln(w)
	if details {
		for _, issue := range s.Issues {
			if issue.Provider > 0 {
				fmt.Fprintf(w, "  provider #%d", issue.Provider)
			}
			fmt.Fprintf(w, "  第 %d 行  %s\n", issue.Line, issue.Reason)
		}
	}
}

func runValidate(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	var subs stringSliceFlag
	fs.Var(&subs, "sub", "订阅 URL 或本地文件，可多次指定")
	config := fs.String("config", filepath.Join(defaultClashDir(), "clash-verge.yaml"), "本地配置文件")
	proxy := fs.String("proxy", "", "下载订阅使用的代理")
	jsonOut := fs.Bool("json", false, "以 JSON 输出诊断")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	subs = append(subs, fs.Args()...)
	useConfig := len(subs) == 0
	if useConfig {
		subs = append(subs, *config)
	}
	defs := make(map[string]map[string]any)
	summaries := make([]subscriptionSummary, 0, len(subs))
	code := 0
	for i, src := range subs {
		if ctx.Err() != nil {
			return 130
		}
		var s subscriptionSummary
		if useConfig {
			s = readLocalSubscription(src, defs, i+1)
		} else {
			s = readSubscription(ctx, src, *proxy, defs, i+1)
		}
		summaries = append(summaries, s)
		if s.Error != "" || s.Skipped > 0 {
			code = 1
		}
		if !*jsonOut {
			s.print(os.Stdout, true)
		}
	}
	if *jsonOut {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"sources": summaries, "total": len(defs)}); err != nil {
			fmt.Fprintln(os.Stderr, "无法写入预检结果")
			return 1
		}
	}
	if ctx.Err() != nil {
		return 130
	}
	return code
}
