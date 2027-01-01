package server

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"nazr/api/internal/config"
	"nazr/api/internal/store"
)

const (
	delKeyID     = "7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11"
	delVisitor   = "01KDZ3M8Q2X7W5T9R4B6N0PCAV"
	delThumbmark = "0123456789abcdef0123456789abcdef"
)

func delReq(keyID, body, token string) *http.Request {
	r := httptest.NewRequest("POST", "/admin/keys/"+keyID+"/deletions", strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func delBody(kind, value, rest string) string {
	return `{"selector":{"kind":"` + kind + `","value":"` + value + `"}` + rest + `}`
}

// deletionSeries reads the request counter of one kind and result.
func deletionSeries(t *testing.T, kind, result string) float64 {
	t.Helper()
	return metricValue(t, `nazr_deletion_requests_total{kind="`+kind+`",result="`+result+`"}`)
}

func deletedRows(t *testing.T, table string) float64 {
	t.Helper()
	return metricValue(t, `nazr_deletion_deleted_rows_total{table="`+table+`"}`)
}

func TestAdminDeletionAuth(t *testing.T) {
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { c.AdminToken = "s3cret" })
	wantError(t, e.do(delReq(delKeyID, delBody("visitor", delVisitor, ""), "")), 403, "unauthorized")
	wantError(t, e.do(delReq(delKeyID, delBody("visitor", delVisitor, ""), "wrong")), 403, "unauthorized")
	if len(e.store.deleteCalls) != 0 {
		t.Fatalf("an unauthorized request reached the store: %+v", e.store.deleteCalls)
	}
	// Without an admin token the route does not exist.
	e = newEnv(t, nil)
	wantError(t, e.do(delReq(delKeyID, delBody("visitor", delVisitor, ""), "anything")), 404, "not_found")
	if len(e.store.deleteCalls) != 0 {
		t.Fatalf("the store was called without an admin token: %+v", e.store.deleteCalls)
	}
}

func TestAdminDeletionRequests(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, _ *fakeStore) { c.AdminToken = "s3cret" })
	e.store.deleteFn = func(req store.DeleteRequest) (store.DeletionResult, error) {
		// The real store's validation, so that the route's 400 and 404 are
		// the store's verdicts.
		if req.Kind != store.SelectorVisitor && req.Kind != store.SelectorThumbmark &&
			req.Kind != store.SelectorFrameVisitor && req.Kind != store.SelectorDeviceHash {
			return store.DeletionResult{}, store.ErrInvalidSelector
		}
		if req.Value == "short" {
			return store.DeletionResult{}, store.ErrInvalidSelector
		}
		if req.KeyID != delKeyID {
			return store.DeletionResult{}, store.ErrNotFound
		}
		if req.DryRun {
			return store.DeletionResult{DryRun: true, Complete: true, Matched: true,
				Deleted: store.DeletionCounts{Visitors: 1, Events: 41}}, nil
		}
		return store.DeletionResult{DeletionID: "01KDZ3QH5S8E1Y2D7G9J4KXMTB", Complete: true, Matched: true,
			Deleted:             store.DeletionCounts{Visitors: 1, VisitorThumbmarks: 2, Events: 41},
			LinkedFrameVisitors: 1}, nil
	}

	// Malformed bodies never reach the store.
	for _, body := range []string{``, `nope`, `[]`, `{}`, `{"selector":"x"}`, `{"selector":null}`,
		delBody("visitor", delVisitor, `,"max_visitors":-1`), delBody("visitor", delVisitor, `,"dry_run":"yes"`)} {
		wantError(t, e.do(delReq(delKeyID, body, "s3cret")), 400, "bad_request")
	}
	// A body over NAZR_BODY_LIMIT, as on POST /admin/keys.
	big := delBody("visitor", delVisitor, `,"pad":"`+strings.Repeat("x", e.cfg.BodyLimit)+`"`)
	wantError(t, e.do(delReq(delKeyID, big, "s3cret")), 413, "payload_too_large")
	if len(e.store.deleteCalls) != 0 {
		t.Fatalf("a malformed body reached the store: %+v", e.store.deleteCalls)
	}
	wantError(t, e.do(delReq(delKeyID, delBody("address", "192.0.2.1", ""), "s3cret")), 400, "bad_request")
	wantError(t, e.do(delReq(delKeyID, delBody("thumbmark", "short", ""), "s3cret")), 400, "bad_request")
	// A key id that is not a UUID, and one that names no key.
	wantError(t, e.do(delReq("nope", delBody("visitor", delVisitor, ""), "s3cret")), 404, "not_found")
	wantError(t, e.do(delReq("7b0e5a52-3d0c-4d5e-9d0a-000000000000", delBody("visitor", delVisitor, ""), "s3cret")), 404, "not_found")

	okBefore, rowsBefore := deletionSeries(t, "visitor", DeletionOK), deletedRows(t, "events")
	n := len(e.store.deleteCalls)
	w := e.do(delReq(delKeyID, delBody("visitor", delVisitor, `,"follow_nonce":true,"max_visitors":3`), "s3cret"))
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	want := `{"deletion_id":"01KDZ3QH5S8E1Y2D7G9J4KXMTB","dry_run":false,"complete":true,"matched":true,` +
		`"deleted":{"visitors":1,"visitor_thumbmarks":2,"events":41,"widget_visitors":0,"widget_visitor_hashes":0,"widget_reports":0,"client_logs":0},` +
		`"linked":{"page_visitors":0,"frame_visitors":1}}` + "\n"
	if w.Body.String() != want {
		t.Fatalf("body\n got %s want %s", w.Body.String(), want)
	}
	got := e.store.deleteCalls[n]
	rid := w.Header().Get("X-Request-Id")
	if got.KeyID != delKeyID || got.Kind != "visitor" || got.Value != delVisitor || !got.FollowNonce || got.MaxVisitors != 3 ||
		got.DryRun || got.Actor != store.ActorAdmin || got.Budget != 20*time.Second || rid == "" || got.RequestID != rid {
		t.Fatalf("store request %+v (X-Request-Id %q)", got, rid)
	}
	if d := deletionSeries(t, "visitor", DeletionOK) - okBefore; d != 1 {
		t.Fatalf("ok counter moved by %v", d)
	}
	if d := deletedRows(t, "events") - rowsBefore; d != 41 {
		t.Fatalf("deleted events counter moved by %v", d)
	}

	// A dry run counts no deleted rows.
	dryBefore, rowsBefore := deletionSeries(t, "thumbmark", DeletionDryRun), deletedRows(t, "events")
	w = e.do(delReq(delKeyID, delBody("thumbmark", delThumbmark, `,"dry_run":true`), "s3cret"))
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 {
		t.Fatalf("dry run %d %s: %v", w.Code, w.Body.String(), err)
	}
	if _, has := resp["deletion_id"]; has || resp["dry_run"] != true || resp["complete"] != true || resp["matched"] != true ||
		resp["deleted"].(map[string]any)["events"] != float64(41) {
		t.Fatalf("dry run body %s", w.Body.String())
	}
	if d := deletionSeries(t, "thumbmark", DeletionDryRun) - dryBefore; d != 1 || deletedRows(t, "events") != rowsBefore {
		t.Fatalf("dry run: counter moved by %v, rows by %v", d, deletedRows(t, "events")-rowsBefore)
	}
	// What the body leaves out stays off: the nonce link is not followed and
	// the guard is the store's default of 1.
	if got := e.store.deleteCalls[len(e.store.deleteCalls)-1]; got.Kind != "thumbmark" || got.Value != delThumbmark || !got.DryRun ||
		got.FollowNonce || got.MaxVisitors != 0 {
		t.Fatalf("store request of the dry run %+v", got)
	}

	// No log line of these requests, the request log's included, holds an
	// identifier; the deletion line has the audit row's fields.
	logs := e.logs.String()
	for _, secret := range []string{delVisitor, delThumbmark, "192.0.2.1"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("the log holds the identifier %q:\n%s", secret, logs)
		}
	}
	var line map[string]any
	for l := range strings.Lines(logs) {
		if strings.Contains(l, `"msg":"visitor data deleted"`) {
			if line != nil {
				t.Fatalf("more than one deletion line:\n%s", logs)
			}
			if err := json.Unmarshal([]byte(l), &line); err != nil {
				t.Fatal(err)
			}
		}
	}
	if line == nil || line["deletion_id"] != "01KDZ3QH5S8E1Y2D7G9J4KXMTB" || line["api_key_id"] != delKeyID || line["kind"] != "visitor" ||
		line["actor"] != "admin" || line["follow_nonce"] != true || line["events"] != float64(41) || line["request_id"] != rid {
		t.Fatalf("deletion line %v in\n%s", line, logs)
	}
	// The line has the audit row's fields and no other: a new field is a new
	// place for an identifier.
	fields := slices.Sorted(maps.Keys(line))
	if want := []string{"actor", "api_key_id", "client_logs", "deletion_id", "events", "follow_nonce", "kind", "level", "msg", "request_id",
		"time", "visitor_thumbmarks", "visitors", "widget_reports", "widget_visitor_hashes", "widget_visitors"}; !slices.Equal(fields, want) {
		t.Fatalf("fields of the deletion line %v, want %v", fields, want)
	}
	if !strings.Contains(logs, `"path":"/admin/keys/`+delKeyID+`/deletions"`) {
		t.Fatalf("no request log line for the route:\n%s", logs)
	}
}

