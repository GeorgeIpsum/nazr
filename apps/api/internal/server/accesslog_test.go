package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"nazr/api/internal/auth"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
	"nazr/api/internal/widgettoken"
)

// ---- helpers ----

func (b *syncBuffer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// accessLines returns the request log lines of a captured JSON log. Every
// line of the log must parse: a line a client could split would not.
func accessLines(t *testing.T, logs *syncBuffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(logs.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q does not parse: %v", line, err)
		}
		if m["msg"] == accessMsg {
			out = append(out, m)
		}
	}
	return out
}

// oneAccess returns the only request log line and empties the log.
func oneAccess(t *testing.T, logs *syncBuffer) map[string]any {
	t.Helper()
	lines := accessLines(t, logs)
	if len(lines) != 1 {
		t.Fatalf("%d access lines, want 1: %s", len(lines), logs.String())
	}
	logs.reset()
	return lines[0]
}

// wantFields asserts the given fields of a line; a nil value means absent.
func wantFields(t *testing.T, line map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		got, ok := line[k]
		if w == nil {
			if ok {
				t.Errorf("field %s = %v, want it absent (line %v)", k, got, line)
			}
			continue
		}
		if n, isInt := w.(int); isInt {
			w = float64(n)
		}
		if !ok || got != w {
			t.Errorf("field %s = %v (present %v), want %v (line %v)", k, got, ok, w, line)
		}
	}
}

// accessEnv is an env with the widget, a signing key and a captured log.
func accessEnv(t *testing.T, mut func(c *config.Config, s *fakeStore)) *env {
	t.Helper()
	return newEnvFull(t, mut, nil, widgetFS(), widgettoken.NewStaticKeyring(testSigningKey), &syncBuffer{})
}

func noSkip(c *config.Config, _ *fakeStore) { c.AccessLogSkip = nil }

// refuseLimiter refuses every request.
type refuseLimiter struct{}

func (refuseLimiter) Allow(context.Context, string, int) (bool, time.Duration, error) {
	return false, time.Second, nil
}

// chain is a handler behind the whole per-request chain, as server.New builds
// it for a route named "thumbmark", with a captured JSON log.
type chain struct {
	h     http.Handler
	logs  *syncBuffer
	rand  float64
	draws int
}

func newChain(t *testing.T, mut func(c *config.Config), h http.Handler) *chain {
	t.Helper()
	cfg := defaultConfig(t)
	cfg.AccessLogSkip = nil
	if mut != nil {
		mut(&cfg)
	}
	c := &chain{logs: &syncBuffer{}, rand: 1}
	s := &server{edgeCfg: newEdgeConfig(cfg), Deps: Deps{Cfg: cfg, Logger: slog.New(slog.NewJSONHandler(c.logs, nil)),
		Now: time.Now, Rand: func() float64 { c.draws++; return c.rand }}}
	c.h = s.requestID(s.accessLog(s.route("thumbmark", h)))
	return c
}

func (c *chain) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return w
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })

func statusHandler(code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
}

// ---- the line ----

func TestAccessLogThumbmarkLine(t *testing.T) {
	e := accessEnv(t, nil)
	body := marshal(t, stockBody(t))
	r := thumbmarkReq(t, e.key, body)
	r.Header.Set("Origin", "https://app.example.com")
	w := e.do(r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	line := oneAccess(t, e.logs)
	if len(e.store.events) != 1 {
		t.Fatalf("%d events", len(e.store.events))
	}
	wantFields(t, line, map[string]any{
		"level": "INFO", "request_id": e.store.events[0].ID, "route": "thumbmark", "method": "POST", "path": "/thumbmark",
		"status": 200, "error": nil, "bytes_in": len(body), "bytes_out": w.Body.Len(), "proto": "HTTP/1.1",
		"host": "example.com", "origin": "https://app.example.com", "key_id": keyID,
		"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("203.0.113.42"), "salt"),
		"client_ip":      nil, "ua_family": "chrome", "user_agent": nil, "edge": nil,
		"aborted": nil, "panic": nil, "sample_rate": nil,
	})
	if line["request_id"] != w.Header().Get("X-Request-Id") || line["request_id"] == "" {
		t.Errorf("request_id %v, header %q", line["request_id"], w.Header().Get("X-Request-Id"))
	}
	if line["client_ip_hash"] != e.store.events[0].IPHash {
		t.Errorf("client_ip_hash %v, stored ip_hash %q", line["client_ip_hash"], e.store.events[0].IPHash)
	}
	if d, ok := line["duration_ms"].(float64); !ok || d < 0 {
		t.Errorf("duration_ms %v", line["duration_ms"])
	}
	// The field list is fixed: nothing beyond section 5.2 of the design.
	allowed := []string{"time", "level", "msg", "request_id", "route", "method", "path", "status", "bytes_in", "bytes_out",
		"duration_ms", "proto", "host", "origin", "key_id", "client_ip_hash", "ua_family"}
	for k := range line {
		if !slices.Contains(allowed, k) {
			t.Errorf("unexpected field %q", k)
		}
	}
	for _, k := range allowed {
		if _, ok := line[k]; !ok {
			t.Errorf("field %q is missing", k)
		}
	}
}

func TestAccessLogRoutedLines(t *testing.T) {
	e := accessEnv(t, nil)
	tests := []struct {
		name, method, target string
		want                 map[string]any
	}{
		{"preflight", "OPTIONS", "/thumbmark", map[string]any{"route": "preflight", "status": 204, "error": nil, "key_id": nil}},
		{"unknown path", "GET", "/nope", map[string]any{"route": "not_found", "status": 404, "error": "not_found"}},
		{"wrong method", "GET", "/thumbmark", map[string]any{"route": "not_found", "status": 404, "error": "not_found"}},
		{"metrics on the public listener", "GET", "/metrics", map[string]any{"route": "not_found", "status": 404}},
		{"admin without a token", "GET", "/admin/keys", map[string]any{"route": "admin", "status": 404, "error": "not_found"}},
		{"root", "GET", "/", map[string]any{"route": "root", "status": 200, "bytes_in": 0, "origin": nil, "key_id": nil, "error": nil}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(httptest.NewRequest(tc.method, tc.target, nil))
			line := oneAccess(t, e.logs)
			wantFields(t, line, tc.want)
			wantFields(t, line, map[string]any{"method": tc.method, "path": tc.target, "bytes_out": w.Body.Len(),
				"request_id": w.Header().Get("X-Request-Id")})
		})
	}
}

func TestAccessLogSkipList(t *testing.T) {
	// The default skips the two probes, whatever they answer.
	e := accessEnv(t, func(_ *config.Config, s *fakeStore) { s.pingErr = errBoom })
	for _, p := range []string{"/healthz", "/readyz"} {
		e.do(httptest.NewRequest("GET", p, nil))
	}
	if lines := accessLines(t, e.logs); len(lines) != 0 {
		t.Fatalf("skipped routes were logged: %v", lines)
	}
	e = accessEnv(t, noSkip)
	e.do(httptest.NewRequest("GET", "/healthz", nil))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "healthz", "status": 200})

	e = accessEnv(t, func(c *config.Config, _ *fakeStore) {
		c.AccessLogSkip = []string{"not_found", config.AccessLogUnrouted}
	})
	e.do(httptest.NewRequest("GET", "/nope", nil))
	e.do(httptest.NewRequest("POST", "//thumbmark", nil))
	e.do(httptest.NewRequest("GET", "/healthz", nil))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "healthz"})
}

