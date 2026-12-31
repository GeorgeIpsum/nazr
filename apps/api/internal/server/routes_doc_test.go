package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// docBundleRoutes are the documented forms of the one wildcard bundle route.
var docBundleRoutes = []string{"GET /widget/v1/frame.<hash>.js", "GET /widget/v1/worker.<hash>.js"}

// registeredRoutes reads the mux patterns out of server.go. The mux does not
// list its patterns, so the source is the list; the count check below fails
// when a registration is written in a form the expression does not read.
func registeredRoutes(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	ms := regexp.MustCompile(`mux\.Handle\("([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if n := strings.Count(string(src), "mux.Handle"); n != len(ms) || n == 0 {
		t.Fatalf("server.go has %d mux.Handle registrations, %d read", n, len(ms))
	}
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m[1])
	}
	return out
}

// documentedRoutes returns the "METHOD /path" entries of the routes table in
// docs/protocol.md. A cell such as "`OPTIONS /thumbmark`, `/beacon`, `/log`"
// gives three, the method carrying over; a query string is dropped.
func documentedRoutes(t *testing.T) map[string]bool {
	t.Helper()
	doc, err := os.ReadFile("../../../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(doc), "\n## Routes\n")
	if !ok {
		t.Fatal("docs/protocol.md has no Routes section")
	}
	if i := strings.Index(table, "\n## "); i >= 0 {
		table = table[:i]
	}
	tick := regexp.MustCompile("`([^`]+)`")
	out := map[string]bool{}
	for line := range strings.Lines(table) {
		cells := strings.Split(line, "|")
		if len(cells) < 3 || !strings.HasPrefix(line, "|") {
			continue
		}
		method := ""
		for _, m := range tick.FindAllStringSubmatch(cells[1], -1) {
			entry := m[1]
			if mth, p, ok := strings.Cut(entry, " "); ok {
				method, entry = mth, p
			}
			entry, _, _ = strings.Cut(entry, "?")
			if method != "" && strings.HasPrefix(entry, "/") {
				out[method+" "+entry] = true
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no routes read from the table in docs/protocol.md")
	}
	return out
}

// TestRoutesAreDocumented fails when a route the server registers has no row
// in the routes table of docs/protocol.md, which says that a path not listed
// there answers 404.
func TestRoutesAreDocumented(t *testing.T) {
	documented := documentedRoutes(t)
	for _, pattern := range registeredRoutes(t) {
		var want []string
		switch pattern {
		case "/": // the catch-all that answers 404
			continue
		case "GET /{$}":
			want = []string{"GET /"}
		case "GET /demo/":
			want = []string{"GET /demo/*"}
		case "GET /widget/v1/{bundle}":
			want = docBundleRoutes
		default:
			want = []string{pattern}
		}
		for _, w := range want {
			if !documented[w] {
				t.Errorf("route %q is registered in server.go but %q is not in the routes table of docs/protocol.md", pattern, w)
			}
		}
	}
}
