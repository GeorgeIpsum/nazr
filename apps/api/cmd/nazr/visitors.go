package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"nazr/api/internal/config"
	"nazr/api/internal/server"
	"nazr/api/internal/store"
)

const (
	// deletionSchema is the migration the deletion and retention commands
	// need: 00008 has the audit table and 00009 the indexes a deletion reads
	// by.
	deletionSchema = 9
	// exitGuard is the exit status of a deletion the max-visitors guard
	// refused.
	exitGuard = 3
)

// stdin is where a selector value of "-" is read from. Tests replace it.
var stdin io.Reader = os.Stdin

// interruptible returns a context that ends on SIGINT or SIGTERM. The
// deletion and retention commands take as long as the data needs, so they
// have no timeout; they stop on an interrupt and can be run again.
func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// openDeletionStore opens the store for a deletion or retention command and
// refuses a schema older than deletionSchema, before anything is deleted.
func openDeletionStore(ctx context.Context, stderr io.Writer) (*store.Store, config.Config, int) {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return nil, cfg, 1
	}
	if cfg.DatabaseURL == "" {
		fmt.Fprintln(stderr, "nazr: NAZR_DATABASE_URL is required")
		return nil, cfg, 1
	}
	s, err := store.Open(ctx, cfg.DatabaseURL, "")
	if err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return nil, cfg, 1
	}
	v, err := s.MigrationVersion(ctx)
	if err != nil {
		s.Close()
		fmt.Fprintln(stderr, "nazr:", err)
		return nil, cfg, 1
	}
	if v < deletionSchema {
		s.Close()
		fmt.Fprintf(stderr, "nazr: the database schema is at migration %d and this command needs %d: run `nazr migrate` first\n", v, deletionSchema)
		return nil, cfg, 1
	}
	return s, cfg, 0
}

// parseInterleaved parses args with fs and returns the positional arguments,
// which may stand before, between or after the flags.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// printDeletion prints the result of a deletion or purge: the object of the
// admin route with asJSON, and otherwise the count per table, the linked
// visitors and the audit id.
func printDeletion(stdout io.Writer, res store.DeletionResult, asJSON, linked bool) {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(server.NewDeletionResponse(res))
		return
	}
	switch {
	case !res.Matched:
		fmt.Fprintln(stdout, "nothing matched; nothing was deleted")
	case res.DryRun:
		fmt.Fprintln(stdout, "dry run: nothing was deleted; a run would delete")
	default:
		fmt.Fprintln(stdout, "deleted")
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	c := res.Deleted
	for _, row := range []struct {
		table string
		n     int64
	}{
		{"visitors", c.Visitors}, {"visitor_thumbmarks", c.VisitorThumbmarks}, {"events", c.Events},
		{"widget_visitors", c.WidgetVisitors}, {"widget_visitor_hashes", c.WidgetVisitorHashes},
		{"widget_reports", c.WidgetReports}, {"client_logs", c.ClientLogs},
	} {
		fmt.Fprintf(tw, "  %s\t%d\n", row.table, row.n)
	}
	_ = tw.Flush()
	if linked {
		fmt.Fprintf(stdout, "linked: %d page visitors, %d frame visitors\n", res.LinkedPageVisitors, res.LinkedFrameVisitors)
	}
	if res.DeletionID != "" {
		fmt.Fprintf(stdout, "deletion id: %s\n", res.DeletionID)
	}
}

const visitorsDeleteUsage = `usage: nazr visitors delete --key <key-id>
       (--visitor <id> | --thumbmark <hash> | --frame-visitor <id> | --device-hash <hash>)
       [--max-visitors <n>] [--follow-nonce] [--dry-run] [--json]
a selector value of - is read from standard input
`