// ---- the mux's own answers ----

func TestAccessLogUnrouted(t *testing.T) {
	hash := ipintel.Identifier(netip.MustParseAddr("203.0.113.42"), "salt")
	tests := []struct {
		name, method, target string
		status               int
		path                 string
	}{
		{"unclean path", "POST", "//thumbmark?k=secretquery", http.StatusTemporaryRedirect, "//thumbmark"},
		{"dot segment", "GET", "/healthz/.", http.StatusTemporaryRedirect, "/healthz/."},
		{"asterisk target", "GET", "*", http.StatusBadRequest, "*"},
		{"connect", "CONNECT", "host.example:443", http.StatusMethodNotAllowed, ""},
	}
	for _, on := range []bool{true, false} {
		e := accessEnv(t, func(c *config.Config, _ *fakeStore) {
			if !on {
				c.AccessLog = "off"
			}
		})
		for _, tc := range tests {
			t.Run(fmt.Sprintf("%s/log=%v", tc.name, on), func(t *testing.T) {
				before := metricValue(t, `nazr_requests_total{route="unrouted",status="`+fmt.Sprint(tc.status)+`"}`)
				r := httptest.NewRequest(tc.method, tc.target, nil)
				r.RemoteAddr = "203.0.113.42:5555"
				w := e.do(r)
				if w.Code != tc.status {
					t.Fatalf("status %d, want %d", w.Code, tc.status)
				}
				if w.Header().Get("X-Request-Id") == "" {
					t.Error("the mux's own answer has no X-Request-Id")
				}
				if after := metricValue(t, `nazr_requests_total{route="unrouted",status="`+fmt.Sprint(tc.status)+`"}`); after != before {
					t.Errorf("nazr_requests_total counts an unrouted request: %v -> %v", before, after)
				}
				if !on {
					if e.logs.String() != "" {
						t.Fatalf("log off, but: %s", e.logs.String())
					}
					return
				}
				raw := e.logs.String()
				line := oneAccess(t, e.logs)
				wantFields(t, line, map[string]any{"route": "unrouted", "status": tc.status, "method": tc.method, "path": tc.path,
					"request_id": w.Header().Get("X-Request-Id"), "client_ip_hash": hash, "key_id": nil, "error": nil})
				if strings.Contains(raw, "secretquery") {
					t.Errorf("the query string is in the log: %s", raw)
				}
			})
		}
	}
}

// ---- refusals ----

func TestAccessLogRefusals(t *testing.T) {
	const revokedID, scopedID = "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"
	revokedAt := testNow.Add(-time.Hour)
	revokedKey, revokedHash, _ := auth.GenerateKey()
	scopedKey, scopedHash, _ := auth.GenerateKey()
	unknownKey, _, _ := auth.GenerateKey()
	seed := func(c *config.Config, s *fakeStore) {
		s.addKey(revokedHash, &store.APIKey{ID: revokedID, RevokedAt: &revokedAt})
		s.addKey(scopedHash, &store.APIKey{ID: scopedID, AllowedOrigins: []string{"https://shop.example"}})
		c.BodyLimit = 64
	}
	e := accessEnv(t, seed)
	post := func(target, key string, body string) *http.Request {
		r := httptest.NewRequest("POST", target, strings.NewReader(body))
		r.RemoteAddr = "203.0.113.42:5555"
		if key != "" {
			r.Header.Set("x-api-key", key)
		}
		return r
	}
	origin := func(r *http.Request, o string) *http.Request { r.Header.Set("Origin", o); return r }
	tests := []struct {
		name string
		req  *http.Request
		want map[string]any
	}{
		{"missing key", post("/thumbmark", "", "{}"),
			map[string]any{"route": "thumbmark", "status": 403, "error": "unauthorized", "key_id": nil, "bytes_in": 0}},
		{"malformed key", post("/thumbmark", "nzr_short", "{}"),
			map[string]any{"status": 403, "error": "unauthorized", "key_id": nil}},
		{"unknown key", post("/thumbmark", unknownKey, "{}"),
			map[string]any{"status": 403, "error": "unauthorized", "key_id": nil}},
		{"revoked key", post("/thumbmark", revokedKey, "{}"),
			map[string]any{"status": 403, "error": "key_revoked", "key_id": revokedID}},
		{"origin not allowed", origin(post("/thumbmark", scopedKey, "{}"), "https://evil.example"),
			map[string]any{"status": 403, "error": "origin_not_allowed", "key_id": scopedID, "origin": "https://evil.example"}},
		{"widget report, revoked key", post("/widget/report", revokedKey, "{}"),
			map[string]any{"route": "widget_report", "status": 403, "error": "key_revoked", "key_id": revokedID}},
		{"widget interact, unknown key", post("/widget/interact", unknownKey, "{}"),
			map[string]any{"route": "widget_interact", "status": 403, "error": "unauthorized", "key_id": nil}},
		{"body over the limit", post("/thumbmark", e.key, `{"pad":"`+strings.Repeat("x", 200)+`"}`),
			map[string]any{"status": 413, "error": "payload_too_large", "key_id": keyID}},
		{"frame without a key", httptest.NewRequest("GET", "/widget/v1/frame", nil),
			map[string]any{"route": "widget", "status": 403, "error": nil, "key_id": nil}},
		{"frame with an unknown key", httptest.NewRequest("GET", "/widget/v1/frame?k="+unknownKey, nil),
			map[string]any{"route": "widget", "status": 403, "error": nil, "key_id": nil}},
		{"frame with a revoked key", httptest.NewRequest("GET", "/widget/v1/frame?k="+revokedKey, nil),
			map[string]any{"route": "widget", "status": 403, "error": nil, "key_id": revokedID}},
		{"siteverify with a malformed secret", svReq(`{"secret":"nope","token":"x"}`),
			map[string]any{"route": "widget_siteverify", "status": 401, "error": nil, "key_id": nil}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e.do(tc.req)
			wantFields(t, oneAccess(t, e.logs), tc.want)
		})
	}

	// Rate limits: by key in the auth middleware, by address in the handlers.
	limited := newEnvLimiter(t, nil, nil, widgetFS(), widgettoken.NewStaticKeyring(testSigningKey), &syncBuffer{}, refuseLimiter{})
	limited.do(post("/thumbmark", limited.key, "{}"))
	wantFields(t, oneAccess(t, limited.logs), map[string]any{"route": "thumbmark", "status": 429, "error": "rate_limited", "key_id": keyID})
	for _, route := range []string{"beacon", "log"} {
		limited.do(post("/"+route, "", "{}"))
		wantFields(t, oneAccess(t, limited.logs), map[string]any{"route": route, "status": 429, "error": "rate_limited", "key_id": nil})
	}
}

