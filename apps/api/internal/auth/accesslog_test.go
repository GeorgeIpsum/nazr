package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nazr/api/internal/store"
)

// unwrapOnly is a response writer wrapper whose only extra method is Unwrap.
type unwrapOnly struct{ http.ResponseWriter }

func (u unwrapOnly) Unwrap() http.ResponseWriter { return u.ResponseWriter }

// noting records the codes WriteError hands it.
type noting struct {
	http.ResponseWriter
	codes []string
}

func (n *noting) NoteErrorCode(code string)   { n.codes = append(n.codes, code) }
func (n *noting) Unwrap() http.ResponseWriter { return n.ResponseWriter }

// selfWrapped returns itself from Unwrap.
type selfWrapped struct{ http.ResponseWriter }

func (s selfWrapped) Unwrap() http.ResponseWriter { return s }

func TestWriteErrorNotesTheCode(t *testing.T) {
	// Through two wrappers that have only Unwrap, to the first writer that
	// takes the code, and no further.
	inner := &noting{ResponseWriter: httptest.NewRecorder()}
	outer := &noting{ResponseWriter: unwrapOnly{inner}}
	WriteError(unwrapOnly{unwrapOnly{outer}}, http.StatusForbidden, "key_revoked", "revoked")
	if len(outer.codes) != 1 || outer.codes[0] != "key_revoked" || len(inner.codes) != 0 {
		t.Fatalf("outer %v, inner %v", outer.codes, inner.codes)
	}
	// A plain writer, a wrapped plain writer and a wrapper around itself: the
	// body is written and nothing else happens.
	for _, wrap := range []func(http.ResponseWriter) http.ResponseWriter{
		func(w http.ResponseWriter) http.ResponseWriter { return w },
		func(w http.ResponseWriter) http.ResponseWriter { return unwrapOnly{unwrapOnly{w}} },
		func(w http.ResponseWriter) http.ResponseWriter { return selfWrapped{w} },
	} {
		rr := httptest.NewRecorder()
		w := wrap(rr)
		WriteError(w, http.StatusNotFound, "not_found", "not found")
		if rr.Code != http.StatusNotFound || errCode(t, rr) != "not_found" {
			t.Fatalf("status %d body %s", rr.Code, rr.Body.String())
		}
	}
	noteErrorCode(unwrapOnly{nil}, "x") // a nil Unwrap ends the walk
}

func TestMiddlewareOnKey(t *testing.T) {
	revokedAt := time.Now()
	one := 1
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tests := []struct {
		name    string
		key     *store.APIKey
		header  string
		limiter Limiter
		origin  string
		status  int
		calls   int
	}{
		{"allowed", &store.APIKey{ID: "k1"}, testKey, NewMemoryLimiter(time.Now), "", http.StatusNoContent, 1},
		{"revoked", &store.APIKey{ID: "k1", RevokedAt: &revokedAt}, testKey, NewMemoryLimiter(time.Now), "", http.StatusForbidden, 1},
		{"origin refused", &store.APIKey{ID: "k1", AllowedOrigins: []string{"https://a.example"}}, testKey, NewMemoryLimiter(time.Now),
			"https://b.example", http.StatusForbidden, 1},
		{"rate limited", &store.APIKey{ID: "k1", RateLimitPerMinute: &one}, testKey, denyLimiter{}, "", http.StatusTooManyRequests, 1},
		{"unknown key", nil, testKey, NewMemoryLimiter(time.Now), "", http.StatusForbidden, 0},
		{"malformed key", &store.APIKey{ID: "k1"}, "nzr_short", NewMemoryLimiter(time.Now), "", http.StatusForbidden, 0},
		{"missing key", &store.APIKey{ID: "k1"}, "", NewMemoryLimiter(time.Now), "", http.StatusForbidden, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []*store.APIKey
			var sawRequest bool
			mw := MiddlewareOpts(&fakeResolver{key: tc.key}, tc.limiter, 600, nil, MiddlewareOptions{
				OnKey: func(r *http.Request, k *store.APIKey) {
					got = append(got, k)
					sawRequest = r != nil && r.URL.Path == "/x"
				}})
			hdr := map[string]string{}
			if tc.header != "" {
				hdr["x-api-key"] = tc.header
			}
			if tc.origin != "" {
				hdr["Origin"] = tc.origin
			}
			if rr := doReq(mw(next), hdr); rr.Code != tc.status {
				t.Fatalf("status %d, want %d", rr.Code, tc.status)
			}
			if len(got) != tc.calls || (tc.calls == 1 && (got[0] != tc.key || !sawRequest)) {
				t.Fatalf("OnKey called %d times with %v, want %d", len(got), got, tc.calls)
			}
		})
	}
	// A lookup that fails resolves no key.
	called := false
	mw := MiddlewareOpts(&fakeResolver{err: errors.New("db down")}, NewMemoryLimiter(time.Now), 600, nil,
		MiddlewareOptions{OnKey: func(*http.Request, *store.APIKey) { called = true }, Logger: slog.New(slog.DiscardHandler)})
	if rr := doReq(mw(next), map[string]string{"x-api-key": testKey}); rr.Code != http.StatusServiceUnavailable || called {
		t.Fatalf("status %d, OnKey called %v", rr.Code, called)
	}
}

