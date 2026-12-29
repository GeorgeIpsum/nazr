# Device Proof Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the widget token name the device it vouches for (`fp`, `vid`, `vsrc`), let a host bind a token to its own request (`bind`), and give hosts `getDeviceProof()`, a function that returns a fingerprint plus that token.

**Architecture:** The frame's report is hashed a second time without the `ip` component; that device hash is the `fp` claim and the key of a new, separate namespace of frame visitors, resolved only when a token is issued. A server-signed continuity ticket, kept in the frame's own storage, carries the visitor id across a change of `fp`. The host's bound value enters through the frame URL into the HMAC-signed challenge. A new ES module in `@nazr/widget` mounts a hidden frame per call and resolves once, with an optional host fallback.

**Tech Stack:** Go 1.26 (`apps/api`, standard library, pgx, goose), TypeScript (`packages/widget`: esbuild, Vitest with jsdom; `apps/demo`: Vite, Playwright, `jose`), pnpm and Turborepo.

**Spec:** `docs/superpowers/specs/2026-12-29-device-proof-design.md`. Executors read it with this plan. Section numbers below refer to it.

## Global Constraints

- Never read, search or modify anything under `packages/jb`, and disregard console output about it.
- No file that git ignores or excludes under `docs/superpowers/` is read, quoted, named, staged or linked (`git check-ignore -q <path>` exits 0 for it). No tracked file names a consumer of nazr, says who one is, or records the owner's licensing or business positions.
- No FoxIO-licensed method (any JA4+ method except JA4) is added in any form.
- Out of scope, not touched: `packages/thumbmark/src/**`, `apps/api/internal/fingerprint/**`, `apps/api/internal/jsnum/**`, `apps/api/testdata/fixtures/**`, `apps/api/internal/classify/**`. `pnpm --filter @nazr/thumbmark fixtures` produces no diff after every task. `widget_reports.thumbmark` keeps its value for the same input.
- Nothing in this plan reads or writes `visitors`, `visitor_thumbmarks`, `thumbmark_counts` or `api_keys.visitor_count`.
- The script-tag loader's behaviour does not change. `packages/widget/src/loader.ts` and `packages/widget/src/loader.test.ts` are not edited.
- Existing response fields, claims (`iss`, `aud`, `jti`, `iat`, `exp`, `hostname`, `verdict`), ES256, the token header and the JWKS routes are unchanged. Every new field and claim is optional.
- Exact values from the spec:
  - `fp`: `^[0-9a-f]{32}$`. `vid`: `^[0-9A-HJKMNP-TV-Z]{26}$`. `vsrc`: `ticket`, `fp` or `new`.
  - `bind`: `^[A-Za-z0-9._~-]{1,128}$`, frame URL parameter `b`.
  - Device hash stabilization: `private`, `iframe`, `vpn`.
  - Challenge length limit: 1024 bytes. Ticket length limit: 512 bytes. Token length limit: 1280 bytes.
  - Ticket MAC prefix: `nazr-ticket-v1:`. Ticket lifetime and visitor match window: `NAZR_VISITOR_MATCH_WINDOW`.
  - New variable: `NAZR_WIDGET_VISITOR_TICKET`, bool, default `true`.
  - Module defaults: `timeoutMs` 10000 clamped to 1000..60000; `fallbackTimeoutMs` 5000 clamped to 0..30000.
- Migration number: this plan takes `00006`. Migrations `00001` to `00005` are not edited.
- Commits: `type(scope): subject`, type one of `feat`, `fix`, `chore`, `docs`, `test`; scope one of `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. Commits are signed and local, on `main`. **No task pushes, tags or creates a release.**
- Go tests that need Postgres: port 5432 on the build machine belongs to another project and is left alone. Start a separate Postgres on another port and pass `NAZR_TEST_DATABASE_URL` (Go) and `NAZR_E2E_DATABASE_URL` (Playwright). Run Go store tests with `NAZR_TEST_REQUIRE_DB=1` so they fail instead of skipping.
- Go tooling can modify `go.work.sum`; restore it (`git checkout go.work.sum`) before every commit.
- Every Go task ends with `pnpm --filter @nazr/api lint` exiting 0. Every TypeScript task ends with `pnpm lint:biome` exiting 0.
- No Go dependency is added. The only npm change is `@nazr/widget` as a workspace dependency of `@nazr/demo`.

## Review Focus

Conditions the spec implies but does not test, most likely first. Each has a test in the task named.

1. **Rows written before the migration.** A report stored before `00006` (null `device_hash`, `bind`, `visitor_id`) is verified at siteverify or upgraded at `/widget/interact` during a deploy. Expected: it works as before, with the new fields absent. (Tasks 1, 5, 6)
2. **Garbage in the frame's storage.** `localStorage` throws, or holds a non-ticket, an oversized value or a ticket signed by a key that is no longer known. Expected: the report proceeds and resolution falls through to the `fp` match. (Tasks 2, 5, 7)
3. **`b` in unexpected shapes.** `?b=`, `b` given twice, a percent-encoded value that decodes to a forbidden character, 129 characters. Expected: `400` and no frame for each. (Task 4)
4. **Two `getDeviceProof` calls at once.** Expected: each resolves from its own frame's message and neither takes the other's. (Task 8)
5. **`getDeviceProof` called before `<body>` exists.** Expected: it still mounts the frame and resolves. (Task 8)

## File Structure

| File | Responsibility after this plan |
|---|---|
| `apps/api/migrations/00006_device_proof.sql` (new) | Frame visitor tables and the four `widget_reports` columns. |
| `apps/api/internal/store/widget.go` | `WidgetReport` carries the new columns; correlation returns the page event's identifiers. |
| `apps/api/internal/store/widget_visitors.go` (new) | `ResolveWidgetVisitor`: the one transaction of spec 5.4. |
| `apps/api/internal/store/retention.go` | Prunes frame visitors past the match window. |
| `apps/api/internal/widgettoken/jws.go`, `challenge.go` | New claims, the size ceiling, `bind` in the challenge, the 1024 limit, `ValidBind`. |
| `apps/api/internal/widgettoken/ticket.go` (new) | Mint and parse the continuity ticket. |
| `apps/api/internal/config/config.go` | `WidgetVisitorTicket`. |
| `apps/api/internal/server/widget.go`, `interact.go` | `b` on the frame route, the device hash, the new response fields, the claims. |
| `apps/api/internal/server/widget_visitor.go` (new) | Ticket handling and the call into the store, shared by report and interact. |
| `apps/api/internal/server/siteverify.go` | The new response fields. |
| `packages/widget/src/frame.ts`, `entries/frame.ts`, `frame.html` | Ticket storage; `fingerprint` and `visitorId` on messages. |
| `packages/widget/src/module/index.ts` (new) | `getDeviceProof`. Imports nothing outside `src/module/`. |
| `packages/widget/scripts/build.mjs`, `package.json`, `tsconfig.module.json` (new) | The ES module and its declarations in `lib/`. |
| `apps/demo/device-proof.html`, `src/device-proof.ts` (new), `e2e/device-proof*.spec.ts` (new), `e2e/widget-helpers.ts` (new) | The demo page and the Playwright proofs. |
| `docs/widget.md`, `docs/protocol.md`, `docs/configuration.md`, `packages/widget/README.md`, `CLAUDE.md` | Describe what the tasks add. |
| `docs/superpowers/plans/2026-12-25-ja4plus-phase-a-trusted-proxied-mode.md`, `docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md` | Phase A moves to migration `00007`. |

---

### Task 1: Migration `00006` and the store

**Files:**
- Create: `apps/api/migrations/00006_device_proof.sql`, `apps/api/internal/store/widget_visitors.go`, `apps/api/internal/store/widget_visitors_test.go`
- Modify: `apps/api/internal/store/widget.go`, `apps/api/internal/store/retention.go`, `apps/api/cmd/nazr/serve.go` (the `st.Prune` call)
- Test: `apps/api/internal/store/store_test.go`, `apps/api/internal/store/widget_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `store.WidgetReport` gains `DeviceHash, VisitorID, VisitorSource, Bind string`. Empty stores NULL; NULL reads as empty.
  - `store.WidgetCorrelation` gains `PageThumbmark, PageVisitorID string`, set only when `Matched`.
  - `type WidgetVisitorInput struct { KeyID, ReportID, DeviceHash, TicketVisitorID, NewID string; Since, Now time.Time }`
  - `type WidgetVisitor struct { ID, Source string }`, `Source` one of `ticket`, `fp`, `new`.
  - `func (s *Store) ResolveWidgetVisitor(ctx context.Context, in WidgetVisitorInput) (WidgetVisitor, error)`
  - `func (s *Store) Prune(ctx context.Context, eventsBefore, logsBefore, widgetVisitorsBefore time.Time, batch int) (int64, error)`

