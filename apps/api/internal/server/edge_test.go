package server

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
)

const (
	edgeSecretHeader = "x-origin-verify"
	edgeSecretA      = "edge-edge-edge-edge-1"
	edgeSecretB      = "edge-edge-edge-edge-2"
	edgeJA4          = "t13d1516h2_8daaf6152771_02713d6af862"
)

// proxiedEnv is newEnv in proxied mode. The mutators run after config.Load,
// so they set fields directly and no preset is applied.
func proxiedEnv(t *testing.T, muts ...func(c *config.Config)) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode = "proxied"
		for _, m := range muts {
			m(c)
		}
	})
}

func withSecrets(vals ...string) func(c *config.Config) {
	return func(c *config.Config) { c.ProxySecretHeader, c.ProxySecret = edgeSecretHeader, vals }
}

func withPeers(c *config.Config) { c.TrustedProxies = []string{"10.0.0.0/8"} }

// edgeReq is a /thumbmark request from 203.0.113.42:5555 that carries the
// legacy edge headers: a JA4 and a client IP.
func edgeReq(t *testing.T, e *env) *http.Request {
	t.Helper()
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set("x-ja4", edgeJA4)
	r.Header.Set("X-Forwarded-For", "192.0.2.9")
	return r
}

// metricValue returns one series' value from the /metrics output, 0 when absent.
// Counters are process-wide, so tests compare a value before and after.
func metricValue(t *testing.T, series string) float64 {
	t.Helper()
	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for line := range strings.Lines(w.Body.String()) {
		if rest, ok := strings.CutPrefix(line, series+" "); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
			if err != nil {
				t.Fatalf("%s: %v", series, err)
			}
			return v
		}
	}
	return 0
}

func TestEdgeTrust(t *testing.T) {
	two := withSecrets(edgeSecretA, edgeSecretB)
	send := func(vals ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[http.CanonicalHeaderKey(edgeSecretHeader)] = vals }
	}
	from := func(remote string, next func(*http.Request)) func(*http.Request) {
		return func(r *http.Request) {
			r.RemoteAddr = remote
			if next != nil {
				next(r)
			}
		}
	}
	claimed := &conn.Holder{RemoteAddr: netip.MustParseAddrPort("10.0.0.5:443"), PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	// The holder keeps the socket's address as accepted: mapped and zoned forms reach socketPeer unchanged.
	peerOf := func(addr string) *conn.Holder { return &conn.Holder{PeerAddr: netip.MustParseAddrPort(addr)} }
	yes, no := true, false
	type cfgs = []func(*config.Config)
	cases := []struct {
		name    string
		cfg     cfgs
		mod     func(*http.Request)
		holder  *conn.Holder
		trusted *bool  // want events.edge_trusted
		ip      string // want components.ip.address; "" for no ip component
		port    int    // want events.client_port
	}{
		{"forged: no secret header", cfgs{two}, nil, nil, &no, "203.0.113.42", 0},
		{"forged: wrong secret", cfgs{two}, send("edge-edge-edge-edge-9"), nil, &no, "203.0.113.42", 0},
		{"forged: a prefix of the secret", cfgs{two}, send(edgeSecretA[:16]), nil, &no, "203.0.113.42", 0},
		{"forged: right secret from outside the peer list", cfgs{two, withPeers}, send(edgeSecretA), nil, &no, "203.0.113.42", 0},
		{"forged: the secret header twice", cfgs{two}, send(edgeSecretA, edgeSecretA), nil, &no, "203.0.113.42", 0},
		{"forged: unparseable RemoteAddr with a peer list", cfgs{withPeers}, from("garbage", nil), nil, &no, "", 0},
		{"forged: PROXY protocol claims an address inside the list", cfgs{withPeers}, nil, claimed, &no, "203.0.113.42", 5555},
		{"trusted: first of two secrets", cfgs{two}, send(edgeSecretA), nil, &yes, "192.0.2.9", 0},
		{"trusted: second of two secrets", cfgs{two}, send(edgeSecretB), nil, &yes, "192.0.2.9", 0},
		{"trusted: secret only", cfgs{withSecrets(edgeSecretA)}, send(edgeSecretA), nil, &yes, "192.0.2.9", 0},
		{"trusted: peer only", cfgs{withPeers}, from("10.0.0.1:443", nil), nil, &yes, "192.0.2.9", 0},
		{"trusted: IPv4-mapped peer in an IPv4 list", cfgs{withPeers}, nil, peerOf("[::ffff:10.0.0.1]:4"), &yes, "192.0.2.9", 0},
		{"trusted: zoned peer in a list without zones", cfgs{func(c *config.Config) { c.TrustedProxies = []string{"fe80::1"} }}, nil, peerOf("[fe80::1%en0]:4"), &yes, "192.0.2.9", 0},
		{"trusted: peer and secret", cfgs{two, withPeers}, from("10.0.0.1:443", send(edgeSecretB)), nil, &yes, "192.0.2.9", 0},
		{"legacy: no check configured", nil, nil, nil, nil, "192.0.2.9", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := proxiedEnv(t, tc.cfg...)
			r := edgeReq(t, e)
			if tc.mod != nil {
				tc.mod(r)
			}
			if tc.holder != nil {
				r = r.WithContext(WithHolder(r.Context(), tc.holder))
			}
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: a request that fails the check is served, not rejected: %s", w.Code, w.Body.String())
			}
			resp, ev := decodeResp(t, w), e.store.events[0]
			honoured := tc.trusted == nil || *tc.trusted
			wantJA4 := ""
			if honoured {
				wantJA4 = edgeJA4
			}
			if tlsc, _ := path(resp, "components", "tls").(map[string]any); ev.JA4 != wantJA4 || (tlsc != nil) != honoured {
				t.Fatalf("event ja4 %q, tls component %v, edge headers honoured %v", ev.JA4, tlsc, honoured)
			}
			if got, _ := path(resp, "components", "ip", "address").(string); got != tc.ip {
				t.Fatalf("client address %q, want %q", got, tc.ip)
			}
			if (ev.EdgeTrusted == nil) != (tc.trusted == nil) || (tc.trusted != nil && *ev.EdgeTrusted != *tc.trusted) {
				t.Fatalf("edge_trusted %v, want %v", ev.EdgeTrusted, tc.trusted)
			}
			if ev.ClientPort != tc.port {
				t.Fatalf("client_port %d, want %d", ev.ClientPort, tc.port)
			}
		})
	}
}

