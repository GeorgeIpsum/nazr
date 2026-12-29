package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/fingerprint"
	"nazr/api/internal/store"
)

const (
	edgeJA3 = "e7d705a3286e19ea42f587b344ee6865"
	edgeTLS = "TLSv1.3:TLS_AES_128_GCM_SHA256:sessionResumed"
)

// withInputs: one secret, and the three inputs that have no default header.
func withInputs(c *config.Config) {
	withSecrets(edgeSecretA)(c)
	c.JA3Header, c.ClientAddrHeader, c.EdgeTLSHeader = "x-edge-ja3", "x-edge-addr", "x-edge-tls"
}

// trustedReq is edgeReq with the secret and a valid value for every input.
func trustedReq(t *testing.T, e *env) *http.Request {
	t.Helper()
	r := edgeReq(t, e)
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	r.Header.Set("x-edge-ja3", edgeJA3)
	r.Header.Set("x-edge-addr", "198.51.100.10:46532")
	r.Header.Set("x-edge-tls", edgeTLS)
	return r
}

func TestValidJA4(t *testing.T) {
	const quic = "q13d0310h3_55b375c5d22e_cd85d2d88918"
	for in, want := range map[string]string{
		edgeJA4: edgeJA4,
		"  T13D1516H2_8DAAF6152771_02713D6AF862 ": edgeJA4, // trimmed and lowercased
		quic:                                   quic, // an HTTP/3 viewer
		"d13i1516h2_8daaf6152771_02713d6af862": "d13i1516h2_8daaf6152771_02713d6af862",
		"t13d190900_9dc949149365_97f8aa674fd9": "t13d190900_9dc949149365_97f8aa674fd9", // no ALPN: the field is 00
		"ts3d190900_9dc949149365_97f8aa674fd9": "ts3d190900_9dc949149365_97f8aa674fd9", // a letter in the version field
		"":                                     "",
		"off":                                  "",
		"t13d_x":                               "",
		edgeJA4 + "aa":                         "", // the 38-character form
		edgeJA4[:35]:                           "",
		"x13d1516h2_8daaf6152771_02713d6af862": "", // unknown transport letter
		"t13x1516h2_8daaf6152771_02713d6af862": "", // SNI flag is d or i
		"t13d1516h2_8daaf6152771_02713d6af86g": "", // not hex
		"t13d1516h2-8daaf6152771-02713d6af862": "",
		edgeJA4 + ", " + edgeJA4:               "", // two values joined into one line
	} {
		if got, ok := validJA4(in); got != want || ok != (want != "") {
			t.Errorf("validJA4(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestEdgeValueValidators(t *testing.T) {
	if got, ok := validJA3(" E7D705A3286E19EA42F587B344EE6865 "); !ok || got != edgeJA3 {
		t.Errorf("validJA3 accept: %q %v", got, ok)
	}
	for _, bad := range []string{"", edgeJA3[:31], edgeJA3 + "0", "g" + edgeJA3[1:], "771,4865-4866,0-23,29-23,0"} {
		if _, ok := validJA3(bad); ok {
			t.Errorf("validJA3(%q) accepted", bad)
		}
	}
	for in, want := range map[string]string{
		"198.51.100.10:46532":      "198.51.100.10:46532",
		" 198.51.100.10:65535 ":    "198.51.100.10:65535",
		"[2001:db8::1]:46532":      "[2001:db8::1]:46532",
		"2001:db8::1:46532":        "[2001:db8::1]:46532", // unbracketed: split at the last colon
		"[::ffff:198.51.100.10]:1": "198.51.100.10:1",     // unmapped
		"":                         "",
		"198.51.100.10":            "",
		"198.51.100.10:0":          "",
		"198.51.100.10:65536":      "",
		"198.51.100.10:+80":        "",
		"198.51.100.10:4x":         "",
		"2001:db8::1":              "", // no port: "2001:db8:" is not an address
		"[fe80::1%eth0]:80":        "", // a zone is not a client address
		"example.com:80":           "",
		":80":                      "",
	} {
		got, ok := parseClientAddr(in)
		if ok != (want != "") || (ok && got.String() != want) {
			t.Errorf("parseClientAddr(%q) = %v, %v; want %q", in, got, ok, want)
		}
	}
	for in, want := range map[string]bool{edgeTLS: true, strings.Repeat("a", 128): true, "TLSv1.2:ECDHE-RSA-AES128-GCM-SHA256:fullHandshake": true,
		"": false, strings.Repeat("a", 129): false, "TLSv1.3\tfullHandshake": false, "TLSv1.3:caf\u00e9": false} {
		if got, ok := validEdgeTLS(in); ok != want || (ok && got != in) {
			t.Errorf("validEdgeTLS(%q) = %q, %v; want %v and the value unchanged", in, got, ok, want)
		}
	}
}

func TestEdgeInputs(t *testing.T) {
	kinds := []string{"edge_ja4", "edge_ja3", "edge_addr", "edge_tls"}
	counts := func() map[string]float64 {
		m := map[string]float64{}
		for _, k := range kinds {
			m[k] = metricValue(t, `nazr_fingerprint_parse_errors_total{kind="`+k+`"}`)
		}
		return m
	}
	set := func(name, v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(name, v) } }
	cases := []struct {
		name          string
		mod           func(*http.Request)
		ja4, ja3, tls string // want events.ja4, events.ja3_hash, events.edge_tls
		ip            string // want components.ip.address
		port          int    // want events.client_port
		kind          string // the one parse-error kind that moves by 1; "" for none
	}{
		{"all valid", nil, edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"uppercase JA4", set("x-ja4", strings.ToUpper(edgeJA4)), edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"uppercase JA3", set("x-edge-ja3", strings.ToUpper(edgeJA3)), edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"malformed JA4", set("x-ja4", "t13d_x"), "", edgeJA3, edgeTLS, "198.51.100.10", 46532, "edge_ja4"},
		{"malformed JA3", set("x-edge-ja3", "771,4865-4866"), edgeJA4, "", edgeTLS, "198.51.100.10", 46532, "edge_ja3"},
		// The connection address is used; X-Forwarded-For: 192.0.2.9 is not consulted.
		{"malformed address", set("x-edge-addr", "198.51.100.10"), edgeJA4, edgeJA3, edgeTLS, "203.0.113.42", 0, "edge_addr"},
		{"unbracketed IPv6 address", set("x-edge-addr", "2001:db8::1:46532"), edgeJA4, edgeJA3, edgeTLS, "2001:db8::1", 46532, ""},
		{"oversized edge TLS", set("x-edge-tls", strings.Repeat("a", 129)), edgeJA4, edgeJA3, "", "198.51.100.10", 46532, "edge_tls"},
		{"no address header: the client-IP walk", func(r *http.Request) { r.Header.Del("x-edge-addr") }, edgeJA4, edgeJA3, edgeTLS, "192.0.2.9", 0, ""},
		{"untrusted: all ignored, nothing counted", func(r *http.Request) { r.Header.Del(edgeSecretHeader); r.Header.Set("x-ja4", "t13d_x") }, "", "", "", "203.0.113.42", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := proxiedEnv(t, withInputs)
			before := counts()
			r := trustedReq(t, e)
			if tc.mod != nil {
				tc.mod(r)
			}
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			resp, ev := decodeResp(t, w), e.store.events[0]
			if ev.JA4 != tc.ja4 || ev.JA3Hash != tc.ja3 || ev.EdgeTLS != tc.tls || ev.ClientPort != tc.port {
				t.Fatalf("event ja4 %q ja3 %q edge_tls %q port %d", ev.JA4, ev.JA3Hash, ev.EdgeTLS, ev.ClientPort)
			}
			if got, _ := path(resp, "components", "ip", "address").(string); got != tc.ip {
				t.Fatalf("client address %q, want %q", got, tc.ip)
			}
			// Nothing new enters the component map or the response.
			wantKeys := []string{"header", "ip"}
			if tc.ja4 != "" {
				wantKeys = append(wantKeys, "tls")
			}
			if got := slices.Sorted(maps.Keys(resp["components"].(map[string]any))); !slices.Equal(got, wantKeys) {
				t.Fatalf("component keys %v, want %v", got, wantKeys)
			}
			if body := w.Body.String(); strings.Contains(body, edgeJA3) || strings.Contains(body, edgeTLS) {
				t.Fatal("the response carries the edge JA3 or the edge TLS string")
			}
			for k, v := range counts() {
				want := before[k]
				if k == tc.kind {
					want++
				}
				if v != want {
					t.Fatalf("parse errors %s: %v, want %v", k, v, want)
				}
			}
		})
	}
}

func TestEdgeInputDuplicates(t *testing.T) {
	e := proxiedEnv(t, withInputs) // new variables are set, so the rule covers the JA4 header as well
	beforeJA4 := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`)
	beforeAddr := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_addr"}`)
	r := trustedReq(t, e)
	// An edge that appends to a viewer-sent header delivers two lines, the viewer's first.
	r.Header[http.CanonicalHeaderKey("x-ja4")] = []string{"t13d1516h2_aaaaaaaaaaaa_bbbbbbbbbbbb", edgeJA4}
	r.Header[http.CanonicalHeaderKey("x-edge-addr")] = []string{"192.0.2.66:1", "198.51.100.10:46532"}
	w := e.do(r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	resp, ev := decodeResp(t, w), e.store.events[0]
	if ev.JA4 != "" || path(resp, "components", "tls") != nil {
		t.Fatalf("a duplicated JA4 header was used: %q", ev.JA4)
	}
	if got := path(resp, "components", "ip", "address"); got != "203.0.113.42" || ev.ClientPort != 0 {
		t.Fatalf("a duplicated address header was used: %v port %d", got, ev.ClientPort)
	}
	if metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`) != beforeJA4+1 ||
		metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_addr"}`) != beforeAddr+1 {
		t.Fatal("duplicated inputs were not counted")
	}
}

