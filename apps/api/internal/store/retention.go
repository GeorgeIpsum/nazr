package store

import (
	"context"
	"time"
)

// Prune deletes events and widget reports older than eventsBefore, client logs
// older than logsBefore and frame visitors (with their device hashes) last seen
// before widgetVisitorsBefore, in batches. A zero cutoff skips its tables. It
// returns the total rows deleted, not counting the cascaded hash rows.
func (s *Store) Prune(ctx context.Context, eventsBefore, logsBefore, widgetVisitorsBefore time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 10000
	}
	var total int64
	for _, q := range []struct {
		sql    string
		before time.Time
	}{
		{`DELETE FROM events WHERE id IN (SELECT id FROM events WHERE created_at < $1 LIMIT $2)`, eventsBefore},
		{`DELETE FROM widget_reports WHERE id IN (SELECT id FROM widget_reports WHERE created_at < $1 LIMIT $2)`, eventsBefore},
		{`DELETE FROM client_logs WHERE id IN (SELECT id FROM client_logs WHERE created_at < $1 LIMIT $2)`, logsBefore},
		// The outer last_seen test spares a visitor that a concurrent
		// ResolveWidgetVisitor refreshed after the subquery chose it.
		{`DELETE FROM widget_visitors WHERE last_seen < $1 AND id IN (SELECT id FROM widget_visitors WHERE last_seen < $1 LIMIT $2)`, widgetVisitorsBefore},
	} {
		if q.before.IsZero() {
			continue
		}
		for {
			tag, err := s.pool.Exec(ctx, q.sql, q.before, batch)
			if err != nil {
				return total, err
			}
			n := tag.RowsAffected()
			total += n
			if n < int64(batch) {
				break
			}
		}
	}
	return total, nil
}
