package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// widgetVisitorFixture is a migrated store with one key and a base time.
type widgetVisitorFixture struct {
	*testing.T
	s     *Store
	keyID string
	now   time.Time
}

func newWidgetVisitorFixture(t *testing.T) widgetVisitorFixture {
	t.Helper()
	s := newStore(t)
	k, err := s.CreateKey(context.Background(), NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	if err != nil {
		t.Fatal(err)
	}
	return widgetVisitorFixture{T: t, s: s, keyID: k.ID, now: time.Now().UTC().Truncate(time.Microsecond)}
}

func (f widgetVisitorFixture) otherKey() string {
	f.Helper()
	k, err := f.s.CreateKey(context.Background(), NewKey{Hash: "b", Prefix: "bbbbbbbb"})
	if err != nil {
		f.Fatal(err)
	}
	return k.ID
}

// input inserts a pass report under keyID and returns the input that resolves
// it at time at, with a one-hour match window and a fresh NewID.
func (f widgetVisitorFixture) input(keyID, deviceHash string, at time.Time) WidgetVisitorInput {
	f.Helper()
	r := reportV(f.T, f.s, WidgetReport{APIKeyID: keyID, Nonce: "n", Verdict: "pass", DeviceHash: deviceHash, CreatedAt: at})
	return WidgetVisitorInput{KeyID: keyID, ReportID: r.ID, DeviceHash: deviceHash, NewID: newID(),
		Since: at.Add(-time.Hour), Now: at}
}

func (f widgetVisitorFixture) resolve(in WidgetVisitorInput, wantID, wantSource string) {
	f.Helper()
	got, err := f.s.ResolveWidgetVisitor(context.Background(), in)
	if err != nil {
		f.Fatal(err)
	}
	if want := (WidgetVisitor{ID: wantID, Source: wantSource}); got != want {
		f.Fatalf("resolved %+v, want %+v", got, want)
	}
	var id, source string
	if err := f.s.pool.QueryRow(context.Background(),
		`SELECT visitor_id, visitor_source FROM widget_reports WHERE id = $1`, in.ReportID).Scan(&id, &source); err != nil {
		f.Fatal(err)
	}
	if id != wantID || source != wantSource {
		f.Fatalf("report holds %q %q, want %q %q", id, source, wantID, wantSource)
	}
}

func (f widgetVisitorFixture) count(sql string, args ...any) int64 {
	f.Helper()
	var n int64
	if err := f.s.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.Fatal(err)
	}
	return n
}

func (f widgetVisitorFixture) wantTokens(visitorID string, want int64) {
	f.Helper()
	if n := f.count(`SELECT token_count FROM widget_visitors WHERE id = $1`, visitorID); n != want {
		f.Fatalf("token_count = %d, want %d", n, want)
	}
}

func TestResolveWidgetVisitorNew(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	in := f.input(f.keyID, "d1", f.now)
	f.resolve(in, in.NewID, "new")
	f.wantTokens(in.NewID, 1)
}

func TestResolveWidgetVisitorByHash(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	first := f.input(f.keyID, "d1", f.now)
	f.resolve(first, first.NewID, "new")
	later := f.now.Add(time.Minute)
	f.resolve(f.input(f.keyID, "d1", later), first.NewID, "fp")
	f.wantTokens(first.NewID, 2)
	var visitorSeen, hashSeen time.Time
	if err := f.s.pool.QueryRow(context.Background(),
		`SELECT v.last_seen, h.last_seen FROM widget_visitors v JOIN widget_visitor_hashes h ON h.visitor_id = v.id
		 WHERE v.id = $1`, first.NewID).Scan(&visitorSeen, &hashSeen); err != nil {
		t.Fatal(err)
	}
	if !visitorSeen.Equal(later) || !hashSeen.Equal(later) {
		t.Fatalf("last_seen: visitor %v, hash %v, want %v", visitorSeen, hashSeen, later)
	}
}

func TestResolveWidgetVisitorWindow(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	first := f.input(f.keyID, "d1", f.now)
	f.resolve(first, first.NewID, "new")
	second := f.input(f.keyID, "d1", f.now.Add(2*time.Hour)) // Since is one hour after the first visit
	f.resolve(second, second.NewID, "new")
	// Both visitors now hold d1; the most recently seen one wins.
	third := f.input(f.keyID, "d1", f.now.Add(150*time.Minute))
	third.Since = f.now.Add(-time.Hour)
	f.resolve(third, second.NewID, "fp")
}

