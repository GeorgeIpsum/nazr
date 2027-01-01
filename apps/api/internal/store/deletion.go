package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// The selector kinds of a deletion on request, and the kind an audit row
// carries for a key purge.
const (
	SelectorVisitor      = "visitor"       // a page visitor id
	SelectorThumbmark    = "thumbmark"     // a thumbmark
	SelectorFrameVisitor = "frame_visitor" // a frame visitor id
	SelectorDeviceHash   = "device_hash"   // a device hash
	KindKeyPurge         = "key_purge"
)

// The actors an audit row can name.
const (
	ActorCLI   = "cli"
	ActorAdmin = "admin"
)

const (
	// deletionBatch is how many events or reports one batch deletes.
	deletionBatch = 10000
	// purgeThumbmarkRows is how many thumbmark rows one batch of a key purge
	// deletes, under at most thumbmarkBatch advisory locks.
	purgeThumbmarkRows = 5000
	// deletionRestarts is how often a deletion without a time budget starts
	// its final transaction again before it gives up with ErrVisitorBusy.
	deletionRestarts = 10
	// keyDeleteGrace is how long a key must have been revoked before a purge
	// may delete its row: a key cache entry can outlive a revoke by this long.
	keyDeleteGrace = 2 * time.Minute
)

var (
	// ErrInvalidSelector is returned for a selector kind that is not known or
	// a value that does not have the kind's format.
	ErrInvalidSelector = errors.New("store: invalid selector")
	// ErrVisitorBusy is returned when a deletion kept finding new rows of the
	// visitors it selected: they are being visited. Nothing is left half
	// done that a second run does not finish.
	ErrVisitorBusy = errors.New("store: the visitor is being visited, run again")
	// ErrKeyNotRevoked is returned by a purge asked to delete a key that is
	// live or was revoked less than two minutes ago. Nothing was deleted.
	ErrKeyNotRevoked = errors.New("store: the key must have been revoked at least two minutes ago to be deleted")
)

// TooManyVisitorsError is returned when a selector, or the nonce link of a
// deletion that follows it, selects more visitors than MaxVisitors allows.
// Nothing was deleted, unless the selection grew past the limit while the
// deletion ran (a new visitor showed the value), in which case the rows that
// do not carry the value may be gone and a run with a raised limit finishes.
type TooManyVisitorsError struct {
	// Matched is how many visitors were selected.
	Matched int
}

func (e *TooManyVisitorsError) Error() string {
	return fmt.Sprintf("store: the selector matches %d visitors, more than max_visitors allows", e.Matched)
}

// DeleteRequest asks for the deletion of everything held about the visitors
// one selector names under one API key.
type DeleteRequest struct {
	KeyID string // the key's id (a UUID), revoked or not
	Kind  string // one of the Selector constants
	Value string // a canonical ULID for the visitor kinds, 32 lowercase hex characters for the others
	// MaxVisitors is the most visitors a thumbmark or device-hash selector,
	// and the nonce link when it is followed, may select. Zero or less is 1.
	MaxVisitors int
	// FollowNonce extends the deletion to the visitors of the other
	// namespace that the selected rows are linked to through the nonce.
	FollowNonce bool
	// DryRun counts what would be deleted and deletes nothing.
	DryRun bool
	// Actor is ActorCLI or ActorAdmin; RequestID is the admin request's id,
	// or empty. Both go into the audit row.
	Actor, RequestID string
	// Budget, when positive, is how long the call may work. When it runs
	// out the call returns a result with Complete false and the counts so
	// far, and the same request is repeated to finish. Without a budget the
	// call works until it is done or ErrVisitorBusy.
	Budget time.Duration

	// hook, set by tests, is called after each step with the step's name; an
	// error from it stops the deletion there, as an interruption would.
	hook func(step string) error
}

// DeletionCounts is the number of rows deleted per table. Its JSON form is
// the `deleted` object of the admin route and the `counts` column of the
// audit row.
type DeletionCounts struct {
	Visitors            int64 `json:"visitors"`
	VisitorThumbmarks   int64 `json:"visitor_thumbmarks"`
	Events              int64 `json:"events"`
	WidgetVisitors      int64 `json:"widget_visitors"`
	WidgetVisitorHashes int64 `json:"widget_visitor_hashes"`
	WidgetReports       int64 `json:"widget_reports"`
	ClientLogs          int64 `json:"client_logs"`
}

// Total is the sum over the tables.
func (c DeletionCounts) Total() int64 {
	return c.Visitors + c.VisitorThumbmarks + c.Events + c.WidgetVisitors + c.WidgetVisitorHashes + c.WidgetReports + c.ClientLogs
}

// DeletionResult is the outcome of DeleteVisitorData or PurgeKey.
type DeletionResult struct {
	// DeletionID is the id of the audit row. It is empty for a dry run, for
	// a selector that matched nothing and for a run that is not Complete.
	DeletionID string
	DryRun     bool
	// Complete is false only when the time budget ran out first.
	Complete bool
	// Matched reports whether the selector found anything.
	Matched bool
	// Deleted counts the rows deleted, or for a dry run the rows a run would
	// delete.
	Deleted DeletionCounts
	// LinkedPageVisitors and LinkedFrameVisitors count the visitors of the
	// other namespace that the selected rows are linked to through the
	// nonce, whether or not the link was followed.
	LinkedPageVisitors, LinkedFrameVisitors int64

	// ids are the visitor ids the selector last resolved to and linkedIDs
	// the visitors of the other namespace the run followed the nonce link
	// to. A run that completed has deleted both. Tests read them.
	ids, linkedIDs []string
}

