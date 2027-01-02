package classify

import (
	"strings"
	"testing"
)

func TestCohortKey(t *testing.T) {
	const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	const edgeUA = chromeUA + " Edg/126.0.0.0"
	const firefoxUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:127.0) Gecko/20100101 Firefox/127.0"
	for _, tc := range []struct {
		name  string
		ua    string
		brave bool
		ja4   []string
		want  string
	}{
		{"chrome", chromeUA, false, []string{"chrome"}, "chrome|chrome"},
		{"curl no ja4", "curl/8.4.0", false, nil, "curl|"},
		{"brave", chromeUA, true, []string{"chrome"}, "brave|chrome"},
		// The UA family is matched without regard to case.
		{"upper-case UA", strings.ToUpper(chromeUA), false, []string{"chrome"}, "chrome|chrome"},
		{"mixed-case tool UA", "CuRL/8.4.0", false, nil, "curl|"},
		{"empty UA", "", false, nil, "other|"},
		// Only the first JA4 family counts: the families are not joined, and
		// the order is the caller's (the server passes them sorted).
		{"several families, first wins", chromeUA, false, []string{"chrome", "firefox"}, "chrome|chrome"},
		{"several families, order matters", chromeUA, false, []string{"firefox", "chrome"}, "chrome|firefox"},
		{"empty family list", chromeUA, false, []string{}, "chrome|"},
		{"family is lower-cased", chromeUA, false, []string{"Firefox"}, "chrome|firefox"},
		// Chromium derivatives collapse onto chrome on the TLS side only.
		{"edge family collapses", edgeUA, false, []string{"edge"}, "edge|chrome"},
		{"opera family collapses", chromeUA, false, []string{"opera"}, "chrome|chrome"},
		{"samsung family collapses", chromeUA, false, []string{"samsung"}, "chrome|chrome"},
		{"brave family collapses", chromeUA, true, []string{"brave"}, "brave|chrome"},
		{"upper-case derivative collapses", chromeUA, false, []string{"EDGE"}, "chrome|chrome"},
		{"collapse applies to the first family only", chromeUA, false, []string{"edge", "firefox"}, "chrome|chrome"},
		{"firefox does not collapse", firefoxUA, false, []string{"firefox"}, "firefox|firefox"},
		{"unknown family is kept", chromeUA, false, []string{"curl"}, "chrome|curl"},
	} {
		if got := CohortKey(tc.ua, tc.brave, tc.ja4); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
