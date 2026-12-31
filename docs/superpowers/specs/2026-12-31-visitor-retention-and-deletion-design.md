# Visitor retention and deletion

Date: 2026-12-31
Status: draft for owner review. Nothing in this document is built. Section 20.2 lists the decisions the owner has not made. Each has a baseline, so that a plan can be written before they are answered; a baseline is a recommendation and not a decision.
Parent spec: [2026-10-21-nazr-design.md](2026-10-21-nazr-design.md)
Builds on: [2026-12-29-device-proof-design.md](2026-12-29-device-proof-design.md) (frame visitors, continuity tickets)

Statements about nazr's code were checked against the working tree on 2026-12-31: commit `7011808` plus the uncommitted work that was in the tree that day. "Today" means that tree. Each such statement names the file it was read from. Statements about PostgreSQL, goose and the GDPR carry one of three statuses in section 22: **verified** (a primary source was read, or a test was run, on 2026-12-31), **inferred** (follows from verified facts, no source states it) or **unverified**.

## 1. Purpose

nazr stores identifiers of browsers and devices: visitor ids, thumbmarks, device hashes, client addresses and their hashes. Two things are missing today.

1. **Page visitors are never pruned.** The hourly retention job deletes old events, widget reports, client logs and frame visitors (`apps/api/internal/store/retention.go`, `Prune`). It never touches `visitors`, `visitor_thumbmarks` or `thumbmark_counts`. A visitor seen once stays in the database for as long as its API key exists.
2. **Nothing can be deleted on request.** There is no command and no route that deletes one visitor, everything under one thumbmark or device hash, or all data of one key. `nazr keys revoke` and `DELETE /admin/keys/{id}` set `revoked_at` and delete no row (`apps/api/internal/store/keys.go`, `RevokeKey`).

This document designs time-based retention for page visitors, deletion of one visitor by any of the four identifiers a consumer can hold, a purge of one key, the command-line and admin surface for both, an audit record that does not keep the deleted identifier, and metrics.

## 2. What the audit said and what the code says

The audit that led to this document was written against an earlier tree. Three of its statements need a correction, so that nobody plans against them.

- **Frame visitors are pruned today.** `Prune` deletes `widget_visitors` rows whose `last_seen` is older than `NAZR_VISITOR_MATCH_WINDOW`, and their `widget_visitor_hashes` rows go with them by cascade (`apps/api/internal/store/retention.go`; the cutoff is set in `pruneCutoffs`, `apps/api/cmd/nazr/serve.go`). What is missing on the frame side is deletion on request, and the pruning of old device hashes of a frame visitor that keeps returning (section 7.6).
- **Continuity tickets are not stored.** A ticket is an HMAC-signed value held by the browser (`apps/api/internal/widgettoken/ticket.go`). No table holds tickets (`apps/api/migrations/`), so there is nothing to prune. What a ticket does after its visitor is deleted is in section 11.3.
- **`ua_ja4_observations` holds no visitor-linked data.** Its key is `(ja4, ua_family)` and it has no API key, no visitor id and no address (`apps/api/migrations/00001_init.sql`). It is a count over all traffic. It is never pruned, and section 20.2 decision 5 asks whether it should be.

The rest of the audit holds: page visitors, their thumbmarks and the thumbmark counts are never deleted, and no deletion path exists for anything.

## 3. Goals, non-goals, anti-goals

Goals:

1. An operator can set a time after which a page visitor that has not returned is deleted, with its thumbmark history.
2. An operator can delete everything nazr holds about one visitor, given a page visitor id, a thumbmark, a frame visitor id or a device hash, under one API key.
3. An operator can delete all visitor-linked data of one API key.
4. A deletion is exact for the visitors it selected: when it reports completion, no row that names one of them remains, including a row written by a request that was in flight. A browser that calls again afterwards is a new visit and is recorded again (section 11.1).
5. Deletions and retention are observable: an audit row and metrics, neither of which holds a deleted identifier.
6. `api_keys.visitor_count` and `thumbmark_counts` stay equal to a fresh count of the rows that remain, and no count row outlives the last thumbmark row it counts. A count row holds a thumbmark, so a wrong one would be a leftover identifier.
7. A deployment that sets none of the new variables and runs none of the new commands behaves as it does today, with the exceptions listed in section 19.

Non-goals:

- No change to the thumbmark hash, the stabilization rules, stable stringify, the fixtures, the classification rules or any existing request or response field.
- No export of a visitor's data (a subject access request). Only deletion.
- No deletion by client address, by request id, by a token's `jti`, or by a value the page or host supplied (`metadata`, `bind`). A consumer that holds only one of these is out of scope for this change (section 21).
- No suppression list: nothing stops a deleted browser from being recorded again on its next visit. Opt-out is the host page's job: it does not load the client.
- No deletion from database dumps, snapshots, archived WAL or the process logs. Section 11.4 says what the operator must do about them.
- No soft delete, no undo (section 20.2 decision 2).
- No change to how events, widget reports and client logs are pruned by age, apart from the lock and the metrics of section 7.

Anti-goals, which would make this a failure even if it works:

- A deletion that leaves the deleted identifier in a table, a log line, a metric label or a URL that nazr or a proxy logs.
- A retention default that deletes data on upgrade without the operator having chosen it (section 20.2 decision 1).
- A deletion by thumbmark or device hash that silently deletes other people's visitors because they share the value.
- A long transaction, a write-blocking index build, or a `/thumbmark` request that fails because retention or a deletion ran at the same moment.
- Any FoxIO-licensed method. FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO. This change adds no such method, no build tag, no setting, no stub and no test vector for one. `events.ja4h` is an unused column that new rows leave empty; this change deletes rows and never reads or writes that column.

## 4. Constraints

- **The three cross-language invariants are untouched.** Nothing here adds, removes or changes a component, a stabilization rule (`packages/thumbmark/src/options.ts`, `apps/api/internal/fingerprint/rules.go`), stable stringify or hashing. The fixtures in `apps/api/testdata/fixtures/` do not change and are not regenerated. Section 15 states the effect of every design element on the hash and on each wire format.
- **The stock client keeps working.** No request field is added to `/thumbmark`, and no response field is added, removed or renamed. Two response values can now go down or repeat where today they only go up (section 15).
- **Migrations only go up, and during a rolling deploy the tasks of the earlier version keep serving against the migrated schema until they are replaced** (`docs/operations.md`, "Migrations" and "Upgrade"). Every schema change here is additive.
- **Several replicas run the same binary.** Each `nazr serve` process starts its own retention loop (`apps/api/cmd/nazr/serve.go`, `retention`), with no coordination between replicas.
- **The connection pool has 16 connections per process** (`apps/api/internal/store/store.go`, `Open`).
- **The image is distroless** (`apps/api/Dockerfile`), so a command-line surface means `nazr <command>` run in the container, as `nazr keys` and `nazr signing` are run today.
- **Go commands need `-tags http2legacy`.**

## 5. How it works today

### 5.1 Inventory of visitor-linked data

Read from every file in `apps/api/migrations/` and `apps/api/internal/store/`. "Deleted" means by code that exists today.

| Table | Visitor-linked columns | Created by | Read by | Deleted |
|---|---|---|---|---|
| `visitors` | `id` (page visitor id, a ULID), `first_seen`, `last_seen`, `request_count` | `CreateVisitor` (`store/visitors.go`), called by `Resolver.Resolve` (`internal/visitor/resolver.go`) from `handleThumbmark` | `GetVisitor`, `FindVisitorByThumbmark`, `RecordVisit` | Never |
| `visitor_thumbmarks` | `visitor_id`, `thumbmark`, `first_seen`, `last_seen`, `count` | `RecordVisit` (upsert on every `/thumbmark`) | `FindVisitorByThumbmark`; the count in `RecordVisit` | Never |
| `thumbmark_counts` | `thumbmark`, `distinct_visitors` | `RecordVisit` (recomputed for the visited thumbmark) | `RecordVisit` | Never |
| `api_keys.visitor_count` | A counter, no identifier | `CreateVisitor` (+1) | `RecordVisit` | Never decremented |
| `events` | `id` (the request id), `visitor_id`, `thumbmark`, `client_hash`, `ip` (under `NAZR_STORE_IP=raw`, the default), `ip_hash`, `ja4`, `ja3_hash`, `h2fp`, `user_agent`, `path`, `classification`, `signals`, `components` (only under `NAZR_STORE_COMPONENTS`), `metadata` (supplied by the page), `canvas_probe`, `cohort`, `nonce`, `edge_trusted`, `client_port`, `edge_tls` | `InsertEvent` (`store/events.go`) from `handleThumbmark` (`server/thumbmark.go`) | `HasRecentEvent`, `DominantCanvasProbe`, `CanvasProbeEntropy`, `WidgetReportCorrelation`, `WidgetSummary` | `Prune`, by `created_at` under `NAZR_EVENT_RETENTION` |
| `widget_reports` | `id` (the challenge id, also the token's `jti` and the row's `nonce`), `thumbmark` (the frame hash, which includes the address), `device_hash` (the token's `fp`), `visitor_id` (the token's `vid`), `visitor_source`, `bind` (supplied by the host), `client_hash`, `ip`, `ip_hash`, `ja4`, `h2fp`, `user_agent`, `components`, `hostname`, `verdict`, `classification`, `signals`, `interaction`, `token_issued_at`, `verified_at`, `replay_count`, `edge_trusted`, `client_port` | `InsertWidgetReport` (`store/widget.go`) from `processWidgetReport` (`server/widget.go`), for every report including one that earns no token; updated by `UpgradeWidgetReport`, `MarkWidgetVerified`, `ResolveWidgetVisitor` | `MarkWidgetVerified` (siteverify), `UpgradeWidgetReport` (interact), `WidgetReportCorrelation`, `WidgetSummary` | `Prune`, by `created_at` under `NAZR_EVENT_RETENTION` |
| `widget_visitors` | `id` (frame visitor id), `first_seen`, `last_seen`, `token_count` | `ResolveWidgetVisitor` (`store/widget_visitors.go`), only when a token is issued | The same | `Prune`, by `last_seen` under `NAZR_VISITOR_MATCH_WINDOW` |
| `widget_visitor_hashes` | `visitor_id`, `device_hash`, `first_seen`, `last_seen` | `ResolveWidgetVisitor` | The same | By cascade from `widget_visitors` only |
| `client_logs` | `body`: the client's log payload. It holds the thumbmark the client ended with (the API's when the call succeeded, a local hash otherwise), the merged `components`, which include the server's `ip` component when the API answered, the options and the page path (`packages/thumbmark/src/utils/log.ts`, `src/functions/index.ts`). `api_key_id` is null for the nazr client, which sends no `x-api-key` with `/log` | `InsertClientLog`, only when `NAZR_LOG_RETENTION` is set (`server/log.go`) | Nothing in the code | `Prune`, by `created_at` under `NAZR_LOG_RETENTION` |
| `ua_ja4_observations` | None (section 2) | `RecordUAJA4` from `handleBeacon` | `UAJA4Families` | Never |