func TestAccessLogSiteverifyKey(t *testing.T) {
	logs := &syncBuffer{}
	revokedAt := testNow.Add(-time.Hour)
	build := func(limiter auth.Limiter, revoked bool) svEnv {
		plain, hash, prefix := auth.GenerateSecret()
		e := newEnvLimiter(t, func(_ *config.Config, s *fakeStore) {
			if err := s.SetKeySecret(context.Background(), keyID, hash, prefix); err != nil {
				t.Fatal(err)
			}
			if revoked {
				s.byID[keyID].RevokedAt = &revokedAt
			}
		}, nil, nil, widgettoken.NewStaticKeyring(testSigningKey), logs, limiter)
		return svEnv{env: e, secret: plain}
	}
	body := func(e svEnv, secret string) string {
		return string(marshal(t, map[string]string{"secret": secret, "token": svToken(t, testSigningKey, keyID, "01JBX7Y9Z0ABCDEFGHJKMNPQRS")}))
	}
	unknown, _, _ := auth.GenerateSecret()

	e := build(auth.NewMemoryLimiter(time.Now), false)
	e.do(svReq(body(e, unknown)))
	wantFields(t, oneAccess(t, logs), map[string]any{"route": "widget_siteverify", "status": 401, "error": nil, "key_id": nil})
	// A resolved secret names its key, whatever the verdict on the token.
	e.do(svReq(body(e, e.secret)))
	wantFields(t, oneAccess(t, logs), map[string]any{"route": "widget_siteverify", "key_id": keyID})

	e = build(auth.NewMemoryLimiter(time.Now), true)
	e.do(svReq(body(e, e.secret)))
	wantFields(t, oneAccess(t, logs), map[string]any{"status": 401, "error": nil, "key_id": keyID})

	e = build(refuseLimiter{}, false)
	e.do(svReq(body(e, e.secret)))
	wantFields(t, oneAccess(t, logs), map[string]any{"status": 429, "error": "rate_limited", "key_id": keyID})
	if strings.Contains(logs.String(), e.secret) {
		t.Fatal("the verify secret is in the log")
	}
}

func TestAccessLogKeyFromHandlers(t *testing.T) {
	e := accessEnv(t, nil)
	if w := getFrame(e, ""); w.Code != http.StatusOK {
		t.Fatalf("frame status %d", w.Code)
	}
	raw := e.logs.String()
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "widget", "status": 200, "path": "/widget/v1/frame", "key_id": keyID})
	if strings.Contains(raw, e.key) {
		t.Fatalf("the key of the frame URL is in the log: %s", raw)
	}

	logReq := func(e *env) *http.Request {
		r := httptest.NewRequest("POST", "/log", strings.NewReader(`{"m":"x"}`))
		r.Header.Set("x-api-key", e.key)
		return r
	}
	// Without retention /log resolves no key, and its line names none.
	e.do(logReq(e))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "log", "status": 204, "key_id": nil, "bytes_in": 9})
	e = accessEnv(t, func(c *config.Config, _ *fakeStore) { c.LogRetention = time.Hour })
	e.do(logReq(e))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "log", "status": 204, "key_id": keyID})
}

// ---- what is never logged ----

func TestAccessLogHoldsNoSecret(t *testing.T) {
	const adminToken, bind = "admin-token-do-not-log", "bindvaluedonotlog"
	for _, uaForm := range []string{"family", "raw"} {
		e := accessEnv(t, func(c *config.Config, _ *fakeStore) {
			c.TLSMode = "proxied"
			withSecrets(edgeSecretA)(c)
			c.AdminToken = adminToken
			c.AccessLogUA, c.AccessLogIP = uaForm, "raw"
			c.AccessLogSkip = nil
		})
		secrets := []string{e.key, adminToken, edgeSecretA, bind, "refererquerydonotlog", "bodymarkerdonotlog", edgeJA4, "nzr_"}
		send := func(method, target string, body io.Reader) {
			r := httptest.NewRequest(method, target, body)
			r.RemoteAddr = "203.0.113.42:5555"
			r.Header.Set("x-api-key", e.key)
			r.Header.Set("Authorization", "Bearer "+adminToken)
			r.Header.Set(edgeSecretHeader, edgeSecretA)
			r.Header.Set("x-ja4", edgeJA4)
			r.Header.Set("Referer", "https://host.example/page?token=refererquerydonotlog")
			r.Header.Set("User-Agent", chromeUA)
			r.Header.Set("Cookie", "session=refererquerydonotlog")
			e.do(r)
		}
		query := "?k=" + e.key + "&b=" + bind
		send("POST", "/thumbmark"+query, strings.NewReader(`{"marker":"bodymarkerdonotlog"}`))
		send("GET", "/widget/v1/frame"+query, nil)
		send("GET", "/admin/keys"+query, nil)
		send("POST", "/log"+query, strings.NewReader(`{"marker":"bodymarkerdonotlog"}`))
		send("POST", "/widget/v1/siteverify"+query, strings.NewReader(`{"secret":"bodymarkerdonotlog"}`))
		send("POST", "//thumbmark"+query, strings.NewReader(`{"marker":"bodymarkerdonotlog"}`))
		send("GET", "/nope"+query, nil)
		out := e.logs.String()
		if n := len(accessLines(t, e.logs)); n != 7 {
			t.Fatalf("%d access lines, want 7: %s", n, out)
		}
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("ua=%s: the log holds %q: %s", uaForm, s, out)
			}
		}
		if strings.Contains(out, "?") || strings.Contains(out, "\\u0026b=") {
			t.Errorf("ua=%s: a query string is in the log: %s", uaForm, out)
		}
	}
}

// ---- the client address and the user agent ----

