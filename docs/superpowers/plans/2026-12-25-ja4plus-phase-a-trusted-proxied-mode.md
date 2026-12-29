# JA4+ Phase A: Trusted Proxied Mode Behind an Edge Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `NAZR_TLS_MODE=proxied` safe behind an edge that terminates TLS: edge-supplied fingerprints, header order and client address are honoured only on a request that provably came through the edge, every edge value is validated, and a deployment that sets none of the new variables keeps its thumbmarks, columns and responses.

**Architecture:** One new middleware, `edge`, runs after `headerOrder` on every route. It decides once per request whether the request is edge-trusted (socket peer inside `NAZR_TRUSTED_PROXIES`, and a shared secret header compared in constant time), validates the edge inputs, computes the effective header order and puts one result in the request context. The handlers read that result where they read `proxiedJA4`, `requestOrder` and `ClientIP` today. Configuration gains ten variables and a preset mechanism in `internal/config`, the store gains five nullable columns in migration `00007`, and nothing is added to the map `serverComponents` returns.

**Tech Stack:** Go 1.26 (`apps/api`, standard library only: `crypto/sha256`, `crypto/subtle`, `regexp`, `net/netip`, `net/http/httputil`), goose migrations on Postgres, Prometheus client, Playwright with `node:http` (`apps/demo/e2e`), Docker Compose with `curl` and `jq` (`deploy/compose`), pnpm and Turborepo.

**Spec:** `docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md`: the preamble, sections 3, 4, 8, 13, 14, 15.2, 15.3, 16, 17, 19 and 20. Phase 0 of that spec is already on `main`. Line numbers in this plan refer to the tree at `2f4af71`. Other work lands on `main` while this plan is executed, so every edit locates its anchor by the quoted text, not by the line number. Device proof (`docs/superpowers/plans/2026-12-29-device-proof.md`) landed first: it took migration `00006`, added columns to `widget_reports` and fields to the report, interact and siteverify handlers, and Phase A takes `00007`.

## Global Constraints

Every task's requirements include this section, and a task that is handed to an implementer or a reviewer is handed this section with it: the variable table, the preset table and the accepted forms are stated here once and Tasks 4, 6, 12 and 13 take them from here.

- The rule, verbatim: **FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO.** Nothing for a FoxIO-licensed method is added to `main` by this plan: no code, build tag, setting, stub, hook, test vector or design text. JA4 itself is not one of them.
- Owner rulings of 2026-12-25, binding:
  1. The peer check reuses `NAZR_TRUSTED_PROXIES`. The release note describes the one affected configuration.
  2. `NAZR_PROXY_HASH_TLS` under the `cloudfront` preset is `false` permanently. A deployment opts in. A preset never changes a hash after release.
  3. HTTP/3 in front of nazr is off and documented as unsupported until live tests prove it.
  4. An untrusted request never gets a widget verdict better than `inconclusive`, and the interactive offer is withheld from it.
  5. In proxied mode a JA4 header value that is not a valid JA4 is dropped, a valid one is lowercased before use, and `NAZR_JA4_HEADER=off` disables the input. The release note says so.
  6. Phase A merges before the live tests. Header-order handling may change thumbmarks once more in a later corrective release. The release note calls the `cloudfront` preset provisional.
  7. Scope: the code of spec section 8, migration `00007`, the deployment guide, the proxied smoke pass, and the documentation rows of spec section 16 that belong to Phase A. The live tests on a real distribution, the corrective release, Phase B and spec section 18 are out of scope and no task builds toward them.
  8. The Phase 0 release ships first and alone. Phase A is a later release.
- No request is rejected for failing the edge check. An untrusted request is served with the status it would otherwise get: never 403 because of the check.
- No key is added to the map `serverComponents` returns. Its keys stay `tls`, `h2`, `header`, `ip`. No response key is added. The client port, the edge-trusted flag, the edge TLS string and the edge JA3 go to columns only.
- The server hashes exactly the server components it returns: when `tls` is out of the hash it is out of the response `components` and out of stored components (spec section 8.6, property 1). The response shape does not change (property 2).
- Cross-language invariants: `packages/thumbmark/src/**` (so `options.ts`), `apps/api/internal/fingerprint/**` (so `rules.go`, `surrogate.go`), `apps/api/internal/jsnum/**` and `apps/api/testdata/fixtures/**` are not touched. `pnpm --filter @nazr/thumbmark fixtures` produces no diff after every task. Fixtures are never edited by hand.
- Frozen files, not touched by any task: migrations `00001` to `00006`, `apps/api/go.mod`, `apps/api/go.sum`, every `package.json`, `pnpm-lock.yaml`, `apps/api/Dockerfile`, `.github/**`, `deploy/terraform/**`, `deploy/compose/docker-compose.yml`, `deploy/compose/compose.plain.yml`, `apps/api/internal/conn/peek.go`, `apps/api/internal/conn/h1sniff.go`, `apps/demo/e2e/hash-agreement.spec.ts`, `apps/demo/e2e/stock-client.spec.ts`, `.gitleaks.toml`, `.gitleaksignore`, everything under `docs/superpowers/`. No Go or npm dependency is added.
- New variables, with the spec's names, types and defaults:

  | Variable | Type | Default |
  |---|---|---|
  | `NAZR_PROXY_SECRET_HEADER` | string | empty |
  | `NAZR_PROXY_SECRET` | list of one or two strings, comma-separated, secret | empty |
  | `NAZR_JA3_HEADER` | string | empty |
  | `NAZR_HEADER_ORDER_HEADER` | string | empty |
  | `NAZR_HEADER_COUNT_HEADER` | string | empty |
  | `NAZR_CLIENT_ADDR_HEADER` | string | empty |
  | `NAZR_EDGE_TLS_HEADER` | string | empty |
  | `NAZR_PROXY_STRIP_HEADERS` | list | empty |
  | `NAZR_PROXY_HASH_TLS` | bool | `true` |
  | `NAZR_PROXY_PRESET` | empty or `cloudfront` | empty |

  `NAZR_JA4_HEADER` keeps its default `x-ja4`. `NAZR_TRUSTED_PROXIES` keeps its role in the client-IP walk and, when non-empty in proxied mode, is also the list the socket peer must be inside. The value `off` (case-insensitive) disables an edge header setting.
- The `cloudfront` preset supplies: `NAZR_JA4_HEADER` = `CloudFront-Viewer-JA4-Fingerprint`, `NAZR_JA3_HEADER` = `CloudFront-Viewer-JA3-Fingerprint`, `NAZR_HEADER_ORDER_HEADER` = `CloudFront-Viewer-Header-Order`, `NAZR_HEADER_COUNT_HEADER` = `CloudFront-Viewer-Header-Count`, `NAZR_CLIENT_ADDR_HEADER` = `CloudFront-Viewer-Address`, `NAZR_EDGE_TLS_HEADER` = `CloudFront-Viewer-TLS`, `NAZR_PROXY_STRIP_HEADERS` = `x-forwarded-*`, `x-amzn-*`, `x-amz-cf-id`, `via`, `cloudfront-*` plus the name of each configured edge input header, `NAZR_PROXY_HASH_TLS` = `false`. A variable set to a non-empty value overrides the preset. An absent or empty one takes the preset value. The preset applies only when the mode is `proxied`.
- Accepted forms (spec section 8.4). JA4, after trimming and lowercasing: `^[tqd][0-9a-z]{2}[di][0-9]{4}[0-9a-z]{2}_[0-9a-f]{12}_[0-9a-f]{12}$`. JA3, after trimming and lowercasing: 32 hex characters. Client address: an address and a decimal port from 1 to 65535, spelled `ip:port`, `[ipv6]:port` or an unbracketed IPv6 address followed by `:port`, split at the last colon; `parseHostAddr` is not used for it. Edge TLS: at most 128 bytes of printable ASCII. Header order: truncated when its length is 7,680 characters or more.
- Metrics: `nazr_edge_requests_total{trusted}` with the values `true`, `false`, `unchecked`; `nazr_edge_header_order_total{source}` with the values `edge`, `fallback`, `sniffed`; `nazr_fingerprint_parse_errors_total{kind}` gains the kinds `edge_ja4`, `edge_ja3`, `edge_order`, `edge_addr`, `edge_tls`. No label carries an address, a user agent or a key.
- Columns, all nullable, no index: `events.edge_trusted boolean`, `events.client_port integer`, `events.edge_tls text`, `widget_reports.edge_trusted boolean`, `widget_reports.client_port integer`. The edge JA3 goes to the existing `events.ja3_hash`.
- The start-up warning, verbatim: "proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES".
- The per-request chain is `recover -> request ID -> header order -> edge -> metrics`.
- The secret header and its value never reach a log line, a stored component or `header.order`. No task adds an access log or a log statement that prints request headers or an edge header value.
- Backward compatibility (spec section 17): a deployment that sets none of the new variables keeps its thumbmarks, its stored columns and its responses, with four exceptions for Phase A: JA4 validation and lowercasing in proxied mode; the peer check for a deployment whose immediate peer is outside `NAZR_TRUSTED_PROXIES`; one new start-up warning; `NAZR_JA4_HEADER=off`. There is no fifth. Where a new rule would change what such a deployment computes for a request, the task keeps today's read for it: a JA4 header that arrives in two field lines is still read by its first line there (Task 6).
- Secret-shaped test values are the literals this plan names (`edge-edge-edge-edge-1`, `edge-edge-edge-edge-2`, `edge-edge-edge-edge-9`, `smoke-smoke-smoke-smoke`, `e2e-e2e-e2e-e2e-e2e`) or are built with `strings.Repeat`. These pass the repository's gitleaks rules; a literal such as `exactly-16-chars` does not. The commit steps of Tasks 4 to 13 chain the check to the commit, as `{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit ...`: the commit runs when the binary is not installed or it prints `no leaks found`, and does not run on a finding. A finding on a secret-shaped test value is fixed by changing the literal. A finding on a value that is not a secret and must stay as it is, which here means a JA4 or JA3 test vector, is fixed by giving its assignment a line of its own, and never by changing the value: gitleaks reports such a vector when a word that ends in `secret`, `key` or `token` stands directly before its name, as in `secret=$NAZR_PROXY_SECRET ja4=<vector>`. That is why `check_proxied` in Task 11 declares `ja4` on its own line, and those two lines are not joined. `.gitleaks.toml` and `.gitleaksignore` are not edited.
- Never read, search or modify anything under `packages/jb`, and disregard any console output about it.
- Private files stay private: no task reads, quotes, names, stages or links a file under `docs/superpowers/` that git ignores or excludes (`git check-ignore -q <path>` exits 0 for it). No tracked file names a consumer of nazr or carries deployment or log data.
- Go test code in this plan shows declarations only. A new test file starts with its package clause (`package server`; `package main` for `serve_test.go`; `package config` for `preset_test.go`, whose clause and imports are shown) and an import block for what its code uses. An existing test file gains the imports the added code needs. `gofmt` decides the alignment of the table literals.
- Every Go task ends its pass step with `pnpm --filter @nazr/api lint`, the package's own lint script and the one CI runs: `gofmt -l`, `go vet` and `go tool staticcheck`. It exits 0. A finding is fixed in the task that made it, before that task's commit.
- Commits follow `type(scope): subject` with type `feat`, `fix`, `chore`, `docs` or `test` and scope `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs` or `ci`. Every commit step uses `git add` with explicit paths. Work lands on `main` locally. No task pushes, and no release is cut between tasks.

## Review Focus

Each line names an input the spec implies and the test that pins it.

1. **Forged edge headers from a peer that is not the edge** (a caller that reaches the origin directly with well-formed edge headers, with a wrong secret, with the right secret from outside the peer list, or with a PROXY protocol header that claims an address inside the list). Expected: every edge header and the client-IP header are ignored, the client is the socket peer and not the claimed address, the row says `edge_trusted = false`, and the request is still served. Pinned by `TestEdgeTrust`, `TestBeaconUntrustedUsesSocketPeer` and `TestLogUntrustedLimitedBySocketPeer`, Task 5, and by the direct-to-origin half of `TestProxiedBehindFakeEdge`, Task 9.
2. **Missing or duplicated headers on a trusted request** (the secret header sent twice, an input header sent twice because the edge appended to a viewer-sent one, an order header or count header that is absent). Expected: two secret lines are untrusted; a duplicated input is dropped and counted, never first-value-wins, because the first line is the one a viewer can supply; an absent order or count gives the sorted fallback, the same for every failure. The one carve-out is the JA4 header of a deployment that sets none of the new variables: it keeps today's first-line read, so that spec section 17 holds for it. Pinned by `TestEdgeInputDuplicates` and the two-line rows of `TestProxiedJA4Validation`, Task 6, and the absent and duplicated rows of `TestEdgeOrder`, Task 7.
3. **Mixed-case and malformed JA4 values** (uppercase hex from a proxy, surrounding spaces, the 38-character form, a short test string such as `t13d_x`, a header literally named `off`). Expected: a valid value is lowercased so one browser has one `tls.ja4`; anything else is dropped with no `tls` component and an empty `events.ja4`, counted under `edge_ja4`, in a legacy deployment too. Pinned by `TestValidJA4` and `TestProxiedJA4Validation`, Task 6, and `TestEdgeHeaderOff`, Task 4.
4. **HTTP/1.1 and HTTP/2 viewers behind one edge** (the edge reports header names in mixed case for one and lowercase for the other, sends a JA4 that starts with `q`, and always speaks HTTP/1.1 to the origin with its own header order and added names). Expected: the same viewer headers give the same `header.order` in either case, the edge's own order and added names never reach it, a `q` JA4 is accepted, and there is no `h2` component. Pinned by the `q` row of `TestValidJA4`, Task 6, by the case rows of `TestEdgeOrder` and by `TestEdgeAddedHeadersDoNotChangeThumbmark`, Task 7, and by `TestProxiedBehindFakeEdge`, Task 9.
5. **Untrusted requests on every widget path** (a clean report, a report that would be offered the interactive step, an interact call for an offer earned while trusted, an interact call against a report stored as untrusted, and the frame, JWKS, `siteverify`, health and admin calls that arrive without the secret by design). Expected: never a token and never an offer; `interactive_failed` or `invalid` on interact; the token-less routes answer exactly as they do with no check configured. Pinned by `TestWidgetUntrusted`, `TestInteractUntrusted` and `TestUntrustedRoutesStillServed`, Task 8.

---

## File Structure

| File | Responsibility after Phase A |
|---|---|
| `apps/api/migrations/00007_edge.sql` (new) | The five nullable columns. |
| `apps/api/internal/store/events.go`, `widget.go` | `Event` and `WidgetReport` carry the new fields; the INSERTs write them; `UpgradeWidgetReport` refuses a report stored as untrusted. |
| `apps/api/internal/conn/holder.go`, `listener.go` | `PeerAddr`, the socket peer, beside `RemoteAddr`. |
| `apps/api/internal/httpfp/order.go`, `component.go` | `Order` (names plus the exact flag), `EffectiveOrder`, `SortedNames`, `Component`. |
| `apps/api/internal/config/config.go` | The new fields, `off` for the edge header settings, the new validation rules. |
| `apps/api/internal/config/preset.go` (new) | The preset table and `applyPreset`. One entry per preset. |
| `apps/api/internal/server/edge.go` (new) | `edgeConfig` (parsed once per server: peer list, walk list, secret digests, strip set, header names), `edgeResult` (one per request), the trust decision, the validators, the effective header order, the `edge` middleware and `edgeFor`. |
| `apps/api/internal/server/clientip.go` | The client address and port from the edge result. `UnparsedPrefixes`, for the start-up line. |
| `apps/api/internal/server/server.go`, `thumbmark.go`, `beacon.go`, `log.go`, `widget.go`, `interact.go` | Read the edge result. The widget handlers apply the verdict rule. |
| `apps/api/internal/server/metrics.go` | The two new counters and the widened help text. |
| `apps/api/cmd/nazr/serve.go`, `serve_test.go` (new) | The three start-up lines and their test. |
| `apps/api/internal/server/edge_test.go`, `edge_inputs_test.go`, `edge_order_test.go`, `edge_widget_test.go`, `edge_e2e_test.go` (new) | Unit tests per concern, and the real-listener test behind a fake edge. The fake store in `helpers_test.go` mirrors the store's upgrade condition. |
| `apps/demo/e2e/fake-edge.ts` (new), `global-setup.ts`, `helpers.ts`, `hash-agreement-proxied.spec.ts` (new) | A second API in proxied mode behind a `node:http` fake edge, and the two proofs of spec section 8.6. |
| `deploy/compose/compose.proxied.yml` (new), `smoke.sh`, `.env.example` | The proxied override, the `proxied` smoke pass, the commented variables. |
| `docs/deploy-proxied.md` (new) | The deployment guide. |
| `docs/configuration.md`, `docs/protocol.md`, `docs/widget.md`, `docs/signals.md`, `docs/deploy-aws.md`, `docs/deploy-compose.md`, `README.md`, `CLAUDE.md`, `CONTRIBUTING.md` | Describe the behaviour the tasks add. |

---

### Task 1: Migration `00007` and the store fields

