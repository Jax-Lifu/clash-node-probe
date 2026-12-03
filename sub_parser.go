package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// ParseProxyDefinitions 自动识别并解析 Clash YAML、Base64 编码节点列表或明文多协议 URI 订阅。
// 支持协议：vless://, vmess://, ss://, trojan://, hysteria2://, hy2://
func ParseProxyDefinitions(raw []byte) (map[string]map[string]any, error) {
	r := subscriptionReader{defs: make(map[string]map[string]any)}
	r.parse(raw, "", 0)
	if len(r.defs) == 0 {
		return nil, fmt.Errorf("未解析到有效代理节点")
	}
	return r.defs, nil
}

// MergeProxyDefinitions 将多个订阅源的节点合并到同一个 map，重名节点自动追加后缀避免冲突。
func MergeProxyDefinitions(dst map[string]map[string]any, src map[string]map[string]any) {
	names := make([]string, 0, len(src))
	for name := range src {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		def := src[name]
		uniqueName := deduplicateName(dst, name)
		cloned := make(map[string]any, len(def))
		for k, v := range def {
			cloned[k] = v
		}
		cloned["name"] = uniqueName
		dst[uniqueName] = cloned
	}
}

func deduplicateName(existing map[string]map[string]any, base string) string {
	if _, exists := existing[base]; !exists {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s #%d", base, i)
		if _, exists := existing[cand]; !exists {
			return cand
		}
	}
}

func decodeBase64Flexible(s string) (string, bool) {
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if clean == "" {
		return "", false
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(clean); err == nil && len(b) > 0 {
			return string(b), true
		}
	}
	// 补齐 '=' 再试一次
	if rem := len(clean) % 4; rem != 0 {
		padded := clean + strings.Repeat("=", 4-rem)
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			if b, err := enc.DecodeString(padded); err == nil && len(b) > 0 {
				return string(b), true
			}
		}
	}
	return "", false
}

func parseProxyURI(line string) (map[string]any, error) {
	lower := strings.ToLower(line)
	switch {
	case strings.HasPrefix(lower, "vmess://"):
		return parseVMessURI(line)
	case strings.HasPrefix(lower, "vless://"):
		return parseVLESSURI(line)
	case strings.HasPrefix(lower, "trojan://"):
		return parseTrojanURI(line)
	case strings.HasPrefix(lower, "ss://"):
		return parseSSURI(line)
	case strings.HasPrefix(lower, "hysteria2://"), strings.HasPrefix(lower, "hy2://"):
		return parseHysteria2URI(line)
	default:
		return nil, fmt.Errorf("unsupported scheme")
	}
}

func parsePortInt(v any) (int, error) {
	switch x := v.(type) {
	case float64:
		if float64(int(x)) != x {
			return 0, fmt.Errorf("invalid integer port")
		}
		return int(x), nil
	case int:
		return x, nil
	case string:
		p, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, err
		}
		return p, nil
	default:
		return 0, fmt.Errorf("invalid port")
	}
}

