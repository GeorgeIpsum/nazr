# Request Log Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Steps marked `- [x]` were carried out on 2026-12-31 in the working tree of `chore/serverless-backlog`. The build session did not commit, so the commit steps are unticked; the review of the same day committed the work in three commits (`feat(api)`, `feat(deploy)`, `docs(docs)`) and not one per task.

**Goal:** One structured `slog` line with the message `access` per request on the public listener, including the requests that are refused and the answers the mux writes itself, with no secret in it.

**Architecture:** `server.New` returns `requestID -> accessLog -> mux`. `accessLog` puts a mutable record in the request context and wraps the response writer; `route`, the `edge` middleware, `recoverer`, the auth middleware (through a new `OnKey` option) and three handlers fill the record; `auth.WriteError` hands the error code to the outermost writer through the `Unwrap` chain. The line is written in a deferred function when the handler returns.

**Tech Stack:** Go 1.26 (`apps/api`, standard library only: `log/slog`, `net/http`, `net/netip`), Docker Compose (`deploy/compose`).

**Spec:** `docs/superpowers/specs/2026-12-31-access-log-design.md`, approved by the owner on 2026-12-31 with every open decision at its recommended baseline (its section 13.1). Executors read it with this plan. Section numbers below refer to it.

## Global Constraints

- Never read, search or modify anything under `packages/jb`, and disregard console output about it.
- No file that git ignores or excludes under `docs/superpowers/` is read, quoted, named, staged or linked.
- No FoxIO-licensed method (any JA4+ method except JA4) is added in any form. JA4 itself is not on the line either (ruling 6).
- Out of scope, not touched: `packages/**`, `apps/demo/**`, `apps/api/internal/conn/**`, `apps/api/internal/fingerprint/**`, `apps/api/testdata/fixtures/**`, `apps/api/migrations/**`. `pnpm --filter @nazr/thumbmark fixtures` produces no diff. No response body, no stored row and no metric name, label or count changes.
- The one wire change: the mux's own answers (`307`, `400`, `405`) gain `X-Request-Id`.
- The log code never calls `conn.Holder.OrderFor` or `requestOrder`, and evaluates the edge check only for a request no `edge` middleware saw.
- Exact values from the spec:
  - Message `access`. Fields and their order: section 5.2.
  - Limits in bytes: `method` 16, `path` 256, `host` 255, `origin` 256, `user_agent` 512.
  - `NAZR_ACCESS_LOG` `all|errors|off`, default `all`. `NAZR_ACCESS_LOG_SKIP`, default `healthz,readyz`, `none` for an empty list. `NAZR_ACCESS_LOG_IP` `none|hash|truncated|raw`, default `hash`. `NAZR_ACCESS_LOG_UA` `none|family|raw`, default `family`. `NAZR_ACCESS_LOG_SAMPLE_RATE` 0 to 1, default `1`.
  - Truncated address: 24 bits of IPv4, 48 bits of IPv6.
  - Level: `WARN` for status 500 and above or a panic, else `INFO`.
  - Compose: `json-file`, `max-size: 20m`, `max-file: 5`.