**Files:**
- Create: `apps/api/migrations/00007_edge.sql`
- Modify: `apps/api/internal/store/events.go`, `apps/api/internal/store/widget.go`
- Test: `apps/api/internal/store/store_test.go`, `apps/api/internal/store/widget_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `store.Event` gains `EdgeTrusted *bool` (nil stores NULL), `ClientPort int` (0 stores NULL) and `EdgeTLS string` (empty stores NULL). `store.WidgetReport` gains `EdgeTrusted *bool` and `ClientPort int` with the same NULL rules. `UpgradeWidgetReport` returns `ErrNotFound` for a report whose `edge_trusted` is false. `BASE` is the commit this task's commit is made on. Task 14 finds it again as the parent of the commit whose subject is the one in Step 7, so that subject is not reworded.

- [ ] **Step 1: Record the base and check the starting state**

Run: `git rev-parse --abbrev-ref HEAD && git rev-parse HEAD && git status --short && ls apps/api/migrations && git tag --list`
Expected: `main`; a hash, which is `BASE`; no modified tracked file; the migrations `00001` to `00006` and no `00007`; the tags. A seventh migration that is not this one: stop and report, because the spec gives Phase A the number `00007`.

Ruling 8 puts the Phase 0 release before Phase A. When the tag list shows only `v0.1.0`, the Phase 0 release has not been tagged yet. That does not stop this task, but put it in this task's report with the hash: from this task's commit on, every commit on `main` carries Phase A code, so the Phase 0 release is tagged at `BASE` or at an ancestor of it and never at a later commit. The simplest way to keep the ruling is to tag that release before this task commits.

- [ ] **Step 2: Write the failing tests**

In `store_test.go`: set `latestMigration = 7` and add "and edge" to its comment; add the five pairs `{"events", "edge_trusted"}, {"events", "client_port"}, {"events", "edge_tls"}, {"widget_reports", "edge_trusted"}, {"widget_reports", "client_port"}` to the list in `TestMigrateSchema`; add:

```go
func TestEdgeColumnsOnEvents(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "ed", Prefix: "edededed"})
	now := time.Now().UTC()
	no := false
	set, unset := newID(), newID()
	if err := s.InsertEvent(ctx, Event{ID: set, APIKeyID: k.ID, VisitorID: newID(), Thumbmark: "tm", IPHash: "iph",
		EdgeTrusted: &no, ClientPort: 46532, EdgeTLS: "TLSv1.3:TLS_AES_128_GCM_SHA256:sessionResumed", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertEvent(ctx, Event{ID: unset, APIKeyID: k.ID, VisitorID: newID(), Thumbmark: "tm", IPHash: "iph", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var trusted bool
	var port int
	var edgeTLS string
	if err := s.pool.QueryRow(ctx, `SELECT edge_trusted, client_port, edge_tls FROM events WHERE id=$1`, set).Scan(&trusted, &port, &edgeTLS); err != nil ||
		trusted || port != 46532 || edgeTLS != "TLSv1.3:TLS_AES_128_GCM_SHA256:sessionResumed" {
		t.Fatalf("round trip: %v %d %q %v", trusted, port, edgeTLS, err)
	}
	var isNull bool
	if err := s.pool.QueryRow(ctx, `SELECT edge_trusted IS NULL AND client_port IS NULL AND edge_tls IS NULL FROM events WHERE id=$1`, unset).Scan(&isNull); err != nil || !isNull {
		t.Fatalf("expected NULLs: %v %v", isNull, err)
	}
}
```

In `widget_test.go`:

```go
func TestEdgeColumnsOnWidgetReports(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, _ := s.CreateKey(ctx, NewKey{Hash: "ew", Prefix: "ewewewew"})
	now := time.Now().UTC().Truncate(time.Second)
	yes, no := true, false
	trace := json.RawMessage(`{"input": "pointer"}`)
	a := reportV(t, s, WidgetReport{APIKeyID: k.ID, Nonce: "a", Verdict: "inconclusive", EdgeTrusted: &yes, ClientPort: 46532, CreatedAt: now})
	b := reportV(t, s, WidgetReport{APIKeyID: k.ID, Nonce: "b", Verdict: "inconclusive", EdgeTrusted: &no, CreatedAt: now})
	c := reportV(t, s, WidgetReport{APIKeyID: k.ID, Nonce: "c", Verdict: "pass", TokenIssuedAt: &now, CreatedAt: now})

	var trusted bool
	var port int
	if err := s.pool.QueryRow(ctx, `SELECT edge_trusted, client_port FROM widget_reports WHERE id=$1`, a.ID).Scan(&trusted, &port); err != nil || !trusted || port != 46532 {
		t.Fatalf("round trip: %v %d %v", trusted, port, err)
	}
	var isNull bool
	if err := s.pool.QueryRow(ctx, `SELECT edge_trusted IS NULL AND client_port IS NULL FROM widget_reports WHERE id=$1`, c.ID).Scan(&isNull); err != nil || !isNull {
		t.Fatalf("expected NULLs: %v %v", isNull, err)
	}
	// A report stored as untrusted can never be upgraded, in either direction.
	for _, v := range []string{"interactive_failed", "interactive"} {
		at := &now
		if v == "interactive_failed" {
			at = nil
		}
		if _, err := s.UpgradeWidgetReport(ctx, k.ID, b.ID, v, trace, at); !errors.Is(err, ErrNotFound) {
			t.Fatalf("untrusted report upgraded to %s: %v", v, err)
		}
	}
	// Reports inserted with the new columns still scan through RETURNING.
	if got, err := s.UpgradeWidgetReport(ctx, k.ID, a.ID, "interactive", trace, &now); err != nil || got.ID != a.ID || got.Verdict != "interactive" {
		t.Fatalf("trusted upgrade: %+v %v", got, err)
	}
	if got, err := s.MarkWidgetVerified(ctx, k.ID, a.ID); err != nil || got.ID != a.ID {
		t.Fatalf("verify upgraded: %+v %v", got, err)
	}
	if got, err := s.MarkWidgetVerified(ctx, k.ID, c.ID); err != nil || got.ID != c.ID {
		t.Fatalf("verify pass: %+v %v", got, err)
	}
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run, from `apps/api`: `NAZR_TEST_REQUIRE_DB=1 go test ./internal/store -count=1`
Expected: FAIL to compile with "unknown field EdgeTrusted in struct literal".

- [ ] **Step 4: Write `apps/api/migrations/00007_edge.sql`**

```sql
-- +goose Up
ALTER TABLE events ADD COLUMN edge_trusted boolean NULL;
ALTER TABLE events ADD COLUMN client_port integer NULL;
ALTER TABLE events ADD COLUMN edge_tls text NULL;
ALTER TABLE widget_reports ADD COLUMN edge_trusted boolean NULL;
ALTER TABLE widget_reports ADD COLUMN client_port integer NULL;
-- +goose Down
ALTER TABLE widget_reports DROP COLUMN client_port;
ALTER TABLE widget_reports DROP COLUMN edge_trusted;
ALTER TABLE events DROP COLUMN edge_tls;
ALTER TABLE events DROP COLUMN client_port;
ALTER TABLE events DROP COLUMN edge_trusted;
```

- [ ] **Step 5: Add the fields and write them**

`Event` gains the three fields and `WidgetReport` the two, with the types in Interfaces. `InsertEvent` appends `edge_trusted, client_port, edge_tls` as `$21, $22, $23`, and `InsertWidgetReport` appends `edge_trusted, client_port` as `$26, $27`, each mapped to NULL through a local `any` the way `ja3` is in `InsertEvent`. The two new `widget_reports` columns stay out of `widgetReportCols`: `scanWidgetReport` scans that list by position for every `RETURNING`. `UpgradeWidgetReport`'s `WHERE` clause gains `AND edge_trusted IS NOT FALSE`, and its comment says that a report from a request that failed the edge check is never upgraded.

- [ ] **Step 6: Run the tests to verify they pass**

Run, from `apps/api`: `NAZR_TEST_REQUIRE_DB=1 go test ./internal/store -count=1 && go build ./... && pnpm --filter @nazr/api lint`
Expected: `ok  	nazr/api/internal/store`, and the build and the lint script (`gofmt`, `go vet`, `staticcheck`) exit 0. `TestUpgradeWidgetReport` still passes: a NULL `edge_trusted` is not false.

- [ ] **Step 7: Commit**

```bash
git add apps/api/migrations/00007_edge.sql apps/api/internal/store/events.go apps/api/internal/store/widget.go apps/api/internal/store/store_test.go apps/api/internal/store/widget_test.go
git commit -m "feat(api): edge columns on events and widget reports"
```

---

### Task 2: The socket peer on the connection holder

**Files:**
- Modify: `apps/api/internal/conn/holder.go`, `apps/api/internal/conn/listener.go`
- Test: `apps/api/internal/conn/conn_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `conn.Holder.PeerAddr netip.AddrPort` and `conn.HolderView.PeerAddr netip.AddrPort`: the TCP peer of the accepted connection, never the PROXY protocol v2 source. A holder built by a test without it has the zero value, which `IsValid` reports as false.

- [ ] **Step 1: Write the failing tests**

In `conn_test.go`, `summary` gains `PeerAddr string` with the tag `json:"peer_addr"`, and `summaryHandler` sets it to `v.PeerAddr.String()`. Then:

```go
// in TestProxyProtocolSetsRemoteAddr, after the RemoteAddr check
peer, err := netip.ParseAddrPort(s.PeerAddr)
if err != nil || !peer.Addr().IsLoopback() || peer.Port() == 0 || s.PeerAddr == src.String() {
	t.Fatalf("peer addr = %q, want the loopback socket peer and not the PROXY source %s", s.PeerAddr, src)
}

// in TestNoTLSMode, after the RemoteAddr check
if s.PeerAddr != s.RemoteAddr {
	t.Fatalf("peer addr %q, remote addr %q: want equal without PROXY protocol", s.PeerAddr, s.RemoteAddr)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/conn -run 'TestProxyProtocolSetsRemoteAddr|TestNoTLSMode' -count=1`
Expected: FAIL to compile with "v.PeerAddr undefined".

- [ ] **Step 3: Add `PeerAddr`**

`Holder` and `HolderView` gain `PeerAddr netip.AddrPort` next to `RemoteAddr`. `(*listener).Accept` sets `PeerAddr: addrPort(c.RemoteAddr())` beside `RemoteAddr`. `Snapshot` copies it. `rawConn.start` in `peek.go` is not edited: it keeps overwriting only `RemoteAddr` from PROXY v2. The field's comment says why the two differ: a PROXY header is a claim by the peer.

- [ ] **Step 4: Run the tests to verify they pass**

Run, from `apps/api`: `go test -race ./internal/conn -count=1 && go build ./... && pnpm --filter @nazr/api lint`
Expected: `ok  	nazr/api/internal/conn`, build and lint exit 0.

- [ ] **Step 5: Commit**

```bash
git add apps/api/internal/conn/holder.go apps/api/internal/conn/listener.go apps/api/internal/conn/conn_test.go
git commit -m "feat(api): keep the socket peer on the connection holder"
```

---

### Task 3: A header order input that can say "exactly this"

**Files:**
- Modify: `apps/api/internal/httpfp/order.go`, `apps/api/internal/httpfp/component.go`, `apps/api/internal/server/thumbmark.go` (one call)
- Test: `apps/api/internal/httpfp/httpfp_test.go`, `apps/api/internal/server/server_test.go` (two calls)

**Interfaces:**
- Consumes: nothing.
- Produces, in package `httpfp`:
  - `type Order struct { Names []string; Exact bool }`. `Exact` false means today's rule: an empty `Names` is "no capture". `Exact` true means `Names` is the order even when it is empty.
  - `func EffectiveOrder(r *http.Request, o Order) []string`
  - `func Component(r *http.Request, o Order) map[string]any`
  - `func SortedNames(r *http.Request, skip func(name string) bool) []string`: the keys of `r.Header` in Go's canonical case, without those for which `skip` returns true (`skip` may be nil), sorted with `sort.Strings`. It is the only implementation of the sorted fallback.

  The `[]string` forms of `EffectiveOrder` and `Component` do not survive.

- [ ] **Step 1: Write the failing tests**

In `httpfp_test.go`, change every existing call to the new form with `Exact` unset (`EffectiveOrder(r, Order{Names: in})`, `Component(r, Order{Names: order})`, `Component(r, Order{})`), so the existing assertions pin that the default behaviour is unchanged. Add `"strings"` to the file's imports (`TestSortedNames` uses it; the file imports `maps`, `net/http`, `net/http/httptest`, `reflect`, `slices` and `testing` today), and add:

```go
func TestEffectiveOrderExact(t *testing.T) {
	r, _ := chromeReq()
	// Exact and empty: an empty order, not the sorted fallback.
	for _, names := range [][]string{nil, {}} {
		if got := EffectiveOrder(r, Order{Names: names, Exact: true}); got == nil || len(got) != 0 {
			t.Fatalf("exact empty order %#v, want empty and no fallback", got)
		}
	}
	if o := Component(r, Order{Exact: true})["order"].([]string); o == nil || len(o) != 0 {
		t.Fatalf("component order %#v, want an empty list", o)
	}
	// Exact and non-empty: used as given, pseudo and empty names still dropped.
	got := EffectiveOrder(r, Order{Names: []string{":method", "Via", "", "accept"}, Exact: true})
	if !reflect.DeepEqual(got, []string{"Via", "accept"}) {
		t.Fatalf("exact order %v", got)
	}
}

func TestSortedNames(t *testing.T) {
	r, _ := chromeReq()
	all := []string{"Accept", "Accept-Language", "Cookie", "Host", "Referer", "User-Agent"}
	if got := SortedNames(r, nil); !reflect.DeepEqual(got, all) {
		t.Fatalf("all names %v", got)
	}
	if got := EffectiveOrder(r, Order{}); !reflect.DeepEqual(got, SortedNames(r, nil)) {
		t.Fatalf("fallback %v differs from SortedNames", got)
	}
	skip := func(n string) bool { return strings.EqualFold(n, "cookie") || strings.EqualFold(n, "referer") }
	if got := SortedNames(r, skip); !reflect.DeepEqual(got, []string{"Accept", "Accept-Language", "Host", "User-Agent"}) {
		t.Fatalf("skipped names %v", got)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/httpfp -count=1`
Expected: FAIL to compile with "undefined: Order".

- [ ] **Step 3: Implement `Order`, `SortedNames`, and the new `EffectiveOrder` and `Component` signatures**

`EffectiveOrder` takes the fallback only when `!o.Exact && len(o.Names) == 0`, and gets it from `SortedNames(r, nil)`. The filter that drops empty names and names starting with `:` applies in both cases. `Component` passes its `Order` through. The package comment of `order.go` describes the two meanings of an empty order.

- [ ] **Step 4: Follow the signature at the three call sites**

`serverComponents` in `thumbmark.go` calls `httpfp.Component(r, httpfp.Order{Names: order})`. The two calls in `server_test.go` (in `TestThumbmarkHappyPath` and in the test that builds `"header": httpfp.Component(r, testHeaderOrder)`) wrap their order the same way. No behaviour changes in this task.

- [ ] **Step 5: Run the tests to verify they pass**

Run, from `apps/api`: `go test ./internal/httpfp ./internal/server -count=1 && pnpm --filter @nazr/api lint`
Expected: both packages `ok`, lint exit 0.

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/httpfp/order.go apps/api/internal/httpfp/component.go apps/api/internal/httpfp/httpfp_test.go apps/api/internal/server/thumbmark.go apps/api/internal/server/server_test.go
git commit -m "feat(api): header order input with an exact flag"
```

---

### Task 4: Configuration: the new variables, `off`, the preset and validation

**Files:**
- Create: `apps/api/internal/config/preset.go`, `apps/api/internal/config/preset_test.go`
- Modify: `apps/api/internal/config/config.go`
- Test: `apps/api/internal/config/config_test.go`, `apps/api/internal/config/preset_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces, on `config.Config` (field, `env` tag, extra tags):

  | Field | Tag |
  |---|---|
  | `ProxySecretHeader string` | `env:"NAZR_PROXY_SECRET_HEADER"` |
  | `ProxySecret []string` | `env:"NAZR_PROXY_SECRET" secret:"true"` |
  | `JA3Header string` | `env:"NAZR_JA3_HEADER"` |
  | `HeaderOrderHeader string` | `env:"NAZR_HEADER_ORDER_HEADER"` |
  | `HeaderCountHeader string` | `env:"NAZR_HEADER_COUNT_HEADER"` |
  | `ClientAddrHeader string` | `env:"NAZR_CLIENT_ADDR_HEADER"` |
  | `EdgeTLSHeader string` | `env:"NAZR_EDGE_TLS_HEADER"` |
  | `ProxyStripHeaders []string` | `env:"NAZR_PROXY_STRIP_HEADERS"` |
  | `ProxyHashTLS bool` | `env:"NAZR_PROXY_HASH_TLS" envDefault:"true"` |
  | `ProxyPreset string` | `env:"NAZR_PROXY_PRESET"` |

  After `Load`, an edge header field (`JA4Header`, `JA3Header`, `HeaderOrderHeader`, `HeaderCountHeader`, `ClientAddrHeader`, `EdgeTLSHeader`) that is empty means "this input is disabled". Later tasks test only for the empty string. In `preset.go`: `var presets map[string]map[string]string` (preset name, then variable name to value in environment syntax), `func knownPreset(name string) bool`, and `func applyPreset(c *Config, environ map[string]string)`.

- [ ] **Step 1: Write the failing tests**

In `preset_test.go`:

```go
package config

import (
	"reflect"
	"strings"
	"testing"
)

func mustLoad(t *testing.T, m map[string]string) Config {
	t.Helper()
	c, err := Load(lookupFrom(m))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var cloudfrontStrip = []string{"x-forwarded-*", "x-amzn-*", "x-amz-cf-id", "via", "cloudfront-*",
	"cloudfront-viewer-ja4-fingerprint", "cloudfront-viewer-ja3-fingerprint", "cloudfront-viewer-header-order",
	"cloudfront-viewer-header-count", "cloudfront-viewer-address", "cloudfront-viewer-tls"}

func TestPresetCloudfront(t *testing.T) {
	// Absent and empty variables take the preset value. Compose produces the empty shape (${VAR:-}).
	c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
		"NAZR_JA3_HEADER": "", "NAZR_PROXY_STRIP_HEADERS": " "})
	if c.JA4Header != "CloudFront-Viewer-JA4-Fingerprint" || c.JA3Header != "CloudFront-Viewer-JA3-Fingerprint" ||
		c.HeaderOrderHeader != "CloudFront-Viewer-Header-Order" || c.HeaderCountHeader != "CloudFront-Viewer-Header-Count" ||
		c.ClientAddrHeader != "CloudFront-Viewer-Address" || c.EdgeTLSHeader != "CloudFront-Viewer-TLS" || c.ProxyHashTLS {
		t.Fatalf("preset values: %+v", c)
	}
	if !reflect.DeepEqual(c.ProxyStripHeaders, cloudfrontStrip) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("preset alone must validate: %v", err)
	}
}

func TestPresetDoesNotOverrideSetVariables(t *testing.T) {
	c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
		"NAZR_JA4_HEADER": "x-ja4", "NAZR_PROXY_HASH_TLS": "true", "NAZR_PROXY_STRIP_HEADERS": "via, X-Extra-*"})
	if c.JA4Header != "x-ja4" || !c.ProxyHashTLS {
		t.Fatalf("explicit values lost: %q %v", c.JA4Header, c.ProxyHashTLS)
	}
	// An explicit strip list replaces the preset's and does not extend it.
	if !reflect.DeepEqual(c.ProxyStripHeaders, []string{"via", "X-Extra-*"}) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
	// A header the operator renamed is in the preset's strip list under its own name.
	c = mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront", "NAZR_JA4_HEADER": "X-Edge-JA4"})
	if c.ProxyStripHeaders[5] != "x-edge-ja4" || len(c.ProxyStripHeaders) != len(cloudfrontStrip) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
}

func TestPresetOnlyInProxiedMode(t *testing.T) {
	for _, mode := range []string{"terminate", "plain", ""} {
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": mode, "NAZR_PROXY_PRESET": "cloudfront"})
		if c.JA4Header != "x-ja4" || c.JA3Header != "" || c.HeaderOrderHeader != "" || len(c.ProxyStripHeaders) != 0 || !c.ProxyHashTLS {
			t.Fatalf("mode %q: preset applied: %+v", mode, c)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("mode %q: a known preset outside proxied mode is ignored, not an error: %v", mode, err)
		}
	}
}

func TestPresetUnknown(t *testing.T) {
	for _, mode := range []string{"proxied", "terminate"} {
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": mode, "NAZR_PROXY_PRESET": "nosuchpreset"})
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_PRESET") {
			t.Fatalf("mode %s: want an error naming NAZR_PROXY_PRESET, got %v", mode, err)
		}
	}
}

func TestEdgeHeaderOff(t *testing.T) {
	for _, v := range []string{"off", "OFF", " Off "} {
		// Without a preset: off disables the JA4 input instead of naming a header called "off".
		if c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_JA4_HEADER": v}); c.JA4Header != "" {
			t.Fatalf("%q: JA4Header = %q, want disabled", v, c.JA4Header)
		}
		// Under a preset: off wins over the preset value, and a count header without an order header is harmless.
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
			"NAZR_HEADER_ORDER_HEADER": v, "NAZR_EDGE_TLS_HEADER": v})
		if c.HeaderOrderHeader != "" || c.EdgeTLSHeader != "" || c.HeaderCountHeader != "CloudFront-Viewer-Header-Count" {
			t.Fatalf("%q: %q %q %q", v, c.HeaderOrderHeader, c.EdgeTLSHeader, c.HeaderCountHeader)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		// A disabled input is not in the preset's strip list.
		for _, n := range c.ProxyStripHeaders {
			if n == "cloudfront-viewer-header-order" || n == "cloudfront-viewer-tls" || n == "off" {
				t.Fatalf("%q: strip list names a disabled input: %v", v, c.ProxyStripHeaders)
			}
		}
	}
	// An empty value still means the default.
	if c := mustLoad(t, map[string]string{"NAZR_JA4_HEADER": ""}); c.JA4Header != "x-ja4" {
		t.Fatalf("empty JA4 header = %q, want the default", c.JA4Header)
	}
}
```

In `config_test.go`, add `"NAZR_PROXY_SECRET": "edge-edge-edge-edge-1,edge-edge-edge-edge-2"` to the `secrets` map of `TestRedactedHidesSecrets`, extend `TestLoadDefaults` with `c.ProxyHashTLS == true`, `c.ProxyPreset == ""`, `c.ProxySecretHeader == ""`, `len(c.ProxySecret) == 0` and `len(c.ProxyStripHeaders) == 0`, and add:

```go
func TestValidateProxySecret(t *testing.T) {
	const a, b = "edge-edge-edge-edge-1", "edge-edge-edge-edge-2"
	bad := []map[string]string{
		{"NAZR_PROXY_SECRET": a},                        // secret without a header
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify"}, // header without a secret
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": strings.Repeat("s", 15)},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a + "," + b + "," + a},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a + "," + strings.Repeat("s", 15)},
	}
	for _, env := range bad {
		if err := mustLoad(t, env).Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_SECRET") {
			t.Errorf("%v: want an error naming NAZR_PROXY_SECRET, got %v", env, err)
		}
	}
	good := []map[string]string{
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a},
		{"NAZR_PROXY_SECRET_HEADER": "X-Origin-Verify", "NAZR_PROXY_SECRET": " " + a + " , " + b},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": strings.Repeat("s", 16)},
	}
	for _, env := range good {
		c := mustLoad(t, env)
		if err := c.Validate(); err != nil {
			t.Errorf("%v: %v", env, err)
		}
	}
	if c := mustLoad(t, good[1]); !reflect.DeepEqual(c.ProxySecret, []string{a, b}) {
		t.Errorf("secrets not trimmed: %q", c.ProxySecret)
	}
}

func TestValidateProxySecretHeaderName(t *testing.T) {
	base := func(name string, extra map[string]string) map[string]string {
		m := map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_SECRET": "edge-edge-edge-edge-1", "NAZR_PROXY_SECRET_HEADER": name}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, name := range []string{"user-agent", "Accept", "accept-encoding", "accept-language", "sec-ch-ua", "Sec-CH-UA-Platform",
		"cookie", "referer", "host", "origin", "content-type", "content-length", "x-api-key", "Authorization",
		"x-ja4", "X-Forwarded-For"} {
		if err := mustLoad(t, base(name, nil)).Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_SECRET_HEADER") {
			t.Errorf("%s: want an error naming NAZR_PROXY_SECRET_HEADER, got %v", name, err)
		}
	}
	// Each configured edge input header is refused as well.
	for k, name := range map[string]string{"NAZR_JA3_HEADER": "x-edge-ja3", "NAZR_HEADER_ORDER_HEADER": "x-edge-order",
		"NAZR_HEADER_COUNT_HEADER": "x-edge-count", "NAZR_CLIENT_ADDR_HEADER": "x-edge-addr", "NAZR_EDGE_TLS_HEADER": "x-edge-tls"} {
		if err := mustLoad(t, base(strings.ToUpper(name), map[string]string{k: name})).Validate(); err == nil {
			t.Errorf("%s=%s accepted as the secret header too", k, name)
		}
	}
	// x-ja4 is free once the JA4 input is off.
	if err := mustLoad(t, base("x-ja4", map[string]string{"NAZR_JA4_HEADER": "off"})).Validate(); err != nil {
		t.Errorf("x-ja4 with the JA4 input off: %v", err)
	}
	// Under the cloudfront preset the edge cannot add these names.
	for _, name := range []string{"x-amz-origin-auth", "X-Edge-Auth", "cloudfront-viewer-tls"} {
		if err := mustLoad(t, base(name, map[string]string{"NAZR_PROXY_PRESET": "cloudfront"})).Validate(); err == nil {
			t.Errorf("%s accepted under the cloudfront preset", name)
		}
	}
	if err := mustLoad(t, base("x-amz-origin-auth", nil)).Validate(); err != nil {
		t.Errorf("x-amz- name without the preset: %v", err)
	}
	if err := mustLoad(t, base("x-origin-verify", map[string]string{"NAZR_PROXY_PRESET": "cloudfront"})).Validate(); err != nil {
		t.Errorf("x-origin-verify under the preset: %v", err)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/config -count=1`
Expected: FAIL to compile with "c.JA3Header undefined".

- [ ] **Step 3: Add the fields and the `off` rule to `config.go`**

The ten fields of Interfaces go into the Core group beside `JA4Header`. In `Load`, after the existing `off` handling of the two listener addresses, each of the six edge header settings whose raw environment value equals `off` after `strings.TrimSpace`, case-insensitively, is set to the empty string. The decision reads the raw value in `environ`, not the parsed field, and applies in every mode. `AddrOff` is the constant compared against, and its comment is widened to name the edge header settings.

- [ ] **Step 4: Write `preset.go` and call it from `Load`**

```go
// presets maps a preset name to the values it supplies, keyed by variable
// name and written as the environment would write them. A preset is a table
// of values for the proxied-mode variables and nothing else. Adding one takes
// an entry here, its table in docs/configuration.md and a case in preset_test.go.
var presets = map[string]map[string]string{
	"cloudfront": {
		"NAZR_JA4_HEADER":          "CloudFront-Viewer-JA4-Fingerprint",
		"NAZR_JA3_HEADER":          "CloudFront-Viewer-JA3-Fingerprint",
		"NAZR_HEADER_ORDER_HEADER": "CloudFront-Viewer-Header-Order",
		"NAZR_HEADER_COUNT_HEADER": "CloudFront-Viewer-Header-Count",
		"NAZR_CLIENT_ADDR_HEADER":  "CloudFront-Viewer-Address",
		"NAZR_EDGE_TLS_HEADER":     "CloudFront-Viewer-TLS",
		"NAZR_PROXY_STRIP_HEADERS": "x-forwarded-*,x-amzn-*,x-amz-cf-id,via,cloudfront-*",
		"NAZR_PROXY_HASH_TLS":      "false",
	},
}
```

`applyPreset(c *Config, environ map[string]string)` is called by `Load` after the `off` rule of Step 3. It does nothing unless `c.TLSMode == "proxied"` and `knownPreset(c.ProxyPreset)`. For each variable in the preset's table whose raw value in `environ` is absent or empty after `strings.TrimSpace`, it sets the field that carries that `env` tag to the table's value, parsed by the field's type. A variable whose raw value is `off` counts as set and stays disabled. When the strip list came from the table, it is then extended with the lowercased name of each edge header field that is non-empty at that point, in the order JA4, JA3, order, count, client address, edge TLS, skipping a name already in the list. The server never looks at the preset: everything it needs is in the fields. The preset name is matched exactly and is case-sensitive.

- [ ] **Step 5: Add the validation rules to `Validate`**

Each message starts with the variable name, as the existing ones do. The rules hold in every mode:

1. `NAZR_PROXY_PRESET`: non-empty and not `knownPreset`.
2. `NAZR_PROXY_SECRET_HEADER and NAZR_PROXY_SECRET: set both or neither`.
3. `NAZR_PROXY_SECRET`: more than two values, or a value shorter than 16 characters (`utf8.RuneCountInString`). The values are already trimmed by `cleanList`. The message never contains a value.
4. `NAZR_PROXY_SECRET_HEADER`, compared case-insensitively after trimming: equal to `user-agent`, `accept`, `accept-encoding`, `accept-language`, `cookie`, `referer`, `host`, `origin`, `content-type`, `content-length`, `x-api-key` or `authorization`; starting with `sec-ch-ua`; equal to a non-empty edge header field or to `ClientIPHeader`; and, when `ProxyPreset` is `cloudfront`, starting with `x-amz-` or `x-edge-`.

No rule requires an order header when a count header is set, and no rule is added for `NAZR_TRUSTED_PROXIES`.

- [ ] **Step 6: Confirm the two unverified strip names against the edge's documentation**

Spec section 8.3 asks the builder to confirm that CloudFront adds `x-amz-cf-id` and `via` to an origin request, in the CloudFront developer guide's description of request headers it adds or changes for a custom origin. Both entries stay in the table whatever the page says, because they are the spec's values. The result for each name is one of three words: `confirmed` (the page lists the name among the headers CloudFront adds to an origin request), `not confirmed` (the page was read and does not), or `not checked` (the page could not be read, for example because this session has no web access). The two results go into the body of this task's commit, in the command of Step 8, and into this task's report. A name that is `not confirmed` or `not checked` is reported to the owner.

- [ ] **Step 7: Run the tests to verify they pass**

Run, from `apps/api`: `go test ./internal/config -count=1 && go build ./... && go test ./internal/server ./cmd/nazr -count=1 && pnpm --filter @nazr/api lint`
Expected: every package `ok`, lint exit 0. The server still reads `JA4Header` as before, so no server test changes.

- [ ] **Step 8: Commit**

Each `<result>` is the word from Step 6.

```bash
git add apps/api/internal/config/config.go apps/api/internal/config/preset.go apps/api/internal/config/preset_test.go apps/api/internal/config/config_test.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(api): proxied-mode edge settings, the cloudfront preset and their validation" \
  -m "Strip names checked against the CloudFront developer guide: x-amz-cf-id <result>, via <result>."
```

---

### Task 5: Edge trust: the middleware, the socket-peer client and the secret's hygiene

**Files:**
- Create: `apps/api/internal/server/edge.go`, `apps/api/internal/server/edge_test.go`, `apps/api/cmd/nazr/serve_test.go`
- Modify: `apps/api/internal/server/server.go`, `clientip.go`, `thumbmark.go`, `beacon.go`, `log.go`, `widget.go`, `metrics.go` (all in `apps/api/internal/server/`), `apps/api/cmd/nazr/serve.go`
- Test: `apps/api/internal/server/edge_test.go`, `apps/api/internal/server/server_test.go`, `apps/api/cmd/nazr/serve_test.go`

**Interfaces:**
- Consumes: `conn.Holder.PeerAddr` (Task 2); `httpfp.Order`, `httpfp.SortedNames` (Task 3); `Config.ProxySecretHeader`, `Config.ProxySecret`, `Config.TrustedProxies`, `Config.JA4Header` (Task 4); `store.Event.EdgeTrusted`, `store.Event.ClientPort`, `store.WidgetReport.EdgeTrusted`, `store.WidgetReport.ClientPort` (Task 1).
- Produces, in package `server`:

  ```go
  // edgeConfig is everything the edge check needs, parsed once when the server is built.
  type edgeConfig struct{ /* peers and walk ([]netip.Prefix), secret digests, strip set, header names, flags */ }
  func newEdgeConfig(cfg config.Config) *edgeConfig
  // evaluate decides trust for one request and reads its edge inputs. It deletes
  // the secret header from r.Header. sniffed is what requestOrder(r) returned.
  func (ec *edgeConfig) evaluate(r *http.Request, h *conn.Holder, sniffed []string) *edgeResult

  type edgeResult struct {
  	proxied bool           // NAZR_TLS_MODE=proxied
  	checked bool           // proxied, and a peer list or a secret is configured
  	trusted bool           // the configured checks passed; false when !checked
  	peer    netip.AddrPort // the socket peer, unmapped, no zone; zero when unknown
  	ja4     string         // the edge JA4 in effect; "" when absent, disabled or not usable
  	order   httpfp.Order   // the effective header order
  }
  func (er *edgeResult) usable() bool      // proxied && (!checked || trusted): edge inputs may be read
  func (er *edgeResult) untrusted() bool   // checked && !trusted
  func (er *edgeResult) trustedPtr() *bool // the value of edge_trusted: nil when !checked
  func (er *edgeResult) label() string     // "true", "false" or "unchecked"

  type stripSet struct{ /* exact names and prefixes, lowercase */ }
  func newStripSet(entries []string) stripSet
  func (s stripSet) has(name string) bool // case-insensitive; an entry ending in * is a prefix match

  func (s *server) edge(next http.Handler) http.Handler // the middleware
  func (s *server) edgeFor(r *http.Request) *edgeResult // from the context, else computed on demand
  func (ec *edgeConfig) client(r *http.Request, h *conn.Holder, er *edgeResult) (netip.Addr, int)
  func (s *server) clientIP(r *http.Request, er *edgeResult) (netip.Addr, int, conn.HolderView)
  func serverComponents(r *http.Request, view conn.HolderView, er *edgeResult, cfg config.Config, addr netip.Addr, lookup ipintel.Lookup) (map[string]any, string)
  ```

  `server` gains the field `edgeCfg *edgeConfig`, set in `New`. `metrics.go` gains `edgeRequestsTotal` (label `trusted`). `clientip.go` gains the exported `func UnparsedPrefixes(list []string) int`: how many entries of a list `parsePrefixes` drops. `cmd/nazr` gains `func logProxyNotices(cfg config.Config, logger *slog.Logger)`. Test helpers in `edge_test.go` that later tasks use: the constants `edgeSecretHeader`, `edgeSecretA`, `edgeSecretB`, `edgeJA4`, and `proxiedEnv`, `withSecrets`, `withPeers`, `edgeReq`, `metricValue`. `proxiedJA4` no longer exists. `ClientIP(r, holder, cfg)` and `requestOrder(r)` keep their signatures.

- [ ] **Step 1: Write the test helpers and the failing tests in `edge_test.go`**

```go
const (
	edgeSecretHeader = "x-origin-verify"
	edgeSecretA      = "edge-edge-edge-edge-1"
	edgeSecretB      = "edge-edge-edge-edge-2"
	edgeJA4          = "t13d1516h2_8daaf6152771_02713d6af862"
)

// proxiedEnv is newEnv in proxied mode. The mutators run after config.Load,
// so they set fields directly and no preset is applied.
func proxiedEnv(t *testing.T, muts ...func(c *config.Config)) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode = "proxied"
		for _, m := range muts {
			m(c)
		}
	})
}

