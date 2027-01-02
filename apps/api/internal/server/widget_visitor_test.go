package server

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"nazr/api/internal/config"
	"nazr/api/internal/store"
	"nazr/api/internal/widgettoken"
)

var vidPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

// reportWith posts a report on a fresh challenge with the given ticket (nil
// for none) and returns the outcome and the challenge id.
func reportWith(t *testing.T, e *env, ticket any, mod ...func(r *http.Request)) (map[string]any, string) {
	t.Helper()
	ch, id := mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	if ticket != nil {
		body["ticket"] = ticket
	}
	return postReport(t, e, body, mod...), id
}

// wantVisitor checks that out is a passing outcome whose visitor, response
// field and claims agree, found through source, and returns the visitor id.
func wantVisitor(t *testing.T, out map[string]any, source string) string {
	t.Helper()
	vid, _ := out["visitor_id"].(string)
	if !vidPattern.MatchString(vid) {
		t.Fatalf("visitor_id in %v", out)
	}
	if p := tokenPayload(t, out["token"]); p["vid"] != vid || p["vsrc"] != source || p["fp"] != out["fingerprint"] {
		t.Fatalf("payload %v, want vsrc %q and the ids of %v", p, source, out)
	}
	return vid
}

func wantNoVisitor(t *testing.T, out map[string]any) {
	t.Helper()
	for _, field := range []string{"visitor_id", "ticket"} {
		if v, ok := out[field]; ok {
			t.Fatalf("%s %v in %v", field, v, out)
		}
	}
}

func wantTicket(t *testing.T, out map[string]any) string {
	t.Helper()
	tk, _ := out["ticket"].(string)
	if tk == "" {
		t.Fatalf("no ticket in %v", out)
	}
	return tk
}

func TestReportVisitorNewThenFP(t *testing.T) {
	e := newEnv(t, nil)
	out, id := reportWith(t, e, nil)
	vid := wantVisitor(t, out, "new")
	wantTicket(t, out)
	in := e.store.visitorCalls[0]
	if in.KeyID != keyID || in.ReportID != id || in.DeviceHash != out["fingerprint"] || in.TicketVisitorID != "" ||
		in.NewID != vid || !in.Now.Equal(testNow) || !in.Since.Equal(testNow.Add(-e.cfg.VisitorMatchWindow)) {
		t.Fatalf("store input %+v", in)
	}

	out, _ = reportWith(t, e, nil)
	if got := wantVisitor(t, out, "fp"); got != vid {
		t.Fatalf("visitor %q, first %q", got, vid)
	}
	wantTicket(t, out)
}

func TestReportVisitorTicket(t *testing.T) {
	e := newEnv(t, nil)
	first, _ := reportWith(t, e, nil)
	vid := wantVisitor(t, first, "new")

	ch, id := mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	body["components"].(map[string]any)["audio"] = map[string]any{"maxChannels": 6}
	body["ticket"] = wantTicket(t, first)
	out := postReport(t, e, body)
	if got := wantVisitor(t, out, "ticket"); got != vid {
		t.Fatalf("visitor %q, ticket's %q", got, vid)
	}
	if out["fingerprint"] == first["fingerprint"] {
		t.Fatalf("fingerprint %v did not change", out["fingerprint"])
	}
}