func parseBoolParam(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitALPN(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func unescapeName(fragment string) string {
	if fragment == "" {
		return ""
	}
	if decoded, err := url.QueryUnescape(fragment); err == nil {
		return strings.TrimSpace(decoded)
	}
	if decoded, err := url.PathUnescape(fragment); err == nil {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(fragment)
}

func parseVMessURI(raw string) (map[string]any, error) {
	payload := strings.TrimSpace(raw[len("vmess://"):])
	decoded, ok := decodeBase64Flexible(payload)
	if !ok {
		return nil, fmt.Errorf("invalid vmess base64")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(decoded), &obj); err != nil {
		return nil, err
	}
	strField := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := obj[k]; ok && v != nil {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
		return ""
	}
	server := strField("add")
	uuid := strField("id")
	port, err := parsePortInt(obj["port"])
	if server == "" || uuid == "" || err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("incomplete vmess node")
	}
	alterID, _ := parsePortInt(obj["aid"])
	cipher := strField("scy", "cipher")
	if cipher == "" {
		cipher = "auto"
	}
	name := strField("ps")
	if name == "" {
		name = fmt.Sprintf("vmess-%s:%d", server, port)
	}

	proxy := map[string]any{
		"name":    name,
		"type":    "vmess",
		"server":  server,
		"port":    port,
		"uuid":    uuid,
		"alterId": alterID,
		"cipher":  cipher,
		"udp":     true,
	}

	tlsMode := strings.ToLower(strField("tls"))
	if tlsMode == "tls" || tlsMode == "1" || tlsMode == "true" {
		proxy["tls"] = true
		if sni := strField("sni", "host"); sni != "" {
			proxy["servername"] = sni
		}
		if fp := strField("fp"); fp != "" {
			proxy["client-fingerprint"] = fp
		}
		if alpn := splitALPN(strField("alpn")); len(alpn) > 0 {
			proxy["alpn"] = alpn
		}
		if parseBoolParam(strField("skip-cert-verify", "allowInsecure", "insecure")) {
			proxy["skip-cert-verify"] = true
		}
	}

	netType := strings.ToLower(strField("net"))
	applyTransportOpts(proxy, netType, strField("path"), strField("host"), strField("path"))
	return proxy, nil
}

func parseVLESSURI(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	uuid := ""
	if u.User != nil {
		uuid = u.User.Username()
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if uuid == "" || host == "" || err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("incomplete vless node")
	}
	q := u.Query()
	name := unescapeName(u.Fragment)
	if name == "" {
		name = fmt.Sprintf("vless-%s:%d", host, port)
	}

	proxy := map[string]any{
		"name":   name,
		"type":   "vless",
		"server": host,
		"port":   port,
		"uuid":   uuid,
		"udp":    true,
	}

	if flow := strings.TrimSpace(q.Get("flow")); flow != "" {
		proxy["flow"] = flow
	}
	sec := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if sec == "tls" || sec == "reality" {
		proxy["tls"] = true
		if sni := strings.TrimSpace(q.Get("sni")); sni != "" {
			proxy["servername"] = sni
		} else if hostHdr := strings.TrimSpace(q.Get("host")); hostHdr != "" {
			proxy["servername"] = hostHdr
		}
		if fp := strings.TrimSpace(q.Get("fp")); fp != "" {
			proxy["client-fingerprint"] = fp
		} else if sec == "reality" {
			proxy["client-fingerprint"] = "chrome"
		}
		if alpn := splitALPN(q.Get("alpn")); len(alpn) > 0 {
			proxy["alpn"] = alpn
		}
		if parseBoolParam(q.Get("allowInsecure")) || parseBoolParam(q.Get("insecure")) {
			proxy["skip-cert-verify"] = true
		}
		if sec == "reality" {
			realityOpts := map[string]any{}
			if pbk := strings.TrimSpace(q.Get("pbk")); pbk != "" {
				realityOpts["public-key"] = pbk
			}
			if sid := strings.TrimSpace(q.Get("sid")); sid != "" {
				realityOpts["short-id"] = sid
			}
			if len(realityOpts) > 0 {
				proxy["reality-opts"] = realityOpts
			}
		}
	}

	netType := strings.ToLower(strings.TrimSpace(q.Get("type")))
	applyTransportOpts(proxy, netType, q.Get("path"), q.Get("host"), q.Get("serviceName"))
	return proxy, nil
}

func parseTrojanURI(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if password == "" || host == "" || err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("incomplete trojan node")
	}
	q := u.Query()
	name := unescapeName(u.Fragment)
	if name == "" {
		name = fmt.Sprintf("trojan-%s:%d", host, port)
	}

	proxy := map[string]any{
		"name":     name,
		"type":     "trojan",
		"server":   host,
		"port":     port,
		"password": password,
		"udp":      true,
	}
	if sni := strings.TrimSpace(q.Get("sni")); sni != "" {
		proxy["sni"] = sni
	} else if peer := strings.TrimSpace(q.Get("peer")); peer != "" {
		proxy["sni"] = peer
	}
	if fp := strings.TrimSpace(q.Get("fp")); fp != "" {
		proxy["client-fingerprint"] = fp
	}
	if alpn := splitALPN(q.Get("alpn")); len(alpn) > 0 {
		proxy["alpn"] = alpn
	}
	if parseBoolParam(q.Get("allowInsecure")) || parseBoolParam(q.Get("insecure")) {
		proxy["skip-cert-verify"] = true
	}

	netType := strings.ToLower(strings.TrimSpace(q.Get("type")))
	applyTransportOpts(proxy, netType, q.Get("path"), q.Get("host"), q.Get("serviceName"))
	return proxy, nil
}

func parseSSURI(raw string) (map[string]any, error) {
	rest := strings.TrimSpace(raw[len("ss://"):])
	name := ""
	if hashIdx := strings.IndexByte(rest, '#'); hashIdx >= 0 {
		name = unescapeName(rest[hashIdx+1:])
		rest = rest[:hashIdx]
	}

	queryStr := ""
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		queryStr = rest[qIdx+1:]
		rest = rest[:qIdx]
	}

	var cipher, password, host string
	var port int

	if atIdx := strings.LastIndexByte(rest, '@'); atIdx >= 0 {
		// SIP002: base64(method:password)@host:port[/] 或明文 method:password@host:port[/]
		userPart := rest[:atIdx]
		hostPort := strings.TrimRight(rest[atIdx+1:], "/")
		if !strings.Contains(userPart, ":") {
			if decoded, ok := decodeBase64Flexible(userPart); ok {
				userPart = decoded
			}
		} else if unesc, err := url.QueryUnescape(userPart); err == nil {
			userPart = unesc
		}
		colon := strings.IndexByte(userPart, ':')
		if colon <= 0 {
			return nil, fmt.Errorf("invalid ss userinfo")
		}
		cipher = userPart[:colon]
		password = userPart[colon+1:]

		h, pStr, err := net.SplitHostPort(hostPort)
		if err != nil {
			return nil, err
		}
		p, err := strconv.Atoi(pStr)
		if err != nil || p <= 0 || p > 65535 {
			return nil, fmt.Errorf("invalid ss port")
		}
		host, port = h, p
	} else {
		// Legacy: ss://base64(method:password@host:port)
		decoded, ok := decodeBase64Flexible(rest)
		if !ok {
			return nil, fmt.Errorf("invalid legacy ss base64")
		}
		at := strings.LastIndexByte(decoded, '@')
		if at <= 0 {
			return nil, fmt.Errorf("invalid legacy ss format")
		}
		userPart := decoded[:at]
		hostPort := strings.TrimRight(decoded[at+1:], "/")
		colon := strings.IndexByte(userPart, ':')
		if colon <= 0 {
			return nil, fmt.Errorf("invalid legacy ss userinfo")
		}
		cipher = userPart[:colon]
		password = userPart[colon+1:]

		h, pStr, err := net.SplitHostPort(hostPort)
		if err != nil {
			return nil, err
		}
		p, err := strconv.Atoi(pStr)
		if err != nil || p <= 0 || p > 65535 {
			return nil, fmt.Errorf("invalid legacy ss port")
		}
		host, port = h, p
	}

	if name == "" {
		name = fmt.Sprintf("ss-%s:%d", host, port)
	}
	proxy := map[string]any{
		"name":     name,
		"type":     "ss",
		"server":   host,
		"port":     port,
		"cipher":   cipher,
		"password": password,
		"udp":      true,
	}

	if queryStr != "" {
		if q, err := url.ParseQuery(queryStr); err == nil {
			if pluginRaw := strings.TrimSpace(q.Get("plugin")); pluginRaw != "" {
				parts := strings.Split(pluginRaw, ";")
				pluginName := strings.TrimSpace(parts[0])
				if pluginName == "obfs-local" || pluginName == "simple-obfs" {
					pluginName = "obfs"
				}
				opts := map[string]any{}
				for _, kv := range parts[1:] {
					if eq := strings.IndexByte(kv, '='); eq > 0 {
						k := strings.TrimSpace(kv[:eq])
						v := strings.TrimSpace(kv[eq+1:])
						if pluginName == "obfs" {
							if k == "obfs" {
								k = "mode"
							} else if k == "obfs-host" {
								k = "host"
							}
						}
						opts[k] = v
					}
				}
				proxy["plugin"] = pluginName
				if len(opts) > 0 {
					proxy["plugin-opts"] = opts
				}
			}
		}
	}
	return proxy, nil
}