func TestAdminDeletionOutcomes(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, _ *fakeStore) { c.AdminToken = "s3cret" })
	body := delBody("device_hash", delThumbmark, "")
	series := func(result string) float64 { return deletionSeries(t, "device_hash", result) }

	// Nothing matched: 200, zero counts, no deletion_id. Deleting twice is
	// not an error.
	before := series(DeletionNoMatch)
	w := e.do(delReq(delKeyID, body, "s3cret"))
	want := `{"dry_run":false,"complete":true,"matched":false,` +
		`"deleted":{"visitors":0,"visitor_thumbmarks":0,"events":0,"widget_visitors":0,"widget_visitor_hashes":0,"widget_reports":0,"client_logs":0},` +
		`"linked":{"page_visitors":0,"frame_visitors":0}}` + "\n"
	if w.Code != 200 || w.Body.String() != want || series(DeletionNoMatch)-before != 1 {
		t.Fatalf("no match: %d %s", w.Code, w.Body.String())
	}
	// A dry run that matched nothing still says it was a dry run.
	w = e.do(delReq(delKeyID, delBody("device_hash", delThumbmark, `,"dry_run":true`), "s3cret"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"dry_run":true,"complete":true,"matched":false`) {
		t.Fatalf("dry run without a match: %d %s", w.Code, w.Body.String())
	}

	// The guard refused.
	e.store.deleteFn = func(store.DeleteRequest) (store.DeletionResult, error) {
		return store.DeletionResult{}, &store.TooManyVisitorsError{Matched: 3}
	}
	before = series(DeletionRefused)
	w = e.do(delReq(delKeyID, body, "s3cret"))
	var refused struct {
		Error, Message  string
		MatchedVisitors int `json:"matched_visitors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &refused); err != nil || w.Code != 409 ||
		refused.Error != "too_many_visitors" || refused.Message == "" || refused.MatchedVisitors != 3 {
		t.Fatalf("refusal: %d %s (%v)", w.Code, w.Body.String(), err)
	}
	if series(DeletionRefused)-before != 1 {
		t.Fatal("the refusal was not counted")
	}

	// The time budget ran out: complete false, the counts so far, no id. The
	// same request repeated completes.
	calls := 0
	e.store.deleteFn = func(store.DeleteRequest) (store.DeletionResult, error) {
		calls++
		if calls == 1 {
			return store.DeletionResult{Matched: true, Deleted: store.DeletionCounts{WidgetReports: 7}}, nil
		}
		return store.DeletionResult{DeletionID: "01KDZ3QH5S8E1Y2D7G9J4KXMTB", Complete: true, Matched: true,
			Deleted: store.DeletionCounts{WidgetVisitors: 1, WidgetVisitorHashes: 1, WidgetReports: 2}}, nil
	}
	before, okBefore, rowsBefore := series(DeletionIncomplete), series(DeletionOK), deletedRows(t, "widget_reports")
	w = e.do(delReq(delKeyID, body, "s3cret"))
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), `{"dry_run":false,"complete":false,"matched":true,"deleted":{`) ||
		!strings.Contains(w.Body.String(), `"widget_reports":7`) {
		t.Fatalf("incomplete: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(e.logs.String(), "visitor data deleted") {
		t.Fatal("an incomplete deletion logged a completion")
	}
	w = e.do(delReq(delKeyID, body, "s3cret"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"deletion_id":"01KDZ3QH5S8E1Y2D7G9J4KXMTB","dry_run":false,"complete":true`) {
		t.Fatalf("repeat: %d %s", w.Code, w.Body.String())
	}
	if series(DeletionIncomplete)-before != 1 || series(DeletionOK)-okBefore != 1 || deletedRows(t, "widget_reports")-rowsBefore != 9 {
		t.Fatalf("incomplete %v ok %v rows %v", series(DeletionIncomplete)-before, series(DeletionOK)-okBefore,
			deletedRows(t, "widget_reports")-rowsBefore)
	}

	// A store error.
	e.store.deleteFn = func(store.DeleteRequest) (store.DeletionResult, error) {
		return store.DeletionResult{}, errors.New("connection refused")
	}
	before = series(DeletionError)
	w = e.do(delReq(delKeyID, body, "s3cret"))
	wantError(t, w, 503, "store_unavailable")
	if w.Header().Get("Retry-After") == "" || series(DeletionError)-before != 1 {
		t.Fatalf("store error: Retry-After %q, counter moved by %v", w.Header().Get("Retry-After"), series(DeletionError)-before)
	}
	if strings.Contains(e.logs.String(), delThumbmark) {
		t.Fatalf("the log holds the identifier:\n%s", e.logs.String())
	}
}
