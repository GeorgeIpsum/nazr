package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"nazr/api/internal/auth"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/tlsfp"
	"nazr/api/internal/widgettoken"
)

// failingLimiter is a limiter whose backend is down.
type failingLimiter struct{ calls int }

func (f *failingLimiter) Allow(context.Context, string, int) (bool, time.Duration, error) {
	f.calls++
	return false, 0, errors.New("redis down")
}

func storeErrors(t *testing.T, op string) float64 {
	t.Helper()
	return metricValue(t, `nazr_store_errors_total{op="`+op+`"}`)
}

// A limiter error allows the request on every route that rate limits, and
// each one is counted: the auth middleware's, /beacon's, /log's and
// siteverify's.
func TestRateLimiterErrorsCounted(t *testing.T) {
	const series = "nazr_rate_limiter_errors_total"
	lim := &failingLimiter{}
	secret, secretHash, secretPrefix := auth.GenerateSecret()
	e := newEnvLimiter(t, func(_ *config.Config, s *fakeStore) {
		if err := s.SetKeySecret(context.Background(), keyID, secretHash, secretPrefix); err != nil {
			t.Fatal(err)
		}
	}, nil, nil, widgettoken.NewStaticKeyring(testSigningKey), nil, lim)

	steps := []struct {
		name string
		req  func() *http.Request
		want int
	}{
		{"thumbmark", func() *http.Request { return thumbmarkReq(t, e.key, marshal(t, stockBody(t))) }, 200},
		{"beacon", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(`{}`))
		}, 204},
		{"log", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/log", strings.NewReader(`{}`))
		}, 204},
		{"siteverify", func() *http.Request {
			return svReq(string(marshal(t, map[string]string{"secret": secret, "token": "not-a-token"})))
		}, 200},
	}
	for i, st := range steps {
		before := metricValue(t, series)
		if w := e.do(st.req()); w.Code != st.want {
			t.Fatalf("%s: status %d, want %d (fail open): %s", st.name, w.Code, st.want, w.Body.String())
		}
		if got := metricValue(t, series) - before; got != 1 {
			t.Fatalf("%s: counter rose by %v, want 1", st.name, got)
		}
		if lim.calls != i+1 {
			t.Fatalf("%s: limiter calls %d, want %d", st.name, lim.calls, i+1)
		}
	}
}

// A limiter that answers, allowing or denying, is not an error.
func TestRateLimiterErrorsNotCountedWithoutError(t *testing.T) {
	const series = "nazr_rate_limiter_errors_total"
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { c.DefaultRateLimit = 1 })
	before := metricValue(t, series)
	if w := e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t)))); w.Code != 200 {
		t.Fatalf("first %d", w.Code)
	}
	wantError(t, e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t)))), 429, "rate_limited")
	if got := metricValue(t, series) - before; got != 0 {
		t.Fatalf("counter rose by %v", got)
	}
}

func TestCountLimiterKeepsNil(t *testing.T) {
	if countLimiter(nil) != nil {
		t.Fatal("a nil limiter must stay nil: handleLog and handleBeacon test for it")
	}
}

// A store error that does not fail the request is counted under its operation.
func TestSwallowedStoreErrorsCounted(t *testing.T) {
	const beaconBody = `{"ua":"` + chromeUA + `","thumbmark":"abc","ja4":"t13d_body"}`
	thumb := func(e *env) *http.Request { return thumbmarkReq(t, e.key, marshal(t, stockBody(t))) }
	beacon := func(*env) *http.Request {
		return httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(beaconBody))
	}
	logReq := func(e *env) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/log", strings.NewReader(`{"m":1}`))
		r.Header.Set("x-api-key", e.key)
		return r
	}
	retain := func(c *config.Config) { c.LogRetention = time.Hour }
	for _, tc := range []struct {
		op     string
		cfg    func(c *config.Config)
		arm    func(e *env) // runs after the env is built
		req    func(e *env) *http.Request
		status int
	}{
		{opTouchKey, nil, func(e *env) { e.store.touchErr = errBoom }, thumb, 200},
		{opInsertEvent, nil, func(e *env) { e.store.eventErr = errBoom }, thumb, 200},
		{opDominantCanvasProbe, func(c *config.Config) { c.CanvasProbeScoring = true },
			func(e *env) { e.store.domErr = errBoom },
			func(e *env) *http.Request {
				body := stockBody(t)
				body["canvas_probe"] = "a1b2c3"
				return thumbmarkReq(t, e.key, marshal(t, body))
			}, 200},
		{opUAJA4Families, nil, func(e *env) { e.store.uaErr = errBoom },
			func(e *env) *http.Request {
				r := thumb(e)
				return r.WithContext(WithHolder(r.Context(), &conn.Holder{TLS: &tlsfp.Result{JA4: "t13d1516h2_8daaf6152771_02713d6af862"}}))
			}, 200},
		{opHasRecentEvent, nil, func(e *env) { e.store.seenErr = errBoom }, beacon, 204},
		{opRecordUAJA4, nil, func(e *env) {
			seedEvent(e, "192.0.2.1", "abc", testNow.Add(-time.Minute))
			e.store.obsErr = errBoom
		}, beacon, 204},
		{opLogKeyLookup, retain, func(e *env) { e.store.findErr = errBoom }, logReq, 204},
		{opInsertClientLog, retain, func(e *env) { e.store.logErr = errBoom }, logReq, 204},
	} {
		t.Run(tc.op, func(t *testing.T) {
			e := newEnv(t, func(c *config.Config, _ *fakeStore) {
				if tc.cfg != nil {
					tc.cfg(c)
				}
			})
			tc.arm(e)
			req := tc.req(e)
			before := storeErrors(t, tc.op)
			if w := e.do(req); w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if got := storeErrors(t, tc.op) - before; got != 1 {
				t.Fatalf("nazr_store_errors_total{op=%q} rose by %v, want 1", tc.op, got)
			}
		})
	}
}