func parseHysteria2URI(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, ok := u.User.Password(); ok && p != "" {
			password = password + ":" + p
		}
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if password == "" || host == "" || err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("incomplete hysteria2 node")
	}
	q := u.Query()
	name := unescapeName(u.Fragment)
	if name == "" {
		name = fmt.Sprintf("hy2-%s:%d", host, port)
	}
	proxy := map[string]any{
		"name":     name,
		"type":     "hysteria2",
		"server":   host,
		"port":     port,
		"password": password,
	}
	if sni := strings.TrimSpace(q.Get("sni")); sni != "" {
		proxy["sni"] = sni
	}
	if parseBoolParam(q.Get("insecure")) || parseBoolParam(q.Get("allowInsecure")) {
		proxy["skip-cert-verify"] = true
	}
	if obfs := strings.TrimSpace(q.Get("obfs")); obfs != "" {
		proxy["obfs"] = obfs
		if obfsPass := strings.TrimSpace(q.Get("obfs-password")); obfsPass != "" {
			proxy["obfs-password"] = obfsPass
		}
	}
	if alpn := splitALPN(q.Get("alpn")); len(alpn) > 0 {
		proxy["alpn"] = alpn
	}
	return proxy, nil
}

func applyTransportOpts(proxy map[string]any, netType, pathVal, hostVal, grpcService string) {
	switch netType {
	case "ws":
		proxy["network"] = "ws"
		wsOpts := map[string]any{}
		if p := strings.TrimSpace(pathVal); p != "" {
			wsOpts["path"] = p
		}
		if h := strings.TrimSpace(hostVal); h != "" {
			wsOpts["headers"] = map[string]any{"Host": h}
		}
		if len(wsOpts) > 0 {
			proxy["ws-opts"] = wsOpts
		}
	case "grpc":
		proxy["network"] = "grpc"
		svc := strings.TrimSpace(grpcService)
		if svc == "" {
			svc = strings.TrimSpace(pathVal)
		}
		if svc != "" {
			proxy["grpc-opts"] = map[string]any{"grpc-service-name": svc}
		}
	case "h2", "http":
		proxy["network"] = "h2"
		h2Opts := map[string]any{}
		if p := strings.TrimSpace(pathVal); p != "" {
			h2Opts["path"] = p
		}
		if h := strings.TrimSpace(hostVal); h != "" {
			h2Opts["host"] = []string{h}
		}
		if len(h2Opts) > 0 {
			proxy["h2-opts"] = h2Opts
		}
	}
}
