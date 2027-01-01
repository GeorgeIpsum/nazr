# Visitor Retention and Deletion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Steps marked `- [x]` were carried out on 2026-12-31 in the working tree of `chore/serverless-backlog`. The build sessions did not commit. The second review committed the whole plan on 2026-12-31 as three commits and not one a task, because the tasks share files (`deletion.go`, `retention.go`, the spec) and two Go tests compare the code with `docs/protocol.md` and `deploy/compose/.env.example`: `feat(api): visitor retention and deletion on request` (the code, its tests, and those two files with `docs/configuration.md`), `feat(deploy): retention alert and smoke checks for a deletion`, and `docs(docs): retention and deletion`. Each commit step below is ticked with the subject it was planned under.

**Goal:** Page visitors can be pruned by age, everything held about one visitor can be deleted on request by any of the four identifiers a consumer can hold, and all visitor-linked data of one key can be purged. A deletion is exact for the visitors it selected, the counts stay equal to a fresh count, and neither the audit row nor a metric holds a deleted identifier.

**Architecture:** Every writer of a `visitor_thumbmarks` row holds `RecordVisit`'s advisory lock for its `(key, thumbmark)` pair, taken before any row lock, and recounts the pair before it commits; that keeps `thumbmark_counts` exact. A deletion removes the rows that carry its selector's value last, so an interrupted run is repeated with the same selector, and its final transaction locks the visitor rows, which every writer of a visitor's rows needs: `RecordVisit` (`FOR NO KEY UPDATE`), the conditional event insert (`FOR KEY SHARE`) and `ResolveWidgetVisitor`. The retention job runs under a session-level advisory lock, so one replica prunes at a time.

**Tech Stack:** Go 1.26 (`apps/api`: pgx, goose, `log/slog`, Prometheus client), PostgreSQL 19, Docker Compose (`deploy/compose`).

**Spec:** `docs/superpowers/specs/2026-12-31-visitor-retention-and-deletion-design.md`, approved by the owner on 2026-12-31 with every open decision at its recommended baseline (its section 20.2) and the author's calls of section 20.1 accepted as written. Executors read it with this plan. Section numbers below refer to it.

## Global Constraints

- Never read, search or modify anything under `packages/jb`, and disregard console output about it.
- No file that git ignores or excludes under `docs/superpowers/` is read, quoted, named, staged or linked.
- No FoxIO-licensed method (any JA4+ method except JA4) is added in any form. `events.ja4h` is not read or written; a row is deleted with whatever it holds there.
- Out of scope, not touched: `packages/**`, `apps/demo/**`, `apps/api/internal/fingerprint/**`, `apps/api/internal/jsnum/**`, `apps/api/internal/classify/**`, `apps/api/testdata/fixtures/**`. `pnpm --filter @nazr/thumbmark fixtures` produces no diff. No component key, option name, request field, response field, claim, challenge field or ticket field is added, removed or renamed. The stock client sees no difference.
- The rulings, which are the baselines of section 20.2:
  - `NAZR_VISITOR_RETENTION` defaults to `0`: nothing is deleted on upgrade.
  - Hard delete only. No tombstone. `ua_ja4_observations` is unchanged and documented as an aggregate.
  - The nonce link is followed only with `follow_nonce`.
  - The admin route is for one visitor. A key purge and a retention run have no route.
  - `nazr keys purge --delete-key` is included, and refused unless the key was revoked at least two minutes ago.
  - The two partial indexes on `widget_reports` are included.
- Exact values from the spec:
  - Sweep page 5000 visitors; 256 `(key, thumbmark)` pairs a transaction; 200 visitor rows a transaction; 10 000 events or reports a batch; 5000 thumbmark rows a purge batch; `pruneBatch` stays 10 000.
  - Sweep time budget 30 minutes a run; progress logged once per 100 000 deleted visitors.
  - A transaction that fails with `40P01` is run again up to three times.
  - A deletion without a time budget restarts its final transaction up to ten times, then fails with "the visitor is being visited, run again".
  - `max_visitors` default 1. Selector values: a canonical uppercase ULID, or 32 lowercase hexadecimal characters.
  - Audit kinds `visitor`, `thumbmark`, `frame_visitor`, `device_hash`, `key_purge`; actors `cli`, `admin`.
  - Admin handler time budget 20 seconds. CLI exit statuses: `0` done, `1` error, `2` usage, `3` guard refused.
  - The six metric names and their labels: section 13.
