package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Sizes of the page visitor sweep and of the deletion procedures. None is a
// setting.
const (
	// visitorSweepPage is how many visitors one page of the sweep walks.
	visitorSweepPage = 5000
	// thumbmarkBatch is the most (key, thumbmark) pairs, and so the most
	// advisory locks, one transaction takes.
	thumbmarkBatch = 256
	// visitorChunk is the most visitor rows one transaction locks.
	visitorChunk = 200
	// deadlockRetries is how often a transaction that failed with
	// deadlock_detected is run again.
	deadlockRetries = 3
)

// The statements that walk a table in primary-key order, for the sweep, a
// deletion and a key purge. Each names its order column through the table
// alias. A bare `ORDER BY id` beside `id::text` in the select list names that
// output column, which is text and which no index orders: every page would
// then read and sort all the rows after its cursor, and a pass over the table
// would read it once per page instead of once.
const (
	// sweepPageSQL is one page of the sweep's walk over visitors.
	sweepPageSQL = `SELECT v.id::text FROM visitors v WHERE v.id > $1 ORDER BY v.id LIMIT $2`
	// sweepThumbmarksSQL reads the stale thumbmark rows of a page.
	sweepThumbmarksSQL = `SELECT x.api_key_id::text, x.visitor_id::text, x.thumbmark FROM visitor_thumbmarks x
		 WHERE x.visitor_id > $1 AND x.visitor_id <= $2 AND x.last_seen < $3 AND (x.visitor_id, x.thumbmark) > ($4, $5)
		 ORDER BY x.visitor_id, x.thumbmark LIMIT $6`
	// sweepVisitorsSQL locks a chunk of a page's stale visitors. A visitor
	// that a visit refreshed and committed is rechecked against last_seen and
	// not returned.
	sweepVisitorsSQL = `SELECT v.id::text FROM visitors v WHERE v.id > $1 AND v.id <= $2 AND v.last_seen < $3
		 ORDER BY v.id LIMIT $4 FOR UPDATE SKIP LOCKED`
	// deletionThumbmarksSQL reads thumbmark rows of the selected visitors
	// that do not carry the thumbmark $3 (all of them when $3 is empty).
	deletionThumbmarksSQL = `SELECT x.visitor_id::text, x.thumbmark FROM visitor_thumbmarks x
		 WHERE x.visitor_id = ANY($2::bpchar[]) AND x.api_key_id = $1::uuid AND ($3 = '' OR x.thumbmark <> $3)
		 ORDER BY x.visitor_id, x.thumbmark LIMIT $4`
	// lockVisitorsSQL and lockWidgetVisitorsSQL lock a chunk of selected
	// visitors in id order for a final transaction.
	lockVisitorsSQL       = `SELECT v.id::text FROM visitors v WHERE v.id = ANY($2::bpchar[]) AND v.api_key_id = $1::uuid ORDER BY v.id FOR UPDATE`
	lockWidgetVisitorsSQL = `SELECT v.id::text FROM widget_visitors v WHERE v.id = ANY($2::bpchar[]) AND v.api_key_id = $1::uuid ORDER BY v.id FOR UPDATE`
	// purgeWidgetVisitorsSQL and purgeVisitorsSQL lock the next frame
	// visitors, and the next page visitors after a cursor, of a key.
	purgeWidgetVisitorsSQL = `SELECT v.id::text FROM widget_visitors v WHERE v.api_key_id = $1::uuid ORDER BY v.id LIMIT $2 FOR UPDATE`
	purgeVisitorsSQL       = `SELECT v.id::text FROM visitors v WHERE v.api_key_id = $1::uuid AND v.id > $2 ORDER BY v.id LIMIT $3 FOR UPDATE`
)

// retentionLock is the session-level advisory lock key ("nazrretn") that lets
// one replica prune at a time. It lies outside the 32-bit range, so it cannot
// equal a hashtext lock key.
const retentionLock int64 = 0x6e617a727265746e

// PruneResult is what one Prune call deleted, per table. The device hashes
// that go with a frame visitor by cascade are not counted.
type PruneResult struct {
	Events, WidgetReports, ClientLogs, WidgetVisitors int64
}

