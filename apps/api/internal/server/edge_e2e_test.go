package server

import (
	"bytes"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/fingerprint"
	"nazr/api/internal/store"
)

// startOrigin serves e.h on a loopback listener the way serve does in proxied mode.
func startOrigin(t *testing.T, e *env) string {
	t.Helper()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.h, ConnContext: conn.ConnContext, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(conn.Listen(tcp, conn.Options{}))
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
	return tcp.Addr().String()
}

// presetEnv has the configuration an operator gets from the preset, a secret, a peer list and extra,
// through config.Load.
func presetEnv(t *testing.T, extra map[string]string) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config, _ *fakeStore) {
		env := map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront", "NAZR_TRUSTED_PROXIES": "127.0.0.1/32",
			"NAZR_PROXY_SECRET_HEADER": edgeSecretHeader, "NAZR_PROXY_SECRET": edgeSecretA}
		maps.Copy(env, extra)
		loaded, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		if err := loaded.Validate(); err != nil {
			t.Fatal(err)
		}
		loaded.IPHashSalt, loaded.PowBits = c.IPHashSalt, c.PowBits
		*c = loaded
	})
}

// reportedByEdge is the header order the fake edge reports.
const reportedByEdge = "Host:User-Agent:Accept:Accept-Language:Accept-Encoding:Content-Type:X-Api-Key:Content-Length"

// startEdge serves a fake edge in front of origin and returns its URL. It overwrites the six viewer
// headers and the secret, as the real edge does, and adds a Via.
func startEdge(t *testing.T, origin string) string {
	t.Helper()
	target, _ := url.Parse("http://" + origin)
	edge := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		for k, v := range map[string]string{
			"CloudFront-Viewer-JA4-Fingerprint": strings.ToUpper(edgeJA4),
			"CloudFront-Viewer-JA3-Fingerprint": edgeJA3,
			"CloudFront-Viewer-Header-Order":    reportedByEdge,
			"CloudFront-Viewer-Header-Count":    "8",
			"CloudFront-Viewer-Address":         "198.51.100.10:46532",
			"CloudFront-Viewer-TLS":             edgeTLS,
			edgeSecretHeader:                    edgeSecretA,
			"Via":                               "1.1 edge",
		} {
			pr.Out.Header.Set(k, v)
		}
	}})
	t.Cleanup(edge.Close)
	return edge.URL
}

func TestProxiedBehindFakeEdge(t *testing.T) {
	e := presetEnv(t, nil)
	origin := startOrigin(t, e)
	edge := startEdge(t, origin)

	events := func() []store.Event {
		e.store.mu.Lock()
		defer e.store.mu.Unlock()
		return slices.Clone(e.store.events)
	}
	post := func(e *env, base string, forge bool) map[string]any {
		req, err := http.NewRequest(http.MethodPost, base+"/thumbmark", bytes.NewReader(marshal(t, stockBody(t))))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", chromeUA)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("x-api-key", e.key)
		if forge { // what a caller that bypasses the edge would send
			req.Header.Set("CloudFront-Viewer-JA4-Fingerprint", edgeJA4)
			req.Header.Set("CloudFront-Viewer-JA3-Fingerprint", edgeJA3)
			req.Header.Set("CloudFront-Viewer-TLS", edgeTLS)
			req.Header.Set("CloudFront-Viewer-Address", "198.51.100.10:46532")
			req.Header.Set("X-Forwarded-For", "198.51.100.11")
			req.Header.Set("CloudFront-Viewer-Header-Order", "Evil:Order")
			req.Header.Set("CloudFront-Viewer-Header-Count", "2")
			req.Header.Set(edgeSecretHeader, "edge-edge-edge-edge-9")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		m, err := fingerprint.Decode(res.Body, 1<<22)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	// Through the edge.
	edgeBefore := metricValue(t, `nazr_edge_header_order_total{source="edge"}`)
	resp := post(e, edge, false)
	wantOrder := []any{}
	for _, n := range strings.Split(strings.ToLower(reportedByEdge), ":") {
		wantOrder = append(wantOrder, n)
	}
	if got := path(resp, "components", "header", "order"); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("header.order %v, want the order the edge reported %v", got, wantOrder)
	}
	if path(resp, "components", "ip", "address") != "198.51.100.10" || path(resp, "components", "tls") != nil || path(resp, "components", "h2") != nil {
		t.Fatalf("components %v", resp["components"])
	}
	ev := events()[0]
	if ev.EdgeTrusted == nil || !*ev.EdgeTrusted || ev.ClientPort != 46532 || ev.JA4 != edgeJA4 || ev.JA3Hash != edgeJA3 || ev.EdgeTLS != edgeTLS {
		t.Fatalf("event through the edge: %+v", ev)
	}
	if metricValue(t, `nazr_edge_header_order_total{source="edge"}`) != edgeBefore+1 {
		t.Fatal("the edge order source was not counted")
	}

	// The same request sent straight to the origin port, with forged edge headers.
	direct := post(e, "http://"+origin, true)
	order, _ := path(direct, "components", "header", "order").([]any)
	if path(direct, "components", "ip", "address") != "127.0.0.1" || path(direct, "components", "tls") != nil ||
		slices.Contains(order, any("evil")) || len(order) == 0 {
		t.Fatalf("direct request honoured an edge or client-IP header: %v", direct["components"])
	}
	for _, n := range order {
		if s := n.(string); strings.HasPrefix(s, "cloudfront-") || s == "x-forwarded-for" || s == edgeSecretHeader {
			t.Fatalf("direct request: %q reached header.order", s)
		}
	}
	ev = events()[1]
	if ev.EdgeTrusted == nil || *ev.EdgeTrusted || ev.JA4 != "" || ev.JA3Hash != "" || ev.EdgeTLS != "" || ev.ClientPort == 0 {
		t.Fatalf("event of the direct request: %+v", ev)
	}

	// With the order header off, header.order is the order of the edge's own request without the names it adds.
	off := presetEnv(t, map[string]string{"NAZR_HEADER_ORDER_HEADER": "off"})
	sniffedBefore := metricValue(t, `nazr_edge_header_order_total{source="sniffed"}`)
	order, _ = path(post(off, startEdge(t, startOrigin(t, off)), false), "components", "header", "order").([]any)
	if metricValue(t, `nazr_edge_header_order_total{source="sniffed"}`) != sniffedBefore+1 {
		t.Fatal("the sniffed order source was not counted")
	}
	if !slices.Contains(order, any("host")) {
		t.Fatalf("sniffed header.order %v lacks host", order)
	}
	for _, n := range order {
		if s := n.(string); s == "via" || strings.HasPrefix(s, "cloudfront-") || s == edgeSecretHeader {
			t.Fatalf("sniffed header.order has %q, which the edge added", s)
		}
	}
}
