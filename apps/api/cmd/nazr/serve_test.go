package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"nazr/api/internal/config"
)

func TestProxyNotices(t *testing.T) {
	const warning = "proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES"
	run := func(env map[string]string) string {
		cfg, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		logProxyNotices(cfg, slog.New(slog.NewTextHandler(&buf, nil)))
		return buf.String()
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "proxied"}); strings.Count(out, warning) != 1 || !strings.Contains(out, "level=WARN") {
		t.Fatalf("proxied with no check: %q", out)
	}
	for _, env := range []map[string]string{
		{"NAZR_TLS_MODE": "proxied", "NAZR_TRUSTED_PROXIES": "10.0.0.0/8"},
		{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": "edge-edge-edge-edge-1"},
		{"NAZR_TLS_MODE": "terminate"},
	} {
		if out := run(env); out != "" {
			t.Fatalf("%v: unexpected line %q", env, out)
		}
	}
	out := run(map[string]string{"NAZR_TLS_MODE": "terminate", "NAZR_PROXY_PRESET": "cloudfront"})
	if !strings.Contains(out, "NAZR_PROXY_PRESET is ignored unless NAZR_TLS_MODE=proxied") || !strings.Contains(out, "level=INFO") || strings.Contains(out, warning) {
		t.Fatalf("preset outside proxied mode: %q", out)
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront"}); strings.Contains(out, "ignored") {
		t.Fatalf("preset in proxied mode: %q", out)
	}
	// Entries of the peer list that do not parse match no peer. One line says how many, and prints none of them.
	out = run(map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_TRUSTED_PROXIES": "10.0.0.0/8, ten.example, 10.0.0.300"})
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "NAZR_TRUSTED_PROXIES") || !strings.Contains(out, "count=2") ||
		strings.Contains(out, "ten.example") || strings.Contains(out, warning) {
		t.Fatalf("unparsed peer entries: %q", out)
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "terminate", "NAZR_TRUSTED_PROXIES": "ten.example"}); out != "" {
		t.Fatalf("unparsed entries outside proxied mode: %q", out)
	}
}