// A deployment that sets no new variable gets the JA4 check too (spec section 17, item 2).
func TestProxiedJA4Validation(t *testing.T) {
	post := func(e *env, name, value string) (map[string]any, store.Event) {
		r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
		r.Header.Set(name, value)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w), e.store.events[len(e.store.events)-1]
	}
	e := proxiedEnv(t)
	e.rand = 0 // under the sample rate: a response for a request without a JA4 carries the collect directive
	resp, ev := post(e, "x-ja4", " "+strings.ToUpper(edgeJA4))
	if path(resp, "components", "tls", "ja4") != edgeJA4 || ev.JA4 != edgeJA4 || ev.EdgeTrusted != nil || resp["collect"] != nil {
		t.Fatalf("uppercase JA4: %v, event %q, collect %v", path(resp, "components", "tls"), ev.JA4, resp["collect"])
	}
	before := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`)
	resp, ev = post(e, "x-ja4", "t13d_x")
	if path(resp, "components", "tls") != nil || ev.JA4 != "" || metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`) != before+1 {
		t.Fatalf("malformed JA4: %v, event %q", path(resp, "components", "tls"), ev.JA4)
	}
	// A dropped JA4 is no JA4: hasTLS is false, so the client is asked to collect one (spec section 8.4).
	if resp["collect"] == nil {
		t.Fatal("malformed JA4: no collect directive")
	}
	// With the input off, a header literally named "off" is not read.
	off := proxiedEnv(t, func(c *config.Config) { c.JA4Header = "" })
	if resp, ev := post(off, "off", edgeJA4); path(resp, "components", "tls") != nil || ev.JA4 != "" {
		t.Fatalf("JA4 input off: %v, event %q", path(resp, "components", "tls"), ev.JA4)
	}

	// Two JA4 lines on one request. A deployment that sets none of the new variables keeps the read it had,
	// the first line (spec section 17); NAZR_TRUSTED_PROXIES is not a new variable. Once one new variable is
	// set, the header is dropped like every other duplicated input (TestEdgeInputDuplicates).
	for _, tc := range []struct {
		name string
		cfg  []func(*config.Config)
		want string
	}{
		{"no new variable", nil, edgeJA4},
		{"no new variable, a peer list", []func(*config.Config){withPeers}, edgeJA4},
		{"one new variable", []func(*config.Config){func(c *config.Config) { c.JA3Header = "x-edge-ja3" }}, ""},
	} {
		e := proxiedEnv(t, tc.cfg...)
		r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
		r.RemoteAddr = "10.0.0.1:443" // inside withPeers
		r.Header[http.CanonicalHeaderKey("x-ja4")] = []string{edgeJA4, "t13d1516h2_aaaaaaaaaaaa_bbbbbbbbbbbb"}
		if w := e.do(r); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.name, w.Code, w.Body.String())
		}
		if got := e.store.events[0].JA4; got != tc.want {
			t.Fatalf("%s: two JA4 lines gave event ja4 %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestProxyHashTLSFalse(t *testing.T) {
	post := func(e *env) (map[string]any, store.Event) {
		e.rand = 0
		w := e.do(trustedReq(t, e))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w), e.store.events[0]
	}
	e := proxiedEnv(t, withInputs, func(c *config.Config) { c.ProxyHashTLS, c.StoreComponents = false, true })
	resp, ev := post(e)
	returned := resp["components"].(map[string]any)
	if _, ok := returned["tls"]; ok {
		t.Fatalf("components.tls present with NAZR_PROXY_HASH_TLS=false: %v", returned["tls"])
	}
	var stored map[string]any
	if err := json.Unmarshal(ev.Components, &stored); err != nil || stored["tls"] != nil || stored["header"] == nil {
		t.Fatalf("stored components %s: %v", ev.Components, err)
	}
	// The JA4 still feeds the event, the family lookup and hasTLS (no collect directive).
	if _, collect := resp["collect"]; ev.JA4 != edgeJA4 || len(e.store.uaQueries) != 1 || e.store.uaQueries[0] != edgeJA4 || collect {
		t.Fatalf("event ja4 %q, family queries %v, collect %v", ev.JA4, e.store.uaQueries, collect)
	}
	// Property 1 of spec section 8.6: the hash of the returned components, merged as the client merges them, is the thumbmark.
	body := stockBody(t)
	client := body["components"].(map[string]any)
	opts := fingerprint.OptionsFromRequest(body["options"].(map[string]any))
	if got := fingerprint.Hash(fingerprint.Merge(client, filterLikeClient(returned, client, opts))); got != resp["thumbmark"] {
		t.Fatalf("hash of the returned components %s, thumbmark %v", got, resp["thumbmark"])
	}
	// With the default the JA4 is in the hash, so the two settings give different thumbmarks.
	if hashed, _ := post(proxiedEnv(t, withInputs)); hashed["thumbmark"] == resp["thumbmark"] || path(hashed, "components", "tls", "ja4") != edgeJA4 {
		t.Fatalf("NAZR_PROXY_HASH_TLS=true: thumbmark %v, tls %v", hashed["thumbmark"], path(hashed, "components", "tls"))
	}
	// The setting governs only an edge JA4: a ClientHello nazr saw itself stays in the hash.
	te := newEnv(t, func(c *config.Config, _ *fakeStore) { c.ProxyHashTLS = false })
	r := thumbmarkReq(t, te.key, marshal(t, stockBody(t)))
	if w := te.do(r.WithContext(WithHolder(r.Context(), fullHolder(t)))); path(decodeResp(t, w), "components", "tls", "ja4") == nil {
		t.Fatal("terminate mode lost its tls component")
	}
}

