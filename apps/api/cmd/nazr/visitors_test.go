package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"nazr/api/internal/store"
)

const (
	cliThumbA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cliThumbB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// cliDB is a migrated database that the commands under test read through
// NAZR_DATABASE_URL, with a store and a plain connection for the test.
type cliDB struct {
	t    *testing.T
	st   *store.Store
	conn *pgx.Conn
}

func newCLIDB(t *testing.T) *cliDB {
	t.Helper()
	cleanEnv(t)
	u := newTestDB(t)
	t.Setenv("NAZR_DATABASE_URL", u)
	conn, err := pgx.Connect(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return &cliDB{t: t, st: openTestStore(t), conn: conn}
}

func (d *cliDB) key(label string) string {
	d.t.Helper()
	k, err := d.st.CreateKey(context.Background(), store.NewKey{Hash: "hash-" + label, Prefix: "pppppppp", Label: label})
	if err != nil {
		d.t.Fatal(err)
	}
	return k.ID
}

// visitor stores a page visitor last seen `age` ago with one thumbmark row
// and one event, and returns its id.
func (d *cliDB) visitor(keyID, thumbmark string, age time.Duration) string {
	d.t.Helper()
	ctx := context.Background()
	at := time.Now().Add(-age)
	id := ulid.Make().String()
	if _, err := d.st.CreateVisitor(ctx, keyID, id, at); err != nil {
		d.t.Fatal(err)
	}
	if _, _, err := d.st.RecordVisit(ctx, keyID, id, thumbmark, at); err != nil {
		d.t.Fatal(err)
	}
	if err := d.st.InsertEvent(ctx, store.Event{ID: ulid.Make().String(), APIKeyID: keyID, VisitorID: id,
		Thumbmark: thumbmark, CreatedAt: at}); err != nil {
		d.t.Fatal(err)
	}
	return id
}

func (d *cliDB) count(sql string, args ...any) int {
	d.t.Helper()
	var n int
	if err := d.conn.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

// rows is the number of visitors, thumbmark rows and events of a key.
func (d *cliDB) rows(keyID string) [3]int {
	d.t.Helper()
	return [3]int{
		d.count(`SELECT count(*) FROM visitors WHERE api_key_id = $1`, keyID),
		d.count(`SELECT count(*) FROM visitor_thumbmarks WHERE api_key_id = $1`, keyID),
		d.count(`SELECT count(*) FROM events WHERE api_key_id = $1`, keyID),
	}
}

// cli runs one command and returns its exit status and output.
func cli(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestDeletionCommandsUsage(t *testing.T) {
	cleanEnv(t)
	// An unreachable database: a usage error must be found before it is opened.
	t.Setenv("NAZR_DATABASE_URL", "postgres://nazr:nazr@127.0.0.1:1/nazr?sslmode=disable&connect_timeout=2")
	key := "7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11"
	id := ulid.Make().String()
	for _, args := range [][]string{
		{"visitors"},
		{"visitors", "list"},
		{"visitors", "delete"},
		{"visitors", "delete", "--key", key}, // no selector
		{"visitors", "delete", "--key", key, "--visitor", id, "--thumbmark", cliThumbA}, // two selectors
		{"visitors", "delete", "--visitor", id},                                         // no key
		{"visitors", "delete", "--key", "nope", "--visitor", id},
		{"visitors", "delete", "--key", key, "--visitor", strings.ToLower(id)},
		{"visitors", "delete", "--key", key, "--visitor", cliThumbA},
		{"visitors", "delete", "--key", key, "--thumbmark", id},
		{"visitors", "delete", "--key", key, "--device-hash", strings.ToUpper(cliThumbA)},
		{"visitors", "delete", "--key", key, "--frame-visitor", "short"},
		{"visitors", "delete", "--key", key, "--visitor", id, "--max-visitors", "0"},
		{"visitors", "delete", "--key", key, "--visitor", id, "--nope"},
		{"visitors", "delete", "--key", key, "--visitor", id, "extra"},
		{"keys", "purge"},
		{"keys", "purge", key, "other"},
		{"keys", "purge", key, "--nope"},
		{"retention"},
		{"retention", "prune"},
		{"retention", "run", "--nope"},
		{"retention", "run", "extra"},
	} {
		code, out, errs := cli(args...)
		if code != 2 || out != "" || !strings.Contains(errs, "usage: nazr") {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errs)
		}
		// A malformed value is an identifier all the same and is not echoed.
		for _, v := range []string{id, strings.ToLower(id), cliThumbA, strings.ToUpper(cliThumbA)} {
			if strings.Contains(errs, v) {
				t.Errorf("%v: stderr echoes the selector value: %q", args, errs)
			}
		}
	}
	for _, cmd := range []string{"keys purge <key-id>", "visitors delete --key <key-id>", "retention run [--dry-run]"} {
		if !strings.Contains(usage, "\n  "+cmd) {
			t.Errorf("usage does not list %q", cmd)
		}
	}
}

func TestDeletionCommandsNeedTheSchema(t *testing.T) {
	d := newCLIDB(t)
	key := d.key("old-schema")
	id := d.visitor(key, cliThumbA, 1000*time.Hour)
	t.Setenv("NAZR_VISITOR_RETENTION", "720h")
	before := d.rows(key)
	// The schema as an operator who has not run `nazr migrate` has it: first
	// with the audit table and without the indexes of 00009, which a deletion
	// by frame visitor or device hash reads by, then without both.
	for _, at := range []int{8, 7} {
		if _, err := d.conn.Exec(context.Background(), `DELETE FROM goose_db_version WHERE version_id > $1`, at); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"visitors", "delete", "--key", key, "--visitor", id},
			{"visitors", "delete", "--key", key, "--visitor", id, "--dry-run"},
			{"keys", "purge", key},
			{"retention", "run"},
			{"retention", "run", "--dry-run"},
		} {
			code, out, errs := cli(args...)
			if code != 1 || out != "" || !strings.Contains(errs, "nazr migrate") || !strings.Contains(errs, fmt.Sprintf("migration %d ", at)) {
				t.Errorf("schema at %d, %v: exit %d stdout %q stderr %q", at, args, code, out, errs)
			}
		}
	}
	if after := d.rows(key); after != before {
		t.Fatalf("rows changed on an old schema: %v, were %v", after, before)
	}

	cleanEnv(t)
	if code, _, errs := cli("visitors", "delete", "--key", key, "--visitor", id); code != 1 || !strings.Contains(errs, "NAZR_DATABASE_URL is required") {
		t.Fatalf("no database URL: exit %d stderr %q", code, errs)
	}
}

func TestVisitorsDelete(t *testing.T) {
	d := newCLIDB(t)
	key, other := d.key("shop"), d.key("other")
	a := d.visitor(key, cliThumbA, time.Hour)
	b := d.visitor(key, cliThumbB, time.Hour)
	d.visitor(other, cliThumbA, time.Hour)
	idLine := regexp.MustCompile(`(?m)^deletion id: ([0-9A-HJKMNP-TV-Z]{26})$`)

	// A dry run prints what a run would delete and deletes nothing.
	code, out, errs := cli("visitors", "delete", "--key", key, "--visitor", a, "--dry-run")
	if code != 0 || errs != "" || !strings.HasPrefix(out, "dry run: nothing was deleted") ||
		!regexp.MustCompile(`(?m)^  visitors +1$`).MatchString(out) || !regexp.MustCompile(`(?m)^  events +1$`).MatchString(out) ||
		!strings.Contains(out, "linked: 0 page visitors, 0 frame visitors") || idLine.MatchString(out) {
		t.Fatalf("dry run: exit %d stdout %q stderr %q", code, out, errs)
	}
	if got := d.rows(key); got != [3]int{2, 2, 2} || d.count(`SELECT count(*) FROM deletion_log`) != 0 {
		t.Fatalf("the dry run changed something: %v", got)
	}

	// The real run: the count per table, linked and the audit id on stdout,
	// one log line on stderr, and the identifier in neither.
	code, out, errs = cli("visitors", "delete", "--key", key, "--visitor", a)
	m := idLine.FindStringSubmatch(out)
	if code != 0 || !strings.HasPrefix(out, "deleted\n") || m == nil ||
		!regexp.MustCompile(`(?m)^  visitor_thumbmarks +1$`).MatchString(out) ||
		!regexp.MustCompile(`(?m)^  widget_reports +0$`).MatchString(out) ||
		!strings.Contains(out, "linked: 0 page visitors, 0 frame visitors") {
		t.Fatalf("delete: exit %d stdout %q stderr %q", code, out, errs)
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(errs), &line); err != nil {
		t.Fatalf("stderr is not one JSON log line: %q: %v", errs, err)
	}
	if line["msg"] != "visitor data deleted" || line["deletion_id"] != m[1] || line["api_key_id"] != key ||
		line["kind"] != "visitor" || line["actor"] != "cli" || line["follow_nonce"] != false || line["events"] != float64(1) {
		t.Fatalf("log line %v", line)
	}
	if strings.Contains(out+errs, a) {
		t.Fatalf("the output holds the deleted identifier: %q %q", out, errs)
	}
	if got := d.rows(key); got != [3]int{1, 1, 1} {
		t.Fatalf("rows of the key after the deletion: %v", got)
	}
	if got := d.rows(other); got != [3]int{1, 1, 1} {
		t.Fatalf("the other key's rows changed: %v", got)
	}
	var kind, actor, counts string
	if err := d.conn.QueryRow(context.Background(),
		`SELECT kind, actor, counts::text FROM deletion_log WHERE id = $1 AND api_key_id = $2 AND request_id IS NULL AND NOT follow_nonce`, m[1], key).
		Scan(&kind, &actor, &counts); err != nil || kind != "visitor" || actor != "cli" || !strings.Contains(counts, `"events": 1`) {
		t.Fatalf("audit row: %q %q %q: %v", kind, actor, counts, err)
	}
	if n := d.count(`SELECT count(*) FROM deletion_log WHERE to_jsonb(deletion_log)::text LIKE '%' || $1 || '%'`, a); n != 0 {
		t.Fatal("the audit row holds the deleted identifier")
	}

	// Deleting twice is not an error: nothing matched, exit 0, no audit row.
	code, out, errs = cli("visitors", "delete", "--key", key, "--visitor", a)
	if code != 0 || errs != "" || !strings.HasPrefix(out, "nothing matched") || idLine.MatchString(out) ||
		d.count(`SELECT count(*) FROM deletion_log`) != 1 {
		t.Fatalf("second run: exit %d stdout %q stderr %q", code, out, errs)
	}

	// --json prints the object of the admin route. The value comes from
	// standard input, so it is in no argument.
	stdin = strings.NewReader(b + "\n")
	t.Cleanup(func() { stdin = os.Stdin })
	code, out, errs = cli("visitors", "delete", "--key", key, "--visitor", "-", "--json")
	var obj struct {
		DeletionID string           `json:"deletion_id"`
		DryRun     *bool            `json:"dry_run"`
		Complete   bool             `json:"complete"`
		Matched    bool             `json:"matched"`
		Deleted    map[string]int64 `json:"deleted"`
		Linked     map[string]int64 `json:"linked"`
	}
	if err := json.Unmarshal([]byte(out), &obj); err != nil || code != 0 {
		t.Fatalf("json: exit %d stdout %q stderr %q: %v", code, out, errs, err)
	}
	if len(obj.DeletionID) != 26 || obj.DryRun == nil || *obj.DryRun || !obj.Complete || !obj.Matched || len(obj.Deleted) != 7 ||
		obj.Deleted["visitors"] != 1 || obj.Deleted["visitor_thumbmarks"] != 1 || obj.Deleted["events"] != 1 ||
		len(obj.Linked) != 2 || strings.Contains(out+errs, b) {
		t.Fatalf("json object %q (stderr %q)", out, errs)
	}
	if got := d.rows(key); got != [3]int{0, 0, 0} {
		t.Fatalf("rows of the key at the end: %v", got)
	}
	// No match as JSON: matched false, zero counts, no deletion_id.
	stdin = strings.NewReader(b)
	code, out, _ = cli("visitors", "delete", "--key", key, "--visitor", "-", "--json", "--dry-run")
	if code != 0 || !strings.HasPrefix(out, `{"dry_run":true,"complete":true,"matched":false,"deleted":{"visitors":0,`) {
		t.Fatalf("no match as json: exit %d %q", code, out)
	}
	// A malformed value on standard input is a usage error.
	stdin = strings.NewReader("not-an-id\n")
	if code, _, errs = cli("visitors", "delete", "--key", key, "--visitor", "-"); code != 2 || strings.Contains(errs, "not-an-id") {
		t.Fatalf("malformed stdin: exit %d stderr %q", code, errs)
	}

	// A key that does not exist.
	if code, _, errs = cli("visitors", "delete", "--key", "7b0e5a52-3d0c-4d5e-9d0a-000000000000", "--thumbmark", cliThumbA); code != 1 ||
		!strings.Contains(errs, "no such key") {
		t.Fatalf("unknown key: exit %d stderr %q", code, errs)
	}
}

func TestVisitorsDeleteGuard(t *testing.T) {
	d := newCLIDB(t)
	key := d.key("shared")
	d.visitor(key, cliThumbA, time.Hour)
	d.visitor(key, cliThumbA, time.Hour)
	d.visitor(key, cliThumbB, time.Hour)

	// Two visitors share the thumbmark: refused, exit 3, nothing deleted.
	code, out, errs := cli("visitors", "delete", "--key", key, "--thumbmark", cliThumbA)
	if code != 3 || out != "" || !strings.Contains(errs, "matches 2 visitors") || strings.Contains(errs, cliThumbA) {
		t.Fatalf("guard: exit %d stdout %q stderr %q", code, out, errs)
	}
	code, out, _ = cli("visitors", "delete", "--key", key, "--thumbmark", cliThumbA, "--json", "--dry-run")
	if code != 3 || !strings.Contains(out, `"error":"too_many_visitors"`) || !strings.Contains(out, `"matched_visitors":2`) {
		t.Fatalf("guard as json: exit %d stdout %q", code, out)
	}
	if got := d.rows(key); got != [3]int{3, 3, 3} || d.count(`SELECT count(*) FROM deletion_log`) != 0 {
		t.Fatalf("a refused deletion changed something: %v", got)
	}
	// Raised knowingly, it deletes both and leaves the third visitor.
	code, out, errs = cli("visitors", "delete", "--key", key, "--thumbmark", cliThumbA, "--max-visitors", "2", "--follow-nonce")
	if code != 0 || !regexp.MustCompile(`(?m)^  visitors +2$`).MatchString(out) {
		t.Fatalf("raised guard: exit %d stdout %q stderr %q", code, out, errs)
	}
	if got := d.rows(key); got != [3]int{1, 1, 1} {
		t.Fatalf("rows after the raised run: %v", got)
	}
	if n := d.count(`SELECT count(*) FROM deletion_log WHERE kind = 'thumbmark' AND follow_nonce`); n != 1 {
		t.Fatalf("%d audit rows of the thumbmark deletion", n)
	}
}

func TestKeysPurge(t *testing.T) {
	d := newCLIDB(t)
	key, other := d.key("gone"), d.key("stays")
	d.visitor(key, cliThumbA, time.Hour)
	d.visitor(key, cliThumbB, time.Hour)
	d.visitor(other, cliThumbA, time.Hour)

	code, out, errs := cli("keys", "purge", key, "--dry-run")
	if code != 0 || errs != "" || !strings.HasPrefix(out, "dry run") || !regexp.MustCompile(`(?m)^  visitors +2$`).MatchString(out) ||
		strings.Contains(out, "linked") || d.rows(key) != [3]int{2, 2, 2} {
		t.Fatalf("dry run: exit %d stdout %q stderr %q", code, out, errs)
	}

	// --delete-key on a live key, and on one revoked a moment ago: refused
	// with nothing deleted. The flag may stand before the key id.
	for range 2 {
		code, out, errs = cli("keys", "purge", "--delete-key", key)
		if code != 1 || out != "" || !strings.Contains(errs, "revoked at least two minutes ago") || d.rows(key) != [3]int{2, 2, 2} {
			t.Fatalf("delete-key on a key not revoked long enough: exit %d stdout %q stderr %q", code, out, errs)
		}
		if code, _, errs := cli("keys", "revoke", key); code != 0 {
			t.Fatalf("revoke: exit %d %q", code, errs)
		}
	}

	code, out, errs = cli("keys", "purge", key, "--json")
	var obj struct {
		DeletionID string           `json:"deletion_id"`
		Complete   bool             `json:"complete"`
		Deleted    map[string]int64 `json:"deleted"`
	}
	if err := json.Unmarshal([]byte(out), &obj); err != nil || code != 0 || len(obj.DeletionID) != 26 || !obj.Complete ||
		obj.Deleted["visitors"] != 2 || obj.Deleted["visitor_thumbmarks"] != 2 || obj.Deleted["events"] != 2 {
		t.Fatalf("purge: exit %d stdout %q stderr %q: %v", code, out, errs, err)
	}
	if !strings.Contains(errs, `"msg":"visitor data deleted"`) || !strings.Contains(errs, `"kind":"key_purge"`) {
		t.Fatalf("purge log line: %q", errs)
	}
	if d.rows(key) != [3]int{0, 0, 0} || d.rows(other) != [3]int{1, 1, 1} ||
		d.count(`SELECT count(*) FROM thumbmark_counts WHERE api_key_id = $1`, key) != 0 ||
		d.count(`SELECT visitor_count FROM api_keys WHERE id = $1`, key) != 0 ||
		d.count(`SELECT count(*) FROM api_keys WHERE id = $1`, key) != 1 {
		t.Fatalf("after the purge: key %v other %v", d.rows(key), d.rows(other))
	}

	// Revoked two minutes ago, the key's row goes too; the audit row stays.
	if _, err := d.conn.Exec(context.Background(), `UPDATE api_keys SET revoked_at = now() - interval '3 minutes' WHERE id = $1`, key); err != nil {
		t.Fatal(err)
	}
	code, out, errs = cli("keys", "purge", key, "--delete-key")
	if code != 0 || !strings.Contains(out, "the key's row is deleted") || d.count(`SELECT count(*) FROM api_keys WHERE id = $1`, key) != 0 ||
		d.count(`SELECT count(*) FROM deletion_log WHERE api_key_id = $1 AND kind = 'key_purge' AND actor = 'cli'`, key) != 2 {
		t.Fatalf("delete-key: exit %d stdout %q stderr %q", code, out, errs)
	}
	if code, _, errs = cli("keys", "purge", key); code != 1 || !strings.Contains(errs, "no such key") {
		t.Fatalf("purge of a deleted key: exit %d stderr %q", code, errs)
	}
	if code, _, errs = cli("keys", "purge", "nope"); code != 1 || !strings.Contains(errs, "no such key") {
		t.Fatalf("purge of a malformed key id: exit %d stderr %q", code, errs)
	}
}

func TestRetentionRun(t *testing.T) {
	d := newCLIDB(t)
	key := d.key("retained")
	d.visitor(key, cliThumbA, 1000*time.Hour)
	d.visitor(key, cliThumbB, time.Hour)
	t.Setenv("NAZR_EVENT_RETENTION", "900h")

	// Without NAZR_VISITOR_RETENTION only the old event would go.
	code, out, errs := cli("retention", "run", "--dry-run")
	if code != 0 || errs != "" || !strings.HasPrefix(out, "dry run") ||
		!regexp.MustCompile(`(?m)^  events +1 +NAZR_EVENT_RETENTION=900h0m0s$`).MatchString(out) ||
		!regexp.MustCompile(`(?m)^  visitors +0 +NAZR_VISITOR_RETENTION is off$`).MatchString(out) {
		t.Fatalf("dry run: exit %d stdout %q stderr %q", code, out, errs)
	}

	// A value below the match window is refused as it is at start.
	t.Setenv("NAZR_VISITOR_RETENTION", "1h")
	if code, _, errs = cli("retention", "run"); code != 1 || !strings.Contains(errs, "NAZR_VISITOR_RETENTION") ||
		!strings.Contains(errs, "NAZR_VISITOR_MATCH_WINDOW") {
		t.Fatalf("short retention: exit %d stderr %q", code, errs)
	}

	t.Setenv("NAZR_VISITOR_RETENTION", "720h")
	code, out, errs = cli("retention", "run", "--dry-run")
	if code != 0 || !regexp.MustCompile(`(?m)^  visitors +1 +NAZR_VISITOR_RETENTION=720h0m0s$`).MatchString(out) ||
		!regexp.MustCompile(`(?m)^  visitor_thumbmarks +1 `).MatchString(out) || d.rows(key) != [3]int{2, 2, 2} {
		t.Fatalf("dry run with visitor retention: exit %d stdout %q stderr %q rows %v", code, out, errs, d.rows(key))
	}

	// While another process holds the retention lock the run is skipped.
	release, ok, err := d.st.TryRetentionLock(context.Background())
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	code, out, errs = cli("retention", "run")
	release()
	if code != 1 || out != "" || !strings.Contains(errs, "skipped") || d.rows(key) != [3]int{2, 2, 2} {
		t.Fatalf("skipped run: exit %d stdout %q stderr %q", code, out, errs)
	}

	code, out, errs = cli("retention", "run")
	if code != 0 || !strings.HasPrefix(out, "deleted\n") ||
		!regexp.MustCompile(`(?m)^  events +1 `).MatchString(out) ||
		!regexp.MustCompile(`(?m)^  visitors +1 `).MatchString(out) ||
		!regexp.MustCompile(`(?m)^  visitor_thumbmarks +1 `).MatchString(out) {
		t.Fatalf("run: exit %d stdout %q stderr %q", code, out, errs)
	}
	if d.rows(key) != [3]int{1, 1, 1} || d.count(`SELECT visitor_count FROM api_keys WHERE id = $1`, key) != 1 ||
		d.count(`SELECT count(*) FROM deletion_log`) != 0 {
		t.Fatalf("after the run: %v", d.rows(key))
	}
	// The lock is free again, and a second run finds nothing.
	code, out, _ = cli("retention", "run")
	if code != 0 || !regexp.MustCompile(`(?m)^  visitors +0 `).MatchString(out) {
		t.Fatalf("second run: exit %d stdout %q", code, out)
	}
}
