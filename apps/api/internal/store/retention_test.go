package store

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// tmh is a value in the format of a thumbmark and of a device hash.
func tmh(n int) string { return fmt.Sprintf("%032x", n) }

// count returns the one number sql selects.
func count(t testing.TB, s *Store, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := s.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// checkCounts fails unless thumbmark_counts and api_keys.visitor_count equal
// a fresh count of the rows that exist, with no count row for a thumbmark
// without a row and no thumbmark without a count row.
func checkCounts(t testing.TB, s *Store) {
	t.Helper()
	if n := count(t, s, `SELECT count(*) FROM thumbmark_counts c WHERE c.distinct_visitors = 0 OR c.distinct_visitors <>
		(SELECT count(*) FROM visitor_thumbmarks x WHERE x.api_key_id = c.api_key_id AND x.thumbmark = c.thumbmark)`); n != 0 {
		t.Errorf("%d thumbmark_counts rows differ from a fresh count", n)
	}
	if n := count(t, s, `SELECT count(*) FROM (SELECT DISTINCT api_key_id, thumbmark FROM visitor_thumbmarks) x
		WHERE NOT EXISTS (SELECT 1 FROM thumbmark_counts c WHERE c.api_key_id = x.api_key_id AND c.thumbmark = x.thumbmark)`); n != 0 {
		t.Errorf("%d thumbmarks have rows and no count row", n)
	}
	if n := count(t, s, `SELECT count(*) FROM api_keys k WHERE k.visitor_count <>
		(SELECT count(*) FROM visitors v WHERE v.api_key_id = k.id)`); n != 0 {
		t.Errorf("%d keys have a visitor_count that differs from a fresh count", n)
	}
}

// seedVisitors inserts n visitors under keyID with ids prefix+number, each
// last seen at seen with one thumbmark row for one of `thumbmarks` values,
// and brings the counts up to date.
func seedVisitors(t testing.TB, s *Store, keyID, prefix string, n, thumbmarks int, seen time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO visitors (id, api_key_id, first_seen, last_seen)
		 SELECT $2 || lpad(i::text, 26 - length($2), '0'), $1::uuid, $4, $4 FROM generate_series(0, $3::int - 1) i`,
		keyID, prefix, n, seen); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO visitor_thumbmarks (api_key_id, visitor_id, thumbmark, first_seen, last_seen)
		 SELECT $1::uuid, $2 || lpad(i::text, 26 - length($2), '0'), lpad(to_hex(i % $5::int), 32, '0'), $4, $4
		 FROM generate_series(0, $3::int - 1) i`, keyID, prefix, n, seen, thumbmarks); err != nil {
		t.Fatal(err)
	}
	recount(t, s)
}