func withSecrets(vals ...string) func(c *config.Config) {
	return func(c *config.Config) { c.ProxySecretHeader, c.ProxySecret = edgeSecretHeader, vals }
}

func withPeers(c *config.Config) { c.TrustedProxies = []string{"10.0.0.0/8"} }

// edgeReq is a /thumbmark request from 203.0.113.42:5555 that carries the
// legacy edge headers: a JA4 and a client IP.
func edgeReq(t *testing.T, e *env) *http.Request {
	t.Helper()
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set("x-ja4", edgeJA4)
	r.Header.Set("X-Forwarded-For", "192.0.2.9")
	return r
}

// metricValue returns one series' value from the /metrics output, 0 when absent.
// Counters are process-wide, so tests compare a value before and after.
func metricValue(t *testing.T, series string) float64 {
	t.Helper()
	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for line := range strings.Lines(w.Body.String()) {
		if rest, ok := strings.CutPrefix(line, series+" "); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
			if err != nil {
				t.Fatalf("%s: %v", series, err)
			}
			return v
		}
	}
	return 0
}

func TestEdgeTrust(t *testing.T) {
	two := withSecrets(edgeSecretA, edgeSecretB)
	send := func(vals ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[http.CanonicalHeaderKey(edgeSecretHeader)] = vals }
	}
	from := func(remote string, next func(*http.Request)) func(*http.Request) {
		return func(r *http.Request) {
			r.RemoteAddr = remote
			if next != nil {
				next(r)
			}
		}
	}
	claimed := &conn.Holder{RemoteAddr: netip.MustParseAddrPort("10.0.0.5:443"), PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	yes, no := true, false
	type cfgs = []func(*config.Config)
	cases := []struct {
		name    string
		cfg     cfgs
		mod     func(*http.Request)
		holder  *conn.Holder
		trusted *bool  // want events.edge_trusted
		ip      string // want components.ip.address; "" for no ip component
		port    int    // want events.client_port
	}{
		{"forged: no secret header", cfgs{two}, nil, nil, &no, "203.0.113.42", 0},
		{"forged: wrong secret", cfgs{two}, send("edge-edge-edge-edge-9"), nil, &no, "203.0.113.42", 0},
		{"forged: a prefix of the secret", cfgs{two}, send(edgeSecretA[:16]), nil, &no, "203.0.113.42", 0},
		{"forged: right secret from outside the peer list", cfgs{two, withPeers}, send(edgeSecretA), nil, &no, "203.0.113.42", 0},
		{"forged: the secret header twice", cfgs{two}, send(edgeSecretA, edgeSecretA), nil, &no, "203.0.113.42", 0},
		{"forged: unparseable RemoteAddr with a peer list", cfgs{withPeers}, from("garbage", nil), nil, &no, "", 0},
		{"forged: PROXY protocol claims an address inside the list", cfgs{withPeers}, nil, claimed, &no, "203.0.113.42", 5555},
		{"trusted: first of two secrets", cfgs{two}, send(edgeSecretA), nil, &yes, "192.0.2.9", 0},
		{"trusted: second of two secrets", cfgs{two}, send(edgeSecretB), nil, &yes, "192.0.2.9", 0},
		{"trusted: secret only", cfgs{withSecrets(edgeSecretA)}, send(edgeSecretA), nil, &yes, "192.0.2.9", 0},
		{"trusted: peer only", cfgs{withPeers}, from("10.0.0.1:443", nil), nil, &yes, "192.0.2.9", 0},
		{"trusted: peer and secret", cfgs{two, withPeers}, from("10.0.0.1:443", send(edgeSecretB)), nil, &yes, "192.0.2.9", 0},
		{"legacy: no check configured", nil, nil, nil, nil, "192.0.2.9", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := proxiedEnv(t, tc.cfg...)
			r := edgeReq(t, e)
			if tc.mod != nil {
				tc.mod(r)
			}
			if tc.holder != nil {
				r = r.WithContext(WithHolder(r.Context(), tc.holder))
			}
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: a request that fails the check is served, not rejected: %s", w.Code, w.Body.String())
			}
			resp, ev := decodeResp(t, w), e.store.events[0]
			honoured := tc.trusted == nil || *tc.trusted
			wantJA4 := ""
			if honoured {
				wantJA4 = edgeJA4
			}
			if tlsc, _ := path(resp, "components", "tls").(map[string]any); ev.JA4 != wantJA4 || (tlsc != nil) != honoured {
				t.Fatalf("event ja4 %q, tls component %v, edge headers honoured %v", ev.JA4, tlsc, honoured)
			}
			if got, _ := path(resp, "components", "ip", "address").(string); got != tc.ip {
				t.Fatalf("client address %q, want %q", got, tc.ip)
			}
			if (ev.EdgeTrusted == nil) != (tc.trusted == nil) || (tc.trusted != nil && *ev.EdgeTrusted != *tc.trusted) {
				t.Fatalf("edge_trusted %v, want %v", ev.EdgeTrusted, tc.trusted)
			}
			if ev.ClientPort != tc.port {
				t.Fatalf("client_port %d, want %d", ev.ClientPort, tc.port)
			}
		})
	}
}

func TestEdgeInactiveOutsideProxiedMode(t *testing.T) {
	before := metricValue(t, `nazr_edge_requests_total{trusted="false"}`)
	e := newEnv(t, func(c *config.Config, _ *fakeStore) { withSecrets(edgeSecretA)(c); withPeers(c) }) // terminate mode
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set(edgeSecretHeader, "edge-edge-edge-edge-9")
	w := e.do(r.WithContext(WithHolder(r.Context(), fullHolder(t))))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	ev := e.store.events[0]
	if ev.EdgeTrusted != nil || ev.ClientPort != 5555 || ev.JA4 == "" {
		t.Fatalf("terminate mode: edge_trusted %v, client_port %d, ja4 %q", ev.EdgeTrusted, ev.ClientPort, ev.JA4)
	}
	if after := metricValue(t, `nazr_edge_requests_total{trusted="false"}`); after != before {
		t.Fatalf("edge counter moved outside proxied mode: %v to %v", before, after)
	}
}

func TestEdgeRequestsCounter(t *testing.T) {
	val := func(l string) float64 { return metricValue(t, `nazr_edge_requests_total{trusted="`+l+`"}`) }
	yes, no, unchecked := val("true"), val("false"), val("unchecked")
	e := proxiedEnv(t, withSecrets(edgeSecretA))
	r := edgeReq(t, e)
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	e.do(r)
	e.do(edgeReq(t, e))
	// Every route counts: a health check arrives without the secret by design and is served.
	if w := e.do(httptest.NewRequest(http.MethodGet, "/healthz", nil)); w.Code != http.StatusOK {
		t.Fatalf("healthz %d", w.Code)
	}
	legacy := proxiedEnv(t)
	legacy.do(edgeReq(t, legacy))
	if val("true") != yes+1 || val("false") != no+2 || val("unchecked") != unchecked+1 {
		t.Fatalf("true %v->%v false %v->%v unchecked %v->%v", yes, val("true"), no, val("false"), unchecked, val("unchecked"))
	}
}

func TestEdgeSecretHygiene(t *testing.T) {
	e := newEnvLogging(t, func(c *config.Config, _ *fakeStore) {
		c.TLSMode, c.StoreComponents = "proxied", true
		withSecrets(edgeSecretA)(c)
	})
	// The sniffed order of the edge's request names the secret header.
	h := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	h.PushOrder(http.MethodPost, append(slices.Clone(testHeaderOrder), edgeSecretHeader))
	r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	w := e.do(r.WithContext(WithHolder(r.Context(), h)))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	order, _ := path(decodeResp(t, w), "components", "header", "order").([]any)
	if len(order) != len(testHeaderOrder) || slices.Contains(order, any(edgeSecretHeader)) {
		t.Fatalf("header.order %v: want the sniffed order without the secret header", order)
	}
	for name, s := range map[string]string{"response": w.Body.String(), "stored components": string(e.store.events[0].Components), "log": e.logs.String()} {
		if strings.Contains(strings.ToLower(s), edgeSecretHeader) || strings.Contains(s, edgeSecretA) {
			t.Fatalf("%s carries the secret header or its value", name)
		}
	}

	// After the middleware the handler sees no secret header, trusted or not.
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	withSecrets(edgeSecretA)(&cfg)
	s := &server{Deps: Deps{Cfg: cfg}, edgeCfg: newEdgeConfig(cfg)}
	for _, v := range []string{edgeSecretA, "edge-edge-edge-edge-9"} {
		var seen []string
		var er *edgeResult
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen, er = r.Header.Values(edgeSecretHeader), s.edgeFor(r)
		})
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.Header.Set(edgeSecretHeader, v)
		s.edge(next).ServeHTTP(httptest.NewRecorder(), r)
		if len(seen) != 0 || er == nil || er.trusted != (v == edgeSecretA) {
			t.Fatalf("secret %q: header still present %v, result %+v", v, seen, er)
		}
	}
}

func TestSecretOnlyLeavesThumbmarkUnchanged(t *testing.T) {
	run := func(e *env, secret bool, sniffed []string) string {
		r := edgeReq(t, e)
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if sniffed != nil {
			h := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
			h.PushOrder(http.MethodPost, sniffed)
			r = r.WithContext(WithHolder(r.Context(), h))
		}
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w)["thumbmark"].(string)
	}
	legacyOrder := append(slices.Clone(testHeaderOrder), "x-ja4", "x-forwarded-for")
	for _, sniffed := range [][]string{nil, legacyOrder} {
		withSecret := sniffed
		if sniffed != nil {
			withSecret = append(slices.Clone(sniffed), edgeSecretHeader)
		}
		a := run(proxiedEnv(t), false, sniffed)
		b := run(proxiedEnv(t, withSecrets(edgeSecretA)), true, withSecret)
		if a != b {
			t.Fatalf("sniffed %v: thumbmark %s without the secret, %s with it", sniffed != nil, a, b)
		}
	}
}

func TestStripSet(t *testing.T) {
	s := newStripSet([]string{"Via", " x-forwarded-* ", "", "cloudfront-*"})
	for name, want := range map[string]bool{"via": true, "VIA": true, "X-Forwarded-For": true, "x-forwarded-": true,
		"CloudFront-Viewer-TLS": true, "viaduct": false, "x-forward": false, "accept": false, "": false} {
		if s.has(name) != want {
			t.Errorf("has(%q) = %v, want %v", name, !want, want)
		}
	}
	if newStripSet(nil).has("via") {
		t.Error("an empty set matches nothing")
	}
}

func TestBeaconUntrustedUsesSocketPeer(t *testing.T) {
	e := proxiedEnv(t, withSecrets(edgeSecretA))
	send := func() {
		body := `{"ua":"` + chromeUA + `","thumbmark":"abc","ja4":"t13d_body"}`
		r := httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(body))
		r.RemoteAddr = "198.51.100.7:1000"
		r.Header.Set("X-Forwarded-For", "192.0.2.1")
		r.Header.Set("x-ja4", edgeJA4)
		if w := e.do(r); w.Code != http.StatusNoContent {
			t.Fatalf("status %d", w.Code)
		}
	}
	// The claimed address made the event; the socket peer did not: nothing is recorded.
	seedEvent(e, "192.0.2.1", "abc", testNow)
	send()
	if len(e.store.obs) != 0 {
		t.Fatalf("an untrusted beacon was matched by its claimed address: %v", e.store.obs)
	}
	// With an event from the socket peer it is recorded, with the body's JA4 and not the forged header's.
	seedEvent(e, "198.51.100.7", "abc", testNow)
	send()
	if len(e.store.obs) != 1 || e.store.obs[0] != [2]string{"t13d_body", "chrome"} {
		t.Fatalf("obs %v", e.store.obs)
	}
}

