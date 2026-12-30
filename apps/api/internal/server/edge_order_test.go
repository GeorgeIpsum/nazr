package server

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/httpfp"
)

// withOrder: one secret, an order header, a count header and a strip list.
func withOrder(c *config.Config) {
	withSecrets(edgeSecretA)(c)
	c.HeaderOrderHeader, c.HeaderCountHeader = "x-viewer-order", "x-viewer-count"
	c.ProxyStripHeaders = []string{"x-forwarded-*", "x-amzn-*", "via", "x-viewer-*"}
}

func TestEdgeOrder(t *testing.T) {
	// req has the headers Accept, User-Agent, Via and X-Forwarded-For, plus the edge headers asked for.
	req := func(secret bool, order []string, count ...string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "203.0.113.42:5555"
		for k, v := range map[string]string{"User-Agent": "ua", "Accept": "*/*", "Via": "1.1 edge", "X-Forwarded-For": "192.0.2.9"} {
			r.Header.Set(k, v)
		}
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if order != nil {
			r.Header[http.CanonicalHeaderKey("x-viewer-order")] = order
		}
		if count != nil {
			r.Header[http.CanonicalHeaderKey("x-viewer-count")] = count
		}
		return r
	}
	one := func(v string) []string { return []string{v} }
	noOrder := func(c *config.Config) { c.HeaderOrderHeader = "" } // the count header stays set and must be ignored
	viewer := []string{"host", "user-agent", "via", "accept"}
	fallback := []string{"Accept", "User-Agent"} // sorted canonical keys without the strip set
	sniffed := []string{"host", "x-forwarded-for", "user-agent", "via", edgeSecretHeader, "accept"}
	stripped := []string{"host", "user-agent", "accept"}
	bad := []string{"edge_order"}
	long := strings.Repeat("ab:", 2559) + "abc" // 7,680 characters, 2,560 names
	cases := []struct {
		name    string
		cfg     func(*config.Config)
		r       *http.Request
		sniffed []string
		names   []string // want er.order.Names
		source  string
		errs    []string
	}{
		// An order header is configured.
		{"reported order used as given, a viewer-sent via kept, the secret name removed", nil,
			req(true, one("Host:User-Agent:Via:Accept:X-Origin-Verify"), "5"), sniffed, viewer, "edge", nil},
		{"an HTTP/2 viewer reported in lowercase gives the same order", nil, req(true, one("host:user-agent:via:accept"), "4"), nil, viewer, "edge", nil},
		{"spaces and empty tokens are dropped before the count", nil, req(true, one(" Host : User-Agent ::Via:Accept:"), "4"), nil, viewer, "edge", nil},
		{"no count header configured", func(c *config.Config) { c.HeaderCountHeader = "" }, req(true, one("Host:User-Agent:Via:Accept")), nil, viewer, "edge", nil},
		{"count mismatch", nil, req(true, one("Host:User-Agent:Via:Accept"), "5"), nil, fallback, "fallback", bad},
		{"count header missing", nil, req(true, one("Host:User-Agent")), nil, fallback, "fallback", bad},
		{"count not a decimal integer", nil, req(true, one("Host:User-Agent"), "two"), nil, fallback, "fallback", bad},
		{"count with a sign", nil, req(true, one("Host:User-Agent:Via:Accept"), "+4"), nil, fallback, "fallback", bad},
		{"count header sent twice", nil, req(true, one("Host:User-Agent"), "2", "2"), nil, fallback, "fallback", bad},
		{"order header sent twice", nil, req(true, []string{"Host:Accept", "Host:Accept"}, "2"), nil, fallback, "fallback", bad},
		{"order value with no name", nil, req(true, one(" : "), "0"), nil, fallback, "fallback", bad},
		{"7,680 characters is truncated, whatever the count says", nil, req(true, one(long), "2560"), nil, fallback, "fallback", bad},
		{"order header absent on a trusted request: the fallback, and counted", nil, req(true, nil), sniffed, fallback, "fallback", bad},
		{"untrusted request: the reported order is ignored, the same fallback, and counted", nil, req(false, one("Host:Evil"), "2"), sniffed, fallback, "fallback", bad},
		{"untrusted request without the order header: the same", nil, req(false, nil), sniffed, fallback, "fallback", bad},
		// No order header is configured.
		{"sniffed order without the strip set", noOrder, req(true, nil), sniffed, stripped, "sniffed", nil},
		{"sniffed order, untrusted: stripped alike", noOrder, req(false, nil), sniffed, stripped, "sniffed", nil},
		{"no sniffed order: the stripped fallback", noOrder, req(true, nil), nil, fallback, "fallback", nil},
		{"stripping leaves nothing: an explicit empty order", noOrder, req(true, nil), []string{"via", "x-forwarded-for"}, []string{}, "sniffed", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultConfig(t)
			cfg.TLSMode = "proxied"
			withOrder(&cfg)
			if tc.cfg != nil {
				tc.cfg(&cfg)
			}
			er := newEdgeConfig(cfg).evaluate(tc.r, nil, tc.sniffed)
			if !er.order.Exact || !slices.Equal(er.order.Names, tc.names) || er.source != tc.source || !slices.Equal(er.errs, tc.errs) {
				t.Fatalf("order %+v source %q errs %v; want %v %q %v", er.order, er.source, er.errs, tc.names, tc.source, tc.errs)
			}
			if len(tc.names) == 0 {
				if o := httpfp.Component(tc.r, er.order)["order"].([]string); o == nil || len(o) != 0 {
					t.Fatalf("header.order %#v, want an empty list and no fallback", o)
				}
			}
		})
	}

	// One character under the limit, with the right count, is not truncated.
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	withOrder(&cfg)
	if er := newEdgeConfig(cfg).evaluate(req(true, one(long[:7679]), "2560"), nil, nil); er.source != "edge" || len(er.order.Names) != 2560 || len(er.errs) != 0 {
		t.Fatalf("7,679 characters: source %q, %d names, errs %v", er.source, len(er.order.Names), er.errs)
	}
}