- Go commands need `-tags http2legacy`. Go tests that need Postgres: port 5432 on the build machine belongs to another project. Start a throwaway `postgres:19.0-alpine` on a free high port, pass `NAZR_TEST_DATABASE_URL`, run with `NAZR_TEST_REQUIRE_DB=1`, and remove the container afterwards.
- Every Go task ends with `pnpm --filter @nazr/api lint` exiting 0. No Go dependency is added.
- Commits: `type(scope): subject`, type one of `feat`, `fix`, `chore`, `docs`, `test`; scope one of `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. No attribution lines. **No task pushes, tags or creates a release.**

## Review Focus

Conditions most likely to be wrong, most likely first. Each has a test in the task named.

1. **A secret in a line.** The key in `x-api-key` or in the frame URL's `k`, the admin token, the edge secret, the verify secret in a siteverify body, a query string, a `Referer`. Expected: none of the values appears, in either user-agent form. (Task 3, `TestAccessLogHoldsNoSecret`; Task 6, the real run)
2. **Single-use state consumed twice.** The queued header order and the edge check. Expected: a routed request after an unrouted one on the same connection still gets its order; `nazr_edge_requests_total` rises by one per routed request and by none for an unrouted one. (Task 3, `TestAccessLogLeavesOrderAndEdge`, `TestAccessLogHTTP2`)
3. **A client-chosen value that splits a line.** A path, host, origin or user agent with a newline, a quote, an escape character or invalid UTF-8. Expected: one parseable line, in both formats. (Task 3, `TestAccessLogHostileValues`)
4. **The response writer wrapper.** `http.ResponseController.Flush`, `SetWriteDeadline` and `EnableFullDuplex` behind three wrappers; `Flush` over a writer that cannot flush still returns `http.ErrNotSupported`. (Task 3, `TestAccessLogWriter`)
5. **A panic.** Before and after the status is written, and `http.ErrAbortHandler`, which must be re-raised. (Task 3, `TestAccessLogPanics`)
6. **The log off.** No middleware, no record, no wrapper, and `X-Request-Id` still on every response. (Task 3, `TestAccessLogModes`)

## File Structure

| File | Responsibility after this plan |
|---|---|
| `apps/api/internal/config/config.go` | The five `NAZR_ACCESS_LOG*` fields, their validation, `AccessLogRoutes`, `AccessLogUnrouted`, `AccessLogSkipNone`. |
| `apps/api/internal/auth/middleware.go` | `MiddlewareOptions.OnKey` and `.Logger`; `WriteError` notes the error code on the first writer of the `Unwrap` chain that takes it. |
| `apps/api/internal/server/accesslog.go` (new) | The record and its setters, `accessLog`, `accessWriter`, the counting body, the address and user-agent forms, truncation, sampling, level. |
| `apps/api/internal/server/server.go` | `New` wraps the mux with `requestID` and `accessLog`; `route` names the route and no longer sets the id; `recoverer` marks a panic. |
| `apps/api/internal/server/metrics.go` | `statusRecorder` has `Flush` and `FlushError`. |
| `apps/api/internal/server/edge.go` | The `edge` middleware stores its result on the record. |
| `apps/api/internal/server/widget.go`, `siteverify.go`, `log.go` | Name the key as soon as it is resolved. |
| `apps/api/cmd/nazr/serve.go` | `logAccessLogNotices`: the warning for `NAZR_STORE_IP=hash` with `NAZR_ACCESS_LOG_IP=raw`. |
| `deploy/compose/.env.example`, `docker-compose.yml`, `smoke.sh` | Five commented lines; `logging` options for `api`; one smoke check (42 in all). |
| `docs/` | Section 9 of the spec. |

---

### Task 1: Settings

**Files:**
- Modify: `apps/api/internal/config/config.go`, `deploy/compose/.env.example`
- Test: `apps/api/internal/config/config_test.go`, `apps/api/cmd/nazr/serve_test.go`

**Interfaces:**
- Produces: `Config.AccessLog, AccessLogIP, AccessLogUA string`, `Config.AccessLogSkip []string`, `Config.AccessLogSampleRate float64`; `config.AccessLogRoutes []string`; `const config.AccessLogUnrouted = "unrouted"`, `config.AccessLogSkipNone = "none"`.

- [x] **Step 1: Write the failing tests.** In `config_test.go`: `TestAccessLogDefaults` (the five defaults, `Redacted` prints them, an empty skip value gives the default), `TestAccessLogSkipList` (`none` in any case gives an empty list; every name of `AccessLogRoutes` validates), `TestAccessLogInvalidValues` (each unknown value, `none` beside another name, a wrong-case or unknown route name, a rate of `1.01`, `-0.1` and `NaN`, each naming its variable). In `serve_test.go`: `TestServePrintConfig` expects the five variables with their defaults.
- [x] **Step 2: Run them and see them fail.** `go test -tags http2legacy ./internal/config ./cmd/nazr` from `apps/api`: compile errors for the new names.
- [x] **Step 3: Implement.** The five fields after `LogFormat`; `Load` turns a skip list of exactly `none` into nil; `Validate` checks the three enumerations, each skip name against `AccessLogRoutes`, and the rate with a form that also refuses NaN.
- [x] **Step 4: `.env.example`.** Five commented lines after `NAZR_LOG_FORMAT`. `TestEnvExampleListsEveryVariable` and `bash deploy/compose/check-env-example.sh` fail without them.
- [x] **Step 5: Run.** `go test -tags http2legacy ./internal/config ./cmd/nazr && bash ../../deploy/compose/check-env-example.sh`. Expected: PASS, and `ok - .env.example lists all 68 variables`.
- [ ] **Step 6: Commit.** `feat(api): request log settings`

### Task 2: The auth middleware tells its caller the key and the error code

**Files:**
- Modify: `apps/api/internal/auth/middleware.go`
- Test: `apps/api/internal/auth/accesslog_test.go` (new)

**Interfaces:**
- Produces: `MiddlewareOptions.OnKey func(r *http.Request, key *store.APIKey)`, called once after a lookup that found a key and before the revocation, origin and rate checks; `MiddlewareOptions.Logger *slog.Logger` for the three middleware lines, each with `request_id` from the `X-Request-Id` response header; `WriteError` calls `NoteErrorCode(code string)` on the first writer of the `Unwrap` chain that has it.
- Unchanged: the signatures of `Middleware`, `MiddlewareOpts` and `WriteError`.

- [x] **Step 1: Write the failing tests.** `TestWriteErrorNotesTheCode` (through two `Unwrap`-only wrappers to the first noting writer and no further; a plain writer, a writer that unwraps to itself and one that unwraps to nil are harmless), `TestMiddlewareOnKey` (called once for an allowed, a revoked, an origin-refused and a rate-limited key; never for an unknown, malformed or missing key or a failed lookup), `TestMiddlewareLogger` (the three lines in the given logger with the request id; no `request_id` without the header; the default logger without the option).
- [x] **Step 2: Implement**, then `go test -tags http2legacy -race ./internal/auth`. Expected: PASS.
- [ ] **Step 3: Commit.** `feat(api): auth middleware reports the resolved key and the error code`

### Task 3: The request log

**Files:**
- Create: `apps/api/internal/server/accesslog.go`, `apps/api/internal/server/accesslog_test.go`
- Modify: `apps/api/internal/server/server.go`, `metrics.go`, `edge.go`, `widget.go`, `siteverify.go`, `log.go`

**Interfaces:**
- Consumes: Task 1's settings and names; Task 2's `OnKey`, `Logger` and `NoteErrorCode`.
- Produces (unexported): `accessRecord`, `accessFrom`, `noteRoute`, `noteEdge`, `notePanic`, `noteKey`, `accessWriter`, `(*server).accessLog`, `accessLogOn`, `cutUTF8`; `(*statusRecorder).Flush` and `.FlushError`.

- [x] **Step 1: Write the failing tests** in `accesslog_test.go`, one per bullet of section 8:
  - `TestAccessLogThumbmarkLine`: every field of 5.2 and no other; `request_id` equals the stored event's id and the response header; `client_ip_hash` equals the stored `ip_hash`.
  - `TestAccessLogRoutedLines`, `TestAccessLogSkipList`: preflight, unknown path, wrong method, `/metrics` on the public listener, admin without a token, root; the default skip list and `none`.
  - `TestAccessLogUnrouted`: `POST //thumbmark?…` (307), `GET /healthz/.` (307), `GET *` (400), `CONNECT host:443` (405), with the log on and off: `X-Request-Id` both times, `route` `unrouted`, the address, no query, no `nazr_requests_total` increment.
  - `TestAccessLogRefusals`, `TestAccessLogSiteverifyKey`, `TestAccessLogKeyFromHandlers`: every row of the table in 5.8 down to the admin row, with `status`, `error` and the presence of `key_id`.
  - `TestAccessLogHoldsNoSecret`: Review Focus 1, over seven routes and both user-agent forms.
  - `TestAccessLogAddressForms`, `TestAccessLogProxiedAddress`, `TestAccessLogUserAgentForms`.
  - `TestAccessLogHostileValues`, `TestCutUTF8`: Review Focus 3, in the JSON and the text format.
  - `TestAccessLogPanics`, `TestAccessLogClientAbort`: Review Focus 5.
  - `TestAccessLogWriter`: Review Focus 4, over a real `httptest.Server`; `bytes_in`, `bytes_out`, `http.ServeContent`; the first of two statuses and of two error codes is kept.
  - `TestAccessLogFlushSendsTheStatus`, `TestAccessLogHijackThroughTheChain` (added by the review): a flush before any status makes `200` the line's status, with a later `500` and with a later panic, and not over a writer that cannot flush; `http.ResponseController.Hijack` works behind the three wrappers.
  - `TestAccessLogHTTP2`: a server behind `conn.Listen` and `conn.ConfigureServer` with a real HTTP/2 client. One line per stream with `proto` `HTTP/2.0`; the responses still carry the `h2` fingerprint, the JA4 and the header order.
  - `TestAccessLogLeavesOrderAndEdge`: Review Focus 2.
  - `TestAccessLogModes`, `TestAccessLogSampling`, `TestAccessLogLevel`: Review Focus 6; `errors`; rates 1, 0.5 and 0 with an injected `Rand` that is not called for a failure or a skipped route; no record below the logger's level reaches the handler, and the edge check of an unrouted request is not evaluated for a dropped line.
  - `TestAccessLogAgreesWithRequestMetric`: after 22 mixed requests the lines per `(route, status)` equal the increase of `nazr_requests_total`.
  - `TestAccessLogRouteNames`: the names passed to `s.route` in `server.go` plus `unrouted` equal `config.AccessLogRoutes`.
  - `TestAuthLinesUseTheServerLogger`: a failed key touch and a failed lookup are JSON lines of the server's logger with the request id.