// Spec section 14: a caller that goes around the edge is rate limited as its socket peer on /log,
// whatever address it claims.
func TestLogUntrustedLimitedBySocketPeer(t *testing.T) {
	e := proxiedEnv(t, withSecrets(edgeSecretA), func(c *config.Config) { c.DefaultRateLimit = 1 })
	send := func(claimed string, secret bool) int {
		r := httptest.NewRequest(http.MethodPost, "/log", strings.NewReader(`{"thumbmark":"x"}`))
		r.RemoteAddr = "198.51.100.7:1000"
		r.Header.Set("X-Forwarded-For", claimed)
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		return e.do(r).Code
	}
	// Through the edge every claimed client has its own bucket.
	if a, b := send("192.0.2.1", true), send("192.0.2.2", true); a != http.StatusNoContent || b != http.StatusNoContent {
		t.Fatalf("trusted: %d then %d, want 204 twice", a, b)
	}
	// Around the edge a new claimed address does not buy a new bucket.
	if a, b := send("192.0.2.3", false), send("192.0.2.4", false); a != http.StatusNoContent || b != http.StatusTooManyRequests {
		t.Fatalf("untrusted: %d then %d, want 204 then 429", a, b)
	}
}
```

In `server_test.go`: `TestThumbmarkHappyPath` also asserts `ev.ClientPort == 5555 && ev.EdgeTrusted == nil`; `TestProxiedModeReadsJA4Header` also asserts `e.store.events[0].EdgeTrusted == nil && e.store.events[0].ClientPort == 0`; the two `serverComponents` calls in `TestServerComponentsStringifiable` become `serverComponents(r, view, newEdgeConfig(cfg).evaluate(r, nil, testHeaderOrder), cfg, ...)` and `serverComponents(r, conn.HolderView{}, newEdgeConfig(cfg).evaluate(r, nil, nil), cfg, ...)`, with every assertion of that test unchanged in this task.

In `apps/api/cmd/nazr/serve_test.go` (package `main`; it needs no database):

```go
func TestProxyNotices(t *testing.T) {
	const warning = "proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES"
	run := func(env map[string]string) string {
		cfg, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		logProxyNotices(cfg, slog.New(slog.NewTextHandler(&buf, nil)))
		return buf.String()
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "proxied"}); strings.Count(out, warning) != 1 || !strings.Contains(out, "level=WARN") {
		t.Fatalf("proxied with no check: %q", out)
	}
	for _, env := range []map[string]string{
		{"NAZR_TLS_MODE": "proxied", "NAZR_TRUSTED_PROXIES": "10.0.0.0/8"},
		{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": "edge-edge-edge-edge-1"},
		{"NAZR_TLS_MODE": "terminate"},
	} {
		if out := run(env); out != "" {
			t.Fatalf("%v: unexpected line %q", env, out)
		}
	}
	out := run(map[string]string{"NAZR_TLS_MODE": "terminate", "NAZR_PROXY_PRESET": "cloudfront"})
	if !strings.Contains(out, "NAZR_PROXY_PRESET is ignored unless NAZR_TLS_MODE=proxied") || !strings.Contains(out, "level=INFO") || strings.Contains(out, warning) {
		t.Fatalf("preset outside proxied mode: %q", out)
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront"}); strings.Contains(out, "ignored") {
		t.Fatalf("preset in proxied mode: %q", out)
	}
	// Entries of the peer list that do not parse match no peer. One line says how many, and prints none of them.
	out = run(map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_TRUSTED_PROXIES": "10.0.0.0/8, ten.example, 10.0.0.300"})
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "NAZR_TRUSTED_PROXIES") || !strings.Contains(out, "count=2") ||
		strings.Contains(out, "ten.example") || strings.Contains(out, warning) {
		t.Fatalf("unparsed peer entries: %q", out)
	}
	if out := run(map[string]string{"NAZR_TLS_MODE": "terminate", "NAZR_TRUSTED_PROXIES": "ten.example"}); out != "" {
		t.Fatalf("unparsed entries outside proxied mode: %q", out)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/server ./cmd/nazr -count=1`
Expected: both packages FAIL to compile, with "undefined: newEdgeConfig" and "undefined: logProxyNotices".

- [ ] **Step 3: Implement the trust decision in `edge.go`**

`newEdgeConfig` parses `cfg.TrustedProxies` once with `parsePrefixes` into two fields, `peers` for the peer check and `walk` for the client-IP walk, so that a later move of the peer list to a variable of its own changes one assignment. It hashes each configured secret with SHA-256 once, and builds the strip set, which in this task holds only the secret header's name when one is configured. `evaluate` follows these rules, in this order:

1. Outside proxied mode it returns `&edgeResult{order: httpfp.Order{Names: sniffed}}` and touches nothing else: today's behaviour in every other mode.
2. The socket peer is `h.Snapshot().PeerAddr` when `h` is non-nil and that is valid, else the address `parseHostAddr(r.RemoteAddr)` returns with port 0. It is unmapped and its zone is removed before any prefix test.
3. Rule (a) passes when `len(cfg.TrustedProxies) == 0`, or the peer address is valid and inside one of `peers`. A list that is configured but of which no entry parses passes no one, and Step 6 logs the unparsed entries at start.
4. Rule (b) passes when no secret is configured, or `r.Header.Values(<secret header>)` has exactly one element and its SHA-256 digest equals a configured digest. Every configured digest is compared with `subtle.ConstantTimeCompare` and the results are combined without an early exit.
5. `checked` is true when either rule is configured. `trusted` is `checked` and both rules passed.
6. The secret header is deleted from `r.Header` whenever one is configured, whatever the result.
7. `ja4` is `strings.TrimSpace(r.Header.Get(cfg.JA4Header))` when `usable()` and `cfg.JA4Header != ""`, else empty. Validation arrives in Task 6.
8. `order`: when `len(sniffed) == 0`, `httpfp.Order{Names: httpfp.SortedNames(r, strip.has), Exact: true}`; otherwise a new slice of the sniffed names without those the strip set has, with `Exact: true`. `sniffed` itself is never modified. With an empty strip set both equal today's output, because `EffectiveOrder` applies the same filter either way.

`(*server).edge` calls `s.edgeCfg.evaluate(r, holderFromContext(r.Context()), requestOrder(r))`, increments `edgeRequestsTotal` with `er.label()` when `er.proxied`, and serves `next` with the result under the context key `edgeKey{}`. `edgeFor` returns that value, or evaluates on demand with the same arguments, without counting, for a handler or a test that runs without the middleware. `route` becomes `s.recoverer(s.requestID(headerOrder(s.edge(withMetrics(name, h)))))` and its comment reads `recover -> request ID -> header order -> edge -> metrics`: the edge runs after `headerOrder` because `OrderFor` matches the queued capture against `r.Header` and must do so before the secret header is deleted.

- [ ] **Step 4: Implement the client address and port in `clientip.go`**

`(*edgeConfig).client` returns the address and the port (0 means "store NULL"):

| State | Address | Port |
|---|---|---|
| not proxied | as today: `holder.RemoteAddr` when valid, else `parseHostAddr(r.RemoteAddr)` | `holder.RemoteAddr.Port()` when the holder gave the address, else 0 |
| proxied, `er.untrusted()` | `er.peer.Addr()`. `holder.RemoteAddr` is not consulted: a PROXY protocol address is a claim by the peer | `er.peer.Port()` |
| proxied, `er.usable()` | today's right-to-left walk of `NAZR_CLIENT_IP_HEADER` over the `walk` list, with today's fallbacks to the connection address | 0: the socket's port belongs to the proxy |

`(*server).clientIP(r, er)` snapshots the holder as today and returns `s.edgeCfg.client(...)` with the view. `ClientIP(r, holder, cfg)` keeps its signature for its existing callers in `server_test.go`: it builds `ec := newEdgeConfig(cfg)` and returns the address of `ec.client(r, holder, ec.evaluate(r, holder, nil))`. It passes `nil` as the sniffed order and does not call `requestOrder`: the order has no part in the address, and `requestOrder` would consume a queued capture as a side effect of an address lookup. Its doc comment describes the three states and says that the call removes the secret header from `r.Header` when one is configured. `UnparsedPrefixes(list)` returns `len(list) - len(parsePrefixes(list))`; `config.Load` has already trimmed the list and dropped its empty entries.

- [ ] **Step 5: Read the edge result in the handlers**

- `handleThumbmark` and `processWidgetReport`: `er := s.edgeFor(r)` once, then `addr, port, view := s.clientIP(r, er)` and `serverComponents(r, view, er, s.Cfg, addr, lookup)`. `handleThumbmark` sets `ev.EdgeTrusted = er.trustedPtr()` and `ev.ClientPort = port`; `processWidgetReport` sets the same two fields on `rep`. The widget verdict rule arrives in Task 8.
- `serverComponents`: the synthetic `tls = {"ja4": er.ja4}` replaces the `proxiedJA4` read, and the `header` component is `httpfp.Component(r, er.order)`. `proxiedJA4` is deleted.
- `handleBeacon`: the second case of the JA4 switch is `case er.ja4 != "": ja4 = er.ja4`. Its limiter key and its event match use the address `clientIP` returned, so an untrusted caller is limited and matched as the socket peer.
- `handleLog`: `addr, _, _ := s.clientIP(r, s.edgeFor(r))`.

Each handler calls `edgeFor` once and passes the result down. An on-demand evaluation has already deleted the secret header, so a second one would see none.

- [ ] **Step 6: Add the counter and the three start-up lines**

`metrics.go`: `edgeRequestsTotal`, a `CounterVec` named `nazr_edge_requests_total` with the help text "Requests in proxied mode by edge trust (true, false, unchecked)." and the label `trusted`, registered in `init`.

`serve.go`: `logProxyNotices(cfg, logger)`, called in `runServer` on the line after `logger.Debug("effective config", ...)`. In proxied mode with `len(cfg.TrustedProxies) == 0 && len(cfg.ProxySecret) == 0` it logs `logger.Warn("proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES")`. Outside proxied mode with a non-empty `cfg.ProxyPreset` it logs `logger.Info("NAZR_PROXY_PRESET is ignored unless NAZR_TLS_MODE=proxied", "preset", cfg.ProxyPreset)`, the form of the existing `NAZR_HTTP_ADDR is ignored` line. In proxied mode with `n := server.UnparsedPrefixes(cfg.TrustedProxies)` greater than 0 it logs `logger.Warn("NAZR_TRUSTED_PROXIES has entries that are not an address or a prefix; they match no peer", "count", n)`. `parsePrefixes` drops such an entry silently, and from this task on a list with no usable entry makes every request untrusted. The line carries the count and none of the entries, and it is not a validation failure, so no existing deployment stops starting.

- [ ] **Step 7: Run the tests to verify they pass**

Run, from `apps/api`: `go test -race ./internal/server ./cmd/nazr ./internal/conn ./internal/httpfp ./internal/config -count=1 && pnpm --filter @nazr/api lint`
Expected: every package `ok`, lint exit 0. `staticcheck` is the check that nothing was left unused by the removal of `proxiedJA4`. No existing server test needed an edit beyond the three named in Step 1: a failure elsewhere means a behaviour changed that this task must not change.

- [ ] **Step 8: Commit**

```bash
git add apps/api/internal/server/edge.go apps/api/internal/server/edge_test.go apps/api/internal/server/server.go apps/api/internal/server/clientip.go apps/api/internal/server/thumbmark.go apps/api/internal/server/beacon.go apps/api/internal/server/log.go apps/api/internal/server/widget.go apps/api/internal/server/metrics.go apps/api/internal/server/server_test.go apps/api/cmd/nazr/serve.go apps/api/cmd/nazr/serve_test.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(api): edge trust check for proxied mode"
```

---

### Task 6: Edge inputs: validation, the client address, JA3, edge TLS and `NAZR_PROXY_HASH_TLS`

**Files:**
- Create: `apps/api/internal/server/edge_inputs_test.go`
- Modify: `apps/api/internal/server/edge.go`, `clientip.go`, `thumbmark.go`, `widget.go`, `metrics.go`
- Test: `apps/api/internal/server/edge_inputs_test.go`, `apps/api/internal/server/server_test.go`

**Interfaces:**
- Consumes: everything Task 5 produces; `Config.JA3Header`, `Config.ClientAddrHeader`, `Config.EdgeTLSHeader`, `Config.ProxyHashTLS` (Task 4); `store.Event.EdgeTLS` (Task 1).
- Produces:

  ```go
  func validJA4(v string) (string, bool)                // trimmed and lowercased; the form of spec section 8.4
  func validJA3(v string) (string, bool)                // trimmed and lowercased; 32 hex characters
  func parseClientAddr(v string) (netip.AddrPort, bool) // unmapped; port 1 to 65535
  func validEdgeTLS(v string) (string, bool)            // unchanged; 1 to 128 bytes, each 0x20 to 0x7e
  func (s *server) countEdge(er *edgeResult)            // in edge.go; increments the parse-error kinds in er.errs
  ```

  `edgeResult` gains `ja3 string`, `edgeTLS string`, `client netip.AddrPort` (the validated client-address header; zero when absent or invalid), `addrInvalid bool` (the header was present and failed validation) and `errs []string` (parse-error kinds, each at most once). `er.ja4` is now validated and lowercase. `edgeConfig` gains `legacy bool`: no new variable is set (Step 3). `countEdge` lives in `edge.go`, the file Task 7 extends it in. Test helpers for later tasks: the constants `edgeJA3`, `edgeTLS`, and `withInputs`, `trustedReq`.

- [ ] **Step 1: Write the failing tests in `edge_inputs_test.go`**

```go
const (
	edgeJA3 = "e7d705a3286e19ea42f587b344ee6865"
	edgeTLS = "TLSv1.3:TLS_AES_128_GCM_SHA256:sessionResumed"
)

// withInputs: one secret, and the three inputs that have no default header.
func withInputs(c *config.Config) {
	withSecrets(edgeSecretA)(c)
	c.JA3Header, c.ClientAddrHeader, c.EdgeTLSHeader = "x-edge-ja3", "x-edge-addr", "x-edge-tls"
}

// trustedReq is edgeReq with the secret and a valid value for every input.
func trustedReq(t *testing.T, e *env) *http.Request {
	t.Helper()
	r := edgeReq(t, e)
	r.Header.Set(edgeSecretHeader, edgeSecretA)
	r.Header.Set("x-edge-ja3", edgeJA3)
	r.Header.Set("x-edge-addr", "198.51.100.10:46532")
	r.Header.Set("x-edge-tls", edgeTLS)
	return r
}

func TestValidJA4(t *testing.T) {
	const quic = "q13d0310h3_55b375c5d22e_cd85d2d88918"
	for in, want := range map[string]string{
		edgeJA4: edgeJA4,
		"  T13D1516H2_8DAAF6152771_02713D6AF862 ": edgeJA4, // trimmed and lowercased
		quic:                                   quic, // an HTTP/3 viewer
		"d13i1516h2_8daaf6152771_02713d6af862": "d13i1516h2_8daaf6152771_02713d6af862",
		"t13d190900_9dc949149365_97f8aa674fd9": "t13d190900_9dc949149365_97f8aa674fd9", // no ALPN: the field is 00
		"ts3d190900_9dc949149365_97f8aa674fd9": "ts3d190900_9dc949149365_97f8aa674fd9", // a letter in the version field
		"":                                     "",
		"off":                                  "",
		"t13d_x":                               "",
		edgeJA4 + "aa":                         "", // the 38-character form
		edgeJA4[:35]:                           "",
		"x13d1516h2_8daaf6152771_02713d6af862": "", // unknown transport letter
		"t13x1516h2_8daaf6152771_02713d6af862": "", // SNI flag is d or i
		"t13d1516h2_8daaf6152771_02713d6af86g": "", // not hex
		"t13d1516h2-8daaf6152771-02713d6af862": "",
		edgeJA4 + ", " + edgeJA4:               "", // two values joined into one line
	} {
		if got, ok := validJA4(in); got != want || ok != (want != "") {
			t.Errorf("validJA4(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestEdgeValueValidators(t *testing.T) {
	if got, ok := validJA3(" E7D705A3286E19EA42F587B344EE6865 "); !ok || got != edgeJA3 {
		t.Errorf("validJA3 accept: %q %v", got, ok)
	}
	for _, bad := range []string{"", edgeJA3[:31], edgeJA3 + "0", "g" + edgeJA3[1:], "771,4865-4866,0-23,29-23,0"} {
		if _, ok := validJA3(bad); ok {
			t.Errorf("validJA3(%q) accepted", bad)
		}
	}
	for in, want := range map[string]string{
		"198.51.100.10:46532":      "198.51.100.10:46532",
		" 198.51.100.10:65535 ":    "198.51.100.10:65535",
		"[2001:db8::1]:46532":      "[2001:db8::1]:46532",
		"2001:db8::1:46532":        "[2001:db8::1]:46532", // unbracketed: split at the last colon
		"[::ffff:198.51.100.10]:1": "198.51.100.10:1",     // unmapped
		"":                         "",
		"198.51.100.10":            "",
		"198.51.100.10:0":          "",
		"198.51.100.10:65536":      "",
		"198.51.100.10:+80":        "",
		"198.51.100.10:4x":         "",
		"2001:db8::1":              "", // no port: "2001:db8:" is not an address
		"[fe80::1%eth0]:80":        "", // a zone is not a client address
		"example.com:80":           "",
		":80":                      "",
	} {
		got, ok := parseClientAddr(in)
		if ok != (want != "") || (ok && got.String() != want) {
			t.Errorf("parseClientAddr(%q) = %v, %v; want %q", in, got, ok, want)
		}
	}
	for in, want := range map[string]bool{edgeTLS: true, strings.Repeat("a", 128): true, "TLSv1.2:ECDHE-RSA-AES128-GCM-SHA256:fullHandshake": true,
		"": false, strings.Repeat("a", 129): false, "TLSv1.3\tfullHandshake": false, "TLSv1.3:caf\u00e9": false} {
		if got, ok := validEdgeTLS(in); ok != want || (ok && got != in) {
			t.Errorf("validEdgeTLS(%q) = %q, %v; want %v and the value unchanged", in, got, ok, want)
		}
	}
}

func TestEdgeInputs(t *testing.T) {
	kinds := []string{"edge_ja4", "edge_ja3", "edge_addr", "edge_tls"}
	counts := func() map[string]float64 {
		m := map[string]float64{}
		for _, k := range kinds {
			m[k] = metricValue(t, `nazr_fingerprint_parse_errors_total{kind="`+k+`"}`)
		}
		return m
	}
	set := func(name, v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(name, v) } }
	cases := []struct {
		name          string
		mod           func(*http.Request)
		ja4, ja3, tls string // want events.ja4, events.ja3_hash, events.edge_tls
		ip            string // want components.ip.address
		port          int    // want events.client_port
		kind          string // the one parse-error kind that moves by 1; "" for none
	}{
		{"all valid", nil, edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"uppercase JA4", set("x-ja4", strings.ToUpper(edgeJA4)), edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"uppercase JA3", set("x-edge-ja3", strings.ToUpper(edgeJA3)), edgeJA4, edgeJA3, edgeTLS, "198.51.100.10", 46532, ""},
		{"malformed JA4", set("x-ja4", "t13d_x"), "", edgeJA3, edgeTLS, "198.51.100.10", 46532, "edge_ja4"},
		{"malformed JA3", set("x-edge-ja3", "771,4865-4866"), edgeJA4, "", edgeTLS, "198.51.100.10", 46532, "edge_ja3"},
		// The connection address is used; X-Forwarded-For: 192.0.2.9 is not consulted.
		{"malformed address", set("x-edge-addr", "198.51.100.10"), edgeJA4, edgeJA3, edgeTLS, "203.0.113.42", 0, "edge_addr"},
		{"unbracketed IPv6 address", set("x-edge-addr", "2001:db8::1:46532"), edgeJA4, edgeJA3, edgeTLS, "2001:db8::1", 46532, ""},
		{"oversized edge TLS", set("x-edge-tls", strings.Repeat("a", 129)), edgeJA4, edgeJA3, "", "198.51.100.10", 46532, "edge_tls"},
		{"no address header: the client-IP walk", func(r *http.Request) { r.Header.Del("x-edge-addr") }, edgeJA4, edgeJA3, edgeTLS, "192.0.2.9", 0, ""},
		{"untrusted: all ignored, nothing counted", func(r *http.Request) { r.Header.Del(edgeSecretHeader); r.Header.Set("x-ja4", "t13d_x") }, "", "", "", "203.0.113.42", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := proxiedEnv(t, withInputs)
			before := counts()
			r := trustedReq(t, e)
			if tc.mod != nil {
				tc.mod(r)
			}
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			resp, ev := decodeResp(t, w), e.store.events[0]
			if ev.JA4 != tc.ja4 || ev.JA3Hash != tc.ja3 || ev.EdgeTLS != tc.tls || ev.ClientPort != tc.port {
				t.Fatalf("event ja4 %q ja3 %q edge_tls %q port %d", ev.JA4, ev.JA3Hash, ev.EdgeTLS, ev.ClientPort)
			}
			if got, _ := path(resp, "components", "ip", "address").(string); got != tc.ip {
				t.Fatalf("client address %q, want %q", got, tc.ip)
			}
			// Nothing new enters the component map or the response.
			wantKeys := []string{"header", "ip"}
			if tc.ja4 != "" {
				wantKeys = append(wantKeys, "tls")
			}
			if got := slices.Sorted(maps.Keys(resp["components"].(map[string]any))); !slices.Equal(got, wantKeys) {
				t.Fatalf("component keys %v, want %v", got, wantKeys)
			}
			if body := w.Body.String(); strings.Contains(body, edgeJA3) || strings.Contains(body, edgeTLS) {
				t.Fatal("the response carries the edge JA3 or the edge TLS string")
			}
			for k, v := range counts() {
				want := before[k]
				if k == tc.kind {
					want++
				}
				if v != want {
					t.Fatalf("parse errors %s: %v, want %v", k, v, want)
				}
			}
		})
	}
}

func TestEdgeInputDuplicates(t *testing.T) {
	e := proxiedEnv(t, withInputs) // new variables are set, so the rule covers the JA4 header as well
	beforeJA4 := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`)
	beforeAddr := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_addr"}`)
	r := trustedReq(t, e)
	// An edge that appends to a viewer-sent header delivers two lines, the viewer's first.
	r.Header[http.CanonicalHeaderKey("x-ja4")] = []string{"t13d1516h2_aaaaaaaaaaaa_bbbbbbbbbbbb", edgeJA4}
	r.Header[http.CanonicalHeaderKey("x-edge-addr")] = []string{"192.0.2.66:1", "198.51.100.10:46532"}
	w := e.do(r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	resp, ev := decodeResp(t, w), e.store.events[0]
	if ev.JA4 != "" || path(resp, "components", "tls") != nil {
		t.Fatalf("a duplicated JA4 header was used: %q", ev.JA4)
	}
	if got := path(resp, "components", "ip", "address"); got != "203.0.113.42" || ev.ClientPort != 0 {
		t.Fatalf("a duplicated address header was used: %v port %d", got, ev.ClientPort)
	}
	if metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`) != beforeJA4+1 ||
		metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_addr"}`) != beforeAddr+1 {
		t.Fatal("duplicated inputs were not counted")
	}
}

// A deployment that sets no new variable gets the JA4 check too (spec section 17, item 2).
func TestProxiedJA4Validation(t *testing.T) {
	post := func(e *env, name, value string) (map[string]any, store.Event) {
		r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
		r.Header.Set(name, value)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w), e.store.events[len(e.store.events)-1]
	}
	e := proxiedEnv(t)
	e.rand = 0 // under the sample rate: a response for a request without a JA4 carries the collect directive
	resp, ev := post(e, "x-ja4", " "+strings.ToUpper(edgeJA4))
	if path(resp, "components", "tls", "ja4") != edgeJA4 || ev.JA4 != edgeJA4 || ev.EdgeTrusted != nil || resp["collect"] != nil {
		t.Fatalf("uppercase JA4: %v, event %q, collect %v", path(resp, "components", "tls"), ev.JA4, resp["collect"])
	}
	before := metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`)
	resp, ev = post(e, "x-ja4", "t13d_x")
	if path(resp, "components", "tls") != nil || ev.JA4 != "" || metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_ja4"}`) != before+1 {
		t.Fatalf("malformed JA4: %v, event %q", path(resp, "components", "tls"), ev.JA4)
	}
	// A dropped JA4 is no JA4: hasTLS is false, so the client is asked to collect one (spec section 8.4).
	if resp["collect"] == nil {
		t.Fatal("malformed JA4: no collect directive")
	}
	// With the input off, a header literally named "off" is not read.
	off := proxiedEnv(t, func(c *config.Config) { c.JA4Header = "" })
	if resp, ev := post(off, "off", edgeJA4); path(resp, "components", "tls") != nil || ev.JA4 != "" {
		t.Fatalf("JA4 input off: %v, event %q", path(resp, "components", "tls"), ev.JA4)
	}

	// Two JA4 lines on one request. A deployment that sets none of the new variables keeps the read it had,
	// the first line (spec section 17); NAZR_TRUSTED_PROXIES is not a new variable. Once one new variable is
	// set, the header is dropped like every other duplicated input (TestEdgeInputDuplicates).
	for _, tc := range []struct {
		name string
		cfg  []func(*config.Config)
		want string
	}{
		{"no new variable", nil, edgeJA4},
		{"no new variable, a peer list", []func(*config.Config){withPeers}, edgeJA4},
		{"one new variable", []func(*config.Config){func(c *config.Config) { c.JA3Header = "x-edge-ja3" }}, ""},
	} {
		e := proxiedEnv(t, tc.cfg...)
		r := thumbmarkReq(t, e.key, marshal(t, stockBody(t)))
		r.RemoteAddr = "10.0.0.1:443" // inside withPeers
		r.Header[http.CanonicalHeaderKey("x-ja4")] = []string{edgeJA4, "t13d1516h2_aaaaaaaaaaaa_bbbbbbbbbbbb"}
		if w := e.do(r); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.name, w.Code, w.Body.String())
		}
		if got := e.store.events[0].JA4; got != tc.want {
			t.Fatalf("%s: two JA4 lines gave event ja4 %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestProxyHashTLSFalse(t *testing.T) {
	post := func(e *env) (map[string]any, store.Event) {
		e.rand = 0
		w := e.do(trustedReq(t, e))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w), e.store.events[0]
	}
	e := proxiedEnv(t, withInputs, func(c *config.Config) { c.ProxyHashTLS, c.StoreComponents = false, true })
	resp, ev := post(e)
	returned := resp["components"].(map[string]any)
	if _, ok := returned["tls"]; ok {
		t.Fatalf("components.tls present with NAZR_PROXY_HASH_TLS=false: %v", returned["tls"])
	}
	var stored map[string]any
	if err := json.Unmarshal(ev.Components, &stored); err != nil || stored["tls"] != nil || stored["header"] == nil {
		t.Fatalf("stored components %s: %v", ev.Components, err)
	}
	// The JA4 still feeds the event, the family lookup and hasTLS (no collect directive).
	if _, collect := resp["collect"]; ev.JA4 != edgeJA4 || len(e.store.uaQueries) != 1 || e.store.uaQueries[0] != edgeJA4 || collect {
		t.Fatalf("event ja4 %q, family queries %v, collect %v", ev.JA4, e.store.uaQueries, collect)
	}
	// Property 1 of spec section 8.6: the hash of the returned components, merged as the client merges them, is the thumbmark.
	body := stockBody(t)
	client := body["components"].(map[string]any)
	opts := fingerprint.OptionsFromRequest(body["options"].(map[string]any))
	if got := fingerprint.Hash(fingerprint.Merge(client, filterLikeClient(returned, client, opts))); got != resp["thumbmark"] {
		t.Fatalf("hash of the returned components %s, thumbmark %v", got, resp["thumbmark"])
	}
	// With the default the JA4 is in the hash, so the two settings give different thumbmarks.
	if hashed, _ := post(proxiedEnv(t, withInputs)); hashed["thumbmark"] == resp["thumbmark"] || path(hashed, "components", "tls", "ja4") != edgeJA4 {
		t.Fatalf("NAZR_PROXY_HASH_TLS=true: thumbmark %v, tls %v", hashed["thumbmark"], path(hashed, "components", "tls"))
	}
	// The setting governs only an edge JA4: a ClientHello nazr saw itself stays in the hash.
	te := newEnv(t, func(c *config.Config, _ *fakeStore) { c.ProxyHashTLS = false })
	r := thumbmarkReq(t, te.key, marshal(t, stockBody(t)))
	if w := te.do(r.WithContext(WithHolder(r.Context(), fullHolder(t)))); path(decodeResp(t, w), "components", "tls", "ja4") == nil {
		t.Fatal("terminate mode lost its tls component")
	}
}