// recount rebuilds thumbmark_counts and visitor_count from the rows, for
// tests that seed by SQL.
func recount(t testing.TB, s *Store) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM thumbmark_counts`,
		`INSERT INTO thumbmark_counts (api_key_id, thumbmark, distinct_visitors)
		 SELECT api_key_id, thumbmark, count(*) FROM visitor_thumbmarks GROUP BY 1, 2`,
		`UPDATE api_keys k SET visitor_count = (SELECT count(*) FROM visitors v WHERE v.api_key_id = k.id)`,
	} {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPruneVisitors(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k1, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	k2, _ := s.CreateKey(ctx, NewKey{Hash: "b", Prefix: "bbbbbbbb"})
	now := time.Now().UTC().Truncate(time.Microsecond)
	old, fresh, before := now.Add(-100*time.Hour), now.Add(-time.Hour), now.Add(-50*time.Hour)

	// Three pages of the sweep: stale and fresh visitors of two keys, whose
	// ids interleave, sharing 40 thumbmarks.
	seedVisitors(t, s, k1.ID, "A", 6000, 40, old)
	seedVisitors(t, s, k1.ID, "B", 3000, 40, fresh)
	seedVisitors(t, s, k2.ID, "AA", 2500, 40, old)
	seedVisitors(t, s, k2.ID, "C", 500, 40, fresh)

	// A fresh visitor with one stale and one fresh thumbmark row: the stale
	// row goes and its count is recomputed, the visitor stays.
	mixed := newID()
	if _, err := s.CreateVisitor(ctx, k1.ID, mixed, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k1.ID, mixed, tmh(0xaaa), old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k1.ID, mixed, tmh(0xbbb), fresh); err != nil {
		t.Fatal(err)
	}
	// A stale visitor that still has a fresh thumbmark row, which two
	// replicas with disagreeing clocks can leave: it is not deleted.
	skewed := newID()
	if _, err := s.CreateVisitor(ctx, k1.ID, skewed, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k1.ID, skewed, tmh(0xccc), fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE visitors SET last_seen = $2 WHERE id = $1`, skewed, old); err != nil {
		t.Fatal(err)
	}
	// A stale visitor with no thumbmark row at all.
	bare := newID()
	if _, err := s.CreateVisitor(ctx, k2.ID, bare, old); err != nil {
		t.Fatal(err)
	}
	checkCounts(t, s)

	// A zero cutoff deletes nothing.
	if res, err := s.PruneVisitors(ctx, time.Time{}); err != nil || res.Visitors != 0 || res.VisitorThumbmarks != 0 || !res.Done {
		t.Fatalf("zero cutoff: %+v %v", res, err)
	}
	want, err := s.CountPrunable(ctx, time.Time{}, time.Time{}, time.Time{}, before)
	if err != nil {
		t.Fatal(err)
	}
	if want.Visitors != 8501 || want.VisitorThumbmarks != 8501 {
		t.Fatalf("CountPrunable = %+v, want 8501 visitors and 8501 thumbmark rows", want)
	}
	if n := count(t, s, `SELECT count(*) FROM visitors`); n != 12003 {
		t.Fatalf("CountPrunable deleted: %d visitors", n)
	}

	res, err := s.PruneVisitors(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if res.Visitors != want.Visitors || res.VisitorThumbmarks != want.VisitorThumbmarks || !res.Done || res.Cursor != "" {
		t.Fatalf("PruneVisitors = %+v, want what CountPrunable said (%+v)", res, want)
	}
	checkCounts(t, s)
	if n := count(t, s, `SELECT count(*) FROM visitor_thumbmarks WHERE last_seen < $1`, before); n != 0 {
		t.Errorf("%d stale thumbmark rows remain", n)
	}
	if n := count(t, s, `SELECT count(*) FROM visitors WHERE last_seen < $1`, before); n != 1 {
		t.Errorf("%d stale visitors remain, want only the one with a fresh thumbmark row", n)
	}
	if n := count(t, s, `SELECT count(*) FROM visitors WHERE id = ANY($1)`, []string{mixed, skewed}); n != 2 {
		t.Errorf("a visitor that should stay was deleted")
	}
	if n := count(t, s, `SELECT count(*) FROM visitor_thumbmarks WHERE visitor_id = ANY($1)`, []string{mixed, skewed}); n != 2 {
		t.Errorf("%d thumbmark rows of the two kept visitors, want 2", n)
	}
	if n := count(t, s, `SELECT count(*) FROM thumbmark_counts WHERE thumbmark = $1`, tmh(0xaaa)); n != 0 {
		t.Errorf("the count row of a thumbmark with no row left remains")
	}
	if n := count(t, s, `SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, k1.ID); n != 3002 {
		t.Errorf("key 1 visitor_count = %d, want 3002", n)
	}
	if n := count(t, s, `SELECT visitor_count FROM api_keys WHERE id = $1::uuid`, k2.ID); n != 500 {
		t.Errorf("key 2 visitor_count = %d, want 500", n)
	}
	// A second pass only reads.
	if res, err := s.PruneVisitors(ctx, before); err != nil || res.Visitors != 0 || res.VisitorThumbmarks != 0 {
		t.Fatalf("second pass: %+v %v", res, err)
	}
}

// A pass that runs out of its budget stops after a page and continues from
// its cursor.
func TestPruneVisitorsBudgetAndCursor(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC()
	seedVisitors(t, s, k.ID, "A", 2*visitorSweepPage+10, 7, now.Add(-100*time.Hour))
	before := now.Add(-time.Hour)

	var total VisitorPruneResult
	cursor, calls := "", 0
	for {
		calls++
		res, err := s.PruneVisitorsWith(ctx, before, VisitorPruneOptions{Cursor: cursor, Budget: time.Nanosecond})
		if err != nil {
			t.Fatal(err)
		}
		total.Visitors += res.Visitors
		total.VisitorThumbmarks += res.VisitorThumbmarks
		if res.Done {
			break
		}
		if res.Cursor <= cursor {
			t.Fatalf("call %d made no progress: cursor %q after %q", calls, res.Cursor, cursor)
		}
		if res.Visitors != visitorSweepPage {
			t.Fatalf("call %d deleted %d visitors, want one page", calls, res.Visitors)
		}
		cursor = res.Cursor
	}
	if calls != 3 || total.Visitors != 2*visitorSweepPage+10 || total.VisitorThumbmarks != total.Visitors {
		t.Fatalf("%d calls deleted %+v", calls, total)
	}
	checkCounts(t, s)
	if n := count(t, s, `SELECT count(*) FROM thumbmark_counts`); n != 0 {
		t.Fatalf("%d count rows remain for a key with no visitor", n)
	}
}

// Progress is reported each time another ProgressEvery visitors are deleted.
// The sweep looks after each page, so the calls fall on page boundaries.
func TestPruneVisitorsProgress(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC()
	seedVisitors(t, s, k.ID, "A", 4*visitorSweepPage, 30, now.Add(-100*time.Hour))
	var seen []int64
	res, err := s.PruneVisitorsWith(ctx, now.Add(-time.Hour), VisitorPruneOptions{
		ProgressEvery: 2 * visitorSweepPage,
		Progress:      func(r VisitorPruneResult) { seen = append(seen, r.Visitors) }})
	if err != nil || res.Visitors != 4*visitorSweepPage {
		t.Fatalf("%+v %v", res, err)
	}
	if len(seen) != 2 || seen[0] != 2*visitorSweepPage || seen[1] != 4*visitorSweepPage {
		t.Fatalf("progress calls at %v, want [%d %d]", seen, 2*visitorSweepPage, 4*visitorSweepPage)
	}
	if DefaultProgressEvery != 100000 {
		t.Fatalf("DefaultProgressEvery = %d, the design says 100000", DefaultProgressEvery)
	}
	checkCounts(t, s)
}

// TestSweepMeasure is a measurement, not a check: with NAZR_SWEEP_VISITORS=n
// it times one pass over n visitors that has nothing to delete, and the pass
// that deletes half of them. The numbers go into the pull request.
func TestSweepMeasure(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("NAZR_SWEEP_VISITORS"))
	if n <= 0 {
		t.Skip("set NAZR_SWEEP_VISITORS to the number of visitors to measure with")
	}
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC()
	seedVisitors(t, s, k.ID, "A", n/2, 5000, now.Add(-100*time.Hour))
	seedVisitors(t, s, k.ID, "B", n-n/2, 5000, now)
	if _, err := s.pool.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := s.PruneVisitors(ctx, now.Add(-1000*time.Hour))
	if err != nil || res.Visitors != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	t.Logf("a pass over %d visitors with nothing to delete: %v", n, time.Since(start).Round(time.Millisecond))
	start = time.Now()
	res, err = s.PruneVisitors(ctx, now.Add(-time.Hour))
	if err != nil || res.Visitors != int64(n/2) {
		t.Fatalf("%+v %v", res, err)
	}
	d := time.Since(start)
	t.Logf("a pass that deletes %d visitors and %d thumbmark rows of %d: %v (%.0f visitors a second)",
		res.Visitors, res.VisitorThumbmarks, n, d.Round(time.Millisecond), float64(res.Visitors)/d.Seconds())
	checkCounts(t, s)
}

// The statements that walk a table page by page read it in primary-key order
// and never sort: each names its order column through the table alias. With
// a bare `ORDER BY id` beside `id::text` the order would be that of the text
// output column, which no index gives, and every page would read and sort
// all the rows after its cursor. With sorting discouraged the planner takes
// an index order wherever the statement allows one, so a Sort node in the
// plan means the statement allows none.
func TestWalkingStatementsNeedNoSort(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC()
	seedVisitors(t, s, k.ID, "0A", 3000, 50, now)
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO widget_visitors (id, api_key_id, first_seen, last_seen)
		 SELECT '0B' || lpad(i::text, 24, '0'), $1::uuid, now(), now() FROM generate_series(0, 2999) i`, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	some := []string{"0A" + strings.Repeat("0", 23) + "7", "0A" + strings.Repeat("0", 23) + "8"}
	for _, q := range []struct {
		name, sql string
		args      []any
	}{
		{"sweep page", sweepPageSQL, []any{"", visitorSweepPage}},
		{"sweep thumbmark rows", sweepThumbmarksSQL, []any{"", "0A" + strings.Repeat("0", 20) + "2000", now, "", "", thumbmarkBatch}},
		{"sweep visitors", sweepVisitorsSQL, []any{"", "0A" + strings.Repeat("0", 20) + "2000", now, visitorChunk}},
		{"deletion thumbmark rows", deletionThumbmarksSQL, []any{k.ID, some, "", thumbmarkBatch}},
		{"purge frame visitors", purgeWidgetVisitorsSQL, []any{k.ID, deletionBatch}},
		{"purge visitors", purgeVisitorsSQL, []any{k.ID, "", visitorChunk}},
	} {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SET LOCAL enable_sort = off`); err != nil {
			t.Fatal(err)
		}
		lines, err := queryStrings(ctx, tx, `EXPLAIN (COSTS OFF) `+q.sql, q.args...)
		_ = tx.Rollback(ctx)
		if err != nil {
			t.Fatalf("%s: %v", q.name, err)
		}
		plan := strings.Join(lines, "\n")
		if strings.Contains(plan, "Sort") || !strings.Contains(plan, "Index") {
			t.Errorf("%s does not read in index order:\n%s", q.name, plan)
		}
	}
}

// A visitor that a request holds is skipped and deleted at the next run; a
// thumbmark row that a visit refreshed since it was read is kept.
func TestPruneVisitorsSkipsLockedAndRefreshed(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC().Truncate(time.Microsecond)
	old, before := now.Add(-100*time.Hour), now.Add(-time.Hour)
	held, free := newID(), newID()
	for _, id := range []string{held, free} {
		if _, err := s.CreateVisitor(ctx, k.ID, id, old); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// What RecordVisit holds while it works.
	if _, err := tx.Exec(ctx, `SELECT id FROM visitors WHERE id = $1 FOR NO KEY UPDATE`, held); err != nil {
		t.Fatal(err)
	}
	res, err := s.PruneVisitors(ctx, before)
	if err != nil || res.Visitors != 1 {
		t.Fatalf("with a held visitor: %+v %v, want 1 visitor deleted", res, err)
	}
	if n := count(t, s, `SELECT count(*) FROM visitors WHERE id = $1`, held); n != 1 {
		t.Fatal("the held visitor was deleted")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if res, err := s.PruneVisitors(ctx, before); err != nil || res.Visitors != 1 {
		t.Fatalf("next run: %+v %v, want the visitor deleted", res, err)
	}
	checkCounts(t, s)

	// A stale row is read, a visit refreshes it, and the delete keeps it.
	v := newID()
	if _, err := s.CreateVisitor(ctx, k.ID, v, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k.ID, v, tmh(1), old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k.ID, v, tmh(1), now); err != nil {
		t.Fatal(err)
	}
	n, err := s.deleteThumbmarkRows(ctx, []string{k.ID}, []string{v}, []string{tmh(1)}, before)
	if err != nil || n != 0 {
		t.Fatalf("delete of a refreshed row: %d %v, want 0", n, err)
	}
	if n := count(t, s, `SELECT distinct_visitors FROM thumbmark_counts WHERE thumbmark = $1`, tmh(1)); n != 1 {
		t.Fatalf("count after a kept row = %d, want 1", n)
	}
	// The visitor row: a refresh that commits while the sweep waits is
	// rechecked. SKIP LOCKED never waits, so this is the committed case.
	if res, err := s.PruneVisitors(ctx, before); err != nil || res.Visitors != 0 || res.VisitorThumbmarks != 0 {
		t.Fatalf("refreshed visitor: %+v %v, want nothing deleted", res, err)
	}
	checkCounts(t, s)
}

// The sweep's thumbmark batch waits for a visit that holds the pair's
// advisory lock, and then keeps the row the visit refreshed.
func TestPruneVisitorsWaitsForVisit(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC().Truncate(time.Microsecond)
	old, before := now.Add(-100*time.Hour), now.Add(-time.Hour)
	v := newID()
	if _, err := s.CreateVisitor(ctx, k.ID, v, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordVisit(ctx, k.ID, v, tmh(1), old); err != nil {
		t.Fatal(err)
	}
	// A visit in flight: RecordVisit's lock and its refresh, uncommitted.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2))`, []any{k.ID, tmh(1)}},
		{`UPDATE visitors SET last_seen = $2 WHERE id = $1`, []any{v, now}},
		{`UPDATE visitor_thumbmarks SET last_seen = $2 WHERE visitor_id = $1`, []any{v, now}},
	} {
		if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan VisitorPruneResult, 1)
	go func() {
		res, err := s.PruneVisitors(ctx, before)
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	select {
	case res := <-done:
		t.Fatalf("the sweep did not wait for the visit: %+v", res)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if res := <-done; res.Visitors != 0 || res.VisitorThumbmarks != 0 {
		t.Fatalf("after the visit: %+v, want nothing deleted", res)
	}
	checkCounts(t, s)
}

func TestPruneResultPerTable(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "a", Prefix: "aaaaaaaa"})
	now := time.Now().UTC()
	old := now.Add(-100 * time.Hour)
	v := newVisitor(t, s, k.ID)
	for range 3 {
		if err := s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: k.ID, VisitorID: v, Thumbmark: tmh(1), CreatedAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		reportV(t, s, WidgetReport{APIKeyID: k.ID, Nonce: "n", CreatedAt: old})
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO client_logs (body, created_at) VALUES ('{}', $1)`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO widget_visitors (id, api_key_id, first_seen, last_seen)
		SELECT 'W' || lpad(i::text, 25, '0'), $1::uuid, $2, $2 FROM generate_series(1, 4) i`, k.ID, old); err != nil {
		t.Fatal(err)
	}
	before := now.Add(-time.Hour)
	want := RetentionCounts{Events: 3, WidgetReports: 2, ClientLogs: 1, WidgetVisitors: 4}
	if got, err := s.CountPrunable(ctx, before, before, before, time.Time{}); err != nil || got != want {
		t.Fatalf("CountPrunable = %+v %v, want %+v", got, err, want)
	}
	got, err := s.Prune(ctx, before, before, before, 2)
	if err != nil || got != (PruneResult{Events: 3, WidgetReports: 2, ClientLogs: 1, WidgetVisitors: 4}) || got.Total() != 10 {
		t.Fatalf("Prune = %+v %v", got, err)
	}
}