// storeErrorsSum is the sum of nazr_store_errors_total over every op.
func storeErrorsSum(t *testing.T) int {
	t.Helper()
	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	n := 0
	for line := range strings.Lines(w.Body.String()) {
		if rest, ok := strings.CutPrefix(line, "nazr_store_errors_total{"); ok {
			_, v, _ := strings.Cut(rest, "} ")
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				t.Fatalf("%q: %v", line, err)
			}
			n += int(f)
		}
	}
	return n
}

// A store error that fails the request is answered 503 and is not counted as
// swallowed, under any op.
func TestStoreErrorAnswered503NotCounted(t *testing.T) {
	t.Run("thumbmark key lookup", func(t *testing.T) {
		e := newEnv(t, func(_ *config.Config, s *fakeStore) { s.findErr = errBoom })
		before := storeErrorsSum(t)
		wantError(t, e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t)))), 503, "store_unavailable")
		if after := storeErrorsSum(t); after != before {
			t.Fatalf("a 503 was counted as a swallowed store error: %d, was %d", after, before)
		}
	})
	t.Run("thumbmark store ping", func(t *testing.T) {
		e := newEnv(t, func(_ *config.Config, s *fakeStore) { s.pingErr = errBoom })
		before := storeErrorsSum(t)
		wantError(t, e.do(thumbmarkReq(t, e.key, marshal(t, stockBody(t)))), 503, "store_unavailable")
		if after := storeErrorsSum(t); after != before {
			t.Fatalf("a 503 was counted as a swallowed store error: %d, was %d", after, before)
		}
	})
	t.Run("siteverify secret lookup", func(t *testing.T) {
		e := newSiteverifyEnv(t, nil, nil)
		e.store.findErr = errBoom
		before := storeErrorsSum(t)
		wantError(t, e.do(svReq(string(marshal(t, map[string]string{"secret": e.secret, "token": "x"})))), 503, "store_unavailable")
		if after := storeErrorsSum(t); after != before {
			t.Fatalf("a 503 was counted as a swallowed store error: %d, was %d", after, before)
		}
	})
	t.Run("siteverify mark verified", func(t *testing.T) {
		e := newSiteverifyEnv(t, nil, nil)
		id := e.seedReport(&svIP, "")
		e.store.markErr = errBoom
		before := storeErrorsSum(t)
		body := string(marshal(t, map[string]string{"secret": e.secret, "token": svToken(t, testSigningKey, keyID, id)}))
		wantError(t, e.do(svReq(body)), 503, "store_unavailable")
		if after := storeErrorsSum(t); after != before {
			t.Fatalf("a 503 was counted as a swallowed store error: %d, was %d", after, before)
		}
	})
}

// Every op is exported from the start, at zero until its first error, so a
// query over increase() sees the first error of a process. storeErrorOps must
// name every op constant in metrics.go.
func TestStoreErrorOpsExported(t *testing.T) {
	src, err := os.ReadFile("metrics.go")
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\top[A-Z]\w*\s+= "([a-z0-9_]+)"$`).FindAllStringSubmatch(string(src), -1) {
		declared[m[1]] = true
	}
	if len(declared) == 0 {
		t.Fatal("no op constants read from metrics.go")
	}
	listed := map[string]bool{}
	for _, op := range storeErrorOps {
		if listed[op] {
			t.Errorf("op %q is listed twice in storeErrorOps", op)
		}
		listed[op] = true
		if !declared[op] {
			t.Errorf("storeErrorOps has %q, which is not an op constant in metrics.go", op)
		}
	}
	for op := range declared {
		if !listed[op] {
			t.Errorf("op %q is declared in metrics.go but missing from storeErrorOps, so it is not exported at zero", op)
		}
	}

	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	scrape := w.Body.String()
	for _, op := range storeErrorOps {
		if !strings.Contains(scrape, `nazr_store_errors_total{op="`+op+`"} `) {
			t.Errorf("no nazr_store_errors_total series for op %q in a scrape", op)
		}
	}
	if !strings.Contains(scrape, "\nnazr_rate_limiter_errors_total ") {
		t.Error("no nazr_rate_limiter_errors_total series in a scrape")
	}
}