func TestAccessLogAddressForms(t *testing.T) {
	tests := []struct {
		form, remote string
		want         map[string]any
	}{
		{"none", "203.0.113.42:5555", map[string]any{"client_ip": nil, "client_ip_hash": nil}},
		{"hash", "203.0.113.42:5555", map[string]any{"client_ip": nil,
			"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("203.0.113.42"), "salt")}},
		{"hash", "[2001:db8:1:2:3:4:5:6]:5555", map[string]any{"client_ip": nil,
			"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("2001:db8:1:2:3:4:5:6"), "salt")}},
		{"truncated", "203.0.113.42:5555", map[string]any{"client_ip": "203.0.113.0", "client_ip_hash": nil}},
		{"truncated", "[2001:db8:1:2:3:4:5:6]:5555", map[string]any{"client_ip": "2001:db8:1::", "client_ip_hash": nil}},
		{"truncated", "[::ffff:203.0.113.42]:5555", map[string]any{"client_ip": "203.0.113.0"}},
		{"raw", "203.0.113.42:5555", map[string]any{"client_ip": "203.0.113.42", "client_ip_hash": nil}},
		{"raw", "[2001:db8:1:2:3:4:5:6]:5555", map[string]any{"client_ip": "2001:db8:1:2:3:4:5:6"}},
		{"hash", "not an address", map[string]any{"client_ip": nil, "client_ip_hash": nil}},
		{"truncated", "", map[string]any{"client_ip": nil, "client_ip_hash": nil}},
		{"raw", "not an address", map[string]any{"client_ip": nil, "client_ip_hash": nil}},
	}
	for _, tc := range tests {
		t.Run(tc.form+"/"+tc.remote, func(t *testing.T) {
			c := newChain(t, func(c *config.Config) { c.AccessLogIP = tc.form }, okHandler)
			r := httptest.NewRequest("GET", "/x", nil)
			r.RemoteAddr = tc.remote
			c.do(r)
			line := oneAccess(t, c.logs)
			wantFields(t, line, tc.want)
			wantFields(t, line, map[string]any{"edge": nil})
		})
	}
}

func TestAccessLogProxiedAddress(t *testing.T) {
	hash := func(a string) string { return ipintel.Identifier(netip.MustParseAddr(a), "salt") }
	e := accessEnv(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode = "proxied"
		withSecrets(edgeSecretA)(c)
	})
	trusted := edgeReq(t, e)
	trusted.Header.Set(edgeSecretHeader, edgeSecretA)
	if w := e.do(trusted); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	raw := e.logs.String()
	wantFields(t, oneAccess(t, e.logs), map[string]any{"edge": "true", "client_ip_hash": hash("192.0.2.9")})
	// A request that fails the check is logged with the socket peer.
	e.do(edgeReq(t, e))
	raw += e.logs.String()
	wantFields(t, oneAccess(t, e.logs), map[string]any{"edge": "false", "client_ip_hash": hash("203.0.113.42")})
	if strings.Contains(raw, edgeSecretA) || strings.Contains(raw, edgeJA4) || strings.Contains(raw, "192.0.2.9") {
		t.Fatalf("an edge header value is in the log: %s", raw)
	}

	// No check configured: "unchecked", and the edge field appears even when
	// the address form is none.
	e = accessEnv(t, func(c *config.Config, _ *fakeStore) { c.TLSMode, c.AccessLogIP = "proxied", "none" })
	e.do(edgeReq(t, e))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"edge": "unchecked", "client_ip_hash": nil, "client_ip": nil})
}

func TestAccessLogUserAgentForms(t *testing.T) {
	long := chromeUA + strings.Repeat(" é", 400)
	run := func(form, header string) map[string]any {
		c := newChain(t, func(c *config.Config) { c.AccessLogUA = form }, okHandler)
		r := httptest.NewRequest("GET", "/x", nil)
		if header != "" {
			r.Header.Set("User-Agent", header)
		}
		c.do(r)
		return oneAccess(t, c.logs)
	}
	wantFields(t, run("none", chromeUA), map[string]any{"ua_family": nil, "user_agent": nil})
	wantFields(t, run("family", chromeUA), map[string]any{"ua_family": "chrome", "user_agent": nil})
	wantFields(t, run("family", "curl/8.7.1"), map[string]any{"ua_family": "curl"})
	wantFields(t, run("family", ""), map[string]any{"ua_family": "other", "user_agent": nil})
	wantFields(t, run("raw", chromeUA), map[string]any{"ua_family": nil, "user_agent": chromeUA})
	wantFields(t, run("raw", ""), map[string]any{"ua_family": nil, "user_agent": nil})
	got, _ := run("raw", long)["user_agent"].(string)
	if len(got) > accessMaxUA || len(got) < accessMaxUA-3 || !utf8.ValidString(got) || !strings.HasPrefix(long, got) {
		t.Fatalf("user_agent is %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

// ---- hostile values ----

func TestAccessLogHostileValues(t *testing.T) {
	const evil = "a\nb\"c\x1bd\xffe\r\n{\"msg\":\"access\",\"forged\":true}"
	for _, format := range []string{"json", "text"} {
		t.Run(format, func(t *testing.T) {
			var buf syncBuffer
			cfg := defaultConfig(t)
			cfg.AccessLogUA = "raw"
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			if format == "text" {
				logger = slog.New(slog.NewTextHandler(&buf, nil))
			}
			h := New(Deps{Cfg: cfg, Store: newFakeStore(), Logger: logger})
			r := httptest.NewRequest("GET", "/", nil)
			r.URL.Path = "/" + evil
			r.Host = evil
			r.Method = "GET"
			r.Header["Origin"] = []string{evil}
			r.Header["User-Agent"] = []string{evil}
			if w := httptest.NewRecorder(); true {
				h.ServeHTTP(w, r)
			}
			out := buf.String()
			if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
				t.Fatalf("the request produced more than one line: %q", out)
			}
			if strings.ContainsAny(strings.TrimSuffix(out, "\n"), "\r\x1b") {
				t.Fatalf("a control character reached the log unescaped: %q", out)
			}
			if format == "json" {
				line := oneAccess(t, &buf)
				if _, ok := line["forged"]; ok {
					t.Fatalf("a client added a field: %v", line)
				}
				want := "/" + strings.ToValidUTF8(evil, "\ufffd")
				if line["path"] != want {
					t.Fatalf("path %q, want %q", line["path"], want)
				}
			}
		})
	}

	// A long value is cut at a character boundary at or below its limit.
	c := newChain(t, nil, okHandler)
	r := httptest.NewRequest("GET", "/", nil)
	r.URL.Path = "/" + strings.Repeat("é", 2048)
	r.Host = strings.Repeat("h", 4096)
	r.Method = strings.Repeat("M", 64)
	r.Header.Set("Origin", "https://"+strings.Repeat("o", 4096))
	c.do(r)
	line := oneAccess(t, c.logs)
	path, _ := line["path"].(string)
	if len(path) != 255 || !utf8.ValidString(path) || path != "/"+strings.Repeat("é", 127) {
		t.Errorf("path is %d bytes, valid %v", len(path), utf8.ValidString(path))
	}
	for field, limit := range map[string]int{"host": accessMaxHost, "method": accessMaxMethod, "origin": accessMaxOrigin} {
		if v, _ := line[field].(string); len(v) != limit {
			t.Errorf("%s is %d bytes, want %d", field, len(v), limit)
		}
	}
}

func TestCutUTF8(t *testing.T) {
	tests := []struct {
		in    string
		limit int
		want  string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"", 0, ""},
		{"abc", 0, ""},
		{"aé", 2, "a"},
		{"a€b", 3, "a"},
		{"a€b", 4, "a€"},
		{"a😀b", 4, "a"},
		{"a😀b", 5, "a😀"},
		{"\xff\xff\xff\xff", 2, "\xff\xff"},
		{"\x80\x80\x80\x80\x80\x80\x80\x80", 6, "\x80\x80\x80\x80\x80\x80"},
	}
	for _, tc := range tests {
		if got := cutUTF8(tc.in, tc.limit); got != tc.want {
			t.Errorf("cutUTF8(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}
}

// ---- panics and aborts ----

func TestAccessLogPanics(t *testing.T) {
	// Nothing written yet: recoverer answers 500 internal.
	c := newChain(t, nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	if w := c.do(httptest.NewRequest("GET", "/x", nil)); w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", w.Code)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"level": "WARN", "status": 500, "error": "internal", "panic": true, "aborted": nil})

	// After the status was written the line keeps that status.
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "part")
		panic("late")
	}))
	c.do(httptest.NewRequest("GET", "/x", nil))
	wantFields(t, oneAccess(t, c.logs), map[string]any{"level": "WARN", "status": 202, "error": nil, "panic": true, "bytes_out": 4})

	// http.ErrAbortHandler is logged and re-raised, with the status so far.
	for _, written := range []bool{false, true} {
		c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if written {
				w.WriteHeader(http.StatusOK)
			}
			panic(http.ErrAbortHandler)
		}))
		func() {
			defer func() {
				if p := recover(); p != http.ErrAbortHandler {
					t.Fatalf("recovered %v, want http.ErrAbortHandler re-raised", p)
				}
			}()
			c.do(httptest.NewRequest("GET", "/x", nil))
		}()
		status := 0
		if written {
			status = 200
		}
		wantFields(t, oneAccess(t, c.logs), map[string]any{"level": "INFO", "status": status, "aborted": true, "panic": nil})
	}

	// A real route: the readiness probe panics inside the store.
	e := accessEnv(t, func(c *config.Config, s *fakeStore) { c.AccessLogSkip = nil; s.panicPing = true })
	e.do(httptest.NewRequest("GET", "/readyz", nil))
	lines := accessLines(t, e.logs)
	if len(lines) != 1 {
		t.Fatalf("%d access lines: %s", len(lines), e.logs.String())
	}
	wantFields(t, lines[0], map[string]any{"route": "readyz", "status": 500, "panic": true, "level": "WARN"})
	if !strings.Contains(e.logs.String(), `"msg":"server: handler panic"`) {
		t.Fatal("recoverer's own line is missing")
	}
}