- [ ] **Step 1: Record the base and commit the design and plan**

Run: `git rev-parse --abbrev-ref HEAD && git rev-parse HEAD && git status --short && ls apps/api/migrations && git tag --list`
Expected: `main`; a hash, which is `BASE`; only the spec and this plan untracked; migrations `00001` to `00005`; the tags. Put `BASE` in the task report with this sentence: "The Phase 0 release must be tagged at `BASE` or an ancestor; tagging is the owner's step." Then:

```bash
git add docs/superpowers/specs/2026-12-29-device-proof-design.md docs/superpowers/plans/2026-12-29-device-proof.md
git commit -m "docs(docs): device proof design and plan"
```

- [ ] **Step 2: Write the failing tests**

In `store_test.go`: `latestMigration = 6`; add to `TestMigrateSchema`'s column list `{"widget_reports","device_hash"}`, `{"widget_reports","visitor_id"}`, `{"widget_reports","visitor_source"}`, `{"widget_reports","bind"}`, `{"widget_visitors","token_count"}`, `{"widget_visitor_hashes","device_hash"}`.

In `widget_test.go`:

- `TestWidgetReportDeviceColumns`: insert a report with `DeviceHash: "d1"`, `Bind: "b1"`; `MarkWidgetVerified` returns both. Insert one with all four empty; the returned row has all four empty and the columns are NULL in the table.
- `TestWidgetReportPreMigrationRow` (Review Focus 1): insert a row with raw SQL naming only the columns that existed before `00006`, verdict `inconclusive`; `UpgradeWidgetReport` to `interactive` and `MarkWidgetVerified` both succeed and return empty `DeviceHash`, `VisitorID`, `VisitorSource`, `Bind`.
- `TestWidgetCorrelationPageIdentifiers`: a report and an event sharing a nonce; `WidgetReportCorrelation` returns `PageThumbmark` and `PageVisitorID` equal to the event's `thumbmark` and `visitor_id`. With no event: `Matched` false and both empty.

In `widget_visitors_test.go` (each test inserts a `pass` report first and passes its id as `ReportID`):

- `TestResolveWidgetVisitorNew`: first call returns `{NewID, "new"}`; `widget_reports.visitor_id` and `visitor_source` are set; `token_count` is 1.
- `TestResolveWidgetVisitorByHash`: a second report with the same `DeviceHash` returns the first id with `"fp"`; `token_count` is 2.
- `TestResolveWidgetVisitorWindow`: with `Since` after the first visit's `Now`, the second call returns a new id with `"new"`.
- `TestResolveWidgetVisitorTicket`: `TicketVisitorID` of an existing visitor and a different `DeviceHash` returns that id with `"ticket"`, and a later call with the new hash and no ticket returns the same id with `"fp"`.
- `TestResolveWidgetVisitorTicketIgnored`: a `TicketVisitorID` that does not exist, or exists under another key, falls through to `"fp"` or `"new"`.
- `TestResolveWidgetVisitorOtherKey`: the same `DeviceHash` under two keys yields two visitors.
- `TestResolveWidgetVisitorErrors`: empty `DeviceHash`, an unknown `ReportID`, or a `ReportID` under another key returns `ErrNotFound` and writes no visitor row.
- `TestResolveWidgetVisitorConcurrent`: 8 goroutines, 8 reports, one new `DeviceHash`; exactly one row in `widget_visitors`.
- `TestResolveWidgetVisitorLeavesPageVisitors`: `count(*)` of `visitors`, `visitor_thumbmarks`, `thumbmark_counts` and the key's `visitor_count` are equal before and after.
- `TestPruneWidgetVisitors`: a visitor with `last_seen` before the cutoff is deleted with its hash rows; one after it stays; a zero cutoff deletes none.

- [ ] **Step 3: Run them and see them fail**

Run (from `apps/api`): `NAZR_TEST_REQUIRE_DB=1 go test ./internal/store/`
Expected: compile errors for the new names.

- [ ] **Step 4: Write `00006_device_proof.sql`**

Up: `widget_visitors (id char(26) primary key, api_key_id uuid not null references api_keys (id) on delete cascade, first_seen timestamptz not null, last_seen timestamptz not null, token_count bigint not null default 0)` with an index on `(last_seen)`; `widget_visitor_hashes (api_key_id uuid not null references api_keys (id) on delete cascade, visitor_id char(26) not null references widget_visitors (id) on delete cascade, device_hash text not null, first_seen timestamptz not null, last_seen timestamptz not null, primary key (visitor_id, device_hash))` with an index on `(api_key_id, device_hash, last_seen desc)`; `ALTER TABLE widget_reports ADD COLUMN device_hash text NULL, ADD COLUMN visitor_id char(26) NULL, ADD COLUMN visitor_source text NULL, ADD COLUMN bind text NULL`. Down reverses all of it.

- [ ] **Step 5: Implement the store changes**

