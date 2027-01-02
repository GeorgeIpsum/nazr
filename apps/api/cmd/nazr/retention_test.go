package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"nazr/api/internal/config"
	"nazr/api/internal/server"
	"nazr/api/internal/store"
)

// metric reads one series of the nazr registry.
func metric(t *testing.T, series string) float64 {
	t.Helper()
	w := httptest.NewRecorder()
	server.NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for line := range strings.Lines(w.Body.String()) {
		if rest, ok := strings.CutPrefix(line, series+" "); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
			if err != nil {
				t.Fatalf("%s: %v", series, err)
			}
			return v
		}
	}
	t.Fatalf("series %s is not exported", series)
	return 0
}

// seedRetention stores, under a new key, one visitor last seen `age` ago with
// one thumbmark row and one event of the same age, and returns the key id.
func seedRetention(t *testing.T, st *store.Store, hash string, age time.Duration) string {
	t.Helper()
	ctx := context.Background()
	k, err := st.CreateKey(ctx, store.NewKey{Hash: hash, Prefix: "pppppppp"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	id := ulid.Make().String()
	if _, err := st.CreateVisitor(ctx, k.ID, id, at); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RecordVisit(ctx, k.ID, id, "0123456789abcdef0123456789abcdef", at); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvent(ctx, store.Event{ID: ulid.Make().String(), APIKeyID: k.ID, VisitorID: id,
		Thumbmark: "0123456789abcdef0123456789abcdef", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	return k.ID
}

func TestRetentionJob(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, newTestDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old := seedRetention(t, st, "old", 1000*time.Hour)
	fresh := seedRetention(t, st, "fresh", time.Hour)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// The default configuration prunes events after 2160h and no page visitor.
	job := &retentionJob{st: st, cfg: config.Config{EventRetention: 2160 * time.Hour, VisitorMatchWindow: 720 * time.Hour}, logger: logger}
	deleted, result, err := job.run(ctx, time.Now(), visitorSweepBudget)
	if err != nil || result != server.RetentionOK || deleted != (store.RetentionCounts{}) {
		t.Fatalf("default configuration: %+v %s %v, want nothing deleted", deleted, result, err)
	}

	// While another replica holds the lock the run is skipped and counted,
	// and deletes nothing.
	job.cfg = config.Config{EventRetention: 900 * time.Hour, VisitorRetention: 720 * time.Hour, VisitorMatchWindow: 720 * time.Hour}
	release, ok, err := st.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	skipped, okRuns := metric(t, `nazr_retention_runs_total{result="skipped"}`), metric(t, `nazr_retention_runs_total{result="ok"}`)
	deleted, result, err = job.run(ctx, time.Now(), visitorSweepBudget)
	if err != nil || result != server.RetentionSkipped || deleted != (store.RetentionCounts{}) {
		t.Fatalf("while the lock is held: %+v %s %v, want a skipped run", deleted, result, err)
	}
	if got := metric(t, `nazr_retention_runs_total{result="skipped"}`); got != skipped+1 {
		t.Errorf("skipped runs: %v, want %v", got, skipped+1)
	}
	release()

	visitors, events := metric(t, `nazr_retention_deleted_rows_total{table="visitors"}`), metric(t, `nazr_retention_deleted_rows_total{table="events"}`)
	start := time.Now()
	deleted, result, err = job.run(ctx, time.Now(), visitorSweepBudget)
	want := store.RetentionCounts{Events: 1, Visitors: 1, VisitorThumbmarks: 1}
	if err != nil || result != server.RetentionOK || deleted != want {
		t.Fatalf("run: %+v %s %v, want %+v", deleted, result, err, want)
	}
	if got := metric(t, `nazr_retention_runs_total{result="ok"}`); got != okRuns+1 {
		t.Errorf("ok runs: %v, want %v", got, okRuns+1)
	}
	if metric(t, `nazr_retention_deleted_rows_total{table="visitors"}`) != visitors+1 || metric(t, `nazr_retention_deleted_rows_total{table="events"}`) != events+1 {
		t.Error("the deleted rows are not in the metrics")
	}
	if got := metric(t, "nazr_retention_last_success_timestamp_seconds"); got < float64(start.Unix()) {
		t.Errorf("success timestamp %v is before the run", got)
	}
	// The visitor of the other key, seen an hour ago, stays.
	for keyID, want := range map[string]bool{old: false, fresh: true} {
		res, err := st.PurgeKey(ctx, keyID, store.PurgeOptions{Actor: store.ActorCLI, DryRun: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Deleted.Visitors == 1 && res.Deleted.VisitorThumbmarks == 1 && res.Deleted.Events == 1; got != want {
			t.Errorf("key %s after the run: %+v, want kept %v", keyID, res.Deleted, want)
		}
	}
	// The lock is released after a run, and the run leaves the pool alone.
	release, ok, err = st.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("the lock was not released: %v %v", ok, err)
	}
	release()

	// A store failure is an error result, and the lock is released.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, result, err := job.run(cctx, time.Now(), visitorSweepBudget); err == nil || result != server.RetentionError {
		t.Fatalf("with a cancelled context: %s %v, want an error", result, err)
	}
	release, ok, err = st.TryRetentionLock(ctx)
	if err != nil || !ok {
		t.Fatalf("the lock was not released after a failed run: %v %v", ok, err)
	}
	release()
}

// The loop runs once at start, logs what it pruned per table, and warns when
// visitor retention is on while event retention is off.
func TestRetentionLoopLogs(t *testing.T) {
	st, err := store.Open(context.Background(), newTestDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seedRetention(t, st, "old", 1000*time.Hour)
	run := func(cfg config.Config) string {
		logs := &lockedBuffer{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			retention(ctx, st, cfg, slog.New(slog.NewJSONHandler(logs, nil)))
			close(done)
		}()
		// The loop runs once at start; its log line ends the wait.
		deadline := time.Now().Add(20 * time.Second)
		for !strings.Contains(logs.String(), "retention pruned rows") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		<-done
		return logs.String()
	}
	out := run(config.Config{VisitorRetention: 720 * time.Hour, VisitorMatchWindow: 720 * time.Hour})
	if !strings.Contains(out, "NAZR_VISITOR_RETENTION is set and NAZR_EVENT_RETENTION is not") {
		t.Errorf("no warning for visitor retention without event retention:\n%s", out)
	}
	if !strings.Contains(out, `"msg":"retention pruned rows"`) || !strings.Contains(out, `"visitors":1`) || !strings.Contains(out, `"visitor_thumbmarks":1`) || !strings.Contains(out, `"events":0`) {
		t.Errorf("the run did not log its counts per table:\n%s", out)
	}
	out = run(config.Config{EventRetention: time.Hour, VisitorRetention: 720 * time.Hour, VisitorMatchWindow: 720 * time.Hour})
	if strings.Contains(out, "NAZR_VISITOR_RETENTION is set") {
		t.Errorf("a warning with both retentions set:\n%s", out)
	}
	if !strings.Contains(out, `"events":1`) {
		t.Errorf("the event was not pruned:\n%s", out)
	}
}

// lockedBuffer is a bytes.Buffer that a logger writes while a test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
