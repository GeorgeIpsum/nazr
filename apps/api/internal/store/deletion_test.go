package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Values of the deletion fixture. X is the thumbmark two visitors share, H
// the device hash two frame visitors share.
var (
	tmX, tmY, tmZ = tmh(0x1), tmh(0x2), tmh(0x3)
	dhH, dhG      = tmh(0xd1), tmh(0xd2)
)

// delFixture is a store with two keys and a small world of visitors:
//
//	page A: thumbmarks X and Y, four events (one with nonce n1, one with a
//	        client hash), linked through n1 to frame FA
//	page B: thumbmark X (shared with A), one event
//	page C: thumbmark Z, one event with nonce n2, linked through n2 to FA
//	frame FA: device hashes H and G, three reports (n1 with H, n2 with G, one with H)
//	frame FB: device hash H (shared with FA), one report
//	a report with H that earned no token and names no visitor
//	the other key: a page visitor with X and a frame visitor with H
type delFixture struct {
	testing.TB
	s             *Store
	key, other    string
	now           time.Time
	a, b, c       string
	fa, fb        string
	otherPage     string
	otherFrame    string
	untokenedID   string
	clientHashOfA string
}

var inventory = []string{"visitors", "visitor_thumbmarks", "thumbmark_counts", "events",
	"widget_visitors", "widget_visitor_hashes", "widget_reports", "client_logs"}

func newDelFixture(t testing.TB) *delFixture {
	t.Helper()
	s := newStore(t)
	ctx := context.Background()
	k, err := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.CreateKey(ctx, NewKey{Hash: "b", Prefix: "bbbbbbbb"})
	if err != nil {
		t.Fatal(err)
	}
	f := &delFixture{TB: t, s: s, key: k.ID, other: o.ID, now: time.Now().UTC().Truncate(time.Microsecond),
		clientHashOfA: tmh(0xc1)}
	f.a, f.b, f.c, f.otherPage = newID(), newID(), newID(), newID()
	f.visit(f.key, f.a, tmX, "n1", "")
	f.visit(f.key, f.a, tmX, "", f.clientHashOfA)
	f.visit(f.key, f.a, tmY, "", "")
	f.visit(f.key, f.a, tmY, "", "")
	f.visit(f.key, f.b, tmX, "", "")
	f.visit(f.key, f.c, tmZ, "n2", "")
	f.visit(f.other, f.otherPage, tmX, "n1", "")

	f.fa = f.frame(f.key, "", dhH, "n1")
	f.frame(f.key, f.fa, dhG, "n2")
	f.frame(f.key, f.fa, dhH, "n3")
	f.fb = f.frame(f.key, newID(), dhH, "n4")
	f.otherFrame = f.frame(f.other, "", dhH, "n1")
	f.untokenedID = reportV(t, s, WidgetReport{APIKeyID: f.key, Nonce: "n5", Verdict: "fail", DeviceHash: dhH, CreatedAt: f.now}).ID
	return f
}

// visit is one /thumbmark request as the store sees it: the visitor is
// created when it does not exist, the visit recorded and the event inserted.
func (f *delFixture) visit(keyID, visitorID, thumbmark, nonce, clientHash string) {
	f.Helper()
	ctx := context.Background()
	if v, err := f.s.GetVisitor(ctx, keyID, visitorID); err != nil {
		f.Fatal(err)
	} else if v == nil {
		if _, err := f.s.CreateVisitor(ctx, keyID, visitorID, f.now); err != nil {
			f.Fatal(err)
		}
	}
	if _, _, err := f.s.RecordVisit(ctx, keyID, visitorID, thumbmark, f.now); err != nil {
		f.Fatal(err)
	}
	if err := f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: keyID, VisitorID: visitorID, Thumbmark: thumbmark,
		ClientHash: clientHash, Nonce: nonce, IPHash: "iph", CreatedAt: f.now}); err != nil {
		f.Fatal(err)
	}
}

// frame is one token-earning widget report: the report is stored and its
// frame visitor resolved. ticket names the visitor to continue, "" resolves
// by device hash, and an id that names no visitor forces a new one.
func (f *delFixture) frame(keyID, ticket, deviceHash, nonce string) string {
	f.Helper()
	ctx := context.Background()
	id := newID()
	if err := f.s.InsertWidgetReport(ctx, WidgetReport{ID: id, APIKeyID: keyID, Nonce: nonce, Thumbmark: "tm", Verdict: "pass",
		DeviceHash: deviceHash, CreatedAt: f.now}); err != nil {
		f.Fatal(err)
	}
	in := WidgetVisitorInput{KeyID: keyID, ReportID: id, DeviceHash: deviceHash, TicketVisitorID: ticket, NewID: newID(),
		Since: f.now.Add(-time.Hour), Now: f.now}
	if ticket != "" && count(f, f.s, `SELECT count(*) FROM widget_visitors WHERE id = $1`, ticket) == 0 {
		// Not a ticket: a second device with the same hash. Resolve it as a
		// new visitor by looking outside the match window.
		in.TicketVisitorID, in.Since = "", f.now.Add(time.Hour)
	}
	v, err := f.s.ResolveWidgetVisitor(ctx, in)
	if err != nil {
		f.Fatal(err)
	}
	return v.ID
}

// snapshot counts the rows of every inventory table that name one of ids (a
// page or frame visitor id) and, per table, all rows.
func (f *delFixture) rowsOf(ids ...string) int64 {
	f.Helper()
	return count(f, f.s, `SELECT
		(SELECT count(*) FROM visitors WHERE id = ANY($1)) +
		(SELECT count(*) FROM visitor_thumbmarks WHERE visitor_id = ANY($1)) +
		(SELECT count(*) FROM events WHERE visitor_id = ANY($1)) +
		(SELECT count(*) FROM widget_visitors WHERE id = ANY($1)) +
		(SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($1)) +
		(SELECT count(*) FROM widget_reports WHERE visitor_id = ANY($1))`, ids)
}

func (f *delFixture) totals() map[string]int64 {
	f.Helper()
	m := map[string]int64{}
	for _, tbl := range append(inventory, "deletion_log") {
		m[tbl] = count(f, f.s, `SELECT count(*) FROM `+tbl)
	}
	return m
}

func (f *delFixture) del(req DeleteRequest) DeletionResult {
	f.Helper()
	if req.KeyID == "" {
		req.KeyID = f.key
	}
	if req.Actor == "" {
		req.Actor = ActorCLI
	}
	res, err := f.s.DeleteVisitorData(context.Background(), req)
	if err != nil {
		f.Fatalf("delete %s: %v", req.Kind, err)
	}
	checkCounts(f, f.s)
	return res
}

// wantUntouched fails when a row of one of ids is missing compared with n.
func (f *delFixture) wantRows(what string, want int64, ids ...string) {
	f.Helper()
	if got := f.rowsOf(ids...); got != want {
		f.Errorf("%s: %d rows, want %d", what, got, want)
	}
}

// audit returns the one deletion_log row with id, failing when it is absent.
func (f *delFixture) audit(id string) (kind, actor, key string, follow bool, counts DeletionCounts, text string) {
	f.Helper()
	var raw []byte
	if err := f.s.pool.QueryRow(context.Background(),
		`SELECT kind, actor, api_key_id::text, follow_nonce, counts, row_to_json(d)::text FROM deletion_log d WHERE id = $1`, id).
		Scan(&kind, &actor, &key, &follow, &raw, &text); err != nil {
		f.Fatalf("audit row %q: %v", id, err)
	}
	if err := json.Unmarshal(raw, &counts); err != nil {
		f.Fatal(err)
	}
	return
}

