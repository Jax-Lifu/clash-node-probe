package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateUsesTheProbeParser(t *testing.T) {
	dir := t.TempDir()
	mainFile, provider := filepath.Join(dir, "local.yaml"), filepath.Join(dir, "provider.txt")
	raw := "proxies:\n  - {name: JP, type: trojan, server: first, port: 443, password: PRIVATE}\n  - {name: JP, type: trojan, server: second, port: 443, password: PRIVATE}\nproxy-providers:\n  nodes: {type: file, path: provider.txt}\n"
	uri := "# comment\ntrojan://PRIVATE@third.example:443#JP\ntrojan://PRIVATE@bad.example:70000#bad\n"
	if err := os.WriteFile(mainFile, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider, []byte(base64.StdEncoding.EncodeToString([]byte(uri))), 0600); err != nil {
		t.Fatal(err)
	}
	defs := make(map[string]map[string]any)
	s := readSubscription(context.Background(), mainFile, "", defs, 1)
	if s.Accepted != 3 || s.Renamed != 2 || s.Skipped != 1 || s.Error != "" {
		t.Fatalf("%+v", s)
	}
	issue := s.Issues[len(s.Issues)-1]
	if issue.Line != 3 || issue.Provider != 1 || issue.Action != "skipped" || defs["JP #2"]["server"] != "second" || defs["JP #3"]["server"] != "third.example" {
		t.Fatalf("%+v", s)
	}
	for _, inputFlag := range []string{"--sub", "--config"} {
		out := captureOutput(t, func() {
			if code := runValidate(context.Background(), []string{inputFlag, mainFile, "--json"}); code != 1 {
				t.Fatalf("code %d", code)
			}
		})
		var result struct {
			Total   int
			Sources []subscriptionSummary
		}
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		if result.Total != 3 || result.Sources[0].Renamed != 2 || strings.Contains(out, "PRIVATE") || strings.Contains(out, "example") {
			t.Fatal(out)
		}
	}
}

func TestRemoteSubscriptionPrivacyAndLocalBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.yaml")
	if err := os.WriteFile(path, []byte("proxies:\n  - {name: private, type: trojan, server: x, port: 443}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "proxy-providers:\n  local: {type: file, path: %q}\n", path)
	}))
	defer srv.Close()
	defs := make(map[string]map[string]any)
	s := readSubscription(context.Background(), srv.URL+"/private/path?token=SECRET", "", defs, 1)
	if s.Error == "" || s.Accepted > 0 || len(defs) > 0 {
		t.Fatal("remote provider opened a local file")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, address := range []string{srv.URL + "/secret-path?token=SECRET", "https://someone:SECRET@example.invalid:bad/secret-path?token=SECRET"} {
		s := readSubscription(ctx, address, "", defs, 1)
		if s.Error == "" || strings.Contains(s.Error, "SECRET") || strings.Contains(s.Error, "secret-path") || strings.Contains(s.Error, "someone") {
			t.Fatalf("unsafe error: %s", s.Error)
		}
	}
}