- [x] **Step 2: Run them and see them fail.** `go test -tags http2legacy ./internal/server -run 'AccessLog|CutUTF8|AuthLines'`: compile errors.
- [x] **Step 3: Implement `accesslog.go`** as sections 5.1 to 5.11 describe. The deferred function recovers, decides (skip list, mode, sample draw), writes and re-raises. `writeAccess` returns before building anything when `Logger.Enabled` is false.
- [x] **Step 4: Wire it.** `server.go`: both auth middlewares get `OnKey: noteKey, Logger: d.Logger`; `New` returns `s.requestID(s.accessLog(mux))`, or `s.requestID(mux)` when the log is off; `route` calls `noteRoute` and drops `requestID`; `recoverer` calls `notePanic` before it writes. `edge.go`: `noteEdge`. `metrics.go`: `Flush` and `FlushError`. `widget.go`, `siteverify.go`, `log.go`: `noteKey` directly after the lookup.
- [x] **Step 5: Run.** `NAZR_TEST_REQUIRE_DB=1 NAZR_TEST_DATABASE_URL=… go test -tags http2legacy -race ./... && pnpm --filter @nazr/api lint`. Expected: PASS for every package, the existing server tests included; lint exits 0.
- [ ] **Step 6: Commit.** `feat(api): one structured log line per request`