func TestResolveWidgetVisitorTicket(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	first := f.input(f.keyID, "d1", f.now)
	f.resolve(first, first.NewID, "new")
	changed := f.input(f.keyID, "d2", f.now.Add(time.Minute))
	changed.TicketVisitorID = first.NewID
	f.resolve(changed, first.NewID, "ticket")
	f.resolve(f.input(f.keyID, "d2", f.now.Add(2*time.Minute)), first.NewID, "fp")
	f.wantTokens(first.NewID, 3)
}

func TestResolveWidgetVisitorTicketIgnored(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	unknown := f.input(f.keyID, "d1", f.now)
	unknown.TicketVisitorID = newID()
	f.resolve(unknown, unknown.NewID, "new")

	foreign := f.input(f.otherKey(), "d9", f.now)
	f.resolve(foreign, foreign.NewID, "new")

	known := f.input(f.keyID, "d1", f.now)
	known.TicketVisitorID = foreign.NewID
	f.resolve(known, unknown.NewID, "fp")
	fresh := f.input(f.keyID, "d2", f.now)
	fresh.TicketVisitorID = foreign.NewID
	f.resolve(fresh, fresh.NewID, "new")
	f.wantTokens(foreign.NewID, 1)
}

func TestResolveWidgetVisitorOtherKey(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	a := f.input(f.keyID, "d1", f.now)
	f.resolve(a, a.NewID, "new")
	b := f.input(f.otherKey(), "d1", f.now)
	f.resolve(b, b.NewID, "new")
	if n := f.count(`SELECT count(*) FROM widget_visitors`); n != 2 {
		t.Fatalf("visitors = %d, want 2", n)
	}
}

func TestResolveWidgetVisitorErrors(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	noHash := f.input(f.keyID, "", f.now)
	unknownReport := f.input(f.keyID, "d1", f.now)
	unknownReport.ReportID = newID()
	otherKey := f.input(f.keyID, "d1", f.now)
	otherKey.KeyID = f.otherKey()
	badKey := f.input(f.keyID, "d1", f.now)
	badKey.KeyID = "not-a-uuid"
	for name, in := range map[string]WidgetVisitorInput{
		"empty hash": noHash, "unknown report": unknownReport, "report of another key": otherKey, "malformed key": badKey,
	} {
		if got, err := f.s.ResolveWidgetVisitor(context.Background(), in); !errors.Is(err, ErrNotFound) || got != (WidgetVisitor{}) {
			t.Errorf("%s: %+v %v, want ErrNotFound", name, got, err)
		}
	}
	if n := f.count(`SELECT (SELECT count(*) FROM widget_visitors) + (SELECT count(*) FROM widget_visitor_hashes)`); n != 0 {
		t.Fatalf("failed resolutions left %d rows", n)
	}
}

func TestResolveWidgetVisitorConcurrent(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	const n = 8
	ins := make([]WidgetVisitorInput, n)
	for i := range ins {
		ins[i] = f.input(f.keyID, "d1", f.now)
	}
	var wg sync.WaitGroup
	got := make([]WidgetVisitor, n)
	errs := make([]error, n)
	for i := range ins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = f.s.ResolveWidgetVisitor(context.Background(), ins[i])
		}()
	}
	wg.Wait()
	created := 0
	for i := range got {
		if errs[i] != nil {
			t.Fatalf("resolve %d: %v", i, errs[i])
		}
		if got[i].ID != got[0].ID {
			t.Errorf("resolve %d returned %q, resolve 0 %q", i, got[i].ID, got[0].ID)
		}
		if got[i].Source == "new" {
			created++
		}
	}
	if created != 1 {
		t.Errorf("%d calls returned new, want 1", created)
	}
	if c := f.count(`SELECT count(*) FROM widget_visitors`); c != 1 {
		t.Fatalf("widget_visitors rows = %d, want 1", c)
	}
	f.wantTokens(got[0].ID, n)
}