// A widget report and a beacon take the edge values as an event does (spec sections 8.6 and 8.10).
func TestWidgetReportEdgeFields(t *testing.T) {
	// NAZR_PROXY_HASH_TLS=false keeps the JA4 out of the hash, not out of the report or the observation.
	e := proxiedEnv(t, withInputs, func(c *config.Config) { c.ProxyHashTLS = false })
	send := func(secret bool, h *conn.Holder, ja4 string) store.WidgetReport {
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		r := widgetReportReq(t, e.key, marshal(t, widgetBody(t, e, ch, id)))
		r.Header.Set("x-ja4", ja4)
		r.Header.Set("x-edge-addr", "198.51.100.10:46532")
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if h != nil {
			r = r.WithContext(WithHolder(r.Context(), h))
		}
		if w := e.do(r); w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return findReport(t, e, id)
	}
	if rep := send(true, nil, edgeJA4); rep.JA4 != edgeJA4 || rep.ClientPort != 46532 || rep.EdgeTrusted == nil || !*rep.EdgeTrusted {
		t.Fatalf("trusted report: ja4 %q, client_port %d, edge_trusted %v", rep.JA4, rep.ClientPort, rep.EdgeTrusted)
	}
	// A malformed JA4 on a trusted report is dropped and counted once.
	malformed := func() float64 { return metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`) }
	before := malformed()
	if rep := send(true, nil, "t13d_x"); rep.JA4 != "" || malformed() != before+1 {
		t.Fatalf("malformed JA4: report ja4 %q, edge_ja4 %v->%v", rep.JA4, before, malformed())
	}
	// Not trusted: no edge JA4, and the port of the socket peer, which is being treated as the client.
	peer := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	if rep := send(false, peer, edgeJA4); rep.JA4 != "" || rep.ClientPort != 5555 || rep.EdgeTrusted == nil || *rep.EdgeTrusted {
		t.Fatalf("untrusted report: ja4 %q, client_port %d, edge_trusted %v", rep.JA4, rep.ClientPort, rep.EdgeTrusted)
	}

	seedEvent(e, "198.51.100.10", "abc", testNow)
	b := httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(`{"ua":"`+chromeUA+`","thumbmark":"abc","ja4":"t13d_body"}`))
	b.Header.Set(edgeSecretHeader, edgeSecretA)
	b.Header.Set("x-ja4", edgeJA4)
	b.Header.Set("x-edge-addr", "198.51.100.10:46532")
	if w := e.do(b); w.Code != http.StatusNoContent || len(e.store.obs) != 1 || e.store.obs[0] != [2]string{edgeJA4, "chrome"} {
		t.Fatalf("beacon: status %d, observations %v, want the edge JA4", w.Code, e.store.obs)
	}
}

// The widget half of property 1 of spec section 8.6: with NAZR_PROXY_HASH_TLS=false the edge JA4 is in neither
// hash of a report and not in its stored components. With the default it is in all of them.
func TestWidgetReportProxyHashTLS(t *testing.T) {
	const otherJA4 = "q13d0310h3_55b375c5d22e_cd85d2d88918"
	for _, hashTLS := range []bool{false, true} {
		e := proxiedEnv(t, withInputs, func(c *config.Config) { c.ProxyHashTLS, c.StoreComponents = hashTLS, true })
		send := func(ja4 string) store.WidgetReport {
			ch, id := mintTestChallenge(t, e, "https://shop.example")
			r := widgetReportReq(t, e.key, marshal(t, widgetBody(t, e, ch, id)))
			r.Header.Set(edgeSecretHeader, edgeSecretA)
			r.Header.Set("x-ja4", ja4)
			if w := e.do(r); w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			rep := findReport(t, e, id)
			var stored map[string]any
			if err := json.Unmarshal(rep.Components, &stored); err != nil || stored["header"] == nil || (stored["tls"] != nil) != hashTLS {
				t.Fatalf("hash tls %v: stored components %s: %v", hashTLS, rep.Components, err)
			}
			if rep.JA4 != ja4 || rep.Thumbmark == "" || rep.DeviceHash == "" {
				t.Fatalf("hash tls %v: report ja4 %q, thumbmark %q, device hash %q", hashTLS, rep.JA4, rep.Thumbmark, rep.DeviceHash)
			}
			return rep
		}
		a, b := send(edgeJA4), send(otherJA4)
		if (a.Thumbmark == b.Thumbmark) == hashTLS || (a.DeviceHash == b.DeviceHash) == hashTLS {
			t.Errorf("hash tls %v: thumbmarks %s and %s, device hashes %s and %s", hashTLS, a.Thumbmark, b.Thumbmark, a.DeviceHash, b.DeviceHash)
		}
	}
}