### Task 4: Start-up notice

**Files:**
- Modify: `apps/api/cmd/nazr/serve.go`
- Test: `apps/api/cmd/nazr/serve_test.go`

- [x] **Step 1: Failing test** `TestAccessLogNotices`: one `WARN` line for `NAZR_STORE_IP=hash` with `NAZR_ACCESS_LOG_IP=raw`; none for either alone, for `truncated`, or with `NAZR_ACCESS_LOG=off`.
- [x] **Step 2: Implement** `logAccessLogNotices`, called in `runServer` after `logProxyNotices`. Run `go test -tags http2legacy ./cmd/nazr`. Expected: PASS.
- [ ] **Step 3: Commit.** `feat(api): warn when the request log holds addresses the database does not`

### Task 5: Compose and documents

**Files:**
- Modify: `deploy/compose/docker-compose.yml`, `deploy/compose/smoke.sh`, `docs/protocol.md`, `docs/configuration.md`, `docs/operations.md`, `docs/widget.md`, `docs/deploy-compose.md`, `docs/deploy-aws.md`, `docs/deploy-sst.md`, `CONTRIBUTING.md`, `CLAUDE.md`, `docs/superpowers/specs/2026-12-31-access-log-design.md`

- [x] **Step 1: Compose.** `logging` for the `api` service (`json-file`, `20m`, `5`). `smoke.sh`: in the base pass, find the access line of the first `/thumbmark` request in the API logs by its `requestId`. Run `bash -n deploy/compose/smoke.sh && docker compose -f deploy/compose/docker-compose.yml config`. Expected: both exit 0 and the rendered `api` service has the `logging` block.
- [x] **Step 2: `docs/protocol.md`.** Remove the deviation bullet "There is no per-request access log". Give "Every response carries an `X-Request-Id` header" its two exceptions. Add the mux's own answers to the routes section and to the "wrong method" deviation bullet. `TestRoutesAreDocumented` still passes.
- [x] **Step 3: `docs/configuration.md`.** Five rows after `NAZR_LOG_FORMAT`, the five lines in the reference output (sorted before `NAZR_ACME_DIR`), the invalid values in the opening paragraph, the sentence at `NAZR_LOG_RETENTION`.
- [x] **Step 4: `docs/operations.md`.** The section "Logs" with everything section 9 lists, and the row in "What holds state".
- [x] **Step 5: `docs/widget.md`**, the two sentences; the three deploy pages; `CONTRIBUTING.md` and `docs/deploy-compose.md`, 41 to 42 checks.
- [ ] **Step 6: `CLAUDE.md`.** In the commands block, `runs 41 checks` becomes `runs 42 checks`. In the connection-capture section, after the sentence that ends "(`internal/config`, documented in `docs/configuration.md`).", add: "The server writes one `slog` line with the message `access` per request on the public listener (`internal/server/accesslog.go`, settings `NAZR_ACCESS_LOG*`, documented in `docs/operations.md`); it never logs a query string, a header other than `Host`, `Origin` and, by setting, `User-Agent`, or a body." This file is the project's instructions to agents, so the owner makes or approves this edit.
- [x] **Step 7: The spec.** Status line, section 13 with the nine rulings, and the corrections the build found (its section 15.5).
- [ ] **Step 8: Commit.** `feat(deploy): bound the compose API log and smoke-check the request log`, then `docs(docs): request log reference, plan and approved spec`

