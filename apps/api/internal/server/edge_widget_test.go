package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/store"
)

// widgetEdgeEnv is proxied mode with the interactive step on; check adds an edge secret.
func widgetEdgeEnv(t *testing.T, check bool) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config, s *fakeStore) {
		interactConfig(c, s)
		c.TLSMode = "proxied"
		if check {
			withSecrets(edgeSecretA)(c)
		}
	})
}

func secretIf(on bool) func(*http.Request) {
	return func(r *http.Request) {
		if on {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
	}
}

// wantNoCredentials fails when out carries a token, a visitor or a ticket, or
// when any visitor was resolved in e.
func wantNoCredentials(t *testing.T, e *env, out map[string]any) {
	t.Helper()
	for _, k := range []string{"token", "visitor_id", "ticket"} {
		if v, ok := out[k]; ok {
			t.Errorf("answer has %s %v: %v", k, v, out)
		}
	}
	if n := len(e.store.visitorCalls); n != 0 {
		t.Errorf("%d visitor resolutions, want none", n)
	}
}

func TestWidgetUntrusted(t *testing.T) {
	for _, tc := range []struct {
		name          string
		check, secret bool
	}{{"no check configured", false, false}, {"trusted", true, true}, {"untrusted", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			untrusted := tc.check && !tc.secret
			e := widgetEdgeEnv(t, tc.check)

			// A report that classifies clean.
			ch, id := mintTestChallenge(t, e, "https://shop.example")
			out := postReport(t, e, widgetBody(t, e, ch, id), secretIf(tc.secret))
			rep := findReport(t, e, id)
			if untrusted {
				if out["verdict"] != "inconclusive" || out["token"] != nil || out["interactive"] != nil || rep.Verdict != "inconclusive" || rep.TokenIssuedAt != nil {
					t.Fatalf("untrusted clean report: outcome %v, stored %q issued %v", out, rep.Verdict, rep.TokenIssuedAt)
				}
				wantNoCredentials(t, e, out)
			} else if out["verdict"] != "pass" || out["token"] == nil || rep.Verdict != "pass" || rep.TokenIssuedAt == nil {
				t.Fatalf("clean report: outcome %v, stored %q", out, rep.Verdict)
			} else if out["visitor_id"] == nil || out["ticket"] == nil || len(e.store.visitorCalls) != 1 {
				t.Fatalf("clean report: outcome %v, %d visitor resolutions", out, len(e.store.visitorCalls))
			}
			if rep.DeviceHash == "" || out["fingerprint"] != rep.DeviceHash {
				t.Fatalf("fingerprint %v, stored %q", out["fingerprint"], rep.DeviceHash)
			}
			if (rep.EdgeTrusted == nil) == tc.check || (tc.check && *rep.EdgeTrusted != tc.secret) {
				t.Fatalf("edge_trusted %v with check %v secret %v", rep.EdgeTrusted, tc.check, tc.secret)
			}

			// A report that is inconclusive on its own merits (one danger point): only the untrusted one gets no offer.
			ch, id = mintTestChallenge(t, e, "https://shop.example")
			out = postReport(t, e, widgetBody(t, e, ch, id), secretIf(tc.secret), dropAcceptLanguage)
			if out["verdict"] != "inconclusive" || out["token"] != nil || (out["interactive"] == nil) != untrusted {
				t.Fatalf("inconclusive report: outcome %v, untrusted %v", out, untrusted)
			}
			if untrusted {
				wantNoCredentials(t, e, out)
			}
		})
	}
}

func TestInteractUntrusted(t *testing.T) {
	interact := func(e *env, ch, id string, secret bool) map[string]any {
		r := interactReq(t, e.key, marshal(t, interactReqBody(t, ch, id, interactBits, cleanTrace())))
		secretIf(secret)(r)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w)
	}
	// seed earns an interactive offer and returns its challenge and the report id.
	seed := func(e *env, secret bool) (string, string) {
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		out := postReport(t, e, widgetBody(t, e, ch, id), secretIf(secret), dropAcceptLanguage)
		offer, _ := out["interactive"].(map[string]any)
		if offer == nil {
			t.Fatalf("seed outcome %v", out)
		}
		return offer["challenge"].(string), id
	}

	// An offer earned through the edge, redeemed around it: the handler's existing failure path.
	e := widgetEdgeEnv(t, true)
	ch, id := seed(e, true)
	out := interact(e, ch, id, false)
	if rep := findReport(t, e, id); out["verdict"] != "interactive_failed" || out["token"] != nil || rep.Verdict != "interactive_failed" || rep.TokenIssuedAt != nil {
		t.Fatalf("untrusted interact: outcome %v, stored %q", out, rep.Verdict)
	}
	wantNoCredentials(t, e, out)
	// A failed attempt is final, also for the same challenge sent through the edge afterwards.
	if out = interact(e, ch, id, true); out["verdict"] != "invalid" || out["token"] != nil {
		t.Fatalf("second attempt: %v", out)
	}
	wantNoCredentials(t, e, out)

	// A report stored as untrusted is never upgraded, even by a trusted request with a valid challenge.
	e = widgetEdgeEnv(t, true)
	ch, id = mintTestInteractiveChallenge(t, e, "https://shop.example", interactBits)
	no := false
	e.store.reports = append(e.store.reports, store.WidgetReport{ID: id, APIKeyID: keyID, Verdict: "inconclusive", EdgeTrusted: &no})
	if out = interact(e, ch, id, true); out["verdict"] != "invalid" || out["token"] != nil || findReport(t, e, id).Verdict != "inconclusive" {
		t.Fatalf("upgrade of an untrusted report: %v, stored %q", out, findReport(t, e, id).Verdict)
	}
	wantNoCredentials(t, e, out)

	// Through the edge, and with no check configured, the step works as today.
	for _, check := range []bool{true, false} {
		e := widgetEdgeEnv(t, check)
		ch, id := seed(e, check)
		if out := interact(e, ch, id, check); out["verdict"] != "interactive" || out["token"] == nil || out["visitor_id"] == nil || out["ticket"] == nil {
			t.Fatalf("check %v: outcome %v", check, out)
		}
	}
}