- `widget.go`: append `COALESCE(device_hash,''), COALESCE(visitor_id,''), COALESCE(visitor_source,''), COALESCE(bind,'')` to `widgetReportCols` and the four fields to `scanWidgetReport`; `InsertWidgetReport` writes the four as `$22` to `$25`, NULL when empty. `WidgetReportCorrelation` also selects the event's `thumbmark` and `visitor_id`.
- `widget_visitors.go`: `ResolveWidgetVisitor` in one transaction: `pg_advisory_xact_lock(hashtext(keyID || ':w:' || deviceHash))`; choose the visitor in the order ticket (exists under `KeyID`), hash (`last_seen >= Since`, most recent), new (`NewID`); upsert the `widget_visitor_hashes` row; set `last_seen = Now` and `token_count = token_count + 1`; `UPDATE widget_reports SET visitor_id, visitor_source WHERE id = ReportID AND api_key_id = KeyID`, and when that affects no row return `ErrNotFound` so the transaction rolls back.
- `retention.go`: a fourth batched delete, `widget_visitors` by `last_seen < widgetVisitorsBefore`, skipped when the cutoff is zero. `serve.go` passes `now.Add(-cfg.VisitorMatchWindow)`.

- [ ] **Step 6: Run the tests and lint**

Run: `NAZR_TEST_REQUIRE_DB=1 go test -race ./internal/store/ ./cmd/... && pnpm --filter @nazr/api lint`
Expected: PASS, lint exits 0.

- [ ] **Step 7: Commit**

```bash
git checkout go.work.sum
git add apps/api/migrations/00006_device_proof.sql apps/api/internal/store apps/api/cmd/nazr/serve.go
git commit -m "feat(api): frame visitor tables and device columns on widget reports"
```

---

### Task 2: Token claims, the bound value and the ticket

**Files:**
- Create: `apps/api/internal/widgettoken/ticket.go`, `apps/api/internal/widgettoken/ticket_test.go`
- Modify: `apps/api/internal/widgettoken/jws.go`, `apps/api/internal/widgettoken/challenge.go`
- Test: `apps/api/internal/widgettoken/jws_test.go`, `apps/api/internal/widgettoken/challenge_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `Claims` gains `Fingerprint string` (`json:"fp,omitempty"`), `VisitorID` (`vid`), `VisitorSource` (`vsrc`), `Bind` (`bind`), after `Verdict`, all `omitempty`.
  - `const MaxTokenLen = 1280`; `var ErrTokenTooLong`; `Sign` returns it when the compact token is longer.
  - `Challenge` gains `Bind string` (`json:"bind,omitempty"`) as its last field.
  - `const MaxChallengeLen = 1024` replaces the unexported 768 limit.
  - `ParseChallenge` returns `ErrChallengeMalformed` for an empty `ID`.
  - `func ValidBind(s string) bool`
  - `type Ticket struct { VisitorID string` (`json:"vid"`)`; Key string` (`key`)`; Kid string` (`kid`)`; Expires int64` (`exp`)` }`
  - `const MaxTicketLen = 512`; `var ErrTicketInvalid`
  - `func MintTicket(secret []byte, t Ticket) string`
  - `func ParseTicket(s string, secretFor func(kid string) ([]byte, bool), now time.Time) (Ticket, error)`

- [ ] **Step 1: Write the failing tests**

`jws_test.go`:

- `TestClaimsDeviceRoundTrip`: sign `Claims{..., Fingerprint: "0123456789abcdef0123456789abcdef", VisitorID: "01HXABCDEFGHJKMNPQRSTVWXYZ", VisitorSource: "fp", Bind: "abc"}`; `Parse` returns the same four values.
- `TestClaimsOldTokenStillParses`: sign `Claims` with only the seven old fields; the decoded payload has no `fp`, `vid`, `vsrc` or `bind` key, its bytes equal those produced by marshalling a struct with only the seven old fields, and `Parse` succeeds with the four new fields empty.
- `TestSignTooLong`: `Claims{Issuer: strings.Repeat("i", 1400)}` returns `ErrTokenTooLong`; a token with a 128-character `Bind`, 64-byte `Issuer` and 64-byte `Hostname` signs and is at most 1280 bytes.

`challenge_test.go`:

- `TestChallengeBindRoundTrip`: a challenge with `Bind: strings.Repeat("a", 128)`, a 64-byte origin and `Stage: "interactive"` mints to at most 1024 bytes and parses back with the same `Bind`.
- `TestChallengeWithoutBind`: the payload of a challenge with empty `Bind` has no `bind` key.
- `TestChallengeBindTamper`: decode the payload, change `bind`, re-encode, keep the MAC; `ParseChallenge` returns `ErrChallengeBadMAC`. The same for adding a `bind` to a challenge minted without one.
- `TestChallengeEmptyID`: a correctly MACed challenge with `ID: ""` returns `ErrChallengeMalformed`.
- `TestValidBind`: true for `"a"`, a 128-character string and `"Az09._~-"`; false for `""`, 129 characters, `"a b"`, `"a+b"`, `"a/b"`, `"a=b"`, `"a%20"`, `"é"`.
- Update `TestChallengeMaxLength` to the 1024 limit.

`ticket_test.go`:

- `TestTicketRoundTrip`: mint and parse returns the same `Ticket`; the string is at most 512 bytes.
- `TestTicketRejects`: each returns `ErrTicketInvalid`: an empty string; 513 bytes; no dot; two dots; bad base64; an altered payload; an unknown `kid`; `now` at or after `Expires`; an empty `VisitorID`; a `VisitorID` that is not a canonical ULID.
- `TestTicketIsNotAChallenge`: a minted ticket fails `ParseChallenge`, and a minted challenge fails `ParseTicket`, under the same secret.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/widgettoken/`
Expected: compile errors for the new names.

- [ ] **Step 3: Implement**

- `ValidBind`: 1 to 128 bytes, each in `A-Z`, `a-z`, `0-9`, `.`, `_`, `~`, `-`.
- Ticket: `<payload>.<mac>`, both base64url without padding; the MAC is HMAC-SHA256 under `secret` over `"nazr-ticket-v1:" + <encoded payload>`. `ParseTicket` checks length, shape, MAC, then expiry and the ULID form.

- [ ] **Step 4: Run the tests and lint**

Run: `go test -race ./internal/widgettoken/ && go build ./... && pnpm --filter @nazr/api lint`
Expected: PASS. A server test that mints a challenge with an empty id is fixed here by giving it an id.

- [ ] **Step 5: Commit**

```bash
git checkout go.work.sum
git add apps/api/internal/widgettoken apps/api/internal/server
git commit -m "feat(api): device claims, bound value and continuity ticket in widgettoken"
```

---

### Task 3: The `NAZR_WIDGET_VISITOR_TICKET` switch

**Files:**
- Modify: `apps/api/internal/config/config.go`, `docs/configuration.md`, `deploy/compose/.env.example` (only if it lists the other `NAZR_WIDGET_*` variables)
- Test: `apps/api/internal/config/config_test.go`

**Interfaces:**
- Produces: `Config.WidgetVisitorTicket bool`, `env:"NAZR_WIDGET_VISITOR_TICKET" envDefault:"true"`.