// Spec section 17: only a deployment that sets none of the new variables keeps the JA4 read it always had.
func TestEdgeLegacy(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*config.Config)
		want bool
	}{
		{"no new variable", func(*config.Config) {}, true},
		{"NAZR_TRUSTED_PROXIES, which is not new", withPeers, true},
		{"NAZR_PROXY_PRESET", func(c *config.Config) { c.ProxyPreset = "cloudfront" }, false},
		{"NAZR_PROXY_SECRET_HEADER", func(c *config.Config) { c.ProxySecretHeader = edgeSecretHeader }, false},
		{"NAZR_PROXY_SECRET", func(c *config.Config) { c.ProxySecret = []string{edgeSecretA} }, false},
		{"NAZR_JA3_HEADER", func(c *config.Config) { c.JA3Header = "x-ja3" }, false},
		{"NAZR_HEADER_ORDER_HEADER", func(c *config.Config) { c.HeaderOrderHeader = "x-viewer-order" }, false},
		{"NAZR_HEADER_COUNT_HEADER", func(c *config.Config) { c.HeaderCountHeader = "x-viewer-count" }, false},
		{"NAZR_CLIENT_ADDR_HEADER", func(c *config.Config) { c.ClientAddrHeader = "x-client-addr" }, false},
		{"NAZR_EDGE_TLS_HEADER", func(c *config.Config) { c.EdgeTLSHeader = "x-edge-tls" }, false},
		{"NAZR_PROXY_STRIP_HEADERS", func(c *config.Config) { c.ProxyStripHeaders = []string{"via"} }, false},
		{"NAZR_PROXY_HASH_TLS", func(c *config.Config) { c.ProxyHashTLS = false }, false},
	} {
		cfg := defaultConfig(t)
		cfg.TLSMode = "proxied"
		tc.set(&cfg)
		if got := newEdgeConfig(cfg).legacy; got != tc.want {
			t.Errorf("%s: legacy %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEdgeInactiveOutsideProxiedMode(t *testing.T) {
	before := metricValue(t, `nazr_edge_requests_total{trusted="false"}`)
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { withSecrets(edgeSecretA)(c); withPeers(c) }) // terminate mode
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set(edgeSecretHeader, "edge-edge-edge-edge-9")
	w := e.do(r.WithContext(WithHolder(r.Context(), fullHolder(t))))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	ev := e.store.events[0]
	if ev.EdgeTrusted != nil || ev.ClientPort != 5555 || ev.JA4 == "" {
		t.Fatalf("terminate mode: edge_trusted %v, client_port %d, ja4 %q", ev.EdgeTrusted, ev.ClientPort, ev.JA4)
	}
	if after := metricValue(t, `nazr_edge_requests_total{trusted="false"}`); after != before {
		t.Fatalf("edge counter moved outside proxied mode: %v to %v", before, after)
	}
}

func TestEdgeRequestsCounter(t *testing.T) {
	val := func(l string) float64 { return metricValue(t, `nazr_edge_requests_total{trusted="`+l+`"}`) }
	yes, no, unchecked := val("true"), val("false"), val("unchecked")
	e := proxiedEnv(t, withSecrets(edgeSecretA))
	r := edgeReq(t, e)
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	e.do(r)
	e.do(edgeReq(t, e))
	// Every route counts: a health check arrives without the secret by design and is served.
	if w := e.do(httptest.NewRequest(http.MethodGet, "/healthz", nil)); w.Code != http.StatusOK {
		t.Fatalf("healthz %d", w.Code)
	}
	legacy := proxiedEnv(t)
	legacy.do(edgeReq(t, legacy))
	if val("true") != yes+1 || val("false") != no+2 || val("unchecked") != unchecked+1 {
		t.Fatalf("true %v->%v false %v->%v unchecked %v->%v", yes, val("true"), no, val("false"), unchecked, val("unchecked"))
	}
}

func TestEdgeSecretHygiene(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode, c.StoreComponents = "proxied", true
		withSecrets(edgeSecretA)(c)
	})
	// The sniffed order of the edge's request names the secret header.
	h := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	h.PushOrder(http.MethodPost, append(slices.Clone(testHeaderOrder), edgeSecretHeader))
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	w := e.do(r.WithContext(WithHolder(r.Context(), h)))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	order, _ := path(decodeResp(t, w), "components", "header", "order").([]any)
	if len(order) != len(testHeaderOrder) || slices.Contains(order, any(edgeSecretHeader)) {
		t.Fatalf("header.order %v: want the sniffed order without the secret header", order)
	}
	for name, s := range map[string]string{"response": w.Body.String(), "stored components": string(e.store.events[0].Components), "log": e.logs.String()} {
		if strings.Contains(strings.ToLower(s), edgeSecretHeader) || strings.Contains(s, edgeSecretA) {
			t.Fatalf("%s carries the secret header or its value", name)
		}
	}

	// After the middleware the handler sees no secret header, trusted or not.
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	withSecrets(edgeSecretA)(&cfg)
	s := &server{Deps: Deps{Cfg: cfg}, edgeCfg: newEdgeConfig(cfg)}
	for _, v := range []string{edgeSecretA, "edge-edge-edge-edge-9"} {
		var seen []string
		var er *edgeResult
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen, er = r.Header.Values(edgeSecretHeader), s.edgeFor(r)
		})
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.Header.Set(edgeSecretHeader, v)
		s.edge(next).ServeHTTP(httptest.NewRecorder(), r)
		if len(seen) != 0 || er == nil || er.trusted != (v == edgeSecretA) {
			t.Fatalf("secret %q: header still present %v, result %+v", v, seen, er)
		}
	}
}