// visitorsDelete is `nazr visitors delete`: everything held about the
// visitors one selector names under one key. Exit status: 0 done (also when
// nothing matched), 1 error, 2 usage, 3 refused by the max-visitors guard.
// The selector value is never printed or logged.
func visitorsDelete(args []string, stdout, stderr io.Writer) int {
	var (
		key                                      string
		maxVisitors                              int
		followNonce, dryRun, asJSON              bool
		visitor, thumbmark, frameVisitor, device string
	)
	fs := flag.NewFlagSet("visitors delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, visitorsDeleteUsage) }
	fs.StringVar(&key, "key", "", "the API key's id (nazr keys list), required")
	fs.StringVar(&visitor, "visitor", "", "a page visitor id")
	fs.StringVar(&thumbmark, "thumbmark", "", "a thumbmark")
	fs.StringVar(&frameVisitor, "frame-visitor", "", "a frame visitor id")
	fs.StringVar(&device, "device-hash", "", "a device hash")
	fs.IntVar(&maxVisitors, "max-visitors", 1, "the most visitors a thumbmark or device hash may select")
	fs.BoolVar(&followNonce, "follow-nonce", false, "also delete the visitors linked through the nonce")
	fs.BoolVar(&dryRun, "dry-run", false, "count and delete nothing")
	fs.BoolVar(&asJSON, "json", false, "print the result as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "nazr visitors delete: %s\n%s", msg, visitorsDeleteUsage)
		return 2
	}
	if fs.NArg() != 0 {
		return usageErr("unexpected argument")
	}
	var kind, value string
	n := 0
	for _, sel := range []struct{ kind, value string }{
		{store.SelectorVisitor, visitor}, {store.SelectorThumbmark, thumbmark},
		{store.SelectorFrameVisitor, frameVisitor}, {store.SelectorDeviceHash, device},
	} {
		if sel.value != "" {
			kind, value = sel.kind, sel.value
			n++
		}
	}
	switch {
	case n != 1:
		return usageErr("exactly one of --visitor, --thumbmark, --frame-visitor and --device-hash is required")
	case key == "":
		return usageErr("--key is required")
	case !store.ValidUUID(key):
		return usageErr("--key is not a key id (a UUID, as nazr keys list prints it)")
	case maxVisitors < 1:
		return usageErr("--max-visitors must be at least 1")
	}
	if value == "-" {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			fmt.Fprintln(stderr, "nazr: reading the selector from standard input:", err)
			return 1
		}
		value = strings.TrimSpace(line)
	}
	if !store.ValidSelector(kind, value) {
		// The value is not echoed: it is an identifier.
		return usageErr("the selector value is not a canonical ULID (visitor ids) or 32 lowercase hexadecimal characters (hashes)")
	}

	ctx, cancel := interruptible()
	defer cancel()
	s, cfg, code := openDeletionStore(ctx, stderr)
	if s == nil {
		return code
	}
	defer s.Close()
	res, err := s.DeleteVisitorData(ctx, store.DeleteRequest{KeyID: key, Kind: kind, Value: value,
		MaxVisitors: maxVisitors, FollowNonce: followNonce, DryRun: dryRun, Actor: store.ActorCLI})
	var tooMany *store.TooManyVisitorsError
	switch {
	case errors.As(err, &tooMany):
		if asJSON {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"error": "too_many_visitors",
				"message": "the selector matches more visitors than max_visitors allows", "matched_visitors": tooMany.Matched})
		}
		fmt.Fprintf(stderr, "nazr: refused: the selector matches %d visitors and --max-visitors is %d. "+
			"Look at a --dry-run with --max-visitors %d, then run with it to delete them all.\n", tooMany.Matched, maxVisitors, tooMany.Matched)
		return exitGuard
	case errors.Is(err, store.ErrNotFound):
		fmt.Fprintf(stderr, "nazr: no such key %q\n", key)
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}
	res.DryRun = dryRun
	if res.DeletionID != "" {
		server.LogDeletion(newLogger(cfg, stderr), key, kind, store.ActorCLI, followNonce, "", res)
	}
	printDeletion(stdout, res, asJSON, true)
	return 0
}