func TestAccessLogClientAbort(t *testing.T) {
	c := newChain(t, nil, okHandler)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.do(httptest.NewRequest("GET", "/x", nil).WithContext(ctx))
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "aborted": true})
	// In the errors mode an aborted 200 is still written.
	c = newChain(t, func(c *config.Config) { c.AccessLog, c.AccessLogSampleRate = "errors", 0 }, okHandler)
	c.do(httptest.NewRequest("GET", "/x", nil).WithContext(ctx))
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "aborted": true, "sample_rate": nil})
	if c.draws != 0 {
		t.Fatalf("%d sample draws for an aborted request", c.draws)
	}
}

// ---- the response writer ----

// bareWriter has only the three methods of http.ResponseWriter.
type bareWriter struct{ w http.ResponseWriter }

func (b bareWriter) Header() http.Header         { return b.w.Header() }
func (b bareWriter) Write(p []byte) (int, error) { return b.w.Write(p) }
func (b bareWriter) WriteHeader(code int)        { b.w.WriteHeader(code) }

func TestAccessLogWriter(t *testing.T) {
	var flushErr, deadlineErr, duplexErr error
	var isFlusher bool
	c := newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rc := http.NewResponseController(w)
		_, _ = io.WriteString(w, "first")
		flushErr = rc.Flush()
		deadlineErr = rc.SetWriteDeadline(time.Now().Add(time.Minute))
		duplexErr = rc.EnableFullDuplex()
		if f, ok := w.(http.Flusher); ok {
			isFlusher = true
			f.Flush()
		}
		_, _ = io.WriteString(w, "second")
	}))
	srv := httptest.NewServer(c.h)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/x", "text/plain", strings.NewReader("twelve bytes"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "firstsecond" {
		t.Fatalf("body %q", body)
	}
	if flushErr != nil || deadlineErr != nil || duplexErr != nil || !isFlusher {
		t.Fatalf("Flush %v, SetWriteDeadline %v, EnableFullDuplex %v, http.Flusher %v", flushErr, deadlineErr, duplexErr, isFlusher)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "bytes_in": 12, "bytes_out": 11, "proto": "HTTP/1.1"})

	// Over a writer that cannot flush, the controller still says so.
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flushErr = http.NewResponseController(w).Flush()
		w.(http.Flusher).Flush() // must not panic
	}))
	c.h.ServeHTTP(bareWriter{httptest.NewRecorder()}, httptest.NewRequest("GET", "/x", nil))
	if !errors.Is(flushErr, http.ErrNotSupported) {
		t.Fatalf("Flush over a writer without it: %v, want http.ErrNotSupported", flushErr)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "bytes_out": 0})

	// A handler that writes nothing is a 200 with no bytes.
	c = newChain(t, nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	c.do(httptest.NewRequest("GET", "/x", nil))
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "bytes_out": 0, "bytes_in": 0})

	// http.ServeContent copies through Write, so every byte is counted.
	data := bytes.Repeat([]byte("0123456789abcdef"), 8192)
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "blob.bin", time.Time{}, bytes.NewReader(data))
	}))
	if w := c.do(httptest.NewRequest("GET", "/x", nil)); w.Body.Len() != len(data) {
		t.Fatalf("served %d bytes", w.Body.Len())
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "bytes_out": len(data)})

	e := accessEnv(t, nil)
	w := e.do(httptest.NewRequest("GET", "/widget/v1/loader.js", nil))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "widget", "status": 200, "bytes_out": w.Body.Len()})

	// The first error code is kept when a second error body follows.
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "origin_not_allowed", "first")
		writeError(w, http.StatusInternalServerError, codeInternal, "second")
	}))
	c.do(httptest.NewRequest("GET", "/x", nil))
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 403, "error": "origin_not_allowed"})

	// The first status is kept when a handler sets a second one.
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	if w := c.do(httptest.NewRequest("GET", "/x", nil)); w.Code != http.StatusCreated {
		t.Fatalf("status %d", w.Code)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 201, "level": "INFO"})
}