func TestDeleteByVisitor(t *testing.T) {
	f := newDelFixture(t)
	rest := f.rowsOf(f.b, f.c, f.fa, f.fb, f.otherPage, f.otherFrame)
	res := f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.a, RequestID: "req-1", Actor: ActorAdmin})
	want := DeletionCounts{Visitors: 1, VisitorThumbmarks: 2, Events: 4}
	if !res.Complete || !res.Matched || res.DryRun || res.Deleted != want || res.DeletionID == "" {
		t.Fatalf("result %+v, want %+v", res, want)
	}
	if res.LinkedFrameVisitors != 1 || res.LinkedPageVisitors != 0 {
		t.Errorf("linked: %d frame %d page, want 1 and 0", res.LinkedFrameVisitors, res.LinkedPageVisitors)
	}
	f.wantRows("the deleted visitor", 0, f.a)
	f.wantRows("everything else", rest, f.b, f.c, f.fa, f.fb, f.otherPage, f.otherFrame)
	if n := count(t, f.s, `SELECT distinct_visitors FROM thumbmark_counts WHERE api_key_id = $1::uuid AND thumbmark = $2`, f.key, tmX); n != 1 {
		t.Errorf("X is now shared by %d, want 1", n)
	}
	if n := count(t, f.s, `SELECT count(*) FROM thumbmark_counts WHERE api_key_id = $1::uuid AND thumbmark = $2`, f.key, tmY); n != 0 {
		t.Errorf("the count row of Y outlived its last row")
	}
	if n := count(t, f.s, `SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, f.key); n != 2 {
		t.Errorf("visitor_count = %d, want 2", n)
	}

	kind, actor, key, follow, counts, text := f.audit(res.DeletionID)
	if kind != SelectorVisitor || actor != ActorAdmin || key != f.key || follow || counts != want {
		t.Errorf("audit row: %s %s %s %v %+v", kind, actor, key, follow, counts)
	}
	if !strings.Contains(text, `"request_id":"req-1"`) {
		t.Errorf("audit row has no request id: %s", text)
	}
	for _, secret := range []string{f.a, tmX, tmY} {
		if strings.Contains(text, secret) {
			t.Errorf("audit row holds an identifier: %s", text)
		}
	}

	// A second run matches nothing and writes no audit row.
	res = f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.a})
	if !res.Complete || res.Matched || res.DeletionID != "" || res.Deleted.Total() != 0 {
		t.Fatalf("second run: %+v", res)
	}
	if n := count(t, f.s, `SELECT count(*) FROM deletion_log`); n != 1 {
		t.Fatalf("%d audit rows, want 1", n)
	}
	// The next visit with the old id is a new visit: the id names nothing.
	if v, err := f.s.GetVisitor(context.Background(), f.key, f.a); err != nil || v != nil {
		t.Fatalf("the deleted id still resolves: %+v %v", v, err)
	}
	if v, err := f.s.FindVisitorByThumbmark(context.Background(), f.key, tmY, f.now.Add(-time.Hour)); err != nil || v != nil {
		t.Fatalf("the deleted visitor's thumbmark still matches: %+v %v", v, err)
	}
}

func TestDeleteByThumbmark(t *testing.T) {
	f := newDelFixture(t)
	before := f.totals()
	// X is shared by A and B: the guard refuses and deletes nothing.
	_, err := f.s.DeleteVisitorData(context.Background(), DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: tmX, Actor: ActorCLI})
	var tooMany *TooManyVisitorsError
	if !errors.As(err, &tooMany) || tooMany.Matched != 2 {
		t.Fatalf("guard: %v, want a refusal for 2 visitors", err)
	}
	if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a refused deletion changed rows: %v -> %v", before, after)
	}

	rest := f.rowsOf(f.c, f.fa, f.fb, f.otherPage, f.otherFrame)
	res := f.del(DeleteRequest{Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 2})
	// Whole visitors: A's rows under Y go too.
	want := DeletionCounts{Visitors: 2, VisitorThumbmarks: 3, Events: 5}
	if !res.Complete || !res.Matched || res.Deleted != want || res.DeletionID == "" {
		t.Fatalf("result %+v, want %+v", res, want)
	}
	f.wantRows("the deleted visitors", 0, f.a, f.b)
	f.wantRows("everything else", rest, f.c, f.fa, f.fb, f.otherPage, f.otherFrame)
	if n := count(t, f.s, `SELECT count(*) FROM thumbmark_counts WHERE api_key_id = $1::uuid`, f.key); n != 1 {
		t.Errorf("%d count rows under the key, want only Z", n)
	}
	if n := count(t, f.s, `SELECT distinct_visitors FROM thumbmark_counts WHERE api_key_id = $1::uuid AND thumbmark = $2`, f.other, tmX); n != 1 {
		t.Errorf("the other key's count of X = %d, want 1", n)
	}
	if kind, _, _, _, counts, text := f.audit(res.DeletionID); kind != SelectorThumbmark || counts != want || strings.Contains(text, tmX) {
		t.Errorf("audit row: %s %+v %s", kind, counts, text)
	}
	if res := f.del(DeleteRequest{Kind: SelectorThumbmark, Value: tmX}); res.Matched || res.DeletionID != "" {
		t.Fatalf("second run: %+v", res)
	}
}

// A visitor whose rows retention pruned is selected through its events.
func TestDeleteSelectsThroughEvents(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	if _, err := f.s.PruneVisitors(ctx, f.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, f.s, `SELECT count(*) FROM visitors`); n != 0 {
		t.Fatalf("%d visitors after pruning all", n)
	}
	res := f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.c})
	if !res.Matched || res.Deleted != (DeletionCounts{Events: 1}) || res.DeletionID == "" {
		t.Fatalf("by id through events: %+v", res)
	}
	res = f.del(DeleteRequest{Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 2})
	if !res.Matched || res.Deleted != (DeletionCounts{Events: 5}) {
		t.Fatalf("by thumbmark through events: %+v", res)
	}
	f.wantRows("the selected visitors", 0, f.a, f.b, f.c)
	if n := count(t, f.s, `SELECT count(*) FROM events WHERE api_key_id = $1::uuid`, f.other); n != 1 {
		t.Errorf("the other key's event is gone")
	}

	// The same on the frame side: frame visitors are pruned after the match
	// window while their reports stay.
	if _, err := f.s.Prune(ctx, time.Time{}, time.Time{}, f.now.Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	res = f.del(DeleteRequest{Kind: SelectorFrameVisitor, Value: f.fb})
	if !res.Matched || res.Deleted != (DeletionCounts{WidgetReports: 1}) {
		t.Fatalf("frame visitor through reports: %+v", res)
	}
	res = f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: dhH})
	if !res.Matched || res.Deleted != (DeletionCounts{WidgetReports: 4}) {
		t.Fatalf("device hash through reports: %+v", res)
	}
	if n := count(t, f.s, `SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid`, f.key); n != 0 {
		t.Errorf("%d reports remain under the key", n)
	}
	if n := count(t, f.s, `SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid`, f.other); n != 1 {
		t.Errorf("the other key's report is gone")
	}
}

func TestDeleteByFrameVisitor(t *testing.T) {
	f := newDelFixture(t)
	rest := f.rowsOf(f.a, f.b, f.c, f.fb, f.otherPage, f.otherFrame)
	faReports, err := queryStrings(context.Background(), f.s.pool, `SELECT id::text FROM widget_reports WHERE visitor_id = $1`, f.fa)
	if err != nil {
		t.Fatal(err)
	}
	res := f.del(DeleteRequest{Kind: SelectorFrameVisitor, Value: f.fa})
	want := DeletionCounts{WidgetVisitors: 1, WidgetVisitorHashes: 2, WidgetReports: 3}
	if !res.Complete || !res.Matched || res.Deleted != want || res.DeletionID == "" {
		t.Fatalf("result %+v, want %+v", res, want)
	}
	if res.LinkedPageVisitors != 2 || res.LinkedFrameVisitors != 0 {
		t.Errorf("linked: %d page %d frame, want 2 (A and C) and 0", res.LinkedPageVisitors, res.LinkedFrameVisitors)
	}
	f.wantRows("the deleted frame visitor", 0, f.fa)
	f.wantRows("everything else", rest, f.a, f.b, f.c, f.fb, f.otherPage, f.otherFrame)
	if n := count(t, f.s, `SELECT count(*) FROM widget_reports WHERE id = $1`, f.untokenedID); n != 1 {
		t.Errorf("a report that names no visitor was deleted by a visitor id")
	}
	if kind, _, _, _, counts, text := f.audit(res.DeletionID); kind != SelectorFrameVisitor || counts != want || strings.Contains(text, f.fa) {
		t.Errorf("audit row: %s %+v %s", kind, counts, text)
	}
	if res := f.del(DeleteRequest{Kind: SelectorFrameVisitor, Value: f.fa}); res.Matched {
		t.Fatalf("second run: %+v", res)
	}
	// After the deletion (spec section 11.2): a token of a deleted report
	// fails siteverify, because its row is gone. Each of these reports earned
	// a token and was not spent, so a row that was left would be verified.
	ctx := context.Background()
	if len(faReports) != 3 {
		t.Fatalf("%d reports of FA before the deletion, want 3", len(faReports))
	}
	for _, id := range faReports {
		if _, err := f.s.MarkWidgetVerified(ctx, f.key, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("siteverify of a deleted report: %v, want ErrNotFound", err)
		}
	}
	// Section 11.1: the browser's next report still carries its ticket, which
	// names a visitor that no longer exists. G is a hash that only FA showed,
	// so nothing matches it either: a new visitor, and never the deleted id.
	id := newID()
	if err := f.s.InsertWidgetReport(ctx, WidgetReport{ID: id, APIKeyID: f.key, Nonce: "n9", Thumbmark: "tm", Verdict: "pass",
		DeviceHash: dhG, CreatedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	v, err := f.s.ResolveWidgetVisitor(ctx, WidgetVisitorInput{KeyID: f.key, ReportID: id, DeviceHash: dhG, TicketVisitorID: f.fa,
		NewID: newID(), Since: f.now.Add(-time.Hour), Now: f.now})
	if err != nil || v.ID == f.fa || v.Source != "new" {
		t.Fatalf("the old ticket after the deletion: %+v %v, want a new visitor with source new", v, err)
	}
	if n := count(t, f.s, `SELECT count(*) FROM widget_visitors WHERE id = $1`, f.fa); n != 0 {
		t.Fatal("the deleted frame visitor id exists again")
	}
}

func TestDeleteByDeviceHash(t *testing.T) {
	f := newDelFixture(t)
	// A report with H that was offered the interactive step and has not
	// answered it. It names no visitor yet.
	offered := reportV(t, f.s, WidgetReport{APIKeyID: f.key, Nonce: "n6", Verdict: "inconclusive", DeviceHash: dhH, CreatedAt: f.now}).ID
	before := f.totals()
	_, err := f.s.DeleteVisitorData(context.Background(), DeleteRequest{KeyID: f.key, Kind: SelectorDeviceHash, Value: dhH, Actor: ActorCLI})
	var tooMany *TooManyVisitorsError
	if !errors.As(err, &tooMany) || tooMany.Matched != 2 {
		t.Fatalf("guard: %v, want a refusal for 2 visitors", err)
	}
	if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a refused deletion changed rows: %v -> %v", before, after)
	}

	rest := f.rowsOf(f.a, f.b, f.c, f.otherPage, f.otherFrame)
	res := f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 2})
	// FA's report under G goes too, and so do the two reports that earned no
	// token.
	want := DeletionCounts{WidgetVisitors: 2, WidgetVisitorHashes: 3, WidgetReports: 6}
	if !res.Complete || !res.Matched || res.Deleted != want || res.DeletionID == "" {
		t.Fatalf("result %+v, want %+v", res, want)
	}
	f.wantRows("the deleted frame visitors", 0, f.fa, f.fb)
	f.wantRows("everything else", rest, f.a, f.b, f.c, f.otherPage, f.otherFrame)
	if n := count(t, f.s, `SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid`, f.key); n != 0 {
		t.Errorf("%d reports remain under the key", n)
	}
	if _, err := f.s.MarkWidgetVerified(context.Background(), f.key, f.untokenedID); !errors.Is(err, ErrNotFound) {
		t.Errorf("siteverify of a deleted report: %v, want ErrNotFound", err)
	}
	// An interactive offer for a deleted report fails (spec section 11.2). A
	// row that was left would be upgraded: it is inconclusive with no token.
	issued := f.now
	if _, err := f.s.UpgradeWidgetReport(context.Background(), f.key, offered, "interactive", nil, &issued); !errors.Is(err, ErrNotFound) {
		t.Errorf("interactive upgrade of a deleted report: %v, want ErrNotFound", err)
	}
	if res := f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: dhH}); res.Matched {
		t.Fatalf("second run: %+v", res)
	}
}

// A device hash that only reports without a token carry is still matched.
func TestDeleteDeviceHashWithoutVisitor(t *testing.T) {
	f := newDelFixture(t)
	lone := tmh(0xd7)
	reportV(t, f.s, WidgetReport{APIKeyID: f.key, Nonce: "n7", Verdict: "fail", DeviceHash: lone, CreatedAt: f.now})
	dry := f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: lone, DryRun: true})
	res := f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: lone})
	if !res.Matched || res.Deleted != (DeletionCounts{WidgetReports: 1}) || res.DeletionID == "" || dry.Deleted != res.Deleted {
		t.Fatalf("result %+v (dry run %+v)", res, dry)
	}
}

func TestDeleteValidation(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	before := f.totals()
	for _, tc := range []struct {
		name string
		req  DeleteRequest
		want error
	}{
		{"unknown kind", DeleteRequest{KeyID: f.key, Kind: "ip", Value: f.a, Actor: ActorCLI}, ErrInvalidSelector},
		{"empty kind", DeleteRequest{KeyID: f.key, Value: f.a, Actor: ActorCLI}, ErrInvalidSelector},
		{"lowercase ulid", DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: strings.ToLower(f.a), Actor: ActorCLI}, ErrInvalidSelector},
		{"hash as visitor", DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: tmX, Actor: ActorCLI}, ErrInvalidSelector},
		{"ulid as thumbmark", DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: f.a, Actor: ActorCLI}, ErrInvalidSelector},
		{"uppercase hash", DeleteRequest{KeyID: f.key, Kind: SelectorDeviceHash, Value: strings.ToUpper(dhH), Actor: ActorCLI}, ErrInvalidSelector},
		{"short hash", DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: tmX[1:], Actor: ActorCLI}, ErrInvalidSelector},
		{"sql in value", DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: "' OR 1=1 --                     ", Actor: ActorCLI}, ErrInvalidSelector},
		{"key not a uuid", DeleteRequest{KeyID: "nope", Kind: SelectorVisitor, Value: f.a, Actor: ActorCLI}, ErrNotFound},
		{"key unknown", DeleteRequest{KeyID: "00000000-0000-4000-8000-000000000000", Kind: SelectorVisitor, Value: f.a, Actor: ActorCLI}, ErrNotFound},
	} {
		if _, err := f.s.DeleteVisitorData(ctx, tc.req); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	if _, err := f.s.DeleteVisitorData(ctx, DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: f.a, Actor: "root"}); err == nil {
		t.Error("an unknown actor was accepted")
	}
	// A revoked key is still a key, and an uppercase key id is the same key.
	if err := f.s.RevokeKey(ctx, f.key); err != nil {
		t.Fatal(err)
	}
	// Unknown values match nothing, and that is not an error.
	for _, req := range []DeleteRequest{
		{Kind: SelectorVisitor, Value: newID()}, {Kind: SelectorThumbmark, Value: tmh(0xfff)},
		{Kind: SelectorFrameVisitor, Value: newID()}, {Kind: SelectorDeviceHash, Value: tmh(0xffe)},
		// Another key's values are unknown under this one.
		{Kind: SelectorVisitor, Value: f.otherPage}, {Kind: SelectorFrameVisitor, Value: f.otherFrame},
	} {
		if res := f.del(req); res.Matched || !res.Complete || res.DeletionID != "" || res.Deleted.Total() != 0 {
			t.Errorf("%s %s: %+v, want no match", req.Kind, req.Value, res)
		}
	}
	if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("rows changed: %v -> %v", before, after)
	}
	res := f.del(DeleteRequest{KeyID: strings.ToUpper(f.key), Kind: SelectorThumbmark, Value: tmZ})
	if !res.Matched || res.Deleted.Visitors != 1 {
		t.Fatalf("uppercase key id on a revoked key: %+v", res)
	}
}

// A dry run returns the counts the real run then returns and changes nothing.
func TestDeleteDryRun(t *testing.T) {
	for _, req := range []DeleteRequest{
		{Kind: SelectorVisitor, Value: "A"}, {Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 5},
		{Kind: SelectorFrameVisitor, Value: "FA"}, {Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 5},
		{Kind: SelectorVisitor, Value: "A", FollowNonce: true}, {Kind: SelectorFrameVisitor, Value: "FA", FollowNonce: true, MaxVisitors: 5},
		{Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 5, FollowNonce: true}, {Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 5, FollowNonce: true},
	} {
		t.Run(fmt.Sprintf("%s follow=%v", req.Kind, req.FollowNonce), func(t *testing.T) {
			f := newDelFixture(t)
			f.logs()
			switch req.Value {
			case "A":
				req.Value = f.a
			case "FA":
				req.Value = f.fa
			}
			before := f.totals()
			req.DryRun = true
			dry := f.del(req)
			if !dry.DryRun || !dry.Complete || !dry.Matched || dry.DeletionID != "" || dry.Deleted.Total() == 0 {
				t.Fatalf("dry run: %+v", dry)
			}
			if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("a dry run changed rows: %v -> %v", before, after)
			}
			req.DryRun = false
			res := f.del(req)
			if res.Deleted != dry.Deleted || res.LinkedFrameVisitors != dry.LinkedFrameVisitors || res.LinkedPageVisitors != dry.LinkedPageVisitors {
				t.Fatalf("real run %+v, dry run %+v", res, dry)
			}
			after := f.totals()
			for tbl, n := range map[string]int64{"visitors": res.Deleted.Visitors, "visitor_thumbmarks": res.Deleted.VisitorThumbmarks,
				"events": res.Deleted.Events, "widget_visitors": res.Deleted.WidgetVisitors, "widget_visitor_hashes": res.Deleted.WidgetVisitorHashes,
				"widget_reports": res.Deleted.WidgetReports, "client_logs": res.Deleted.ClientLogs} {
				if before[tbl]-after[tbl] != n {
					t.Errorf("%s: %d rows gone, the result says %d", tbl, before[tbl]-after[tbl], n)
				}
			}
		})
	}
}

// logs stores client logs: two that carry hashes of A (one with the key, one
// without, as the nazr client sends them), one of C and one unrelated.
func (f *delFixture) logs() {
	f.Helper()
	ctx := context.Background()
	for _, l := range []struct {
		key  *string
		body string
	}{
		{&f.key, `{"thumbmark":"` + tmY + `","components":{}}`},
		{nil, `{"thumbmark":"` + f.clientHashOfA + `"}`},
		{nil, `{"thumbmark":"` + tmZ + `"}`},
		{&f.other, `{"thumbmark":"` + tmX + `"}`},
		{nil, `{"thumbmark":"` + tmh(0xeee) + `"}`},
		{nil, `{"message":"no thumbmark"}`},
	} {
		if err := f.s.InsertClientLog(ctx, l.key, []byte(l.body)); err != nil {
			f.Fatal(err)
		}
	}
}

func TestDeleteClientLogs(t *testing.T) {
	f := newDelFixture(t)
	f.logs()
	res := f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.a})
	// A's hashes are X, Y and its client hash. The log with X belongs to the
	// other key and stays; the keyless log with A's client hash goes.
	if res.Deleted.ClientLogs != 2 {
		t.Fatalf("client logs deleted: %d, want 2 (%+v)", res.Deleted.ClientLogs, res)
	}
	if n := count(t, f.s, `SELECT count(*) FROM client_logs WHERE body->>'thumbmark' = ANY($1)`, []string{tmY, f.clientHashOfA}); n != 0 {
		t.Errorf("%d logs with a hash of the deleted visitor remain", n)
	}
	if n := count(t, f.s, `SELECT count(*) FROM client_logs`); n != 4 {
		t.Errorf("%d logs remain, want 4", n)
	}
	// By thumbmark: the keyless log that carries the selector's value.
	res = f.del(DeleteRequest{Kind: SelectorThumbmark, Value: tmZ})
	if res.Deleted.ClientLogs != 1 {
		t.Fatalf("client logs deleted by thumbmark: %d, want 1", res.Deleted.ClientLogs)
	}
}

// follow_nonce reaches the linked visitor of the other namespace, and only
// that one: a link of the linked visitor is not followed.
func TestDeleteFollowNonce(t *testing.T) {
	t.Run("page to frame", func(t *testing.T) {
		f := newDelFixture(t)
		rest := f.rowsOf(f.b, f.c, f.fb, f.otherPage, f.otherFrame)
		res := f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.a, FollowNonce: true})
		want := DeletionCounts{Visitors: 1, VisitorThumbmarks: 2, Events: 4, WidgetVisitors: 1, WidgetVisitorHashes: 2, WidgetReports: 3}
		if res.Deleted != want || res.LinkedFrameVisitors != 1 {
			t.Fatalf("result %+v, want %+v", res, want)
		}
		f.wantRows("A and the linked FA", 0, f.a, f.fa)
		// C is linked to FA through n2 and is not reached: one step only.
		f.wantRows("everything else", rest, f.b, f.c, f.fb, f.otherPage, f.otherFrame)
		if _, _, _, follow, counts, _ := f.audit(res.DeletionID); !follow || counts != want {
			t.Errorf("audit row: follow %v counts %+v", follow, counts)
		}
	})
	t.Run("frame to page", func(t *testing.T) {
		f := newDelFixture(t)
		// FA is linked to A (n1) and C (n2): two page visitors, so the guard
		// counts the linked side on its own and refuses at 1.
		_, err := f.s.DeleteVisitorData(context.Background(), DeleteRequest{KeyID: f.key, Kind: SelectorFrameVisitor, Value: f.fa,
			FollowNonce: true, Actor: ActorCLI})
		var tooMany *TooManyVisitorsError
		if !errors.As(err, &tooMany) || tooMany.Matched != 2 {
			t.Fatalf("guard on the linked side: %v", err)
		}
		f.wantRows("FA after the refusal", 6, f.fa)
		rest := f.rowsOf(f.b, f.fb, f.otherPage, f.otherFrame)
		res := f.del(DeleteRequest{Kind: SelectorFrameVisitor, Value: f.fa, FollowNonce: true, MaxVisitors: 2})
		want := DeletionCounts{Visitors: 2, VisitorThumbmarks: 3, Events: 5, WidgetVisitors: 1, WidgetVisitorHashes: 2, WidgetReports: 3}
		if res.Deleted != want || res.LinkedPageVisitors != 2 {
			t.Fatalf("result %+v, want %+v", res, want)
		}
		f.wantRows("FA and the linked A and C", 0, f.fa, f.a, f.c)
		// The other key's visitor shares the nonce value n1 and is not linked.
		f.wantRows("everything else", rest, f.b, f.fb, f.otherPage, f.otherFrame)
	})
	t.Run("not followed unless asked", func(t *testing.T) {
		f := newDelFixture(t)
		res := f.del(DeleteRequest{Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 2})
		if res.LinkedPageVisitors != 2 || res.Deleted.Visitors != 0 || res.Deleted.Events != 0 {
			t.Fatalf("result %+v", res)
		}
		f.wantRows("the linked page visitors", 10, f.a, f.c)
	})
}

// A visitor with more thumbmark rows than one batch holds is deleted, by id
// and by one of its thumbmarks.
func TestDeleteVisitorWithManyThumbmarks(t *testing.T) {
	for _, kind := range []string{SelectorVisitor, SelectorThumbmark} {
		t.Run(kind, func(t *testing.T) {
			f := newDelFixture(t)
			ctx := context.Background()
			const rows = 2*thumbmarkBatch + 88
			if _, err := f.s.pool.Exec(ctx,
				`INSERT INTO visitor_thumbmarks (api_key_id, visitor_id, thumbmark, first_seen, last_seen)
				 SELECT $1::uuid, $2, lpad(to_hex(4096 + i), 32, '0'), now(), now() FROM generate_series(1, $3::int) i`, f.key, f.c, rows); err != nil {
				t.Fatal(err)
			}
			recount(t, f.s)
			req := DeleteRequest{Kind: SelectorVisitor, Value: f.c}
			if kind == SelectorThumbmark {
				req = DeleteRequest{Kind: SelectorThumbmark, Value: tmh(4096 + 300)}
			}
			res := f.del(req)
			if res.Deleted.Visitors != 1 || res.Deleted.VisitorThumbmarks != rows+1 || res.Deleted.Events != 1 {
				t.Fatalf("result %+v, want %d thumbmark rows", res, rows+1)
			}
			f.wantRows("the visitor", 0, f.c)
			if n := count(t, f.s, `SELECT count(*) FROM thumbmark_counts WHERE api_key_id = $1::uuid`, f.key); n != 2 {
				t.Errorf("%d count rows remain, want X and Y", n)
			}
		})
	}
}

// A deletion stopped after each step and run again with the same selector
// ends with no row of the selected visitors, and with one audit row.
func TestDeleteInterruptedAndRepeated(t *testing.T) {
	boom := errors.New("interrupted")
	for _, tc := range []struct {
		req   DeleteRequest
		steps []string
		gone  func(f *delFixture) []string
	}{
		{DeleteRequest{Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 2, FollowNonce: true},
			[]string{"linked", "client_logs", "events_other", "thumbmarks_other", "final", "events_value"},
			func(f *delFixture) []string { return []string{f.a, f.b, f.fa} }},
		{DeleteRequest{Kind: SelectorVisitor, Value: "A"},
			[]string{"client_logs", "events_other", "thumbmarks_other", "final", "events_value"},
			func(f *delFixture) []string { return []string{f.a} }},
		{DeleteRequest{Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 2, FollowNonce: true},
			[]string{"linked", "reports_other", "final", "reports_value"},
			func(f *delFixture) []string { return []string{f.fa, f.fb, f.a, f.c} }},
		{DeleteRequest{Kind: SelectorFrameVisitor, Value: "FA"},
			[]string{"reports_other", "final", "reports_value"},
			func(f *delFixture) []string { return []string{f.fa} }},
	} {
		for _, stop := range tc.steps {
			t.Run(tc.req.Kind+" after "+stop, func(t *testing.T) {
				f := newDelFixture(t)
				f.logs()
				req := tc.req
				switch req.Value {
				case "A":
					req.Value = f.a
				case "FA":
					req.Value = f.fa
				}
				req.KeyID, req.Actor = f.key, ActorCLI
				// The hook is asked for the primary side's step: the linked
				// side runs the same steps first.
				linkedDone := !req.FollowNonce
				req.hook = func(step string) error {
					if step == "linked" {
						linkedDone = true
					}
					if step == stop && linkedDone {
						return boom
					}
					return nil
				}
				first, err := f.s.DeleteVisitorData(context.Background(), req)
				if !errors.Is(err, boom) {
					t.Fatalf("first run: %v, want the interruption", err)
				}
				if first.DeletionID != "" || count(t, f.s, `SELECT count(*) FROM deletion_log`) != 0 {
					t.Fatal("an interrupted run wrote an audit row")
				}
				checkCounts(t, f.s)
				req.hook = nil
				res := f.del(req)
				// Stopped after the last batch and before the audit row,
				// nothing is left: the repeat matches nothing and there is
				// no audit row for the deletion.
				afterLast := stop == tc.steps[len(tc.steps)-1]
				wantAudit := int64(1)
				if afterLast {
					wantAudit = 0
				}
				if !res.Complete || res.Matched == afterLast || (res.DeletionID == "") != afterLast {
					t.Fatalf("repeated run: %+v", res)
				}
				f.wantRows("the selected visitors", 0, tc.gone(f)...)
				if req.Kind == SelectorDeviceHash {
					if n := count(t, f.s, `SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid AND device_hash = $2`, f.key, dhH); n != 0 {
						t.Errorf("%d reports with the device hash remain", n)
					}
				}
				if n := count(t, f.s, `SELECT count(*) FROM deletion_log`); n != wantAudit {
					t.Errorf("%d audit rows, want %d", n, wantAudit)
				}
				// The two runs together deleted what one run deletes.
				whole := newDelFixture(t)
				whole.logs()
				req2 := tc.req
				switch req2.Value {
				case "A":
					req2.Value = whole.a
				case "FA":
					req2.Value = whole.fa
				}
				one := whole.del(req2)
				sum := first.Deleted
				sum.Visitors += res.Deleted.Visitors
				sum.VisitorThumbmarks += res.Deleted.VisitorThumbmarks
				sum.Events += res.Deleted.Events
				sum.WidgetVisitors += res.Deleted.WidgetVisitors
				sum.WidgetVisitorHashes += res.Deleted.WidgetVisitorHashes
				sum.WidgetReports += res.Deleted.WidgetReports
				sum.ClientLogs += res.Deleted.ClientLogs
				if sum != one.Deleted {
					t.Errorf("interrupted %+v plus repeated %+v is not one run's %+v", first.Deleted, res.Deleted, one.Deleted)
				}
				// Nothing of anybody else went.
				a, b := f.totals(), whole.totals()
				a["deletion_log"], b["deletion_log"] = 0, 0
				if fmt.Sprint(a) != fmt.Sprint(b) {
					t.Errorf("rows after interrupted and repeated %v, after one run %v", a, b)
				}
			})
		}
	}
}

// An event whose visitor is gone is not stored, and that is not an error.
func TestInsertEventForDeletedVisitor(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	f.del(DeleteRequest{Kind: SelectorVisitor, Value: f.a})
	for _, e := range []Event{
		{ID: newID(), APIKeyID: f.key, VisitorID: f.a, Thumbmark: tmX, CreatedAt: f.now},         // deleted
		{ID: newID(), APIKeyID: f.key, VisitorID: newID(), Thumbmark: tmX, CreatedAt: f.now},     // never existed
		{ID: newID(), APIKeyID: f.key, VisitorID: f.otherPage, Thumbmark: tmX, CreatedAt: f.now}, // another key's visitor
		{ID: newID(), APIKeyID: f.other, VisitorID: f.b, Thumbmark: tmX, CreatedAt: f.now},       // and the reverse
		{ID: newID(), APIKeyID: "not-a-uuid", VisitorID: f.b, Thumbmark: tmX, CreatedAt: f.now},  // an error, as before
	} {
		before := count(t, f.s, `SELECT count(*) FROM events`)
		err := f.s.InsertEvent(ctx, e)
		if e.APIKeyID == "not-a-uuid" {
			if err == nil {
				t.Error("a malformed key id was not an error")
			}
			continue
		}
		if err != nil {
			t.Errorf("insert for a missing visitor: %v, want no error", err)
		}
		if after := count(t, f.s, `SELECT count(*) FROM events`); after != before {
			t.Errorf("an event of visitor %s under key %s was stored", e.VisitorID, e.APIKeyID)
		}
	}
	// A visit of the deleted id is ErrNotFound for the resolver to retry.
	if _, _, err := f.s.RecordVisit(ctx, f.key, f.a, tmX, f.now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RecordVisit of a deleted visitor: %v, want ErrNotFound", err)
	}
}

// A deletion that starts while an event insert's transaction is open waits
// for it and then removes the event.
func TestDeleteWaitsForEventInFlight(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	tx, err := f.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// InsertEvent's statement, held open.
	if tag, err := tx.Exec(ctx,
		`INSERT INTO events (id, api_key_id, visitor_id, thumbmark, created_at)
		 SELECT $1, $2::uuid, $3, $4, now() FROM visitors WHERE id = $3 AND api_key_id = $2::uuid FOR KEY SHARE`,
		newID(), f.key, f.c, tmZ); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("insert in flight: %v %v", tag, err)
	}
	// A second visit of the same visitor does not wait for the insert, and
	// the insert would not wait for it: RecordVisit locks FOR NO KEY UPDATE.
	visited := make(chan error, 1)
	go func() {
		_, _, err := f.s.RecordVisit(ctx, f.key, f.c, tmZ, f.now)
		visited <- err
	}()
	select {
	case err := <-visited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RecordVisit waited for an event insert of the same visitor")
	}

	done := make(chan DeletionResult, 1)
	go func() {
		res, err := f.s.DeleteVisitorData(ctx, DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: f.c, Actor: ActorCLI})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	select {
	case res := <-done:
		t.Fatalf("the deletion did not wait for the insert: %+v", res)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.Deleted.Events != 2 || res.Deleted.Visitors != 1 {
		t.Fatalf("result %+v, want the event in flight deleted too", res)
	}
	f.wantRows("the visitor", 0, f.c)
	checkCounts(t, f.s)
}

// An event insert that comes while the final transaction is open waits and
// then stores nothing.
func TestEventInsertWaitsForDeletion(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	inserted := make(chan error, 1)
	release := make(chan struct{})
	req := DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: f.c, Actor: ActorCLI}
	req.hook = func(step string) error {
		if step == "thumbmarks_other" {
			// Not in the final transaction yet: the visitor exists, so this
			// event is stored and step 6 removes it.
			if err := f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: f.key, VisitorID: f.c, Thumbmark: tmZ, CreatedAt: f.now}); err != nil {
				return err
			}
		}
		if step == "final" {
			go func() {
				<-release
				inserted <- f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: f.key, VisitorID: f.c, Thumbmark: tmZ, CreatedAt: f.now})
			}()
		}
		return nil
	}
	res, err := f.s.DeleteVisitorData(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-inserted; err != nil {
		t.Fatalf("insert after the deletion: %v", err)
	}
	if res.Deleted.Events != 2 {
		t.Fatalf("events deleted: %d, want the one of the fixture and the one stored during the run", res.Deleted.Events)
	}
	f.wantRows("the visitor", 0, f.c)
}

// A visit that adds a thumbmark row between steps 4 and 5 makes the final
// transaction start again.
func TestDeleteRestartsOnVisit(t *testing.T) {
	for _, kind := range []string{SelectorVisitor, SelectorThumbmark} {
		t.Run(kind, func(t *testing.T) {
			f := newDelFixture(t)
			visits := 0
			req := DeleteRequest{KeyID: f.key, Kind: kind, Value: f.a, Actor: ActorCLI, MaxVisitors: 2}
			if kind == SelectorThumbmark {
				req.Value = tmX
			}
			req.hook = func(step string) error {
				if step == "thumbmarks_other" && visits < 2 {
					visits++
					f.visit(f.key, f.a, tmh(0x700+visits), "", "")
				}
				return nil
			}
			res, err := f.s.DeleteVisitorData(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.s.restarts.Load(); got != 2 {
				t.Errorf("%d restarts, want 2", got)
			}
			// 2 rows of the fixture and the 2 the visits added, 4 events and 2.
			if res.Deleted.VisitorThumbmarks < 4 || res.Deleted.Events < 6 || !res.Complete || res.DeletionID == "" {
				t.Errorf("result %+v", res)
			}
			f.wantRows("the visitor", 0, f.a)
			checkCounts(t, f.s)
		})
	}
}

// A new visitor that shows the thumbmark while a deletion by thumbmark runs
// is selected too: the set is resolved again under the thumbmark's lock.
func TestDeleteRestartsWhenSelectionGrows(t *testing.T) {
	for _, tc := range []struct {
		max  int
		want bool
	}{{3, true}, {2, false}} {
		t.Run(fmt.Sprintf("max_visitors %d", tc.max), func(t *testing.T) {
			f := newDelFixture(t)
			late := newID()
			req := DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: tmX, Actor: ActorCLI, MaxVisitors: tc.max}
			req.hook = func(step string) error {
				if step == "thumbmarks_other" && f.rowsOf(late) == 0 {
					f.visit(f.key, late, tmX, "", "")
				}
				return nil
			}
			res, err := f.s.DeleteVisitorData(context.Background(), req)
			checkCounts(t, f.s)
			if !tc.want {
				var tooMany *TooManyVisitorsError
				if !errors.As(err, &tooMany) || tooMany.Matched != 3 {
					t.Fatalf("a selection that grew past the guard: %v", err)
				}
				// No visitor was deleted, and a raised guard finishes.
				if n := count(t, f.s, `SELECT count(*) FROM visitors WHERE id = ANY($1)`, []string{f.a, f.b, late}); n != 3 {
					t.Fatalf("%d of the three visitors remain after a refusal", n)
				}
				if n := count(t, f.s, `SELECT count(*) FROM deletion_log`); n != 0 {
					t.Fatal("a refused run wrote an audit row")
				}
				req.hook, req.MaxVisitors = nil, 3
				if _, err := f.s.DeleteVisitorData(context.Background(), req); err != nil {
					t.Fatal(err)
				}
			} else if err != nil || res.Deleted.Visitors != 3 {
				t.Fatalf("result %+v %v, want three visitors", res, err)
			}
			f.wantRows("the three visitors", 0, f.a, f.b, late)
			checkCounts(t, f.s)
		})
	}
	// The frame side: a new frame visitor with the device hash.
	t.Run("device hash", func(t *testing.T) {
		f := newDelFixture(t)
		late := ""
		req := DeleteRequest{KeyID: f.key, Kind: SelectorDeviceHash, Value: dhH, Actor: ActorCLI, MaxVisitors: 3}
		req.hook = func(step string) error {
			if step == "reports_other" && late == "" {
				late = f.frame(f.key, newID(), dhH, "n8")
			}
			return nil
		}
		res, err := f.s.DeleteVisitorData(context.Background(), req)
		if err != nil || res.Deleted.WidgetVisitors != 3 {
			t.Fatalf("result %+v %v, want three frame visitors", res, err)
		}
		f.wantRows("the three frame visitors", 0, f.fa, f.fb, late)
	})
}

// An event that a request stores after step 3 and before the final
// transaction, with a thumbmark other than the selector's, is deleted by the
// final transaction itself. A run interrupted right after it would otherwise
// leave an event that no repeat finds: the visitor's rows that carry the
// selector's thumbmark are gone by then.
func TestDeleteFinalTransactionTakesLateEvents(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	// A third visitor with the thumbmark and no event that carries it.
	d := newID()
	if _, err := f.s.CreateVisitor(ctx, f.key, d, f.now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.RecordVisit(ctx, f.key, d, tmX, f.now); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("interrupted")
	visited, stored := false, false
	req := DeleteRequest{KeyID: f.key, Kind: SelectorThumbmark, Value: tmX, MaxVisitors: 3, Actor: ActorCLI}
	req.hook = func(step string) error {
		switch {
		case step == "events_other" && !visited:
			// The visit commits before step 4, which removes its thumbmark row.
			visited = true
			_, _, err := f.s.RecordVisit(ctx, f.key, d, tmY, f.now)
			return err
		case step == "thumbmarks_other" && !stored:
			// Its event comes after step 3 has finished.
			stored = true
			return f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: f.key, VisitorID: d, Thumbmark: tmY, CreatedAt: f.now})
		case step == "final":
			return boom
		}
		return nil
	}
	if _, err := f.s.DeleteVisitorData(ctx, req); !errors.Is(err, boom) {
		t.Fatalf("first run: %v, want the interruption", err)
	}
	if !visited || !stored {
		t.Fatal("the late visit did not happen")
	}
	f.wantRows("the visitor whose late event carries another thumbmark", 0, d)
	req.hook = nil
	if res := f.del(req); !res.Complete {
		t.Fatalf("repeated run: %+v", res)
	}
	f.wantRows("the selected visitors", 0, f.a, f.b, d)
}

// The same on the frame side, where it matters for a run that is not
// interrupted too: a report that a selected frame visitor earns with another
// device hash after step 2 is deleted by the final transaction, because step
// 4 of a deletion by device hash finds reports by the hash only.
func TestDeleteFrameFinalTransactionTakesLateReports(t *testing.T) {
	f := newDelFixture(t)
	late := false
	req := DeleteRequest{KeyID: f.key, Kind: SelectorDeviceHash, Value: dhH, MaxVisitors: 2, Actor: ActorCLI}
	req.hook = func(step string) error {
		if step == "reports_other" && !late {
			late = true
			// FB returns through its ticket with another device hash.
			if got := f.frame(f.key, f.fb, tmh(0xd9), "n9"); got != f.fb {
				t.Errorf("the late report resolved to %s, want the ticket's visitor", got)
			}
		}
		return nil
	}
	res, err := f.s.DeleteVisitorData(context.Background(), req)
	if err != nil || !res.Complete {
		t.Fatalf("result %+v %v", res, err)
	}
	f.wantRows("the selected frame visitors", 0, f.fa, f.fb)
}

// A refusal by the guard deletes nothing on the linked side either: the
// guard is applied before the link is followed.
func TestDeleteGuardRefusesBeforeFollowingTheLink(t *testing.T) {
	for _, req := range []DeleteRequest{
		{Kind: SelectorThumbmark, Value: tmX, FollowNonce: true},
		{Kind: SelectorDeviceHash, Value: dhH, FollowNonce: true},
	} {
		t.Run(req.Kind, func(t *testing.T) {
			f := newDelFixture(t)
			before := f.totals()
			req.KeyID, req.Actor = f.key, ActorCLI
			_, err := f.s.DeleteVisitorData(context.Background(), req)
			var tooMany *TooManyVisitorsError
			if !errors.As(err, &tooMany) || tooMany.Matched != 2 {
				t.Fatalf("a shared value with the link followed: %v, want a refusal for 2 visitors", err)
			}
			if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("rows after a refusal %v, before %v", after, before)
			}
		})
	}
}

// A device hash that only a report without a token carried when the deletion
// resolved it has no chunk to lock. A report that earns a token before the
// final step still restarts the deletion, which then removes its visitor.
func TestDeleteDeviceHashGrowsFromNoVisitor(t *testing.T) {
	f := newDelFixture(t)
	lone := tmh(0xd7)
	reportV(t, f.s, WidgetReport{APIKeyID: f.key, Nonce: "n7", Verdict: "fail", DeviceHash: lone, CreatedAt: f.now})
	late := ""
	req := DeleteRequest{KeyID: f.key, Kind: SelectorDeviceHash, Value: lone, Actor: ActorCLI}
	req.hook = func(step string) error {
		if step == "reports_other" && late == "" {
			late = f.frame(f.key, "", lone, "n8")
		}
		return nil
	}
	res, err := f.s.DeleteVisitorData(context.Background(), req)
	if err != nil || !res.Complete || res.Deleted.WidgetVisitors != 1 || res.Deleted.WidgetVisitorHashes != 1 || res.Deleted.WidgetReports != 2 {
		t.Fatalf("result %+v %v, want the late frame visitor, its hash and both reports", res, err)
	}
	f.wantRows("the late frame visitor", 0, late)
	if n := count(t, f.s, `SELECT (SELECT count(*) FROM widget_visitor_hashes WHERE device_hash = $1) +
		(SELECT count(*) FROM widget_reports WHERE device_hash = $1)`, lone); n != 0 {
		t.Fatalf("%d rows still carry the device hash", n)
	}
}

// InsertEvent itself, not a copy of its statement, waits for a transaction
// that has locked its visitor for deletion and then stores nothing. Without
// the key-share lock it would read the visitor as it was and store an event
// that the deletion no longer sees.
func TestInsertEventWaitsForVisitorDelete(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	tx, err := f.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// What a final transaction does to the visitor row.
	if tag, err := tx.Exec(ctx, `DELETE FROM visitors WHERE id = $1`, f.c); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("delete the visitor: %v %v", tag, err)
	}
	before := count(t, f.s, `SELECT count(*) FROM events`)
	inserted := make(chan error, 1)
	go func() {
		inserted <- f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: f.key, VisitorID: f.c, Thumbmark: tmZ, CreatedAt: f.now})
	}()
	select {
	case err := <-inserted:
		t.Fatalf("InsertEvent did not wait for the delete of its visitor: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-inserted; err != nil {
		t.Fatalf("insert after the delete: %v", err)
	}
	if after := count(t, f.s, `SELECT count(*) FROM events`); after != before {
		t.Fatalf("%d events were stored for a visitor deleted meanwhile", after-before)
	}

	// The other way round: a delete rolled back lets the insert through.
	tx2, err := f.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx2.Rollback(ctx) }()
	if _, err := tx2.Exec(ctx, `SELECT 1 FROM visitors WHERE id = $1 FOR UPDATE`, f.b); err != nil {
		t.Fatal(err)
	}
	go func() {
		inserted <- f.s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: f.key, VisitorID: f.b, Thumbmark: tmX, CreatedAt: f.now})
	}()
	select {
	case err := <-inserted:
		t.Fatalf("InsertEvent did not wait for the lock on its visitor: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx2.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-inserted; err != nil {
		t.Fatal(err)
	}
	if after := count(t, f.s, `SELECT count(*) FROM events`); after != before+1 {
		t.Fatalf("%d events stored for a visitor that stayed, want 1", after-before)
	}
}

// A visitor that is visited without pause: without a budget the deletion
// gives up after its restarts and says so; with one it reports that it is
// not complete. Either way a later run finishes.
func TestDeleteBusyVisitor(t *testing.T) {
	f := newDelFixture(t)
	n := 0
	busy := func(step string) error {
		if step == "thumbmarks_other" {
			n++
			f.visit(f.key, f.a, tmh(0x900+n), "", "")
		}
		return nil
	}
	req := DeleteRequest{KeyID: f.key, Kind: SelectorVisitor, Value: f.a, Actor: ActorCLI, hook: busy}
	res, err := f.s.DeleteVisitorData(context.Background(), req)
	if !errors.Is(err, ErrVisitorBusy) || res.DeletionID != "" {
		t.Fatalf("busy visitor: %+v %v, want ErrVisitorBusy", res, err)
	}
	if n != deletionRestarts+1 {
		t.Errorf("%d attempts, want %d", n, deletionRestarts+1)
	}
	checkCounts(t, f.s)

	req.Budget = 300 * time.Millisecond
	start := time.Now()
	res, err = f.s.DeleteVisitorData(context.Background(), req)
	if err != nil || res.Complete || !res.Matched || res.DeletionID != "" || res.Deleted.Total() == 0 {
		t.Fatalf("with a budget: %+v %v, want an incomplete result with counts", res, err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("a 300ms budget took %v", d)
	}
	if n := count(t, f.s, `SELECT count(*) FROM deletion_log`); n != 0 {
		t.Fatal("an incomplete run wrote an audit row")
	}
	checkCounts(t, f.s)

	req.hook = nil
	res, err = f.s.DeleteVisitorData(context.Background(), req)
	if err != nil || !res.Complete || res.DeletionID == "" {
		t.Fatalf("repeat: %+v %v", res, err)
	}
	f.wantRows("the visitor", 0, f.a)
	checkCounts(t, f.s)
}

func TestPurgeKey(t *testing.T) {
	f := newDelFixture(t)
	f.logs()
	ctx := context.Background()
	if _, err := f.s.PurgeKey(ctx, "00000000-0000-4000-8000-000000000000", PurgeOptions{Actor: ActorCLI}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
	if _, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{}); err == nil {
		t.Fatal("a purge without an actor was accepted")
	}
	otherRows := f.rowsOf(f.otherPage, f.otherFrame)
	before := f.totals()
	want := DeletionCounts{Visitors: 3, VisitorThumbmarks: 4, Events: 6, WidgetVisitors: 2, WidgetVisitorHashes: 3, WidgetReports: 5, ClientLogs: 1}
	dry, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DryRun: true})
	if err != nil || !dry.DryRun || !dry.Complete || dry.Deleted != want || dry.DeletionID != "" {
		t.Fatalf("dry run: %+v %v, want %+v", dry, err, want)
	}
	if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a dry run changed rows: %v -> %v", before, after)
	}

	res, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, RequestID: "r"})
	if err != nil || !res.Complete || res.Deleted != want || res.DeletionID == "" {
		t.Fatalf("purge: %+v %v, want %+v", res, err, want)
	}
	for _, tbl := range []string{"visitors", "visitor_thumbmarks", "thumbmark_counts", "events", "widget_visitors", "widget_visitor_hashes", "widget_reports", "client_logs"} {
		if n := count(t, f.s, `SELECT count(*) FROM `+tbl+` WHERE api_key_id = $1::uuid`, f.key); n != 0 {
			t.Errorf("%s: %d rows of the purged key remain", tbl, n)
		}
	}
	if n := count(t, f.s, `SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, f.key); n != 0 {
		t.Errorf("visitor_count = %d, want 0 and the key row kept", n)
	}
	f.wantRows("the other key", otherRows, f.otherPage, f.otherFrame)
	// Logs stored without a key cannot be attributed and stay.
	if n := count(t, f.s, `SELECT count(*) FROM client_logs`); n != 5 {
		t.Errorf("%d client logs remain, want the 4 keyless ones and the other key's", n)
	}
	checkCounts(t, f.s)
	if kind, actor, key, _, counts, _ := f.audit(res.DeletionID); kind != KindKeyPurge || actor != ActorCLI || key != f.key || counts != want {
		t.Errorf("audit row: %s %s %s %+v", kind, actor, key, counts)
	}
	// A second purge finds nothing and is not an error.
	if res, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI}); err != nil || res.Deleted.Total() != 0 {
		t.Fatalf("second purge: %+v %v", res, err)
	}
}