- Migration numbers: this plan takes `00008` and `00009`. Migrations `00001` to `00007` are not edited.
- Go commands need `-tags http2legacy`. Go tests that need Postgres: port 5432 on the build machine belongs to another project. Start a throwaway `postgres:19.0-alpine` on a free high port, pass `NAZR_TEST_DATABASE_URL` (and `NAZR_E2E_DATABASE_URL` for Playwright), run with `NAZR_TEST_REQUIRE_DB=1`, and remove the container afterwards. No other container is stopped.
- Tests come with every code change, the failing test first where practical.
- Every Go task ends with `pnpm --filter @nazr/api lint` exiting 0. No Go dependency is added: `github.com/oklog/ulid/v2` is already a dependency and is now imported by `internal/store`.
- Commits: `type(scope): subject`, type one of `feat`, `fix`, `chore`, `docs`, `test`; scope one of `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. No attribution lines. **No task pushes, tags or creates a release.**

## Review Focus

Conditions most likely to be wrong, most likely first. Each has a test in the task named.

1. **A count left wrong at rest.** A recount whose snapshot misses a concurrent visit or delete. Expected: after requests, two sweepers, five deleters and a purge have run together and stopped, every `thumbmark_counts` row and every `visitor_count` equals a fresh count, and no count row is left for a thumbmark without a row. (Task 7)
2. **A row of a deleted visitor written by a request in flight.** An event inserted between the visitor lookup and the deletion; a thumbmark row added between steps 4 and 5; a report stamped while the frame visitor is deleted. Expected: none is left when the deletion reports completion. (Task 5 `TestDeleteWaitsForEventInFlight`, `TestEventInsertWaitsForDeletion`, `TestDeleteRestartsOnVisit`; Task 7)
3. **A deadlock that reaches a request.** Expected: `RecordVisit`, `InsertEvent`, `CreateVisitor` and `ResolveWidgetVisitor` never fail because the sweep or a deletion ran; they have no retry, so any `40P01` fails the test. (Task 7)
4. **An interrupted deletion that cannot be finished.** Stopped after any step and repeated with the same selector. Expected: no row of the selected visitors is left; with `follow_nonce`, none of the linked ones either. (Task 5 `TestDeleteInterruptedAndRepeated`; Task 7)
5. **Other people's visitors.** A shared thumbmark or device hash, another key with the same values, a nonce value used under two keys. Expected: the guard refuses and deletes nothing; a raised guard deletes only under the key given. (Task 5 `TestDeleteByThumbmark`, `TestDeleteByDeviceHash`, `TestDeleteFollowNonce`)
6. **An identifier in the audit row or a metric label.** Expected: no column of `deletion_log` contains the selector value or a visitor id; a deletion kind or result outside the fixed sets creates no series. (Task 5 `TestDeleteByVisitor`; Task 6 `TestReportDeletion`)
7. **Data deleted on upgrade.** Expected: with the default configuration a retention run deletes no page visitor. (Task 6 `TestRetentionJob`, `TestPruneCutoffs`)
8. **An invalid index left by an interrupted build.** Expected: `00009` run again gives a valid index. (Task 1 `TestMigrateOverInvalidIndex`)

## File Structure

| File | Responsibility after this plan |
|---|---|
| `apps/api/migrations/00008_deletion.sql` (new) | `deletion_log` and its index. |
| `apps/api/migrations/00009_deletion_indexes.sql` (new) | Three indexes, built concurrently outside a transaction, each dropped first. |
| `apps/api/internal/store/visitors.go` | `RecordVisit` locks the visitor row `FOR NO KEY UPDATE`. |
| `apps/api/internal/store/events.go` | `InsertEvent` inserts only while the visitor exists, under `FOR KEY SHARE`. |
| `apps/api/internal/store/widget_visitors.go` | `ResolveWidgetVisitor` drops its visitor's hashes older than the match window. |
| `apps/api/internal/store/retention.go` | `Prune` returns a count per table; `CountPrunable`; `PruneVisitors` and `PruneVisitorsWith` (the sweep); `TryRetentionLock`; `deleteThumbmarkRows`, `recountThumbmarks`, `deleteBareVisitors`; `inTx` and `retryDeadlock`. |
| `apps/api/internal/store/deletion.go` (new) | `DeleteVisitorData`, `PurgeKey`, the selector and actor constants, `DeleteRequest`, `DeletionCounts`, `DeletionResult`, `PurgeOptions`, the errors, the audit row. |
| `apps/api/internal/store/store.go` | Two counters that the tests read (deadlocks retried, final transactions restarted). |
| `apps/api/internal/visitor/resolver.go` | `Resolve` starts again once on `store.ErrNotFound` from `RecordVisit`. |
| `apps/api/internal/config/config.go` | `VisitorRetention` and its validation. |
| `apps/api/internal/server/metrics.go` | The six metrics, `ReportRetentionRun`, `ReportDeletion`. |
| `apps/api/cmd/nazr/serve.go` | `pruneCutoffs` with the page visitor cutoff; `retentionJob` (lock, prune, sweep with its cursor and budget, metrics); the start-up warning. |
| `apps/api/cmd/nazr/visitors.go` (new), `main.go` | `nazr visitors delete`, `nazr keys purge`, `nazr retention run`. (Task 8) |
| `apps/api/internal/server/admin_deletion.go` (new), `server.go` | `POST /admin/keys/{id}/deletions` and the error code `too_many_visitors`. (Task 9) |
| `deploy/compose/.env.example`, `smoke.sh` | The new variable, commented out; smoke checks for a deletion. (Tasks 6 and 10) |
| `docs/configuration.md`, `operations.md`, `protocol.md`, `widget.md`, `README.md`, `CLAUDE.md` | Section 18. (Tasks 6 and 10) |

---

### Task 1: Migrations `00008` and `00009`

**Files:**
- Create: `apps/api/migrations/00008_deletion.sql`, `apps/api/migrations/00009_deletion_indexes.sql`
- Test: `apps/api/internal/store/store_test.go`, `apps/api/internal/store/deletion_test.go`

- [x] **Step 1: Failing tests.** `latestMigration` becomes 9, which fails `TestMigrateIdempotent` and `TestMigrateConcurrent`. `TestDeletionIndexesExist`: the three indexes and `deletion_log_created_idx` exist and are valid. `TestMigrateOverInvalidIndex`: a unique concurrent build over duplicate values leaves `widget_visitors_api_key_idx` invalid; with version 9 removed from goose's table, `Migrate` ends at version 9 with a valid, non-unique index.
- [x] **Step 2: Write the two files** as section 14 gives them. `00009` starts with `-- +goose NO TRANSACTION` and drops each index before it builds it.
- [x] **Step 3: Run.** `go test -tags http2legacy ./internal/store -run 'Migrate|DeletionIndexes'`. Expected: PASS. Every store test migrates a fresh database through `store.Migrate`, so goose's session lock and the `NO TRANSACTION` file are exercised by all of them.
- [x] **Step 4: Commit.** `feat(api): deletion log and deletion indexes (migrations 00008 and 00009)`

### Task 2: The request path

**Files:**
- Modify: `apps/api/internal/store/visitors.go`, `events.go`, `widget_visitors.go`, `apps/api/internal/visitor/resolver.go`
- Test: `apps/api/internal/store/bench_test.go` (new), `deletion_test.go`, `widget_visitors_test.go`, `store_test.go`, `widget_test.go`, `apps/api/internal/visitor/resolver_retry_test.go` (new)

**Interfaces:**
- Unchanged signatures: `RecordVisit`, `InsertEvent`, `CreateVisitor`, `ResolveWidgetVisitor`, `Resolver.Resolve`. `CreateVisitor` is not changed at all: its one statement inserts the visitor and then updates the key row, which no other writer holds while it waits for a visitor row.
- Changed behaviour: `InsertEvent` stores nothing, and returns nil, for a visitor that does not exist under the key.

- [x] **Step 1: Measure first.** `bench_test.go`: `BenchmarkRecordVisit`, `BenchmarkInsertEvent`, `BenchmarkVisitAndEvent` and `BenchmarkInsertEventForms` (the old and the new insert statement side by side, with and without a commit) over `NAZR_BENCH_VISITORS` seeded visitors (default 20 000). Run on the unchanged code with one million visitors and keep the output: `NAZR_BENCH_VISITORS=1000000 go test -tags http2legacy ./internal/store -run '^$' -bench 'RecordVisit|VisitAndEvent|InsertEvent' -benchtime 20000x -count 3 -cpu 1,8`.
- [x] **Step 2: Failing tests.** `TestInsertEventForDeletedVisitor` (a deleted visitor, one that never existed, another key's visitor: nothing stored, no error; a malformed key id is still an error). `TestDeleteWaitsForEventInFlight` (with an insert's transaction open, `RecordVisit` of the same visitor does not wait). `TestResolveWidgetVisitorDropsStaleHashes` (a returning ticket visitor keeps only the hashes of the window; another visitor's hashes are not touched; a zero `Since` deletes nothing). `TestResolveRetriesOnceWhenVisitorVanishes`, `TestResolveDoesNotRetryOtherErrors`, `TestResolveAfterDeletionIntegration`.
- [x] **Step 3: Implement.** `FOR NO KEY UPDATE` in `RecordVisit`. `InsertEvent` becomes `INSERT … SELECT … FROM visitors WHERE id = $3 AND api_key_id = $2::uuid FOR KEY SHARE`; the parameters that `VALUES` typed from the target columns need casts in a `SELECT` list (`inet`, `jsonb`, `timestamptz`, `boolean`, `integer`). `ResolveWidgetVisitor` deletes `widget_visitor_hashes WHERE visitor_id = $1 AND last_seen < $2` before it upserts the current hash. `Resolve` wraps its body and runs it a second time without the body id when the first returns `store.ErrNotFound`.
- [x] **Step 4: Existing tests that stored an event for a visitor that did not exist** get one: `newVisitor` and `ensureVisitor` in `store_test.go`. The existing tests of `widget_visitors_test.go` pass unmodified.
- [x] **Step 5: Run** `go test -tags http2legacy -race ./internal/store ./internal/visitor ./internal/server`, then the benchmark of step 1 again. Expected: PASS; the two benchmark outputs go into the pull request.
- [x] **Step 6: Commit.** `feat(api): event insert conditional on its visitor, visit lock that does not block it, stale frame hashes dropped`

### Task 3: Counts per table, the retention lock

**Files:**
- Modify: `apps/api/internal/store/retention.go`, `apps/api/internal/store/store.go`
- Test: `apps/api/internal/store/retention_test.go` (new), `store_test.go`, `widget_test.go`, `widget_visitors_test.go`

**Interfaces:**
- Produces: `PruneResult{Events, WidgetReports, ClientLogs, WidgetVisitors}` with `Total()`; `Prune(...) (PruneResult, error)`; `RetentionCounts`; `CountPrunable(ctx, eventsBefore, logsBefore, widgetVisitorsBefore, visitorsBefore) (RetentionCounts, error)`; `TryRetentionLock(ctx) (release func(), ok bool, err error)`; unexported `inTx`, `retryDeadlock`, `queryStrings`, `errRollback`.

- [x] **Step 1: Failing tests.** `TestPruneResultPerTable`; the three existing `Prune` tests compare with a `PruneResult`. `TestRetentionLock`: a second try while held is not ok; free after release; free after a holder whose context was cancelled released; free after a holder's session ended; no pool connection is left acquired.
- [x] **Step 2: Implement.** The four statements of `Prune` are unchanged and each batch runs in `retryDeadlock`. `TryRetentionLock` acquires a pool connection, runs `pg_try_advisory_lock`, and returns a release function that unlocks with a context of its own and closes the connection when the unlock is not confirmed.
- [x] **Step 3: Run** `go test -tags http2legacy -race ./internal/store -run 'Prune|RetentionLock'`. Expected: PASS.
- [x] **Step 4: Commit.** `feat(api): retention counts per table and a lock so one replica prunes at a time`

### Task 4: The page visitor sweep

**Files:**
- Modify: `apps/api/internal/store/retention.go`
- Test: `apps/api/internal/store/retention_test.go`

**Interfaces:**
- Produces: `PruneVisitors(ctx, before) (VisitorPruneResult, error)`; `PruneVisitorsWith(ctx, before, VisitorPruneOptions{Cursor, Budget, Progress})`; `VisitorPruneResult{Visitors, VisitorThumbmarks, Done, Cursor}`; `ProgressEvery`; unexported `deleteThumbmarkRows(ctx, keys, visitors, thumbmarks, staleBefore)`, `recountThumbmarks`, `deleteBareVisitors`, and the constants `visitorSweepPage`, `thumbmarkBatch`, `visitorChunk`, `deadlockRetries`.

- [x] **Step 1: Failing tests.** `TestPruneVisitors` (12 000 visitors of two keys over three pages, stale and fresh, sharing 40 thumbmarks; a fresh visitor with one stale row; a stale visitor with a fresh row; a stale visitor with no row; a zero cutoff; `CountPrunable` equals what the run deletes; `checkCounts` afterwards). `TestPruneVisitorsBudgetAndCursor` (a budget of one nanosecond still does one page a call and the cursor resumes). `TestPruneVisitorsProgress` (with `VisitorPruneOptions.ProgressEvery` set to two pages; the default is `DefaultProgressEvery`, 100 000). `TestPruneVisitorsSkipsLockedAndRefreshed`. `TestPruneVisitorsWaitsForVisit` (a batch waits for a visit that holds the pair's advisory lock, then keeps the refreshed row).
- [x] **Step 2: Implement** section 7.4. The advisory locks of a batch are taken by one statement over a sorted, distinct subquery, so they are taken in ascending order. Array parameters that are compared with `visitor_id` are cast to `bpchar[]`, or the primary key is not used. The budget is checked after a page.
- [x] **Step 3: Run** `go test -tags http2legacy -race ./internal/store -run PruneVisitors`. Expected: PASS.
- [x] **Step 4: Commit.** `feat(api): page visitor sweep that keeps the thumbmark counts exact`

### Task 5: Deletion on request and the key purge

**Files:**
- Create: `apps/api/internal/store/deletion.go`, `apps/api/internal/store/deletion_test.go`

**Interfaces:**
- Produces:
  - `DeleteVisitorData(ctx, DeleteRequest) (DeletionResult, error)` and `PurgeKey(ctx, keyID, PurgeOptions) (DeletionResult, error)`.
  - `DeleteRequest{KeyID, Kind, Value, MaxVisitors, FollowNonce, DryRun, Actor, RequestID, Budget}`; `PurgeOptions{DeleteKey, DryRun, Actor, RequestID}`.
  - `DeletionCounts` with the JSON keys of section 10.2 and `Total()`; `DeletionResult{DeletionID, DryRun, Complete, Matched, Deleted, LinkedPageVisitors, LinkedFrameVisitors}`.
  - `SelectorVisitor`, `SelectorThumbmark`, `SelectorFrameVisitor`, `SelectorDeviceHash`, `KindKeyPurge`, `ActorCLI`, `ActorAdmin`.
  - `ErrInvalidSelector`, `ErrVisitorBusy`, `ErrKeyNotRevoked`, `*TooManyVisitorsError{Matched}`; `ErrNotFound` for a key id that names no key.
- For Task 9: a result with `Complete` false and a nil error means the `Budget` ran out; the counts so far are in `Deleted` and the same request is repeated.

- [x] **Step 1: Failing tests** in `deletion_test.go`, on a fixture of two keys, three page visitors, two frame visitors, a report without a token and the same values under the other key:
  - `TestDeleteByVisitor`, `TestDeleteByThumbmark`, `TestDeleteByFrameVisitor`, `TestDeleteByDeviceHash`, `TestDeleteDeviceHashWithoutVisitor`: exactly the rows of section 8.2 are gone and every other row is untouched; the guard refuses a shared value and deletes nothing; a second run matches nothing; the audit row has the kind, actor, key and counts and no identifier.
  - `TestDeleteSelectsThroughEvents`: a pruned visitor through its events, a pruned frame visitor through its reports.
  - `TestDeleteValidation`: every malformed kind, value and key id; unknown values and another key's values match nothing; a revoked key and an uppercase key id work.
  - `TestDeleteDryRun`: for the four selectors, with and without `follow_nonce`, the dry run changes nothing and the real run returns its counts, which equal the rows that went.
  - `TestDeleteClientLogs`, `TestDeleteFollowNonce` (both directions; one step only; the guard counts the linked side on its own; the other key's equal nonce is not a link), `TestDeleteVisitorWithManyThumbmarks` (600 rows).
  - `TestDeleteInterruptedAndRepeated`: four selectors, stopped after each step through the unexported `hook` of the request, then repeated.
  - `TestDeleteWaitsForEventInFlight`, `TestEventInsertWaitsForDeletion`, `TestDeleteRestartsOnVisit`, `TestDeleteRestartsWhenSelectionGrows`, `TestDeleteBusyVisitor` (ten restarts, then `ErrVisitorBusy`; with a budget an incomplete result).
  - `TestPurgeKey`, `TestPurgeKeyLargeAndInterrupted` (a pair shared by more visitors than a batch deletes and more pairs than a batch locks; stopped after each step), `TestPurgeKeyDeleteKey` (refused for a live key and for one revoked a moment ago, with nothing deleted; allowed after two minutes; the audit row outlives the key).
- [x] **Step 2: Implement** sections 8.2 to 8.4 and 9. No statement inside a transaction uses the pool: a transaction that waited for a second connection while it held locks could exhaust the pool of 16. The batches of a deletion lock their rows in id order.
- [x] **Step 3: The linked side** (found by Task 7, spec section 8.3): a deletion that follows the nonce link deletes the linked visitors first, and for them the rows that carry the link go in the final transaction with the identity row.
- [x] **Step 4: Run** `go test -tags http2legacy -race ./internal/store -run 'Delete|Purge|InsertEventFor|EventInsert'`. Expected: PASS.
- [x] **Step 5: Commit.** `feat(api): delete one visitor's data by any of four identifiers, and purge a key`