// Total is the sum over the tables.
func (r PruneResult) Total() int64 {
	return r.Events + r.WidgetReports + r.ClientLogs + r.WidgetVisitors
}

// Prune deletes events and widget reports older than eventsBefore, client logs
// older than logsBefore and frame visitors (with their device hashes) last seen
// before widgetVisitorsBefore, in batches. A zero cutoff skips its tables. It
// returns the rows deleted per table.
func (s *Store) Prune(ctx context.Context, eventsBefore, logsBefore, widgetVisitorsBefore time.Time, batch int) (PruneResult, error) {
	if batch <= 0 {
		batch = 10000
	}
	var res PruneResult
	for _, q := range []struct {
		sql    string
		before time.Time
		n      *int64
	}{
		{`DELETE FROM events WHERE id IN (SELECT id FROM events WHERE created_at < $1 LIMIT $2)`, eventsBefore, &res.Events},
		{`DELETE FROM widget_reports WHERE id IN (SELECT id FROM widget_reports WHERE created_at < $1 LIMIT $2)`, eventsBefore, &res.WidgetReports},
		{`DELETE FROM client_logs WHERE id IN (SELECT id FROM client_logs WHERE created_at < $1 LIMIT $2)`, logsBefore, &res.ClientLogs},
		// The outer last_seen test spares a visitor that a concurrent
		// ResolveWidgetVisitor refreshed after the subquery chose it.
		{`DELETE FROM widget_visitors WHERE last_seen < $1 AND id IN (SELECT id FROM widget_visitors WHERE last_seen < $1 LIMIT $2)`, widgetVisitorsBefore, &res.WidgetVisitors},
	} {
		if q.before.IsZero() {
			continue
		}
		for {
			// A batch locks its rows in no fixed order, so it can deadlock
			// with a deletion on request that holds some of them.
			var n int64
			err := s.retryDeadlock(ctx, func() error {
				tag, err := s.pool.Exec(ctx, q.sql, q.before, batch)
				n = tag.RowsAffected()
				return err
			})
			if err != nil {
				return res, err
			}
			*q.n += n
			if n < int64(batch) {
				break
			}
		}
	}
	return res, nil
}

// RetentionCounts is what a retention run would delete, per table.
type RetentionCounts struct {
	Events, WidgetReports, ClientLogs, WidgetVisitors, Visitors, VisitorThumbmarks int64
}

// CountPrunable returns what Prune and PruneVisitors would delete with the
// same cutoffs, and deletes nothing. A zero cutoff counts nothing for its
// tables. The visitor number counts the stale visitors whose thumbmark rows
// are all stale, which is what one run removes when no visit comes in.
func (s *Store) CountPrunable(ctx context.Context, eventsBefore, logsBefore, widgetVisitorsBefore, visitorsBefore time.Time) (RetentionCounts, error) {
	var c RetentionCounts
	for _, q := range []struct {
		sql    string
		before time.Time
		n      *int64
	}{
		{`SELECT count(*) FROM events WHERE created_at < $1`, eventsBefore, &c.Events},
		{`SELECT count(*) FROM widget_reports WHERE created_at < $1`, eventsBefore, &c.WidgetReports},
		{`SELECT count(*) FROM client_logs WHERE created_at < $1`, logsBefore, &c.ClientLogs},
		{`SELECT count(*) FROM widget_visitors WHERE last_seen < $1`, widgetVisitorsBefore, &c.WidgetVisitors},
		{`SELECT count(*) FROM visitor_thumbmarks WHERE last_seen < $1`, visitorsBefore, &c.VisitorThumbmarks},
		{`SELECT count(*) FROM visitors v WHERE v.last_seen < $1 AND NOT EXISTS (
		    SELECT 1 FROM visitor_thumbmarks t WHERE t.visitor_id = v.id AND t.last_seen >= $1)`, visitorsBefore, &c.Visitors},
	} {
		if q.before.IsZero() {
			continue
		}
		if err := s.pool.QueryRow(ctx, q.sql, q.before).Scan(q.n); err != nil {
			return c, err
		}
	}
	return c, nil
}