// quietServer serves h over HTTP/1.1 and discards net/http's own log lines.
func quietServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// A flush sends the response header, as a 200 when the handler set no status.
// The recorders must know it: the line names the status the client received,
// and recoverer does not write a 500 body into a response that has begun.
func TestAccessLogFlushSendsTheStatus(t *testing.T) {
	get := func(c *chain) (int, string) {
		t.Helper()
		resp, err := http.Get(quietServer(t, c.h).URL + "/x")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	for _, viaController := range []bool{false, true} {
		c := newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if viaController {
				_ = http.NewResponseController(w).Flush()
			} else {
				w.(http.Flusher).Flush()
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "late")
		}))
		if code, body := get(c); code != http.StatusOK || body != "late" {
			t.Fatalf("the client received %d %q", code, body)
		}
		wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "level": "INFO", "bytes_out": 4, "error": nil})
	}

	// A panic after a flush: the response has begun, so no 500 body follows.
	c := newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		panic("after the flush")
	}))
	before := metricValue(t, `nazr_requests_total{route="thumbmark",status="500"}`)
	if code, body := get(c); code != http.StatusOK || body != "" {
		t.Fatalf("the client received %d %q", code, body)
	}
	lines := accessLines(t, c.logs)
	if len(lines) != 1 {
		t.Fatalf("%d access lines: %s", len(lines), c.logs.String())
	}
	wantFields(t, lines[0], map[string]any{"status": 200, "level": "WARN", "panic": true, "error": nil, "bytes_out": 0})
	if d := metricValue(t, `nazr_requests_total{route="thumbmark",status="500"}`) - before; d != 1 {
		t.Fatalf("nazr_requests_total counts the panic as 500 %v times, want 1", d)
	}

	// Over a writer that cannot flush nothing was sent, so a later status is
	// still the first.
	c = newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	rr := httptest.NewRecorder()
	c.h.ServeHTTP(bareWriter{rr}, httptest.NewRequest("GET", "/x", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rr.Code)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 503, "level": "WARN"})
}

// A handler can take over the connection through http.ResponseController:
// the three wrappers reach the server's own writer through Unwrap.
func TestAccessLogHijackThroughTheChain(t *testing.T) {
	var hijackErr error
	c := newChain(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nc, rw, err := http.NewResponseController(w).Hijack()
		if hijackErr = err; err != nil {
			return
		}
		defer nc.Close()
		_, _ = rw.WriteString("HTTP/1.1 202 Accepted\r\nContent-Length: 2\r\nConnection: close\r\n\r\nhi")
		_ = rw.Flush()
	}))
	resp, err := http.Get(quietServer(t, c.h).URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if hijackErr != nil || resp.StatusCode != http.StatusAccepted || string(body) != "hi" {
		t.Fatalf("Hijack %v, status %d, body %q", hijackErr, resp.StatusCode, body)
	}
	// The line shows what went through the writer before the hijack: nothing.
	deadline := time.Now().Add(5 * time.Second)
	for len(accessLines(t, c.logs)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "bytes_out": 0, "aborted": nil})
}

// ---- HTTP/2 ----

func accessTestCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "nazr-test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestAccessLogHTTP2 runs the server as serve does in terminate mode: behind
// conn.Listen, with the HTTP/2 frame tee. It is the proof that the request
// log disturbs neither the tee nor the header-order queue.
func TestAccessLogHTTP2(t *testing.T) {
	e := accessEnv(t, nil)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.h, ConnContext: conn.ConnContext, ErrorLog: log.New(io.Discard, "", 0)}
	if err := conn.ConfigureServer(srv, 65536); err != nil {
		t.Fatal(err)
	}
	ln := conn.Listen(tcp, conn.Options{TLSConfig: &tls.Config{Certificates: []tls.Certificate{accessTestCert(t)}}, CaptureH2: true})
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close(); <-done })

	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}
	t.Cleanup(tr.CloseIdleConnections)
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "https://" + tcp.Addr().String()
	body := marshal(t, stockBody(t))
	var ids []string
	for range 3 {
		req, err := http.NewRequest("POST", base+"/thumbmark", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", chromeUA)
		req.Header.Set("x-api-key", e.key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
			t.Fatalf("status %d proto %s: %s", resp.StatusCode, resp.Proto, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		if fp, _ := path(out, "components", "h2", "fingerprint").(string); fp == "" {
			t.Fatalf("no h2 fingerprint with the request log on: %v", path(out, "components", "h2"))
		}
		order, _ := path(out, "components", "header", "order").([]any)
		if !slices.Contains(order, any("x-api-key")) || !slices.Contains(order, any("user-agent")) {
			t.Fatalf("header order %v lacks the request's headers", order)
		}
		if ja4, _ := path(out, "components", "tls", "ja4").(string); ja4 == "" {
			t.Fatalf("no JA4: %v", path(out, "components", "tls"))
		}
		ids = append(ids, resp.Header.Get("X-Request-Id"))
	}
	// The mux's own answer over HTTP/2 gets an id and a line too.
	resp, err := client.Post(base+"//thumbmark", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("X-Request-Id") == "" {
		t.Fatalf("unclean path over HTTP/2: status %d, id %q", resp.StatusCode, resp.Header.Get("X-Request-Id"))
	}
	ids = append(ids, resp.Header.Get("X-Request-Id"))

	lines := accessLines(t, e.logs)
	if len(lines) != 4 {
		t.Fatalf("%d access lines, want one per stream (4): %s", len(lines), e.logs.String())
	}
	for i, line := range lines {
		want := map[string]any{"proto": "HTTP/2.0", "request_id": ids[i], "status": 200, "route": "thumbmark",
			"bytes_in": len(body), "key_id": keyID, "aborted": nil,
			"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("127.0.0.1"), "salt")}
		if i == 3 {
			want["status"], want["route"], want["key_id"] = 307, "unrouted", nil
			delete(want, "bytes_in")
		}
		wantFields(t, line, want)
	}
}

// ---- single-use state ----

func TestAccessLogLeavesOrderAndEdge(t *testing.T) {
	// The header order: a request the mux answers itself, logged with its
	// address, takes nothing from the queue; the routed request after it on
	// the same connection still gets its capture.
	e := accessEnv(t, nil)
	holder := fullHolder(t)
	unrouted := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	unrouted.URL.Path = "//thumbmark"
	if w := e.do(unrouted.WithContext(WithHolder(unrouted.Context(), holder))); w.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status %d", w.Code)
	}
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "unrouted"})
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	w := e.do(r.WithContext(WithHolder(r.Context(), holder)))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	order, _ := path(decodeResp(t, w), "components", "header", "order").([]any)
	if len(order) != len(testHeaderOrder) || order[0] != "host" || order[len(order)-1] != "x-api-key" {
		t.Fatalf("header order %v, want the queued capture %v", order, testHeaderOrder)
	}

	// The edge check: evaluated once per routed request, and the handler
	// still sees a trusted request with the log on.
	e = accessEnv(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode = "proxied"
		withSecrets(edgeSecretA)(c)
	})
	series := func(label string) float64 { return metricValue(t, `nazr_edge_requests_total{trusted="`+label+`"}`) }
	trueBefore, falseBefore := series("true"), series("false")
	req := edgeReq(t, e)
	req.Header.Set(edgeSecretHeader, edgeSecretA)
	w = e.do(req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := path(decodeResp(t, w), "components", "tls", "ja4"); got != edgeJA4 {
		t.Fatalf("the handler did not use the edge's JA4: %v", got)
	}
	if len(e.store.events) != 1 || e.store.events[0].EdgeTrusted == nil || !*e.store.events[0].EdgeTrusted {
		t.Fatalf("the event is not edge-trusted: %+v", e.store.events)
	}
	wantFields(t, oneAccess(t, e.logs), map[string]any{"edge": "true"})
	if d := series("true") - trueBefore; d != 1 {
		t.Fatalf("nazr_edge_requests_total{trusted=true} rose by %v for one routed request", d)
	}
	// An unrouted request is evaluated for its line and not counted.
	un := edgeReq(t, e)
	un.URL.Path = "//thumbmark"
	un.Header.Set(edgeSecretHeader, edgeSecretA)
	e.do(un)
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "unrouted", "edge": "true",
		"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("192.0.2.9"), "salt")})
	un = edgeReq(t, e)
	un.URL.Path = "//thumbmark"
	e.do(un)
	wantFields(t, oneAccess(t, e.logs), map[string]any{"route": "unrouted", "edge": "false",
		"client_ip_hash": ipintel.Identifier(netip.MustParseAddr("203.0.113.42"), "salt")})
	if dt, df := series("true")-trueBefore, series("false")-falseBefore; dt != 1 || df != 0 {
		t.Fatalf("unrouted requests were counted in nazr_edge_requests_total: true +%v, false +%v", dt, df)
	}
}

// ---- modes, sampling, level ----

func TestAccessLogModes(t *testing.T) {
	// off: no middleware, no record, no line; the id is still set.
	e := accessEnv(t, func(c *config.Config, _ *fakeStore) { c.AccessLog = "off" })
	for _, target := range []string{"/", "/nope", "/healthz"} {
		if w := e.do(httptest.NewRequest("GET", target, nil)); w.Header().Get("X-Request-Id") == "" {
			t.Errorf("%s: no X-Request-Id with the log off", target)
		}
	}
	w := e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t))))
	if w.Code != http.StatusOK || decodeResp(t, w)["requestId"] != w.Header().Get("X-Request-Id") {
		t.Fatalf("log off: status %d, requestId %v, header %q", w.Code, decodeResp(t, w)["requestId"], w.Header().Get("X-Request-Id"))
	}
	if e.logs.String() != "" {
		t.Fatalf("log off, but: %s", e.logs.String())
	}
	// A zero Config is off too.
	var seen *accessRecord
	var wrapped bool
	s := &server{edgeCfg: newEdgeConfig(config.Config{}), Deps: Deps{Logger: slog.New(slog.NewJSONHandler(e.logs, nil))}}
	if accessLogOn(s.Cfg) {
		t.Fatal("a zero Config turns the request log on")
	}
	s.requestID(s.route("x", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = accessFrom(r.Context())
		_, wrapped = w.(interface{ NoteErrorCode(string) })
		noteKey(r, &store.APIKey{ID: keyID}) // the setters do nothing without a record
		notePanic(r)
		writeError(w, http.StatusTeapot, codeBadRequest, "x")
	}))).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	if seen != nil || wrapped || e.logs.String() != "" {
		t.Fatalf("log off: record %v, access writer %v, output %q", seen, wrapped, e.logs.String())
	}

	// errors: only status 400 and above.
	e = accessEnv(t, func(c *config.Config, _ *fakeStore) { c.AccessLog = "errors"; c.AccessLogSkip = nil })
	e.do(httptest.NewRequest("GET", "/healthz", nil))
	e.do(httptest.NewRequest("OPTIONS", "/thumbmark", nil))
	e.do(httptest.NewRequest("POST", "//thumbmark", nil)) // 307
	if e.logs.String() != "" {
		t.Fatalf("errors mode logged a success: %s", e.logs.String())
	}
	e.do(httptest.NewRequest("GET", "/nope", nil))
	wantFields(t, oneAccess(t, e.logs), map[string]any{"status": 404})
}

