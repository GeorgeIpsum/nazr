package classify

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"nazr/api/internal/ipintel"
)

const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

func clean() Input {
	return Input{
		IP:                    ipintel.Lookup{Country: "US"},
		HasTLS:                true,
		UserAgent:             chromeUA,
		AcceptLanguagePresent: true,
		Timezone:              "America/New_York",
	}
}

func active(o Output) []string {
	var s []string
	for k, v := range o.Signals {
		if v {
			s = append(s, k)
		}
	}
	slices.Sort(s)
	return s
}

func TestClassifyTable(t *testing.T) {
	tor := clean()
	tor.IP.Tor = true
	dc := clean()
	dc.IP.Datacenter = true
	wd := clean()
	wd.Webdriver = true
	wd.UserAgent = "Mozilla/5.0 HeadlessChrome/126.0.0.0 Safari/537.36"
	pr := clean()
	pr.IP.PrivateRelay = true
	tz := clean()
	tz.Timezone = "Europe/Berlin"
	all := Input{
		IP:            ipintel.Lookup{Country: "US", Tor: true, VPN: true, Datacenter: true},
		UserAgent:     "Mozilla/5.0 HeadlessChrome/126.0.0.0 Safari/537.36",
		Timezone:      "Europe/Berlin",
		Webdriver:     true,
		JA4Families:   []string{"firefox"},
		H2Fingerprint: knownAutomationH2[0],
	}

	cases := []struct {
		name   string
		in     Input
		level  int
		bot    bool
		signal []string
	}{
		{"clean", clean(), 0, false, nil},
		{"tor", tor, 3, false, []string{"tor_exit"}},
		{"datacenter chrome", dc, 3, false, []string{"datacenter", "datacenter_browser_ua"}},
		{"webdriver headless", wd, 4, true, []string{"headless_ua", "webdriver"}},
		{"private relay", pr, 0, false, nil},
		{"tz mismatch", tz, 1, false, []string{"timezone_country_mismatch"}},
		{"everything", all, 5, true, nil},
	}
	for _, c := range cases {
		o := Classify(c.in)
		if o.DangerLevel != c.level || o.Bot != c.bot {
			t.Errorf("%s: level=%d bot=%v, want %d %v (%v)", c.name, o.DangerLevel, o.Bot, c.level, c.bot, active(o))
		}
		if c.signal != nil && !slices.Equal(active(o), c.signal) {
			t.Errorf("%s: signals %v, want %v", c.name, active(o), c.signal)
		}
		if c.name == "clean" && len(active(o)) != 0 {
			t.Errorf("clean has signals %v", active(o))
		}
		if len(o.Signals) != len(Rules()) {
			t.Errorf("%s: Signals has %d entries, want %d", c.name, len(o.Signals), len(Rules()))
		}
	}
	if o := Classify(pr); !o.PrivateRelay || !Classify(tor).Tor {
		t.Error("ip booleans not propagated")
	}
	if o := Classify(all); !o.VPN || !o.Datacenter {
		t.Error("vpn/datacenter not propagated")
	}
}

func TestUATLSMismatch(t *testing.T) {
	in := clean()
	in.JA4Families = []string{"firefox"}
	if !Classify(in).Signals["ua_tls_mismatch"] {
		t.Error("chrome UA vs firefox corpus should mismatch")
	}
	in.JA4Families = []string{"chrome", "firefox"}
	if Classify(in).Signals["ua_tls_mismatch"] {
		t.Error("chrome in corpus should not mismatch")
	}
	in.UserAgent = chromeUA + " Edg/126.0"
	in.JA4Families = []string{"chrome"}
	if Classify(in).Signals["ua_tls_mismatch"] {
		t.Error("edge should match chrome corpus")
	}
	in.JA4Families = nil
	in.UserAgent = "curl/8.0"
	if Classify(in).Signals["ua_tls_mismatch"] {
		t.Error("empty corpus must not claim")
	}
	in.JA4Families = []string{"firefox"}
	if Classify(in).Signals["ua_tls_mismatch"] {
		t.Error("non-browser UA must not mismatch")
	}
}

func TestUATLSMismatchIOS(t *testing.T) {
	for _, u := range []string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/126.0.6478.54 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/127.0 Mobile/15E148 Safari/605.1.15",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) EdgiOS/126.0 Version/17.0 Mobile/15E148 Safari/604.1",
	} {
		in := clean()
		in.UserAgent = u
		in.JA4Families = []string{"safari"}
		if Classify(in).Signals["ua_tls_mismatch"] {
			t.Errorf("iOS browser vs safari corpus flagged: %s", u)
		}
		in.JA4Families = []string{"chrome"}
		if !Classify(in).Signals["ua_tls_mismatch"] {
			t.Errorf("iOS browser vs chrome-only corpus not flagged: %s", u)
		}
	}
}

func TestCurlObservedH2Pinned(t *testing.T) {
	// Observed from curl 8.x against `nazr serve` (task-14 smoke).
	if !slices.Contains(knownAutomationH2, "3:100;4:10485760;2:0|1048510465|0|m,s,a,p") {
		t.Fatal("observed curl h2 fingerprint missing")
	}
	if !slices.Contains(knownAutomationH2, "3:100;4:10485760;2:0|1048510465|0|m,p,a,s") {
		t.Fatal("documented curl h2 fingerprint missing")
	}
}

