package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// WidgetVisitorInput is one token-earning widget report to resolve to a frame
// visitor. TicketVisitorID is the visitor named by a verified continuity
// ticket, or empty. NewID is used when no visitor matches. Since is the start
// of the match window for DeviceHash.
type WidgetVisitorInput struct {
	KeyID, ReportID, DeviceHash, TicketVisitorID, NewID string
	Since, Now                                          time.Time
}

// WidgetVisitor is a resolved frame visitor. Source says how it was found:
// "ticket", "fp" (same device hash) or "new".
type WidgetVisitor struct{ ID, Source string }

// ResolveWidgetVisitor finds or creates the frame visitor of a report, records
// the device hash and the token under it, drops the visitor's device hashes
// older than Since, and writes the result to the report, all in one
// transaction. The visitor is the ticket's when it exists under the
// key, else the one that most recently showed the device hash at or after
// Since, else a new one. An empty device hash, an unknown report or a report
// under another key returns ErrNotFound and writes nothing. Page visitors
// (the visitors table) are never read or written.
func (s *Store) ResolveWidgetVisitor(ctx context.Context, in WidgetVisitorInput) (WidgetVisitor, error) {
	if in.DeviceHash == "" || !ValidUUID(in.KeyID) {
		return WidgetVisitor{}, ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WidgetVisitor{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize per (key, device hash), so concurrent first reports of one
	// device create one visitor; taken before the visitor row lock so lock
	// ordering is consistent.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':w:' || $2))`, in.KeyID, in.DeviceHash); err != nil {
		return WidgetVisitor{}, err
	}
	v, err := chooseWidgetVisitor(ctx, tx, in)
	if err != nil {
		return WidgetVisitor{}, err
	}
	// Drop the visitor's device hashes older than the match window. Such a
	// hash cannot match any more (chooseWidgetVisitor requires last_seen >=
	// Since), so a visitor that keeps returning through its ticket holds only
	// the hashes of the last window. The current hash is upserted next, so a
	// visitor always keeps at least one. The visitor row is locked, as it is
	// for every writer of its hash rows.
	if _, err := tx.Exec(ctx,
		`DELETE FROM widget_visitor_hashes WHERE visitor_id = $1 AND last_seen < $2`, v.ID, in.Since); err != nil {
		return WidgetVisitor{}, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO widget_visitor_hashes (api_key_id, visitor_id, device_hash, first_seen, last_seen)
		 VALUES ($1::uuid, $2, $3, $4, $4)
		 ON CONFLICT (visitor_id, device_hash) DO UPDATE SET last_seen = $4`,
		in.KeyID, v.ID, in.DeviceHash, in.Now); err != nil {
		return WidgetVisitor{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE widget_visitors SET last_seen = $2, token_count = token_count + 1 WHERE id = $1`,
		v.ID, in.Now); err != nil {
		return WidgetVisitor{}, err
	}
	tag, err := tx.Exec(ctx,
		`UPDATE widget_reports SET visitor_id = $3, visitor_source = $4 WHERE id = $1 AND api_key_id = $2::uuid`,
		in.ReportID, in.KeyID, v.ID, v.Source)
	if err != nil {
		return WidgetVisitor{}, err
	}
	if tag.RowsAffected() == 0 {
		return WidgetVisitor{}, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return WidgetVisitor{}, err
	}
	return v, nil
}

// chooseWidgetVisitor picks the visitor by ticket, then by device hash, and
// inserts a new one when neither matches. The chosen row is locked, so a
// concurrent Prune cannot delete it before the transaction commits.
func chooseWidgetVisitor(ctx context.Context, tx pgx.Tx, in WidgetVisitorInput) (WidgetVisitor, error) {
	var id string
	if in.TicketVisitorID != "" {
		err := tx.QueryRow(ctx,
			`SELECT id FROM widget_visitors WHERE id = $1 AND api_key_id = $2::uuid FOR UPDATE`,
			in.TicketVisitorID, in.KeyID).Scan(&id)
		if err == nil {
			return WidgetVisitor{ID: id, Source: "ticket"}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return WidgetVisitor{}, err
		}
	}
	err := tx.QueryRow(ctx,
		`SELECT v.id FROM widget_visitor_hashes h JOIN widget_visitors v ON v.id = h.visitor_id
		 WHERE h.api_key_id = $1::uuid AND h.device_hash = $2 AND h.last_seen >= $3
		 ORDER BY h.last_seen DESC LIMIT 1 FOR UPDATE OF v`,
		in.KeyID, in.DeviceHash, in.Since).Scan(&id)
	if err == nil {
		return WidgetVisitor{ID: id, Source: "fp"}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return WidgetVisitor{}, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO widget_visitors (id, api_key_id, first_seen, last_seen) VALUES ($1, $2::uuid, $3, $3)`,
		in.NewID, in.KeyID, in.Now); err != nil {
		return WidgetVisitor{}, err
	}
	return WidgetVisitor{ID: in.NewID, Source: "new"}, nil
}
