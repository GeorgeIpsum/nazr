package main

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestAccessLogNotices(t *testing.T) {
	run := func(env map[string]string) string {
		cfg, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		logAccessLogNotices(cfg, slog.New(slog.NewTextHandler(&buf, nil)))
		return buf.String()
	}
	out := run(map[string]string{"NAZR_STORE_IP": "hash", "NAZR_ACCESS_LOG_IP": "raw"})
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "NAZR_ACCESS_LOG_IP=raw") || !strings.Contains(out, "NAZR_STORE_IP=hash") {
		t.Fatalf("hash storage with raw log addresses: %q", out)
	}
	for _, env := range []map[string]string{
		nil,
		{"NAZR_STORE_IP": "hash"},
		{"NAZR_ACCESS_LOG_IP": "raw"},
		{"NAZR_STORE_IP": "hash", "NAZR_ACCESS_LOG_IP": "truncated"},
		{"NAZR_STORE_IP": "hash", "NAZR_ACCESS_LOG_IP": "raw", "NAZR_ACCESS_LOG": "off"},
	} {
		if out := run(env); out != "" {
			t.Fatalf("%v: unexpected line %q", env, out)
		}
	}
}

func TestPruneCutoffs(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	load := func(env map[string]string) config.Config {
		cfg, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	// The defaults: events for 2160h, logs kept, visitors for 720h.
	events, logs, visitors, pageVisitors := pruneCutoffs(load(nil), now)
	if want := now.Add(-2160 * time.Hour); !events.Equal(want) {
		t.Errorf("default events cutoff %v, want %v", events, want)
	}
	if !logs.IsZero() {
		t.Errorf("default logs cutoff %v, want zero (logs are not pruned)", logs)
	}
	if want := now.Add(-720 * time.Hour); !visitors.Equal(want) {
		t.Errorf("default visitors cutoff %v, want %v", visitors, want)
	}

	if !pageVisitors.IsZero() {
		t.Errorf("default page visitors cutoff %v, want zero (page visitors are not pruned)", pageVisitors)
	}

	// Page visitors follow NAZR_VISITOR_RETENTION and nothing else; zero and
	// a negative value leave them alone.
	if _, _, _, pv := pruneCutoffs(load(map[string]string{"NAZR_VISITOR_RETENTION": "2160h"}), now); !pv.Equal(now.Add(-2160 * time.Hour)) {
		t.Errorf("page visitors cutoff %v, want %v", pv, now.Add(-2160*time.Hour))
	}
	if _, _, _, pv := pruneCutoffs(load(map[string]string{"NAZR_VISITOR_RETENTION": "0", "NAZR_EVENT_RETENTION": "24h"}), now); !pv.IsZero() {
		t.Errorf("zero visitor retention: cutoff %v, want zero", pv)
	}
	if _, _, _, pv := pruneCutoffs(config.Config{VisitorRetention: -time.Hour}, now); !pv.IsZero() {
		t.Errorf("negative visitor retention: cutoff %v, want zero", pv)
	}

	// Zero retention leaves the table alone; the visitor cutoff follows the
	// match window and neither retention.
	events, logs, visitors, _ = pruneCutoffs(load(map[string]string{
		"NAZR_EVENT_RETENTION": "0", "NAZR_LOG_RETENTION": "0", "NAZR_VISITOR_MATCH_WINDOW": "48h",
	}), now)
	if !events.IsZero() || !logs.IsZero() {
		t.Errorf("zero retention: events %v logs %v, want zero times", events, logs)
	}
	if want := now.Add(-48 * time.Hour); !visitors.Equal(want) {
		t.Errorf("visitors cutoff %v, want %v", visitors, want)
	}

	events, logs, visitors, _ = pruneCutoffs(load(map[string]string{
		"NAZR_EVENT_RETENTION": "24h", "NAZR_LOG_RETENTION": "90m",
	}), now)
	if !events.Equal(now.Add(-24*time.Hour)) || !logs.Equal(now.Add(-90*time.Minute)) || !visitors.Equal(now.Add(-720*time.Hour)) {
		t.Errorf("events %v logs %v visitors %v", events, logs, visitors)
	}

	// A negative duration is treated as off, not as a cutoff in the future.
	events, logs, _, _ = pruneCutoffs(config.Config{EventRetention: -time.Hour, LogRetention: -time.Hour}, now)
	if !events.IsZero() || !logs.IsZero() {
		t.Errorf("negative retention: events %v logs %v", events, logs)
	}
}

func TestServePrintConfig(t *testing.T) {
	cleanEnv(t)
	var out, errb bytes.Buffer
	if code := run([]string{"serve", "--print-config"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !slices.IsSorted(lines) {
		t.Error("output is not sorted")
	}
	got := map[string]string{}
	for _, l := range lines {
		k, v, ok := strings.Cut(l, "=")
		if !ok || !strings.HasPrefix(k, "NAZR_") {
			t.Fatalf("line %q is not NAZR_NAME=value", l)
		}
		got[k] = v
	}
	// Unset secrets print empty (docs/configuration.md), and defaults show.
	for _, k := range []string{"NAZR_DATABASE_URL", "NAZR_REDIS_URL", "NAZR_TLS_KEY_PEM", "NAZR_MAXMIND_LICENSE_KEY",
		"NAZR_ADMIN_TOKEN", "NAZR_IP_HASH_SALT", "NAZR_JA4DB_TOKEN", "NAZR_PROXY_SECRET"} {
		if v, ok := got[k]; !ok || v != "" {
			t.Errorf("%s = %q (present %v), want an empty value", k, v, ok)
		}
	}
	for k, want := range map[string]string{
		"NAZR_TLS_MODE": "terminate", "NAZR_LISTEN_ADDR": ":443", "NAZR_EVENT_RETENTION": "2160h0m0s", "NAZR_LOG_RETENTION": "0s",
		"NAZR_VISITOR_RETENTION": "0s",
		"NAZR_ACCESS_LOG":        "all", "NAZR_ACCESS_LOG_SKIP": "healthz,readyz", "NAZR_ACCESS_LOG_IP": "hash",
		"NAZR_ACCESS_LOG_UA": "family", "NAZR_ACCESS_LOG_SAMPLE_RATE": "1",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}

	// A set secret is replaced, and its value appears nowhere.
	const dbURL, token = "postgres://u:hunter2@db.test/nazr", "admin-token-value"
	t.Setenv("NAZR_DATABASE_URL", dbURL)
	t.Setenv("NAZR_ADMIN_TOKEN", token)
	t.Setenv("NAZR_LISTEN_ADDR", "127.0.0.1:8443")
	out.Reset()
	if code := run([]string{"serve", "--print-config"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	s := out.String()
	if strings.Contains(s, "hunter2") || strings.Contains(s, token) {
		t.Fatalf("a secret is printed: %s", s)
	}
	for _, want := range []string{"NAZR_DATABASE_URL=<redacted>\n", "NAZR_ADMIN_TOKEN=<redacted>\n", "NAZR_LISTEN_ADDR=127.0.0.1:8443\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

func TestServeErrors(t *testing.T) {
	cleanEnv(t)
	var out, errb bytes.Buffer
	if code := run([]string{"serve", "--nope"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "-nope") {
		t.Errorf("unknown flag: exit %d stderr %q", code, errb.String())
	}
	// An invalid setting stops before anything is printed or opened.
	t.Setenv("NAZR_TLS_MODE", "sideways")
	errb.Reset()
	if code := run([]string{"serve", "--print-config"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "NAZR_TLS_MODE") || out.Len() != 0 {
		t.Errorf("invalid config: exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	// Without a database URL the server does not start.
	t.Setenv("NAZR_TLS_MODE", "plain")
	errb.Reset()
	if code := run([]string{"serve"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "NAZR_DATABASE_URL is required") {
		t.Errorf("no database: exit %d stderr %q", code, errb.String())
	}
}
