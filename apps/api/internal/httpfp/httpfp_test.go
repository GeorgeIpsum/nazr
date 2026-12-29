package httpfp

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func chromeReq() (*http.Request, []string) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Host", "x.test")
	r.Header.Set("User-Agent", "UA")
	r.Header.Set("Accept", "*/*")
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	r.Header.Set("Referer", "https://x.test/")
	r.Header.Set("Cookie", "b=2; a=1")
	return r, []string{"Host", "User-Agent", "Accept", "Referer", "Accept-Language", "Cookie"}
}

func TestComponentKeys(t *testing.T) {
	r, order := chromeReq()
	r.Header.Set("Accept-Encoding", "gzip")
	r.Header.Set("Sec-CH-UA", `"Chromium";v="1"`)
	got := slices.Sorted(maps.Keys(Component(r, Order{Names: order})))
	want := []string{"accept", "acceptEncoding", "acceptLanguage", "clientHints", "order", "userAgent"}
	if !slices.Equal(got, want) {
		t.Fatalf("header keys %v, want %v", got, want)
	}
}

func TestAcceptLanguageQ(t *testing.T) {
	r, order := chromeReq()
	c := Component(r, Order{Names: order})
	al := c["acceptLanguage"].(map[string]any)
	if al["raw"] != "en-US,en;q=0.9" {
		t.Fatalf("%v", al)
	}
	want := map[string]any{"en-US": float64(1), "en": 0.9}
	if !reflect.DeepEqual(al["q"], want) {
		t.Fatalf("%#v", al["q"])
	}
	if !reflect.DeepEqual(c["order"], []string{"host", "user-agent", "accept", "referer", "accept-language", "cookie"}) {
		t.Fatalf("%v", c["order"])
	}
	if c["userAgent"] != "UA" || c["accept"] != "*/*" {
		t.Fatalf("%v", c)
	}
	if _, ok := c["acceptEncoding"]; ok {
		t.Fatal("acceptEncoding should be omitted")
	}
	if _, ok := c["clientHints"]; ok {
		t.Fatal("clientHints should be omitted")
	}
}

func TestClientHintsOmittedWhenAbsent(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	c := Component(r, Order{})
	for _, k := range []string{"clientHints", "userAgent", "accept", "acceptEncoding", "acceptLanguage"} {
		if _, ok := c[k]; ok {
			t.Fatalf("%s present", k)
		}
	}
	if o, ok := c["order"].([]string); !ok || o == nil {
		t.Fatalf("order %#v", c["order"])
	}
	r.Header.Set("Sec-CH-UA", `"Chromium";v="1"`)
	r.Header.Set("Sec-CH-UA-Mobile", "?0")
	ch := Component(r, Order{})["clientHints"].(map[string]any)
	if !reflect.DeepEqual(ch, map[string]any{"ua": `"Chromium";v="1"`, "mobile": "?0"}) {
		t.Fatalf("%#v", ch)
	}
}

func TestEffectiveOrder(t *testing.T) {
	r, _ := chromeReq()
	got := EffectiveOrder(r, Order{Names: []string{":method", "Host", "", "accept-language", ":path", "User-Agent"}})
	if !reflect.DeepEqual(got, []string{"Host", "accept-language", "User-Agent"}) {
		t.Fatalf("captured order %v", got)
	}
	sorted := []string{"Accept", "Accept-Language", "Cookie", "Host", "Referer", "User-Agent"}
	for _, in := range [][]string{nil, {}} {
		a, b := EffectiveOrder(r, Order{Names: in}), EffectiveOrder(r, Order{Names: in})
		if !reflect.DeepEqual(a, sorted) || !reflect.DeepEqual(b, sorted) {
			t.Fatalf("fallback for %#v: %v then %v", in, a, b)
		}
	}
	if got := EffectiveOrder(r, Order{Names: []string{":method", ":path"}}); got == nil || len(got) != 0 {
		t.Fatalf("pseudo-only order %#v, want empty and no fallback", got)
	}
}

func TestEffectiveOrderExact(t *testing.T) {
	r, _ := chromeReq()
	// Exact and empty: an empty order, not the sorted fallback.
	for _, names := range [][]string{nil, {}} {
		if got := EffectiveOrder(r, Order{Names: names, Exact: true}); got == nil || len(got) != 0 {
			t.Fatalf("exact empty order %#v, want empty and no fallback", got)
		}
	}
	if o := Component(r, Order{Exact: true})["order"].([]string); o == nil || len(o) != 0 {
		t.Fatalf("component order %#v, want an empty list", o)
	}
	// Exact and non-empty: used as given, pseudo and empty names still dropped.
	got := EffectiveOrder(r, Order{Names: []string{":method", "Via", "", "accept"}, Exact: true})
	if !reflect.DeepEqual(got, []string{"Via", "accept"}) {
		t.Fatalf("exact order %v", got)
	}
}

func TestSortedNames(t *testing.T) {
	r, _ := chromeReq()
	all := []string{"Accept", "Accept-Language", "Cookie", "Host", "Referer", "User-Agent"}
	if got := SortedNames(r, nil); !reflect.DeepEqual(got, all) {
		t.Fatalf("all names %v", got)
	}
	if got := EffectiveOrder(r, Order{}); !reflect.DeepEqual(got, SortedNames(r, nil)) {
		t.Fatalf("fallback %v differs from SortedNames", got)
	}
	skip := func(n string) bool { return strings.EqualFold(n, "cookie") || strings.EqualFold(n, "referer") }
	if got := SortedNames(r, skip); !reflect.DeepEqual(got, []string{"Accept", "Accept-Language", "Host", "User-Agent"}) {
		t.Fatalf("skipped names %v", got)
	}
}