// keysPurge is `nazr keys purge`: all visitor-linked data of one key, and
// with --delete-key the key's row, which is refused unless the key was
// revoked at least two minutes ago.
func keysPurge(args []string, stdout, stderr io.Writer) int {
	var deleteKey, dryRun, asJSON bool
	fs := flag.NewFlagSet("keys purge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	const purgeUsage = "usage: nazr keys purge <key-id> [--delete-key] [--dry-run] [--json]\n"
	fs.Usage = func() { fmt.Fprint(stderr, purgeUsage) }
	fs.BoolVar(&deleteKey, "delete-key", false, "also delete the key's row; the key must have been revoked at least two minutes ago")
	fs.BoolVar(&dryRun, "dry-run", false, "count and delete nothing")
	fs.BoolVar(&asJSON, "json", false, "print the result as JSON")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprint(stderr, purgeUsage)
		return 2
	}
	key := pos[0]

	ctx, cancel := interruptible()
	defer cancel()
	s, cfg, code := openDeletionStore(ctx, stderr)
	if s == nil {
		return code
	}
	defer s.Close()
	res, err := s.PurgeKey(ctx, key, store.PurgeOptions{DeleteKey: deleteKey, DryRun: dryRun, Actor: store.ActorCLI})
	switch {
	case errors.Is(err, store.ErrNotFound):
		fmt.Fprintf(stderr, "nazr: no such key %q\n", key)
		return 1
	case errors.Is(err, store.ErrKeyNotRevoked):
		fmt.Fprintln(stderr, "nazr: refused, nothing was deleted: --delete-key needs a key that was revoked at least two minutes ago "+
			"(nazr keys revoke), because a revoked key can still be served from a cache for that long")
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}
	if res.DeletionID != "" {
		server.LogDeletion(newLogger(cfg, stderr), key, store.KindKeyPurge, store.ActorCLI, false, "", res)
	}
	printDeletion(stdout, res, asJSON, false)
	if !asJSON && deleteKey {
		if dryRun {
			fmt.Fprintln(stdout, "the key's row would be deleted")
		} else {
			fmt.Fprintln(stdout, "the key's row is deleted")
		}
	}
	return 0
}

// retentionRun is `nazr retention run`: one run of the retention job in the
// foreground, under the retention lock and without the sweep's time budget.
// It reads the retention variables from its own environment. With --dry-run
// it counts what a run would delete and deletes nothing.
func retentionRun(args []string, stdout, stderr io.Writer) int {
	var dryRun bool
	fs := flag.NewFlagSet("retention run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	const retentionUsage = "usage: nazr retention run [--dry-run]\n"
	fs.Usage = func() { fmt.Fprint(stderr, retentionUsage) }
	fs.BoolVar(&dryRun, "dry-run", false, "count and delete nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprint(stderr, retentionUsage)
		return 2
	}
	ctx, cancel := interruptible()
	defer cancel()
	s, cfg, code := openDeletionStore(ctx, stderr)
	if s == nil {
		return code
	}
	defer s.Close()
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}

	now := time.Now()
	var counts store.RetentionCounts
	if dryRun {
		events, logs, widgetVisitors, visitors := pruneCutoffs(cfg, now)
		var err error
		if counts, err = s.CountPrunable(ctx, events, logs, widgetVisitors, visitors); err != nil {
			fmt.Fprintln(stderr, "nazr:", err)
			return 1
		}
		fmt.Fprintln(stdout, "dry run: nothing was deleted; a run would delete")
	} else {
		job := &retentionJob{st: s, cfg: cfg, logger: newLogger(cfg, stderr)}
		var (
			result string
			err    error
		)
		counts, result, err = job.run(ctx, now, 0)
		switch {
		case result == server.RetentionSkipped:
			fmt.Fprintln(stderr, "nazr: skipped: another process holds the retention lock and is pruning now")
			return 1
		case err != nil:
			printRetention(stdout, cfg, counts)
			fmt.Fprintln(stderr, "nazr:", err)
			return 1
		}
		fmt.Fprintln(stdout, "deleted")
	}
	printRetention(stdout, cfg, counts)
	return 0
}

// printRetention prints the count per table of a retention run, with the
// setting that governs each table.
func printRetention(stdout io.Writer, cfg config.Config, c store.RetentionCounts) {
	off := func(d time.Duration, name string) string {
		if d <= 0 {
			return name + " is off"
		}
		return name + "=" + d.String()
	}
	events, logs := off(cfg.EventRetention, "NAZR_EVENT_RETENTION"), off(cfg.LogRetention, "NAZR_LOG_RETENTION")
	visitors := off(cfg.VisitorRetention, "NAZR_VISITOR_RETENTION")
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "  events\t%d\t%s\n", c.Events, events)
	fmt.Fprintf(tw, "  widget_reports\t%d\t%s\n", c.WidgetReports, events)
	fmt.Fprintf(tw, "  client_logs\t%d\t%s\n", c.ClientLogs, logs)
	fmt.Fprintf(tw, "  widget_visitors\t%d\tNAZR_VISITOR_MATCH_WINDOW=%s\n", c.WidgetVisitors, cfg.VisitorMatchWindow)
	fmt.Fprintf(tw, "  visitors\t%d\t%s\n", c.Visitors, visitors)
	fmt.Fprintf(tw, "  visitor_thumbmarks\t%d\t%s\n", c.VisitorThumbmarks, visitors)
	_ = tw.Flush()
}