### Task 6: Verification

- [x] **Step 1: The whole suite and the build**

```bash
cd apps/api
NAZR_TEST_REQUIRE_DB=1 NAZR_TEST_DATABASE_URL='postgres://…@127.0.0.1:<port>/…?sslmode=disable' go test -tags http2legacy -race ./...
cd ../.. && pnpm --filter @nazr/api lint && pnpm --filter @nazr/api build && pnpm lint:biome
```
Expected: every command exits 0. Output about `packages/jb` is disregarded.

- [x] **Step 2: A real run.** Start `apps/api/bin/nazr serve` against the throwaway Postgres twice: `NAZR_TLS_MODE=plain`, and `NAZR_TLS_MODE=terminate` with a self-signed certificate. With `curl`, send a `/thumbmark` that succeeds, a siteverify with an unknown secret (401), a `/thumbmark` without a key (403), an unknown path with a query string (404), a second request on a key created with `--rate 1` (429), `POST //thumbmark` with `--path-as-is` (307), `--request-target '*'` (400), `-X CONNECT --request-target host:443` (405), a frame request with `?k=<key>&b=<value>`, and an upload that stops in the middle of its body. In `terminate` mode use `--http2`. Expected: one `access` line each, `proto` `HTTP/2.0` in `terminate` mode, `aborted` true for the stopped upload in `plain` mode (over HTTP/2 the line usually has no `aborted`: spec 5.8), `route` `unrouted` for the three mux answers, no line for `OPTIONS *`; `grep -cF` for each key, the verify secret, the admin token, the salt, `?` and `k=` in the log prints 0.
- [x] **Step 3: The compose smoke test.** `pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api sync-widget`, `docker compose -f deploy/compose/docker-compose.yml up -d --build`, `pnpm smoke:compose`. Expected: `RESULT: PASS (42 checks)`. It needs ports 80, 443, 8080 and 9090 free. The build session did not run it; the review did, on 2026-12-31, and got that result.
- [x] **Step 4: Invariants.** `git status --short -- apps/api/internal/conn apps/api/internal/fingerprint apps/api/migrations apps/api/go.mod apps/api/go.sum` prints nothing. Expected: no change under any of them.
- [ ] **Step 5: Report** what passed with the command output, and the owner's steps below.