// A widget report and a beacon take the edge values as an event does (spec sections 8.6 and 8.10).
func TestWidgetReportEdgeFields(t *testing.T) {
	// NAZR_PROXY_HASH_TLS=false keeps the JA4 out of the hash, not out of the report or the observation.
	e := proxiedEnv(t, withInputs, func(c *config.Config) { c.ProxyHashTLS = false })
	send := func(secret bool, h *conn.Holder) store.WidgetReport {
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		r := widgetReportReq(t, e.key, marshal(t, widgetBody(t, e, ch, id)))
		r.Header.Set("x-ja4", edgeJA4)
		r.Header.Set("x-edge-addr", "198.51.100.10:46532")
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if h != nil {
			r = r.WithContext(WithHolder(r.Context(), h))
		}
		if w := e.do(r); w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return findReport(t, e, id)
	}
	if rep := send(true, nil); rep.JA4 != edgeJA4 || rep.ClientPort != 46532 || rep.EdgeTrusted == nil || !*rep.EdgeTrusted {
		t.Fatalf("trusted report: ja4 %q, client_port %d, edge_trusted %v", rep.JA4, rep.ClientPort, rep.EdgeTrusted)
	}
	// Not trusted: no edge JA4, and the port of the socket peer, which is being treated as the client.
	peer := &conn.Holder{PeerAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	if rep := send(false, peer); rep.JA4 != "" || rep.ClientPort != 5555 || rep.EdgeTrusted == nil || *rep.EdgeTrusted {
		t.Fatalf("untrusted report: ja4 %q, client_port %d, edge_trusted %v", rep.JA4, rep.ClientPort, rep.EdgeTrusted)
	}

	seedEvent(e, "198.51.100.10", "abc", testNow)
	b := httptest.NewRequest(http.MethodPost, "/beacon", strings.NewReader(`{"ua":"`+chromeUA+`","thumbmark":"abc","ja4":"t13d_body"}`))
	b.Header.Set(edgeSecretHeader, edgeSecretA)
	b.Header.Set("x-ja4", edgeJA4)
	b.Header.Set("x-edge-addr", "198.51.100.10:46532")
	if w := e.do(b); w.Code != http.StatusNoContent || len(e.store.obs) != 1 || e.store.obs[0] != [2]string{edgeJA4, "chrome"} {
		t.Fatalf("beacon: status %d, observations %v, want the edge JA4", w.Code, e.store.obs)
	}
}
```

In `server_test.go`, the proxied half of `TestServerComponentsStringifiable` keeps the header value `t13d_x` and gains the assertion that `sc["tls"]` is absent. Its `wantOrder` is unchanged.

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/server -count=1`
Expected: FAIL to compile with "undefined: validJA4".

- [ ] **Step 3: Implement the validators and the input reads in `edge.go`**

The four validators have the forms of spec section 8.4, which are not the implementer's to choose. `validJA4` trims, lowercases and matches `^[tqd][0-9a-z]{2}[di][0-9]{4}[0-9a-z]{2}_[0-9a-f]{12}_[0-9a-f]{12}$`, copied as it stands into one package-level `regexp.MustCompile`. The version field and the ALPN field are two characters from `0-9a-z` each, so `s3` and `00` are valid there. `validJA3` trims, lowercases and requires exactly 32 characters from `0-9a-f`. `validEdgeTLS` accepts 1 to 128 bytes, each from 0x20 to 0x7e, and returns the value unchanged. `parseClientAddr` trims, splits at the last colon, requires a port of 1 to 5 ASCII digits with a value from 1 to 65535, removes one pair of square brackets from the address part, parses it with `netip.ParseAddr`, refuses an address with a zone and unmaps. It does not call `parseHostAddr`.

`evaluate` reads each input only when `usable()` and the input's header setting is non-empty, with one rule for all four (JA4, JA3, client address, edge TLS):

- no field line, or one field line that is empty after trimming: the input is absent, and nothing is counted;
- more than one field line: the value fails validation;
- one field line: the validator decides.

A value that fails validation is treated as absent, and its kind (`edge_ja4`, `edge_ja3`, `edge_addr`, `edge_tls`) is appended to `er.errs`. A failed client address also sets `er.addrInvalid`.

One read stays as it is today, so that spec section 17 holds. `newEdgeConfig` sets `legacy` to true when each of the ten new fields has its default: `ProxySecretHeader`, `JA3Header`, `HeaderOrderHeader`, `HeaderCountHeader`, `ClientAddrHeader`, `EdgeTLSHeader` and `ProxyPreset` are empty, `ProxySecret` and `ProxyStripHeaders` have no element, and `ProxyHashTLS` is true. `TrustedProxies` and `JA4Header` are not new variables and have no part in it. When `legacy` is true the JA4 header is read with `r.Header.Get`, its first field line, as `proxiedJA4` read it, and that one value then goes through the absent rule and the validator. A deployment that sets none of the new variables so computes what it computed before for a request with two JA4 lines; every deployment that has set one gets the rule above for all four inputs.

- [ ] **Step 4: Use the inputs**

- `clientip.go`: the row "proxied, `er.usable()`" of Task 5 splits in three. A valid `er.client` gives `er.client.Addr()` and `er.client.Port()`, in preference to the walk. `er.addrInvalid` gives the connection address (what today's walk returns for an unparseable entry) and port 0, without consulting `NAZR_CLIENT_IP_HEADER`. Otherwise the walk and port 0, as in Task 5.
- `serverComponents`: when `view.TLS == nil && er.ja4 != ""`, the JA4 is returned as the second result in every case, and `sc["tls"] = map[string]any{"ja4": er.ja4}` is set only when `cfg.ProxyHashTLS`. A `tls` component built from a ClientHello is not affected by the setting. The function's comment says that whatever is in the map is hashed, returned and stored, so the key is either in all three or in none.
- `handleThumbmark`: `ev.EdgeTLS = er.edgeTLS`, and `ev.JA3Hash = er.ja3` when `view.TLS == nil`.
- `handleThumbmark` and `processWidgetReport` call `s.countEdge(er)` on the line after `s.countParseErrors(ctx, view)`. `countEdge` is defined in `edge.go`. It increments `parseErrorsTotal` once per kind in `er.errs` and writes no log line: a caller can force these at will, and an edge header value must never reach a log.
- `metrics.go`: the help text of `parseErrorsTotal` becomes "Fingerprint capture failures by kind (tls, h2, edge_ja4, edge_ja3, edge_order, edge_addr, edge_tls)."

- [ ] **Step 5: Run the tests to verify they pass**

Run, from `apps/api`: `go test -race ./internal/server -count=1 && pnpm --filter @nazr/api lint`
Expected: `ok  	nazr/api/internal/server`, lint exit 0.

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/server/edge.go apps/api/internal/server/edge_inputs_test.go apps/api/internal/server/clientip.go apps/api/internal/server/thumbmark.go apps/api/internal/server/widget.go apps/api/internal/server/metrics.go apps/api/internal/server/server_test.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(api): validated edge inputs and NAZR_PROXY_HASH_TLS"
```

---

### Task 7: Header order behind an edge

**Files:**
- Create: `apps/api/internal/server/edge_order_test.go`
- Modify: `apps/api/internal/server/edge.go`, `apps/api/internal/server/metrics.go`
- Test: `apps/api/internal/server/edge_order_test.go`

**Interfaces:**
- Consumes: `evaluate`, `edgeResult`, `stripSet`, `countEdge` (Tasks 5 and 6); `Config.HeaderOrderHeader`, `Config.HeaderCountHeader`, `Config.ProxyStripHeaders` (Task 4); `httpfp.SortedNames` (Task 3).
- Produces: `edgeResult` gains `source string`: `edge`, `fallback` or `sniffed` in proxied mode, empty in every other mode. `er.errs` can now hold `edge_order`: once for every request that takes the fallback while an order header is configured, the request that fails the edge check included. `metrics.go` gains `edgeHeaderOrderTotal` (label `source`), which `countEdge` increments. The strip set now holds `Config.ProxyStripHeaders` and the secret header's name. Test helper: `withOrder`.

- [ ] **Step 1: Write the failing tests in `edge_order_test.go`**

```go
// withOrder: one secret, an order header, a count header and a strip list.
func withOrder(c *config.Config) {
	withSecrets(edgeSecretA)(c)
	c.HeaderOrderHeader, c.HeaderCountHeader = "x-viewer-order", "x-viewer-count"
	c.ProxyStripHeaders = []string{"x-forwarded-*", "x-amzn-*", "via", "x-viewer-*"}
}

func TestEdgeOrder(t *testing.T) {
	// req has the headers Accept, User-Agent, Via and X-Forwarded-For, plus the edge headers asked for.
	req := func(secret bool, order []string, count ...string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "203.0.113.42:5555"
		for k, v := range map[string]string{"User-Agent": "ua", "Accept": "*/*", "Via": "1.1 edge", "X-Forwarded-For": "192.0.2.9"} {
			r.Header.Set(k, v)
		}
		if secret {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
		if order != nil {
			r.Header[http.CanonicalHeaderKey("x-viewer-order")] = order
		}
		if count != nil {
			r.Header[http.CanonicalHeaderKey("x-viewer-count")] = count
		}
		return r
	}
	one := func(v string) []string { return []string{v} }
	noOrder := func(c *config.Config) { c.HeaderOrderHeader = "" } // the count header stays set and must be ignored
	viewer := []string{"host", "user-agent", "via", "accept"}
	fallback := []string{"Accept", "User-Agent"} // sorted canonical keys without the strip set
	sniffed := []string{"host", "x-forwarded-for", "user-agent", "via", edgeSecretHeader, "accept"}
	stripped := []string{"host", "user-agent", "accept"}
	bad := []string{"edge_order"}
	long := strings.Repeat("ab:", 2559) + "abc" // 7,680 characters, 2,560 names
	cases := []struct {
		name    string
		cfg     func(*config.Config)
		r       *http.Request
		sniffed []string
		names   []string // want er.order.Names
		source  string
		errs    []string
	}{
		// An order header is configured.
		{"reported order used as given, a viewer-sent via kept, the secret name removed", nil,
			req(true, one("Host:User-Agent:Via:Accept:X-Origin-Verify"), "5"), sniffed, viewer, "edge", nil},
		{"an HTTP/2 viewer reported in lowercase gives the same order", nil, req(true, one("host:user-agent:via:accept"), "4"), nil, viewer, "edge", nil},
		{"spaces and empty tokens are dropped before the count", nil, req(true, one(" Host : User-Agent ::Via:Accept:"), "4"), nil, viewer, "edge", nil},
		{"no count header configured", func(c *config.Config) { c.HeaderCountHeader = "" }, req(true, one("Host:User-Agent:Via:Accept")), nil, viewer, "edge", nil},
		{"count mismatch", nil, req(true, one("Host:User-Agent:Via:Accept"), "5"), nil, fallback, "fallback", bad},
		{"count header missing", nil, req(true, one("Host:User-Agent")), nil, fallback, "fallback", bad},
		{"count not a decimal integer", nil, req(true, one("Host:User-Agent"), "two"), nil, fallback, "fallback", bad},
		{"count header sent twice", nil, req(true, one("Host:User-Agent"), "2", "2"), nil, fallback, "fallback", bad},
		{"order header sent twice", nil, req(true, []string{"Host:Accept", "Host:Accept"}, "2"), nil, fallback, "fallback", bad},
		{"order value with no name", nil, req(true, one(" : "), "0"), nil, fallback, "fallback", bad},
		{"7,680 characters is truncated, whatever the count says", nil, req(true, one(long), "2560"), nil, fallback, "fallback", bad},
		{"order header absent on a trusted request: the fallback, and counted", nil, req(true, nil), sniffed, fallback, "fallback", bad},
		{"untrusted request: the reported order is ignored, the same fallback, and counted", nil, req(false, one("Host:Evil"), "2"), sniffed, fallback, "fallback", bad},
		{"untrusted request without the order header: the same", nil, req(false, nil), sniffed, fallback, "fallback", bad},
		// No order header is configured.
		{"sniffed order without the strip set", noOrder, req(true, nil), sniffed, stripped, "sniffed", nil},
		{"sniffed order, untrusted: stripped alike", noOrder, req(false, nil), sniffed, stripped, "sniffed", nil},
		{"no sniffed order: the stripped fallback", noOrder, req(true, nil), nil, fallback, "fallback", nil},
		{"stripping leaves nothing: an explicit empty order", noOrder, req(true, nil), []string{"via", "x-forwarded-for"}, []string{}, "sniffed", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultConfig(t)
			cfg.TLSMode = "proxied"
			withOrder(&cfg)
			if tc.cfg != nil {
				tc.cfg(&cfg)
			}
			er := newEdgeConfig(cfg).evaluate(tc.r, nil, tc.sniffed)
			if !er.order.Exact || !slices.Equal(er.order.Names, tc.names) || er.source != tc.source || !slices.Equal(er.errs, tc.errs) {
				t.Fatalf("order %+v source %q errs %v; want %v %q %v", er.order, er.source, er.errs, tc.names, tc.source, tc.errs)
			}
			if len(tc.names) == 0 {
				if o := httpfp.Component(tc.r, er.order)["order"].([]string); o == nil || len(o) != 0 {
					t.Fatalf("header.order %#v, want an empty list and no fallback", o)
				}
			}
		})
	}

	// One character under the limit, with the right count, is not truncated.
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	withOrder(&cfg)
	if er := newEdgeConfig(cfg).evaluate(req(true, one(long[:7679]), "2560"), nil, nil); er.source != "edge" || len(er.order.Names) != 2560 || len(er.errs) != 0 {
		t.Fatalf("7,679 characters: source %q, %d names, errs %v", er.source, len(er.order.Names), er.errs)
	}
}

// With no strip list, no secret and no order header, proxied mode gives today's order byte for byte.
func TestEdgeOrderLegacyUnchanged(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.TLSMode = "proxied"
	ec := newEdgeConfig(cfg)
	for _, sniffed := range [][]string{nil, {}, {":method", "host", "", "x-forwarded-for", "user-agent", "x-ja4"}, {":method", ":path"}} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("User-Agent", "ua")
		r.Header.Set("X-Forwarded-For", "192.0.2.9")
		r.Header.Set("x-ja4", edgeJA4)
		today := httpfp.Component(r, httpfp.Order{Names: sniffed})["order"].([]string)
		er := ec.evaluate(r, nil, sniffed)
		if got := httpfp.Component(r, er.order)["order"].([]string); !slices.Equal(got, today) || (got == nil) != (today == nil) {
			t.Fatalf("sniffed %#v: order %#v, today %#v", sniffed, got, today)
		}
	}
	// Outside proxied mode the sniffed order passes through untouched and has no source.
	cfg.TLSMode = "plain"
	withOrder(&cfg)
	if er := newEdgeConfig(cfg).evaluate(httptest.NewRequest(http.MethodGet, "/", nil), nil, []string{"via", "host"}); er.order.Exact ||
		!slices.Equal(er.order.Names, []string{"via", "host"}) || er.source != "" {
		t.Fatalf("plain mode: %+v source %q", er.order, er.source)
	}
}

func TestEdgeOrderInResponse(t *testing.T) {
	src := func(s string) float64 { return metricValue(t, `nazr_edge_header_order_total{source="`+s+`"}`) }
	orderErrs := func() float64 { return metricValue(t, `nazr_fingerprint_parse_errors_total{kind="edge_order"}`) }
	post := func(e *env, mod func(*http.Request)) []any {
		r := edgeReq(t, e)
		r.Header.Set(edgeSecretHeader, edgeSecretA)
		mod(r)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		o, _ := path(decodeResp(t, w), "components", "header", "order").([]any)
		return o
	}
	e := proxiedEnv(t, withOrder)
	edge, fb, errs := src("edge"), src("fallback"), orderErrs()

	got := post(e, func(r *http.Request) {
		r.Header.Set("x-viewer-order", "Host:Content-Length:User-Agent:Via:Accept")
		r.Header.Set("x-viewer-count", "5")
	})
	if want := []any{"host", "content-length", "user-agent", "via", "accept"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("header.order %v, want the reported order %v", got, want)
	}
	// A mismatch falls back to the sorted names of the request without the strip set, and is counted.
	got = post(e, func(r *http.Request) {
		r.Header.Set("x-viewer-order", "Host:User-Agent")
		r.Header.Set("x-viewer-count", "9")
	})
	want := []any{"accept", "accept-encoding", "accept-language", "authorization", "content-type", "user-agent", "x-api-key", "x-ja4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback header.order %v, want %v", got, want)
	}
	if src("edge") != edge+1 || src("fallback") != fb+1 || orderErrs() != errs+1 {
		t.Fatalf("edge %v->%v fallback %v->%v edge_order %v->%v", edge, src("edge"), fb, src("fallback"), errs, orderErrs())
	}
	// A request that fails the edge check takes the same fallback, whatever order it claims, and is
	// counted under edge_order like every other "configured but unusable" case (spec section 8.5).
	got = post(e, func(r *http.Request) {
		r.Header.Del(edgeSecretHeader)
		r.Header.Set("x-viewer-order", "Host:User-Agent")
		r.Header.Set("x-viewer-count", "2")
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("untrusted header.order %v, want the fallback %v", got, want)
	}
	if src("edge") != edge+1 || src("fallback") != fb+2 || orderErrs() != errs+2 {
		t.Fatalf("untrusted: edge %v->%v fallback %v->%v edge_order %v->%v", edge, src("edge"), fb, src("fallback"), errs, orderErrs())
	}
	// Routes that build no header component count neither an order source nor edge_order.
	e.do(httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if src("edge") != edge+1 || src("fallback") != fb+2 || orderErrs() != errs+2 {
		t.Fatal("a health check counted a header order source or edge_order")
	}
}

// Spec section 3: a change to the set of headers an edge adds does not change any thumbmark.
func TestEdgeAddedHeadersDoNotChangeThumbmark(t *testing.T) {
	for _, mode := range []string{"reported", "fallback", "sniffed"} {
		run := func(more bool) string {
			e := proxiedEnv(t, withOrder, func(c *config.Config) {
				if mode == "sniffed" {
					c.HeaderOrderHeader = ""
				}
			})
			r := edgeReq(t, e)
			r.Header.Set(edgeSecretHeader, edgeSecretA)
			if mode == "reported" {
				r.Header.Set("x-viewer-order", "Host:User-Agent:Accept")
				r.Header.Set("x-viewer-count", "3")
			}
			if more {
				r.Header.Set("X-Amzn-Trace-Id", "Root=1-abc")
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Via", "2.0 edge")
			}
			if mode == "sniffed" {
				// The edge's own request order: every header it sent, its added ones included.
				peer := netip.MustParseAddrPort("203.0.113.42:5555")
				h := &conn.Holder{RemoteAddr: peer, PeerAddr: peer}
				h.PushOrder(http.MethodPost, httpfp.SortedNames(r, nil))
				r = r.WithContext(WithHolder(r.Context(), h))
			}
			w := e.do(r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: status %d: %s", mode, w.Code, w.Body.String())
			}
			return decodeResp(t, w)["thumbmark"].(string)
		}
		if a, b := run(false), run(true); a != b {
			t.Errorf("%s: thumbmark %s, and %s once the edge adds three headers", mode, a, b)
		}
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/server -run 'TestEdgeOrder|TestEdgeAddedHeaders' -count=1`
Expected: FAIL to compile with "er.source undefined".

- [ ] **Step 3: Implement the effective header order in `edge.go`**

`newEdgeConfig` builds the strip set from `cfg.ProxyStripHeaders` plus the secret header's name when one is configured. The strip set is used only in proxied mode, on trusted and untrusted requests alike. In proxied mode `evaluate` replaces rule 8 of Task 5 with:

**An order header is configured** (`cfg.HeaderOrderHeader != ""`).

1. The request is `usable()` and carries the header (steps 1 to 4). Its value is split on `:`, each token trimmed, empty tokens dropped, each name lowercased.
2. The value is truncated when any of these holds: the header has more than one field line; the field value is 7,680 bytes or longer; `cfg.HeaderCountHeader != ""` and that header does not have exactly one field line, or its trimmed value is not 1 to 6 ASCII digits, or the number differs from the number of names of step 1. The comparison uses the list before anything is removed from it.
3. Not truncated and at least one name: the secret header's name is removed, and the result is `httpfp.Order{Names: names, Exact: true}` with source `edge`. The strip set is not applied: the list is what the viewer sent.
4. Truncated or no name: the fallback, and `edge_order` is appended to `er.errs`.
5. The request is `usable()` and does not carry the header: the fallback, and `edge_order` is appended to `er.errs` as well. Spec section 8.5 sends this request through its step 4, which counts it, and the count is what tells an operator that the order header does not reach nazr.
6. The request is not `usable()`: the fallback, and `edge_order` is appended to `er.errs` as well, whether or not it carries the header. Spec section 8.5 sends this request through its step 4 too, and that step counts. The header's value is not read: an edge header on such a request is ignored and not validated (spec section 8.2). `edge_order` is the one `edge_*` kind such a request moves; the other four are counted only for a value that was read and failed (the untrusted row of `TestEdgeInputs`, where no order header is configured, stays as it is).

**No order header is configured.** `len(sniffed) == 0` gives the fallback. Otherwise a new slice of the sniffed names without those the strip set has, with `Exact: true` and source `sniffed`, also when nothing is left.

**The fallback** is `httpfp.Order{Names: httpfp.SortedNames(r, strip.has), Exact: true}` with source `fallback`. One fallback serves every "configured but unusable" case, so a thumbmark does not depend on which failure occurred.

`headerOrder` in `server.go` is not edited: it keeps calling `OrderFor` on every request, which is also what consumes the queued capture.

- [ ] **Step 4: Count the source**

`metrics.go`: `edgeHeaderOrderTotal`, a `CounterVec` named `nazr_edge_header_order_total` with the help text "Header order source of fingerprinted requests in proxied mode (edge, fallback, sniffed)." and the label `source`, registered in `init`. `countEdge` increments it with `er.source` when that is non-empty. `countEdge` already runs once per `/thumbmark` and `/widget/report` request, the two routes that build a `header` component.

- [ ] **Step 5: Run the tests to verify they pass**

Run, from `apps/api`: `go test -race ./internal/server -count=1 && pnpm --filter @nazr/api lint`
Expected: `ok  	nazr/api/internal/server`, lint exit 0. `TestSecretOnlyLeavesThumbmarkUnchanged` and `TestEdgeSecretHygiene` of Task 5 still pass.

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/server/edge.go apps/api/internal/server/edge_order_test.go apps/api/internal/server/metrics.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(api): header order from the edge report, with a strip list for the sniffed order"
```

---

### Task 8: The widget verdict rule for untrusted requests

**Files:**
- Create: `apps/api/internal/server/edge_widget_test.go`
- Modify: `apps/api/internal/server/widget.go`, `apps/api/internal/server/interact.go`, `apps/api/internal/server/helpers_test.go` (the fake store)
- Test: `apps/api/internal/server/edge_widget_test.go`

**Interfaces:**
- Consumes: `(*server).edgeFor`, `(*edgeResult).untrusted` (Task 5); `store.WidgetReport.EdgeTrusted` and the store's refusal to upgrade a report stored as untrusted (Task 1).
- Produces: no new name. `fakeStore.UpgradeWidgetReport` mirrors the store's new condition.

- [ ] **Step 1: Write the failing tests in `edge_widget_test.go`**

```go
// widgetEdgeEnv is proxied mode with the interactive step on; check adds an edge secret.
func widgetEdgeEnv(t *testing.T, check bool) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config, s *fakeStore) {
		interactConfig(c, s)
		c.TLSMode = "proxied"
		if check {
			withSecrets(edgeSecretA)(c)
		}
	})
}

func secretIf(on bool) func(*http.Request) {
	return func(r *http.Request) {
		if on {
			r.Header.Set(edgeSecretHeader, edgeSecretA)
		}
	}
}

func noLang(r *http.Request) { r.Header.Del("Accept-Language") } // one danger point: inconclusive on its own merits

func TestWidgetUntrusted(t *testing.T) {
	for _, tc := range []struct {
		name          string
		check, secret bool
	}{{"no check configured", false, false}, {"trusted", true, true}, {"untrusted", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			untrusted := tc.check && !tc.secret
			e := widgetEdgeEnv(t, tc.check)

			// A report that classifies clean.
			ch, id := mintTestChallenge(t, e, "https://shop.example")
			out := postReport(t, e, widgetBody(t, e, ch, id), secretIf(tc.secret))
			rep := findReport(t, e, id)
			if untrusted {
				if out["verdict"] != "inconclusive" || out["token"] != nil || out["interactive"] != nil || rep.Verdict != "inconclusive" || rep.TokenIssuedAt != nil {
					t.Fatalf("untrusted clean report: outcome %v, stored %q issued %v", out, rep.Verdict, rep.TokenIssuedAt)
				}
			} else if out["verdict"] != "pass" || out["token"] == nil || rep.Verdict != "pass" || rep.TokenIssuedAt == nil {
				t.Fatalf("clean report: outcome %v, stored %q", out, rep.Verdict)
			}
			if (rep.EdgeTrusted == nil) == tc.check || (tc.check && *rep.EdgeTrusted != tc.secret) {
				t.Fatalf("edge_trusted %v with check %v secret %v", rep.EdgeTrusted, tc.check, tc.secret)
			}

			// A report that is inconclusive on its own merits: only the untrusted one gets no offer.
			ch, id = mintTestChallenge(t, e, "https://shop.example")
			out = postReport(t, e, widgetBody(t, e, ch, id), secretIf(tc.secret), noLang)
			if out["verdict"] != "inconclusive" || out["token"] != nil || (out["interactive"] == nil) != untrusted {
				t.Fatalf("inconclusive report: outcome %v, untrusted %v", out, untrusted)
			}
		})
	}
}

func TestInteractUntrusted(t *testing.T) {
	interact := func(e *env, ch, id string, secret bool) map[string]any {
		r := interactReq(t, e.key, marshal(t, interactReqBody(t, ch, id, interactBits, cleanTrace())))
		secretIf(secret)(r)
		w := e.do(r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return decodeResp(t, w)
	}
	// seed earns an interactive offer and returns its challenge and the report id.
	seed := func(e *env, secret bool) (string, string) {
		ch, id := mintTestChallenge(t, e, "https://shop.example")
		out := postReport(t, e, widgetBody(t, e, ch, id), secretIf(secret), noLang)
		offer, _ := out["interactive"].(map[string]any)
		if offer == nil {
			t.Fatalf("seed outcome %v", out)
		}
		return offer["challenge"].(string), id
	}

	// An offer earned through the edge, redeemed around it: the handler's existing failure path.
	e := widgetEdgeEnv(t, true)
	ch, id := seed(e, true)
	out := interact(e, ch, id, false)
	if rep := findReport(t, e, id); out["verdict"] != "interactive_failed" || out["token"] != nil || rep.Verdict != "interactive_failed" || rep.TokenIssuedAt != nil {
		t.Fatalf("untrusted interact: outcome %v, stored %q", out, rep.Verdict)
	}
	// A failed attempt is final, also for the same challenge sent through the edge afterwards.
	if out := interact(e, ch, id, true); out["verdict"] != "invalid" || out["token"] != nil {
		t.Fatalf("second attempt: %v", out)
	}

	// A report stored as untrusted is never upgraded, even by a trusted request with a valid challenge.
	e = widgetEdgeEnv(t, true)
	ch, id = mintTestInteractiveChallenge(t, e, "https://shop.example", interactBits)
	no := false
	e.store.reports = append(e.store.reports, store.WidgetReport{ID: id, APIKeyID: keyID, Verdict: "inconclusive", EdgeTrusted: &no})
	if out := interact(e, ch, id, true); out["verdict"] != "invalid" || out["token"] != nil || findReport(t, e, id).Verdict != "inconclusive" {
		t.Fatalf("upgrade of an untrusted report: %v, stored %q", out, findReport(t, e, id).Verdict)
	}

	// Through the edge, and with no check configured, the step works as today.
	for _, check := range []bool{true, false} {
		e := widgetEdgeEnv(t, check)
		ch, id := seed(e, check)
		if out := interact(e, ch, id, check); out["verdict"] != "interactive" || out["token"] == nil {
			t.Fatalf("check %v: outcome %v", check, out)
		}
	}
}

// The frame, health checks, siteverify callers and admin calls arrive without the secret by design.
func TestUntrustedRoutesStillServed(t *testing.T) {
	mk := func(check bool) *env {
		return newEnvWidget(t, func(c *config.Config, _ *fakeStore) {
			c.TLSMode, c.AdminToken = "proxied", "s3cret"
			if check {
				withSecrets(edgeSecretA)(c)
				withPeers(c)
			}
		}, widgetFS())
	}
	get := func(target string) *http.Request { return httptest.NewRequest(http.MethodGet, target, nil) }
	reqs := map[string]func(e *env) *http.Request{
		"healthz": func(*env) *http.Request { return get("/healthz") },
		"readyz":  func(*env) *http.Request { return get("/readyz") },
		"jwks":    func(*env) *http.Request { return get("/widget/v1/jwks.json") },
		"loader":  func(*env) *http.Request { return get("/widget/v1/loader.js") },
		"frame":   func(e *env) *http.Request { return get("/widget/v1/frame?k=" + e.key) },
		"admin": func(*env) *http.Request {
			r := get("/admin/keys")
			r.Header.Set("Authorization", "Bearer s3cret")
			return r
		},
		"siteverify": func(*env) *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/widget/v1/siteverify", strings.NewReader(`{"secret":"nzs_bogus","token":"a.b.c"}`))
			r.Header.Set("Content-Type", "application/json")
			return r
		},
		"preflight": func(*env) *http.Request {
			r := httptest.NewRequest(http.MethodOptions, "/thumbmark", nil)
			r.Header.Set("Origin", "https://shop.example")
			r.Header.Set("Access-Control-Request-Method", "POST")
			return r
		},
	}
	open, checked := mk(false), mk(true)
	before := metricValue(t, `nazr_edge_requests_total{trusted="false"}`)
	for name, mkReq := range reqs {
		a, b := open.do(mkReq(open)), checked.do(mkReq(checked))
		if b.Code != a.Code || b.Code == http.StatusForbidden {
			t.Errorf("%s: status %d with the check, %d without", name, b.Code, a.Code)
		}
		if name == "frame" && b.Code != http.StatusOK {
			t.Errorf("frame: status %d, want 200 without the secret", b.Code)
		}
	}
	if after := metricValue(t, `nazr_edge_requests_total{trusted="false"}`); after != before+float64(len(reqs)) {
		t.Fatalf("untrusted requests counted: %v, want %v", after-before, len(reqs))
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run, from `apps/api`: `go test ./internal/server -run 'TestWidgetUntrusted|TestInteractUntrusted|TestUntrustedRoutesStillServed' -count=1`
Expected: `TestWidgetUntrusted/untrusted` FAILS with "untrusted clean report: outcome map[token:... verdict:pass]", and `TestInteractUntrusted` FAILS with "untrusted interact". `TestUntrustedRoutesStillServed` passes already: Task 5 serves every route.

- [ ] **Step 3: Apply the rule in `processWidgetReport`**

After the verdict switch and before `rep` is built: when `er.untrusted()` and the verdict is `verdictPass`, the verdict becomes `verdictInconclusive`, so the report is stored and answered as `inconclusive` and no token is signed. The offer condition gains `&& !er.untrusted()`. `pow_failed` and `invalid` are not touched. `er` is the value Task 5 already reads in this function.

- [ ] **Step 4: Apply the rule in `processInteract` and in the fake store**

`processInteract` reads `er := s.edgeFor(r)` and treats the trace as passed only when `passed && !er.untrusted()`. An untrusted request therefore takes the existing failure branch: the upgrade is attempted with `interactive_failed` and no issue time, and the answer is `interactive_failed`, or `invalid` when the store refuses the report. No field is added to the stored interaction summary.

`fakeStore.UpgradeWidgetReport` in `helpers_test.go` skips a report with `r.EdgeTrusted != nil && !*r.EdgeTrusted`, as the store's `edge_trusted IS NOT FALSE` does, and its comment says so.

- [ ] **Step 5: Run the tests to verify they pass**

Run, from `apps/api`: `go test -race ./internal/server -count=1 && pnpm --filter @nazr/api lint`
Expected: `ok  	nazr/api/internal/server`, lint exit 0.

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/server/widget.go apps/api/internal/server/interact.go apps/api/internal/server/helpers_test.go apps/api/internal/server/edge_widget_test.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(api): no widget token for a request that fails the edge check"
```

---

### Task 9: Proxied mode behind a fake edge, on a real listener

**Files:**
- Create: `apps/api/internal/server/edge_e2e_test.go`
- Modify: none. A failure here belongs to the task that owns the code.

**Interfaces:**
- Consumes: the whole server, `conn.Listen`, `conn.ConnContext`, `config.Load` with the `cloudfront` preset.
- Produces: `TestProxiedBehindFakeEdge`, the Go half of spec section 15.3. It needs a real listener because header-order capture happens in `internal/conn`.

- [ ] **Step 1: Write the test**

```go
// startOrigin serves e.h on a loopback listener the way serve does in proxied mode.
func startOrigin(t *testing.T, e *env) string {
	t.Helper()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.h, ConnContext: conn.ConnContext, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(conn.Listen(tcp, conn.Options{}))
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
	return tcp.Addr().String()
}

func TestProxiedBehindFakeEdge(t *testing.T) {
	// The configuration an operator gets from the preset, a secret and a peer list, through config.Load.
	e := newEnv(t, func(c *config.Config, _ *fakeStore) {
		env := map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront", "NAZR_TRUSTED_PROXIES": "127.0.0.1/32",
			"NAZR_PROXY_SECRET_HEADER": edgeSecretHeader, "NAZR_PROXY_SECRET": edgeSecretA}
		loaded, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			t.Fatal(err)
		}
		if err := loaded.Validate(); err != nil {
			t.Fatal(err)
		}
		loaded.IPHashSalt, loaded.PowBits = c.IPHashSalt, c.PowBits
		*c = loaded
	})
	origin := startOrigin(t, e)
	target, _ := url.Parse("http://" + origin)

	// The fake edge overwrites the six viewer headers and the secret, as the real edge does.
	const reported = "Host:User-Agent:Accept:Accept-Language:Accept-Encoding:Content-Type:X-Api-Key:Content-Length"
	edge := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		for k, v := range map[string]string{
			"CloudFront-Viewer-JA4-Fingerprint": strings.ToUpper(edgeJA4),
			"CloudFront-Viewer-JA3-Fingerprint": edgeJA3,
			"CloudFront-Viewer-Header-Order":    reported,
			"CloudFront-Viewer-Header-Count":    "8",
			"CloudFront-Viewer-Address":         "198.51.100.10:46532",
			"CloudFront-Viewer-TLS":             edgeTLS,
			edgeSecretHeader:                    edgeSecretA,
		} {
			pr.Out.Header.Set(k, v)
		}
	}})
	t.Cleanup(edge.Close)

	events := func() []store.Event {
		e.store.mu.Lock()
		defer e.store.mu.Unlock()
		return slices.Clone(e.store.events)
	}
	post := func(base string, forge bool) map[string]any {
		req, err := http.NewRequest(http.MethodPost, base+"/thumbmark", bytes.NewReader(marshal(t, stockBody(t))))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", chromeUA)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("x-api-key", e.key)
		if forge { // what a caller that bypasses the edge would send
			req.Header.Set("CloudFront-Viewer-JA4-Fingerprint", edgeJA4)
			req.Header.Set("CloudFront-Viewer-Address", "198.51.100.10:46532")
			req.Header.Set("CloudFront-Viewer-Header-Order", "Evil:Order")
			req.Header.Set("CloudFront-Viewer-Header-Count", "2")
			req.Header.Set(edgeSecretHeader, "edge-edge-edge-edge-9")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		m, err := fingerprint.Decode(res.Body, 1<<22)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	// Through the edge.
	edgeBefore := metricValue(t, `nazr_edge_header_order_total{source="edge"}`)
	resp := post(edge.URL, false)
	wantOrder := []any{}
	for _, n := range strings.Split(strings.ToLower(reported), ":") {
		wantOrder = append(wantOrder, n)
	}
	if got := path(resp, "components", "header", "order"); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("header.order %v, want the order the edge reported %v", got, wantOrder)
	}
	if path(resp, "components", "ip", "address") != "198.51.100.10" || path(resp, "components", "tls") != nil || path(resp, "components", "h2") != nil {
		t.Fatalf("components %v", resp["components"])
	}
	ev := events()[0]
	if ev.EdgeTrusted == nil || !*ev.EdgeTrusted || ev.ClientPort != 46532 || ev.JA4 != edgeJA4 || ev.JA3Hash != edgeJA3 || ev.EdgeTLS != edgeTLS {
		t.Fatalf("event through the edge: %+v", ev)
	}
	if metricValue(t, `nazr_edge_header_order_total{source="edge"}`) != edgeBefore+1 {
		t.Fatal("the edge order source was not counted")
	}

	// The same request sent straight to the origin port, with forged edge headers.
	direct := post("http://"+origin, true)
	order, _ := path(direct, "components", "header", "order").([]any)
	if path(direct, "components", "ip", "address") != "127.0.0.1" || path(direct, "components", "tls") != nil ||
		slices.Contains(order, any("evil")) || len(order) == 0 {
		t.Fatalf("direct request honoured an edge header: %v", direct["components"])
	}
	for _, n := range order {
		if s := n.(string); strings.HasPrefix(s, "cloudfront-") || s == edgeSecretHeader {
			t.Fatalf("direct request: %q reached header.order", s)
		}
	}
	ev = events()[1]
	if ev.EdgeTrusted == nil || *ev.EdgeTrusted || ev.JA4 != "" || ev.JA3Hash != "" || ev.EdgeTLS != "" || ev.ClientPort == 0 {
		t.Fatalf("event of the direct request: %+v", ev)
	}
}
```

- [ ] **Step 2: Run the test**

Run, from `apps/api`: `go test -race ./internal/server -run TestProxiedBehindFakeEdge -count=1 -v && pnpm --filter @nazr/api lint`
Expected: PASS, lint exit 0. Every piece it exercises exists after Task 8, so a failure names the task to go back to: the order assertions belong to Task 7, the address, port and stored inputs to Task 6, the direct-request assertions to Task 5, the preset values to Task 4.

- [ ] **Step 3: Commit**

```bash
git add apps/api/internal/server/edge_e2e_test.go
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "test(api): proxied mode behind a fake edge on a real listener"
```

---

### Task 10: Hash agreement and the stock client in proxied mode (Playwright)

**Files:**
- Create: `apps/demo/e2e/fake-edge.ts`, `apps/demo/e2e/hash-agreement-proxied.spec.ts`
- Modify: `apps/demo/e2e/global-setup.ts`, `apps/demo/e2e/helpers.ts`
- Test: `apps/demo/e2e/hash-agreement-proxied.spec.ts`

**Interfaces:**
- Consumes: a built `apps/api/bin/nazr` that contains Tasks 1 to 8; the environment variables `global-setup.ts` already exports.
- Produces:
  - `fake-edge.ts`: `export const EDGE_SECRET_HEADER = "x-origin-verify"`, `export const EDGE_SECRET = "e2e-e2e-e2e-e2e-e2e"`, `export function startFakeEdge(listenPort: number, originPort: number): Promise<Server>` (`Server` from `node:http`).
  - `global-setup.ts`: a second API in proxied mode on `127.0.0.1:8444`, the fake edge on `127.0.0.1:8445`, and `process.env.NAZR_E2E_PROXIED_ENDPOINT = "http://127.0.0.1:8445"`.
  - `helpers.ts`: `export function proxiedEndpoint(): string`, which returns `process.env.NAZR_E2E_PROXIED_ENDPOINT` and throws `new Error("NAZR_E2E_PROXIED_ENDPOINT is not set")` when it is unset or empty, and `openDemo(page: Page, ep: string = endpoint()): Promise<void>`.

- [ ] **Step 1: Write the failing spec `hash-agreement-proxied.spec.ts`**

```ts
import { expect, test } from "@playwright/test";
import { apiKey, openDemo, proxiedEndpoint, run } from "./helpers";

// Property 1 of the design (section 8.6): the server hashes exactly the components it returns.
test("proxied mode behind an edge: server thumbmark equals the in-page hash", async ({ page }) => {
  await openDemo(page, proxiedEndpoint());
  const first = await run(page);

  const local = await page.evaluate(() => {
    const w = window as unknown as {
      __nazr: { stableStringify: (v: unknown) => string; hash: (s: string) => string };
      __nazrLast: { components: unknown };
    };
    return w.__nazr.hash(w.__nazr.stableStringify(w.__nazrLast.components));
  });
  expect(local).toBe(first.thumbmark);

  // The cloudfront preset keeps the edge JA4 out of the hash. An edge sends no HTTP/2 fingerprint.
  expect(first.components.tls).toBeUndefined();
  expect(first.components.h2).toBeUndefined();
  // header.order is the viewer's order as the edge reported it: lowercase, no edge-added names.
  const order = (first.components.header as { order?: string[] }).order ?? [];
  expect(order).toContain("user-agent");
  expect(order).toEqual(order.map((n) => n.toLowerCase()));
  expect(order.filter((n) => n.startsWith("cloudfront-") || n === "x-origin-verify")).toEqual([]);

  const second = await run(page);
  expect(second.thumbmark).toBe(first.thumbmark);
  expect(second.visitorId).toBeTruthy();
  expect(second.visitorId).toBe(first.visitorId);
  expect(second.info?.visitor?.isNew).toBe(false);
});

// Property 2: the stock client keeps working by setting only its endpoint.
test("proxied mode behind an edge: stock upstream ThumbmarkJS 1.12.0 works", async ({ page }) => {
  const q = new URLSearchParams({ key: apiKey(), endpoint: proxiedEndpoint() });
  const apiResponse = page.waitForResponse(
    (r) => r.url().endsWith("/thumbmark") && r.request().method() === "POST",
  );
  await page.goto(`/e2e/stock-client.html?${q}`);
  await page.waitForFunction(
    () => (window as unknown as { __stockDone: boolean }).__stockDone,
    undefined,
    { timeout: 30_000 },
  );
  expect((await apiResponse).status()).toBe(200);
  const state = await page.evaluate(() => {
    const w = window as unknown as {
      __stockResult?: {
        thumbmark?: string;
        visitorId?: string;
        info?: { classification?: unknown };
      };
      __stockError?: string;
    };
    return { result: w.__stockResult, error: w.__stockError };
  });
  expect(state.error).toBeUndefined();
  expect(state.result?.thumbmark).toMatch(/^[0-9a-f]{32}$/);
  expect(state.result?.visitorId).toBeTruthy();
  expect(state.result?.info?.classification).toBeTruthy();
});
```

- [ ] **Step 2: Add `proxiedEndpoint` and the `openDemo` parameter to `helpers.ts`**

The signatures are in Interfaces. `openDemo` fills `#endpoint` with `ep`. Existing callers pass nothing and keep the terminate-mode endpoint. `proxiedEndpoint` throws where the cast form would return `undefined`: an `undefined` argument selects `openDemo`'s default parameter, and the spec would then run against the terminate-mode API without saying so.

- [ ] **Step 3: Run the spec to verify it fails**

Run: `pnpm --filter @nazr/thumbmark build && pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api build && pnpm --filter @nazr/demo test:e2e hash-agreement-proxied`
Expected: both tests FAIL with `Error: NAZR_E2E_PROXIED_ENDPOINT is not set`, thrown by `proxiedEndpoint()` before either test opens a page, because `global-setup.ts` does not start the proxied API yet. The API build is required: `global-setup.ts` builds `bin/nazr` only when it is missing, and a binary from before Task 8 does not know the new variables. The suite needs Postgres as before (`NAZR_E2E_DATABASE_URL`, or a free port 5432).

- [ ] **Step 4: Write `fake-edge.ts`**

A `node:http` server on `127.0.0.1:<listenPort>` that forwards every request, `OPTIONS` included, to `http://127.0.0.1:<originPort>` with `http.request`, streams the body both ways, and returns the origin's status, headers and body unchanged. No dependency is added. On each forwarded request it does what the real edge is documented or assumed to do:

1. It drops any viewer-sent header whose lowercase name is one of the six below or `EDGE_SECRET_HEADER`, so a viewer cannot supply them.
2. It sets `CloudFront-Viewer-Header-Order` to the remaining viewer header names, in the order of `req.rawHeaders`, joined with `:`, and `CloudFront-Viewer-Header-Count` to their number.
3. It sets `CloudFront-Viewer-Address` to `<req.socket.remoteAddress>:<req.socket.remotePort>`, `CloudFront-Viewer-JA4-Fingerprint` to `t13d1516h2_8daaf6152771_02713d6af862`, `CloudFront-Viewer-JA3-Fingerprint` to `e7d705a3286e19ea42f587b344ee6865`, `CloudFront-Viewer-TLS` to `TLSv1.3:TLS_AES_128_GCM_SHA256:fullHandshake`, and `EDGE_SECRET_HEADER` to `EDGE_SECRET`.

`startFakeEdge` resolves once the server listens, and rejects on a listen error.

- [ ] **Step 5: Start the second API and the fake edge in `global-setup.ts`**

After the first API is ready and the key is created (both APIs use one database, so the key works for both):

- spawn `bin/nazr serve` again with the first API's `env` plus `NAZR_TLS_MODE: "proxied"`, `NAZR_LISTEN_ADDR: "127.0.0.1:8444"`, `NAZR_METRICS_ADDR: "off"`, `NAZR_DATA_DIR: join(tmp, "data-proxied")` (created first), `NAZR_PROXY_PRESET: "cloudfront"`, `NAZR_PROXY_SECRET_HEADER: EDGE_SECRET_HEADER`, `NAZR_PROXY_SECRET: EDGE_SECRET` and `NAZR_TRUSTED_PROXIES: "127.0.0.1/32"` (the certificate variables it inherits are read only in terminate mode);
- `await startFakeEdge(8445, 8444)`;
- wait for `http://127.0.0.1:8445/readyz` to answer 200 with the loop the first API uses, moved into a function that takes the URL and the child process, so the probe itself goes through the edge;
- set `process.env.NAZR_E2E_PROXIED_ENDPOINT = "http://127.0.0.1:8445"`.

`teardown` stops the second child the way it stops the first, and closes the fake edge, before it removes `tmp`. The first API, its port, its environment and the four variables already exported do not change.

- [ ] **Step 6: Run the whole demo e2e suite**

Run: `pnpm --filter @nazr/demo test:e2e`
Expected: every spec passes, the two new tests and the unchanged `hash-agreement`, `preflight-stability`, `stock-client` and `widget` specs.

- [ ] **Step 7: Lint and commit**

Run: `pnpm lint:biome && pnpm --filter @nazr/demo lint`
Expected: each exits 0. `pnpm typecheck` is not a check for these files: `apps/demo/tsconfig.json` includes only `src` and `vite.config.ts`, and Playwright transpiles the files under `e2e` without type-checking them. The evidence for the signatures in Interfaces is the run of Step 6 together with Biome.

```bash
git add apps/demo/e2e/fake-edge.ts apps/demo/e2e/hash-agreement-proxied.spec.ts apps/demo/e2e/global-setup.ts apps/demo/e2e/helpers.ts
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "test(demo): hash agreement and the stock client in proxied mode behind a fake edge"
```

---

### Task 11: The proxied Compose override and the `proxied` smoke pass

**Files:**
- Create: `deploy/compose/compose.proxied.yml`
- Modify: `deploy/compose/smoke.sh`, `deploy/compose/.env.example`, `docs/deploy-compose.md`, `CLAUDE.md`, `CONTRIBUTING.md`
- Test: `deploy/compose/smoke.sh` is the test.

**Interfaces:**
- Consumes: an image built from a tree that contains Tasks 1 to 8.
- Produces: the override file; a third pass in `smoke.sh` with 8 checks, so the script's last line becomes `RESULT: PASS (29 checks)`.

- [ ] **Step 1: Add the failing pass to `smoke.sh`**

`wait_ready` takes an optional base URL: `local url="${1:-https://localhost}"`, and probes `"$url/readyz"`. Its two existing callers pass nothing. After the redis pass and before the `RESULT` line:

```bash
check_proxied() {
  # The JA4 test vector has a line to itself: gitleaks reports it when it directly follows $NAZR_PROXY_SECRET.
  local ja4=t13d1516h2_8daaf6152771_02713d6af862
  local url=http://localhost:8080 secret=$NAZR_PROXY_SECRET
  local created key trusted untrusted m
  wait_ready "$url" || fail "[proxied] /readyz did not return 200 within 90s"
  ok "[proxied] /readyz 200"

  created=$("${PROXIED[@]}" exec -T api /nazr keys create --label smoke-proxied)
  key=$(echo "$created" | sed -n 1p | tr -d '\r\n')
  [ -n "$key" ] || fail "[proxied] could not create API key"
  ok "[proxied] key created"

  # Every post carries the edge headers; only the first carries the secret.
  ppost() {
    curl -s -X POST "$url/thumbmark" -H "x-api-key: $key" -H 'content-type: application/json' \
      -H "x-ja4: $ja4" -H 'x-client-addr: 198.51.100.10:46532' "$@" --data-binary "@$BODY"
  }
  trusted=$(ppost -H "x-origin-verify: $secret")
  echo "$trusted" | jq -e '.thumbmark | test("^[0-9a-f]{32}$")' >/dev/null || fail "[proxied] thumbmark format: $trusted"
  ok "[proxied] with the secret: thumbmark is 32 hex"
  echo "$trusted" | jq -e '.info.ip_address.ip_address == "198.51.100.10"' >/dev/null || fail "[proxied] client address not taken from the edge header: $trusted"
  ok "[proxied] with the secret: client address is the supplied one"
  echo "$trusted" | jq -e --arg ja4 "$ja4" '.components.tls.ja4 == $ja4' >/dev/null || fail "[proxied] tls.ja4 not taken from the edge header: $trusted"
  ok "[proxied] with the secret: components.tls.ja4 is the supplied one"

  untrusted=$(ppost)
  echo "$untrusted" | jq -e '(.thumbmark | test("^[0-9a-f]{32}$")) and .info.ip_address.ip_address != "198.51.100.10" and (.components | has("tls") | not)' >/dev/null ||
    fail "[proxied] request without the secret was rejected or its edge headers were honoured: $untrusted"
  ok "[proxied] without the secret: served, edge headers ignored"

  m=$(curl -sf http://127.0.0.1:9090/metrics)
  echo "$m" | grep -q 'nazr_edge_requests_total{trusted="true"}' || fail "[proxied] /metrics lacks nazr_edge_requests_total trusted=true"
  echo "$m" | grep -q 'nazr_edge_requests_total{trusted="false"}' || fail "[proxied] /metrics lacks nazr_edge_requests_total trusted=false"
  ok "[proxied] /metrics counts trusted and untrusted requests"

  if "${PROXIED[@]}" logs api 2>&1 | grep -q 'permission denied'; then
    fail "[proxied] 'permission denied' found in API logs"
  fi
  ok "[proxied] no 'permission denied' in API logs"
}

echo "--- proxied pass ---"
PROXIED=(docker compose -f docker-compose.yml -f compose.proxied.yml)
# Exported, so that up, exec and logs all interpolate the override (it refuses to run without
# NAZR_PROXY_SECRET), and set here, so that the caller's environment cannot change what the pass sends.
export NAZR_PROXY_SECRET_HEADER=x-origin-verify NAZR_PROXY_SECRET=smoke-smoke-smoke-smoke NAZR_CLIENT_ADDR_HEADER=x-client-addr
"${PROXIED[@]}" up -d >/dev/null 2>&1 || fail "[proxied] could not start the API from compose.proxied.yml"
check_proxied
```

The header comment of the script gains one line saying that the third pass restarts the API from `compose.proxied.yml`. The `cleanup` function is not edited: it tears the stack down through the base file alone, which needs none of the three variables.

- [ ] **Step 2: Run the script to verify the new pass fails**

```bash
pnpm build --filter=@nazr/widget
pnpm --filter @nazr/api sync-widget
docker compose -f deploy/compose/docker-compose.yml up -d --build
pnpm smoke:compose
```

Expected: the base and redis passes print their 21 `ok` lines, then `FAIL: [proxied] could not start the API from compose.proxied.yml` and `RESULT: FAIL (21 checks passed before failure)`, because the override does not exist yet. The script tears the stack down on exit.

- [ ] **Step 3: Write `deploy/compose/compose.proxied.yml`**

```yaml
# Override: proxied mode on plain HTTP on 8080, as behind an edge that terminates TLS.
# It has no default secret and refuses to start until NAZR_PROXY_SECRET is set, in .env
# or in the environment: whoever knows the secret passes as the edge. See docs/deploy-proxied.md.
#   docker compose -f docker-compose.yml -f compose.proxied.yml up -d
services:
  api:
    environment:
      NAZR_TLS_MODE: proxied
      NAZR_LISTEN_ADDR: ":8080"
      NAZR_HTTP_ADDR: "off" # the redirect listener is terminate-only; off also silences the "ignored" log line
      NAZR_PROXY_SECRET_HEADER: ${NAZR_PROXY_SECRET_HEADER:-x-origin-verify}
      NAZR_PROXY_SECRET: ${NAZR_PROXY_SECRET:?set NAZR_PROXY_SECRET to the secret the edge sends}
      NAZR_CLIENT_ADDR_HEADER: ${NAZR_CLIENT_ADDR_HEADER:-} # empty counts as absent, so a preset or the default applies
    ports: !override
      - "8080:8080"
      - "127.0.0.1:9090:9090"
```

No peer list is set: the smoke test's requests reach the container from the Docker bridge, whose address is not fixed. `:?` makes every `docker compose` command that reads this file fail with the message while the secret is unset, so no stack runs with a secret that is printed in this repository. `:-` with nothing after it leaves the client-address variable empty unless the caller sets it, and `config.Load` treats empty as absent, so `NAZR_PROXY_PRESET=cloudfront` in `.env` keeps the preset's header. The secret header's name keeps a default: a name is not a secret, and no preset supplies one.

- [ ] **Step 4: Run the script to verify it passes**

Run the four commands of Step 2 again.
Expected: the last line is `RESULT: PASS (29 checks)`.

- [ ] **Step 5: Update the count, the description and the example environment**

- `CLAUDE.md`, the `pnpm smoke:compose` comment in the Commands block: `21` becomes `29`.
- `CONTRIBUTING.md`, the sentence "It runs 21 checks": `21` becomes `29`.
- `docs/deploy-compose.md`, the paragraph that starts "To verify the stack end to end": "21 checks in all" becomes "29 checks in all", and the description of what the script does gains the third pass: it restarts the API from `compose.proxied.yml`, posts once with the secret, a JA4 header and a client-address header and once without the secret, and asserts that the supplied address and JA4 are used only in the first response and that `/metrics` shows `nazr_edge_requests_total` with `trusted="true"` and `trusted="false"`. The bullet list that introduces `compose.plain.yml` gains a bullet for `compose.proxied.yml` with its `docker compose -f ... -f ...` command, the statement that it has no default secret and refuses to start until `NAZR_PROXY_SECRET` is set in `.env` or the environment, and a link to `deploy-proxied.md`. That file arrives in Task 13. Until then the link, like the one in the override's comment, has no target; no check in this repository follows Markdown links.
- `deploy/compose/.env.example`: the comment above `# NAZR_TRUSTED_PROXIES=` gains "; when set, also the peers whose edge headers are trusted". After the `# NAZR_JA4_HEADER=x-ja4` line, ten variables are added in the file's existing form, one comment line starting "Proxied mode:" and one commented assignment with the default, in this order: `NAZR_PROXY_PRESET=`, `NAZR_PROXY_SECRET_HEADER=`, `NAZR_PROXY_SECRET=`, `NAZR_JA3_HEADER=`, `NAZR_HEADER_ORDER_HEADER=`, `NAZR_HEADER_COUNT_HEADER=`, `NAZR_CLIENT_ADDR_HEADER=`, `NAZR_EDGE_TLS_HEADER=`, `NAZR_PROXY_STRIP_HEADERS=`, `NAZR_PROXY_HASH_TLS=true`. The comment of `NAZR_JA4_HEADER` gains "; off disables it".

Run: `pnpm lint:biome && grep -rn '21 checks' CLAUDE.md CONTRIBUTING.md docs/deploy-compose.md`
Expected: Biome exits 0 and `grep` prints nothing.

- [ ] **Step 6: Commit**

```bash
git add deploy/compose/compose.proxied.yml deploy/compose/smoke.sh deploy/compose/.env.example docs/deploy-compose.md CLAUDE.md CONTRIBUTING.md
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "feat(deploy): proxied compose override and smoke pass"
```

---

### Task 12: Reference documents

**Files:**
- Modify: `docs/configuration.md`, `docs/protocol.md`, `docs/widget.md`, `docs/signals.md`, `docs/deploy-aws.md`, `README.md`, `CLAUDE.md`
- Test: none. The checks are Steps 8 and 9.

**Interfaces:**
- Consumes: the behaviour of Tasks 1 to 8, and the values in Global Constraints.
- Produces: documents that describe it. Several of them link to `deploy-proxied.md`, which Task 13 creates: for the one commit in between the links have no target, and no check in this repository follows Markdown links. Every statement below is a requirement on the text. The wording is the writer's, in the plain style of the surrounding document, without em dashes. No edit names a consumer of nazr, and no edit names a FoxIO-licensed method.

- [ ] **Step 1: `docs/configuration.md`**

- Core table: ten new rows after the `NAZR_JA4_HEADER` row, in the order of the table in Global Constraints with `NAZR_PROXY_PRESET` first, in the table's four columns. Type and Default come from Global Constraints (`NAZR_PROXY_SECRET` is "list of one or two strings, secret"). Each Meaning starts "Proxied mode:" and states the "Effect" cell of spec sections 8.2 and 8.3 for that variable, including: for the secret header, "set it together with `NAZR_PROXY_SECRET` or not at all" and that it cannot be a header nazr reads for another purpose; for the secret, at least 16 characters each, two values for rotation, and that a value cannot contain a comma because the list is split on commas; for the JA3 and edge TLS headers, the column they are stored in and "never a component"; for the count header, that it is ignored without an order header; for the strip list, the trailing `*` and that it is never applied to an order the edge reported; for `NAZR_PROXY_HASH_TLS`, that with `false` the JA4 is still stored and classified; and for `NAZR_PROXY_PRESET` and `NAZR_PROXY_HASH_TLS` each, one sentence that changing the value changes every thumbmark of the deployment, with a link to the Continuity section of `deploy-proxied.md` (spec section 8.9).
- The `NAZR_TRUSTED_PROXIES` row gains: when non-empty it is also the list the connection's socket peer must be inside for a request's edge headers to be trusted. The `NAZR_JA4_HEADER` row gains: the value must be a JA4 and is lowercased, anything else is dropped, and `off` disables the input.
- A new section "## Proxied-mode presets" between the "Core" and "Intel" sections: a preset supplies values for variables that are absent or empty; a variable set to a non-empty value overrides it; `off` disables one input; the preset applies only in proxied mode and is ignored with a log line elsewhere; `--print-config` shows the effective values. Then the `cloudfront` table of Global Constraints with the strip list printed in full, all eleven entries as `Load` produces them, and the sentence that an explicit `NAZR_PROXY_STRIP_HEADERS` replaces the list, so an operator copies it and adds to it. It says that `cloudfront` is the only preset, that it is provisional until it has been tested on a real distribution, and that its `NAZR_PROXY_HASH_TLS=false` does not change in a later release.
- The sentence that lists invalid values (it starts "Invalid values (bad `NAZR_TLS_MODE`") gains the new rules: an unknown `NAZR_PROXY_PRESET`, a secret without its header or the reverse, more than two secrets, a secret shorter than 16 characters, a secret header name nazr reads for another purpose.
- The "Secrets" sentence gains `NAZR_PROXY_SECRET`.
- The "Reference output" block is regenerated, not typed: `pnpm --filter @nazr/api build && env -i PATH=$PATH HOME=$HOME apps/api/bin/nazr serve --print-config`. It has 62 lines. The ten new ones, at their sorted positions: `NAZR_CLIENT_ADDR_HEADER=`, `NAZR_EDGE_TLS_HEADER=`, `NAZR_HEADER_COUNT_HEADER=`, `NAZR_HEADER_ORDER_HEADER=`, `NAZR_JA3_HEADER=`, `NAZR_PROXY_HASH_TLS=true`, `NAZR_PROXY_PRESET=`, `NAZR_PROXY_SECRET=`, `NAZR_PROXY_SECRET_HEADER=`, `NAZR_PROXY_STRIP_HEADERS=`.

- [ ] **Step 2: `docs/protocol.md`**

- Connection modes table, the `proxied` row. Captured: the JA4, and optionally the JA3 hash, the viewer's header order, the edge's TLS description, from headers the edge sets; no HTTP/2 fingerprint. Client IP: the client-address header when configured, else `NAZR_CLIENT_IP_HEADER`; the socket peer when the request is not edge-trusted.
- The `proxied:` bullet. The sentence "Headers are trusted regardless of the peer, so the listener must be reachable only through the proxy." and the one after it are replaced by the trust rule: a request is edge-trusted when the socket peer is inside `NAZR_TRUSTED_PROXIES` (when that is set) and it carries exactly one value of `NAZR_PROXY_SECRET_HEADER` equal to a configured secret (when one is set); the socket peer is the TCP peer, not a PROXY protocol address; on a request that is not edge-trusted every edge header and the client-IP header are ignored, the client is the socket peer, the request is still served, its row has `edge_trusted = false` and it never earns a widget token; with neither check configured every request is treated as before, `edge_trusted` is NULL and `serve` warns at start; the listener should still be reachable only through the edge. The bullet links to `deploy-proxied.md`.
- A new bullet after it on `header.order` in proxied mode: from the edge's report when `NAZR_HEADER_ORDER_HEADER` is configured and the report is usable; else the sniffed order without the names in `NAZR_PROXY_STRIP_HEADERS`; the sorted fallback, without those names, when a configured report is missing, truncated or untrusted, and each such request is counted under the `edge_order` kind of `nazr_fingerprint_parse_errors_total`, a request that failed the edge check included.
- A new bullet on validation: the accepted form of each edge value, that a value which fails is treated as absent and counted in `nazr_fingerprint_parse_errors_total`, and that a header sent more than once fails. One clause covers the carve-out: in a deployment that sets none of the proxied-mode variables this release adds, the JA4 header is still read by its first line.
- `POST /beacon`: the sentence "the JA4 is taken from the live connection (terminate mode) or from `NAZR_JA4_HEADER` (proxied mode) when present" gains "on an edge-trusted request".
- `POST /widget/report`: the `interactive` bullet and the `verdict` bullet gain that a request that fails the edge check is answered `inconclusive` at best and gets no `interactive` offer.
- `POST /widget/interact`: the bullet on checks gains that a request that fails the edge check is `interactive_failed`, and the bullet on the upgrade gains that a report stored from a request that failed the edge check is never upgraded.
- "Deviations from the design spec" gains one bullet: proxied mode has edge trust and edge inputs that the parent spec does not describe (the secret and peer check, the validated JA4, the JA3, header-order, client-address and edge-TLS headers, presets), with a link to `deploy-proxied.md`.

- [ ] **Step 3: `docs/widget.md`**

- The verdict table: the `pass` row gains "and the request passed the edge check, when one is configured"; the `inconclusive` row gains that a report from a request that fails the edge check lands here whatever its classification.
- The `correlation` bullet gains: behind an edge that terminates TLS, `ja4_match` is unreliable, because the report and the `/thumbmark` request can carry different edge JA4 values for one browser.
- "When it runs" gains one condition: the request passed the edge check, when one is configured.

- [ ] **Step 4: `docs/signals.md`**

- Server components table, the `tls` row, "Present when": also absent in `proxied` mode when `NAZR_PROXY_HASH_TLS` is `false`, which the `cloudfront` preset selects; the JA4 is then stored on the event and used for classification, and is not part of the thumbmark.
- The paragraph that starts "Header order is captured per request": the clause "`proxied` sees whatever order the proxy forwards" is replaced by where `header.order` comes from behind an edge (the three sources of Step 2).
- "`ua_tls_mismatch` and the JA4 corpus" gains a note: an edge JA4 can vary for one browser when the edge resumes sessions, the family lookup matches the whole string, so the signal covers only the values the corpus knows; and in a proxied deployment whose edge always sends a JA4 no beacon is requested, so the signal fires only with `NAZR_JA4DB_URL` configured.

- [ ] **Step 5: `docs/deploy-aws.md`**

The sentence that starts "**Do not put an ALB, CloudFront, API Gateway or a TLS listener on the NLB in front of it.**" is amended, not removed: doing so replaces the client's handshake; what is lost is the TLS extension, cipher, group and signature-algorithm lists, the HTTP/2 fingerprint and nazr's own JA4; `deploy-proxied.md` describes how to run behind such an edge safely; the NLB passthrough design of this guide stays the one that gives the full signal set.

- [ ] **Step 6: `README.md`**

The mode table's `proxied` row. Captured: JA4 and, when the edge supplies them, the JA3 hash, the viewer's header order and the client address, from edge headers; no HTTP/2 fingerprint. Use when: TLS ends at an edge or proxy; the bold warning becomes that edge headers are honoured only from a trusted peer or with the edge secret once `NAZR_TRUSTED_PROXIES` or `NAZR_PROXY_SECRET` is set, and that with neither set anyone who can connect can forge them. Then `pnpm exec biome format --write README.md`, because the table is padded by Biome.

- [ ] **Step 7: `CLAUDE.md`**

"Deliberate stability choices" gains one entry after "JA3 is event-only": **under the `cloudfront` preset the edge JA4 is not in the hash** (`NAZR_PROXY_HASH_TLS=false`), because an edge resumes TLS sessions and its JA4 is not assumed to be one value per browser; the preset's value does not change after release, and a deployment opts in by setting the variable. In "Connection capture", the `proxied` line gains "on an edge-trusted request (`internal/server/edge.go`)".

- [ ] **Step 8: Check the documents against the binary and the linter**

```bash
pnpm --filter @nazr/api build
diff <(env -i PATH=$PATH HOME=$HOME apps/api/bin/nazr serve --print-config) <(awk '/^## Reference output/{f=1;next} f&&/^```text/{p=1;next} p&&/^```/{exit} p' docs/configuration.md)
for v in $(env -i PATH=$PATH HOME=$HOME apps/api/bin/nazr serve --print-config | cut -d= -f1); do grep -q "^| \`$v\`" docs/configuration.md || echo "no table row: $v"; done
pnpm lint:biome
```

Expected: `diff` prints nothing, the loop prints nothing, Biome exits 0.

- [ ] **Step 9: Check the text rules and commit**

Run: `git diff -U0 -- docs README.md CLAUDE.md | grep -E '^\+' | grep -n -e $'\xe2\x80\x94' -e $'\xe2\x80\x93' ; git diff -U0 -- docs README.md CLAUDE.md | grep -E '^\+' | grep -o -E '(JA4[A-Z]+|ja4[a-z]+)([^A-Za-z0-9]|$)' | grep -v -i '^ja4db' | sort -u`
Expected: both print nothing. The first searches the added lines for the two long dash characters. The second searches them for `JA4` or `ja4` run together with more letters of one case, which is how the name of another method is written and how nothing this task adds is written: `JA4DB` (in `NAZR_JA4DB_URL`) is set aside, and `x-ja4`, `ja4_match`, `edge_ja4` and `NAZR_JA4_HEADER` do not match. Any output is a stop: the edit named something this plan does not add.

```bash
git add docs/configuration.md docs/protocol.md docs/widget.md docs/signals.md docs/deploy-aws.md README.md CLAUDE.md
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "docs(docs): edge trust, edge inputs and presets in proxied mode"
```

---

### Task 13: The deployment guide `docs/deploy-proxied.md`

**Files:**
- Create: `docs/deploy-proxied.md`
- Modify: `README.md` (the Deploy list), `docs/configuration.md` (the "Related" line)
- Test: none. The checks are Step 3.

**Interfaces:**
- Consumes: the behaviour of Tasks 1 to 8, the override of Task 11, the anchors Task 12 linked to.
- Produces: the guide spec section 16 lists. The wording is the writer's. Every item of Step 1 is a statement the guide must make, each traceable to the spec section in brackets.

- [ ] **Step 1: Write the guide**

Title: "Deploy behind a CDN (proxied mode)". It opens by saying what the page is for, that the `cloudfront` preset is provisional until the header-order and JA4 behaviour of a real distribution has been tested and may change thumbmarks once more in a corrective release, and that the NLB passthrough design of `deploy-aws.md` is the one that gives the full signal set. Then, in this order:

1. **What is lost** [8.8]: `tls.extensions`, `tls.ciphers`, `tls.groups`, `tls.sig_algs`, `tls.version`, `tls.sni`, `tls.alpn`, `tls.ja4_r`, the whole `h2` component, `events.h2fp` and the `h2_automation` rule. No edge function recovers them.
2. **nazr's settings**: `NAZR_TLS_MODE=proxied`, `NAZR_PROXY_PRESET=cloudfront`, `NAZR_PROXY_SECRET_HEADER` and `NAZR_PROXY_SECRET`, `NAZR_TRUSTED_PROXIES` set to the balancer's subnets, `NAZR_WIDGET_ISSUER` set [16], and `NAZR_PROXY_HASH_TLS`, which the preset sets to `false`. An example environment block uses `<secret>` placeholders and a header name such as `x-origin-verify`. Next to each of the three switches, the mode, the preset and `NAZR_PROXY_HASH_TLS`, the section says that changing it changes every thumbmark of the deployment, and links to the Continuity section [8.9].
3. **The origin request policy** [8.3]: a custom policy with header behaviour `allViewerAndWhitelistCloudFront` and the six headers `CloudFront-Viewer-JA4-Fingerprint`, `CloudFront-Viewer-JA3-Fingerprint`, `CloudFront-Viewer-Header-Order`, `CloudFront-Viewer-Header-Count`, `CloudFront-Viewer-Address`, `CloudFront-Viewer-TLS`; why `whitelist` does not fit the quota of ten.
4. **What must reach the origin unmodified** [8.5]: `User-Agent`, `Accept`, `Accept-Encoding`, `Accept-Language` and the client hints (fingerprint inputs); `x-api-key`, `Origin`, `Referer`, `Content-Type` and `Host`; and the `OPTIONS` method, because nazr answers preflights itself.
5. **The origin secret** [8.2, 14]: a custom origin header, not named `x-amz-*` or `x-edge-*`; rotation with two values (add the new value to `NAZR_PROXY_SECRET`, switch the edge, remove the old value); a value cannot contain a comma; the header never reaches a log or `header.order`.
6. **Reachability** [14]: the origin is reachable only through the edge. A request that fails the edge check is still served, is marked `edge_trusted = false`, has its edge headers ignored and never earns a widget token, and health checks, `siteverify` callers and admin calls arrive that way by design.
7. **Viewer-sent edge header names** [14]: until it is tested whether the edge overwrites them, block at the edge's web firewall any viewer request that carries a header named like one of the six; the operator confirms that the firewall can match on a header name.
8. **Protocol settings**: viewer HTTP redirected to HTTPS, because the JA3 and JA4 headers exist only for HTTPS requests; HTTP/3 off on the distribution, unsupported in front of nazr until tests prove it [8.7]; HTTP/1.1 to the target and an HTTP health check on `/healthz`; no caching of the dynamic routes.
9. **No header editing at viewer-request** [15.1 T17]: no function that adds, removes or rewrites request headers on nazr's paths, until its effect on the reported order is tested.
10. **What changes for the signals** [8.6]: under the preset the edge JA4 is stored and classified but is not in the thumbmark; `correlation.ja4_match` is unreliable behind an edge; `ua_tls_mismatch` fires there only with `NAZR_JA4DB_URL` configured.
11. **Continuity** [8.9]: changing the mode, changing the preset or flipping `NAZR_PROXY_HASH_TLS` changes every thumbmark; browsers that still hold their visitor id keep their visitor, every other browser becomes a new one. The table of spec section 8.9 is reproduced.
12. **The first hour** [8.2, 8.5]: `nazr_edge_requests_total`, read as the `trusted="true"` rate (it drops when a secret rotation or an upgrade fails; `trusted="false"` is never zero); `nazr_edge_header_order_total` and the `edge_order` kind of `nazr_fingerprint_parse_errors_total`, which rise together: with an order header configured every request that takes the fallback is counted under `edge_order`, a request that failed the edge check included, so the two are read beside `trusted="false"`. A `fallback` share and an `edge_order` count that rise while the `trusted="true"` rate holds mean that the order header does not reach nazr (it is missing from the origin request policy) or that the edge's count and order disagree; a rise that comes with a rise in `trusted="false"` comes from requests that failed the edge check, and a caller that reaches the origin directly can cause it at will; the other `edge_*` kinds of `nazr_fingerprint_parse_errors_total`, which a request that failed the edge check never moves.
13. **Other edges**: without a preset, set the individual variables by hand and list the edge's added header names, the edge input headers included, in `NAZR_PROXY_STRIP_HEADERS`. `deploy/compose/compose.proxied.yml` is a local stand-in for trying the settings: it starts only with `NAZR_PROXY_SECRET` set, and it takes the other proxied-mode variables from `.env`.

The guide names no consumer of nazr, carries no real address, secret or log line, and names no FoxIO-licensed method.

- [ ] **Step 2: Link it**

`README.md`, the Deploy list, gains after the AWS item: `- [Behind a CDN](docs/deploy-proxied.md): proxied mode behind an edge that terminates TLS, with a reduced signal set`. `docs/configuration.md`, the "Related" line, gains `[deploy-proxied.md](deploy-proxied.md)`.

- [ ] **Step 3: Check and commit**

Run: `pnpm lint:biome ; grep -n -e $'\xe2\x80\x94' -e $'\xe2\x80\x93' docs/deploy-proxied.md ; grep -o -E '\]\([^)#]+' docs/deploy-proxied.md | sed 's/](//' | grep -v '^http' | while read -r f; do test -e "docs/$f" || echo "broken link: $f"; done`
Expected: Biome exits 0, and the two other commands print nothing.

```bash
git add docs/deploy-proxied.md README.md docs/configuration.md
{ ! command -v gitleaks >/dev/null || gitleaks git --no-banner --redact --pre-commit --staged . ; } && git commit -m "docs(docs): deployment guide for proxied mode behind a CDN"
```

---

### Task 14: Verification

**Files:** none. This task changes nothing and commits nothing. A failure goes back to the task that owns the file.

**Interfaces:**
- Consumes: every earlier task, and `BASE`, the parent of Task 1's commit. No earlier task hands the hash over; set it first in every shell this task uses:

  ```bash
  BASE=$(git rev-parse "$(git log --format=%H --grep='^feat(api): edge columns on events and widget reports$' | tail -1)~1") && echo "$BASE"
  ```

  Expected: one hash. An error means Task 1's commit is not on this branch under its subject: stop and report.
- Other work may have landed on `main` between `BASE` and `HEAD`, and Steps 6 to 10 read `"$BASE"..HEAD` as a whole. A line or a path that a commit outside this plan brought is not this plan's concern. `git log --format='%h %s' "$BASE"..HEAD -- <path>` names the commits that touched a path, and with `-S'<text>'` the one that brought a line. This plan's commits are the thirteen whose subjects are in the commit steps of Tasks 1 to 13, and any fix commit made on top of one of them while this plan was executed.
- Produces: the evidence that Phase A is done, and the backward-compatibility proof of spec section 17.

- [ ] **Step 1: Lint and typecheck**

Run, from the repository root: `pnpm lint && pnpm lint:biome && pnpm typecheck`
Expected: each exits 0.

- [ ] **Step 2: Unit tests, with the database required**

```bash
pnpm test
(cd apps/api && NAZR_TEST_REQUIRE_DB=1 go test -race ./...)
```

Expected: every Turborepo task succeeds, and every Go package prints `ok` or `[no test files]`, with `internal/store` not skipped.

- [ ] **Step 3: Fixture drift**

Run: `pnpm --filter @nazr/thumbmark fixtures && git diff --exit-code apps/api/testdata/fixtures`
Expected: exit 0, no diff. Phase A changes nothing in the client's stringify, hash or filter code.

- [ ] **Step 4: Demo e2e against a rebuilt binary**

```bash
pnpm --filter @nazr/thumbmark build
pnpm build --filter=@nazr/widget
pnpm --filter @nazr/demo build
pnpm --filter @nazr/api build
pnpm --filter @nazr/demo test:e2e
```

Expected: the whole suite passes: `device-proof`, `device-proof-webdriver`, `hash-agreement`, `hash-agreement-proxied` (two tests), `preflight-stability`, `stock-client`, `widget`.

- [ ] **Step 5: Compose smoke, with the proxied pass**

```bash
pnpm build --filter=@nazr/widget
pnpm --filter @nazr/api sync-widget
docker compose -f deploy/compose/docker-compose.yml up -d --build
pnpm smoke:compose
```

Expected: eight `ok   - [proxied]` lines, and the last line `RESULT: PASS (29 checks)`.

- [ ] **Step 6: Backward compatibility: the same request against the binary of `BASE` and the binary of `HEAD`**

A deployment that sets none of the new variables must keep its thumbmarks, its stored columns and its responses. The script builds both binaries, gives each its own empty database, sends one fixed request per mode and compares. It writes only to a temporary directory and to one container that it removes.

```bash
set -euo pipefail
BASE=$(git rev-parse "$(git log --format=%H --grep='^feat(api): edge columns on events and widget reports$' | tail -1)~1") # the parent of Task 1's commit
TMP=$(mktemp -d)
BODY=$PWD/apps/api/testdata/requests/stock-client-body.json
git archive "$BASE" apps/api | tar -x -C "$TMP"
(cd "$TMP/apps/api" && go build -o "$TMP/nazr-base" ./cmd/nazr)
(cd apps/api && go build -o "$TMP/nazr-head" ./cmd/nazr)
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout "$TMP/key.pem" -out "$TMP/cert.pem" \
  -subj /CN=localhost -addext subjectAltName=DNS:localhost,IP:127.0.0.1 -days 1 2>/dev/null
docker run -d --name nazr-compat -e POSTGRES_PASSWORD=nazr -p 127.0.0.1:55432:5432 postgres:17.11-alpine >/dev/null
until docker exec nazr-compat pg_isready -U postgres -h 127.0.0.1 >/dev/null 2>&1; do sleep 1; done
for db in base head; do docker exec nazr-compat createdb -U postgres "$db"; done

probe() { # probe <binary> <database> <mode>: the comparable part of one /thumbmark response
  local bin=$1 db=$2 mode=$3 scheme=http proto=--http1.1 pid key
  local -a e=("NAZR_DATABASE_URL=postgres://postgres:nazr@127.0.0.1:55432/$db?sslmode=disable" "NAZR_TLS_MODE=$mode"
    NAZR_LISTEN_ADDR=127.0.0.1:18443 NAZR_HTTP_ADDR=off NAZR_METRICS_ADDR=off "NAZR_DATA_DIR=$TMP/data"
    NAZR_LISTS_DISABLE=maxmind,apple,tor,datacenter,vpn,ja4db NAZR_COLLECT_SAMPLE_RATE=1)
  if [ "$mode" = terminate ]; then
    scheme=https proto=--http2
    e+=("NAZR_TLS_CERT_FILE=$TMP/cert.pem" "NAZR_TLS_KEY_FILE=$TMP/key.pem")
  fi
  mkdir -p "$TMP/data"
  env "${e[@]}" "$bin" serve >/dev/null 2>&1 &
  pid=$!
  until [ "$(curl -sk -o /dev/null -w '%{http_code}' "$scheme://127.0.0.1:18443/readyz")" = 200 ]; do sleep 0.5; done
  key=$(env "${e[@]}" "$bin" keys create --label compat | sed -n 1p | tr -d '\r\n')
  curl -sk "$proto" -X POST "$scheme://127.0.0.1:18443/thumbmark" -H "x-api-key: $key" -H 'content-type: application/json' \
    -H 'x-ja4: t13d1516h2_8daaf6152771_02713d6af862' -H 'x-forwarded-for: 192.0.2.9' --data-binary "@$BODY" |
    jq -S '{thumbmark, components, classification: .info.classification, ip: .info.ip_address, keys: keys}'
  kill "$pid"
  wait "$pid" 2>/dev/null || true
}
for mode in terminate plain proxied; do
  probe "$TMP/nazr-base" base "$mode" >"$TMP/base-$mode.json"
  probe "$TMP/nazr-head" head "$mode" >"$TMP/head-$mode.json"
  diff "$TMP/base-$mode.json" "$TMP/head-$mode.json" && echo "same response: $mode"
done

q() { docker exec nazr-compat psql -U postgres -d "$1" -At -c "$2"; }
old='SELECT ja4, h2fp, ja3_hash, user_agent, path, thumbmark, client_hash, host(ip), ip_hash, classification::text, signals::text FROM events ORDER BY created_at'
diff <(q base "$old") <(q head "$old") && echo "same stored columns"
q head 'SELECT count(*) FROM events WHERE edge_trusted IS NOT NULL OR edge_tls IS NOT NULL'
q head 'SELECT count(*), count(client_port) FROM events'
docker rm -f nazr-compat >/dev/null
rm -rf "$TMP"
```

Expected: `same response: terminate`, `same response: plain`, `same response: proxied`, `same stored columns`, then `0` (no trust flag and no edge TLS string without a check or a header configured) and `3|2` (the port of the two direct modes is stored; in legacy proxied mode it is NULL). The compared object holds the thumbmark, every component, the classification, the address block and the response's top-level key set. The request sends a lowercase, valid JA4 in `x-ja4`, the one shape that the exceptions of spec section 17 leave unchanged. A difference in any mode is a regression: stop, remove the container and the temporary directory, and go back to the task that owns the difference.

- [ ] **Step 7: Existing tests were followed, not loosened**

Run: `git diff "$BASE"..HEAD -- apps/api/internal/server/server_test.go apps/api/internal/httpfp/httpfp_test.go apps/api/internal/conn/conn_test.go apps/api/internal/config/config_test.go apps/api/internal/store/store_test.go | grep -E '^-[^-]'`
Expected: the removed lines are only these: the `[]string` call forms of `EffectiveOrder` and `Component`, the two `serverComponents(` calls of `TestServerComponentsStringifiable`, `const latestMigration = 6` with its comment, and the lines of `TestRedactedHidesSecrets`, `TestLoadDefaults`, `TestThumbmarkHappyPath` and `TestProxiedModeReadsJA4Header` that gained a condition. No assertion about a thumbmark, a component or a response was removed. A removed line that a commit outside this plan made is set aside as Interfaces says.

- [ ] **Step 8: The invariants and the frozen files**

```bash
git log --oneline "$BASE"..HEAD -- packages/thumbmark apps/api/internal/fingerprint apps/api/internal/jsnum apps/api/testdata/fixtures \
  apps/api/go.mod apps/api/go.sum apps/api/Dockerfile .github deploy/terraform deploy/compose/docker-compose.yml deploy/compose/compose.plain.yml \
  apps/api/internal/conn/peek.go apps/api/internal/conn/h1sniff.go apps/demo/e2e/hash-agreement.spec.ts apps/demo/e2e/stock-client.spec.ts \
  .gitleaks.toml .gitleaksignore pnpm-lock.yaml '*package.json' docs/superpowers \
  apps/api/migrations/00001_init.sql apps/api/migrations/00002_*.sql apps/api/migrations/00003_*.sql apps/api/migrations/00004_*.sql apps/api/migrations/00005_*.sql apps/api/migrations/00006_*.sql
ls apps/api/migrations
```

Expected: the first command lists none of this plan's commits. A commit by other work on `main`, or the commit that adds this plan to `docs/superpowers/plans/`, is not this plan's concern. The second lists seven files, the last one `00007_edge.sql`.

- [ ] **Step 9: Nothing for a FoxIO-licensed method, nothing private, no secret**

```bash
git diff "$BASE"..HEAD -- apps deploy docs README.md CLAUDE.md CONTRIBUTING.md ':!docs/superpowers' | grep -E '^\+' | grep -o -E '(JA4[A-Z]+|ja4[a-z]+)([^A-Za-z0-9]|$)' | grep -v -i '^ja4db' | sort -u
git diff "$BASE"..HEAD -- apps deploy | grep -E '^\+' | grep -n -E 'go:build|\+build'
git log --name-only --format= "$BASE"..HEAD | sort -u | git check-ignore --stdin --no-index
command -v gitleaks >/dev/null && gitleaks git --no-banner --redact --log-opts="$BASE..HEAD" .
```

Expected: the first prints nothing. It is the search of Task 12 Step 9 over everything this plan added: `JA4` or `ja4` run together with more letters of one case. `JA4DB` is set aside, and this plan's own names (`JA4Header`, `validJA4`, `edgeJA4`, `TestProxiedJA4Validation`, `x-ja4`, `edge_ja4`) do not match. A token it prints is either a name this plan must not add, which is a stop, or an implementer's identifier written in one case, which is reported as such. The second prints nothing: no build tag was added. The third prints nothing, with exit status 1: no commit in the range carries a path that git ignores or excludes. The fourth ends with `no leaks found`, or prints nothing when the binary is not installed. A line of the first two commands, or a path of the third, that a commit outside this plan brought is set aside as Interfaces says.

- [ ] **Step 10: Report**

Run: `git log --oneline "$BASE"..HEAD && git rev-parse "$BASE" && git tag --merged "$BASE"`
Expected: the thirteen commits of Tasks 1 to 13, in order, with any fix commits, possibly interleaved with other work; the hash of `BASE`; and the tags reachable from it. Report the result to the owner with three things: the outcome of Task 4 Step 6 (the two strip names); the outcomes of Steps 6 to 9; and `BASE` as the Phase 0 release point. When the tag list shows only `v0.1.0`, the Phase 0 release has not been cut: it is tagged at `BASE` or at an ancestor of it, never at a later commit on `main` (ruling 8). Pushing `main` and the releases are the owner's steps.

---

## After this plan (owner's steps, not tasks)

- Push `main` with `git push origin main` from a checkout of `main`. No task pushes.
- Release order (ruling 8): the Phase 0 release ships first and alone. Phase A is a later release. When this plan was written the only tag was `v0.1.0`: the Phase 0 release was still to be cut, and `main` had moved past the Phase 0 commits with the hardening of the release workflow. From Task 1's commit on, every commit on `main` carries Phase A code. The Phase 0 release is therefore tagged at `BASE` (the parent of Task 1's commit, reported by Task 14 Step 10) or at an ancestor of it, never at a later commit. The simplest way to keep the ruling is to tag it before Task 1 runs.
- The live tests on a real distribution are a separate plan. Until they have run, the `cloudfront` preset is described as provisional, `NAZR_PROXY_HASH_TLS` stays `false` under it for good (ruling 2), and HTTP/3 in front of nazr stays unsupported (ruling 3).
- The Phase A release note says the following.
  - **New.** Proxied mode can be trusted behind an edge that terminates TLS: a shared secret header (`NAZR_PROXY_SECRET_HEADER`, `NAZR_PROXY_SECRET`) and a peer check on `NAZR_TRUSTED_PROXIES`; validated edge inputs (`NAZR_JA3_HEADER`, `NAZR_HEADER_ORDER_HEADER`, `NAZR_HEADER_COUNT_HEADER`, `NAZR_CLIENT_ADDR_HEADER`, `NAZR_EDGE_TLS_HEADER`); `NAZR_PROXY_STRIP_HEADERS`; `NAZR_PROXY_HASH_TLS`; the preset `NAZR_PROXY_PRESET=cloudfront`; the counters `nazr_edge_requests_total` and `nazr_edge_header_order_total`; the guide `docs/deploy-proxied.md`. A request that fails the edge check is served, has its edge headers ignored, is stored with `edge_trusted = false` and never earns a widget token.
  - **Migration.** `00007` adds five nullable columns (`events.edge_trusted`, `events.client_port`, `events.edge_tls`, `widget_reports.edge_trusted`, `widget_reports.client_port`). It is additive. `client_port` is filled in terminate and plain mode. In proxied mode it is the port from the client-address header when the edge supplies a valid one, the socket peer's port on a request that fails the edge check, and NULL otherwise.
  - **Terminate and plain mode.** No thumbmark, response or existing column changes.
  - **Proxied mode, changes for existing deployments.** These are the four of spec section 17, items 2 to 5, and there is no other:
    1. The value of `NAZR_JA4_HEADER` must be a JA4 in the 36-character `a_b_c` form. Any other value is now dropped, so the request has no `tls` component and its thumbmark changes. A valid value is lowercased before use, so a proxy that sends uppercase characters gets a different `tls.ja4` and different thumbmarks.
    2. A deployment that already sets `NAZR_TRUSTED_PROXIES` and whose immediate peer is not in the list (for example a CDN's ranges in the list and a local reverse proxy as the peer) has its edge headers ignored after the upgrade: the client address becomes the peer's, the JA4 header is not read, and widget reports stop at `inconclusive`. Add the immediate peer to the list. `nazr_edge_requests_total{trusted="false"}` shows the condition.
    3. A proxied deployment with neither `NAZR_TRUSTED_PROXIES` nor `NAZR_PROXY_SECRET` logs one new warning at start.
    4. `NAZR_JA4_HEADER=off` now disables the input. Before, it named a header called `off`.
  - **Provisional.** The `cloudfront` preset is provisional until it has been tested on a real distribution. The handling of pseudo-headers in the reported header order and the comparison with the header count may change thumbmarks once, in a later corrective release. The preset's `NAZR_PROXY_HASH_TLS=false` does not change. HTTP/3 in front of nazr is unsupported.
  - The stock client and the fork need no release. No response key is added.

## Self-Review

- **Spec coverage.** 8.2: Tasks 2, 4 and 5 (trust, hygiene, the warning, the counter), Task 8 (the widget rule), Task 1 (`UpgradeWidgetReport`). 8.3: Task 4 (variables, `off`, the preset, precedence), Task 7 (the strip list). 8.4: Task 6. 8.5: Tasks 3 and 7. 8.6: Task 6 (`NAZR_PROXY_HASH_TLS`, both properties, and the JA4 on the widget report and the beacon observation), Task 10 (both properties in a browser), Tasks 12 and 13 (`ja4_match`, `ua_tls_mismatch`). 8.7 and 8.8: Task 13, and `validJA4` accepts `q`. 8.9: Task 13. 8.10: Task 1 (the migration), Tasks 5 and 6 (the port table). 8.11: Tasks 2 to 8, file by file. 15.2: every listed test has a named test in Tasks 1 and 3 to 8. 15.3: Tasks 9, 10 and 11. 16: Tasks 11, 12 and 13 for the Phase A halves; the Phase B halves of the `docs/signals.md`, `README.md` and `CLAUDE.md` rows and the parent-spec row are not Phase A's. 17: Task 14 Step 6 and the release note. 14: the tests of Review Focus lines 1, 2 and 5 (the `/beacon` and `/log` limiter keys among them), and Task 13 items 5 to 7. Section 4.1: Global Constraints and Task 14 Steps 3 and 8. Sections 9 to 12, 18 and 22 are out of scope (ruling 7).
- **Departures from the spec, each because the code requires it, the spec is silent, or a Review Focus line needs a rule.**
  1. An edge input header that arrives in more than one field line fails validation (Task 6), and so does a duplicated order or count header (Task 7). The spec says "exactly one value" only for the secret. First-value-wins would use the line a viewer can supply when an edge appends. The rule stops short of a deployment that sets none of the new variables: its JA4 header keeps today's first-line read (`legacy`, Task 6), because dropping the value there would be a change that spec section 17 does not list and that no ruling accepts. The cost is one flag and one branch in `edge.go`. Whether the rule should hold there too is a question for the owner. A header sent twice has the combined value `a, b` in HTTP's field semantics, which is not a JA4, so the drop can be read as part of the exception ruling 5 already accepts; with that answer the flag goes, the two legacy rows of `TestProxiedJA4Validation` expect an empty JA4, and release note item 1 gains a clause.
  2. `requestOrder` keeps returning the sniffed order, and the handlers read the effective order from the edge result (`er.order`). Section 8.11 says `requestOrder` returns the effective order. The middleware needs the sniffed order as its input, and one name for one thing avoids a second lookup.
  3. `nazr_edge_header_order_total` and the `edge_*` parse-error kinds are counted on `/thumbmark` and `/widget/report`, the routes that build a `header` component, not on every request, so health checks, which fail the edge check by design, inflate neither the `fallback` share nor `edge_order`. No log line is written for a failed edge value, unlike the `tls` and `h2` kinds: a caller can force them, and a header value must not reach a log.
  4. A non-empty `NAZR_TRUSTED_PROXIES` of which no entry parses trusts no peer. The spec does not say, and `parsePrefixes` drops bad entries silently. No start-up validation of the list is added, because it would be a new failure for existing deployments. In its place `serve` logs one warning in proxied mode with the number of entries that did not parse (Task 5), a start-up line the spec does not name. A sniffed order that is nil and one that is empty are both "no capture", as in `EffectiveOrder` today.
  5. `Validate` also refuses a secret header equal to `NAZR_CLIENT_IP_HEADER`. Section 8.2 lists "each configured edge input header"; the client-IP header is edge-supplied (same section) but is not in the table of 8.3.
  6. The preset's "plus the name of each configured edge input header" is computed in `config.Load`, so `--print-config` prints the full list and the server never looks at the preset. An explicit strip list replaces all of it. An unknown `NAZR_PROXY_PRESET` fails validation in every mode, and `off` is read on the edge header settings in every mode, so a typing error surfaces before the mode is switched; the spec scopes both to proxied mode. The strip names `x-amz-cf-id` and `via` stay in the preset whatever the documentation check of Task 4 Step 6 shows, and the result is reported, because they are the spec's values.
  7. The order value's length is measured in bytes of the field value, and a count is 1 to 6 ASCII digits. Section 8.5 says "characters" and "a decimal integer".
  8. An untrusted `/widget/interact` call against a report that was itself stored as untrusted answers `invalid`, because the store refuses the upgrade (section 8.2 requires that condition), where the handler rule alone would answer `interactive_failed`. Both outcomes carry no token, and both are pinned in Task 8. A trace that would have passed and is failed by this rule is stored like any failed trace, with no marker of the reason: the spec names no field for one.
  9. An empty edge header value is "absent" and is not counted. A client address with an IPv6 zone is refused. Secret length is counted in characters, not bytes.
  10. The check count is updated in three files, `CONTRIBUTING.md` included; section 15.3 names two. The smoke pass has eight checks, more than the two assertions section 15.3 names, and the override passes `NAZR_CLIENT_ADDR_HEADER` through, empty unless set, because the pass needs one. The override has no default secret and refuses to start without `NAZR_PROXY_SECRET`, so no stack runs with a secret that is printed in this repository.
  11. Documents edited beyond the rows of section 16, because they would otherwise state the old behaviour: in `docs/protocol.md` the `/beacon`, `/widget/report` and `/widget/interact` paragraphs; in `docs/configuration.md` the invalid-values sentence and the "Related" line; the README Deploy list; one clause of the `CLAUDE.md` connection-capture paragraph; the comment of `NAZR_TRUSTED_PROXIES` in `.env.example`.
  12. The Playwright proof is one new spec file with two tests, and the second API uses both the secret and the peer list. The Go fake-edge test builds its configuration through `config.Load` with the preset.
  13. Outside proxied mode the secret settings are accepted and inert, and only the preset gets an "ignored" line. The help texts of the two counters and the texts of the ignored-preset line and the unparsed-entries line are this plan's wording; the spec fixes only the metric names, the labels and the warning.
- **Where the plan follows the spec and the owner may prefer otherwise.** `edge_order` is counted for every request that takes the fallback while an order header is configured, as section 8.5 says of all three cases: the truncated or empty report, the trusted request without the header, and the request that fails the edge check (rules 4 to 6 of Task 7 Step 3). For the last one the header's value is still not read (section 8.2), and `edge_order` is the only `edge_*` kind such a request moves. The cost: a caller that reaches the origin directly moves the counter at will, so the guide reads it beside `trusted="false"` (Task 13 item 12). Leaving that request out of the count contradicts the text of section 8.5 and no ruling of 2026-12-25 covers it, so it is a question for the owner and not a choice of this plan. With a ruling for it, rule 6 appends nothing, the two untrusted rows of `TestEdgeOrder` expect no kind, the untrusted block and the health-check line of `TestEdgeOrderInResponse` expect `errs+1`, and guide item 12 says that a `fallback` share without `edge_order` comes from requests that failed the check.
- **Proportion.** The plan is about 188 KB. Section 8 of the spec is 39 KB, and the sections this plan implements (the preamble, 3, 4, 8, 13, 14, 15.2, 15.3, 16, 17, 19 and 20) are 74 KB together, so the plan is two and a half times its source. 46 percent of it is code blocks, and five sixths of those are test code: the assertions with the spec's values, which a test step must carry. The rest are artifacts that are fixed text (the migration, the preset table, the override file, the smoke function, the verification script). No implementation step carries a function body; each gives a signature, the file and the rules. That is why the length stands and no block was replaced by a description.
- **Type consistency.** `httpfp.Order{Names, Exact}`, `EffectiveOrder(r, Order)`, `Component(r, Order)` and `SortedNames(r, skip)` are the names in Tasks 3, 5, 7 and 9. `newEdgeConfig(cfg) *edgeConfig`, `(*edgeConfig).evaluate(r, h, sniffed) *edgeResult`, `(*server).edge`, `(*server).edgeFor`, `(*edgeConfig).client` and `(*server).clientIP(r, er)` are defined in Task 5 and used unchanged in Tasks 6 to 9. `edgeResult` grows by task: `proxied`, `checked`, `trusted`, `peer`, `ja4`, `order` (Task 5); `ja3`, `edgeTLS`, `client`, `addrInvalid`, `errs` (Task 6); `source` (Task 7). `countEdge` is defined in `edge.go` in Task 6 and extended there in Task 7. `edgeConfig.legacy` is set and read in Task 6 only. `UnparsedPrefixes` is defined and used in Task 5. `proxiedEndpoint()` is a function that throws, in the Interfaces and the spec of Task 10. The config fields of Task 4 are read under the same names in Tasks 5 to 7 and 9. The store fields of Task 1 are written in Tasks 5 and 6 and read by the fake store in Task 8. The test helpers `proxiedEnv`, `withSecrets`, `withPeers`, `edgeReq`, `metricValue` (Task 5), `withInputs`, `trustedReq`, `edgeJA3`, `edgeTLS` (Task 6) and `withOrder` (Task 7) are used under those names by the later tasks. `BASE` is the parent of Task 1's commit, and Task 14 derives it from that commit's subject.