func TestReportTicketIgnored(t *testing.T) {
	e := newEnv(t, nil)
	out, _ := reportWith(t, e, nil)
	vid := wantVisitor(t, out, "new")

	// Every minted ticket names the existing visitor, so accepting it would
	// show as vsrc "ticket".
	valid := widgettoken.Ticket{VisitorID: vid, Key: keyID, Kid: testSigningKey.Kid, Expires: e.now.Unix() + 60}
	mint := func(secret []byte, mut func(*widgettoken.Ticket)) string {
		tk := valid
		mut(&tk)
		return widgettoken.MintTicket(secret, tk)
	}
	otherSecret := []byte("fedcba9876543210fedcba9876543210")
	for name, ticket := range map[string]any{
		"number":      42,
		"too long":    strings.Repeat("a", widgettoken.MaxTicketLen+1),
		"garbage":     "garbage",
		"other key":   mint(testSigningKey.Secret, func(tk *widgettoken.Ticket) { tk.Key = otherKeyID }),
		"no key":      mint(testSigningKey.Secret, func(tk *widgettoken.Ticket) { tk.Key = "" }),
		"expired":     mint(testSigningKey.Secret, func(tk *widgettoken.Ticket) { tk.Expires = e.now.Unix() }),
		"unknown kid": mint(otherSecret, func(tk *widgettoken.Ticket) { tk.Kid = "gone" }),
		"bad mac":     mint(otherSecret, func(*widgettoken.Ticket) {}),
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := reportWith(t, e, ticket)
			if out["verdict"] != "pass" {
				t.Fatalf("outcome %v", out)
			}
			if got := wantVisitor(t, out, "fp"); got != vid {
				t.Fatalf("visitor %q want %q", got, vid)
			}
			if in := e.store.visitorCalls[len(e.store.visitorCalls)-1]; in.TicketVisitorID != "" {
				t.Fatalf("the ticket reached the store: %+v", in)
			}
		})
	}

	out, _ = reportWith(t, e, mint(testSigningKey.Secret, func(*widgettoken.Ticket) {}))
	wantVisitor(t, out, "ticket") // the control: the unaltered ticket is used
}

func TestReportNoVisitorWithoutToken(t *testing.T) {
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { c.WidgetPassMaxDanger = 0 })
	want := func(out map[string]any, verdict string, calls int) {
		t.Helper()
		if out["verdict"] != verdict || out["token"] != nil {
			t.Fatalf("outcome %v want %s", out, verdict)
		}
		wantNoVisitor(t, out)
		if got := len(e.store.visitorCalls); got != calls {
			t.Fatalf("%s: %d visitor calls want %d", verdict, got, calls)
		}
	}

	out, _ := reportWith(t, e, nil, dropAcceptLanguage)
	want(out, "inconclusive", 0)

	ch, id := mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	for i := 0; ; i++ {
		if c := strconv.Itoa(i); !widgettoken.VerifyPoW(id, c, e.cfg.PowBits) {
			body["pow"] = c
			break
		}
	}
	want(postReport(t, e, body), "pow_failed", 0)

	ch, id = mintTestInteractiveChallenge(t, e, "https://shop.example", e.cfg.PowBits)
	want(postReport(t, e, widgetBody(t, e, ch, id)), "invalid", 0)

	ch, id = mintTestChallenge(t, e, "https://shop.example")
	body = widgetBody(t, e, ch, id)
	wantVisitor(t, postReport(t, e, body), "new")
	want(postReport(t, e, body), "invalid", 1) // duplicate
}

func TestReportVisitorStoreError(t *testing.T) {
	for _, err := range []error{errBoom, store.ErrNotFound} {
		e := newEnvLogging(t, func(_ *config.Config, s *fakeStore) { s.visitorErr = err })
		counted := storeErrors(t, opResolveWidgetVisitor)
		out, _ := reportWith(t, e, nil)
		if got := storeErrors(t, opResolveWidgetVisitor) - counted; got != 1 {
			t.Fatalf("%v: store error counter rose by %v", err, got)
		}
		if out["verdict"] != "pass" {
			t.Fatalf("%v: outcome %v", err, out)
		}
		wantNoVisitor(t, out)
		p := tokenPayload(t, out["token"])
		_, vid := p["vid"]
		_, vsrc := p["vsrc"]
		if p["fp"] != out["fingerprint"] || p["fp"] == nil || vid || vsrc {
			t.Fatalf("%v: payload %v", err, p)
		}
		if !strings.Contains(e.logs.String(), "resolve widget visitor failed") {
			t.Fatalf("%v is not logged: %s", err, e.logs.String())
		}
	}
}

// TestReportNoActiveSigningKey reports on a challenge whose key cannot
// sign yet: no token can be issued, so no visitor is resolved.
func TestReportNoActiveSigningKey(t *testing.T) {
	pending := testSigningKey
	pending.ActivatesAt = testNow.Add(time.Minute)
	e := newEnvFull(t, nil, nil, nil, widgettoken.NewStaticKeyring(pending), &syncBuffer{})
	out, _ := reportWith(t, e, nil)
	if _, token := out["token"]; out["verdict"] != "pass" || token || out["fingerprint"] == nil {
		t.Fatalf("outcome %v", out)
	}
	wantNoVisitor(t, out)
	if len(e.store.visitorCalls) != 0 {
		t.Fatalf("visitor calls %+v", e.store.visitorCalls)
	}
	if !strings.Contains(e.logs.String(), "no active widget signing key") {
		t.Fatalf("the failure is not logged: %s", e.logs.String())
	}
}