### Task 6: Setting, retention job, metrics

**Files:**
- Modify: `apps/api/internal/config/config.go`, `apps/api/internal/server/metrics.go`, `apps/api/cmd/nazr/serve.go`, `deploy/compose/.env.example`, `docs/configuration.md`
- Test: `apps/api/internal/config/config_test.go`, `apps/api/internal/server/retention_metrics_test.go` (new), `apps/api/cmd/nazr/retention_test.go` (new), `apps/api/cmd/nazr/serve_test.go`

**Interfaces:**
- Produces: `Config.VisitorRetention` (`NAZR_VISITOR_RETENTION`, default `0`); `server.ReportRetentionRun(result, store.RetentionCounts, time.Duration)` and `server.ReportDeletion(kind, result, store.DeletionCounts)` with the constants `RetentionOK`, `RetentionError`, `RetentionSkipped`, `DeletionOK`, `DeletionDryRun`, `DeletionNoMatch`, `DeletionRefused`, `DeletionIncomplete`, `DeletionError`; in `cmd/nazr`, `pruneCutoffs` with a fourth result and `(*retentionJob).run(ctx, now, sweepBudget) (store.RetentionCounts, string, error)`.
- For Task 8: `nazr retention run` builds a `retentionJob` and calls `run` with a budget of zero.

