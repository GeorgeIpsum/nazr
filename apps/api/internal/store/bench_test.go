package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"
	"time"
)

// benchVisitors seeds a key with n visitors (NAZR_BENCH_VISITORS, default
// 20000) whose ids are benchVisitorID(0..n-1), and returns the key id and n.
// The spec's measurement wants a visitors table of at least one million rows:
// NAZR_BENCH_VISITORS=1000000.
func benchVisitors(b *testing.B, s *Store) (string, int) {
	b.Helper()
	n := 20000
	if v := os.Getenv("NAZR_BENCH_VISITORS"); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			b.Fatalf("NAZR_BENCH_VISITORS=%q", v)
		}
	}
	ctx := context.Background()
	k, err := s.CreateKey(ctx, NewKey{Hash: "bench", Prefix: "bbbbbbbb"})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO visitors (id, api_key_id, first_seen, last_seen)
		 SELECT 'V' || lpad(i::text, 25, '0'), $1::uuid, now(), now() FROM generate_series(0, $2::int - 1) i`, k.ID, n); err != nil {
		b.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE api_keys SET visitor_count = $2 WHERE id = $1::uuid`, k.ID, n); err != nil {
		b.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `VACUUM ANALYZE visitors`); err != nil {
		b.Fatal(err)
	}
	return k.ID, n
}

func benchVisitorID(i int) string { return fmt.Sprintf("V%025d", i) }

// BenchmarkRecordVisit measures the visit transaction alone.
func BenchmarkRecordVisit(b *testing.B) {
	s := newStore(b)
	keyID, n := benchVisitors(b, s)
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			v, tm := rand.IntN(n), rand.IntN(2000)
			if _, _, err := s.RecordVisit(ctx, keyID, benchVisitorID(v), "tm"+strconv.Itoa(tm), time.Now()); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// BenchmarkVisitAndEvent measures what one /thumbmark request writes: the
// visit transaction and then the event insert.
func BenchmarkVisitAndEvent(b *testing.B) {
	s := newStore(b)
	keyID, n := benchVisitors(b, s)
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			v, tm := benchVisitorID(rand.IntN(n)), "tm"+strconv.Itoa(rand.IntN(2000))
			now := time.Now()
			if _, _, err := s.RecordVisit(ctx, keyID, v, tm, now); err != nil {
				b.Error(err)
				return
			}
			if err := s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: keyID, VisitorID: v, Thumbmark: tm,
				IPHash: "iph", JA4: "t13d1516h2_8daaf6152771_02713d6af862", UserAgent: "Mozilla/5.0 bench", Path: "/", CreatedAt: now}); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// BenchmarkInsertEvent measures the event insert alone.
func BenchmarkInsertEvent(b *testing.B) {
	s := newStore(b)
	keyID, n := benchVisitors(b, s)
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := s.InsertEvent(ctx, Event{ID: newID(), APIKeyID: keyID, VisitorID: benchVisitorID(rand.IntN(n)), Thumbmark: "tm",
				IPHash: "iph", JA4: "t13d1516h2_8daaf6152771_02713d6af862", UserAgent: "Mozilla/5.0 bench", Path: "/", CreatedAt: time.Now()}); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// BenchmarkInsertEventForms compares, on one database in one run, the event
// insert as it was before the deletion design (unconditional) with the one
// InsertEvent runs now (only while the visitor exists, under FOR KEY SHARE).
// It is the measurement of what the request-path change costs.
func BenchmarkInsertEventForms(b *testing.B) {
	s := newStore(b)
	keyID, n := benchVisitors(b, s)
	ctx := context.Background()
	const cols = `INSERT INTO events (id, api_key_id, visitor_id, thumbmark, client_hash, ip_hash, ja4, user_agent, path, created_at) `
	forms := []struct{ name, sql string }{
		{"unconditional", cols + `VALUES ($1, $2::uuid, $3, $4, '', $5, $6, $7, '/', $8)`},
		{"conditional", cols + `SELECT $1, $2::uuid, $3, $4, '', $5, $6, $7, '/', $8::timestamptz
			FROM visitors WHERE id = $3 AND api_key_id = $2::uuid FOR KEY SHARE`},
	}
	// In one transaction, so that no commit is in the number: the cost of
	// the statement itself and its round trip.
	for _, f := range forms {
		b.Run(f.name+"/no-commit", func(b *testing.B) {
			tx, err := s.pool.Begin(ctx)
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			b.ResetTimer()
			for range b.N {
				if _, err := tx.Exec(ctx, f.sql, newID(), keyID, benchVisitorID(rand.IntN(n)), "tm", "iph",
					"t13d1516h2_8daaf6152771_02713d6af862", "Mozilla/5.0 bench", time.Now()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	for _, f := range forms {
		b.Run(f.name, func(b *testing.B) {
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, err := s.pool.Exec(ctx, f.sql, newID(), keyID, benchVisitorID(rand.IntN(n)), "tm", "iph",
						"t13d1516h2_8daaf6152771_02713d6af862", "Mozilla/5.0 bench", time.Now()); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}