func TestPurgeKeyLargeAndInterrupted(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	o, _ := s.CreateKey(ctx, NewKey{Hash: "b", Prefix: "bbbbbbbb"})
	now := time.Now().UTC()
	// One thumbmark shared by more visitors than a batch deletes, and more
	// thumbmarks than a batch locks.
	seedVisitors(t, s, k.ID, "A", purgeThumbmarkRows+700, 1, now)
	seedVisitors(t, s, k.ID, "B", 2*thumbmarkBatch+50, 2*thumbmarkBatch+50, now)
	seedVisitors(t, s, o.ID, "C", 300, 9, now)
	boom := errors.New("interrupted")
	for _, stop := range []string{"events", "frame_visitors", "thumbmarks", "visitors"} {
		if _, err := s.PurgeKey(ctx, k.ID, PurgeOptions{Actor: ActorCLI, hook: func(step string) error {
			if step == stop {
				return boom
			}
			return nil
		}}); !errors.Is(err, boom) {
			t.Fatalf("stop after %s: %v", stop, err)
		}
		checkCounts(t, s)
	}
	if n := count(t, s, `SELECT count(*) FROM deletion_log`); n != 0 {
		t.Fatal("an interrupted purge wrote an audit row")
	}
	if _, err := s.PurgeKey(ctx, k.ID, PurgeOptions{Actor: ActorCLI}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT (SELECT count(*) FROM visitors WHERE api_key_id = $1::uuid) + (SELECT count(*) FROM visitor_thumbmarks WHERE api_key_id = $1::uuid)
		+ (SELECT count(*) FROM thumbmark_counts WHERE api_key_id = $1::uuid)`, k.ID); n != 0 {
		t.Fatalf("%d rows of the purged key remain", n)
	}
	if n := count(t, s, `SELECT count(*) FROM visitors WHERE api_key_id = $1::uuid`, o.ID); n != 300 {
		t.Fatalf("the other key has %d visitors, want 300", n)
	}
	checkCounts(t, s)
}

func TestPurgeKeyDeleteKey(t *testing.T) {
	f := newDelFixture(t)
	ctx := context.Background()
	before := f.totals()
	// A live key, and one revoked a moment ago: refused, nothing deleted.
	if _, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DeleteKey: true}); !errors.Is(err, ErrKeyNotRevoked) {
		t.Fatalf("live key: %v, want ErrKeyNotRevoked", err)
	}
	if err := f.s.RevokeKey(ctx, f.key); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DeleteKey: true}); !errors.Is(err, ErrKeyNotRevoked) {
		t.Fatalf("key revoked just now: %v, want ErrKeyNotRevoked", err)
	}
	if _, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DeleteKey: true, DryRun: true}); !errors.Is(err, ErrKeyNotRevoked) {
		t.Fatalf("dry run for a key revoked just now: %v, want ErrKeyNotRevoked", err)
	}
	// Just short of two minutes is still refused: a key cache entry can
	// outlive a revoke by that long.
	if _, err := f.s.pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() - interval '110 seconds' WHERE id = $1::uuid`, f.key); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DeleteKey: true}); !errors.Is(err, ErrKeyNotRevoked) {
		t.Fatalf("key revoked 110 seconds ago: %v, want ErrKeyNotRevoked", err)
	}
	if after := f.totals(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a refused purge changed rows: %v -> %v", before, after)
	}
	if _, err := f.s.pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() - interval '121 seconds' WHERE id = $1::uuid`, f.key); err != nil {
		t.Fatal(err)
	}
	res, err := f.s.PurgeKey(ctx, f.key, PurgeOptions{Actor: ActorCLI, DeleteKey: true})
	if err != nil || !res.Complete || res.DeletionID == "" {
		t.Fatalf("purge with delete: %+v %v", res, err)
	}
	if n := count(t, f.s, `SELECT count(*) FROM api_keys WHERE id = $1::uuid`, f.key); n != 0 {
		t.Fatal("the key row remains")
	}
	// The audit row outlives the key.
	if kind, _, key, _, _, _ := f.audit(res.DeletionID); kind != KindKeyPurge || key != f.key {
		t.Fatalf("audit row: %s %s", kind, key)
	}
	if n := count(t, f.s, `SELECT count(*) FROM api_keys`); n != 1 {
		t.Fatalf("%d keys remain, want the other one", n)
	}
	checkCounts(t, f.s)
}

// The deletion indexes of migration 00009 are used: a deletion by frame
// visitor or device hash does not scan widget_reports.
func TestDeletionIndexesExist(t *testing.T) {
	s := newStore(t)
	for _, idx := range []string{"widget_visitors_api_key_idx", "widget_reports_visitor_idx", "widget_reports_device_hash_idx", "deletion_log_created_idx"} {
		if n := count(t, s, `SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
			WHERE c.relname = $1 AND i.indisvalid AND i.indisready`, idx); n != 1 {
			t.Errorf("index %s is missing or not valid", idx)
		}
	}
}

// Each index of 00009 is built over an invalid index of the same name, which
// is what an interrupted concurrent build leaves: the file drops an index
// before it builds it. IF NOT EXISTS would keep the invalid one.
func TestMigrateOverInvalidIndex(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	// Two rows with the same value in every indexed column, so that a unique
	// build fails in the way an interrupted build does.
	fv := newID()
	for _, id := range []string{fv, newID()} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO widget_visitors (id, api_key_id, first_seen, last_seen) VALUES ($1, $2::uuid, now(), now())`, id, k.ID); err != nil {
			t.Fatal(err)
		}
		reportV(t, s, WidgetReport{APIKeyID: k.ID, Nonce: id, Verdict: "pass", DeviceHash: dhH, VisitorID: fv, VisitorSource: "fp", CreatedAt: time.Now()})
	}
	indexes := []struct{ name, unique string }{
		{"widget_visitors_api_key_idx", `ON widget_visitors (api_key_id)`},
		{"widget_reports_visitor_idx", `ON widget_reports (visitor_id) WHERE visitor_id IS NOT NULL`},
		{"widget_reports_device_hash_idx", `ON widget_reports (api_key_id, device_hash) WHERE device_hash IS NOT NULL`},
	}
	const state = `SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1 AND `
	for _, ix := range indexes {
		if _, err := s.pool.Exec(ctx, `DROP INDEX `+ix.name); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `CREATE UNIQUE INDEX CONCURRENTLY `+ix.name+` `+ix.unique); err == nil {
			t.Fatalf("%s: the unique build over duplicates did not fail", ix.name)
		}
		if n := count(t, s, state+`NOT i.indisvalid`, ix.name); n != 1 {
			t.Fatalf("%s: no invalid index was left to test with", ix.name)
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM goose_db_version WHERE version_id = 9`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.MigrationVersion(ctx); err != nil || v != 8 {
		t.Fatalf("version before: %d %v", v, err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate over invalid indexes: %v", err)
	}
	if v, err := s.MigrationVersion(ctx); err != nil || v != latestMigration {
		t.Fatalf("version after: %d %v", v, err)
	}
	for _, ix := range indexes {
		if n := count(t, s, state+`i.indisvalid AND i.indisready AND NOT i.indisunique`, ix.name); n != 1 {
			t.Errorf("%s is not a valid index after the migration", ix.name)
		}
	}
}