- [x] **Step 1: Failing tests.** `TestVisitorRetention` (default 0; a positive value below the match window fails `Validate` and the error names both variables). `TestPruneCutoffs` with the fourth cutoff. `TestServePrintConfig` shows `NAZR_VISITOR_RETENTION=0s`. `TestRetentionAndDeletionSeriesExported` (every series at zero from the start; no label that could carry an identifier), `TestReportRetentionRun`, `TestReportDeletion`. `TestRetentionJob` (the default configuration deletes nothing; a run while the lock is held is skipped and counted; a run deletes the old visitor, its thumbmark row and its event and leaves the other key's; the lock is free after a run and after a failed one). `TestRetentionLoopLogs` (the counts per table; the warning for visitor retention without event retention).
- [x] **Step 2: Implement.** The loop's run takes the lock, runs `Prune`, `PruneVisitorsWith` with the job's cursor and the 30-minute budget, and the signing key cleanup, and reports the run. `deploy/compose/.env.example` gets the variable, commented out, or `envexample_test.go` and `check-env-example.sh` fail. `docs/configuration.md` gets its table row and its line in the printed example.
- [x] **Step 3: Run** `go test -tags http2legacy -race ./internal/config ./internal/server ./cmd/nazr && bash deploy/compose/check-env-example.sh`. Expected: PASS.
- [x] **Step 4: Commit.** `feat(api): NAZR_VISITOR_RETENTION, the retention job under its lock, retention and deletion metrics`

### Task 7: The concurrency test

**Files:**
- Create: `apps/api/internal/store/stress_test.go`

- [x] **Step 1: Port the model** of spec section 22.2 to Go, against the store tests' Postgres: two stores on one database; 8 request loops on 600 browsers and 40 thumbmarks; 3 widget report loops on 200 frames and 20 device hashes; 2 sweepers with a retention of 40 ms and the frame visitor prune; deleters by thumbmark (2), visitor id, device hash and frame visitor id, a third with `follow_nonce`, a quarter interrupted at a random step; a second key that is visited and purged at once. Two variants: `TestStressRequestsSweepAndDeletions` and `TestStressRequestsAndDeletions`.
- [x] **Step 2: Assert at rest,** with no further visit: no actor returned an error (a request has no retry, so a deadlock that reached one fails the test); `checkCounts`; no row of a visitor that a completed deletion selected; every interrupted deletion repeats to completion; after every thumbmark and device hash is deleted the key has no event, thumbmark row, count row, hash or report; the purged key is empty after one more purge. Without the sweep also: no event names a visitor that does not exist, and no report a frame visitor that does not.
- [x] **Step 3: Bound it.** Two seconds a variant by default; `NAZR_STRESS_DURATION` for the long mode.
- [x] **Step 4: Run the long mode with the race detector.** `NAZR_STRESS_DURATION=2m NAZR_TEST_REQUIRE_DB=1 go test -count=1 -timeout 20m -tags http2legacy -race ./internal/store -run Stress -v`. Expected: PASS for both variants; the log line of each gives the number of visits, deletions, interruptions, restarts and retried deadlocks. Result of 2026-12-31: spec section 22.2.
- [x] **Step 5: Commit.** `test(api): requests, sweep, deletions and purge at once on shared thumbmarks`

### Task 8: Commands

**Files:**
- Create: `apps/api/cmd/nazr/visitors.go`, `apps/api/cmd/nazr/visitors_test.go`
- Modify: `apps/api/cmd/nazr/main.go`, `apps/api/internal/store/deletion.go` (`ValidSelector` exported)
- Test: `apps/api/cmd/nazr/cli_test.go`

**Interfaces:**
- Produces: `visitorsDelete`, `keysPurge` and `retentionRun` in `visitors.go` (`keysPurge` is not in `keys.go`, because it must not use the 10-second timeout of `keysCmd`); `deletionSchema` = 9; `exitGuard` = 3; the package variable `stdin`, which tests replace.

- [x] **Step 1: Tests** for section 10.1, in `visitors_test.go`: `TestDeletionCommandsUsage` (no selector, two selectors, no key, a key id that is not a UUID, a malformed value of each kind, `--max-visitors 0`, an unknown flag, an extra argument; all exit 2 against an unreachable database, and no message echoes the value), `TestDeletionCommandsNeedTheSchema` (a database set back to migration 7: all three commands exit 1, name `nazr migrate` and change no row), `TestVisitorsDelete` (dry run, real run with the count per table, `linked`, the audit id and the log line; nothing matched on the second run; `--json`; a value of `-` from standard input; the value in no output and in no audit column; an unknown key), `TestVisitorsDeleteGuard` (exit 3 with the number matched, also as JSON; nothing deleted; a raised limit deletes both), `TestKeysPurge` (dry run; `--delete-key` refused for a live key and for one revoked a moment ago with nothing deleted, with the flag before the key id; the purge; `--delete-key` after the two minutes; the audit rows outlive the key), `TestRetentionRun` (dry run through `CountPrunable`; a retention below the match window refused; skipped with exit 1 while the lock is held; a run; the lock free afterwards).
- [x] **Step 2: Implement.** The commands have no timeout and stop on SIGINT or SIGTERM. Each logs `visitor data deleted` through `server.LogDeletion` with the audit row's fields and the `deletion_id`, and no identifier. `nazr retention run` calls `(*retentionJob).run` with a budget of zero.
- [x] **Step 3: Run** `go test -tags http2legacy -race ./cmd/nazr`. PASS.
- [x] **Step 4: Commit.** `feat(api): nazr visitors delete, keys purge and retention run`

### Task 9: Admin route

**Files:**
- Create: `apps/api/internal/server/admin_deletion.go`, `apps/api/internal/server/admin_deletion_test.go`
- Modify: `apps/api/internal/server/server.go`, `helpers_test.go` (the fake store), `docs/protocol.md`

**Interfaces:**
- Produces: `StoreAPI.DeleteVisitorData`; `server.DeletionResponse`, `server.NewDeletionResponse` and `server.LogDeletion`, which the commands use too; the error code `too_many_visitors`.

- [x] **Step 1: Tests** for section 10.2, against the fake store: `TestAdminDeletionAuth` (`403` without a token or with a wrong one, `404` when no admin token is configured; the store is not called), `TestAdminDeletionRequests` (`400` for malformed bodies, an unknown kind, a malformed value and a negative `max_visitors`; `404` for a key id that is not a UUID or names no key; the exact body of a completed deletion; the request the store received, with the 20-second budget, the `admin` actor and the `X-Request-Id`; a dry run; no identifier in any log line, the request log's included; the `visitor data deleted` line), `TestAdminDeletionOutcomes` (no match, a dry run without a match, `409 too_many_visitors` with `matched_visitors`, `complete: false` and completion on a repeat, `503 store_unavailable`; the two metrics after each). `routes_doc_test.go` failed until `docs/protocol.md` had the route.
- [x] **Step 2: Implement.**
- [x] **Step 3: After a deletion** (section 17). The server package's tests run against a fake store, so the cases are held against the real store in `TestDeleteByFrameVisitor` (a deleted report is not found by siteverify's `MarkWidgetVerified`; the old ticket resolves to a new visitor with source `new`), `TestDeleteByDeviceHash` (no report to upgrade for an interactive offer) and `TestResolveAfterDeletionIntegration` (the old `visitorId` gets a new one), and whole on a real stack with a real browser and token: spec section 23, items 17 and 27.
- [x] **Step 4: Run** `go test -tags http2legacy -race ./internal/server && pnpm --filter @nazr/api lint`. PASS; lint exits 0.
- [x] **Step 5: Commit.** `feat(api): POST /admin/keys/{id}/deletions`

### Task 10: Documentation and the compose smoke

**Files:**
- Modify: `docs/configuration.md`, `docs/operations.md`, `docs/protocol.md`, `docs/widget.md`, `docs/deploy-compose.md`, `README.md`, `CLAUDE.md`, `CONTRIBUTING.md`, `deploy/compose/smoke.sh`, `deploy/compose/alerts.example.yml`

- [x] **Step 1: Write section 18.** `docs/operations.md` has "Retention and deletion" before "Metrics", the six metrics in the reference and the alert `NazrRetentionStale`, which is also in `deploy/compose/alerts.example.yml`. `docs/protocol.md` has the route in both tables, the `409` code and the section "Deleting a visitor's data". `docs/widget.md` has "After a visitor is deleted". `docs/configuration.md` has the three commands and the validation rule.
- [x] **Step 2: Smoke.** Two checks in the base pass of `deploy/compose/smoke.sh`. The count is 44 in `CLAUDE.md`, `CONTRIBUTING.md` and `docs/deploy-compose.md`.
- [x] **Step 3: Run** `pnpm smoke:compose` against a compose stack built from this tree. Result of 2026-12-31: `RESULT: PASS (44 checks)`.
- [x] **Step 4: Commit.** `docs(docs): retention and deletion`

### Task 11: Measurements for the pull request

- [x] **Step 1: The request path,** with the benchmark of Task 2 before and after the change against one million visitors. Result of 2026-12-31: spec section 22.4.
- [x] **Step 2: The sweep over one million visitors.** `NAZR_SWEEP_VISITORS=1000000 go test -tags http2legacy ./internal/store -run SweepMeasure -v -timeout 30m`: one pass with nothing to delete, and the pass that deletes half. Result of 2026-12-31: spec section 22.4.
- [x] **Step 3: The sweep over ten million visitors,** with the same command, and the longest wait of a `/thumbmark` request during a run that deletes half of them. Result of 2026-12-31, after the review's correction of the walking statements: spec section 22.4. The wait was measured on one million visitors with 16 clients, not on ten million.
- [ ] **Step 4: The index builds.** The duration of `00009` on a `widget_reports` table of ten million rows, for the sentence in `docs/operations.md` on running `nazr migrate` as its own step. Measured so far: 1.9 s for both migrations on one million reports while the previous release wrote (spec section 22.2). Ten million rows were not measured.
