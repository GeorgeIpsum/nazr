package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The concurrency test of the retention and deletion design. It is the Go
// port of the model the design was checked with: requests, the sweep and
// deletions at once on a small world, so that every thumbmark and device
// hash is shared and every visitor is visited all the time.
const (
	stressSlots      = 600 // browsers, each remembering the visitor id it was given
	stressThumbmarks = 40
	stressFrameSlots = 200
	stressHashes     = 20
	stressNonces     = 300
	// stressWindow is the visitor match window and stressRetention the
	// visitor retention of the world; both are tiny so that the sweep always
	// has rows to delete.
	stressWindow    = 20 * time.Millisecond
	stressRetention = 40 * time.Millisecond
)

// stressDuration is how long each variant runs: two seconds, or
// NAZR_STRESS_DURATION (for example 2m) for the long mode.
func stressDuration(t *testing.T) time.Duration {
	if v := os.Getenv("NAZR_STRESS_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			t.Fatalf("NAZR_STRESS_DURATION=%q", v)
		}
		return d
	}
	return 2 * time.Second
}

var errInjected = errors.New("injected interruption")

// stressWorld is the shared state of one variant.
type stressWorld struct {
	t        *testing.T
	req, ops *Store // two replicas on one database: requests, and retention and deletions
	key      string
	purged   string // a second key that is purged while it is visited

	slots      [stressSlots]atomic.Pointer[string]
	frameSlots [stressFrameSlots]atomic.Pointer[string]

	mu sync.Mutex
	// donePage and doneFrame are the ids a completed deletion selected,
	// linked ones included; pending are the interrupted and abandoned
	// requests, to repeat at rest.
	donePage, doneFrame map[string]bool
	pending             []DeleteRequest

	visits, doubleMiss, frames, frameMiss atomic.Int64
	deletions, interrupted, busy, sweeps  atomic.Int64
	matched                               atomic.Int64
	failed                                atomic.Bool
}

func (w *stressWorld) fail(format string, args ...any) {
	w.failed.Store(true)
	w.t.Errorf(format, args...)
}

// visit is one /thumbmark request: what visitor.Resolver.Resolve does with
// the store, including its one retry, and then the event insert.
func (w *stressWorld) visit(ctx context.Context, keyID string, slot *atomic.Pointer[string], thumbmark string) {
	now := time.Now()
	body := ""
	if p := slot.Load(); p != nil {
		body = *p
	}
	id, err := w.resolve(ctx, keyID, body, thumbmark, now)
	if errors.Is(err, ErrNotFound) {
		// Deleted between lookup and record: once more, without the body id.
		id, err = w.resolve(ctx, keyID, "", thumbmark, now)
	}
	if errors.Is(err, ErrNotFound) {
		w.doubleMiss.Add(1) // the resolver retries once; a second miss is its error
		return
	}
	if err != nil {
		w.fail("visit: %v", err)
		return
	}
	slot.Store(&id)
	nonce := ""
	if rand.IntN(4) == 0 {
		nonce = fmt.Sprintf("n%d", rand.IntN(stressNonces))
	}
	if err := w.req.InsertEvent(ctx, Event{ID: newID(), APIKeyID: keyID, VisitorID: id, Thumbmark: thumbmark,
		Nonce: nonce, IPHash: "iph", CreatedAt: now}); err != nil {
		w.fail("insert event: %v", err)
	}
	w.visits.Add(1)
}

func (w *stressWorld) resolve(ctx context.Context, keyID, body, thumbmark string, now time.Time) (string, error) {
	var v *Visitor
	var err error
	if body != "" {
		if v, err = w.req.GetVisitor(ctx, keyID, body); err != nil {
			return "", err
		}
	}
	if v == nil {
		if v, err = w.req.FindVisitorByThumbmark(ctx, keyID, thumbmark, now.Add(-stressWindow)); err != nil {
			return "", err
		}
	}
	if v == nil {
		if v, err = w.req.CreateVisitor(ctx, keyID, newID(), now); err != nil {
			return "", err
		}
	}
	if _, _, err := w.req.RecordVisit(ctx, keyID, v.ID, thumbmark, now); err != nil {
		return "", err
	}
	return v.ID, nil
}