// VisitorPruneOptions tunes one PruneVisitors call.
type VisitorPruneOptions struct {
	// Cursor is the visitor id after which the pass continues: the Cursor of
	// an earlier result that was not Done. Empty starts a new pass.
	Cursor string
	// Budget is how long the call may work; it stops after the page during
	// which the budget ran out. Zero is no limit.
	Budget time.Duration
	// Progress, when set, is called with the running result each time
	// another ProgressEvery visitors have been deleted. ProgressEvery of
	// zero or less is DefaultProgressEvery.
	Progress      func(VisitorPruneResult)
	ProgressEvery int64
}

// DefaultProgressEvery is how many deleted visitors lie between two Progress
// calls unless the options say otherwise.
const DefaultProgressEvery = 100000

// VisitorPruneResult is what one PruneVisitors call deleted. Done reports
// that the pass reached the end of the visitors table; when it is false,
// Cursor is where the next call continues.
type VisitorPruneResult struct {
	Visitors, VisitorThumbmarks int64
	Done                        bool
	Cursor                      string
}

// PruneVisitors is one full pass of the page visitor sweep: it deletes every
// visitor_thumbmarks row last seen before `before`, and every visitor last
// seen before it that has no thumbmark row left. A zero `before` deletes
// nothing.
func (s *Store) PruneVisitors(ctx context.Context, before time.Time) (VisitorPruneResult, error) {
	return s.PruneVisitorsWith(ctx, before, VisitorPruneOptions{})
}

// PruneVisitorsWith is PruneVisitors with a resume cursor, a time budget and
// a progress callback.
//
// The pass walks visitors in primary-key order in pages. For each page it
// first deletes the stale thumbmark rows, in batches that hold RecordVisit's
// advisory lock of every (key, thumbmark) pair they touch and recount the
// pair before they commit, and then the stale visitors that have no thumbmark
// row, in chunks that skip a visitor a request holds. No index on
// visitors.last_seen is needed, and a request never fails because of it: a
// visit of a visitor that was deleted since its lookup gets ErrNotFound from
// RecordVisit, which the resolver answers by resolving again.
func (s *Store) PruneVisitorsWith(ctx context.Context, before time.Time, opts VisitorPruneOptions) (VisitorPruneResult, error) {
	res := VisitorPruneResult{Cursor: opts.Cursor}
	if before.IsZero() {
		res.Done, res.Cursor = true, ""
		return res, nil
	}
	start := time.Now()
	reported, every := int64(0), opts.ProgressEvery
	if every <= 0 {
		every = DefaultProgressEvery
	}
	for {
		ids, err := queryStrings(ctx, s.pool, sweepPageSQL, res.Cursor, visitorSweepPage)
		if err != nil {
			return res, err
		}
		if len(ids) == 0 {
			res.Done, res.Cursor = true, ""
			return res, nil
		}
		lo, hi := res.Cursor, ids[len(ids)-1]
		if err := s.pruneThumbmarkPage(ctx, lo, hi, before, &res); err != nil {
			return res, err
		}
		if err := s.pruneVisitorPage(ctx, lo, hi, before, &res); err != nil {
			return res, err
		}
		res.Cursor = hi
		if opts.Progress != nil && res.Visitors-reported >= every {
			reported = res.Visitors
			opts.Progress(res)
		}
		if len(ids) < visitorSweepPage {
			res.Done, res.Cursor = true, ""
			return res, nil
		}
		// Checked after a page, so that every call makes progress.
		if opts.Budget > 0 && time.Since(start) >= opts.Budget {
			return res, nil
		}
	}
}

