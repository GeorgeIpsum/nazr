package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"nazr/api/internal/version"
)

func TestVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 || out.String() != version.Version+"\n" || errb.Len() != 0 {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"keys"},
		{"keys", "nope"},
		{"lists"},
		{"lists", "nope"},
	} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 || errb.String() != usage || out.Len() != 0 {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out.String(), errb.String())
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errb); code != 2 ||
		!strings.HasPrefix(errb.String(), `nazr: unknown command "frobnicate"`) || !strings.HasSuffix(errb.String(), usage) {
		t.Errorf("unknown command: exit %d stderr %q", code, errb.String())
	}
	// Every command the usage text names is one run accepts.
	for _, cmd := range []string{"serve", "migrate", "keys create|list|revoke|secret-rotate", "keys purge", "visitors delete", "retention run", "signing rotate|list", "lists refresh", "version"} {
		if !strings.Contains(usage, "\n  "+cmd) {
			t.Errorf("usage does not list %q", cmd)
		}
	}
}

func TestMigrate(t *testing.T) {
	cleanEnv(t)
	var out, errb bytes.Buffer
	if code := run([]string{"migrate"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "NAZR_DATABASE_URL is required") {
		t.Fatalf("no database URL: exit %d stderr %q", code, errb.String())
	}

	t.Setenv("NAZR_DATABASE_URL", newEmptyDB(t))
	applied := regexp.MustCompile(`^migrations applied; version [1-9][0-9]*\n$`)
	errb.Reset()
	if code := run([]string{"migrate"}, &out, &errb); code != 0 || !applied.MatchString(out.String()) {
		t.Fatalf("first run: exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	first := out.String()
	// The schema is there: a key can be created.
	var kout bytes.Buffer
	if code := run([]string{"keys", "create", "--label", "after-migrate"}, &kout, &errb); code != 0 {
		t.Fatalf("keys create after migrate: exit %d: %s", code, errb.String())
	}
	// A second run changes nothing and reports the same version.
	out.Reset()
	if code := run([]string{"migrate"}, &out, &errb); code != 0 || out.String() != first {
		t.Fatalf("second run: exit %d stdout %q, first was %q (stderr %q)", code, out.String(), first, errb.String())
	}
	s := openTestStore(t)
	if ks, err := s.ListKeys(context.Background()); err != nil || len(ks) != 1 {
		t.Fatalf("keys after the second migrate: %v %v", ks, err)
	}

	t.Setenv("NAZR_DATABASE_URL", "postgres://nazr:nazr@127.0.0.1:1/nazr?sslmode=disable&connect_timeout=2")
	errb.Reset()
	if code := run([]string{"migrate"}, &out, &errb); code != 1 || errb.Len() == 0 {
		t.Fatalf("unreachable database: exit %d stderr %q", code, errb.String())
	}
}

func TestKeysListAndRevoke(t *testing.T) {
	cleanEnv(t)
	t.Setenv("NAZR_DATABASE_URL", newTestDB(t))
	var out, errb bytes.Buffer

	// An empty table still prints the header.
	header := []string{"ID", "PREFIX", "LABEL", "ORIGINS", "RATE", "CREATED", "REVOKED"}
	if code := run([]string{"keys", "list"}, &out, &errb); code != 0 {
		t.Fatalf("list exit %d: %s", code, errb.String())
	}
	if rows := strings.Split(strings.TrimSpace(out.String()), "\n"); len(rows) != 1 || !slices.Equal(strings.Fields(rows[0]), header) {
		t.Fatalf("empty list %q", out.String())
	}

	create := func(args ...string) (plain, id string) {
		t.Helper()
		var out bytes.Buffer
		if code := run(append([]string{"keys", "create"}, args...), &out, &errb); code != 0 {
			t.Fatalf("create %v exit %d: %s", args, code, errb.String())
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		return lines[0], strings.Fields(lines[2])[0]
	}
	plainA, idA := create("--label", "plain")
	_, idB := create("--label", "scoped", "--origins", "https://a.test, https://b.test", "--rate", "120")
	if !strings.HasPrefix(plainA, "nzr_") {
		t.Fatalf("key %q has no nzr_ prefix", plainA)
	}

	list := func() map[string][]string {
		t.Helper()
		var out bytes.Buffer
		if code := run([]string{"keys", "list"}, &out, &errb); code != 0 {
			t.Fatalf("list exit %d: %s", code, errb.String())
		}
		rows := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(rows) != 3 || !slices.Equal(strings.Fields(rows[0]), header) {
			t.Fatalf("list output %q", out.String())
		}
		// The plain key is never printed again.
		if strings.Contains(out.String(), plainA) {
			t.Fatalf("list prints a key: %q", out.String())
		}
		byID := map[string][]string{}
		for _, r := range rows[1:] {
			f := strings.Fields(r)
			if len(f) != len(header) {
				t.Fatalf("row %q has %d columns", r, len(f))
			}
			byID[f[0]] = f
		}
		return byID
	}
	rfc3339 := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)
	rows := list()
	a, b := rows[idA], rows[idB]
	if a == nil || b == nil {
		t.Fatalf("created ids %s %s missing from %v", idA, idB, rows)
	}
	// ID, PREFIX, LABEL, ORIGINS, RATE, CREATED, REVOKED
	if !strings.HasPrefix(plainA, "nzr_"+a[1]) || a[2] != "plain" || a[3] != "*" || a[4] != "default" || !rfc3339.MatchString(a[5]) || a[6] != "-" {
		t.Errorf("row of the plain key: %q", a)
	}
	if b[2] != "scoped" || b[3] != "https://a.test,https://b.test" || b[4] != "120" || b[6] != "-" {
		t.Errorf("row of the scoped key: %q", b)
	}

	out.Reset()
	if code := run([]string{"keys", "revoke", idA}, &out, &errb); code != 0 || out.String() != "revoked "+idA+"\n" {
		t.Fatalf("revoke: exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	rows = list()
	if !rfc3339.MatchString(rows[idA][6]) || rows[idB][6] != "-" {
		t.Errorf("after revoke: %q and %q", rows[idA], rows[idB])
	}
	s := openTestStore(t)
	ks, err := s.ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range ks {
		if (k.RevokedAt != nil) != (k.ID == idA) {
			t.Errorf("key %s revoked_at %v", k.ID, k.RevokedAt)
		}
	}
	// Revoking again succeeds and keeps the first time.
	revokedAt := rows[idA][6]
	if code := run([]string{"keys", "revoke", idA}, &out, &errb); code != 0 {
		t.Fatalf("second revoke exit %d: %s", code, errb.String())
	}
	if got := list()[idA][6]; got != revokedAt {
		t.Errorf("revoked time moved from %s to %s", revokedAt, got)
	}

	for name, c := range map[string]struct {
		args []string
		code int
		msg  string
	}{
		"unknown id":   {[]string{"00000000-0000-0000-0000-000000000000"}, 1, `no such key "00000000-0000-0000-0000-000000000000"`},
		"malformed id": {[]string{"not-a-uuid"}, 1, `no such key "not-a-uuid"`},
		"no id":        {nil, 2, "usage: nazr keys revoke <id>"},
		"two ids":      {[]string{idB, idB}, 2, "usage: nazr keys revoke <id>"},
	} {
		var out, errb bytes.Buffer
		if code := run(append([]string{"keys", "revoke"}, c.args...), &out, &errb); code != c.code || !strings.Contains(errb.String(), c.msg) || out.Len() != 0 {
			t.Errorf("%s: exit %d stdout %q stderr %q", name, code, out.String(), errb.String())
		}
	}
	if list()[idB][6] != "-" {
		t.Error("a failed revoke revoked the other key")
	}
}

func TestKeysCreateUsage(t *testing.T) {
	cleanEnv(t)
	for name, c := range map[string]struct {
		args []string
		msg  string
	}{
		"no label":      {nil, "--label is required"},
		"blank label":   {[]string{"--label", "  "}, "--label is required"},
		"negative rate": {[]string{"--label", "x", "--rate", "-1"}, "--rate must be positive"},
		"unknown flag":  {[]string{"--label", "x", "--nope"}, "-nope"},
	} {
		var out, errb bytes.Buffer
		if code := run(append([]string{"keys", "create"}, c.args...), &out, &errb); code != 2 || !strings.Contains(errb.String(), c.msg) || out.Len() != 0 {
			t.Errorf("%s: exit %d stdout %q stderr %q", name, code, out.String(), errb.String())
		}
	}
	// With valid arguments and no database URL nothing is created.
	var out, errb bytes.Buffer
	if code := run([]string{"keys", "list"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "NAZR_DATABASE_URL is required") {
		t.Errorf("no database: exit %d stderr %q", code, errb.String())
	}
}

func TestListsRefresh(t *testing.T) {
	cleanEnv(t)
	tor, err := os.ReadFile("../../testdata/ipintel/tor.txt")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tor.txt":
			_, _ = w.Write(tor)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("NAZR_DATA_DIR", t.TempDir())
	t.Setenv("NAZR_LOG_LEVEL", "error")
	t.Setenv("NAZR_LISTS_DISABLE", "maxmind,datacenter,vpn,ja4db")
	t.Setenv("NAZR_TOR_EXIT_URL", srv.URL+"/tor.txt")
	t.Setenv("NAZR_APPLE_RELAY_URL", srv.URL+"/missing.csv")

	var out, errb bytes.Buffer
	// A source that fails is reported in its row; the exit code stays 0.
	if code := run([]string{"lists", "refresh"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !slices.Equal(strings.Fields(rows[0]), []string{"source", "loaded", "rows", "fetched_at", "last_error"}) {
		t.Fatalf("header %q", rows[0])
	}
	byName := map[string][]string{}
	for _, r := range rows[1:] {
		f := strings.Fields(r)
		byName[f[0]] = f
	}
	wantRows := 0
	for _, l := range strings.Split(string(tor), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			wantRows++
		}
	}
	torRow := byName["tor"]
	if len(torRow) != 4 || torRow[1] != "true" || torRow[2] != strconv.Itoa(wantRows) || torRow[3] == "-" {
		t.Errorf("tor row %q, want loaded with %d rows and a fetch time", torRow, wantRows)
	}
	apple := byName["apple"]
	if len(apple) < 5 || apple[1] != "false" || apple[2] != "0" || apple[3] != "-" || !strings.Contains(strings.Join(apple[4:], " "), "404") {
		t.Errorf("apple row %q, want not loaded with a 404 error", apple)
	}
	if !strings.Contains(errb.String(), "nazr: refresh:") {
		t.Errorf("stderr does not report the failed source: %q", errb.String())
	}

	// An invalid setting stops before any fetch.
	t.Setenv("NAZR_TLS_MODE", "sideways")
	out.Reset()
	errb.Reset()
	if code := run([]string{"lists", "refresh"}, &out, &errb); code != 1 || out.Len() != 0 || !strings.Contains(errb.String(), "NAZR_TLS_MODE") {
		t.Errorf("invalid config: exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}
