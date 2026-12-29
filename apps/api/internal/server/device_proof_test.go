package server

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"nazr/api/internal/config"
	"nazr/api/internal/fingerprint"
	"nazr/api/internal/widgettoken"
)

var fpPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// openTestChallenge parses a challenge minted under testSigningKey.
func openTestChallenge(t *testing.T, e *env, ch string) widgettoken.Challenge {
	t.Helper()
	c, err := widgettoken.ParseChallenge(ch, func(kid string) ([]byte, bool) {
		return testSigningKey.Secret, kid == testSigningKey.Kid
	}, e.now)
	if err != nil {
		t.Fatalf("challenge %q: %v", ch, err)
	}
	return c
}

// tokenPayload is the token's raw claims object, so a test can tell an absent
// claim from an empty one.
func tokenPayload(t *testing.T, tok any) map[string]any {
	t.Helper()
	parseTestToken(t, tok) // the signature holds
	pb, err := base64.RawURLEncoding.DecodeString(strings.Split(tok.(string), ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(pb, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func dropAcceptLanguage(r *http.Request) { r.Header.Del("Accept-Language") }

func getFrame(e *env, query string) *httptest.ResponseRecorder {
	return e.do(httptest.NewRequest("GET", "/widget/v1/frame?k="+e.key+query, nil))
}

func TestFrameBind(t *testing.T) {
	e := newEnvWidget(t, nil, challengeFS())
	for query, want := range map[string]string{"&b=abc": "abc", "": ""} {
		w := getFrame(e, query)
		if w.Code != http.StatusOK {
			t.Fatalf("%q: status %d: %s", query, w.Code, w.Body.String())
		}
		if c := openTestChallenge(t, e, attr(t, w.Body.String(), "data-challenge")); c.Bind != want {
			t.Fatalf("%q: bind %q want %q", query, c.Bind, want)
		}
	}
}

func TestFrameBindInvalid(t *testing.T) {
	e := newEnvWidget(t, nil, challengeFS())
	for _, query := range []string{
		"&b=", "&b", "&b=a&b=b", "&b=a%20b", "&b=a%2Bb", "&b=" + strings.Repeat("a", 129),
		// url.Values drops these pairs, so b would silently go missing.
		"&b=a;b", "&b=%zz",
		// Any query that does not parse is refused, whatever pair is at fault.
		"&b=abc&x=%zz", "&x=%zz",
	} {
		w := getFrame(e, query)
		wantError(t, w, http.StatusBadRequest, "bad_request")
		if strings.Contains(w.Body.String(), "data-challenge") {
			t.Fatalf("%q: a frame was rendered: %s", query, w.Body.String())
		}
	}
	long := strings.Repeat("a", 128)
	w := getFrame(e, "&b="+long)
	if w.Code != http.StatusOK {
		t.Fatalf("128 characters: status %d: %s", w.Code, w.Body.String())
	}
	if c := openTestChallenge(t, e, attr(t, w.Body.String(), "data-challenge")); c.Bind != long {
		t.Fatalf("128 characters: bind %q", c.Bind)
	}
	// The key is checked first: a bad key stays 403 whatever b holds.
	if w := e.do(httptest.NewRequest("GET", "/widget/v1/frame?k=nope&b=", nil)); w.Code != http.StatusForbidden {
		t.Fatalf("bad key with bad b: %d", w.Code)
	}
}

// ticketFS is widgetFS with a frame document that carries the ticket switch.
func ticketFS() fstest.MapFS {
	fsys := widgetFS()
	fsys["frame.html"] = &fstest.MapFile{Data: []byte(`<script data-ticket="{{if .Ticket}}1{{end}}"></script>`)}
	return fsys
}

func TestFrameTicketSwitch(t *testing.T) {
	for on, want := range map[bool]string{true: "1", false: ""} {
		e := newEnvWidget(t, func(c *config.Config, _ *fakeStore) { c.WidgetVisitorTicket = on }, ticketFS())
		if got := attr(t, getFrame(e, "").Body.String(), "data-ticket"); got != want {
			t.Fatalf("switch %v: data-ticket %q", on, got)
		}
	}
}

func TestReportFingerprint(t *testing.T) {
	e := newEnv(t, nil)
	ch, id := mintTestChallenge(t, e, "https://shop.example")
	out := postReport(t, e, widgetBody(t, e, ch, id))
	fp, _ := out["fingerprint"].(string)
	if out["verdict"] != "pass" || !fpPattern.MatchString(fp) {
		t.Fatalf("outcome %v", out)
	}
	if c := parseTestToken(t, out["token"]); c.Fingerprint != fp {
		t.Fatalf("fp claim %q, response %q", c.Fingerprint, fp)
	}
	if rep := findReport(t, e, id); rep.DeviceHash != fp || rep.DeviceHash == rep.Thumbmark {
		t.Fatalf("device hash %q thumbmark %q, response %q", rep.DeviceHash, rep.Thumbmark, fp)
	}
}

func TestReportFingerprintIgnoresAddress(t *testing.T) {
	e := newEnv(t, nil)
	post := func(addr string) (fp any, thumbmark string) {
		t.Helper()
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		r := widgetReportReq(t, e.key, marshal(t, widgetBody(t, e, ch, id)))
		h := widgetHolder(t)
		h.RemoteAddr = netip.MustParseAddrPort(addr)
		out := decodeResp(t, e.do(r.WithContext(WithHolder(r.Context(), h))))
		rep := findReport(t, e, id)
		if rep.IP == nil || rep.IP.String() != h.RemoteAddr.Addr().String() {
			t.Fatalf("stored ip %v want %s", rep.IP, addr)
		}
		return out["fingerprint"], rep.Thumbmark
	}
	fp1, tm1 := post("203.0.113.42:5555")
	e.intel.lookup.ASN, e.intel.lookup.ASOrg = 64497, "Another Network"
	fp2, tm2 := post("198.51.100.7:5555")
	if fp1 == nil || fp1 != fp2 {
		t.Fatalf("fingerprints %v and %v", fp1, fp2)
	}
	if tm1 == tm2 {
		t.Fatalf("thumbmark %q did not change with the address", tm1)
	}
}

func TestReportFingerprintIgnoresClientIP(t *testing.T) {
	e := newEnv(t, nil)
	post := func(ip any) (fp any, thumbmark string) {
		t.Helper()
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		body := widgetBody(t, e, ch, id)
		if ip != nil {
			body["components"].(map[string]any)["ip"] = ip
		}
		out := postReport(t, e, body)
		return out["fingerprint"], findReport(t, e, id).Thumbmark
	}
	// TestReportThumbmarkUnchanged pins both hashes of the report without one.
	wantFP, wantTM := post(nil)
	if wantFP == nil {
		t.Fatal("no fingerprint")
	}
	for _, ip := range []any{"192.0.2.1", map[string]any{"address": "192.0.2.2"}} {
		if fp, tm := post(ip); fp != wantFP || tm != wantTM {
			t.Fatalf("ip %v: fingerprint %v want %v, thumbmark %q want %q", ip, fp, wantFP, tm, wantTM)
		}
	}
}

func TestReportThumbmarkUnchanged(t *testing.T) {
	e := newEnv(t, nil)
	ch, id := mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	var req *http.Request
	postReport(t, e, body, func(r *http.Request) { req = r })
	rep := findReport(t, e, id)

	client := body["components"].(map[string]any)
	sc, _ := serverComponents(req, widgetHolder(t).Snapshot(), newEdgeConfig(e.cfg).evaluate(req, nil, append(slices.Clone(testHeaderOrder), "Origin")),
		e.cfg, netip.MustParseAddr("203.0.113.42"), e.intel.lookup)
	if sc["ip"] == nil {
		t.Fatalf("server components carry no ip: %v", sc)
	}
	want := fingerprint.Hash(fingerprint.Merge(client, filterLikeClient(sc, client, widgetReportOptions)))
	if rep.Thumbmark != want {
		t.Fatalf("thumbmark %q want %q", rep.Thumbmark, want)
	}
	// The device hash is the same merge without the ip component.
	delete(sc, "ip")
	want = fingerprint.Hash(fingerprint.Merge(client, filterLikeClient(sc, client, widgetReportOptions)))
	if rep.DeviceHash != want {
		t.Fatalf("device hash %q want %q", rep.DeviceHash, want)
	}
}

func TestReportFingerprintWithoutToken(t *testing.T) {
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { c.WidgetPassMaxDanger = 0 })
	wantUnverified := func(out map[string]any, id, verdict string) {
		t.Helper()
		fp, _ := out["fingerprint"].(string)
		if _, token := out["token"]; out["verdict"] != verdict || token || !fpPattern.MatchString(fp) {
			t.Fatalf("%s outcome %v", verdict, out)
		}
		if rep := findReport(t, e, id); rep.DeviceHash != fp {
			t.Fatalf("%s: stored %q, response %q", verdict, rep.DeviceHash, fp)
		}
	}
	wantInvalid := func(out map[string]any) {
		t.Helper()
		if out["verdict"] != "invalid" || len(out) != 1 {
			t.Fatalf("invalid outcome %v", out)
		}
	}

	ch, id := mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	wantUnverified(postReport(t, e, body, dropAcceptLanguage), id, "inconclusive")
	wantInvalid(postReport(t, e, body, dropAcceptLanguage)) // duplicate

	ch, id = mintTestChallenge(t, e, "https://shop.example")
	body = widgetBody(t, e, ch, id)
	for i := 0; ; i++ {
		if c := strconv.Itoa(i); !widgettoken.VerifyPoW(id, c, e.cfg.PowBits) {
			body["pow"] = c
			break
		}
	}
	wantUnverified(postReport(t, e, body), id, "pow_failed")

	ch, id = mintTestInteractiveChallenge(t, e, "https://shop.example", e.cfg.PowBits)
	wantInvalid(postReport(t, e, widgetBody(t, e, ch, id)))
}

func TestReportBindClaim(t *testing.T) {
	e := newEnv(t, nil)
	ch, id := mintBoundChallenge(e, "https://shop.example", "abc")
	out := postReport(t, e, widgetBody(t, e, ch, id))
	if p := tokenPayload(t, out["token"]); p["bind"] != "abc" {
		t.Fatalf("payload %v", p)
	}
	if rep := findReport(t, e, id); rep.Bind != "abc" {
		t.Fatalf("stored bind %q", rep.Bind)
	}

	ch, id = mintTestChallenge(t, e, "https://shop.example")
	out = postReport(t, e, widgetBody(t, e, ch, id))
	p := tokenPayload(t, out["token"])
	if v, ok := p["bind"]; ok {
		t.Fatalf("bind claim %v on an unbound report", v)
	}
	if rep := findReport(t, e, id); rep.Bind != "" {
		t.Fatalf("stored bind %q", rep.Bind)
	}
}

func TestReportBindCannotBeSetByBody(t *testing.T) {
	e := newEnv(t, nil)
	for _, bind := range []string{"", "abc"} {
		ch, id := mintBoundChallenge(e, "https://shop.example", bind)
		body := widgetBody(t, e, ch, id)
		body["bind"] = "evil"
		p := tokenPayload(t, postReport(t, e, body)["token"])
		if got, ok := p["bind"]; ok != (bind != "") || ok && got != bind {
			t.Fatalf("challenge bind %q: claim %v (present %v)", bind, got, ok)
		}
		if rep := findReport(t, e, id); rep.Bind != bind {
			t.Fatalf("challenge bind %q: stored %q", bind, rep.Bind)
		}
	}
}

func TestInteractCarriesBindAndFingerprint(t *testing.T) {
	e := newEnv(t, interactConfig)
	// offer reports inconclusively on a challenge bound to "abc" and returns
	// the interact body for the offered challenge, with the report's fingerprint.
	offer := func() (body map[string]any, id string, fp any) {
		t.Helper()
		ch, id := mintBoundChallenge(e, "https://shop.example", "abc")
		out := postReport(t, e, widgetBody(t, e, ch, id), dropAcceptLanguage)
		staged, _ := path(out, "interactive", "challenge").(string)
		if c := openTestChallenge(t, e, staged); c.Bind != "abc" || c.Stage != widgettoken.StageInteractive {
			t.Fatalf("offer %+v", c)
		}
		if out["fingerprint"] == nil {
			t.Fatalf("report outcome %v", out)
		}
		return interactReqBody(t, staged, id, interactBits, cleanTrace()), id, out["fingerprint"]
	}

	for _, extra := range []map[string]any{nil, {"bind": "evil"}} {
		body, id, fp := offer()
		maps.Copy(body, extra)
		out := postInteract(t, e, body)
		if out["verdict"] != "interactive" || out["fingerprint"] != fp {
			t.Fatalf("extra %v: outcome %v, report fingerprint %v", extra, out, fp)
		}
		if c := parseTestToken(t, out["token"]); c.Bind != "abc" || c.Fingerprint != fp {
			t.Fatalf("extra %v: claims %+v", extra, c)
		}
		if rep := findReport(t, e, id); rep.Bind != "abc" {
			t.Fatalf("extra %v: stored bind %q", extra, rep.Bind)
		}
	}

	body, _, fp := offer()
	body["trace"].(map[string]any)["trusted"] = false
	if out := postInteract(t, e, body); out["verdict"] != "interactive_failed" || out["fingerprint"] != fp || out["token"] != nil {
		t.Fatalf("failed outcome %v, report fingerprint %v", out, fp)
	}

	// A row from before the device hash has none: no field and no claim.
	body, id, _ := offer()
	for i := range e.store.reports {
		if e.store.reports[i].ID == id {
			e.store.reports[i].DeviceHash = ""
		}
	}
	out := postInteract(t, e, body)
	if _, ok := out["fingerprint"]; ok || out["verdict"] != "interactive" {
		t.Fatalf("old row outcome %v", out)
	}
	if v, ok := tokenPayload(t, out["token"])["fp"]; ok {
		t.Fatalf("old row fp claim %v", v)
	}
}

func TestReportLongChallenge(t *testing.T) {
	bind := strings.Repeat("b", 128)
	// longChallenge pads the origin until the challenge is size bytes.
	longChallenge := func(e *env, size int) (string, string) {
		t.Helper()
		origin := "https://"
		for {
			origin += "a"
			ch, id := mintBoundChallenge(e, origin, bind)
			if len(ch) == size {
				return ch, id
			}
			if len(ch) > size {
				t.Fatalf("no challenge of %d bytes", size)
			}
		}
	}

	e := newEnv(t, nil)
	ch, id := longChallenge(e, 1000)
	if out := postReport(t, e, widgetBody(t, e, ch, id)); out["verdict"] != "pass" {
		t.Fatalf("1000 bytes: %v", out)
	}
	if rep := findReport(t, e, id); rep.Bind != bind {
		t.Fatalf("stored bind %q", rep.Bind)
	}
	ch, id = mintTestChallenge(t, e, "https://shop.example")
	body := widgetBody(t, e, ch, id)
	body["challenge"] = strings.Repeat("a", 1025)
	if out := postReport(t, e, body); out["verdict"] != "invalid" || len(out) != 1 {
		t.Fatalf("1025 bytes: %v", out)
	}

	// The interactive-stage challenge is longer still and must be redeemable.
	e = newEnv(t, interactConfig)
	ch, id = longChallenge(e, 900)
	out := postReport(t, e, widgetBody(t, e, ch, id), dropAcceptLanguage)
	staged, _ := path(out, "interactive", "challenge").(string)
	if len(staged) <= 900 {
		t.Fatalf("offer %v", out)
	}
	if out := postInteract(t, e, interactReqBody(t, staged, id, interactBits, cleanTrace())); out["verdict"] != "interactive" {
		t.Fatalf("interact with %d bytes: %v", len(staged), out)
	}
}

func TestTokenTooLong(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, _ *fakeStore) {
		c.WidgetIssuer = "https://" + strings.Repeat("a", 1392)
	})
	ch, id := mintTestChallenge(t, e, "https://shop.example")
	out := postReport(t, e, widgetBody(t, e, ch, id))
	if _, token := out["token"]; out["verdict"] != "pass" || token || out["fingerprint"] == nil {
		t.Fatalf("outcome %v", out)
	}
	wantNoVisitor(t, out)
	if !strings.Contains(e.logs.String(), widgettoken.ErrTokenTooLong.Error()) {
		t.Fatalf("the failure is not logged: %s", e.logs.String())
	}
}