func TestAccessLogSampling(t *testing.T) {
	get := func(c *chain) { c.do(httptest.NewRequest("GET", "/x", nil)) }
	// Rate 1: every line, no draw, no sample_rate.
	c := newChain(t, nil, okHandler)
	get(c)
	wantFields(t, oneAccess(t, c.logs), map[string]any{"sample_rate": nil})
	if c.draws != 0 {
		t.Fatalf("%d draws at rate 1", c.draws)
	}
	// Rate 0.5 follows the injected draw.
	c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0.5 }, okHandler)
	c.rand = 0.5 // not below the rate: dropped
	get(c)
	if c.logs.String() != "" || c.draws != 1 {
		t.Fatalf("draw 0.5 at rate 0.5: %d draws, output %q", c.draws, c.logs.String())
	}
	c.rand = 0.49
	get(c)
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 200, "sample_rate": 0.5})
	if c.draws != 2 {
		t.Fatalf("%d draws, want 2", c.draws)
	}
	// A failure is always written, without a draw and without sample_rate.
	for _, code := range []int{400, 404, 429, 500} {
		c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0.5 }, statusHandler(code))
		c.rand = 0.99
		get(c)
		wantFields(t, oneAccess(t, c.logs), map[string]any{"status": code, "sample_rate": nil})
		if c.draws != 0 {
			t.Fatalf("status %d: %d draws", code, c.draws)
		}
	}
	// A redirect is below 400 and is sampled.
	c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0.5 }, statusHandler(http.StatusFound))
	c.rand = 0.9
	get(c)
	if c.logs.String() != "" {
		t.Fatalf("a 302 escaped sampling: %s", c.logs.String())
	}
	// Rate 0: failures only.
	c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0 }, okHandler)
	c.rand = 0
	get(c)
	if c.logs.String() != "" || c.draws != 0 {
		t.Fatalf("rate 0: %d draws, output %q; want a success dropped without a draw", c.draws, c.logs.String())
	}
	c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0 }, statusHandler(403))
	get(c)
	wantFields(t, oneAccess(t, c.logs), map[string]any{"status": 403, "sample_rate": nil})
	// A skipped route makes no draw.
	c = newChain(t, func(c *config.Config) { c.AccessLogSampleRate = 0.5; c.AccessLogSkip = []string{"thumbmark"} }, okHandler)
	get(c)
	if c.draws != 0 || c.logs.String() != "" {
		t.Fatalf("skipped route: %d draws, output %q", c.draws, c.logs.String())
	}
}

// countingHandler counts the records that reach a slog handler.
type countingHandler struct {
	slog.Handler
	n *int
}

func (c countingHandler) Handle(ctx context.Context, r slog.Record) error {
	*c.n++
	return c.Handler.Handle(ctx, r)
}