// pruneThumbmarkPage deletes the stale thumbmark rows of the visitors in
// (lo, hi], thumbmarkBatch rows at a time in primary-key order.
func (s *Store) pruneThumbmarkPage(ctx context.Context, lo, hi string, before time.Time, res *VisitorPruneResult) error {
	v, t := "", ""
	for {
		rows, err := s.pool.Query(ctx, sweepThumbmarksSQL, lo, hi, before, v, t, thumbmarkBatch)
		if err != nil {
			return err
		}
		var keys, visitors, thumbmarks []string
		for rows.Next() {
			var k, vid, tm string
			if err := rows.Scan(&k, &vid, &tm); err != nil {
				rows.Close()
				return err
			}
			keys, visitors, thumbmarks = append(keys, k), append(visitors, vid), append(thumbmarks, tm)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(keys) == 0 {
			return nil
		}
		n, err := s.deleteThumbmarkRows(ctx, keys, visitors, thumbmarks, before)
		if err != nil {
			return err
		}
		res.VisitorThumbmarks += n
		if len(keys) < thumbmarkBatch {
			return nil
		}
		v, t = visitors[len(visitors)-1], thumbmarks[len(thumbmarks)-1]
	}
}

// pruneVisitorPage deletes the stale visitors in (lo, hi] that have no
// thumbmark row, visitorChunk at a time. A visitor that a request holds is
// skipped and seen again at the next run.
func (s *Store) pruneVisitorPage(ctx context.Context, lo, hi string, before time.Time, res *VisitorPruneResult) error {
	c := lo
	for {
		var ids []string
		var deleted int64
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			var err error
			ids, err = queryStrings(ctx, tx, sweepVisitorsSQL, c, hi, before, visitorChunk)
			if err != nil || len(ids) == 0 {
				return err
			}
			deleted, err = deleteBareVisitors(ctx, tx, ids)
			return err
		})
		if err != nil {
			return err
		}
		res.Visitors += deleted
		if len(ids) < visitorChunk {
			return nil
		}
		c = ids[len(ids)-1]
	}
}

// deleteBareVisitors deletes those of the visitors ids, which the caller has
// locked, that have no thumbmark row, and takes them off their keys'
// visitor_count. The condition keeps the cascade from visitors to
// visitor_thumbmarks from ever removing a counted row.
func deleteBareVisitors(ctx context.Context, tx pgx.Tx, ids []string) (int64, error) {
	keys, err := queryStrings(ctx, tx,
		`DELETE FROM visitors v WHERE v.id = ANY($1::bpchar[])
		   AND NOT EXISTS (SELECT 1 FROM visitor_thumbmarks t WHERE t.visitor_id = v.id)
		 RETURNING v.api_key_id::text`, ids)
	if err != nil {
		return 0, err
	}
	perKey := map[string]int64{}
	for _, k := range keys {
		perKey[k]++
	}
	order := make([]string, 0, len(perKey))
	for k := range perKey {
		order = append(order, k)
	}
	slices.Sort(order) // one order for every caller, so two never wait for each other's key rows
	for _, k := range order {
		if _, err := tx.Exec(ctx,
			`UPDATE api_keys SET visitor_count = GREATEST(visitor_count - $2, 0) WHERE id = $1::uuid`, k, perKey[k]); err != nil {
			return 0, err
		}
	}
	return int64(len(keys)), nil
}