// frame is one token-earning widget report.
func (w *stressWorld) frame(ctx context.Context, slot *atomic.Pointer[string], hash string) {
	now := time.Now()
	id := newID()
	if err := w.req.InsertWidgetReport(ctx, WidgetReport{ID: id, APIKeyID: w.key, Nonce: fmt.Sprintf("n%d", rand.IntN(stressNonces)),
		Thumbmark: "tm", Verdict: "pass", DeviceHash: hash, CreatedAt: now}); err != nil {
		w.fail("insert report: %v", err)
		return
	}
	ticket := ""
	if p := slot.Load(); p != nil {
		ticket = *p
	}
	v, err := w.req.ResolveWidgetVisitor(ctx, WidgetVisitorInput{KeyID: w.key, ReportID: id, DeviceHash: hash,
		TicketVisitorID: ticket, NewID: newID(), Since: now.Add(-stressWindow), Now: now})
	if errors.Is(err, ErrNotFound) {
		w.frameMiss.Add(1) // a deletion by device hash removed the report first: a token without vid
		return
	}
	if err != nil {
		w.fail("resolve frame visitor: %v", err)
		return
	}
	slot.Store(&v.ID)
	w.frames.Add(1)
}

// steps are the places a deletion can be interrupted at.
var stressSteps = []string{"linked", "client_logs", "events_other", "thumbmarks_other", "final", "events_value",
	"reports_other", "reports_value"}

// delete runs one deletion on request, a quarter of them with an injected
// interruption, and records what it selected.
func (w *stressWorld) delete(ctx context.Context, req DeleteRequest, inject bool) {
	req.KeyID, req.Actor, req.MaxVisitors = w.key, ActorCLI, 1<<30
	if inject && rand.IntN(4) == 0 {
		stop := stressSteps[rand.IntN(len(stressSteps))]
		req.hook = func(step string) error {
			if step == stop {
				return errInjected
			}
			return nil
		}
	}
	res, err := w.ops.DeleteVisitorData(ctx, req)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case err == nil && res.Complete:
		w.deletions.Add(1)
		if res.Matched {
			w.matched.Add(1)
		}
		if (res.DeletionID != "") != res.Matched {
			w.fail("delete %s: matched %v with deletion id %q", req.Kind, res.Matched, res.DeletionID)
		}
	case errors.Is(err, errInjected) || errors.Is(err, ErrVisitorBusy):
		if errors.Is(err, ErrVisitorBusy) {
			w.busy.Add(1)
		} else {
			w.interrupted.Add(1)
		}
		req.hook = nil
		w.pending = append(w.pending, req)
		return
	default:
		w.fail("delete %s: %+v %v", req.Kind, res, err)
		return
	}
	w.record(req.Kind, res)
}

// record notes the visitors a completed deletion selected. The caller holds mu.
func (w *stressWorld) record(kind string, res DeletionResult) {
	page, frame := res.ids, res.linkedIDs
	if kind == SelectorFrameVisitor || kind == SelectorDeviceHash {
		page, frame = frame, page
	}
	for _, id := range page {
		w.donePage[id] = true
	}
	for _, id := range frame {
		w.doneFrame[id] = true
	}
}