func TestSecretOnlyLeavesThumbmarkUnchanged(t *testing.T) {
	run := func(e *env, secret bool, sniffed []string) string {
		r := edgeReq(t, e)
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if sniffed != nil {
			h := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
			h.PushOrder(http.MethodPost, sniffed)
			r = r.WithContext(WithHolder(r.Context(), h))
		}
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w)["thumbmark"].(string)
	}
	legacyOrder := append(slices.Clone(testHeaderOrder), "x-ja4", "x-forwarded-for")
	for _, sniffed := range [][]string{nil, legacyOrder} {
		withSecret := sniffed
		if sniffed != nil {
			withSecret = append(slices.Clone(sniffed), edgeSecretHeader)
		}
		a := run(proxiedEnv(t), false, sniffed)
		b := run(proxiedEnv(t, withSecrets(edgeSecretA)), true, withSecret)
		if a != b {
			t.Fatalf("sniffed %v: thumbmark %s without the secret, %s with it", sniffed != nil, a, b)
		}
	}
}

func TestStripSet(t *testing.T) {
	s := newStripSet([]string{"Via", " x-forwarded-* ", "", "cloudfront-*"})
	for name, want := range map[string]bool{"via": true, "VIA": true, "X-Forwarded-For": true, "x-forwarded-": true,
		"CloudFront-Viewer-TLS": true, "viaduct": false, "x-forward": false, "accept": false, "": false} {
		if s.has(name) != want {
			t.Errorf("has(%q) = %v, want %v", name, !want, want)
		}
	}
	if newStripSet(nil).has("via") {
		t.Error("an empty set matches nothing")
	}
}