// One replica prunes at a time: the lock is taken once, and is free again
// after release and after the holder's session ends.
func TestRetentionLock(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	release, ok, err := s.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("first: %v %v", ok, err)
	}
	if _, ok, err := s.TryRetentionLock(ctx); err != nil || ok {
		t.Fatalf("second while held: ok %v err %v, want not ok", ok, err)
	}
	release()
	release2, ok, err := s.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("after release: %v %v", ok, err)
	}
	release2()

	// A cancelled run context must not keep the lock: release unlocks with a
	// context of its own.
	cctx, cancel := context.WithCancel(ctx)
	release3, ok, err := s.TryRetentionLock(cctx)
	if err != nil || !ok {
		t.Fatalf("third: %v %v", ok, err)
	}
	cancel()
	release3()
	release4, ok, err := s.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("after a cancelled holder released: %v %v", ok, err)
	}
	release4()

	// A holder whose session ends frees the lock: a replica that dies
	// mid-run does not block the others.
	conn, err := pgx.Connect(ctx, s.pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, retentionLock).Scan(&got); err != nil || !got {
		t.Fatalf("raw session lock: %v %v", got, err)
	}
	if _, ok, _ := s.TryRetentionLock(ctx); ok {
		t.Fatal("lock taken while another session holds it")
	}
	_ = conn.Close(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		release, ok, err := s.TryRetentionLock(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			release()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock of an ended session was not freed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := s.pool.Stat().AcquiredConns(); n != 0 {
		t.Fatalf("%d pool connections still held", n)
	}
}