// deleteThumbmarkRows deletes the visitor_thumbmarks rows named by the
// parallel slices (key id in its text form, visitor id, thumbmark) in one
// transaction and returns how many it deleted. With a non-zero staleBefore
// only the rows still last seen before it go: a row that a visit refreshed
// since it was read is kept.
//
// The transaction first takes RecordVisit's advisory lock of every distinct
// (key, thumbmark) pair, in ascending order of the lock key and before any
// row lock, and recounts each pair before it commits. Under the locks the
// recount sees every committed row of its pairs and no uncommitted one, so
// thumbmark_counts stays equal to a fresh count, and a count row never
// outlives the last row it counts. At most thumbmarkBatch distinct pairs
// should be passed.
func (s *Store) deleteThumbmarkRows(ctx context.Context, keys, visitors, thumbmarks []string, staleBefore time.Time) (int64, error) {
	var stale any
	if !staleBefore.IsZero() {
		stale = staleBefore
	}
	var n int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// The subquery is sorted and not flattened, so the locks are taken
		// in ascending order.
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(h) FROM (
			   SELECT DISTINCT hashtext(k || ':' || t) AS h FROM unnest($1::text[], $2::text[]) AS u(k, t) ORDER BY 1
			 ) locks`, keys, thumbmarks); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`DELETE FROM visitor_thumbmarks x USING unnest($1::bpchar[], $2::text[]) AS u(v, t)
			 WHERE x.visitor_id = u.v AND x.thumbmark = u.t AND ($3::timestamptz IS NULL OR x.last_seen < $3)`,
			visitors, thumbmarks, stale)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		return recountThumbmarks(ctx, tx, keys, thumbmarks)
	})
	return n, err
}

// recountThumbmarks sets thumbmark_counts of each (key, thumbmark) pair to a
// fresh count and deletes the count rows that reach zero. The caller holds
// the advisory lock of every pair.
func recountThumbmarks(ctx context.Context, tx pgx.Tx, keys, thumbmarks []string) error {
	const pairs = `(SELECT DISTINCT k::uuid AS k, t FROM unnest($1::text[], $2::text[]) AS u(k, t)) p`
	if _, err := tx.Exec(ctx,
		`UPDATE thumbmark_counts c SET distinct_visitors = (
		   SELECT count(*) FROM visitor_thumbmarks x WHERE x.api_key_id = c.api_key_id AND x.thumbmark = c.thumbmark)
		 FROM `+pairs+` WHERE c.api_key_id = p.k AND c.thumbmark = p.t`, keys, thumbmarks); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`DELETE FROM thumbmark_counts c USING `+pairs+`
		 WHERE c.api_key_id = p.k AND c.thumbmark = p.t AND c.distinct_visitors = 0`, keys, thumbmarks)
	return err
}

// TryRetentionLock takes the session-level advisory lock that lets one
// replica prune at a time. When another session holds it, ok is false. On
// success the lock is held on a pool connection of its own until release is
// called; the caller's statements use other connections. release gives the
// lock back, and closes the connection instead of returning it to the pool
// when the unlock cannot be confirmed, because a session-level lock lasts
// until it is released or the session ends.
func (s *Store) TryRetentionLock(ctx context.Context) (release func(), ok bool, err error) {
	c, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	if err := c.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, retentionLock).Scan(&ok); err != nil {
		// The lock may have been taken although the answer was lost.
		_ = c.Conn().Close(context.WithoutCancel(ctx))
		c.Release()
		return nil, false, err
	}
	if !ok {
		c.Release()
		return nil, false, nil
	}
	return func() {
		// The run's context may be cancelled already; the unlock must not be.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var unlocked bool
		if err := c.QueryRow(uctx, `SELECT pg_advisory_unlock($1)`, retentionLock).Scan(&unlocked); err != nil || !unlocked {
			_ = c.Conn().Close(uctx)
		}
		c.Release() // a closed connection is dropped by the pool, not reused
	}, true, nil
}

// querier is what both the pool and a transaction offer.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// queryStrings returns the first column of every row.
func queryStrings(ctx context.Context, q querier, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// errRollback makes inTx roll back and return nil: the closure decided not to
// write and has recorded why.
var errRollback = errors.New("store: roll back")

// inTx runs fn in a transaction and commits it. A transaction that fails with
// deadlock_detected is run again (retryDeadlock), so fn must be safe to
// repeat and must reset what it reports at its start.
func (s *Store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	return s.retryDeadlock(ctx, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		if err := fn(tx); err != nil {
			if errors.Is(err, errRollback) {
				return nil
			}
			return err
		}
		return tx.Commit(ctx)
	})
}

// retryDeadlock runs fn, and runs it again, up to deadlockRetries times, when
// it fails with deadlock_detected (SQLSTATE 40P01). PostgreSQL has rolled the
// victim back by then, so a repeat starts clean.
func (s *Store) retryDeadlock(ctx context.Context, fn func() error) error {
	for attempt := 0; ; attempt++ {
		err := fn()
		var pg *pgconn.PgError
		if err == nil || attempt >= deadlockRetries || !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
		s.deadlocks.Add(1)
	}
}