Not visitor-linked: `api_keys` apart from the counter, `signing_keys`, `list_state`, goose's version table.

`events.ja4h` exists and is unused. FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO; the column is not read or written by anything in this design, and a row written by the v0.1.0 image that still holds a value in it is deleted with its row like any other.

### 5.2 Foreign keys and cascades

From the migrations:

- `visitors.api_key_id`, `visitor_thumbmarks.api_key_id`, `thumbmark_counts.api_key_id`, `events.api_key_id`, `widget_reports.api_key_id`, `widget_visitors.api_key_id` and `widget_visitor_hashes.api_key_id` reference `api_keys (id) ON DELETE CASCADE`.
- `visitor_thumbmarks.visitor_id` references `visitors (id) ON DELETE CASCADE`. `widget_visitor_hashes.visitor_id` references `widget_visitors (id) ON DELETE CASCADE`.
- `client_logs.api_key_id` references `api_keys (id) ON DELETE SET NULL`: deleting a key would keep its logs, without the key.
- **`events.visitor_id` and `widget_reports.visitor_id` have no foreign key.** Deleting a visitor leaves its events and reports in place. This is why the frame visitor pruning that exists today leaves `widget_reports.visitor_id` and `device_hash` behind until `NAZR_EVENT_RETENTION` removes the report.
- `thumbmark_counts` has no reference to `visitor_thumbmarks`. Its numbers are correct only because `RecordVisit` recomputes the count of the visited thumbmark on every visit, under an advisory lock on `(key, thumbmark)`.

No code deletes a row of `api_keys` (a search of `apps/api` for `DELETE FROM` finds `signing_keys` and the four statements of `Prune` only), so none of the cascades from `api_keys` ever runs today.

### 5.3 The retention job today

- `retention` (`apps/api/cmd/nazr/serve.go`) runs once at start and then every hour (`pruneInterval`), in every replica, with no lock between replicas. Each run also deletes signing keys retired more than 24 hours ago (`DeleteRetiredSigningKeys`).
- `Prune` runs four statements of the form `DELETE … WHERE id IN (SELECT id … LIMIT 10000)` in a loop until a batch is short, each batch in its own implicit transaction. The indexes it uses exist: `events_created_idx`, `widget_reports_created_idx`, `client_logs_created_idx`, `widget_visitors_last_seen_idx`.
- It returns one total. The only trace is a log line, `retention pruned rows`, with that total. There is no metric.
- `NAZR_EVENT_RETENTION` (default `2160h`) covers events and widget reports. `NAZR_LOG_RETENTION` (default unset) covers client logs and also switches their storage on. A value of zero or less leaves the table alone. `NAZR_VISITOR_MATCH_WINDOW` (default `720h`) is the frame visitor cutoff and cannot be switched off (`pruneCutoffs`; `docs/configuration.md`).

### 5.4 How a visitor is found, which decides what deletion must remove

- **Page visitor** (`internal/visitor/resolver.go`, `Resolve`): a `visitorId` in the body that exists under the key is adopted, with no time limit. Otherwise the most recent visitor that showed the thumbmark within `NAZR_VISITOR_MATCH_WINDOW` (`visitor_thumbmarks.last_seen`). Otherwise a new visitor with a new ULID. The client stores the returned id in `localStorage` and sends it back (`packages/thumbmark/src/functions/api.ts`, `packages/thumbmark/src/utils/visitorId.ts`).
- **`RecordVisit`** (`store/visitors.go`) then runs one transaction: an advisory lock on `hashtext(key || ':' || thumbmark)`, the visitor row `FOR UPDATE`, the update of `last_seen`, the upsert of the thumbmark row, and the recount of that thumbmark. The event is inserted afterwards by a separate statement.
- **One visitor can hold any number of thumbmark rows.** A client that keeps its stored id and sends different components gets a new `visitor_thumbmarks` row for each thumbmark. Nothing bounds this.
- **Frame visitor** (`store/widget_visitors.go`, `ResolveWidgetVisitor`): under an advisory lock on `hashtext(key || ':w:' || device_hash)`, the visitor named by a valid ticket, if that row exists under the key. Otherwise the most recent one that showed the device hash within the window. Otherwise a new one.
- **Uniqueness** (`internal/visitor/uniqueness.go`): `1 - (sharing - 1) / max(total, 1)`, where `sharing` is `thumbmark_counts.distinct_visitors` and `total` is `api_keys.visitor_count`.

### 5.5 Visitor-linked data outside PostgreSQL

- **Redis or process memory:** the per-address rate limit counters of `/beacon` and `/log` are keyed by the client address (`"beacon:"+addr`, `"log:"+addr` in `server/beacon.go` and `server/log.go`) and stored under `nazr:rl:<key>:<minute>` with a 60-second expiry (`internal/auth/limiter_redis.go`). Nothing else in Redis is visitor-linked: the key cache holds API keys.
- **Process logs:** log lines carry `request_id`, which on `/thumbmark` is the event id (`docs/protocol.md`). No logger call in `apps/api/internal` or `apps/api/cmd` passes a client address, a visitor id, a thumbmark or a device hash as a field; the fields are `err`, `request_id` and configuration values. What an `err` text can contain was not traced. `net/http` writes its own errors, which can name a peer address, because no server sets `ErrorLog`; that and access logging are the subject of [2026-12-31-access-log-design.md](2026-12-31-access-log-design.md).
- **The browser:** the page visitor id and the cached API response in the host origin's `localStorage`; the continuity ticket in the frame's `localStorage` on nazr's origin. nazr cannot reach either.
- **Backups:** every dump and snapshot holds the rows as they were (`docs/operations.md`).

## 6. Approaches considered

### 6.1 Finding stale page visitors

| Option | Trade-off |
|---|---|
| **A keyset sweep over the primary key** (chosen, the author's call) | No new index on `visitors`. Each run reads every `visitors` and `visitor_thumbmarks` row once, in pages. The cost is paid by the hourly job and not by requests. |
| An index on `visitors (last_seen)` | The delete becomes an index range scan. `RecordVisit` updates `last_seen` on every `/thumbmark`, and today that update changes no indexed column. PostgreSQL can do a heap-only (HOT) update only when "the update does not modify any columns referenced by the table's indexes" (verified, section 22). With the index, every request's visitor update would also write an index entry. |
| Partition `visitors` by time | `last_seen` moves, so a row would change partition on every visit. Rejected. |

The same reasoning does not apply to `widget_visitors`: its `last_seen` index exists already and stays.

### 6.2 Keeping the counts right when thumbmark rows are deleted

| Option | Trade-off |
|---|---|
| **Every delete of a `visitor_thumbmarks` row runs in a transaction that holds `RecordVisit`'s advisory lock for that pair, taken before any row lock, and recounts the pair there** (chosen, the author's call) | Exact, and crash-safe because delete and recount commit together. The lock is taken in `RecordVisit`'s own order, so it adds no new lock order (section 7.4). The cost: thumbmark rows are deleted in a step of their own, in batches of at most 256 pairs, before the visitor rows; a `/thumbmark` request for one of those thumbmarks waits for the batch. |
| Recount in the deleting transaction without the advisory lock | One step, no lock. **Tested and rejected:** the recount's snapshot does not see a concurrent visit or delete that has not committed, so counts are left wrong at rest, and with two deleters a count row can remain for a thumbmark no visitor has (section 22.2). Only a later visit with that thumbmark repairs it. |
| Lock the visitor rows first, then take the advisory locks | Deadlocks with `RecordVisit`, which holds the advisory lock while it waits for the visitor row. Rejected. |
| Leave the counts alone | `visitor_count` would count deleted visitors for ever and the uniqueness score would drift towards 1. Rejected. |

### 6.3 Events of a request in flight during a deletion

`handleThumbmark` resolves the visitor and then inserts the event in a separate statement, up to `storeTimeout` (5 s) later (`server/thumbmark.go`). A deletion that runs between the two would leave one event with the deleted visitor id.