func TestBeaconUntrustedNotRecorded(t *testing.T) {
	e := proxiedEnv(t, withSecrets(edgeSecretA))
	send := func(secret ...string) {
		body := `{"ua":"` + chromeUA + `","thumbmark":"abc","ja4":"t13d_body"}`
		r := httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(body))
		r.RemoteAddr = "198.51.100.7:1000"
		r.Header.Set("X-Forwarded-For", "192.0.2.1")
		r.Header.Set("x-ja4", edgeJA4)
		for _, v := range secret {
			r.Header.Set(edgeSecretHeader, v)
		}
		if w := e.do(r); w.Code != http.StatusNoContent {
			t.Fatalf("status %d", w.Code)
		}
	}
	// The claimed address made the event; the socket peer did not: nothing is recorded.
	seedEvent(e, "192.0.2.1", "abc", testNow)
	send()
	if len(e.store.obs) != 0 {
		t.Fatalf("an untrusted beacon was matched by its claimed address: %v", e.store.obs)
	}
	// With an event from the socket peer it is still not recorded: nothing vouches for the body's JA4.
	seedEvent(e, "198.51.100.7", "abc", testNow)
	send()
	if len(e.store.obs) != 0 {
		t.Fatalf("an untrusted beacon was recorded: %v", e.store.obs)
	}
	// The same beacon through the edge is recorded, with the edge's JA4 and the claimed address.
	send(edgeSecretA)
	if len(e.store.obs) != 1 || e.store.obs[0] != [2]string{edgeJA4, "chrome"} {
		t.Fatalf("trusted beacon: obs %v", e.store.obs)
	}
}

// Spec section 14: a caller that goes around the edge is rate limited as its socket peer on /log,
// whatever address it claims.
func TestLogUntrustedLimitedBySocketPeer(t *testing.T) {
	e := proxiedEnv(t, withSecrets(edgeSecretA), func(c *config.Config) { c.DefaultRateLimit = 1 })
	send := func(claimed string, secret bool) int {
		r := httptest.NewRequest(http.MethodPost, "/log", strings.NewReader(`{"thumbmark":"x"}`))
		r.RemoteAddr = "198.51.100.7:1000"
		r.Header.Set("X-Forwarded-For", claimed)
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		return e.do(r).Code
	}
	// Through the edge every claimed client has its own bucket.
	if a, b := send("192.0.2.1", true), send("192.0.2.2", true); a != http.StatusNoContent || b != http.StatusNoContent {
		t.Fatalf("trusted: %d then %d, want 204 twice", a, b)
	}
	// Around the edge a new claimed address does not buy a new bucket.
	if a, b := send("192.0.2.3", false), send("192.0.2.4", false); a != http.StatusNoContent || b != http.StatusTooManyRequests {
		t.Fatalf("untrusted: %d then %d, want 204 then 429", a, b)
	}
}