// failTouch fails every key touch.
type failTouch struct{ fakeResolver }

func (f *failTouch) TouchKey(context.Context, string) error { return errors.New("touch failed") }

func TestMiddlewareLogger(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	withID := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Request-Id", "01TESTREQUESTID")
			next.ServeHTTP(w, r)
		})
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	lines := func() []map[string]any {
		t.Helper()
		var out []map[string]any
		for l := range strings.Lines(buf.String()) {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("line %q: %v", l, err)
			}
			out = append(out, m)
		}
		buf.Reset()
		return out
	}
	want := func(got []map[string]any, msg, level string, id any) {
		t.Helper()
		if len(got) != 1 || got[0]["msg"] != msg || got[0]["level"] != level || got[0]["request_id"] != id {
			t.Fatalf("lines %v, want one %s line %q with request_id %v", got, level, msg, id)
		}
	}
	hdr := map[string]string{"x-api-key": testKey}

	// The three lines of the middleware, each through the given logger and
	// with the request id of the response.
	mw := MiddlewareOpts(&fakeResolver{err: errors.New("db down")}, NewMemoryLimiter(time.Now), 600, nil, MiddlewareOptions{Logger: logger})
	doReq(withID(mw(next)), hdr)
	want(lines(), "auth: key lookup failed", "ERROR", "01TESTREQUESTID")

	mw = MiddlewareOpts(&fakeResolver{key: &store.APIKey{ID: "k1"}}, errLimiter{}, 600, nil, MiddlewareOptions{Logger: logger})
	if rr := doReq(withID(mw(next)), hdr); rr.Code != http.StatusNoContent {
		t.Fatalf("limiter error must fail open, got %d", rr.Code)
	}
	want(lines(), "auth: rate limiter failed, allowing request", "WARN", "01TESTREQUESTID")

	mw = MiddlewareOpts(&failTouch{fakeResolver{key: &store.APIKey{ID: "k1"}}}, NewMemoryLimiter(time.Now), 600, nil, MiddlewareOptions{Logger: logger})
	doReq(withID(mw(next)), hdr)
	want(lines(), "auth: touch key failed", "WARN", "01TESTREQUESTID")

	// Without an id on the response the line has no request_id field.
	doReq(mw(next), hdr)
	want(lines(), "auth: touch key failed", "WARN", nil)

	// Without the option the default logger is used, as before.
	prev := slog.Default()
	slog.SetDefault(logger)
	defer slog.SetDefault(prev)
	doReq(withID(Middleware(&failTouch{fakeResolver{key: &store.APIKey{ID: "k1"}}}, NewMemoryLimiter(time.Now), 600, nil)(next)), hdr)
	want(lines(), "auth: touch key failed", "WARN", nil)
}
