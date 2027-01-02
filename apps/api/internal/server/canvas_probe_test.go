package server

import (
	"net/http"
	"strings"
	"testing"

	"nazr/api/internal/config"
)

// TestValidCanvasProbe pins the accepted shape: 1 to 64 hex digits in either
// case. The value is stored as sent, so "AB" and "ab" are two probes; a
// change to that is a product decision and flips the upper-case rows here and
// in TestCanvasProbeCaseIsKept.
func TestValidCanvasProbe(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"one digit", "a", true},
		{"64 digits", strings.Repeat("0f", 32), true},
		{"65 digits", strings.Repeat("0f", 32) + "0", false},
		{"odd length", "abc", true},
		{"all digits", "0123456789", true},
		{"lower case", "abcdef", true},
		{"upper case", "ABCDEF", true},
		{"mixed case", "aBcDeF09", true},
		{"g is not hex", "abcg", false},
		{"0x prefix", "0xab", false},
		{"space", "ab cd", false},
		{"trailing newline", "abcd\n", false},
		{"dash", "ab-cd", false},
		{"non-ASCII letter", "abcé", false},
		{"fullwidth digit", "１２", false},
		{"NUL", "ab\x00", false},
	} {
		if got := validCanvasProbe(tc.in); got != tc.want {
			t.Errorf("%s: validCanvasProbe(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

// The probe is stored and compared as sent: no case folding.
func TestCanvasProbeCaseIsKept(t *testing.T) {
	_, ev, code := postProbe(t, "A1B2c3", true)
	if code != http.StatusOK || ev.CanvasProbe != "A1B2c3" {
		t.Fatalf("code %d stored %q, want the value as sent", code, ev.CanvasProbe)
	}
	// The body sends a1b2c3; a dominant value differing only in case is an anomaly.
	resp, _ := probeSignalResp(t, true, "A1B2C3", true)
	if path(resp, "info", "signals", "canvas_probe_anomaly") != true {
		t.Fatalf("signals %v: a dominant probe differing only in case must count as different", path(resp, "info", "signals"))
	}
}

// A failing dominant-probe query does not fail the request: it answers 200,
// leaves the signal out as for an unestablished cohort, stores the event and
// logs the error.
func TestCanvasProbeDominantStoreError(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, s *fakeStore) {
		c.CanvasProbeScoring = true
		// A dominant value that would be an anomaly if the error were ignored.
		s.domValue, s.domEstablished, s.domErr = "ffffff", true, errBoom
	})
	body := stockBody(t)
	body["canvas_probe"] = "a1b2c3"
	w := e.do(thumbmarkReq(t, e.key, marshal(t, body)))
	if w.Code != http.StatusOK {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	resp := decodeResp(t, w)
	if _, ok := path(resp, "info", "signals").(map[string]any)["canvas_probe_anomaly"]; ok {
		t.Fatalf("signal present after a store error: %v", path(resp, "info", "signals"))
	}
	if e.store.domCalls != 1 {
		t.Fatalf("dominant probe queries %d, want 1", e.store.domCalls)
	}
	if len(e.store.events) != 1 || e.store.events[0].CanvasProbe != "a1b2c3" {
		t.Fatalf("events %+v", e.store.events)
	}
	if strings.Contains(string(e.store.events[0].Signals), "canvas_probe_anomaly") {
		t.Fatalf("stored signals carry the signal: %s", e.store.events[0].Signals)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "dominant canvas probe failed") || !strings.Contains(logs, errBoom.Error()) ||
		!strings.Contains(logs, resp["requestId"].(string)) {
		t.Fatalf("error not logged with the request id: %s", logs)
	}
}