func TestResolveWidgetVisitorLeavesPageVisitors(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	ctx := context.Background()
	// A page visitor whose thumbmark equals the frame's device hash.
	v, err := f.s.CreateVisitor(ctx, f.keyID, newID(), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.RecordVisit(ctx, f.keyID, v.ID, "d1", f.now); err != nil {
		t.Fatal(err)
	}
	counts := func() (out [4]int64) {
		for i, table := range []string{"visitors", "visitor_thumbmarks", "thumbmark_counts"} {
			out[i] = f.count(`SELECT count(*) FROM ` + table)
		}
		out[3] = f.count(`SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, f.keyID)
		return out
	}
	before := counts()
	first := f.input(f.keyID, "d1", f.now)
	first.TicketVisitorID = v.ID // a page visitor id is not a frame visitor
	f.resolve(first, first.NewID, "new")
	f.resolve(f.input(f.keyID, "d1", f.now), first.NewID, "fp")
	if after := counts(); after != before {
		t.Fatalf("page visitor counts %v, want %v", after, before)
	}
}

func TestPruneWidgetVisitors(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	ctx := context.Background()
	var old []string
	for _, hash := range []string{"d1", "d2", "d3"} {
		in := f.input(f.keyID, hash, f.now.Add(-48*time.Hour))
		f.resolve(in, in.NewID, "new")
		old = append(old, in.NewID)
	}
	recent := f.input(f.keyID, "d4", f.now)
	f.resolve(recent, recent.NewID, "new")

	if n, err := f.s.Prune(ctx, time.Time{}, time.Time{}, time.Time{}, 2); err != nil || n.Total() != 0 {
		t.Fatalf("zero cutoff: %+v %v", n, err)
	}
	// Three expired rows with a batch of two take two rounds.
	if n, err := f.s.Prune(ctx, time.Time{}, time.Time{}, f.now.Add(-24*time.Hour), 2); err != nil || n != (PruneResult{WidgetVisitors: 3}) {
		t.Fatalf("prune: %+v %v", n, err)
	}
	if n := f.count(`SELECT (SELECT count(*) FROM widget_visitors WHERE id = ANY($1))
		+ (SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($1))`, old); n != 0 {
		t.Fatalf("%d rows of expired visitors remain", n)
	}
	if n := f.count(`SELECT count(*) FROM widget_visitors v JOIN widget_visitor_hashes h ON h.visitor_id = v.id
		WHERE v.id = $1`, recent.NewID); n != 1 {
		t.Fatalf("recent visitor rows = %d, want 1", n)
	}
}

// A frame visitor that keeps returning through its ticket holds only the
// device hashes of the last match window, and resolution is unchanged by it.
func TestResolveWidgetVisitorDropsStaleHashes(t *testing.T) {
	f := newWidgetVisitorFixture(t)
	hashes := func(id string) int64 {
		return f.count(`SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = $1`, id)
	}
	first := f.input(f.keyID, "d1", f.now)
	f.resolve(first, first.NewID, "new")
	id := first.NewID

	// Within the window (one hour in this fixture) a second hash is kept
	// beside the first.
	in := f.input(f.keyID, "d2", f.now.Add(30*time.Minute))
	in.TicketVisitorID = id
	f.resolve(in, id, "ticket")
	if n := hashes(id); n != 2 {
		t.Fatalf("%d hashes within the window, want 2", n)
	}

	// Two hours on: d1 (last seen at 0:00) and d2 (0:30) are older than the
	// window of the report at 2:00 and go; d3 is kept.
	in = f.input(f.keyID, "d3", f.now.Add(2*time.Hour))
	in.TicketVisitorID = id
	f.resolve(in, id, "ticket")
	if n := hashes(id); n != 1 {
		t.Fatalf("%d hashes after the window passed, want only the current one", n)
	}
	if n := f.count(`SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = $1 AND device_hash = 'd3'`, id); n != 1 {
		t.Fatal("the current hash is not the one kept")
	}

	// A report with the same hash again keeps the one row and refreshes it.
	in = f.input(f.keyID, "d3", f.now.Add(2*time.Hour+time.Minute))
	f.resolve(in, id, "fp")
	if n := hashes(id); n != 1 {
		t.Fatalf("%d hashes after a repeat, want 1", n)
	}

	// Another visitor's stale hash is not touched by this visitor's report:
	// only the hashes of the locked visitor go.
	other := f.input(f.keyID, "e1", f.now)
	f.resolve(other, other.NewID, "new")
	in = f.input(f.keyID, "d3", f.now.Add(3*time.Hour))
	in.TicketVisitorID = id
	f.resolve(in, id, "ticket")
	if n := hashes(other.NewID); n != 1 {
		t.Fatalf("another visitor's hash was deleted: %d left", n)
	}
	// A zero Since (no window) deletes nothing.
	in = f.input(f.keyID, "d4", f.now.Add(4*time.Hour))
	in.TicketVisitorID, in.Since = id, time.Time{}
	f.resolve(in, id, "ticket")
	if n := hashes(id); n != 2 {
		t.Fatalf("%d hashes with no window, want d3 and d4", n)
	}
}