// ValidSelector reports whether value has the format of the selector kind: a
// canonical ULID for the visitor kinds, 32 lowercase hexadecimal characters
// for a thumbmark or a device hash. A command checks it before it opens the
// database, so that a malformed value is a usage error.
func ValidSelector(kind, value string) bool { return validSelector(kind, value) }

// validSelector reports whether value has the format of kind.
func validSelector(kind, value string) bool {
	switch kind {
	case SelectorVisitor, SelectorFrameVisitor:
		id, err := ulid.ParseStrict(value)
		return err == nil && id.String() == value
	case SelectorThumbmark, SelectorDeviceHash:
		if len(value) != 32 {
			return false
		}
		for _, c := range value {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
		return true
	}
	return false
}

// canonicalKeyID returns the text form PostgreSQL gives the key's id, which
// is the form the advisory lock keys are computed from, or ErrNotFound.
func (s *Store) canonicalKeyID(ctx context.Context, q querier, keyID string) (string, error) {
	if !ValidUUID(keyID) {
		return "", ErrNotFound
	}
	var id string
	err := q.QueryRow(ctx, `SELECT id::text FROM api_keys WHERE id = $1::uuid`, keyID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// errIncomplete and the two restart errors steer a deletion internally.
var (
	errIncomplete   = errors.New("store: deletion time budget ran out")
	errRestartFirst = errors.New("store: deletion: the selection grew")
	errRestartRows  = errors.New("store: deletion: a visit came in")
)

// deletion is one run of DeleteVisitorData.
type deletion struct {
	s        *Store
	req      DeleteRequest
	key      string // canonical text form
	max      int
	deadline time.Time // zero: no budget
	restarts int
	counts   DeletionCounts
	res      *DeletionResult
}

func (d *deletion) budget() error {
	if !d.deadline.IsZero() && !time.Now().Before(d.deadline) {
		return errIncomplete
	}
	return nil
}

func (d *deletion) step(name string) error {
	if d.req.hook != nil {
		if err := d.req.hook(name); err != nil {
			return err
		}
	}
	return nil
}

// restart accounts for one restart of a final transaction and pauses. With a
// budget a deletion restarts until the budget ends; without one it gives up
// after deletionRestarts.
func (d *deletion) restart(ctx context.Context) error {
	d.restarts++
	d.s.restarts.Add(1)
	if d.deadline.IsZero() && d.restarts > deletionRestarts {
		return ErrVisitorBusy
	}
	if err := d.budget(); err != nil {
		return err
	}
	t := time.NewTimer(time.Duration(min(d.restarts, 10)) * 10 * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// DeleteVisitorData deletes everything held about the visitors that one
// selector names under one key: the procedure of the design spec, section
// 8.4. It returns ErrNotFound for a key id that names no key,
// ErrInvalidSelector for a malformed selector, a *TooManyVisitorsError when
// the guard refused, and ErrVisitorBusy when the selected visitors would not
// hold still.
//
// Rows that carry the selector's value are deleted last, so a run that was
// interrupted is repeated with the same selector and finds what is left. The
// deletion is exact for the visitors it selected: every writer of their rows
// is excluded by the lock it already takes (RecordVisit, InsertEvent,
// ResolveWidgetVisitor), so when the call reports completion no row names
// one of them, including a row written by a request that was in flight.
// A completed run writes one audit row, which holds no identifier.
func (s *Store) DeleteVisitorData(ctx context.Context, req DeleteRequest) (DeletionResult, error) {
	var res DeletionResult
	if !validSelector(req.Kind, req.Value) {
		return res, ErrInvalidSelector
	}
	if req.Actor != ActorCLI && req.Actor != ActorAdmin {
		return res, fmt.Errorf("store: deletion actor %q is not %s or %s", req.Actor, ActorCLI, ActorAdmin)
	}
	key, err := s.canonicalKeyID(ctx, s.pool, req.KeyID)
	if err != nil {
		return res, err
	}
	d := &deletion{s: s, req: req, key: key, max: max(req.MaxVisitors, 1), res: &res}
	if req.Budget > 0 {
		d.deadline = time.Now().Add(req.Budget)
	}
	err = d.run(ctx)
	res.Deleted = d.counts
	switch {
	case errors.Is(err, errIncomplete):
		res.Complete, res.Matched = false, true
		return res, nil
	case err != nil:
		return res, err
	}
	res.Complete = true
	return res, nil
}

func (d *deletion) run(ctx context.Context) error {
	pageSide := d.req.Kind == SelectorVisitor || d.req.Kind == SelectorThumbmark
	byID := d.req.Kind == SelectorVisitor || d.req.Kind == SelectorFrameVisitor
	var given []string
	if byID {
		given = []string{d.req.Value}
	}

	// Step 1: resolve, guard, dry run.
	var ids, linked []string
	var err error
	matched := false
	if pageSide {
		if ids, err = d.resolvePage(ctx, d.s.pool, d.req.Kind, d.req.Value, given); err != nil {
			return err
		}
		matched = len(ids) > 0
		if linked, err = d.linkedFrameVisitors(ctx, ids); err != nil {
			return err
		}
		d.res.LinkedFrameVisitors = int64(len(linked))
	} else {
		if ids, err = d.resolveFrame(ctx, d.s.pool, d.req.Kind, d.req.Value, given); err != nil {
			return err
		}
		matched = len(ids) > 0
		if !matched && d.req.Kind == SelectorDeviceHash {
			// A report that earned no token names no visitor and is found
			// only by the device hash.
			if err := d.s.pool.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM widget_reports WHERE api_key_id = $1::uuid AND device_hash = $2)`,
				d.key, d.req.Value).Scan(&matched); err != nil {
				return err
			}
		}
		if linked, err = d.linkedPageVisitors(ctx, ids); err != nil {
			return err
		}
		d.res.LinkedPageVisitors = int64(len(linked))
	}
	if !byID && len(ids) > d.max {
		return &TooManyVisitorsError{Matched: len(ids)}
	}
	if !d.req.FollowNonce {
		linked = nil
	}
	if len(linked) > d.max {
		return &TooManyVisitorsError{Matched: len(linked)}
	}
	d.res.linkedIDs = linked
	d.res.Matched = matched
	if !matched {
		return nil
	}
	if d.req.DryRun {
		d.res.DryRun = true
		return d.count(ctx, pageSide, ids, linked)
	}

	// The linked side goes first: the link is read from rows that the
	// primary side deletes. Its visitors are deleted by id, and one step only
	// is followed. On the linked side the rows that carry the link go last,
	// with the visitor row, in the final transaction: a run interrupted
	// before it leaves the linked visitor in place and still linked, so the
	// same request finds it again, and a run past it has left nothing.
	if len(linked) > 0 {
		nonces, err := d.linkNonces(ctx, pageSide, ids)
		if err != nil {
			return err
		}
		if pageSide {
			err = d.frame(ctx, SelectorFrameVisitor, "", linked, side{linked: true, link: nonces})
		} else {
			err = d.page(ctx, SelectorVisitor, "", linked, side{linked: true, link: nonces})
		}
		if err != nil {
			return err
		}
		if err := d.step("linked"); err != nil {
			return err
		}
	}
	if pageSide {
		err = d.page(ctx, d.req.Kind, d.req.Value, given, side{})
	} else {
		err = d.frame(ctx, d.req.Kind, d.req.Value, given, side{})
	}
	if err != nil {
		return err
	}

	// The audit row is the last step, so it exists exactly when a run found
	// nothing more to delete.
	id, err := d.s.insertDeletionLog(ctx, d.key, d.req.Kind, d.req.Actor, d.req.RequestID, d.req.FollowNonce, d.counts)
	if err != nil {
		return err
	}
	d.res.DeletionID = id
	return nil
}

// resolvePage returns the page visitor ids a selector names under the key,
// in id order. A by-id selector (given) names those of the given ids that a
// visitors row or an event of the key has; a thumbmark names every visitor
// with a thumbmark row or an event for it. Selecting through events as well
// reaches a visitor whose row was pruned and a thumbmark whose row was.
func (d *deletion) resolvePage(ctx context.Context, q querier, kind, value string, given []string) ([]string, error) {
	if kind == SelectorThumbmark {
		return queryStrings(ctx, q,
			`SELECT visitor_id::text FROM visitor_thumbmarks WHERE api_key_id = $1::uuid AND thumbmark = $2
			 UNION SELECT visitor_id::text FROM events WHERE api_key_id = $1::uuid AND thumbmark = $2
			 ORDER BY 1`, d.key, value)
	}
	return queryStrings(ctx, q,
		`SELECT u.id::text FROM (SELECT DISTINCT id FROM unnest($2::bpchar[]) AS g(id)) u
		 WHERE EXISTS (SELECT 1 FROM visitors v WHERE v.id = u.id AND v.api_key_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM events e WHERE e.visitor_id = u.id AND e.api_key_id = $1::uuid)
		 ORDER BY 1`, d.key, given)
}

// resolveFrame is resolvePage for frame visitors: through widget_visitors
// and widget_visitor_hashes, and through the reports that name a visitor.
func (d *deletion) resolveFrame(ctx context.Context, q querier, kind, value string, given []string) ([]string, error) {
	if kind == SelectorDeviceHash {
		return queryStrings(ctx, q,
			`SELECT visitor_id::text FROM widget_visitor_hashes WHERE api_key_id = $1::uuid AND device_hash = $2
			 UNION SELECT visitor_id::text FROM widget_reports
			   WHERE api_key_id = $1::uuid AND device_hash = $2 AND visitor_id IS NOT NULL
			 ORDER BY 1`, d.key, value)
	}
	return queryStrings(ctx, q,
		`SELECT u.id::text FROM (SELECT DISTINCT id FROM unnest($2::bpchar[]) AS g(id)) u
		 WHERE EXISTS (SELECT 1 FROM widget_visitors v WHERE v.id = u.id AND v.api_key_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM widget_reports r WHERE r.visitor_id = u.id AND r.api_key_id = $1::uuid)
		 ORDER BY 1`, d.key, given)
}

// linkedFrameVisitors returns the frame visitors named by the reports whose
// nonce an event of the page visitors ids carries.
func (d *deletion) linkedFrameVisitors(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryStrings(ctx, d.s.pool,
		`SELECT DISTINCT r.visitor_id::text FROM events e
		 JOIN widget_reports r ON r.api_key_id = e.api_key_id AND r.nonce = e.nonce
		 WHERE e.visitor_id = ANY($2::bpchar[]) AND e.api_key_id = $1::uuid AND e.nonce IS NOT NULL
		   AND r.visitor_id IS NOT NULL
		 ORDER BY 1`, d.key, ids)
}

// linkedPageVisitors returns the page visitors of the events that carry the
// nonce of a report the frame-side selection covers: the reports of the
// frame visitors ids and, for a device hash, every report with it.
func (d *deletion) linkedPageVisitors(ctx context.Context, ids []string) ([]string, error) {
	hash := ""
	if d.req.Kind == SelectorDeviceHash {
		hash = d.req.Value
	}
	return queryStrings(ctx, d.s.pool,
		`SELECT DISTINCT e.visitor_id::text FROM (
		   SELECT nonce FROM widget_reports WHERE api_key_id = $1::uuid AND visitor_id = ANY($2::bpchar[])
		   UNION
		   SELECT nonce FROM widget_reports WHERE api_key_id = $1::uuid AND $3 <> '' AND device_hash = $3
		 ) r JOIN events e ON e.api_key_id = $1::uuid AND e.nonce = r.nonce
		 ORDER BY 1`, d.key, ids, hash)
}

// linkNonces returns the nonces through which the primary selection ids is
// linked to the other namespace: those on the events of page visitors, or on
// the reports a frame-side selection covers.
func (d *deletion) linkNonces(ctx context.Context, pageSide bool, ids []string) ([]string, error) {
	if pageSide {
		return queryStrings(ctx, d.s.pool,
			`SELECT DISTINCT nonce FROM events
			 WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND nonce IS NOT NULL`, d.key, ids)
	}
	hash := ""
	if d.req.Kind == SelectorDeviceHash {
		hash = d.req.Value
	}
	return queryStrings(ctx, d.s.pool,
		`SELECT nonce FROM widget_reports WHERE api_key_id = $1::uuid AND visitor_id = ANY($2::bpchar[])
		 UNION
		 SELECT nonce FROM widget_reports WHERE api_key_id = $1::uuid AND $3 <> '' AND device_hash = $3`, d.key, ids, hash)
}

// side says which side of a deletion a procedure runs for. The zero value is
// the selector's own side. On the linked side the visitors are given by id,
// MaxVisitors has been applied already, and link holds the nonces that carry
// the link.
type side struct {
	linked bool
	link   []string
}

// logHashes returns the hashes a client log of the page visitors ids can
// carry as its thumbmark: the selector's thumbmark, every thumbmark on their
// thumbmark rows and events, and every non-empty client hash on their events.
func (d *deletion) logHashes(ctx context.Context, x string, ids []string) ([]string, error) {
	return queryStrings(ctx, d.s.pool,
		`SELECT thumbmark FROM visitor_thumbmarks WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
		 UNION SELECT thumbmark FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
		 UNION SELECT client_hash FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND client_hash <> ''
		 UNION SELECT $3 WHERE $3 <> ''`, d.key, ids, x)
}

// clientLogs deletes, or with count only counts, the client logs of the key
// and those stored without a key whose body carries one of the visitors'
// hashes. A log row has no visitor id, so this is a match by value, and the
// table has no index for it: it is scanned, which is why an empty table is
// checked for first.
func (d *deletion) clientLogs(ctx context.Context, x string, ids []string, count bool) (int64, error) {
	var any bool
	if err := d.s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM client_logs)`).Scan(&any); err != nil || !any {
		return 0, err
	}
	hashes, err := d.logHashes(ctx, x, ids)
	if err != nil || len(hashes) == 0 {
		return 0, err
	}
	const where = ` FROM client_logs WHERE (api_key_id = $1::uuid OR api_key_id IS NULL) AND body->>'thumbmark' = ANY($2::text[])`
	if count {
		var n int64
		err := d.s.pool.QueryRow(ctx, `SELECT count(*)`+where, d.key, hashes).Scan(&n)
		return n, err
	}
	var n int64
	err = d.s.retryDeadlock(ctx, func() error {
		tag, err := d.s.pool.Exec(ctx, `DELETE`+where, d.key, hashes)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

// batches runs a DELETE that removes at most deletionBatch rows, each run its
// own transaction, until a run removes nothing, and adds the rows to n. The
// statements lock their rows in id order, so two of them do not deadlock.
func (d *deletion) batches(ctx context.Context, n *int64, sql string, args ...any) error {
	args = append(args, deletionBatch)
	for {
		if err := d.budget(); err != nil {
			return err
		}
		var got int64
		err := d.s.retryDeadlock(ctx, func() error {
			tag, err := d.s.pool.Exec(ctx, sql, args...)
			got = tag.RowsAffected()
			return err
		})
		if err != nil {
			return err
		}
		*n += got
		if got == 0 {
			return nil
		}
	}
}

// page deletes the page visitors a selector names: steps 2 to 6 of the page
// side. x is the thumbmark for a thumbmark selector and empty for a by-id
// one, whose ids are given. On the selector's own side MaxVisitors is applied
// to a thumbmark's selection each time it is resolved.
func (d *deletion) page(ctx context.Context, kind, x string, given []string, sd side) error {
	byThumbmark := kind == SelectorThumbmark
	for {
		ids, err := d.resolvePage(ctx, d.s.pool, kind, x, given)
		if err != nil {
			return err
		}
		if !sd.linked {
			d.res.ids = ids
			if byThumbmark && len(ids) > d.max {
				return &TooManyVisitorsError{Matched: len(ids)}
			}
		}
		if len(ids) == 0 {
			return nil
		}

		// Step 2: client logs. They go first because the set of hashes is
		// read from rows that the next steps delete.
		n, err := d.clientLogs(ctx, x, ids, false)
		if err != nil {
			return err
		}
		d.counts.ClientLogs += n
		if err := d.step("client_logs"); err != nil {
			return err
		}

		err = d.pageRows(ctx, byThumbmark, x, ids, sd)
		if errors.Is(err, errRestartFirst) {
			if err := d.restart(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}

		// Step 6: events that carry the value, which is every event that is
		// left of the selected ids. The visitors are gone, so InsertEvent
		// stores no new one. On the linked side the final transaction has
		// left none.
		if sd.linked {
			return nil
		}
		if err := d.batches(ctx, &d.counts.Events,
			`DELETE FROM events WHERE id IN (
			   SELECT id FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
			   ORDER BY id LIMIT $3 FOR UPDATE)`, d.key, ids); err != nil {
			return err
		}
		return d.step("events_value")
	}
}

// pageRows runs steps 3 to 5 until the final transaction has committed for
// every chunk, or returns errRestartFirst when the selection grew.
func (d *deletion) pageRows(ctx context.Context, byThumbmark bool, x string, ids []string, sd side) error {
	for {
		// Step 3: events that do not carry the value. For a by-id selector
		// every event carries it. On the linked side the value is the link:
		// the events without one of its nonces go here.
		if sd.linked {
			if err := d.batches(ctx, &d.counts.Events,
				`DELETE FROM events WHERE id IN (
				   SELECT id FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
				     AND (nonce IS NULL OR nonce <> ALL($3::text[]))
				   ORDER BY id LIMIT $4 FOR UPDATE)`, d.key, ids, sd.link); err != nil {
				return err
			}
		} else if byThumbmark {
			if err := d.batches(ctx, &d.counts.Events,
				`DELETE FROM events WHERE id IN (
				   SELECT id FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND thumbmark <> $3
				   ORDER BY id LIMIT $4 FOR UPDATE)`, d.key, ids, x); err != nil {
				return err
			}
		}
		if err := d.step("events_other"); err != nil {
			return err
		}

		// Step 4: thumbmark rows that do not carry the value, under the pair
		// locks and with no visitor row locked.
		for {
			if err := d.budget(); err != nil {
				return err
			}
			rows, err := d.s.pool.Query(ctx, deletionThumbmarksSQL, d.key, ids, x, thumbmarkBatch)
			if err != nil {
				return err
			}
			var keys, visitors, thumbmarks []string
			for rows.Next() {
				var v, t string
				if err := rows.Scan(&v, &t); err != nil {
					rows.Close()
					return err
				}
				keys, visitors, thumbmarks = append(keys, d.key), append(visitors, v), append(thumbmarks, t)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(keys) == 0 {
				break
			}
			n, err := d.s.deleteThumbmarkRows(ctx, keys, visitors, thumbmarks, time.Time{})
			if err != nil {
				return err
			}
			d.counts.VisitorThumbmarks += n
		}
		if err := d.step("thumbmarks_other"); err != nil {
			return err
		}

		// Step 5: the final transaction, per chunk of ids in id order.
		err := d.pageFinal(ctx, byThumbmark, x, ids, sd)
		if errors.Is(err, errRestartRows) {
			if err := d.restart(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		return d.step("final")
	}
}

// pageFinal is step 5. Each chunk's transaction locks the chunk's visitor
// rows, after the selector's advisory lock for a thumbmark, and deletes them
// with the rows that carry the thumbmark. It returns errRestartFirst when a
// thumbmark's selection grew since step 1, and errRestartRows when a visit
// gave a locked visitor a thumbmark row since step 4; neither has written
// anything in the chunk it stopped at.
func (d *deletion) pageFinal(ctx context.Context, byThumbmark bool, x string, ids []string, sd side) error {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	for start := 0; start < len(ids); start += visitorChunk {
		if err := d.budget(); err != nil {
			return err
		}
		chunk := ids[start:min(start+visitorChunk, len(ids))]
		var visitors, thumbmarks, events int64
		var outcome error
		err := d.s.inTx(ctx, func(tx pgx.Tx) error {
			visitors, thumbmarks, events, outcome = 0, 0, 0, nil
			if byThumbmark {
				// Under this lock no visit with the thumbmark can commit, so
				// the set is now fixed.
				if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2))`, d.key, x); err != nil {
					return err
				}
				now, err := d.resolvePage(ctx, tx, SelectorThumbmark, x, nil)
				if err != nil {
					return err
				}
				for _, id := range now {
					if !selected[id] {
						outcome = errRestartFirst
						return errRollback
					}
				}
			}
			// From here no request can add a thumbmark row or an event for
			// these visitors.
			locked, err := queryStrings(ctx, tx, lockVisitorsSQL, d.key, chunk)
			if err != nil {
				return err
			}
			var stray bool
			if err := tx.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM visitor_thumbmarks
				   WHERE visitor_id = ANY($1::bpchar[]) AND ($2 = '' OR thumbmark <> $2))`, locked, x).Scan(&stray); err != nil {
				return err
			}
			if stray {
				outcome = errRestartRows
				return errRollback
			}
			if byThumbmark {
				tag, err := tx.Exec(ctx,
					`DELETE FROM visitor_thumbmarks WHERE visitor_id = ANY($1::bpchar[]) AND thumbmark = $2`, locked, x)
				if err != nil {
					return err
				}
				thumbmarks = tag.RowsAffected()
				if err := recountThumbmarks(ctx, tx, []string{d.key}, []string{x}); err != nil {
					return err
				}
			}
			tag, err := tx.Exec(ctx, `DELETE FROM visitors WHERE id = ANY($1::bpchar[])`, locked)
			if err != nil {
				return err
			}
			visitors = tag.RowsAffected()
			if sd.linked {
				// The events that carry the link, and any inserted since
				// step 3: after this transaction nothing of the chunk is left.
				tag, err := tx.Exec(ctx,
					`DELETE FROM events WHERE id IN (
					   SELECT id FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
					   ORDER BY id FOR UPDATE)`, d.key, chunk)
				if err != nil {
					return err
				}
				events = tag.RowsAffected()
			} else if byThumbmark {
				// Once more: an event inserted since step 3. This runs after
				// the visitor delete, so it sees every event that got in.
				tag, err := tx.Exec(ctx,
					`DELETE FROM events WHERE id IN (
					   SELECT id FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND thumbmark <> $3
					   ORDER BY id FOR UPDATE)`, d.key, chunk, x)
				if err != nil {
					return err
				}
				events = tag.RowsAffected()
			}
			_, err = tx.Exec(ctx,
				`UPDATE api_keys SET visitor_count = GREATEST(visitor_count - $2, 0) WHERE id = $1::uuid`, d.key, visitors)
			return err
		})
		if err != nil {
			return err
		}
		if outcome != nil {
			return outcome
		}
		d.counts.Visitors += visitors
		d.counts.VisitorThumbmarks += thumbmarks
		d.counts.Events += events
	}
	return nil
}

// frame deletes the frame visitors a selector names: steps 2 to 4 of the
// frame side, which has no counts to keep. h is the device hash for a
// device-hash selector and empty for a by-id one.
func (d *deletion) frame(ctx context.Context, kind, h string, given []string, sd side) error {
	byHash := kind == SelectorDeviceHash
	for {
		ids, err := d.resolveFrame(ctx, d.s.pool, kind, h, given)
		if err != nil {
			return err
		}
		if !sd.linked {
			d.res.ids = ids
			if byHash && len(ids) > d.max {
				return &TooManyVisitorsError{Matched: len(ids)}
			}
		}
		if len(ids) == 0 && !byHash {
			return nil
		}

		// Step 2: reports of the selected ids that do not carry the value. On
		// the linked side the value is the link.
		if sd.linked {
			if err := d.batches(ctx, &d.counts.WidgetReports,
				`DELETE FROM widget_reports WHERE id IN (
				   SELECT id FROM widget_reports
				   WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND nonce <> ALL($3::text[])
				   ORDER BY id LIMIT $4 FOR UPDATE)`, d.key, ids, sd.link); err != nil {
				return err
			}
		} else if byHash && len(ids) > 0 {
			if err := d.batches(ctx, &d.counts.WidgetReports,
				`DELETE FROM widget_reports WHERE id IN (
				   SELECT id FROM widget_reports
				   WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND device_hash IS DISTINCT FROM $3
				   ORDER BY id LIMIT $4 FOR UPDATE)`, d.key, ids, h); err != nil {
				return err
			}
		}
		if err := d.step("reports_other"); err != nil {
			return err
		}

		// Step 3: the final transaction.
		err = d.frameFinal(ctx, byHash, h, ids, sd)
		if errors.Is(err, errRestartFirst) {
			if err := d.restart(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := d.step("final"); err != nil {
			return err
		}

		// Step 4: reports that carry the value, until none is found. On the
		// linked side the final transaction has left none.
		if sd.linked {
			return nil
		}
		if byHash {
			err = d.batches(ctx, &d.counts.WidgetReports,
				`DELETE FROM widget_reports WHERE id IN (
				   SELECT id FROM widget_reports WHERE api_key_id = $1::uuid AND device_hash = $2
				   ORDER BY id LIMIT $3 FOR UPDATE)`, d.key, h)
		} else if len(ids) > 0 {
			err = d.batches(ctx, &d.counts.WidgetReports,
				`DELETE FROM widget_reports WHERE id IN (
				   SELECT id FROM widget_reports WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
				   ORDER BY id LIMIT $3 FOR UPDATE)`, d.key, ids)
		}
		if err != nil {
			return err
		}
		return d.step("reports_value")
	}
}

// frameFinal is step 3 of the frame side. ResolveWidgetVisitor stamps a
// report in the transaction that holds its visitor's row lock, so a chunk's
// transaction either waits for it and then deletes the stamped report, or
// comes first, after which the visitor is not found.
func (d *deletion) frameFinal(ctx context.Context, byHash bool, h string, ids []string, sd side) error {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	if byHash && len(ids) == 0 {
		// Only reports that name no visitor carried the hash at step 1, so
		// there is no chunk. The selection is still resolved again under the
		// lock: a report that earned a token since has a visitor now.
		var grew bool
		err := d.s.inTx(ctx, func(tx pgx.Tx) error {
			grew = false
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':w:' || $2))`, d.key, h); err != nil {
				return err
			}
			now, err := d.resolveFrame(ctx, tx, SelectorDeviceHash, h, nil)
			grew = len(now) > 0
			return err
		})
		if err != nil {
			return err
		}
		if grew {
			return errRestartFirst
		}
		return nil
	}
	for start := 0; start < len(ids); start += visitorChunk {
		if err := d.budget(); err != nil {
			return err
		}
		chunk := ids[start:min(start+visitorChunk, len(ids))]
		var visitors, hashes, reports int64
		var outcome error
		err := d.s.inTx(ctx, func(tx pgx.Tx) error {
			visitors, hashes, reports, outcome = 0, 0, 0, nil
			if byHash {
				// ResolveWidgetVisitor's lock for the device hash.
				if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':w:' || $2))`, d.key, h); err != nil {
					return err
				}
				now, err := d.resolveFrame(ctx, tx, SelectorDeviceHash, h, nil)
				if err != nil {
					return err
				}
				for _, id := range now {
					if !selected[id] {
						outcome = errRestartFirst
						return errRollback
					}
				}
			}
			locked, err := queryStrings(ctx, tx, lockWidgetVisitorsSQL, d.key, chunk)
			if err != nil {
				return err
			}
			// The hash rows go by cascade and are counted first.
			if err := tx.QueryRow(ctx,
				`SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($1::bpchar[])`, locked).Scan(&hashes); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM widget_visitors WHERE id = ANY($1::bpchar[])`, locked)
			if err != nil {
				return err
			}
			visitors = tag.RowsAffected()
			if sd.linked {
				// The reports that carry the link, and any stamped since step 2.
				tag, err := tx.Exec(ctx,
					`DELETE FROM widget_reports WHERE id IN (
					   SELECT id FROM widget_reports WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid
					   ORDER BY id FOR UPDATE)`, d.key, chunk)
				if err != nil {
					return err
				}
				reports = tag.RowsAffected()
			} else if byHash {
				tag, err := tx.Exec(ctx,
					`DELETE FROM widget_reports WHERE id IN (
					   SELECT id FROM widget_reports
					   WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid AND device_hash IS DISTINCT FROM $3
					   ORDER BY id FOR UPDATE)`, d.key, chunk, h)
				if err != nil {
					return err
				}
				reports = tag.RowsAffected()
			}
			return nil
		})
		if err != nil {
			return err
		}
		if outcome != nil {
			return outcome
		}
		d.counts.WidgetVisitors += visitors
		d.counts.WidgetVisitorHashes += hashes
		d.counts.WidgetReports += reports
	}
	return nil
}

// count fills the counts of a dry run: the rows a run would delete for the
// primary selection ids and, when the link is followed, for linked.
func (d *deletion) count(ctx context.Context, pageSide bool, ids, linked []string) error {
	pageIDs, frameIDs := ids, linked
	x, h := "", ""
	if !pageSide {
		pageIDs, frameIDs = linked, ids
	}
	switch d.req.Kind {
	case SelectorThumbmark:
		x = d.req.Value
	case SelectorDeviceHash:
		h = d.req.Value
	}
	c := &d.counts
	if len(pageIDs) > 0 {
		if err := d.s.pool.QueryRow(ctx,
			`SELECT (SELECT count(*) FROM visitors WHERE id = ANY($2::bpchar[]) AND api_key_id = $1::uuid),
			        (SELECT count(*) FROM visitor_thumbmarks WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid),
			        (SELECT count(*) FROM events WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid)`,
			d.key, pageIDs).Scan(&c.Visitors, &c.VisitorThumbmarks, &c.Events); err != nil {
			return err
		}
		n, err := d.clientLogs(ctx, x, pageIDs, true)
		if err != nil {
			return err
		}
		c.ClientLogs = n
	}
	if len(frameIDs) > 0 || h != "" {
		return d.s.pool.QueryRow(ctx,
			`SELECT (SELECT count(*) FROM widget_visitors WHERE id = ANY($2::bpchar[]) AND api_key_id = $1::uuid),
			        (SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($2::bpchar[]) AND api_key_id = $1::uuid),
			        (SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid
			           AND (visitor_id = ANY($2::bpchar[]) OR ($3 <> '' AND device_hash = $3)))`,
			d.key, frameIDs, h).Scan(&c.WidgetVisitors, &c.WidgetVisitorHashes, &c.WidgetReports)
	}
	return nil
}

// insertDeletionLog writes the audit row of a completed deletion and returns
// its id. The row holds no selector value, no hash of one and no visitor id.
func (s *Store) insertDeletionLog(ctx context.Context, keyID, kind, actor, requestID string, followNonce bool, counts DeletionCounts) (string, error) {
	body, err := json.Marshal(counts)
	if err != nil {
		return "", err
	}
	id := ulid.Make().String()
	_, err = s.pool.Exec(ctx,
		`INSERT INTO deletion_log (id, api_key_id, kind, actor, follow_nonce, counts, request_id, created_at)
		 VALUES ($1, $2::uuid, $3, $4, $5, $6, NULLIF($7, ''), $8)`,
		id, keyID, kind, actor, followNonce, body, requestID, time.Now().UTC())
	if err != nil {
		return "", err
	}
	return id, nil
}

// PurgeOptions tunes PurgeKey.
type PurgeOptions struct {
	// DeleteKey also deletes the api_keys row at the end. It is refused with
	// ErrKeyNotRevoked, before anything is deleted, unless the key was
	// revoked at least two minutes ago.
	DeleteKey bool
	// DryRun counts what would be deleted and deletes nothing.
	DryRun bool
	// Actor and RequestID go into the audit row, as for DeleteRequest.
	Actor, RequestID string

	hook func(step string) error
}

// PurgeKey deletes all visitor-linked data of one key and keeps the api_keys
// row unless DeleteKey is set: events, widget reports, the client logs stored
// with the key, frame visitors with their hashes, thumbmark rows with their
// counts, and page visitors. It works in batches, each its own transaction,
// and can be run again after an interruption.
//
// The key may be live: a row created while the purge runs is deleted if a
// later batch sees it and stays otherwise, and the counts stay right either
// way. It returns ErrNotFound for a key id that names no key.
func (s *Store) PurgeKey(ctx context.Context, keyID string, opts PurgeOptions) (DeletionResult, error) {
	var res DeletionResult
	if opts.Actor != ActorCLI && opts.Actor != ActorAdmin {
		return res, fmt.Errorf("store: deletion actor %q is not %s or %s", opts.Actor, ActorCLI, ActorAdmin)
	}
	key, err := s.canonicalKeyID(ctx, s.pool, keyID)
	if err != nil {
		return res, err
	}
	res.Matched = true
	if opts.DeleteKey {
		var ok bool
		if err := s.pool.QueryRow(ctx,
			`SELECT revoked_at IS NOT NULL AND revoked_at <= now() - $2::interval FROM api_keys WHERE id = $1::uuid`,
			key, keyDeleteGrace).Scan(&ok); err != nil {
			return res, err
		}
		if !ok {
			return res, ErrKeyNotRevoked
		}
	}
	c := &res.Deleted
	if opts.DryRun {
		res.DryRun, res.Complete = true, true
		err := s.pool.QueryRow(ctx,
			`SELECT (SELECT count(*) FROM visitors WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM visitor_thumbmarks WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM events WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM widget_visitors WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM widget_visitor_hashes WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM widget_reports WHERE api_key_id = $1::uuid),
			        (SELECT count(*) FROM client_logs WHERE api_key_id = $1::uuid)`, key).
			Scan(&c.Visitors, &c.VisitorThumbmarks, &c.Events, &c.WidgetVisitors, &c.WidgetVisitorHashes, &c.WidgetReports, &c.ClientLogs)
		return res, err
	}
	d := &deletion{s: s, key: key, req: DeleteRequest{hook: opts.hook}, res: &res}

	// Step 1: events, widget reports and the client logs stored with the
	// key. Logs stored without a key cannot be attributed and stay.
	if err := d.batches(ctx, &c.Events,
		`DELETE FROM events WHERE id IN (
		   SELECT id FROM events WHERE api_key_id = $1::uuid ORDER BY id LIMIT $2 FOR UPDATE)`, key); err != nil {
		return res, err
	}
	if err := d.batches(ctx, &c.WidgetReports,
		`DELETE FROM widget_reports WHERE id IN (
		   SELECT id FROM widget_reports WHERE api_key_id = $1::uuid ORDER BY id LIMIT $2 FOR UPDATE)`, key); err != nil {
		return res, err
	}
	if err := d.batches(ctx, &c.ClientLogs,
		`DELETE FROM client_logs WHERE id IN (
		   SELECT id FROM client_logs WHERE api_key_id = $1::uuid ORDER BY id LIMIT $2 FOR UPDATE)`, key); err != nil {
		return res, err
	}
	if err := d.step("events"); err != nil {
		return res, err
	}

	// Step 2: frame visitors; their hashes go by cascade and are counted
	// first, under the visitors' row locks.
	for {
		var visitors, hashes int64
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			visitors, hashes = 0, 0
			ids, err := queryStrings(ctx, tx, purgeWidgetVisitorsSQL, key, deletionBatch)
			if err != nil || len(ids) == 0 {
				return err
			}
			if err := tx.QueryRow(ctx,
				`SELECT count(*) FROM widget_visitor_hashes WHERE visitor_id = ANY($1::bpchar[])`, ids).Scan(&hashes); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM widget_visitors WHERE id = ANY($1::bpchar[])`, ids)
			visitors = tag.RowsAffected()
			return err
		})
		if err != nil {
			return res, err
		}
		c.WidgetVisitors += visitors
		c.WidgetVisitorHashes += hashes
		if visitors == 0 {
			break
		}
	}
	if err := d.step("frame_visitors"); err != nil {
		return res, err
	}

	// Step 3: thumbmark rows, in the order of visitor_thumbmarks_lookup_idx.
	// A batch holds at most thumbmarkBatch pairs and purgeThumbmarkRows rows,
	// so a pair shared by many visitors goes in several batches under its one
	// lock. This empties the key's thumbmark_counts.
	for {
		rows, err := s.pool.Query(ctx,
			`SELECT visitor_id::text, thumbmark FROM visitor_thumbmarks WHERE api_key_id = $1::uuid
			 ORDER BY thumbmark, last_seen DESC LIMIT $2`, key, purgeThumbmarkRows)
		if err != nil {
			return res, err
		}
		var keys, visitors, thumbmarks []string
		pairs := map[string]bool{}
		for rows.Next() {
			var v, t string
			if err := rows.Scan(&v, &t); err != nil {
				rows.Close()
				return res, err
			}
			if !pairs[t] && len(pairs) == thumbmarkBatch {
				break
			}
			pairs[t] = true
			keys, visitors, thumbmarks = append(keys, key), append(visitors, v), append(thumbmarks, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
		if len(keys) == 0 {
			break
		}
		n, err := s.deleteThumbmarkRows(ctx, keys, visitors, thumbmarks, time.Time{})
		if err != nil {
			return res, err
		}
		c.VisitorThumbmarks += n
	}
	if err := d.step("thumbmarks"); err != nil {
		return res, err
	}

	// Step 4: page visitors that have no thumbmark row, waiting for a locked
	// row instead of skipping it.
	cursor := ""
	for {
		var ids []string
		var deleted int64
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			var err error
			ids, err = queryStrings(ctx, tx, purgeVisitorsSQL, key, cursor, visitorChunk)
			if err != nil || len(ids) == 0 {
				return err
			}
			deleted, err = deleteBareVisitors(ctx, tx, ids)
			return err
		})
		if err != nil {
			return res, err
		}
		c.Visitors += deleted
		if len(ids) < visitorChunk {
			break
		}
		cursor = ids[len(ids)-1]
	}
	if err := d.step("visitors"); err != nil {
		return res, err
	}

	if opts.DeleteKey {
		// The condition is checked again: the key could have been replaced
		// by nothing else, but the check costs nothing. What a request
		// slipped in since goes by the cascades from api_keys.
		tag, err := s.pool.Exec(ctx,
			`DELETE FROM api_keys WHERE id = $1::uuid AND revoked_at IS NOT NULL AND revoked_at <= now() - $2::interval`,
			key, keyDeleteGrace)
		if err != nil {
			return res, err
		}
		if tag.RowsAffected() == 0 {
			return res, ErrKeyNotRevoked
		}
	}

	// Step 5: the audit row.
	id, err := s.insertDeletionLog(ctx, key, KindKeyPurge, opts.Actor, opts.RequestID, false, *c)
	if err != nil {
		return res, err
	}
	res.DeletionID, res.Complete = id, true
	return res, nil
}