## After this plan (owner's steps, not tasks)

- Push; nothing is pushed by this plan or by the review that committed it.
- The `CLAUDE.md` edit of Task 5, Step 6. Until it is made, `CLAUDE.md` says 41 smoke checks.
- Release notes for the version that ships this: the request log is on by default, it adds one line per request to standard error, `NAZR_ACCESS_LOG=off` restores the previous output, and the three auth middleware lines are now in the configured format. The repository has no changelog file to put this in.
- Set `NAZR_IP_HASH_SALT` on deployments that keep `NAZR_ACCESS_LOG_IP=hash`.

## Self-Review

- **Spec coverage:** 5.1 Task 3; 5.2 and 5.3 Task 3; 5.4 and 5.5 Tasks 2, 3; 5.6 Task 3; 5.7 Task 3 (`TestAccessLogHTTP2`) and Task 6; 5.8 Tasks 3, 6; 5.9 Tasks 3, 4; 5.10 Tasks 1, 3; 5.11 Task 3; 5.12 Task 5 (compose) and the documents; 6 and 7 Tasks 3, 5; 8 Tasks 1 to 4; 9 Task 5; 10 Task 3, Step 5; 13.1 rulings 1 to 4 Task 1, 5 Task 3, 6 nothing added, 7 Task 3 (`TestAccessLogUnrouted` asserts no increment), 8 Task 2, 9 Task 5.
- **Departures from the spec, stated in its section 15.5:** `aborted` under HTTP/1.1 is also set when a body read fails; a missing `User-Agent` gives `ua_family` `other` and no `user_agent`; a rate of 0 draws nothing; the start-up warning is silent with the log off; the `Unwrap` walk is bounded.
- **Left as the spec's section 14 allows:** `recoverer`, `withMetrics` and `accessLog` keep one recorder each; the record is not pooled; `duration_ms` is microseconds divided by 1000; an invalid UTF-8 value is cut at the byte limit and escaped by `slog`.
- **Not covered by a test:** a request cut off by shutdown; the HTTP/2 `WriteTimeout` reset; the mux's `400` and `405` over HTTP/2.
- **Found by the review, stated in the spec's section 15.5:** `statusRecorder.FlushError` records the `200` a flush sends; over HTTP/2 a client that leaves in the middle of a body usually gives no `aborted`, and a `HEAD` answered with more than 4 KiB gives `aborted` true. The last two are limits of the detection and were documented, not changed.