| Option | Trade-off |
|---|---|
| **Insert the event only while its visitor exists, holding a key-share lock on the visitor row** (chosen, the author's call) | Exact, with no waiting. Tested on PostgreSQL 19 (section 22.2). One more row lock per `/thumbmark`, on a row the same request has just updated. `RecordVisit`'s row lock becomes `FOR NO KEY UPDATE` so that the insert never waits for a second request of the same visitor. |
| Delete, wait longer than `storeTimeout`, delete again | No change to the request path. Correct only while no process is paused for longer than the wait, and it puts a sleep into a command and into an HTTP handler. |
| A foreign key from `events.visitor_id` to `visitors` with a cascade | Exact, but validating it reads all of `events`, a visitor delete would cascade into an unbatched delete of its events, and visitor retention would delete events earlier than `NAZR_EVENT_RETENTION` says. Rejected. |

## 7. Time-based retention

### 7.1 The setting

`NAZR_VISITOR_RETENTION`, a duration, in `Config` as `VisitorRetention` (`apps/api/internal/config/config.go`).

- A `visitor_thumbmarks` row whose `last_seen` is older than it is deleted, whether or not its visitor stays.
- A page visitor whose `visitors.last_seen` is older than it, and which has no thumbmark row left, is deleted.
- `0` or less: page visitors and their thumbmark rows are never pruned, which is today's behaviour.
- The default is section 20.2 decision 1. The baseline is `0`.
- `Validate` rejects a positive value smaller than `NAZR_VISITOR_MATCH_WINDOW`, naming both variables. A smaller value would delete visitors that the match window still promises to find.

### 7.2 What "last seen" means

- **Page visitor:** `visitors.last_seen`, which `RecordVisit` sets to the request time on every `/thumbmark` call that resolves to the visitor, by body id or by thumbmark. No other route touches it: a `/beacon`, a `/log` and a widget report do not keep a page visitor alive.
- **Thumbmark row:** `visitor_thumbmarks.last_seen`, set by the same call for the thumbmark it showed.
- **Frame visitor:** `widget_visitors.last_seen`, which `ResolveWidgetVisitor` sets whenever a token is issued for the visitor. A report that earns no token does not count.
- All three are the clock of the replica that served the request (`Resolver.Now`, `server.Now`), not the database's.

### 7.3 Relation to the other settings

| Setting | Governs | Relation |
|---|---|---|
| `NAZR_VISITOR_MATCH_WINDOW` | How far back a thumbmark or device hash matches; the lifetime of a ticket; the frame visitor cutoff | Unchanged. `NAZR_VISITOR_RETENTION` must be at least this long. |
| `NAZR_VISITOR_RETENTION` (new) | How long an unseen page visitor and an unseen thumbmark row are kept | Between the match window and this value, a visitor is found only by the id its browser stored. After it, the stored id names nothing and the browser becomes a new visitor. |
| `NAZR_EVENT_RETENTION` | Events and widget reports, by `created_at` | Independent. Visitor retention deletes no event: an event can outlive its visitor and a visitor can outlive its events. With `NAZR_EVENT_RETENTION=0`, events keep the ids of pruned visitors for ever; `nazr serve` logs one warning at start when visitor retention is positive and event retention is not. |
| `NAZR_LOG_RETENTION` | Client logs | Unchanged. |

Frame visitors keep following `NAZR_VISITOR_MATCH_WINDOW` and get no setting of their own: a frame visitor not seen within the window can be reached neither by device hash nor by ticket, because the ticket has expired by then.

### 7.4 The page visitor sweep

A new store method, `PruneVisitors(ctx, before time.Time) (VisitorPruneResult, error)`, in `apps/api/internal/store/retention.go`. `before` is the run's start time minus the retention and stays fixed for the run.

1. Walk `visitors` in primary-key order in pages: `SELECT id FROM visitors WHERE id > $cursor ORDER BY id LIMIT 5000`. The last id of a page is the next cursor. The pass ends at a short page. For each page, with `lo` and `hi` its bounds, run steps 2 and 3.
2. **Thumbmark rows.** Read the stale rows of the page in key order, 256 at a time: `SELECT api_key_id, visitor_id, thumbmark FROM visitor_thumbmarks WHERE visitor_id > $lo AND visitor_id <= $hi AND last_seen < $before AND (visitor_id, thumbmark) > ($v, $t) ORDER BY visitor_id, thumbmark LIMIT 256`, a range scan of the table's primary key. For each batch, one transaction:
   1. Take `pg_advisory_xact_lock(hashtext(key || ':' || thumbmark))` for each distinct pair, in ascending order of the lock key. This is the lock `RecordVisit` takes, and the key id must be in the same text form (`api_key_id::text`), or the two would not exclude each other.
   2. Delete the batch's rows that are still stale: the same `(visitor_id, thumbmark)` pairs `AND last_seen < $before`. A row that a visit refreshed since the read is kept.
   3. Recount each pair: `UPDATE thumbmark_counts SET distinct_visitors = (SELECT count(*) FROM visitor_thumbmarks WHERE api_key_id = $1 AND thumbmark = $2) WHERE api_key_id = $1 AND thumbmark = $2`, then `DELETE FROM thumbmark_counts WHERE api_key_id = $1 AND thumbmark = $2 AND distinct_visitors = 0`.
3. **Visitor rows.** In key order, 200 at a time, one transaction per chunk:
   1. `SELECT id FROM visitors WHERE id > $c AND id <= $hi AND last_seen < $before ORDER BY id LIMIT 200 FOR UPDATE SKIP LOCKED`, with `$c` the last id of the previous chunk. A visitor that a request holds at that moment is skipped and seen again at the next run. A visitor that a request refreshed and committed is rechecked against `last_seen < $before` and not returned (verified, section 22.2).
   2. `DELETE FROM visitors v WHERE id = ANY($ids) AND NOT EXISTS (SELECT 1 FROM visitor_thumbmarks t WHERE t.visitor_id = v.id) RETURNING api_key_id`. The condition keeps the cascade from ever removing a counted row. A stale visitor that still has a thumbmark row is left for the next run; this needs two replicas whose clocks disagree by more than the time between two visits.
   3. `UPDATE api_keys SET visitor_count = GREATEST(visitor_count - $n, 0) WHERE id = $key`, once per key in the chunk, in key order.

Why this order is safe:

- Every writer of a `visitor_thumbmarks` row holds the advisory lock of its pair: `RecordVisit` does today, and steps 2, 8.4 and 9 do. So two transactions never wait for each other's thumbmark rows, and a recount under the lock sees every committed row of its pair and no uncommitted one. That makes the counts exact.
- Step 2 holds advisory locks and then count rows, in ascending order, and no visitor row. Step 3 holds visitor rows it did not wait for, and then the key row. `RecordVisit` holds one advisory lock, one visitor row, one thumbmark row and one count row, in that order. No two of these can wait for each other in a cycle (inferred; a model of it was tested, section 22.2; section 17 has the Go test).
- A request never fails because of the sweep. A visitor deleted between `GetVisitor` and `RecordVisit` is handled by the retry of section 8.5.

Behaviour on a large table:

- A pass reads every row of `visitors` and `visitor_thumbmarks` once, by primary key. No transaction holds more than 256 advisory locks or 200 visitor rows. The default lock table has room for `max_locks_per_transaction` (64) times `max_connections` entries, shared by all sessions (verified, section 22.1).
- While a batch of step 2 is open, a `/thumbmark` request with one of its thumbmarks waits for it. A batch is at most 256 deletes and 512 short statements.
- The first run after the setting is switched on deletes the whole backlog. It runs in the background, and the job logs progress once per 100 000 deleted visitors.
- A run has a time budget of 30 minutes for this sweep. A pass that does not finish keeps its cursor in process memory and continues at that replica's next run; a restart, or a run by another replica, begins a new pass from the start. Rows already deleted stay deleted, so a repeated pass only reads. Retention is therefore late by at most the length of a pass, never wrong.
- A transaction of the sweep or of a deletion that fails with `deadlock_detected` (SQLSTATE `40P01`) is run again, up to three times. Every one of them is safe to repeat. The design expects none on `visitors`, `visitor_thumbmarks` and `thumbmark_counts`; `Prune`'s existing multi-row deletes and a deletion's batches (section 8.4) can lock the same event, report or frame visitor rows in different orders, which is where one could occur.
- Deleted rows are reclaimed by autovacuum. The document does not promise that disk space is returned to the operating system.

### 7.5 What changes in the uniqueness numbers

A visitor that keeps returning collects one `visitor_thumbmarks` row for every thumbmark it ever showed, for example one per browser update. A row older than the match window can no longer match anything, but it still counts in `thumbmark_counts.distinct_visitors`, which `RecordVisit` computes over all rows with no time limit. So today `visitors_sharing` counts visitors that showed the thumbmark years ago.

With visitor retention on, step 2 removes those rows. `visitors_sharing` then counts the visitors that showed the thumbmark within the retention time, and `visitors_total` the visitors seen within it.

### 7.6 Frame visitors

- The existing statement in `Prune` stays as it is.
- New: `ResolveWidgetVisitor` deletes the stale hashes of the visitor it has just locked, in the same transaction: `DELETE FROM widget_visitor_hashes WHERE visitor_id = $1 AND last_seen < $2`, with `$2` the start of the match window (`in.Since`). A frame visitor that returns for years through its ticket then holds only the device hashes of the last window. A hash older than the window cannot match (`chooseWidgetVisitor` requires `h.last_seen >= $3`), so this changes no resolution. The hash of the current report is upserted in the same transaction, so a visitor always keeps at least one. Every writer of a hash row holds the row lock of its visitor, so the delete adds no lock order.
- `widget_reports.visitor_id` and `device_hash` of a pruned frame visitor stay until the report is pruned under `NAZR_EVENT_RETENTION`. This is today's behaviour and is now documented.

### 7.7 One replica prunes at a time

- `retention` takes a session-level advisory lock before a run: `SELECT pg_try_advisory_lock($1)` on a connection acquired from the pool and held for the run, with a new constant beside `signingKeyLock` (`store/signing.go`). The constant lies outside the 32-bit range, so it cannot equal a `hashtext` lock key. The run's statements use other connections; the held one is 1 of the pool's 16.
- The run releases the lock with `pg_advisory_unlock` and returns the connection. If the unlock cannot be confirmed, the connection is closed and not returned, because a session-level lock lasts until it is released or the session ends (verified, section 22.1). For the same reason a replica that dies mid-run does not block the others.
- If the lock is taken, the run is skipped and counted (section 13).
- The lock covers the whole job: events, widget reports, client logs, frame visitors, page visitors and the retired signing keys.
- A replica on the previous version does not take the lock and prunes as before. The statements are safe to run concurrently, as they are today.
- nazr already needs session-level locks: goose's migration lock is one (`store/migrate.go`). A connection pooler in transaction mode between nazr and PostgreSQL breaks both.

### 7.8 Batch sizes and the result

- `pruneBatch` stays 10 000 for the four existing statements. The page of 5000, the 256 pairs and the 200 visitors are constants. None is a setting.
- `Prune` returns a count per table instead of one total, so that the metrics of section 13 can be fed. Its callers are `retention` and the tests.
- New command `nazr retention run [--dry-run]`: one run of the same job in the foreground, under the same lock and without the time budget, printing the count per table. It reads the retention variables from its own environment. `--dry-run` counts and deletes nothing. It is what an operator runs before switching visitor retention on.

## 8. Deleting one visitor

### 8.1 What the consumer can give the operator

A consumer of nazr is the site that embeds it. These are the identifiers it can hold and where it got them:

| Identifier | Format | Where the consumer has it |
|---|---|---|
| Page visitor id | 26-character ULID | `visitorId` in the `/thumbmark` response; the browser's `localStorage`; `correlation.page_visitor_id` from siteverify |
| Thumbmark | 32 lowercase hexadecimal characters | `thumbmark` in the `/thumbmark` response; `correlation.page_thumbmark` from siteverify |
| Frame visitor id | 26-character ULID | The token's `vid` claim; `visitor_id` from the report and from siteverify |
| Device hash | 32 lowercase hexadecimal characters | The token's `fp` claim; `fingerprint` from the report and from siteverify |

Every deletion is scoped to one API key id, because every identifier is. The operator needs the key's id (`nazr keys list`), not the key. The same browser under another key has other ids; the operator deletes there separately.

### 8.2 Selectors and what each maps to

| Selector | Visitors selected | Rows deleted |
|---|---|---|
| `visitor` | The id given, if a `visitors` row or any `events` row of the key has it | The `visitors` row; its `visitor_thumbmarks` rows; every `events` row of the key with that `visitor_id` |
| `thumbmark` | Every visitor id of the key with a `visitor_thumbmarks` row for the value, or on an `events` row with it | For each selected id, everything the `visitor` selector deletes |
| `frame_visitor` | The id given, if a `widget_visitors` row or any `widget_reports` row of the key has it | The `widget_visitors` row; its `widget_visitor_hashes` rows; every `widget_reports` row of the key with that `visitor_id` |
| `device_hash` | Every frame visitor id of the key with a `widget_visitor_hashes` row for the value, or on a `widget_reports` row with it | For each selected id, everything the `frame_visitor` selector deletes. Also every `widget_reports` row of the key with that `device_hash`, which includes reports that earned no token and so name no visitor |

- **A whole visitor is deleted, never part of one.** A `thumbmark` selector removes each selected visitor with all its thumbmarks and all its events, not only the rows that carry the given value. Otherwise the same person's rows under an earlier or later thumbmark would stay.
- **Events and reports select too.** A visitor row can be gone while its events remain (pruned by retention), and a thumbmark row can be pruned while its visitor stays. Selecting through `events` and `widget_reports` as well reaches both cases. Frame visitors are pruned after the match window while reports stay for `NAZR_EVENT_RETENTION`, so for a `device_hash` this is the usual case.
- **Shared values are guarded.** A thumbmark or a device hash can be shared by identical devices (`docs/widget.md`, "A `vid` can be shared"). A `thumbmark` or `device_hash` deletion that selects more than `max_visitors` ids is refused and reports how many it selected. The default is 1. The operator raises it knowingly, after a dry run. One device can be several visitors, for example after it cleared its storage and returned later than the match window, so a refusal does not by itself mean that other people share the value.
- **Client logs.** A log row has no visitor id. When `client_logs` is not empty, a deletion on the page side first collects a set of hashes: the selector's thumbmark, every thumbmark on the selected visitors' thumbmark rows and events, and every non-empty `client_hash` on their events. It deletes the rows of the key, and the rows with no key, whose `body->>'thumbmark'` is in the set. This is a match by value: the nazr client sends no key with `/log`, so a log written through another key's page by the same browser is deleted too. The table has no index for this and is scanned. It is empty unless `NAZR_LOG_RETENTION` is set.
- **The value is validated before any query:** a canonical uppercase ULID or 32 lowercase hexadecimal characters, the formats of `docs/widget.md`. The key id must be a UUID that names a key, revoked or not.
- **A report that earned no token names no visitor.** It is found only by the device hash given. Such a report under an earlier device hash of the same browser cannot be linked to it.

### 8.3 The page and the frame are linked only through the nonce

A page visitor and a frame visitor of the same browser share no identifier. The one link is the challenge id: the page may send it as `nonce` with `/thumbmark` (`events.nonce`), and it is the id of the frame's report (`widget_reports.nonce`, `server/widget.go`). Siteverify shows the same link as `correlation`.

- A deletion counts the visitors of the other namespace that its rows are linked to through `(api_key_id, nonce)` and reports the number as `linked`.
- With `follow_nonce`, the deletion extends to them: a page-side deletion also deletes the frame visitors of the linked reports, and the reverse. The `max_visitors` guard counts each side on its own.
- It is off unless asked for (section 20.2 decision 6), because the page supplies the nonce and nazr does not verify that it came from the same browser (`server/thumbmark.go`, `validNonce`). Following a link can therefore reach a visitor that a page chose to name.
- Only one step is followed. Links of the linked visitors are not.

### 8.4 Procedure

A new store method, `DeleteVisitorData(ctx, DeleteRequest) (DeletionResult, error)`, in a new file `apps/api/internal/store/deletion.go`. The rule that orders it: **rows that carry the selector's value go last**, so that an interrupted deletion can be repeated with the same selector and still find what is left. "The value" is the visitor id for `visitor` and `frame_visitor`, the thumbmark `X` for `thumbmark`, and the device hash `H` for `device_hash`.

Page side (`visitor`, `thumbmark`):

1. **Resolve** the selector to visitor ids (section 8.2). Apply the guard. With `dry_run`, count the rows of every table and return.
2. **Client logs** (section 8.2). They go first because the set of hashes is read from rows that the next steps delete.
3. **Events that do not carry the value**, in batches of 10 000, each its own transaction, by `events_visitor_idx`: for `thumbmark`, the selected ids' events with another thumbmark; for `visitor`, none (every event carries the id).
4. **Thumbmark rows that do not carry the value**, in batches of at most 256 pairs, as in section 7.4 step 2: advisory locks in ascending order, delete, recount. For `thumbmark`, the selected ids' rows for other thumbmarks; for `visitor`, all rows of the visitor. No visitor row is locked.
5. **The final transaction**, per chunk of at most 200 ids in id order:
   1. `thumbmark` only: take the advisory lock of `(key, X)`, then resolve the selector again. If an id appears that step 1 did not return, roll back and start again from step 1. Under this lock no visit with `X` can commit, so the set is now fixed.
   2. `SELECT id FROM visitors WHERE id = ANY($ids) AND api_key_id = $key ORDER BY id FOR UPDATE`. From here no request can add a thumbmark row or an event for these visitors.
   3. If a locked visitor has a thumbmark row that step 4 should have removed, a visit came in between: roll back and go to step 3.
   4. `thumbmark` only: delete the `(·, X)` rows of the chunk and recount `X`.
   5. Delete the `visitors` rows. Delete the chunk's events that do not carry the value once more, which catches an event inserted since step 3.
   6. Decrement `visitor_count` by the number of visitor rows deleted.
6. **Events that carry the value**: every event of the selected ids, in batches of 10 000, until a batch is empty. The visitors are gone, so no new one can appear (section 8.5).
7. **The audit row** (section 12), in its own transaction, then the result: the count per table and the audit row's id.

Frame side (`frame_visitor`, `device_hash`), which has no counts:

1. Resolve, guard, dry run, as above.
2. Reports of the selected ids that do not carry the value, in batches of 10 000: for `device_hash`, their reports with another device hash; for `frame_visitor`, none.
3. The final transaction, per chunk: for `device_hash`, take `ResolveWidgetVisitor`'s advisory lock of `(key, H)` and resolve again, restarting from step 1 if the set grew. Lock the `widget_visitors` rows in id order `FOR UPDATE` and delete them; their hash rows go by cascade. Delete the chunk's reports that do not carry the value once more.
4. Reports that carry the value, in batches until none is found: for `frame_visitor`, the reports with that `visitor_id`; for `device_hash`, every report of the key with that `device_hash`.
5. The audit row.

Failure and repetition:

- **A restart** (step 5.1 or 5.3) has written nothing in the rolled-back transaction. The command restarts up to ten times with a short pause and then fails with "the visitor is being visited, run again". The route restarts until its time budget ends (section 10.2). In the model test a restart was common only when many clients visited the selected visitors without pause (section 22.2).
- **Interrupted before the final transaction:** the identity rows and the rows that carry the value are all there. The same selector resolves to the same ids.
- **Interrupted after it:** only events or reports that carry the value are left, and section 8.2 selects through them. The repeated run finds no identity row and deletes the rest.
- **A repeated run of a `thumbmark` or `device_hash` deletion selects whatever holds the value at that time.** If the same or an identical device has visited since, its new visitor is selected as well, and the guard may then refuse at the default of 1. The dry run shows it.
- **A visitor with very many thumbmark rows** (section 5.4) is handled by step 4's batching: the final transaction never deletes more than one thumbmark row per visitor.
- **An audit row is written only by a run that reaches step 7.** A run that was interrupted and repeated writes one row, with the counts of the repeated run.

### 8.5 Requests in flight

- **`InsertEvent` becomes conditional** (`store/events.go`): `INSERT INTO events (…) SELECT … FROM visitors WHERE id = $3 AND api_key_id = $2::uuid FOR KEY SHARE`. It inserts nothing when the visitor is gone, and that is not an error. While it runs, a delete of the visitor waits for it; a delete that came first makes it wait and then insert nothing. Step 5.5 runs after the visitor delete in the same transaction, so it sees every event that got in before. All three behaviours were tested (section 22.2).
- **`RecordVisit` locks the visitor row `FOR NO KEY UPDATE` instead of `FOR UPDATE`** (`store/visitors.go`). Both serialize two visits of one visitor and both make a delete wait. `FOR UPDATE` would also make the first request's event insert wait for the second request's `RecordVisit`; `FOR NO KEY UPDATE` does not (tested, section 22.2).
- **`Resolver.Resolve` retries once** (`internal/visitor/resolver.go`). Today a visitor deleted between `GetVisitor` and `RecordVisit` makes `RecordVisit` return `store.ErrNotFound`, which the handler answers with 503 (`server/thumbmark.go`). With pruning and deletion this stops being impossible. On `ErrNotFound` from `RecordVisit`, `Resolve` starts again once, ignoring the body id; the visitor is then matched by thumbmark or created.
- **A response can still carry a deleted id.** A request whose `RecordVisit` committed just before the final transaction answers with the old `visitorId`; its event is not stored. The browser sends that id on its next call, where it names nothing (section 11.1).
- **The frame side needs no change to its writes.** `ResolveWidgetVisitor` stamps `widget_reports.visitor_id` in the transaction that holds the visitor row lock, so the final transaction either waits for it and then deletes the stamped report, or comes first, after which the visitor is not found and a new one is created. A store error there already yields a token without `vid` (`server/widget_visitor.go`).
- **Reports are inserted unconditionally** (`InsertWidgetReport`), before a visitor is resolved. A report with the device hash `H` that is stored while step 4 of a `device_hash` deletion runs is deleted with the others; its token then fails siteverify (section 11.2). One stored after step 4 is a new visit.
- **A new visit is not a request in flight.** A browser that calls after the final transaction has committed is a new visitor (section 11.1).

### 8.6 What deletion does not remove

- `ua_ja4_observations`: a count that no row links to a visitor, so a deletion cannot find what to subtract.
- The rate limit counters in Redis or memory, which expire within 60 seconds.
- `api_keys.last_used_at`, a timestamp per key.
- Rows under another API key, apart from the client logs of section 8.2.
- A client log stored after step 2. It is pruned under `NAZR_LOG_RETENTION`.
- Dumps, snapshots, process logs and the browser's storage (section 11).

## 9. Purging a key

`PurgeKey(ctx, keyID, PurgeOptions) (DeletionResult, error)` in `store/deletion.go` deletes all visitor-linked data of one key and keeps the `api_keys` row.

1. Events and widget reports of the key, in batches of 10 000 (`events_key_created_idx`, `widget_reports_key_nonce_idx`). Client logs with that `api_key_id`, by a scan; logs stored without a key cannot be attributed and stay until `NAZR_LOG_RETENTION` removes them.
2. Frame visitors of the key in batches of 10 000; their hashes go by cascade. This uses the new index `widget_visitors_api_key_idx` (section 14); today `widget_visitors` has no index on `api_key_id`.
3. Thumbmark rows of the key, as in section 7.4 step 2 with no time condition, walking `visitor_thumbmarks_lookup_idx`. A pair shared by many visitors is deleted in sub-batches of 5000 rows under its one lock. This empties the key's `thumbmark_counts`.
4. Page visitors of the key that have no thumbmark row, as in section 7.4 step 3 with no time condition, by `visitors_api_key_idx`, waiting for a locked row instead of skipping it. `visitor_count` goes down by what was deleted.
5. One audit row with kind `key_purge`.

- The key may be live. Rows created while the purge runs are deleted if a later batch sees them and stay otherwise; the counts stay right either way. To purge to empty, revoke the key first and wait two minutes: no code invalidates the key cache on a revoke, an entry lives 60 seconds in a process, and with Redis a process can copy an entry that another wrote up to 60 seconds earlier (`internal/auth/middleware.go`, `resolve`; `cmd/nazr/serve.go`, `NewKeyCache`).
- A single `DELETE FROM api_keys` would do the same through the cascades of section 5.2, in one transaction over every row of the key, and would leave the client logs behind with a null key. It is not used.
- `--delete-key` (section 20.2 decision 7) also deletes the `api_keys` row at the end. It is refused unless the key was revoked at least two minutes ago, for the reason above.

## 10. Command-line and admin surface

### 10.1 Commands

Added to `usage` and `run` in `apps/api/cmd/nazr/main.go`, implemented in a new `apps/api/cmd/nazr/visitors.go` and in `keys.go`.

```text
nazr visitors delete --key <key-id>
     (--visitor <id> | --thumbmark <hash> | --frame-visitor <id> | --device-hash <hash>)
     [--max-visitors <n>] [--follow-nonce] [--dry-run] [--json]
nazr keys purge <key-id> [--delete-key] [--dry-run] [--json]
nazr retention run [--dry-run]
```

- Exactly one selector. A value of `-` is read from standard input, so that the identifier need not appear in the shell history or the process list.
- Output: the count per table, `linked`, and the audit id. `--json` prints the object of section 10.2.
- Exit status: `0` done, including when nothing matched; `1` on an error; `2` on a usage error; `3` when the `max_visitors` guard refused.
- These commands take as long as the data needs. They do not use the 10-second timeout of `keysCmd` (`cmd/nazr/keys.go`); they stop on an interrupt and can be run again.
- They fail before deleting anything when the schema is older than migration `00008`, for example when `NAZR_AUTO_MIGRATE` is `false` and `nazr migrate` has not been run.
- Like the other commands, they load the configuration from the environment and need `NAZR_DATABASE_URL`. They run in the container: `docker compose exec api /nazr visitors delete …`.

### 10.2 Admin route

Whether this route exists is section 20.2 decision 3. The baseline is that it does, for one visitor only.

`POST /admin/keys/{id}/deletions`, behind `auth.AdminMiddleware` like the other admin routes (`server/server.go`), with the route label `admin`.

```json
{
  "selector": { "kind": "visitor", "value": "01KDZ3M8Q2X7W5T9R4B6N0PCAV" },
  "max_visitors": 1,
  "follow_nonce": false,
  "dry_run": false
}
```

`kind` is `visitor`, `thumbmark`, `frame_visitor` or `device_hash`. Only `selector` is required.

```json
{
  "deletion_id": "01KDZ3QH5S8E1Y2D7G9J4KXMTB",
  "dry_run": false,
  "complete": true,
  "matched": true,
  "deleted": {
    "visitors": 1, "visitor_thumbmarks": 2, "events": 41,
    "widget_visitors": 0, "widget_visitor_hashes": 0, "widget_reports": 0,
    "client_logs": 0
  },
  "linked": { "page_visitors": 0, "frame_visitors": 1 }
}
```

- `200` for a completed deletion, a dry run and a selector that matched nothing (`matched: false`, zero counts, no `deletion_id`). Deleting twice is not an error.
- `400 bad_request` for a malformed body, kind or value. `404 not_found` for a key id that is not a UUID or names no key. `409 too_many_visitors`, a new error code, with `"matched_visitors": <n>` when the guard refused. `503 store_unavailable` on a store error.
- **The identifier travels in the body, never in the path or the query.** A path such as `/admin/keys/{id}/visitors/{visitor}` would put the deleted identifier into every access log between the caller and nazr.
- **Time budget.** The server's write timeout is 30 seconds (`cmd/nazr/serve.go`). The handler works for at most 20 seconds. If the procedure of section 8.4 has not reached its audit row by then, it answers `200` with `"complete": false`, the counts so far and no `deletion_id`. The caller repeats the same request until `complete` is true; section 8.4 says why a repeat finds what is left.
- `nazr keys purge` and `nazr retention run` have no route. A purge runs for as long as the key has data.
- The admin token is one bearer value that already creates and revokes keys. This route adds the power to delete visitor data to it. `docs/protocol.md` says so.

## 11. After a deletion

### 11.1 The next visit

- **Page:** the browser still sends its stored `visitorId`. It names nothing, so `Resolve` ignores it. The thumbmark matches no `visitor_thumbmarks` row. A new visitor is created with a new ULID, and the response has `visitor.isNew: true`, `firstSeen` equal to now and the new `visitorId`. The client overwrites its stored id with the new one (`packages/thumbmark/src/functions/api.ts`).
- **Frame:** the frame still sends its ticket. It verifies, and names a visitor that no longer exists, so `chooseWidgetVisitor` moves on. The device hash matches no row. A new frame visitor is created and the token carries a new `vid` with `vsrc: "new"`, and a new ticket.
- **An id is never reused.** Both resolvers only adopt a row that exists, and new rows get a fresh ULID, so a stale id or ticket cannot bring a deleted visitor back.
- **Nothing links the new visitor to the deleted one** inside nazr. The thumbmark and the device hash are the same values as before, because they are computed from the browser. A consumer that stored the old thumbmark can still recognise the device; that is the consumer's data.
- **The browser's storage is not reached.** The page visitor id and the cached response stay in the host origin's `localStorage` until the next `/thumbmark` response replaces them. Clearing them is the host page's code.
- Deletion is not opt-out. The browser is recorded again from its next visit. The docs say this in these words.

### 11.2 Signed widget tokens already issued

- A token is not stored and cannot be recalled. Offline verification with the JWKS keeps accepting a token of a deleted frame visitor, with its `fp` and `vid`, until its `exp`: at most `NAZR_WIDGET_TOKEN_TTL`, default 5 minutes and never more than one hour (`internal/config/config.go`, `Validate`).
- Siteverify refuses it at once. Its report row is gone, so `MarkWidgetVerified` returns `ErrNotFound` and the answer is `invalid-token` (`server/siteverify.go`). The same holds for a token whose report was pruned by age, which is today's behaviour.
- An interactive offer for a deleted report fails the same way in `UpgradeWidgetReport` (`store/widget.go`).
- A token whose report stays but whose page event was deleted verifies as before, with `correlation.matched: false`.
- No revocation list is added. The exposure is bounded by the token lifetime.

### 11.3 Continuity tickets already issued

- A ticket for a deleted visitor stays valid as a signature until its `exp`, the issue time plus `NAZR_VISITOR_MATCH_WINDOW`. It names a visitor that does not exist and is therefore ignored (section 11.1). It is replaced in the frame's storage by the next ticket.
- The ticket holds the deleted `vid` in the browser until then. nazr cannot remove it. It is never sent to the host page (`docs/widget.md`, "The continuity ticket").

### 11.4 Backups and logs

- A dump or snapshot taken before a deletion still holds the deleted rows. Restoring it brings them back, and brings back visitors that retention had pruned. `docs/operations.md` gains this, with the consequence: after a restore, the operator repeats every deletion made since the backup, from the operator's own record of requests. nazr's audit rows cannot serve for that: they are restored to their old state with everything else, and they hold no identifier.
- Backups age out under the operator's own schedule (`db_backup_retention_days`, 7 by default, in the Terraform module, `docs/operations.md`).
- Process logs hold request ids, which are event ids. After the event is deleted the id names nothing.

## 12. Audit

A deletion on request leaves one row. Retention leaves none: it is covered by metrics and a log line.

```sql
CREATE TABLE deletion_log (
    id           char(26) PRIMARY KEY,   -- a ULID, returned as deletion_id
    api_key_id   uuid NULL,              -- no foreign key: the row outlives the key
    kind         text NOT NULL,          -- visitor | thumbmark | frame_visitor | device_hash | key_purge
    actor        text NOT NULL,          -- cli | admin
    follow_nonce boolean NOT NULL DEFAULT false,
    counts       jsonb NOT NULL,         -- the "deleted" object of section 10.2
    request_id   text NULL,              -- the admin request's X-Request-Id
    created_at   timestamptz NOT NULL
);
CREATE INDEX deletion_log_created_idx ON deletion_log (created_at);
```

- **The row holds no selector value**, no hash of it and no visitor id. It records that a deletion of a given kind ran under a given key at a given time and how many rows it removed.
- It is written as the last step, after the last batch, so it exists exactly when a run found nothing more to delete. A dry run, a refused request, a request that matched nothing and an interrupted run write none.
- The link from a person's request to the row is the `deletion_id`, which the operator stores in the system where the request was handled.
- `nazr serve` and the commands log one line, `visitor data deleted`, with the same fields and the `deletion_id`, and no identifier.
- The table has no retention. It holds no visitor-linked data.
- Whether a keyed hash of the deleted identifier should be kept is section 20.2 decision 4. The baseline is that it is not.

## 13. Metrics

Registered in the registry of `apps/api/internal/server/metrics.go`. The retention loop lives in `cmd/nazr`, so the server package exports one function for it to report a run.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `nazr_retention_runs_total` | counter | `result` | Retention runs in this replica: `ok`, `error`, or `skipped` when another replica held the lock. A run that stopped at its time budget is `ok` |
| `nazr_retention_deleted_rows_total` | counter | `table` | Rows deleted by retention: `events`, `widget_reports`, `client_logs`, `widget_visitors`, `visitors`, `visitor_thumbmarks` |
| `nazr_retention_last_success_timestamp_seconds` | gauge | none | Unix time of the last run that ended `ok` in this replica; `0` before the first |
| `nazr_retention_last_duration_seconds` | gauge | none | Duration of that run |
| `nazr_deletion_requests_total` | counter | `kind`, `result` | Admin deletion requests: `result` is `ok`, `dry_run`, `no_match`, `refused`, `incomplete` or `error` |
| `nazr_deletion_deleted_rows_total` | counter | `table` | Rows deleted by admin deletion requests |

- No label carries a key, an identifier or an address, as `docs/operations.md` promises for the existing metrics.
- Each label value is exported at zero from the start, as `storeErrorOps` is today.
- A deletion made with the command line runs in another process and is not in any replica's metrics. It is in `deletion_log` and in that process's output.
- With several replicas, only the one that held the lock moves the success timestamp. The alert in `docs/operations.md` is on the newest timestamp across replicas being older than three hours.

## 14. Migrations and rolling deploys

The newest migration in `apps/api/migrations/` is `00007_edge.sql`, so the next free number is `00008`. This change takes `00008` and `00009`. Two other specs name `00008` for parts outside their baselines ([2026-12-31-thumbmarkjs-upstream-sync-design.md](2026-12-31-thumbmarkjs-upstream-sync-design.md), and the JA4+ architecture spec for its Phase B); whichever change is built second is renumbered. `latestMigration` in `apps/api/internal/store/store_test.go` is 7 and moves with it.

**`00008_deletion.sql`**, in a transaction: `CREATE TABLE deletion_log` and its index (section 12). Nothing else.

**`00009_deletion_indexes.sql`**, with `-- +goose NO TRANSACTION`:

```sql
-- +goose NO TRANSACTION
-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS widget_visitors_api_key_idx;
CREATE INDEX CONCURRENTLY widget_visitors_api_key_idx ON widget_visitors (api_key_id);
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_visitor_idx;
CREATE INDEX CONCURRENTLY widget_reports_visitor_idx ON widget_reports (visitor_id) WHERE visitor_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_device_hash_idx;
CREATE INDEX CONCURRENTLY widget_reports_device_hash_idx ON widget_reports (api_key_id, device_hash) WHERE device_hash IS NOT NULL;
-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_device_hash_idx;
DROP INDEX CONCURRENTLY IF EXISTS widget_reports_visitor_idx;
DROP INDEX CONCURRENTLY IF EXISTS widget_visitors_api_key_idx;
```

- A plain `CREATE INDEX` blocks every insert, update and delete on the table until it is built; `CONCURRENTLY` does not, and cannot run in a transaction block (verified). goose runs a file with the `NO TRANSACTION` annotation statement by statement outside a transaction, on the connection that holds its session lock, and records the version after the last one (verified in the goose source).
- A concurrent build that is interrupted leaves an invalid index that is ignored by queries and still costs writes. `CREATE INDEX CONCURRENTLY IF NOT EXISTS` would skip it and leave it invalid; dropping it first and building again gives a valid index (all three tested, section 22.2). So the file drops each index before creating it.
- The two indexes on `widget_reports` are section 20.2 decision 8. Without them a deletion by frame visitor or device hash scans `widget_reports`.
- No index is added to `visitors`, `visitor_thumbmarks`, `events` or `client_logs`. The page side uses `events_visitor_idx`, `events_thumbmark_created_idx`, `events_nonce_idx`, `visitors_api_key_idx`, `visitor_thumbmarks_lookup_idx` and the primary keys, all of which exist.

Rolling deploy:

- Both migrations are additive. A replica on the previous version runs against the new schema unchanged: it never reads `deletion_log` or names the new indexes.
- `nazr serve` applies migrations before it listens when `NAZR_AUTO_MIGRATE` is `true`, the default (`docs/operations.md`). A replica that starts while another migrates waits for the migration lock for at most five minutes and then fails to start (`store/migrate.go`). On a large `widget_reports` the concurrent builds can take longer than that, and a health check that kills the migrating task during a build leaves the invalid index described above. The release notes and `docs/operations.md` say: on a large database, run `nazr migrate` as its own step before the new version is rolled out.
- While replicas of both versions run, the old ones insert events unconditionally and answer 503 where the new ones retry (section 8.5). Goal 4 therefore holds once every replica is on the new version. The docs say: switch on `NAZR_VISITOR_RETENTION` and run deletions after the rollout has finished. The counts stay exact during the rollout, because the old `RecordVisit` takes the same advisory lock.
- An old replica's retention loop keeps running `Prune` without the lock, which is safe.
- Rollback is a restore, as for every release (`docs/operations.md`).

## 15. Effect on the thumbmark hash and on wire formats

| Design element | Thumbmark hash, rules, stringify, fixtures | Wire format |
|---|---|---|
| `NAZR_VISITOR_RETENTION` and the sweep | None | No field changes. For a pruned visitor that returns: a new `visitorId`, `visitor.isNew: true`. `uniqueness.visitors_total` and `visitors_sharing` can go down, where today they only go up |
| Pruning of stale `visitor_thumbmarks` rows | None | `uniqueness.visitors_sharing` counts only visitors that showed the thumbmark within the retention time, so `uniqueness.score` can be higher than today |
| Pruning of stale hashes in `ResolveWidgetVisitor` | None. The device hash is computed as before | None. `vid` and `vsrc` resolve as before |
| Conditional `InsertEvent`, `FOR NO KEY UPDATE` in `RecordVisit` | None | None. The response is written whether or not the event was stored, as today |
| The retry in `Resolve` | None | A 503 becomes a 200 in one rare case |
| Deletion of a visitor or a key | None | New: `POST /admin/keys/{id}/deletions` and the error code `too_many_visitors`. Existing routes: the values of section 11.1; siteverify answers `invalid-token` for a token of a deleted report and `correlation.matched: false` when only the page event was deleted; the canvas-probe report and the widget summary of a key count fewer rows |
| `deletion_log`, the indexes, the retention lock | None | None |
| Metrics | None | Six new metric names on the metrics listener |
| Commands | None | Three new commands; no existing command changes |

No component key, option name, request field, response field, claim, challenge field or ticket field is added, removed or renamed. The stock `@thumbmarkjs/thumbmarkjs` client sees no difference.

## 16. Security and privacy

- **Authorisation.** Deletion needs the admin token or a shell in the container with the database URL. No visitor-facing route deletes anything, and no API key or verify secret can. A page cannot delete its own or another visitor.
- **Destructive and irreversible.** There is no undo (section 20.2 decision 2). The guard on shared values, the dry run and the audit row are the safety measures.
- **A deletion confirms nothing to the visitor.** The response goes to the operator. A request for an identifier that matches nothing answers like one that matched, with zero counts.
- **Load.** A deletion's batches and the sweep's chunks are short transactions. The only table scans are over `client_logs`, and over `widget_reports` if decision 8 goes against the indexes.
- **What stays after a deletion** is in sections 8.6 and 11, and the docs state it: backups, the browser's storage, a token until its `exp`, a ticket until its `exp`, and whatever the consumer stored.

Privacy-law framing, only as far as the design uses it. This document draws no legal conclusion and does not say who is a controller or a processor in a nazr deployment, or whether any identifier here is personal data in a given deployment.

- The GDPR's storage limitation principle, Article 5(1)(e), speaks of data "kept in a form which permits identification of data subjects for no longer than is necessary" (verified). Goal 1 gives the operator the setting to bound how long an unseen visitor is kept. It does not choose the duration.
- Article 17(1) gives a data subject "the right to obtain from the controller the erasure of personal data" "without undue delay" on the grounds it lists (verified). Goals 2 to 4 give the operator the means to carry out such a request against nazr's database. Whether a request must be granted is not nazr's question.
- Article 11(1) says that a controller whose purposes do not require identifying a data subject "shall not be obliged to maintain, acquire or process additional information" only in order to comply (verified). It is quoted because decision 4 is about keeping information for that purpose. The baseline against a tombstone rests on a design reason, not on this article: a tombstone is data about a deleted identifier that must itself be protected and expired.
- Other laws were not read for this document (section 22.4).

## 17. Testing

Go, store (`apps/api/internal/store`, with Postgres; `NAZR_TEST_REQUIRE_DB=1` in CI):

- **Sweep:** visitors and thumbmark rows older and newer than the cutoff across several pages and keys; `visitor_count` per key and `thumbmark_counts` afterwards equal a fresh count of the remaining rows; no count row is left for a thumbmark without a row; a zero cutoff deletes nothing; a stale thumbmark row of a visitor that stays is deleted and its count recomputed; a visitor locked by another transaction is skipped and deleted at the next run; a visitor refreshed during the run survives; a stale visitor that still has a thumbmark row is not deleted.
- **Concurrency:** the sweep, a loop of `Resolve` and `InsertEvent` calls and a loop of deletions on the same visitors and thumbmarks run together under `-race` with no deadlock and no error from `Resolve`; once all have stopped, every count equals a fresh count, with no further visit needed, and no event names a deleted visitor.
- **Frame hashes:** a returning ticket visitor keeps only the hashes of the window; resolution by `ticket`, `fp` and `new` is unchanged (the existing tests in `widget_visitors_test.go` pass unmodified).
- **Deletion, each selector:** exactly the rows of section 8.2 are gone and every row of another visitor and of another key is untouched; a visitor whose row was pruned is selected through its events, and a frame visitor through its reports; an unknown value matches nothing; a second run matches nothing; the guard refuses a shared thumbmark and a shared device hash and deletes nothing; a raised guard deletes all selected visitors; `dry_run` returns the counts the real run then returns and changes nothing; `follow_nonce` reaches the linked visitor and only that one; a visitor with more than 256 thumbmark rows is deleted.
- **Interruption:** a deletion stopped after each step of section 8.4 and run again with the same selector ends with no row of the selected visitors.
- **In flight:** a conditional `InsertEvent` for a deleted visitor stores nothing and returns no error; a deletion that starts while an insert's transaction is open ends with no event of the visitor; a visit that adds a thumbmark row between steps 4 and 5 makes the final transaction restart; `Resolve` with a body id whose visitor is deleted between lookup and record returns a new visitor.
- **Purge:** every table is empty for the key, `visitor_count` is 0, another key is untouched; `--delete-key` is refused for a live key and for one revoked less than two minutes ago.
- **Audit:** one row per completed deletion with the right kind, actor and counts; none for a dry run, a refusal, no match or an interrupted run; no column of the row contains the selector value.
- **Migrations:** `00008` and `00009` apply to a fresh database and to one left with an invalid index of the same name. The existing harness migrates a fresh database for every test, which also settles that goose's session lock and a `NO TRANSACTION` file work through `store.Migrate`.

Go, other:

- `config`: `NAZR_VISITOR_RETENTION` parses; a positive value below the match window fails `Validate`; `--print-config` shows it.
- `cmd/nazr`: `pruneCutoffs` with the new cutoff; the lock makes the second of two concurrent runs skip; usage errors and exit statuses of the three commands; a selector read from standard input.
- `server`: the route's status codes and bodies; that the route is 404 without an admin token; `complete: false` at the time budget and completion on a repeat; the metrics after a run, a deletion, a refusal. `routes_doc_test.go` compares the routes registered in `server.go` with the table in `docs/protocol.md`, so the new route fails it until the document has it.
- After a deletion: siteverify of a token whose report was deleted answers `invalid-token`; the token still verifies offline; the next report with the old ticket gets a new `vid` and `vsrc: "new"`; the next `/thumbmark` with the old `visitorId` gets a new one with `isNew: true`.

Measured, not asserted (the result goes into the pull request):

- `/thumbmark` throughput and latency with and without the conditional insert, against a `visitors` table of at least one million rows.
- The duration of one sweep pass over one million and ten million visitors with nothing to delete, and of a first run that deletes half of them; the longest wait of a `/thumbmark` request behind a thumbmark batch during that run.

End to end: `deploy/compose/smoke.sh` gains checks that create a visitor, delete it with `nazr visitors delete`, and see a new id on the next call. The check count stated in `CLAUDE.md` (29 today) changes with it. Demo e2e, client tests and fixtures are unaffected.

## 18. Documentation changes

- `docs/configuration.md`: `NAZR_VISITOR_RETENTION` in "Identity and storage" and in the printed example; the sentence on `NAZR_EVENT_RETENTION=0` and visitor ids; the three commands under "Subcommands".
- `docs/operations.md`: a new section "Retention and deletion" (what is pruned and when, the first run, a deletion step by step, repeating an interrupted one, what a deletion does not reach, the restore rule of section 11.4, `nazr migrate` before a rollout on a large database); the six metrics in the reference; one alert.
- `docs/protocol.md`: the route in both route tables, its body, its codes; the admin token's new power.
- `docs/widget.md`: what happens to a token and a ticket when their visitor is deleted; that `widget_reports` keeps `visitor_id` and `device_hash` until the report is pruned.
- `README.md`: one line on retention and deletion, with a link to `docs/operations.md`.
- `CLAUDE.md`: the command list in the architecture paragraph, and the smoke check count.
- `deploy/compose/.env.example`: the new variable, commented out. `deploy/compose/check-env-example.sh` fails until it is there. The Terraform module needs no change: the variable is set through `extra_env`.
- The parent spec is not edited. This document is the record.

## 19. Backward compatibility

With no new variable set and no new command run, these are the only differences from today:

1. One replica at a time runs the retention job, and it holds one pool connection while it runs. The result is the same.
2. `InsertEvent` takes a key-share lock on the visitor row and stores nothing for a visitor that no longer exists. No visitor is deleted in such a deployment, so every event is stored as before.
3. `RecordVisit` locks the visitor row `FOR NO KEY UPDATE` instead of `FOR UPDATE`. Two visits of one visitor are still serialized.
4. A frame visitor that returns loses its device hashes older than the match window. No resolution changes.
5. Six new metrics, one new table, three new indexes, three new commands and, under decision 3, one new admin route.

With `NAZR_VISITOR_RETENTION` set: a visitor unseen for that long gets a new id on return; `visitors_total` and `visitors_sharing` shrink to the visitors and thumbmarks seen within it; a `/thumbmark` request can wait for a thumbmark batch of the sweep; the first run deletes the backlog and cannot be undone except by a restore.

Existing tokens, tickets, API keys, verify secrets and signing keys are unaffected. No thumbmark changes.

## 20. Decisions

### 20.1 Made in this document

These are the author's calls. None was put to the owner, and the owner can overturn any of them.

1. Stale page visitors are found by a keyset sweep, not by an index on `last_seen` (section 6.1).
2. Thumbmark rows are deleted only under `RecordVisit`'s advisory lock, in a step before the visitor rows, so that the counts are exact (section 6.2). The cheaper unlocked recount was tested and left wrong counts.
3. Three changes on the request path: `InsertEvent` is conditional on its visitor, `RecordVisit` locks `FOR NO KEY UPDATE`, and `ResolveWidgetVisitor` deletes its visitor's stale hashes (sections 6.3, 7.6, 8.5). `Resolve` also retries once, on an error path only.
4. A deletion removes whole visitors, selects through events and reports as well as through the visitor tables, and guards a shared thumbmark or device hash with `max_visitors`, default 1 (section 8.2).
5. Frame visitors keep following `NAZR_VISITOR_MATCH_WINDOW` and get no setting (section 7.3).
6. Visitor retention deletes no event; events follow `NAZR_EVENT_RETENTION` only (section 7.3).
7. The identifier is sent in the request body, never in a path (section 10.2).
8. The audit row holds no identifier, and retention writes no audit row (section 12).
9. A positive `NAZR_VISITOR_RETENTION` below the match window is a start-up error (section 7.1).
10. Client logs are deleted by matching the thumbmark in their body, across keys for rows stored without one (section 8.2).

### 20.2 Open for the owner

Each has a baseline. The plan is written against the baselines and each is one small change to reverse.

1. **The default of `NAZR_VISITOR_RETENTION`.**
   - (a) `0`: page visitors are kept until the operator sets a value. No data is deleted on upgrade.
   - (b) Equal to `NAZR_VISITOR_MATCH_WINDOW` (720h): the shortest value the design allows. A visitor that returns after a month away gets a new id even though its browser kept the old one, which today it never does.
   - (c) Equal to `NAZR_EVENT_RETENTION` (2160h): a visitor is deleted when its last event is, so nothing about an unseen visitor outlives 90 days. With event retention off, visitors are kept too.
   - Under (b) and (c) the first start after the upgrade deletes every visitor older than the value, and the only way back is a restore.
   - **Baseline: (a)**, with the docs recommending that operators set a value. The reason is the anti-goal of section 3 and nothing else; (c) is the stronger default for privacy and is the one to choose if deleting on upgrade is acceptable with a release note.
2. **Hard delete only, or a soft delete first.** A soft delete would mark rows and remove them after a grace time, which allows an undo and means the data is still held while a request is reported as done. **Baseline: hard delete only.** The dry run and the guard take the place of the undo.
3. **An admin route, or the command line only.** The command needs a shell in the container. The route lets a consumer's backend carry out requests without one, and adds deletion to what the admin token can do. **Baseline: the route for one visitor (section 10.2), the command line for everything, and no route for a key purge.**
4. **A tombstone.** A keyed hash of each deleted identifier could be kept, for a limited time or for ever, to prove later that a given identifier was deleted, or to refuse to record it again. It is information about the deleted visitor kept after the deletion, it must itself be protected and expired, and it does not survive a restore any better than the rest of the database. **Baseline: none.** The audit row and the operator's own record carry the proof.
5. **Pruning `ua_ja4_observations`.** It grows by one row per distinct `(ja4, ua_family)` and is never pruned. It holds no visitor-linked data. Pruning rows not seen for some time would also drop pairs that classification reads (`UAJA4Families`). **Baseline: unchanged, and documented as an aggregate.**
6. **Whether a deletion follows the nonce link by default** (section 8.3). **Baseline: no.** The link is reported as a count and followed on request.
7. **`nazr keys purge --delete-key`.** It removes the key's row, which holds the label, prefix and origins, after the data. **Baseline: included, refused unless the key was revoked at least two minutes ago.**
8. **The two indexes on `widget_reports`** (section 14). They add two index writes to every widget report and make the visitor update of a report a non-HOT update. Without them a frame-side deletion scans the table. **Baseline: included.** `events` already has the equivalent index, `events_visitor_idx`.

## 21. Left to the builder, and left out

Left to the builder:

- Names of Go types, helper functions and test files beyond those given.
- The exact text of log lines, of command output and of the documentation.
- The value of the retention lock constant, within section 7.7.
- Whether the page sweep runs in every hourly run or less often, once its duration is measured.

Left out, each a possible later change:

- Deletion by client address, by `ip_hash`, by request id, by a token's `jti`, or by a `metadata` or `bind` value.
- A route or command that lists `deletion_log`. An operator reads the table.
- Deletion across all keys in one call.
- Changing `NAZR_STORE_IP` after the fact, that is, removing stored raw addresses from existing rows.
- An index on `client_logs` for the scan of section 8.2.
- A bound on the number of thumbmark rows one visitor can hold (section 5.4).

## 22. What was verified and what was not

### 22.1 Verified in a primary source on 2026-12-31

The PostgreSQL pages were the version 19 documentation.

- **Read Committed** (`https://www.postgresql.org/docs/current/transaction-iso.html`): `UPDATE`, `DELETE`, `SELECT FOR UPDATE` and `SELECT FOR SHARE` wait for a concurrent updater of a target row, ignore the row if it was deleted, and otherwise re-evaluate the `WHERE` clause against the updated version.
- **Row locks** (`https://www.postgresql.org/docs/current/explicit-locking.html`): `DELETE` takes `FOR UPDATE` on the row; `FOR KEY SHARE` conflicts only with `FOR UPDATE`; an `UPDATE` that changes no key column takes `FOR NO KEY UPDATE`, which does not block `FOR KEY SHARE`.
- **Advisory locks** (the same page): a session-level lock is held until released or until the session ends; advisory and regular locks share a memory pool sized by `max_locks_per_transaction` and `max_connections`.
- **HOT updates** (`https://www.postgresql.org/docs/current/storage-hot.html`): possible only when the update modifies no column referenced by an index of the table, summarizing indexes excepted.
- **`CREATE INDEX`** (`https://www.postgresql.org/docs/current/sql-createindex.html`): a plain build blocks writes; `CONCURRENTLY` does not and cannot run in a transaction block; a failed concurrent build leaves an invalid index that still costs writes, to be dropped and rebuilt.
- **goose v3.30.2**, the version in `apps/api/go.mod`, read in the module source (`provider_run.go`, `internal/sqlparser/parser.go`): the `-- +goose NO TRANSACTION` annotation makes `runIndividually` run each statement of an SQL file outside a transaction on the provider's locked connection and insert the version afterwards.
- **GDPR** (`https://eur-lex.europa.eu/legal-content/EN/TXT/HTML/?uri=CELEX:32016R0679`): the quoted words of Articles 5(1)(e), 11(1) and 17(1).

### 22.2 Verified by test on 2026-12-31

On a throwaway PostgreSQL 19.0 (the `postgres:19-alpine` image the Go tests use) with nazr's migrations `00001` to `00007` applied. These are tests of SQL, not of Go code that does not exist yet.

With two sessions:

- `INSERT … SELECT … FROM visitors WHERE id = … FOR KEY SHARE` inserts one row when the visitor exists and none when it does not.
- While that insert's transaction is open, a `SELECT … FOR UPDATE` of the visitor waits for it, and a delete of the visitor's events later in the deleting transaction removes the inserted event.
- While a transaction that deleted the visitor is open, the insert waits, and after the commit inserts nothing.
- While a transaction holds the visitor row `FOR UPDATE`, as `RecordVisit` does today, the insert waits for it. While it holds the row `FOR NO KEY UPDATE`, the insert does not wait, and a delete still does.
- `SELECT … FOR UPDATE SKIP LOCKED` leaves out a row another transaction holds.
- A `SELECT … FOR UPDATE` and a `DELETE`, each with `last_seen < …`, that wait for a transaction which refreshes `last_seen` return and delete nothing after it commits.
- A cancelled `CREATE INDEX CONCURRENTLY` leaves an invalid index; `CREATE INDEX CONCURRENTLY IF NOT EXISTS` then skips it and leaves it invalid; `DROP INDEX CONCURRENTLY IF EXISTS` followed by `CREATE INDEX CONCURRENTLY` gives a valid one.

With a model: the transactions of `RecordVisit`, `CreateVisitor`, the conditional insert, the sweep and a deletion by thumbmark written as PL/pgSQL functions and run by pgbench with up to 16 clients for 20 to 30 seconds a run, on 600 visitor ids and 40 thumbmarks, so that every thumbmark was shared and every visitor was visited continually. The model is not kept in the repository.

- **The first draft of this design** (thumbmark rows deleted after locking the visitor rows, stale rows deleted with no visitor lock, recount with no advisory lock):
  - One sweeper and 12 request clients, three runs: no deadlock, and count rows left wrong at rest in two of the three.
  - Several sweepers and deleters, two runs: 31 transactions failed with a deadlock. Every reported cycle was between the two kinds of thumbmark-row delete; none included a request.
  - The same with the stale-row delete changed to lock the visitor rows first, two runs: no deadlock, and 5 count rows wrong at rest, 3 of which counted one visitor for a thumbmark no visitor had.
- **The design of sections 7.4 and 8.4**, with several sweepers at once, which is harsher than section 7.7 allows. Five runs, 60 772 script runs: no deadlock, no failed transaction, every count equal to a fresh count at rest, `visitor_count` equal to the number of visitors, and, in the two runs without a sweep, no event of a deleted visitor. The final transaction restarted 202 to 830 times a run under this load.

### 22.3 Inferred

- That the lock order of section 7.4 cannot deadlock with `RecordVisit`, `CreateVisitor`, `ResolveWidgetVisitor` or a second deleter. It follows from the order in which each takes its locks, and the model test found none. The Go concurrency test of section 17 is the check on the real code.
- That the frame-side procedure of section 8.4 is exact. It follows from `ResolveWidgetVisitor` holding its visitor's row lock while it stamps the report. It was not modelled.
- That a key cache entry can outlive a revoke by up to two minutes with Redis (section 9). It follows from reading `resolve`; no test measures it.
- That a restart of the final transaction is rare outside the model's load.

### 22.4 Unverified

- The cost of the conditional insert on `/thumbmark`, the duration of a sweep pass on a large table, and how long a request waits behind a thumbmark batch. Section 17 names the measurements. If the sweep proves too slow, the fallback is the index of section 6.1 with its cost on the request path.
- How long the concurrent index builds take on a large `widget_reports`.
- That a deletion's event, report or frame visitor deletes never deadlock with `Prune`'s. Section 7.4 answers with a retry instead of a proof.
- GDPR Article 12(3) on the time to answer a request and Article 19 on notifying recipients were not read in full and the design does not rely on them. No other law (for example the CCPA, the UK GDPR or the ePrivacy Directive) was read.
- Whether any identifier in section 5.1 is personal data in a given deployment, and who holds which role under any law. This document takes no position.

### 22.5 Checked in nazr's code

Every statement in sections 2, 5, 8.5, 9, 10, 11 and 14 about what the code does today was read in the file named beside it, in the tree described at the top. Nothing was taken from the handoff notes or from memory of an earlier tree.