// The names of the configured order and count headers are stripped without
// being listed, so the sorted fallback does not depend on which of them arrived.
func TestEdgeOrderHeaderNamesAlwaysStripped(t *testing.T) {
	req := func(order, count string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "203.0.113.42:5555"
		r.Header.Set("User-Agent", "ua")
		r.Header.Set("Accept", "*/*")
		r.Header.Set(edgeSecretHeader, edgeSecretA)
		if order != "" {
			r.Header.Set("x-viewer-order", order)
		}
		if count != "" {
			r.Header.Set("x-viewer-count", count)
		}
		return r
	}
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	withOrder(&cfg)
	cfg.ProxyStripHeaders = nil // nothing listed by the operator
	ec := newEdgeConfig(cfg)
	want := []string{"Accept", "User-Agent"}
	for name, r := range map[string]*http.Request{
		"both absent":    req("", ""),
		"count mismatch": req("Host:Accept", "5"),
		"count absent":   req("Host:Accept", ""),
		"order absent":   req("", "2"),
	} {
		if er := ec.evaluate(r, nil, nil); er.source != "fallback" || !slices.Equal(er.order.Names, want) {
			t.Fatalf("%s: source %q order %v, want fallback %v", name, er.source, er.order.Names, want)
		}
	}

	// The count header's name is stripped from a sniffed order when only it is configured.
	cfg.HeaderOrderHeader = ""
	sniffed := []string{"host", "x-viewer-count", "user-agent", "accept"}
	if er := newEdgeConfig(cfg).evaluate(req("", "3"), nil, sniffed); er.source != "sniffed" || !slices.Equal(er.order.Names, []string{"host", "user-agent", "accept"}) {
		t.Fatalf("sniffed: source %q order %v", er.source, er.order.Names)
	}
}

// With no strip list, no secret and no order header, proxied mode gives today's order byte for byte.
func TestEdgeOrderLegacyUnchanged(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	ec := newEdgeConfig(cfg)
	for _, sniffed := range [][]string{nil, {}, {":method", "host", "", "x-forwarded-for", "user-agent", "x-ja4"}, {":method", ":path"}} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("User-Agent", "ua")
		r.Header.Set("X-Forwarded-For", "192.0.2.9")
		r.Header.Set("x-ja4", edgeJA4)
		today := httpfp.Component(r, httpfp.Order{Names: sniffed})["order"].([]string)
		er := ec.evaluate(r, nil, sniffed)
		if got := httpfp.Component(r, er.order)["order"].([]string); !slices.Equal(got, today) || (got == nil) != (today == nil) {
			t.Fatalf("sniffed %#v: order %#v, today %#v", sniffed, got, today)
		}
	}
	// Outside proxied mode the sniffed order passes through untouched and has no source.
	cfg.TLSMode = "plain"
	withOrder(&cfg)
	if er := newEdgeConfig(cfg).evaluate(httptest.NewRequest(http.MethodGet, "/", nil), nil, []string{"via", "host"}); er.order.Exact ||
		!slices.Equal(er.order.Names, []string{"via", "host"}) || er.source != "" {
		t.Fatalf("plain mode: %+v source %q", er.order, er.source)
	}
}