func TestAccessLogLevel(t *testing.T) {
	for code, level := range map[int]string{200: "INFO", 204: "INFO", 307: "INFO", 404: "INFO", 429: "INFO", 499: "INFO",
		500: "WARN", 503: "WARN"} {
		c := newChain(t, nil, statusHandler(code))
		c.do(httptest.NewRequest("GET", "/x", nil))
		wantFields(t, oneAccess(t, c.logs), map[string]any{"status": code, "level": level})
	}
	// With the logger at warn, a 200 builds no record at all.
	var buf syncBuffer
	n := 0
	logger := slog.New(countingHandler{slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}), &n})
	cfg := defaultConfig(t)
	cfg.AccessLogSkip = nil
	h := New(Deps{Cfg: cfg, Store: &fakeStore{pingErr: errBoom}, Logger: logger})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/nope", nil))
	if n != 0 || buf.String() != "" {
		t.Fatalf("%d records below warn reached the handler: %s", n, buf.String())
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/readyz", nil))
	lines := accessLines(t, &buf)
	if len(lines) != 1 {
		t.Fatalf("503 at warn: %s", buf.String())
	}
	wantFields(t, lines[0], map[string]any{"status": 503, "level": "WARN", "route": "readyz"})

	// Nothing is computed for a line the level excludes. The edge check of an
	// unrouted request is visible from outside, because it removes the secret
	// header: it runs when the line is written and not when the level drops it.
	for _, level := range []slog.Level{slog.LevelInfo, slog.LevelWarn} {
		buf.reset()
		cfg := defaultConfig(t)
		cfg.TLSMode = "proxied"
		withSecrets(edgeSecretA)(&cfg)
		h := New(Deps{Cfg: cfg, Store: newFakeStore(), Logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level}))})
		r := httptest.NewRequest("POST", "//thumbmark", nil)
		r.Header.Set(edgeSecretHeader, edgeSecretA)
		if w := httptest.NewRecorder(); true {
			h.ServeHTTP(w, r)
			if w.Code != http.StatusTemporaryRedirect {
				t.Fatalf("status %d", w.Code)
			}
		}
		evaluated := r.Header.Get(edgeSecretHeader) == ""
		if written := len(accessLines(t, &buf)) == 1; written != (level == slog.LevelInfo) || evaluated != written {
			t.Fatalf("level %v: line written %v, edge check evaluated %v", level, written, evaluated)
		}
	}
}

// ---- the metrics ----

func TestAccessLogAgreesWithRequestMetric(t *testing.T) {
	e := accessEnv(t, func(c *config.Config, s *fakeStore) { c.AccessLogSkip = nil; c.AdminToken = "admin-token-admin-token" })
	type pair struct{ route, status string }
	series := func(p pair) string { return `nazr_requests_total{route="` + p.route + `",status="` + p.status + `"}` }
	candidates := []pair{{"thumbmark", "200"}, {"thumbmark", "403"}, {"thumbmark", "400"}, {"preflight", "204"}, {"not_found", "404"},
		{"healthz", "200"}, {"readyz", "200"}, {"root", "200"}, {"admin", "403"}, {"admin", "200"}, {"widget", "200"},
		{"widget", "403"}, {"widget", "404"}, {"beacon", "204"}, {"log", "204"}, {"widget_jwks", "200"}, {"widget_siteverify", "401"},
		{"widget_siteverify", "400"}}
	before := map[pair]float64{}
	for _, p := range candidates {
		before[p] = metricValue(t, series(p))
	}
	admin := httptest.NewRequest("GET", "/admin/keys", nil)
	admin.Header.Set("Authorization", "Bearer admin-token-admin-token")
	reqs := []*http.Request{
		thumbmarkReq(t, e.key, marshal(t, stockBody(t))),
		thumbmarkReq(t, e.key, marshal(t, stockBody(t))),
		thumbmarkReq(t, "", []byte("{}")),
		thumbmarkReq(t, e.key, []byte("not json")),
		httptest.NewRequest("OPTIONS", "/thumbmark", nil),
		httptest.NewRequest("OPTIONS", "/beacon", nil),
		httptest.NewRequest("GET", "/nope", nil),
		httptest.NewRequest("DELETE", "/thumbmark", nil),
		httptest.NewRequest("GET", "/healthz", nil),
		httptest.NewRequest("GET", "/readyz", nil),
		httptest.NewRequest("GET", "/", nil),
		httptest.NewRequest("GET", "/admin/keys", nil),
		admin,
		httptest.NewRequest("GET", "/widget/v1/loader.js", nil),
		httptest.NewRequest("GET", "/widget/v1/frame", nil),
		httptest.NewRequest("GET", "/widget/v1/frame?k="+e.key, nil),
		httptest.NewRequest("GET", "/widget/v1/missing.js", nil),
		httptest.NewRequest("POST", "/beacon", strings.NewReader("{}")),
		httptest.NewRequest("POST", "/log", strings.NewReader("{}")),
		httptest.NewRequest("GET", "/widget/v1/jwks.json", nil),
		svReq(`{"secret":"nope","token":"x"}`),
		svReq(`not json`),
	}
	for _, r := range reqs {
		e.do(r)
	}
	lines := accessLines(t, e.logs)
	if len(lines) != len(reqs) {
		t.Fatalf("%d lines for %d requests", len(lines), len(reqs))
	}
	got := map[pair]float64{}
	for _, l := range lines {
		p := pair{l["route"].(string), fmt.Sprint(l["status"])}
		if !slices.Contains(candidates, p) {
			t.Fatalf("line with (%s, %s) is not among the pairs the test compares; add it", p.route, p.status)
		}
		got[p]++
	}
	for _, p := range candidates {
		if delta := metricValue(t, series(p)) - before[p]; delta != got[p] {
			t.Errorf("(%s, %s): %v lines, nazr_requests_total rose by %v", p.route, p.status, got[p], delta)
		}
	}
}

// TestAccessLogRouteNames holds config.AccessLogRoutes, which validates
// NAZR_ACCESS_LOG_SKIP, to the names server.go gives its routes.
func TestAccessLogRouteNames(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	ms := regexp.MustCompile(`s\.route\("([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if n := strings.Count(string(src), "s.route("); n != len(ms) || n == 0 {
		t.Fatalf("server.go has %d s.route calls, %d read", n, len(ms))
	}
	names := []string{config.AccessLogUnrouted}
	for _, m := range ms {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	want := slices.Clone(config.AccessLogRoutes)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("server.go routes plus unrouted: %v\nconfig.AccessLogRoutes:          %v", names, want)
	}
}

// ---- the auth middleware's own lines ----

func TestAuthLinesUseTheServerLogger(t *testing.T) {
	e := accessEnv(t, func(_ *config.Config, s *fakeStore) { s.touchErr = errBoom })
	w := e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t))))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var found bool
	for line := range strings.Lines(e.logs.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", line, err)
		}
		if m["msg"] == "auth: touch key failed" {
			found = true
			wantFields(t, m, map[string]any{"level": "WARN", "request_id": w.Header().Get("X-Request-Id")})
		}
	}
	if !found {
		t.Fatalf("the middleware's line is not in the server's log: %s", e.logs.String())
	}

	e = accessEnv(t, func(_ *config.Config, s *fakeStore) { s.findErr = errBoom })
	w = e.do(thumbmarkReq(t, e.key, []byte("{}")))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", w.Code)
	}
	out := e.logs.String()
	if !strings.Contains(out, `"msg":"auth: key lookup failed"`) || strings.Count(out, w.Header().Get("X-Request-Id")) != 2 {
		t.Fatalf("lookup failure: want the middleware's line and the access line with one request id: %s", out)
	}
	wantFields(t, accessLines(t, e.logs)[0], map[string]any{"status": 503, "error": "store_unavailable", "level": "WARN", "key_id": nil})
}
