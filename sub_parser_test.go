package main

import (
	"encoding/base64"
	"testing"
)

func TestParseBase64MultiProtocolSubscription(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"日本 VMess WS","add":"jp.example.com","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example.com","path":"/ws","tls":"tls","sni":"cdn.example.com"}`
	vmessURI := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))

	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret-pass"))
	ssURI := "ss://" + ssUser + "@sg.example.com:8388?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dbing.com#%E6%96%B0%E5%8A%A0%E5%9D%A1%20SS"

	vlessURI := "vless://22222222-2222-2222-2222-222222222222@us.example.com:443?security=reality&sni=www.apple.com&fp=chrome&pbk=PUBKEY123&sid=abcd&flow=xtls-rprx-vision&type=tcp#%E7%BE%8E%E5%9B%BD%20Reality"

	trojanURI := "trojan://mytrojanpass@kr.example.com:443?sni=kr.example.com&allowInsecure=1&type=grpc&serviceName=grpcSvc#%E9%9F%A9%E5%9B%BD%20Trojan"

	hy2URI := "hy2://hy2pass@de.example.com:8443?sni=de.example.com&insecure=1#%E5%BE%B7%E5%9B%BD%20HY2"

	joined := vmessURI + "\n" + ssURI + "\n" + vlessURI + "\n" + trojanURI + "\n" + hy2URI + "\n"
	b64Sub := base64.StdEncoding.EncodeToString([]byte(joined))

	defs, err := ParseProxyDefinitions([]byte(b64Sub))
	if err != nil {
		t.Fatalf("ParseProxyDefinitions failed: %v", err)
	}
	if len(defs) != 5 {
		t.Fatalf("expected 5 nodes, got %d: %v", len(defs), defs)
	}

	// Verify VMess
	vm := defs["日本 VMess WS"]
	if vm == nil || vm["type"] != "vmess" || vm["port"] != 443 || vm["network"] != "ws" || vm["tls"] != true {
		t.Errorf("unexpected vmess parsed: %+v", vm)
	}
	// Verify SS + obfs plugin
	ss := defs["新加坡 SS"]
	if ss == nil || ss["type"] != "ss" || ss["cipher"] != "aes-256-gcm" || ss["password"] != "secret-pass" || ss["plugin"] != "obfs" {
		t.Errorf("unexpected ss parsed: %+v", ss)
	}
	// Verify VLESS Reality
	vl := defs["美国 Reality"]
	if vl == nil || vl["type"] != "vless" || vl["flow"] != "xtls-rprx-vision" || vl["reality-opts"] == nil {
		t.Errorf("unexpected vless parsed: %+v", vl)
	}
	// Verify Trojan gRPC
	tr := defs["韩国 Trojan"]
	if tr == nil || tr["type"] != "trojan" || tr["network"] != "grpc" || tr["skip-cert-verify"] != true {
		t.Errorf("unexpected trojan parsed: %+v", tr)
	}
	// Verify Hysteria2
	hy := defs["德国 HY2"]
	if hy == nil || hy["type"] != "hysteria2" || hy["port"] != 8443 {
		t.Errorf("unexpected hy2 parsed: %+v", hy)
	}
}

func TestParseClashYAMLStillWorks(t *testing.T) {
	yamlData := []byte(`
proxies:
  - name: "日本 01"
    type: ss
    server: 1.2.3.4
    port: 443
    cipher: aes-128-gcm
    password: pass
`)
	defs, err := ParseProxyDefinitions(yamlData)
	if err != nil {
		t.Fatalf("expected YAML parse success, got %v", err)
	}
	if defs["日本 01"] == nil {
		t.Fatalf("expected node 日本 01")
	}
}

func TestMergeProxyDefinitionsDeduplicatesNames(t *testing.T) {
	dst := map[string]map[string]any{
		"日本 01": {"name": "日本 01", "server": "a.example.com"},
	}
	src := map[string]map[string]any{
		"日本 01": {"name": "日本 01", "server": "b.example.com"},
	}
	MergeProxyDefinitions(dst, src)
	if len(dst) != 2 || dst["日本 01 #2"] == nil || dst["日本 01 #2"]["name"] != "日本 01 #2" {
		t.Fatalf("expected deduplicated name '日本 01 #2', got %+v", dst)
	}
}

func TestParseSIP002SSWithTrailingSlashAndPortValidation(t *testing.T) {
	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret-pass"))
	uri := "ss://" + ssUser + "@sg.example.com:8388/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dbing.com#SG-SIP002"
	defs, err := ParseProxyDefinitions([]byte(uri))
	if err != nil {
		t.Fatalf("expected SIP002 URI with trailing slash to parse, got %v", err)
	}
	ss := defs["SG-SIP002"]
	if ss == nil || ss["port"] != 8388 || ss["plugin"] != "obfs" {
		t.Fatalf("unexpected parsed SIP002 node: %+v", ss)
	}

	// Out-of-range port (>65535) must be rejected
	badURI := "vless://22222222-2222-2222-2222-222222222222@us.example.com:70000#BadPort"
	if _, err := ParseProxyDefinitions([]byte(badURI)); err == nil {
		t.Fatalf("expected out-of-range port URI to fail parsing")
	}
}