- [ ] **Step 1: Write the failing test** `TestWidgetVisitorTicketDefault`: unset gives `true`; `false` gives `false`; `maybe` is a load error. If `config_test.go` asserts the printed list of variables (as `docs/configuration.md`'s sample output suggests), add the new line there.
- [ ] **Step 2: Run** `go test ./internal/config/`. Expected: FAIL.
- [ ] **Step 3: Add the field** next to `WidgetInteractive`. In `docs/configuration.md` add the row: "`NAZR_WIDGET_VISITOR_TICKET` | bool | `true` | Issue and accept the widget's continuity ticket, which lets a frame visitor id survive a change of fingerprint. When `false` the frame stores nothing and the visitor id is found by fingerprint only", and the line in the sample output.
- [ ] **Step 4: Run** `go test ./internal/config/ && pnpm --filter @nazr/api lint`. Expected: PASS.
- [ ] **Step 5: Commit** `git checkout go.work.sum && git add apps/api/internal/config docs/configuration.md deploy/compose/.env.example && git commit -m "feat(api): NAZR_WIDGET_VISITOR_TICKET setting"`

---

### Task 4: The bound value, the device hash and the `fp` and `bind` claims

**Files:**
- Modify: `apps/api/internal/server/widget.go`, `apps/api/internal/server/interact.go`, `apps/api/internal/server/helpers_test.go` (the fake store keeps the new report fields)
- Test: `apps/api/internal/server/device_proof_test.go` (new), `apps/api/internal/server/server_test.go` (existing assertions on the response's key count)

**Interfaces:**
- Consumes: Task 1 (`WidgetReport.DeviceHash`, `.Bind`), Task 2 (`Challenge.Bind`, `ValidBind`, `MaxChallengeLen`, the claims, `ErrTokenTooLong`), Task 3.
- Produces:
  - `frameData` gains `Ticket bool`, set from `Cfg.WidgetVisitorTicket`.
  - `var widgetDeviceOptions = fingerprint.Options{Stabilize: []string{"private", "iframe", "vpn"}}`
  - `widgetOutcome` gains `Fingerprint string` (`json:"fingerprint,omitempty"`), `VisitorID string` (`json:"visitor_id,omitempty"`), `Ticket string` (`json:"ticket,omitempty"`). This task fills only `Fingerprint`.
  - `type tokenSubject struct{ Fingerprint, VisitorID, VisitorSource string }`
  - `func (s *server) signWidgetToken(r *http.Request, keyID string, ch widgettoken.Challenge, now time.Time, verdict string, sub tokenSubject) string`, which also sets the `bind` claim from `ch.Bind`.

- [ ] **Step 1: Write the failing tests in `device_proof_test.go`**

Add a helper `mintBoundChallenge(e *env, origin, bind string) (ch, id string)` beside `mintStagedChallenge`.

- `TestFrameBind`: `GET /widget/v1/frame?k=<key>&b=abc` is 200 and the challenge in the rendered document parses with `Bind == "abc"`; without `b` the challenge has empty `Bind`.
- `TestFrameBindInvalid` (Review Focus 3): each is `400` with an empty challenge: `b=`, `b=a&b=b`, `b=a%20b`, `b=a%2Bb`, `b=` followed by 129 `a`s. `b=` followed by 128 `a`s is 200.
- `TestReportFingerprint`: a `pass` answer has `fingerprint` matching `^[0-9a-f]{32}$`; the token's `fp` equals it; the stored report's `DeviceHash` equals it and differs from its `Thumbmark`.
- `TestReportFingerprintIgnoresAddress`: two reports identical except for the client address (send the second through a holder with another remote address, or `X-Forwarded-For` under trusted proxies, as existing client-IP tests do) have equal `fingerprint` and different stored `Thumbmark`.
- `TestReportThumbmarkUnchanged`: the stored `Thumbmark` of a report equals `fingerprint.Hash` of the merge filtered with `widgetReportOptions`, computed in the test from the same request, as `TestWidgetReportPass` or its neighbours already compute it.
- `TestReportFingerprintWithoutToken`: an `inconclusive` answer (the request without `Accept-Language`, or webdriver components) and a `pow_failed` answer carry `fingerprint` and no `token`; an `invalid` answer and a duplicate report carry no `fingerprint`.
- `TestReportBindClaim`: a report on a challenge with `Bind: "abc"` yields a token with `bind == "abc"` and a stored `Bind` of `abc`; one without yields a token whose payload has no `bind` key.
- `TestReportBindCannotBeSetByBody`: a report body with `"bind": "evil"` on a challenge without a bind yields a token without `bind`; on a challenge with `Bind: "abc"` the claim stays `abc`.
- `TestInteractCarriesBindAndFingerprint`: an inconclusive report on a bound challenge returns an offer whose challenge parses with the same `Bind`; redeeming it yields a token with that `bind` and an `fp` equal to the report's `fingerprint`; an interact body with `"bind": "evil"` changes nothing; `interactive_failed` answers carry `fingerprint`.
- `TestReportLongChallenge`: a challenge of 1000 bytes (128-character bind, long origin) is accepted at `/widget/report`; a 1025-byte string is `invalid`.
- `TestTokenTooLong`: with `Cfg.WidgetIssuer` of 1400 bytes a clean report answers `verdict: "pass"` with no `token` and with `fingerprint`.

Update existing tests that assert the exact number of keys in a report or interact answer to allow `fingerprint`.

- [ ] **Step 2: Run** `go test ./internal/server/ -run 'Frame|Report|Interact|Token'`. Expected: FAIL.

- [ ] **Step 3: Implement**

- `handleWidgetFrame`, after the key check: when the query has a `b` key, it must have exactly one value and `ValidBind` must hold, else `writeError(w, http.StatusBadRequest, codeBadRequest, "invalid b")`. The value goes into `Challenge.Bind`.
- `parseWidgetReport` and `parseInteract` use `widgettoken.MaxChallengeLen`.
- `processWidgetReport`: `deviceHash := fingerprint.Hash(fingerprint.Merge(body.components, filterServer(sc, body.components, widgetDeviceOptions)))`; set `rep.DeviceHash` and `rep.Bind = ch.Bind`; every outcome after the challenge and body checks except `invalid` carries `Fingerprint: deviceHash`.
- `processInteract`: `Fingerprint` comes from the row `UpgradeWidgetReport` returns (empty for a pre-migration row, then omitted).
- `signWidgetToken`: fills `fp`, `vid`, `vsrc` from `sub` and `bind` from `ch.Bind`. Callers pass `tokenSubject{Fingerprint: ...}`.
- The fake store keeps and returns the new `WidgetReport` fields.

- [ ] **Step 4: Run** `go test -race ./internal/server/ && pnpm --filter @nazr/api lint`. Expected: PASS.
- [ ] **Step 5: Commit** `git checkout go.work.sum && git add apps/api/internal/server && git commit -m "feat(api): bound value, device hash and fp claim on widget tokens"`

---

### Task 5: Frame visitors and the ticket in the handlers

**Files:**
- Create: `apps/api/internal/server/widget_visitor.go`, `apps/api/internal/server/widget_visitor_test.go`
- Modify: `apps/api/internal/server/server.go` (`StoreAPI`), `widget.go`, `interact.go`, `helpers_test.go` (fake `ResolveWidgetVisitor`)

**Interfaces:**
- Consumes: `Store.ResolveWidgetVisitor` (Task 1), `MintTicket`, `ParseTicket`, `MaxTicketLen` (Task 2), `Cfg.WidgetVisitorTicket` (Task 3), `tokenSubject`, `widgetOutcome` (Task 4).
- Produces:
  - `StoreAPI` gains `ResolveWidgetVisitor(ctx context.Context, in store.WidgetVisitorInput) (store.WidgetVisitor, error)`.
  - `func (s *server) resolveWidgetVisitor(ctx context.Context, keyID, reportID, deviceHash, ticket string, now time.Time) store.WidgetVisitor` (zero value when unresolved).
  - `func (s *server) mintVisitorTicket(keyID, visitorID string, now time.Time) string` (empty when the switch is off, there is no visitor, or no active key).
  - Report and interact bodies accept an optional `ticket` string.

- [ ] **Step 1: Write the failing tests in `widget_visitor_test.go`**

The fake store's `ResolveWidgetVisitor` mirrors the real order (ticket, hash within `Since`, new) over in-memory maps and records its calls.

- `TestReportVisitorNewThenFP`: the first clean report yields `visitor_id` matching the ULID pattern, token claims `vid` equal to it and `vsrc: "new"`, and a `ticket`; a second clean report with the same components and no ticket yields the same `visitor_id` and `vsrc: "fp"`.
- `TestReportVisitorTicket`: a second report with different components (change one client component) and the first answer's `ticket` yields the same `visitor_id`, `vsrc: "ticket"` and a different `fp`.
- `TestReportTicketIgnored` (Review Focus 2): each of these is treated as no ticket and the report still passes: `"ticket": 42`; a 513-byte string; `"garbage"`; a ticket minted for `otherKeyID`; a ticket past its `exp`; a ticket minted with a key the keyring does not hold.
- `TestReportNoVisitorWithoutToken`: `inconclusive`, `pow_failed`, `invalid` and duplicate reports make no `ResolveWidgetVisitor` call and carry no `visitor_id` and no `ticket`.
- `TestReportVisitorStoreError`: when the fake returns an error, the answer is `pass` with a token whose payload has `fp` and no `vid` or `vsrc`, and no `ticket`.
- `TestReportTicketSwitchOff`: with `WidgetVisitorTicket` false, a valid ticket in the body is not used (`vsrc` is `fp` or `new`), the answer has `visitor_id` and no `ticket`, and the rendered frame document has `data-ticket=""`.
- `TestInteractVisitor`: a successful interactive upgrade resolves a visitor from the stored row's `DeviceHash`, uses a ticket sent in the interact body, and answers `visitor_id` and `ticket`; `interactive_failed` resolves none.
- `TestInteractPreMigrationRow` (Review Focus 1): a stored inconclusive report with empty `DeviceHash` upgrades to a token with no `fp`, no `vid`, and no `ResolveWidgetVisitor` call.
- `TestTicketLifetime`: the ticket in an answer parses with `VisitorID` equal to `visitor_id`, `Key` equal to the key id and `Expires` equal to `now + Cfg.VisitorMatchWindow`.

- [ ] **Step 2: Run** `go test ./internal/server/ -run 'Visitor|Ticket'`. Expected: FAIL.

- [ ] **Step 3: Implement**

- `resolveWidgetVisitor`: returns zero when `deviceHash` is empty. The ticket is used only when the switch is on, it is at most `MaxTicketLen`, `ParseTicket` succeeds with the keyring's secrets, and its `Key` equals `keyID`. Calls the store with `NewID: ulid.Make().String()`, `Since: now.Add(-s.Cfg.VisitorMatchWindow)`, under `context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)`. A store error is logged and yields zero.
- `processWidgetReport`: on `pass`, after the insert succeeded, resolve, then sign with `tokenSubject{deviceHash, v.ID, v.Source}`; when the token is non-empty set `VisitorID` and `Ticket`.
- `processInteract`: the same after a successful upgrade with a passing trace.
- A non-string `ticket` is ignored; it never makes a body `invalid`.

- [ ] **Step 4: Run** `go test -race ./internal/server/ && pnpm --filter @nazr/api lint`. Expected: PASS.
- [ ] **Step 5: Commit** `git checkout go.work.sum && git add apps/api/internal/server && git commit -m "feat(api): frame visitors and continuity ticket on widget tokens"`

---

### Task 6: Siteverify returns the identifiers

**Files:**
- Modify: `apps/api/internal/server/siteverify.go`, `helpers_test.go` (fake correlation carries the page identifiers)
- Test: `apps/api/internal/server/siteverify_test.go`

**Interfaces:**
- Consumes: the `WidgetReport` and `WidgetCorrelation` fields of Task 1.
- Produces: `siteverifyResponse` gains `Fingerprint` (`json:"fingerprint,omitempty"`), `VisitorID` (`visitor_id`), `VisitorSource` (`visitor_source`), `Bind` (`bind`), all `omitempty`; `correlationJSON` gains `PageThumbmark` (`page_thumbmark,omitempty`) and `PageVisitorID` (`page_visitor_id,omitempty`).

- [ ] **Step 1: Write the failing tests**

- `TestSiteverifyDeviceFields`: verifying a token from a bound, clean report returns `fingerprint`, `visitor_id`, `visitor_source` and `bind` equal to the token's `fp`, `vid`, `vsrc` and `bind`. The same fields are present on `remoteip-mismatch`.
- `TestSiteverifyOldToken` (Review Focus 1): a token signed with only the seven old claims, for a stored report with empty `DeviceHash`, `VisitorID`, `VisitorSource` and `Bind`, returns `success: true` and a body with none of the four keys.
- `TestSiteverifyCorrelationPage`: with a matched event, `correlation.page_thumbmark` and `correlation.page_visitor_id` equal the event's; unmatched, neither key is present.

- [ ] **Step 2: Run** `go test ./internal/server/ -run Siteverify`. Expected: FAIL.
- [ ] **Step 3: Implement**: fill the fields from the row `MarkWidgetVerified` returns and from the correlation.
- [ ] **Step 4: Run** `go test -race ./internal/server/ && NAZR_TEST_REQUIRE_DB=1 go test ./... && pnpm --filter @nazr/api lint`. Expected: PASS.
- [ ] **Step 5: Commit** `git checkout go.work.sum && git add apps/api/internal/server && git commit -m "feat(api): device identifiers in siteverify"`

---

### Task 7: The frame stores the ticket and reports the identifiers

**Files:**
- Modify: `packages/widget/src/frame.ts`, `packages/widget/src/entries/frame.ts`, `packages/widget/src/frame.html`, `packages/widget/README.md` (the placeholder list and the message list)
- Test: `packages/widget/src/frame.test.ts`

**Interfaces:**
- Consumes: the report and interact answers' `fingerprint`, `visitor_id`, `ticket` (Tasks 4, 5); `frameData.Ticket` (Task 4).
- Produces:
  - `frame.html`'s script tag gains `data-ticket="{{if .Ticket}}1{{end}}"`.
  - `FrameMessage`: the token variant becomes `{ type: "nazr:token"; token: string; fingerprint?: string; visitorId?: string }`; the error variant gains `fingerprint?: string`.
  - `FrameDeps` gains `storage: Pick<Storage, "getItem" | "setItem"> | null`. The entry passes `localStorage`, or `null` when reading the property throws.
  - Storage key: `"nazr:vt:" + apiKey`.

- [ ] **Step 1: Write the failing tests** (existing tests keep passing unchanged; `makeDeps` gains a `storage` option defaulting to `null` and a `ticket` option setting `data-ticket`)

- "relays fingerprint and visitorId with the token": the answer `{verdict:"pass", token:"t.o.k", fingerprint:"0123456789abcdef0123456789abcdef", visitor_id:"01HXABCDEFGHJKMNPQRSTVWXYZ"}` posts `{type:"nazr:token", token:"t.o.k", fingerprint:"0123…cdef", visitorId:"01HX…WXYZ"}`.
- "relays fingerprint with an error": `{verdict:"inconclusive", fingerprint:<hex32>}` posts `{type:"nazr:error", reason:"inconclusive", fingerprint:<hex32>}`; the same for `pow_failed`, and for `{verdict:"pass", fingerprint:<hex32>}` without a token (reason `network`).
- "drops malformed identifiers": a `fingerprint` of `"XYZ"` or a number, and a `visitor_id` of `"abc"`, are omitted from the message.
- "sends the stored ticket": with `data-ticket="1"` and a storage holding `"nazr:vt:nzr_x" → "tick"`, the report body has `ticket: "tick"`; with no stored value the body has no `ticket` key.
- "stores the answer's ticket": the answer's `ticket: "new"` is written under `"nazr:vt:nzr_x"`; a non-string `ticket` is not written.
- "does not touch storage when the switch is off": with `data-ticket=""`, `getItem` and `setItem` are never called and the body has no `ticket`.
- "survives throwing storage" (Review Focus 2): `getItem` and `setItem` that throw leave the report and the token message intact; `storage: null` likewise.
- "the interactive step carries the ticket and the fingerprint": the interact body has the stored `ticket`; the interact answer's `ticket` is stored; the token message carries the interact answer's `visitor_id` and the `fingerprint` (the interact answer's, else the report answer's); an `interactive_failed` error carries the `fingerprint`.

- [ ] **Step 2: Run** `pnpm --filter @nazr/widget exec vitest run src/frame.test.ts`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement** in `frame.ts`. Validate `fingerprint` with `/^[0-9a-f]{32}$/` and `visitor_id` with `/^[0-9A-HJKMNP-TV-Z]{26}$/`. Build messages without keys whose value is absent. Every storage access is inside `try`/`catch`.
- [ ] **Step 4: Run** `pnpm --filter @nazr/widget test && pnpm --filter @nazr/widget typecheck && pnpm lint:biome`. Expected: PASS; `loader.test.ts` unmodified and passing.
- [ ] **Step 5: Commit** `git add packages/widget && git commit -m "feat(widget): frame keeps the continuity ticket and relays device identifiers"`

---

### Task 8: `getDeviceProof`

**Files:**
- Create: `packages/widget/src/module/index.ts`, `packages/widget/src/module/index.test.ts`, `packages/widget/tsconfig.module.json`
- Modify: `packages/widget/scripts/build.mjs`, `packages/widget/package.json`, `packages/widget/README.md`, `turbo.json` (add `"lib/**"` to the build outputs), `.gitignore` (add `/packages/*/lib/`)

**Interfaces:**
- Consumes: the frame's messages (Task 7); the frame route's `k` and `b` parameters (Task 4).
- Produces, exported from `@nazr/widget` (`package.json` `"exports": { ".": { "types": "./lib/index.d.ts", "import": "./lib/index.js" } }`, still `"private": true`):

```ts
export interface DeviceProofOptions {
  endpoint: string;
  apiKey: string;
  bind?: string;
  timeoutMs?: number;
  fallback?: () => Promise<{ fingerprint: string; visitorId?: string } | null>;
  fallbackTimeoutMs?: number;
}
export interface DeviceProof {
  fingerprint: string;
  visitorId?: string;
  token?: string;
  source: "frame" | "fallback";
}
export function getDeviceProof(options: DeviceProofOptions): Promise<DeviceProof | null>;
```

- [ ] **Step 1: Write the failing tests in `index.test.ts`** (jsdom, fake timers; a helper finds the mounted iframe through a spy on `document.createElement` and dispatches a `MessageEvent` with a chosen `source` and `origin`)

- "mounts a hidden frame with k and b": the iframe `src` is `https://nazr.example/widget/v1/frame?k=nzr_x&b=abc`; without `bind` there is no `b`; there is never an `i` parameter; `window.__nazrWidget` stays undefined.
- "resolves a token": a `nazr:token` message with a valid `fingerprint` and `visitorId` resolves `{fingerprint, visitorId, token, source:"frame"}` and removes the frame's host element from the document.
- "resolves an unverified fingerprint": a `nazr:error` with a valid `fingerprint` resolves `{fingerprint, source:"frame"}` and the fallback is not called.
- "falls back": a `nazr:error` without `fingerprint`, and a `nazr:token` without a valid `fingerprint`, resolve the fallback's `{fingerprint:"f", visitorId:"v", source:"fallback"}`; without a fallback, `null`.
- "falls back on timeout": no message within `timeoutMs` resolves the fallback's result; the frame is removed.
- "ignores other senders": a message with the right shape from another window, or from the frame's window with another origin, does not resolve; `nazr:challenge` and `nazr:interactive` do not resolve.
- "never rejects": each resolves `null`: `endpoint: "not a url"`; `endpoint: "ftp://x"`; an empty `apiKey`; a fallback that throws; a fallback that rejects; a fallback returning `{}` or `{fingerprint: 5}`; `options` of `undefined`.
- "bad bind skips the frame": `bind: "a b"` logs one `console.error`, creates no iframe and resolves the fallback's result.
- "bounds its time": `timeoutMs: 5` behaves as 1000 and `timeoutMs: 1e9` as 60000; a fallback that never settles resolves `null` after `fallbackTimeoutMs`; `fallbackTimeoutMs: 0` never calls the fallback.
- "two calls at once" (Review Focus 4): two calls create two iframes; a token message from the second frame's window resolves only the second promise, then one from the first resolves the first, each with its own token.
- "works before body exists" (Review Focus 5): with `document.body` removed, the host element is appended to `document.documentElement` and a token message resolves.
- "imports nothing outside the module": the test reads `src/module/index.ts` and asserts it contains no `import` statement whose path leaves `src/module/`.

- [ ] **Step 2: Run** `pnpm --filter @nazr/widget exec vitest run src/module/index.test.ts`. Expected: FAIL, module not found.

- [ ] **Step 3: Implement `getDeviceProof`**

The whole body is inside one `try`; the returned promise never rejects. The frame is a 0x0 `iframe` (the same attributes as the loader's collapsed state, written here, not imported) in a closed shadow root on a `div` appended to `document.body ?? document.documentElement`. A message counts only when `event.source === iframe.contentWindow` and `event.origin` equals the endpoint's origin. The listener, the timer and the host element are removed on every path. The fallback is called lazily, raced against `fallbackTimeoutMs`, and its result is accepted only when `fingerprint` is a non-empty string; `visitorId` is kept only when it is a string.

- [ ] **Step 4: Build output**

`build.mjs` adds an esbuild pass: entry `src/module/index.ts`, `format: "esm"`, `bundle: true`, `target: "es2020"`, not minified, written to `lib/index.js`; then runs `tsc -p tsconfig.module.json`, which emits only declarations for `src/module/index.ts` into `lib/`. `dist/` keeps exactly its current five files.

Run: `pnpm --filter @nazr/widget build && ls packages/widget/dist packages/widget/lib`
Expected: `dist/` has `loader.js`, one `frame.*.js`, one `worker.*.js`, `frame.html`, `manifest.json`; `lib/` has `index.js` and `index.d.ts`.

- [ ] **Step 5: Run** `pnpm --filter @nazr/widget test && pnpm --filter @nazr/widget typecheck && pnpm lint:biome && git status --short`. Expected: PASS; `lib/` is not listed.
- [ ] **Step 6: Commit** `git add packages/widget turbo.json .gitignore && git commit -m "feat(widget): getDeviceProof function-call API"`

---

### Task 9: Demo page and end-to-end proofs

**Files:**
- Create: `apps/demo/device-proof.html`, `apps/demo/src/device-proof.ts`, `apps/demo/e2e/widget-helpers.ts`, `apps/demo/e2e/device-proof.spec.ts`, `apps/demo/e2e/device-proof-webdriver.spec.ts`
- Modify: `apps/demo/package.json` (`"@nazr/widget": "workspace:*"` in `dependencies`), `pnpm-lock.yaml` (by `pnpm install`), `apps/demo/vite.config.ts` (input `deviceProof: "device-proof.html"`), `apps/demo/e2e/widget.spec.ts` (import the moved helpers)

**Interfaces:**
- Consumes: `getDeviceProof` (Task 8), the server of Tasks 4 to 6.
- Produces:
  - The page `device-proof.html?key=&endpoint=` sets `window.__nazrGetProof = (o?: { bind?: string; fallback?: boolean; timeoutMs?: number }) => getDeviceProof(...)`, where `fallback: true` supplies `async () => ({ fingerprint: "fallback-fp", visitorId: "fallback-vid" })`.
  - `widget-helpers.ts` exports `admin`, `e2eKeyId`, `siteverify` and `verifyJwt`, moved out of `widget.spec.ts` unchanged.

- [ ] **Step 1: Write the specs**

`device-proof.spec.ts` (with `test.use({ launchOptions: { args: ["--disable-blink-features=AutomationControlled"] } })`):

- "returns a token that names the device": call with `bind: "e2e-bind-1"`; the result has `source: "frame"`, `fingerprint` matching `^[0-9a-f]{32}$`, `visitorId` matching the ULID pattern and a `token`. `verifyJwt` succeeds and the payload has `fp === fingerprint`, `vid === visitorId`, `bind === "e2e-bind-1"`, `vsrc` in `["new","fp","ticket"]`, `verdict === "pass"`.
- "a second call refreshes the token": a second call with `bind: "e2e-bind-2"` has a different `jti`, the same `fp` and `vid`, `bind === "e2e-bind-2"` and `vsrc` of `ticket` or `fp`.
- "siteverify returns the same identifiers": `siteverify(process.env.NAZR_E2E_SECRET, token)` has `success: true` and `fingerprint`, `visitor_id`, `bind` equal to the claims.
- "a blocked frame uses the fallback": with `page.route("**/widget/v1/frame?*", (r) => r.abort())` and `timeoutMs: 1000`, `fallback: true` gives `{ fingerprint: "fallback-fp", visitorId: "fallback-vid", source: "fallback" }` with no `token`; without the fallback the result is `null`.
- "an invalid bind is refused by the server": `fetch` of `${endpoint}/widget/v1/frame?k=<key>&b=a%20b` from the page answers 400.

`device-proof-webdriver.spec.ts` (no launch option, so `navigator.webdriver` is true):

- "no verdict, no silence": the result has `source: "frame"`, a `fingerprint` matching the pattern, and neither `token` nor `visitorId`.

- [ ] **Step 2: Build and run**

```bash
pnpm install
pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api build
NAZR_E2E_DATABASE_URL=<separate Postgres> pnpm --filter @nazr/demo test:e2e device-proof
```
Expected before the page exists: FAIL on navigation.

- [ ] **Step 3: Write `device-proof.html` and `src/device-proof.ts`**, modelled on `widget-host.html`: a status paragraph and the module script. No form and no loader tag.
- [ ] **Step 4: Run** `NAZR_E2E_DATABASE_URL=<separate Postgres> pnpm --filter @nazr/demo test:e2e && pnpm --filter @nazr/demo typecheck && pnpm lint:biome`. Expected: PASS, including the existing `widget`, `hash-agreement` and `stock-client` specs.
- [ ] **Step 5: Commit** `git add apps/demo pnpm-lock.yaml && git commit -m "test(demo): device proof page and end-to-end proofs"`

---

### Task 10: Reference documents

**Files:**
- Modify: `docs/widget.md`, `docs/protocol.md`, `packages/widget/README.md`, `CLAUDE.md`

**Interfaces:** Consumes everything above. Produces no code.

- [ ] **Step 1: `docs/widget.md`**

Add or change, each as its own section or table row, with the spec's exact values:

- The opening paragraph and "The token is a verdict…" sentence: the token is a verdict and names the device the frame saw; it still does not change the thumbmark, page visitor ids or the danger score.
- "What the token is": the four claims (spec 7.1). "The token is bound to the key and to the observed origin" gains "and, when the host supplies one, to the host's bound value".
- **Device identifiers** (spec 5.1 to 5.3): for `fp` and `vid`, the format and exact length, what it is stable across, when it changes (the user agent string is hashed, so expect a change on a browser update; no measured rate), which one is long-lived, `vsrc`, the ticket and its three limits, and the switch.
- **Bind a token to your request** (spec 6): the `b` parameter, its character set, the `400`, what to put there, where it is exposed, and that it is unrelated to `data-nonce`.
- **Function-call API** (spec 8): the signature, the outcomes table, refresh by calling again, never throws, the 15-second default bound, the passive-only limit, two fallback examples (the stock ThumbmarkJS client with `api_endpoint`, and `@nazr/thumbmark`), the note that a fallback fingerprint is a different value from `fp`, and the host CSP (`frame-src` only).
- **No verdict, no silence** (spec goal 5): what is returned when no token is issued.
- **Verify as a third party** (spec 9): the list of checks, `hostname` against a list, one key for several origins, the `hostname` caveats, what offline verification cannot do, rotation unchanged; the `jose` and Go snippets extended to check `iss`, a list of audiences, a list of hostnames, `bind`, and the `fp` and `vid` formats.
- **Token size**: typical about 640 bytes, never above 1280 bytes, and what happens at the ceiling.
- Siteverify: the four new fields and `correlation.page_thumbmark`, `page_visitor_id` (spec 7.5), and "When the page and the frame differ" (spec 7.6).
- "The stored thumbmark": "A report never creates or touches a visitor" becomes "never a page visitor", with a pointer to the device identifiers section.
- A "Moving to device proof" table in the style of the two existing migration tables: every row additive.

- [ ] **Step 2: `docs/protocol.md`**: the frame route's `b`; the report and interact bodies' optional `ticket` and the 1024-byte challenge bound; the answers' `fingerprint`, `visitor_id`, `ticket`; the siteverify fields; the line "no visitor is created or touched" corrected as above.
- [ ] **Step 3: `packages/widget/README.md` and `CLAUDE.md`**: the README gains the module, its build output in `lib/` and the new message fields. In `CLAUDE.md`, the sentence describing `packages/widget` gains the function-call module and the device claims, and the "Deliberate stability choices" list gains one item: the frame's device hash is the report hashed with `private`, `iframe` and `vpn`, stored beside the thumbmark and never replacing it.
- [ ] **Step 4: Check**

Run: `grep -n -i 'JA4H\|JA4T' docs/widget.md docs/protocol.md packages/widget/README.md; git diff --stat`
Expected: no new match; only the four files changed. Read the rendered Markdown once for broken anchors: every `](#…)` link added resolves to a heading in the same file.

- [ ] **Step 5: Commit** `git add docs/widget.md docs/protocol.md packages/widget/README.md CLAUDE.md && git commit -m "docs(docs): device proof in the widget guide and protocol"`

---

### Task 11: Move Phase A to migration `00007`

**Files:**
- Modify: `docs/superpowers/plans/2026-12-25-ja4plus-phase-a-trusted-proxied-mode.md`, `docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md`

**Interfaces:** none.

- [ ] **Step 1: List the places**

Run: `grep -n '00006\|00007\|00005\|latestMigration\|\$2[1-9]' docs/superpowers/plans/2026-12-25-ja4plus-phase-a-trusted-proxied-mode.md docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md`

- [ ] **Step 2: Edit the Phase A plan**

- Every `00006` that names Phase A's migration becomes `00007`, and `00006_edge.sql` becomes `00007_edge.sql`.
- "migrations `00001` to `00005`" becomes "`00001` to `00006`" in the frozen-files line, in Task 1 step 1's expected state ("the migrations `00001` to `00006` and no `00007`… A seventh migration that is not this one: stop"), and in Task 14's path list (add `apps/api/migrations/00006_*.sql`); Task 14's "lists six files, the last one `00006_edge.sql`" becomes "seven files, the last one `00007_edge.sql`".
- `latestMigration = 6` becomes `7`.
- `InsertWidgetReport` appends `edge_trusted, client_port` "as `$22, $23`" becomes "as `$26, $27`". `InsertEvent`'s positions are unchanged.
- Add one sentence to the paragraph that starts "Line numbers in this plan refer to the tree at `2f4af71`": "Device proof (`docs/superpowers/plans/2026-12-29-device-proof.md`) landed first: it took migration `00006`, added columns to `widget_reports` and fields to the report, interact and siteverify handlers, and Phase A takes `00007`."

- [ ] **Step 3: Edit the public spec**: the lines naming `00006_edge.sql` or "Phase A takes `00006`" say `00007`; the sentence "Phase B is built later and takes the next free number, which this document writes as `00007`" writes `00008`, and every later `00007` that means Phase B's migration follows. Nothing else in the spec changes.

- [ ] **Step 4: Check**

Run: `grep -n '00006' docs/superpowers/plans/2026-12-25-ja4plus-phase-a-trusted-proxied-mode.md docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md`
Expected: only lines that name migrations `00001` to `00006` as existing, or the new sentence about device proof.

- [ ] **Step 5: Commit** `git add docs/superpowers/plans/2026-12-25-ja4plus-phase-a-trusted-proxied-mode.md docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md && git commit -m "docs(docs): Phase A takes migration 00007 after device proof"`

---

### Task 12: Verification

**Files:** none modified, except fixes for what these checks find.

- [ ] **Step 1: The whole suite**

```bash
pnpm install && pnpm build && pnpm lint && pnpm lint:biome && pnpm typecheck
NAZR_TEST_REQUIRE_DB=1 NAZR_TEST_DATABASE_URL=<separate Postgres> pnpm test
(cd apps/api && NAZR_TEST_REQUIRE_DB=1 NAZR_TEST_DATABASE_URL=<separate Postgres> go test -race ./...)
NAZR_E2E_DATABASE_URL=<separate Postgres> pnpm --filter @nazr/demo test:e2e
```
Expected: every command exits 0. Output about `packages/jb` is disregarded.

- [ ] **Step 2: Invariants**

```bash
pnpm --filter @nazr/thumbmark fixtures && git status --short
git diff BASE --stat -- packages/thumbmark apps/api/internal/fingerprint apps/api/internal/jsnum apps/api/internal/classify apps/api/testdata/fixtures packages/widget/src/loader.ts packages/widget/src/loader.test.ts apps/api/migrations/0000[1-5]_*.sql apps/api/go.mod apps/api/go.sum
grep -rn "from \"\.\./\|from '\.\./" packages/widget/src/module/index.ts
git log BASE..HEAD --format='%G? %s'
```
Expected: no fixture diff; the `git diff --stat` prints nothing; the `grep` prints nothing; every commit line starts with `G` and a subject in the `type(scope): subject` form.

- [ ] **Step 3: The token's size, measured**

In the e2e run of Task 9 or with a one-off `go test -run TestReportBindClaim -v` print, record the byte length of a real token with a 43-character bind. Expected: between 600 and 700 bytes. If the documented "about 640 bytes" is off by more than 40, correct `docs/widget.md`.

- [ ] **Step 4: Report**

State what passed with the command output, `BASE`, the list of commits, and the two owner steps that remain: tagging the Phase 0 release at `BASE` or an ancestor, and pushing. Nothing is pushed or tagged by this plan.

## After this plan (owner's steps, not tasks)

- Push `main` when ready (`git push origin main:main`).
- Tag the Phase 0 release at `BASE` or an ancestor, before or after the push.
- Decide the public licence of `packages/widget/src/module/` (spec section 12) before `@nazr/widget` is published anywhere.
- Execute Phase A, now on migration `00007`.

## Self-Review

- **Spec coverage:** 5.1 Tasks 1, 4; 5.2 Tasks 1, 5; 5.3 Tasks 2, 3, 5, 7; 5.4 Task 1; 6 Tasks 2, 4; 7.1 and 7.2 Tasks 2, 4, 5; 7.3 Tasks 4, 5; 7.4 Task 7; 7.5 and 7.6 Tasks 1, 6; 8 Tasks 8, 9; 9 Task 10; 10 across; 11 Tasks 10, 11; 12 is the owner's and only constrains Task 8's imports.
- **Departure from the spec, stated:** spec 8.2's table sends a `network` error to the fallback. The module instead returns the frame's unverified fingerprint for any error message that carries one, which covers the case where the server computed the fingerprint but could not sign. An error without a fingerprint still goes to the fallback.
- **Known order effect:** a visitor is resolved before the token is signed, so a signing failure (no active key, or the 1280-byte ceiling) leaves a visitor row with no token. It is logged and harmless.
