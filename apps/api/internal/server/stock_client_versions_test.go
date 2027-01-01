package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"nazr/api/internal/config"
	"nazr/api/internal/fingerprint"
)

// observationKeys are the keys a stock ThumbmarkJS 1.14.0 client can put in
// the request's top-level "observations" object.
var observationKeys = []string{
	"v", "webglVendorUnmasked", "webglRendererUnmasked", "mediaDecode", "webdriver", "automationGlobals",
	"engineApiMarkers", "navigatorAccessorOverrides", "getterNativeSourceTamper", "hardwareConcurrency",
	"overriddenPrototypeMethods", "adBaitBlocked", "canvasReadbackDiffBytes",
}

func stockBody114(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../testdata/requests/stock-client-body-1.14.0.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := fingerprint.Decode(bytes.NewReader(b), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The 1.14.0 fixture is the 1.12.0 one plus the version string and the
// observations object, and nothing else.
func TestStockBody114Fixture(t *testing.T) {
	old, cur := stockBody(t), stockBody114(t)
	if cur["version"] != "1.14.0" || old["version"] != "1.12.0" {
		t.Fatalf("versions %v and %v", old["version"], cur["version"])
	}
	obs, ok := cur["observations"].(map[string]any)
	if !ok {
		t.Fatalf("observations is %T", cur["observations"])
	}
	for _, k := range observationKeys {
		if _, ok := obs[k]; !ok {
			t.Errorf("observations has no %q", k)
		}
	}
	if len(obs) != len(observationKeys) {
		t.Errorf("observations has %d keys, want %d", len(obs), len(observationKeys))
	}
	if v, _ := obs["v"].(json.Number); v.String() != "1" {
		t.Errorf("observations.v is %v", obs["v"])
	}
	delete(cur, "observations")
	cur["version"] = old["version"]
	if !reflect.DeepEqual(old, cur) {
		t.Fatal("the 1.14.0 body differs from the 1.12.0 body outside version and observations")
	}
}

// A stock 1.14.0 body is served like a stock 1.12.0 body: same status, same
// thumbmark and visitor, and the observations it carries go nowhere.
func TestStockClient114Body(t *testing.T) {
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { c.StoreComponents = true })
	send := func(body map[string]any) map[string]any {
		t.Helper()
		r := thumbmarkReq(t, e.key, marshal(t, body))
		r = r.WithContext(WithHolder(r.Context(), fullHolder(t)))
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "observations") {
			t.Fatalf("response names observations: %s", w.Body.String())
		}
		return decodeResp(t, w)
	}
	old := send(stockBody(t))
	cur := send(stockBody114(t))

	thumb, _ := cur["thumbmark"].(string)
	if thumb == "" || thumb != old["thumbmark"] {
		t.Fatalf("thumbmark %q for 1.14.0, %v for 1.12.0", thumb, old["thumbmark"])
	}
	if cur["visitorId"] == nil || cur["visitorId"] != old["visitorId"] {
		t.Fatalf("visitorId %v for 1.14.0, %v for 1.12.0", cur["visitorId"], old["visitorId"])
	}
	if _, ok := cur["observations"]; ok {
		t.Fatal("response has an observations key")
	}

	if len(e.store.events) != 2 {
		t.Fatalf("%d events stored, want 2", len(e.store.events))
	}
	ev := e.store.events[1]
	var comps map[string]any
	if err := json.Unmarshal(ev.Components, &comps); err != nil || comps["system"] == nil {
		t.Fatalf("components %s: %v", ev.Components, err)
	}
	if _, ok := comps["observations"]; ok {
		t.Fatalf("stored components carry observations: %s", ev.Components)
	}
	for name, raw := range map[string]json.RawMessage{
		"components": ev.Components, "metadata": ev.Metadata, "signals": ev.Signals, "classification": ev.Classification,
	} {
		if bytes.Contains(raw, []byte("observations")) || bytes.Contains(raw, []byte("adBaitBlocked")) {
			t.Fatalf("stored %s carries observations: %s", name, raw)
		}
	}
	if !bytes.Equal(ev.Components, e.store.events[0].Components) {
		t.Fatal("stored components differ between the 1.12.0 and the 1.14.0 body")
	}
}

// observations is an ignored key: a value of the wrong shape inside valid
// JSON is not a reason to refuse the request.
func TestStockClient114MalformedObservations(t *testing.T) {
	e := newEnv(t, nil)
	want := ""
	for _, obs := range []any{nil, "x", json.Number("7"), []any{"a"}, map[string]any{"v": "one", "webdriver": map[string]any{}}} {
		body := stockBody114(t)
		body["observations"] = obs
		w := e.do(thumbmarkReq(t, e.key, marshal(t, body)))
		if w.Code != http.StatusOK {
			t.Fatalf("observations %v: status %d: %s", obs, w.Code, w.Body.String())
		}
		got, _ := decodeResp(t, w)["thumbmark"].(string)
		if want == "" {
			want = got
		}
		if got == "" || got != want {
			t.Fatalf("observations %v: thumbmark %q, want %q", obs, got, want)
		}
	}
}