func TestEdgeOrderInResponse(t *testing.T) {
	src := func(s string) float64 { return metricValue(t, `nazr_edge_header_order_total{source="`+s+`"}`) }
	orderErrs := func() float64 { return metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_order"}`) }
	post := func(e *env, mod func(*http.Request)) []any {
		r := edgeReq(t, e)
		r.Header.Set(edgeSecretHeader, edgeSecretA)
		mod(r)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		o, _ := path(decodeResp(t, w), "components", "header", "order").([]any)
		return o
	}
	e := proxiedEnv(t, withOrder)
	edge, fb, errs := src("edge"), src("fallback"), orderErrs()

	got := post(e, func(r *http.Request) {
		r.Header.Set("x-viewer-order", "Host:Content-Length:User-Agent:Via:Accept")
		r.Header.Set("x-viewer-count", "5")
	})
	if want := []any{"host", "content-length", "user-agent", "via", "accept"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("header.order %v, want the reported order %v", got, want)
	}
	// A mismatch falls back to the sorted names of the request without the strip set, and is counted.
	got = post(e, func(r *http.Request) {
		r.Header.Set("x-viewer-order", "Host:User-Agent")
		r.Header.Set("x-viewer-count", "9")
	})
	want := []any{"accept", "accept-encoding", "accept-language", "authorization", "content-type", "user-agent", "x-api-key", "x-ja4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback header.order %v, want %v", got, want)
	}
	if src("edge") != edge+1 || src("fallback") != fb+1 || orderErrs() != errs+1 {
		t.Fatalf("edge %v->%v fallback %v->%v edge_order %v->%v", edge, src("edge"), fb, src("fallback"), errs, orderErrs())
	}
	// A request that fails the edge check takes the same fallback, whatever order it claims, and is
	// counted under edge_order like every other "configured but unusable" case (spec section 8.5).
	got = post(e, func(r *http.Request) {
		r.Header.Del(edgeSecretHeader)
		r.Header.Set("x-viewer-order", "Host:User-Agent")
		r.Header.Set("x-viewer-count", "2")
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("untrusted header.order %v, want the fallback %v", got, want)
	}
	if src("edge") != edge+1 || src("fallback") != fb+2 || orderErrs() != errs+2 {
		t.Fatalf("untrusted: edge %v->%v fallback %v->%v edge_order %v->%v", edge, src("edge"), fb, src("fallback"), errs, orderErrs())
	}
	// Routes that build no header component count neither an order source nor edge_order.
	e.do(httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if src("edge") != edge+1 || src("fallback") != fb+2 || orderErrs() != errs+2 {
		t.Fatal("a health check counted a header order source or edge_order")
	}
}

// Spec section 3: a change to the set of headers an edge adds does not change any thumbmark.
func TestEdgeAddedHeadersDoNotChangeThumbmark(t *testing.T) {
	sources := []string{"edge", "fallback", "sniffed"}
	counts := func() (out []float64) {
		for _, s := range sources {
			out = append(out, metricValue(t, `nazr_edge_header_order_total{source="`+s+`"}`))
		}
		return out
	}
	for i, mode := range []string{"reported", "fallback", "sniffed"} { // in the order of sources
		run := func(more bool) string {
			e := proxiedEnv(t, withOrder, func(c *config.Config) {
				if mode == "sniffed" {
					c.HeaderOrderHeader = ""
				}
			})
			r := edgeReq(t, e)
			r.Header.Set(edgeSecretHeader, edgeSecretA)
			if mode == "reported" {
				r.Header.Set("x-viewer-order", "Host:User-Agent:Accept")
				r.Header.Set("x-viewer-count", "3")
			}
			if more {
				r.Header.Set("X-Amzn-Trace-Id", "Root=1-abc")
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Via", "2.0 edge")
			}
			if mode == "sniffed" {
				// The edge's own request order: every header it sent, its added ones included.
				peer := netip.MustParseAddrPort("203.0.113.42:5555")
				h := &conn.Holder{RemoteAddr: peer, PeerAddr: peer}
				h.PushOrder(http.MethodPost, httpfp.SortedNames(r, nil))
				r = r.WithContext(WithHolder(r.Context(), h))
			}
			want := counts()
			want[i]++
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: status %d: %s", mode, w.Code, w.Body.String())
			}
			if got := counts(); !slices.Equal(got, want) {
				t.Fatalf("%s: header order counts for %v are %v, want %v", mode, sources, got, want)
			}
			return decodeResp(t, w)["thumbmark"].(string)
		}
		if a, b := run(false), run(true); a != b {
			t.Errorf("%s: thumbmark %s, and %s once the edge adds three headers", mode, a, b)
		}
	}
}