// A backend that calls siteverify around the edge can still spend a token that was earned through it.
func TestSiteverifyWithoutEdgeSecret(t *testing.T) {
	e := newSiteverifyEnv(t, func(c *config.Config, s *fakeStore) {
		interactConfig(c, s)
		c.TLSMode = "proxied"
		withSecrets(edgeSecretA)(c)
	}, nil)
	ch, id := mintTestChallenge(t, e.env, "https://shop.example")
	out := postReport(t, e.env, widgetBody(t, e.env, ch, id), secretIf(true))
	tok, _ := out["token"].(string)
	if out["verdict"] != "pass" || tok == "" {
		t.Fatalf("trusted report: outcome %v", out)
	}
	before := metricValue(t, `nazr_edge_requests_total{trusted="false"}`)
	status, got := e.verify(t, map[string]string{"secret": e.secret, "token": tok})
	if status != http.StatusOK || got["success"] != true || got["verdict"] != "pass" || got["fingerprint"] != out["fingerprint"] || e.report(id).VerifiedAt == nil {
		t.Fatalf("status %d body %v", status, got)
	}
	if after := metricValue(t, `nazr_edge_requests_total{trusted="false"}`); after != before+1 {
		t.Fatalf("siteverify counted as untrusted: %v -> %v, want one more", before, after)
	}
}

// The frame, health checks, siteverify callers and admin calls arrive without the secret by design.
func TestUntrustedRoutesStillServed(t *testing.T) {
	mk := func(check bool) *env {
		return newEnvWidget(t, func(c *config.Config, _ *fakeStore) {
			c.TLSMode, c.AdminToken = "proxied", "s3cret"
			if check {
				withSecrets(edgeSecretA)(c)
				withPeers(c)
			}
		}, widgetFS())
	}
	get := func(target string) *http.Request { return httptest.NewRequest(http.MethodGet, target, nil) }
	reqs := map[string]func(e *env) *http.Request{
		"healthz": func(*env) *http.Request { return get("/healthz") },
		"readyz":  func(*env) *http.Request { return get("/readyz") },
		"jwks":    func(*env) *http.Request { return get("/widget/v1/jwks.json") },
		"loader":  func(*env) *http.Request { return get("/widget/v1/loader.js") },
		"frame":   func(e *env) *http.Request { return get("/widget/v1/frame?k=" + e.key) },
		"admin": func(*env) *http.Request {
			r := get("/admin/keys")
			r.Header.Set("Authorization", "Bearer s3cret")
			return r
		},
		"siteverify": func(*env) *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/widget/v1/siteverify", strings.NewReader(`{"secret":"nzs_bogus","token":"a.b.c"}`))
			r.Header.Set("Content-Type", "application/json")
			return r
		},
		"preflight": func(*env) *http.Request {
			r := httptest.NewRequest(http.MethodOptions, "/thumbmark", nil)
			r.Header.Set("Origin", "https://shop.example")
			r.Header.Set("Access-Control-Request-Method", "POST")
			return r
		},
	}
	open, checked := mk(false), mk(true)
	before := metricValue(t, `nazr_edge_requests_total{trusted="false"}`)
	for name, mkReq := range reqs {
		a, b := open.do(mkReq(open)), checked.do(mkReq(checked))
		if b.Code != a.Code || b.Code == http.StatusForbidden {
			t.Errorf("%s: status %d with the check, %d without", name, b.Code, a.Code)
		}
		if name == "frame" && b.Code != http.StatusOK {
			t.Errorf("frame: status %d, want 200 without the secret", b.Code)
		}
	}
	if after := metricValue(t, `nazr_edge_requests_total{trusted="false"}`); after != before+float64(len(reqs)) {
		t.Fatalf("untrusted requests counted: %v, want %v", after-before, len(reqs))
	}
}