func (w *stressWorld) run(sweep bool, d time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	loop := func(n int, fn func()) {
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for ctx.Err() == nil && !w.failed.Load() {
					fn()
				}
			}()
		}
	}
	bg := context.Background() // an actor finishes its call: at rest nothing is half done by a cancellation

	loop(8, func() {
		w.visit(bg, w.key, &w.slots[rand.IntN(stressSlots)], tmh(rand.IntN(stressThumbmarks)))
	})
	loop(3, func() {
		w.frame(bg, &w.frameSlots[rand.IntN(stressFrameSlots)], tmh(0xd000+rand.IntN(stressHashes)))
	})
	if sweep {
		// Two sweepers at once, which is harsher than the retention lock allows.
		loop(2, func() {
			before := time.Now().Add(-stressRetention)
			if _, err := w.ops.PruneVisitors(bg, before); err != nil {
				w.fail("sweep: %v", err)
			}
			// Frame visitors past the window, as the hourly job prunes them.
			if _, err := w.ops.Prune(bg, time.Time{}, time.Time{}, before, 50); err != nil {
				w.fail("prune: %v", err)
			}
			w.sweeps.Add(1)
		})
	}
	loop(2, func() {
		w.delete(bg, DeleteRequest{Kind: SelectorThumbmark, Value: tmh(rand.IntN(stressThumbmarks)), FollowNonce: rand.IntN(3) == 0}, true)
	})
	loop(1, func() {
		if p := w.slots[rand.IntN(stressSlots)].Load(); p != nil {
			w.delete(bg, DeleteRequest{Kind: SelectorVisitor, Value: *p, FollowNonce: rand.IntN(3) == 0}, true)
		}
	})
	loop(1, func() {
		w.delete(bg, DeleteRequest{Kind: SelectorDeviceHash, Value: tmh(0xd000 + rand.IntN(stressHashes)), FollowNonce: rand.IntN(3) == 0}, true)
	})
	loop(1, func() {
		if p := w.frameSlots[rand.IntN(stressFrameSlots)].Load(); p != nil {
			w.delete(bg, DeleteRequest{Kind: SelectorFrameVisitor, Value: *p, FollowNonce: rand.IntN(3) == 0}, true)
		}
	})
	// A second key that is visited and purged at once.
	var purgeSlots [20]atomic.Pointer[string]
	loop(1, func() {
		w.visit(bg, w.purged, &purgeSlots[rand.IntN(len(purgeSlots))], tmh(rand.IntN(5)))
	})
	loop(1, func() {
		if _, err := w.ops.PurgeKey(bg, w.purged, PurgeOptions{Actor: ActorCLI}); err != nil {
			w.fail("purge: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	})

	time.Sleep(d)
	cancel()
	wg.Wait()
}

func testStress(t *testing.T, sweep bool) {
	s := newStore(t)
	ctx := context.Background()
	ops, err := Open(ctx, s.pool.Config().ConnString(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer ops.Close()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	p, _ := s.CreateKey(ctx, NewKey{Hash: "b", Prefix: "bbbbbbbb"})
	w := &stressWorld{t: t, req: s, ops: ops, key: k.ID, purged: p.ID,
		donePage: map[string]bool{}, doneFrame: map[string]bool{}}
	d := stressDuration(t)
	w.run(sweep, d)
	t.Logf("%v: %d visits (%d missed twice), %d frame reports (%d lost their report), %d sweeps, %d deletions, %d interrupted, %d gave up busy, %d final transactions restarted, %d deadlocks retried",
		d, w.visits.Load(), w.doubleMiss.Load(), w.frames.Load(), w.frameMiss.Load(), w.sweeps.Load(), w.deletions.Load(),
		w.interrupted.Load(), w.busy.Load(), ops.restarts.Load(), ops.deadlocks.Load()+s.deadlocks.Load())
	if w.failed.Load() {
		t.FailNow()
	}
	if w.visits.Load() < 100 || w.deletions.Load() < 10 {
		t.Fatalf("the world did not run: %d visits, %d deletions", w.visits.Load(), w.deletions.Load())
	}

	// At rest, with no further visit: every count is exact.
	checkCounts(t, s)

	// No row of a visitor that a completed deletion selected is left in any
	// table of the inventory, including one a request in flight wrote.
	gone := func(what string, page, frame map[string]bool) {
		t.Helper()
		var ids []string
		for id := range page {
			ids = append(ids, id)
		}
		if n := count(t, s, `SELECT
			(SELECT count(*) FROM visitors WHERE id = ANY($1)) +
			(SELECT count(*) FROM visitor_thumbmarks WHERE visitor_id = ANY($1)) +
			(SELECT count(*) FROM events WHERE visitor_id = ANY($1))`, ids); n != 0 {
			t.Errorf("%s: %d rows of %d deleted page visitors remain", what, n, len(ids))
		}
		ids = ids[:0]
		for id := range frame {
			ids = append(ids, id)
		}
		if n := count(t, s, `SELECT
			(SELECT count(*) FROM widget_visitors WHERE id = ANY($1)) +
			(SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($1)) +
			(SELECT count(*) FROM widget_reports WHERE visitor_id = ANY($1))`, ids); n != 0 {
			t.Errorf("%s: %d rows of %d deleted frame visitors remain", what, n, len(ids))
		}
	}
	gone("completed deletions", w.donePage, w.doneFrame)
	if len(w.donePage) == 0 || len(w.doneFrame) == 0 {
		t.Errorf("deletions selected %d page and %d frame visitors: nothing was tested", len(w.donePage), len(w.doneFrame))
	}

	// Every interrupted or abandoned deletion is run again with the same
	// selector, and finishes.
	for _, req := range w.pending {
		res, err := ops.DeleteVisitorData(ctx, req)
		if err != nil || !res.Complete {
			t.Fatalf("repeat of an interrupted %s deletion: %+v %v", req.Kind, res, err)
		}
		w.record(req.Kind, res)
	}
	checkCounts(t, s)
	gone("after the repeats", w.donePage, w.doneFrame)
	if !sweep {
		// Nothing but deletions removed rows here, so the interruptions and
		// their repeats have stranded nothing: no event names a visitor that
		// does not exist, and no report a frame visitor that does not. (With
		// the sweep an event outlives its pruned visitor by design, until
		// NAZR_EVENT_RETENTION, and a report its pruned frame visitor.)
		if n := count(t, s, `SELECT count(*) FROM events e WHERE e.api_key_id = $1::uuid
			AND NOT EXISTS (SELECT 1 FROM visitors v WHERE v.id = e.visitor_id)`, k.ID); n != 0 {
			t.Errorf("%d events name a visitor that does not exist", n)
		}
		if n := count(t, s, `SELECT count(*) FROM widget_reports r WHERE r.visitor_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM widget_visitors v WHERE v.id = r.visitor_id)`); n != 0 {
			t.Errorf("%d reports name a frame visitor that does not exist", n)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM visitor_thumbmarks t WHERE NOT EXISTS (SELECT 1 FROM visitors v WHERE v.id = t.visitor_id)`); n != 0 {
		t.Errorf("%d thumbmark rows without a visitor", n)
	}

	// Deleting every value there is empties the key: nothing is out of reach
	// of its selector.
	for i := range stressThumbmarks {
		if _, err := ops.DeleteVisitorData(ctx, DeleteRequest{KeyID: k.ID, Kind: SelectorThumbmark, Value: tmh(i), MaxVisitors: 1 << 30, Actor: ActorCLI}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range stressHashes {
		if _, err := ops.DeleteVisitorData(ctx, DeleteRequest{KeyID: k.ID, Kind: SelectorDeviceHash, Value: tmh(0xd000 + i), MaxVisitors: 1 << 30, Actor: ActorCLI}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tbl := range []string{"visitor_thumbmarks", "thumbmark_counts", "events", "widget_visitor_hashes", "widget_reports"} {
		if n := count(t, s, `SELECT count(*) FROM `+tbl+` WHERE api_key_id = $1::uuid`, k.ID); n != 0 {
			t.Errorf("%s: %d rows remain after every value was deleted", tbl, n)
		}
	}
	checkCounts(t, s)

	// The purged key: one more purge at rest empties it.
	if _, err := ops.PurgeKey(ctx, p.ID, PurgeOptions{Actor: ActorCLI}); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"visitors", "visitor_thumbmarks", "thumbmark_counts", "events"} {
		if n := count(t, s, `SELECT count(*) FROM `+tbl+` WHERE api_key_id = $1::uuid`, p.ID); n != 0 {
			t.Errorf("%s: %d rows of the purged key remain", tbl, n)
		}
	}
	if n := count(t, s, `SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, p.ID); n != 0 {
		t.Errorf("visitor_count of the purged key = %d", n)
	}
	checkCounts(t, s)
	// An audit row per completed deletion, and none holds an identifier.
	// One audit row per completed deletion that matched, before the repeats
	// and the final sweep of every value added theirs.
	if n := count(t, s, `SELECT count(*) FROM deletion_log WHERE kind <> 'key_purge'`); n < w.matched.Load() {
		t.Errorf("%d audit rows for %d completed deletions that matched", n, w.matched.Load())
	}
}

// Requests, the sweep, frame visitor pruning, deletions by all four selectors
// (some interrupted and repeated) and a key purge run together.
func TestStressRequestsSweepAndDeletions(t *testing.T) { testStress(t, true) }

// The same without retention, where a deletion is the only thing that
// removes rows, so that the stronger statements can be checked.
func TestStressRequestsAndDeletions(t *testing.T) { testStress(t, false) }