// TestRecordedClientsH2 reads the fingerprints of the clients recorded in
// testdata/captures: the browsers must not be in the automation set, and
// curl, Go and Node must be.
func TestRecordedClientsH2(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/captures/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]struct {
		H2 string `json:"h2"`
	}
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	browsers, automation := 0, 0
	for name, c := range recorded {
		if c.H2 == "" {
			t.Fatalf("%s: no h2 fingerprint", name)
		}
		in := clean()
		in.H2Fingerprint = c.H2
		got := Classify(in).Signals["h2_automation"]
		browser := strings.HasPrefix(name, "chromium-") || strings.HasPrefix(name, "firefox-") || strings.HasPrefix(name, "webkit-")
		if browser {
			browsers++
		} else {
			automation++
		}
		if got == browser {
			t.Errorf("%s (%s): h2_automation = %v", name, c.H2, got)
		}
	}
	if browsers != 3 || automation != 5 {
		t.Fatalf("%d browser and %d automation captures, want 3 and 5", browsers, automation)
	}
}

func TestNodeH2Pinned(t *testing.T) {
	// Recorded from Node.js 26.15.1 against `nazr serve` in terminate mode.
	for _, f := range []string{
		"2:0;4:262144|458753|0|a,m,p,s", // fetch (undici)
		"|0|0|m,p,a,s",                  // node:http2, :method then :path
		"|0|0|p,m,a,s",                  // node:http2, :path first
	} {
		if !slices.Contains(knownAutomationH2, f) {
			t.Errorf("%q missing from the automation set", f)
		}
	}
	// A fingerprint that only resembles one is not flagged: the match is exact.
	in := clean()
	in.H2Fingerprint = "|0|0|m,a,s,p"
	if Classify(in).Signals["h2_automation"] {
		t.Error("an unrecorded pseudo-header order was flagged")
	}
	// The set has no duplicate, and none of its entries is a browser preface
	// of the h2fp tests.
	for i, f := range knownAutomationH2 {
		if slices.Contains(knownAutomationH2[i+1:], f) {
			t.Errorf("%q is listed twice", f)
		}
	}
	for _, f := range []string{
		"1:65536;2:0;4:6291456;6:262144|15663105|0|m,a,s,p",
		"1:65536;4:131072;5:16384|12517377|3:0:0:201,5:0:0:101,7:0:0:1,9:0:7:1,11:0:3:1,13:0:0:241|m,p,a,s",
	} {
		if slices.Contains(knownAutomationH2, f) {
			t.Errorf("browser preface %q is in the automation set", f)
		}
	}
}

func TestMissingAcceptLanguage(t *testing.T) {
	in := clean()
	in.AcceptLanguagePresent = false
	if !Classify(in).Signals["missing_accept_language"] {
		t.Error("browser without Accept-Language")
	}
	in.UserAgent = "curl/8.0"
	if Classify(in).Signals["missing_accept_language"] {
		t.Error("curl without Accept-Language is normal")
	}
}

func TestTimezoneMismatchEdges(t *testing.T) {
	in := clean()
	in.Timezone = "Mars/Olympus"
	if Classify(in).Signals["timezone_country_mismatch"] {
		t.Error("unknown tz")
	}
	in.Timezone = "Europe/Berlin"
	in.IP.Country = ""
	if Classify(in).Signals["timezone_country_mismatch"] {
		t.Error("empty country")
	}
	in.IP.Country = "de"
	if Classify(in).Signals["timezone_country_mismatch"] {
		t.Error("case-insensitive match")
	}
}

func TestH2Automation(t *testing.T) {
	in := clean()
	in.H2Fingerprint = "1:65536;2:0;4:6291456;6:262144|15663105|0|m,a,s,p"
	if Classify(in).Signals["h2_automation"] {
		t.Error("chrome h2 flagged")
	}
	for _, f := range knownAutomationH2 {
		in.H2Fingerprint = f
		if !Classify(in).Signals["h2_automation"] {
			t.Errorf("%q not flagged", f)
		}
	}
}

func TestTimezoneCountries(t *testing.T) {
	if got := TimezoneCountries("America/New_York"); !slices.Equal(got, []string{"US"}) {
		t.Errorf("got %v", got)
	}
	if got := TimezoneCountries("Europe/Zurich"); !slices.Contains(got, "CH") {
		t.Errorf("got %v", got)
	}
	if got := TimezoneCountries("US/Eastern"); !slices.Equal(got, []string{"US"}) {
		t.Errorf("alias: %v", got)
	}
	if got := TimezoneCountries("Asia/Calcutta"); !slices.Contains(got, "IN") {
		t.Errorf("alias: %v", got)
	}
	if got := TimezoneCountries("Nope/Nowhere"); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestRules(t *testing.T) {
	r := Rules()
	if len(r) != 12 {
		t.Fatalf("len = %d", len(r))
	}
}

func TestCanvasProbeAnomalySignal(t *testing.T) {
	base := Input{UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		AcceptLanguagePresent: true, HasTLS: true}
	off := Classify(base)
	base.CanvasProbeAnomaly = true
	on := Classify(base)
	if v, ok := off.Signals["canvas_probe_anomaly"]; !ok || v {
		t.Fatalf("off: present=%v value=%v", ok, v)
	}
	if !on.Signals["canvas_probe_anomaly"] {
		t.Fatal("signal not set")
	}
	if on.DangerLevel != off.DangerLevel+1 {
		t.Fatalf("danger %d vs %d", on.DangerLevel, off.DangerLevel)
	}
	if on.Bot {
		t.Fatal("flag alone set Bot")
	}
}