func TestReportTicketSwitchOff(t *testing.T) {
	e := newEnvWidget(t, func(c *config.Config, _ *fakeStore) { c.WidgetVisitorTicket = false }, ticketFS())
	first, _ := reportWith(t, e, nil)
	vid := wantVisitor(t, first, "new")
	if _, ok := first["ticket"]; ok {
		t.Fatalf("ticket issued: %v", first)
	}
	ticket := widgettoken.MintTicket(testSigningKey.Secret, widgettoken.Ticket{VisitorID: vid, Key: keyID,
		Kid: testSigningKey.Kid, Expires: e.now.Unix() + 60})
	out, _ := reportWith(t, e, ticket)
	wantVisitor(t, out, "fp")
	if _, ok := out["ticket"]; ok {
		t.Fatalf("ticket issued: %v", out)
	}
	if got := attr(t, getFrame(e, "").Body.String(), "data-ticket"); got != "" {
		t.Fatalf("data-ticket %q", got)
	}
}

func TestInteractVisitor(t *testing.T) {
	e := newEnv(t, interactConfig)
	// interact redeems a new offer and returns the outcome and the report id.
	interact := func(ticket any, trusted bool) (map[string]any, string) {
		t.Helper()
		ch, id, bits := seedOffer(t, e)
		tr := cleanTrace()
		tr.Trusted = trusted
		body := interactReqBody(t, ch, id, bits, tr)
		if ticket != nil {
			body["ticket"] = ticket
		}
		return postInteract(t, e, body), id
	}

	first, id := interact(nil, true)
	vid := wantVisitor(t, first, "new")
	in := e.store.visitorCalls[0]
	if in.ReportID != id || in.KeyID != keyID || in.DeviceHash == "" || in.DeviceHash != findReport(t, e, id).DeviceHash {
		t.Fatalf("store input %+v", in)
	}

	out, _ := interact(wantTicket(t, first), true)
	if got := wantVisitor(t, out, "ticket"); got != vid {
		t.Fatalf("visitor %q, ticket's %q", got, vid)
	}
	wantTicket(t, out)

	out, _ = interact(42, true) // not a string: ignored, never invalid
	if got := wantVisitor(t, out, "fp"); got != vid {
		t.Fatalf("visitor %q want %q", got, vid)
	}

	calls := len(e.store.visitorCalls)
	out, _ = interact(wantTicket(t, first), false)
	if out["verdict"] != "interactive_failed" || len(e.store.visitorCalls) != calls {
		t.Fatalf("outcome %v, %d visitor calls want %d", out, len(e.store.visitorCalls), calls)
	}
	wantNoVisitor(t, out)
}

func TestInteractPreMigrationRow(t *testing.T) {
	e := newEnv(t, interactConfig)
	ch, id, bits := seedOffer(t, e)
	for i := range e.store.reports {
		e.store.reports[i].DeviceHash = ""
	}
	out := postInteract(t, e, interactReqBody(t, ch, id, bits, cleanTrace()))
	if out["verdict"] != "interactive" {
		t.Fatalf("outcome %v", out)
	}
	wantNoVisitor(t, out)
	p := tokenPayload(t, out["token"])
	for _, claim := range []string{"fp", "vid", "vsrc"} {
		if v, ok := p[claim]; ok {
			t.Fatalf("%s claim %v", claim, v)
		}
	}
	if len(e.store.visitorCalls) != 0 {
		t.Fatalf("visitor calls %+v", e.store.visitorCalls)
	}
}

func TestTicketLifetime(t *testing.T) {
	e := newEnv(t, nil)
	out, _ := reportWith(t, e, nil)
	tk, err := widgettoken.ParseTicket(wantTicket(t, out), func(kid string) ([]byte, bool) {
		return testSigningKey.Secret, kid == testSigningKey.Kid
	}, e.now)
	if err != nil {
		t.Fatal(err)
	}
	if tk.VisitorID != out["visitor_id"] || tk.Key != keyID || tk.Expires != e.now.Add(e.cfg.VisitorMatchWindow).Unix() {
		t.Fatalf("ticket %+v for %v", tk, out)
	}
}
