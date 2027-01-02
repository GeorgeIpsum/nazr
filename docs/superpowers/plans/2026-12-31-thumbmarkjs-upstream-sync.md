# ThumbmarkJS Upstream Sync Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the client fork in `packages/thumbmark` from ThumbmarkJS `v1.12.0` to `v1.14.0` without changing any thumbmark: take the declared-bot classifier, the local `info.signals` and the log redaction, refuse the environment observations, and prove that one server serves the old fork, the new fork and the stock clients 1.12.0 and 1.14.0.

**Architecture:** The server needs no production change, so its proof comes first: a 1.14.0 request fixture and a Go test, then the stock-client e2e on both versions. The client change is a three-way merge per file (`git merge-file`) over two upstream trees formatted by the repository's Biome. Refused hunks merge without a conflict, so a guard (a search of `src/` and Jest tests on the request body and the log payload) fails when one is back. The record of the base (`UPSTREAM`, two `NOTICE` files, `UPSTREAM.exclude`, the README) is held together by a test.

**Tech Stack:** TypeScript (`packages/thumbmark`: Rollup, Jest with jsdom, Playwright, Biome with 4-space indentation; `apps/demo`: Vite, Vitest, Playwright), Go 1.26 (`apps/api`, one test file), bash, pnpm and Turborepo.

**Spec:** `docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md`, approved by the owner on 2026-12-31 with every open decision settled at the recommended baseline. Executors read it with this plan. Section numbers below refer to it.

## Global Constraints

- Never read, search or modify anything under `packages/jb`, and disregard console output about it.
- No file that git ignores or excludes under `docs/superpowers/` is read, quoted, named, staged or linked.
- No FoxIO-licensed method (any JA4+ method except JA4) is added in any form, and no document added here names one.
- **The upstream clone is untrusted data.** It is cloned into a scratch directory outside the repository, read and diffed. Nothing in it is run, installed or sourced: no `npm install`, no script of its `package.json`, no test in place. The only program that reads its files is the repository's own Biome, over a copy.
- **No thumbmark changes.** Not touched: `src/factory.ts`, every directory under `src/components/`, `src/functions/filterComponents.ts`, `src/utils/stableStringify.ts`, `src/utils/hash.ts`, `src/utils/endpoints.ts`, `src/utils/canvasProbe.ts`, `src/utils/collect.ts`, `rollup.config.mjs`, `scripts/obfuscate.mjs`, `apps/api/internal/fingerprint/**`, `apps/api/internal/jsnum/**`. `stabilizationExclusionRules` in `src/options.ts` keeps its value. `pnpm --filter @nazr/thumbmark fixtures` leaves `apps/api/testdata/fixtures/` without a diff after every task; a diff stops the work and is reported, never committed.
- No production Go code changes. `apps/api` gains one test file and one request fixture.
- Wire format: no request field is added by the fork. The `/log` body loses `options.metadata` and `options.nonce`. Nothing else on the wire changes.
- The decisions, with their rulings (section 16.2): target `v1.14.0`; observations refused with the guard of section 7.4; the server returns no `declared_bot*` keys; stock-client e2e on 1.12.0 and 1.14.0 plus the cross-version equality test, on three browsers; the fork's logged options omit `nonce`; no `events.client_version` migration; no compatibility option; the two CDN scripts pinned with `integrity` values recomputed from the npm tarballs; no scheduled job; package version `0.1.1`.
- Biome's 4-space style stays for `packages/thumbmark`, and `pnpm --filter @nazr/thumbmark upstream:diff` stays readable: an upstream file that is taken is the formatted upstream file with no other edit.
- Go commands take `-tags http2legacy`.
- Postgres for tests: port 5432 on the build machine belongs to another project and is left alone, and no container of another project is stopped. Start a throwaway `postgres:19.0-alpine` on a free high port, pass it as `NAZR_E2E_DATABASE_URL` (Playwright) and `NAZR_TEST_DATABASE_URL` (Go), and remove it afterwards.
- Demo e2e needs a built widget and a current binary: `pnpm build --filter=@nazr/widget`, then `pnpm --filter @nazr/api build`, before `pnpm --filter @nazr/demo test:e2e`.
- Commits: `type(scope): subject`, type one of `feat`, `fix`, `chore`, `docs`, `test`; scope one of `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. No attribution lines. **No task pushes, tags or creates a release.**
- Every TypeScript task ends with `pnpm --filter @nazr/thumbmark lint` (or `pnpm lint:biome` for `apps/demo`) exiting 0.

## Review Focus

Conditions the spec implies and a reviewer should check first. Each has a test in the task named.

1. **A refused hunk that merged cleanly.** The import of the observations module, the two lines that start it in `functions/index.ts`, the line that sets the body key in `api.ts`, the parameter and the payload key in `log.ts`, the type export in `index.ts` and two comment sentences in `options.ts` all arrive outside a conflict marker. Expected: none is in the tree; the search of `src/` prints nothing. (Task 3)
2. **The stock client's ignored field in odd shapes.** `observations` as `null`, a string, a number, an array, an object with wrong types. Expected: `200` and the same thumbmark each time. (Task 1)
3. **The stock-client page and its query string.** `v` missing, `v=1.13.0`, `v=latest`, a value with path segments. Expected: an error on the page and no request to another origin. (Task 2)
4. **Local signals in the three no-`info` cases.** No key; a failed call; a timed-out call; a `403`. Expected: the four keys for the first two, none for the last two. (Task 4)
5. **The obfuscated UMD and 46 regular expressions.** Expected: the UMD's `classifyUserAgent` agrees with the ES module, and two builds are byte-identical. (Task 6)
6. **A string in `info.signals` on the demo page.** Expected: no chip for `declared_bot_name`; a row in the list below. (Task 5)

## File Structure

| File | Responsibility after this plan |
|---|---|
| `apps/api/testdata/requests/stock-client-body-1.14.0.json` (new) | The 1.12.0 body with `version` `1.14.0` and an `observations` object holding all thirteen keys. |
| `apps/api/internal/server/stock_client_versions_test.go` (new) | The server serves both bodies alike and stores no observations. |
| `apps/demo/public/e2e/stock-client.html` | Loads one of two pinned stock versions, chosen by `?v=`, with `integrity`. |
| `apps/demo/e2e/helpers.ts` | `STOCK_VERSIONS`, `loadStock`. |
| `apps/demo/e2e/stock-client.spec.ts`, `hash-agreement-proxied.spec.ts` | One test per stock version; the cross-version equality test; the table restriction test. |
| `packages/thumbmark/src/utils/declaredBot.ts`, `src/functions/signals.ts` and their tests (new) | Upstream's files at `v1.14.0`, formatted, unedited. |
| `packages/thumbmark/src/functions/api.ts`, `functions/index.ts`, `index.ts`, `utils/log.ts`, `options.ts` | The merge of section 7.3. |
| `packages/thumbmark/src/functions/functions.test.ts`, `utils/log.test.ts` | Upstream's new tests plus the fork's cases. |
| `packages/thumbmark/src/functions/apiCache.test.ts`, `signalsType.test.ts` (new) | The order of the cache check that `getServedFromCache` keeps; the named keys of the `signals` type. |
| `packages/thumbmark/scripts/upstream-refusals.test.ts` (new) | The guard of section 7.4. |
| `packages/thumbmark/scripts/upstream-record.test.ts` (new) | `UPSTREAM`, both `NOTICE` files, the README and `UPSTREAM.exclude` agree. |
| `packages/thumbmark/UPSTREAM.exclude` (new) | What the fork adds and refuses, one name and one reason per line. Not packed. |
| `packages/thumbmark/scripts/upstream-lib.sh`, `upstream-range.sh` (new), `upstream-diff.sh` | Section 12.2. |
| `packages/thumbmark/e2e/obfuscated-umd.spec.ts` | Gains the declared-bot and local-signals cases. |
| `packages/thumbmark/jest.config.js`, `package.json`, `pnpm-lock.yaml` | The `transform` form; `jest-environment-jsdom ^30.5.2`; version `0.1.1`; the `upstream:range` script. |
| `apps/demo/src/signals.ts`, `signals.test.ts` (new), `render.ts` | A chip only for a boolean signal. |
| `packages/thumbmark/UPSTREAM`, `NOTICE`, `README.md`; root `NOTICE`, `CLAUDE.md`, `CONTRIBUTING.md`; `docs/protocol.md`, `docs/operations.md`; `docs/superpowers/specs/2026-10-21-nazr-design.md` | Section 13. |

---

### Task 1: The server already serves a stock 1.14.0 body

**Files:**
- Create: `apps/api/testdata/requests/stock-client-body-1.14.0.json`, `apps/api/internal/server/stock_client_versions_test.go`

**Interfaces:**
- Consumes: `stockBody`, `newEnv`, `thumbmarkReq`, `fullHolder`, `decodeResp`, `marshal` from `helpers_test.go`.
- Produces: `stockBody114(t) map[string]any`.

- [ ] **Step 1: Write the fixture.** Copy `stock-client-body.json`, set `"version": "1.14.0"`, and add a top-level `observations` object with `v: 1` and the twelve keys of section 6.1 (`webglVendorUnmasked`, `webglRendererUnmasked`, `mediaDecode`, `webdriver`, `automationGlobals`, `engineApiMarkers`, `navigatorAccessorOverrides`, `getterNativeSourceTamper`, `hardwareConcurrency`, `overriddenPrototypeMethods`, `adBaitBlocked`, `canvasReadbackDiffBytes`). Change nothing else, so `clientHash` stays valid.

- [ ] **Step 2: Write the tests.**
  - `TestStockBody114Fixture`: the two fixtures differ only in `version` and `observations`; every key of section 6.1 is present and no other.
  - `TestStockClient114Body`: with `StoreComponents` on, both bodies get `200` over the same holder; equal `thumbmark` and `visitorId`; neither response contains `observations`; the stored event's `components`, `metadata`, `signals` and `classification` contain neither `observations` nor `adBaitBlocked`; the stored `components` of the two events are byte-equal.
  - `TestStockClient114MalformedObservations` (Review Focus 2): `observations` set to `nil`, `"x"`, `7`, `["a"]` and `{"v":"one","webdriver":{}}` each get `200` and one thumbmark.

- [ ] **Step 3: Run.** From `apps/api`: `go test -tags http2legacy ./internal/server -run 'TestStock' -count=1 && gofmt -l internal/server && go vet -tags http2legacy ./internal/server`
  Expected: PASS with no production change, `gofmt` prints nothing. This is the proof that the server needs none.

- [ ] **Step 4: Commit.** `git add apps/api/testdata/requests/stock-client-body-1.14.0.json apps/api/internal/server/stock_client_versions_test.go && git commit -m "test(api): a stock ThumbmarkJS 1.14.0 body is served like a 1.12.0 body"`

---

### Task 2: The stock-client e2e covers 1.12.0 and 1.14.0

**Files:**
- Modify: `apps/demo/public/e2e/stock-client.html`, `apps/demo/e2e/helpers.ts`, `apps/demo/e2e/stock-client.spec.ts`, `apps/demo/e2e/hash-agreement-proxied.spec.ts`

**Interfaces:**
- Produces: `STOCK_VERSIONS = ["1.12.0", "1.14.0"]`, `loadStock(page, version, endpoint): Promise<StockRun>` with `status`, `body` (the posted JSON), `result`, `error`.

- [ ] **Step 1: Recompute the integrity values.** In a scratch directory, for each version: download `https://registry.npmjs.org/@thumbmarkjs/thumbmarkjs/-/thumbmarkjs-<v>.tgz`, check its SHA-512 against `npm view @thumbmarkjs/thumbmarkjs@<v> dist.integrity`, extract it, and compute `openssl dgst -sha384 -binary package/dist/thumbmark.umd.js | openssl base64 -A`. Download the jsDelivr file and `cmp` it with the tarball's. Expected: both files equal, and the values of section 18.1.

- [ ] **Step 2: Rewrite the page.** A table of the two versions with `src` and `integrity`. `v` is read from the query string; a value that is not an own key of the table sets `__stockError` and `__stockDone` and adds no script. Otherwise the script is added with `document.createElement("script")`, `integrity`, `crossOrigin = "anonymous"`, `onload` starting the client and `onerror` setting `__stockError`. `logging: false` for both versions.

- [ ] **Step 3: Write the specs.**
  - `stock-client.spec.ts`, once per version: status `200`; a 32-hex `thumbmark`, a `visitorId`, `info.classification`; the posted `version` is the version; for 1.12.0 no `observations` in the body, for 1.14.0 `observations.v === 1`; a request went to that version's jsDelivr path; none to `thumbmarkjs.com`.
  - The cross-version test: 1.12.0 then 1.14.0 in one browser context; each load waits for its own `POST /thumbmark` and `200`; equal `thumbmark`, `clientHash` and `visitorId`.
  - The table test (Review Focus 3): `v` of `1.13.0`, `latest`, a value with path segments and the empty string each give the error, and no request leaves `http://localhost:4173/`.
  - `hash-agreement-proxied.spec.ts`: the second test runs once per version through `loadStock`.

- [ ] **Step 4: Run.** `pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api build && NAZR_E2E_DATABASE_URL=<throwaway Postgres> pnpm --filter @nazr/demo test:e2e stock-client hash-agreement-proxied && pnpm lint:biome`
  Expected: 21 tests pass, 7 on each of `chromium`, `firefox` and `webkit`, before any client change.

- [ ] **Step 5: Commit.** `git commit -m "test(demo): stock-client e2e on ThumbmarkJS 1.12.0 and 1.14.0 with pinned integrity"`

---

### Task 3: Merge the upstream range and guard the refusals

**Files:**
- Create: `packages/thumbmark/src/utils/declaredBot.ts`, `src/utils/declaredBot.test.ts`, `src/functions/signals.ts`, `src/functions/signals.test.ts`, `packages/thumbmark/scripts/upstream-refusals.test.ts`, `packages/thumbmark/UPSTREAM.exclude`
- Modify: `packages/thumbmark/src/functions/api.ts`, `src/functions/index.ts`, `src/index.ts`, `src/utils/log.ts`, `src/options.ts`, `src/functions/functions.test.ts`, `src/utils/log.test.ts`

**Interfaces:**
- Consumes: nothing from Tasks 1 and 2.
- Produces: exports `classifyUserAgent`, `declaredBotSignals`, `DeclaredBot`, `DeclaredBotKind`, `DeclaredBotSignals` from the package entry; `getServedFromCache` and `isApiServedFromCache` in `api.ts` (not exported from the entry); `getApiPromise(options, components, canvasProbe?)` unchanged; `logThumbmarkData(thisHash, thumbmarkData, options, errors?)` unchanged.

- [ ] **Step 1: Get upstream and classify.** Clone `https://github.com/thumbmarkjs/thumbmarkjs.git` into a scratch directory. Read `git log --no-merges --name-only v1.12.0..v1.14.0` and `git diff v1.12.0 v1.14.0`; run `git show --cc` on each merge. Expected: the 19 rows of section 6, 13 merges with an empty combined diff, no change under `src/components/` or to the files the Global Constraints list.

- [ ] **Step 2: Build the two trees.** For each tag, `git archive <tag> src` into `<scratch>/trees/<tag>/packages/thumbmark/`, copy the repository's `biome.json` to `<scratch>/trees/<tag>/`, and run the repository's `node_modules/.bin/biome check --write packages/thumbmark/src` from there. Then `diff -rq <scratch>/trees/v1.12.0/packages/thumbmark/src packages/thumbmark/src`.
  Expected: the only differing non-test files are the seven the package `NOTICE` lists as changed; `experimental.ts` is only upstream; the five component directories, `canvasProbe.ts` and `endpoints.ts` are only in the fork. Anything else stops the merge.

- [ ] **Step 3: Write the guard first.** `scripts/upstream-refusals.test.ts`, in `scripts/` so that no file under `src/` names the refused key: no file under `src/` matches `/observations/i`; `src/utils/observations.ts` and `src/utils/experimental.ts` do not exist; `UPSTREAM.exclude` names both and their tests; the package entry does not export `isApiServedFromCache`; the body `getApiPromise` posts has exactly the keys `canvas_probe`, `clientHash`, `components`, `nonce`, `options`, `path`, `version` for a call with a nonce and a probe; the payload `logThumbmarkData` posts has no `observations`; a `getThumbmark` run with a key, `logging: true` and `Math.random` mocked to `0` posts to `/thumbmark` and `/log` and neither body names an observation key. Write `UPSTREAM.exclude` with the seven names `upstream-diff.sh` hard-codes plus `observations.ts`, `observations.test.ts`, `experimental.ts`, `experimental.test.ts`, each with its reason.

- [ ] **Step 4: Merge.** For `functions/api.ts`, `functions/index.ts`, `index.ts`, `utils/log.ts`, `options.ts` and `utils/log.test.ts`: `git merge-file -L fork -L v1.12.0 -L v1.14.0 <fork file> <old tree file> <new tree file>`. Expected conflicts: 3, 1, 1, 3, 0, 0. Copy the formatted `functions/functions.test.ts` (the fork had not changed it) and the four new files.

- [ ] **Step 5: Resolve by the dispositions of section 7.2.**
  - `api.ts`: keep both imports except the observations one. The `signals` type is upstream's block plus `ua_tls_mismatch?: boolean`; the fork's boolean index signature goes. Keep `canvasProbe?: string` as the third parameter. Remove the comment paragraph and the line that set `requestBody.observations`.
  - `functions/index.ts`: remove the `collectObservations` import, the `isApiServedFromCache` import and the block that defines `callsApi`, `needsObservations` and `observations`. Keep the fork's canvas-probe block and its `getApiPromise` call. Remove the fifth argument of `logThumbmarkData`. Keep `buildLocalSignals` in the default `info`.
  - `index.ts`: keep `hash`, take the five declared-bot exports, remove `ObservationsInterface`.
  - `log.ts`: keep the fork's imports, signature, endpoint and `experimental: null`. The destructuring leaves out `api_key`, `metadata`, `canvas_probe` and `nonce`.
  - `options.ts`: take the comment on `exclude`; in the comments on `include` and `stabilize` keep the first sentence and remove the one about observations.
  - `log.test.ts`: remove the `arrangeFetch(VALID_ARTIFACT)` line of upstream's redaction test (helpers of the removed experimental tests) and point it at `<api_endpoint>/log`.

- [ ] **Step 6: Run the guard and the suite.** `grep -rni observations packages/thumbmark/src; pnpm --filter @nazr/thumbmark lint && pnpm --filter @nazr/thumbmark typecheck && pnpm --filter @nazr/thumbmark exec jest`
  Expected: `grep` prints nothing; lint exits 0 with no unused import; Jest passes. To see the guard fail, add `observations: { v: 1 }` to the log payload, run `pnpm --filter @nazr/thumbmark exec jest scripts/upstream-refusals.test.ts` (three tests fail), and remove it again.

- [ ] **Step 7: Fixtures.** `pnpm --filter @nazr/thumbmark fixtures && git diff --exit-code apps/api/testdata/fixtures`
  Expected: exit 0. A diff means the merge touched filtering or stringify: fix the merge, never commit the fixtures.

- [ ] **Step 8: Commit.** `git commit -m "feat(thumbmark): sync with ThumbmarkJS v1.14.0, refusing environment observations"`

---

### Task 4: The fork's own tests for what was taken

**Files:**
- Modify: `packages/thumbmark/src/functions/functions.test.ts`, `packages/thumbmark/src/utils/log.test.ts`

- [ ] **Step 1: Local signals (Review Focus 4).** After upstream's four wiring tests add: a `500` from the API gives `info` equal to `{ uniqueness: { score: "api only" }, signals: { declared_bot: true, … } }` for a declared-bot user agent; a fetch that never settles with `timeout: 20` gives `info` equal to `{ timed_out: true }`; a `403` gives `info` equal to `{}`.

- [ ] **Step 2: Log redaction.** Add: a `metadata` function's result is not in the body; `nonce` is not in the logged options or anywhere in the body, and the caller's options object keeps it; the payload's top-level keys are exactly `components`, `experimental`, `options`, `path`, `thumbmark`, `version`.

- [ ] **Step 2a: The cache check and the `signals` type (added by the review).** `src/functions/apiCache.test.ts`, each case in `jest.isolateModulesAsync` so the module's state is new: the second call is served from the in-memory result with one request; a valid `localStorage` entry is served with none and an expired one is not; the in-memory result wins over a `localStorage` entry; a second call shares a request in flight; with `cache_api_call: false` every call makes a request. `src/functions/signalsType.test.ts`: typed reads of `ua_tls_mismatch`, `timezone_country_mismatch` and the four `declared_bot*` keys, and a `@ts-expect-error` on assigning an unnamed key to a `boolean`. Upstream's tests of the cache refactor are in a refused file, and without these no test failed when `getApiPromise` stopped calling `getServedFromCache` or when `ua_tls_mismatch` left the type.

- [ ] **Step 3: Run.** `pnpm --filter @nazr/thumbmark exec jest src/functions/functions.test.ts src/utils/log.test.ts src/functions/apiCache.test.ts src/functions/signalsType.test.ts && pnpm --filter @nazr/thumbmark lint`
  Expected: PASS.

- [ ] **Step 4: Commit.** `git commit -m "test(thumbmark): local signals after a failed, timed-out and refused API call; nonce and metadata stay out of the log"`

---

### Task 5: The demo draws a chip only for a boolean signal

**Files:**
- Create: `apps/demo/src/signals.ts`, `apps/demo/src/signals.test.ts`
- Modify: `apps/demo/src/render.ts`

**Interfaces:**
- Produces: `splitSignals(signals): { flags: [string, boolean][]; values: [string, string][] }`.

- [ ] **Step 1: Write the failing test (Review Focus 6).** `signals.test.ts`: an all-boolean map gives flags in order and no values; the four local keys give one flag and three values; `null` and `undefined` are left out; a number and an array are shown as JSON; a missing map gives two empty lists.

- [ ] **Step 2: Run it and see it fail.** `pnpm --filter @nazr/demo exec vitest run src/signals.test.ts`. Expected: the import does not resolve.

- [ ] **Step 3: Implement** `splitSignals`, and in `render.ts` draw a chip per flag and start the key and value list with the values.

- [ ] **Step 4: Run.** `pnpm --filter @nazr/demo test && pnpm --filter @nazr/demo typecheck && pnpm lint:biome`. Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "fix(demo): draw a signal chip only for a boolean value"`

---

### Task 6: The build, the obfuscated UMD and the Jest configuration

**Files:**
- Modify: `packages/thumbmark/e2e/obfuscated-umd.spec.ts`, `packages/thumbmark/jest.config.js`, `packages/thumbmark/package.json`, `pnpm-lock.yaml`

- [ ] **Step 1: The UMD case (Review Focus 5).** In `obfuscated-umd.spec.ts`: a list of user agents with the expected result, one per kind of rule (`crawler`, `fetcher`, `agent`, `automation`), one for rule order, three for patterns with an alternation or an escape, one for a token preceded by a letter, one per branch of the generic pattern, and four that declare nothing. The ES module's results equal the expected ones, and the UMD's `classifyUserAgent` and `declaredBotSignals` equal the ES module's. A second case: without an API the UMD result has `info.uniqueness.score` `"api only"`, exactly the four signal keys, and no request leaves the test page's origin.

- [ ] **Step 2: Build twice.** `pnpm --filter @nazr/thumbmark build && shasum -a 256 packages/thumbmark/dist/thumbmark.umd.js`, twice. Expected: the same digest; the obfuscator's fixed seed still gives a deterministic file.

- [ ] **Step 3: Client e2e.** `pnpm --filter @nazr/thumbmark test:e2e`. Expected: PASS on `chromium`, `firefox` and `webkit` (one Firefox test of `clientrects-stability` is skipped, as before).

- [ ] **Step 4: The `transform` form.** In `jest.config.js` replace each project's `globals: { "ts-jest": { tsconfig } }` with `transform: { "^.+\\.tsx?$": ["ts-jest", { tsconfig: "tsconfig.test.json" }] }`. Run `pnpm --filter @nazr/thumbmark exec jest`. Expected: PASS, and the ts-jest deprecation warning is gone.

- [ ] **Step 5: Commit.** `git commit -m "test(thumbmark): the obfuscated UMD classifies declared bots like the ES module; ts-jest transform form"`

- [ ] **Step 6: `jest-environment-jsdom ^30.5.2`, in its own commit.** Change the version in `package.json`, run `pnpm install`, and read `git diff pnpm-lock.yaml`: it must swap the Jest 29 environment and its dependencies for the Jest 30 one and touch no other package. Run `pnpm --filter @nazr/thumbmark exec jest`. Expected: PASS with no test edited. If a DOM test fails, put `^29.7.0` back, run `pnpm install` again and skip this step.
  `git commit -m "chore(thumbmark): jest-environment-jsdom 30"`

---

### Task 7: The scripts and the record

**Files:**
- Create: `packages/thumbmark/scripts/upstream-lib.sh`, `packages/thumbmark/scripts/upstream-range.sh` (mode 755), `packages/thumbmark/scripts/upstream-record.test.ts`
- Modify: `packages/thumbmark/scripts/upstream-diff.sh`, `packages/thumbmark/package.json`, `packages/thumbmark/UPSTREAM`, `packages/thumbmark/NOTICE`, `packages/thumbmark/README.md`, `NOTICE`, `CLAUDE.md`, `CONTRIBUTING.md`, `docs/protocol.md`, `docs/operations.md`, `docs/superpowers/specs/2026-10-21-nazr-design.md`, `docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md`

- [ ] **Step 1: Write the record test first.** `scripts/upstream-record.test.ts`: `UPSTREAM` matches `^v\d+\.\d+\.\d+\n$`; the package `NOTICE` and README name that tag; section 2.1 of the repository `NOTICE` names it and no other tag; every file in the two lists of the package `NOTICE` exists and none is listed twice; the files in `src/` that `UPSTREAM.exclude` names are in the "added by nazr" list; `NOTICE` says `experimental.ts` was removed and `observations.ts` is not included; every name in `UPSTREAM.exclude` has a reason; `upstream_excludes` and `upstream_tag` of `upstream-lib.sh` print what the test parses; `package.json` does not pack `UPSTREAM.exclude` or `scripts` and has both script entries.
  Run `pnpm --filter @nazr/thumbmark exec jest scripts/upstream-record.test.ts`. Expected: FAIL on the tag and on the script entries.

- [ ] **Step 2: The scripts (section 12.2).** `upstream-lib.sh`: `PKG`, `REPO`, `UPSTREAM_URL`, `upstream_excludes`, `upstream_tag`, `format_tree <src> <out>`. `upstream-diff.sh` sources it and builds its `--exclude` list from `UPSTREAM.exclude`; exit code 0 on a non-empty diff, as before. `upstream-range.sh [<old>] <new>`: clone without `--depth` and without a checkout into a new temporary directory; print the commits that are not merges with their files, the merges whose `git show --cc` is not empty, and the diff; build `old` and `new` with `git archive` and `format_tree`; when `<old>` is the tag in `UPSTREAM`, compare every upstream file that is not a test, not listed as changed in `NOTICE` and not named in `UPSTREAM.exclude` with the fork's, and exit 1 on a difference; print the directory, which is kept for the merge and removed only when the clone fails or a tag does not exist. Add `"upstream:range": "bash scripts/upstream-range.sh"` to `package.json`.

- [ ] **Step 3: The record.** `UPSTREAM` becomes `v1.14.0`. Package `NOTICE`: the tag; a paragraph that `src/utils/observations.ts` is not included. Repository `NOTICE`, section 2.1: the tag, three places. Compare upstream's `LICENSE` at `v1.14.0` with `LICENSE.upstream`: equal, so the file stays. `package.json` version `0.1.1`.

- [ ] **Step 4: The documents (section 13).** Package README: the base version; `info` without an API; a "Declared bots" section; the new entries of "Differences from upstream"; "Syncing with upstream" with both scripts, `UPSTREAM.exclude`, the guard and the version rule. `docs/protocol.md`: the tested stock versions; the `observations` paragraph; what the stock log sends. `docs/operations.md`: "Releases that change the thumbmark" under Upgrade, with the `v0.2.0` row and the line that this sync changes none. `CONTRIBUTING.md`: `upstream:range` and the link to section 12. `CLAUDE.md`: the tag. `2026-10-21-nazr-design.md`: a dated note under the title. The sync spec: the status line, the decisions of section 16 moved to made, and the build record of section 19.

- [ ] **Step 5: Run the scripts against upstream.** `pnpm --filter @nazr/thumbmark upstream:diff | grep -c '^diff '` and `pnpm --filter @nazr/thumbmark upstream:range v1.14.0`
  Expected: 18 differing files; the range run prints `ok` for the check, which shows that `declaredBot.ts`, `signals.ts` and every unchanged file equal the formatted `v1.14.0` tree. Remove the temporary directory the range run printed.

- [ ] **Step 6: Run.** `pnpm --filter @nazr/thumbmark exec jest && pnpm --filter @nazr/thumbmark lint && pnpm --filter @nazr/thumbmark typecheck && pnpm lint:biome`. Expected: PASS.

- [ ] **Step 7: Pack.** `pnpm --filter @nazr/thumbmark build && (cd packages/thumbmark && pnpm pack --dry-run)`
  Expected: the prepack check passes; the list has `src/utils/declaredBot.ts`, `src/functions/signals.ts`, `LICENSE`, `LICENSE.upstream`, `NOTICE` and `UPSTREAM`, and no `observations.ts`, no `*.test.ts`, no `UPSTREAM.exclude` and no `scripts/`.

- [ ] **Step 8: Commit.** `git commit -m "chore(thumbmark): record the v1.14.0 base, UPSTREAM.exclude and upstream:range"` for the package, then `git commit -m "docs(docs): the upstream sync in the protocol, operations and contributing guides; sync spec approved"` for the documents and the plan.

---

### Task 8: The whole proof

**Files:** none.

- [ ] **Step 1: Fixtures and Go.** `pnpm --filter @nazr/thumbmark fixtures && git diff --exit-code apps/api/testdata/fixtures`, then from `apps/api`: `go test -tags http2legacy ./internal/fingerprint/... ./internal/jsnum/... ./internal/server -run 'TestStock|TestStableStringify|.' -count=1`
  Expected: no diff; PASS.

- [ ] **Step 2: Demo e2e on three browsers.** `pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api build && NAZR_E2E_DATABASE_URL=<throwaway Postgres> pnpm --filter @nazr/demo test:e2e`
  Expected: every spec passes on `chromium`, `firefox` and `webkit`: `hash-agreement` (the server thumbmark equals the in-page hash with the synced fork), `hash-agreement-proxied` with both stock versions, `stock-client` with both versions and the cross-version test, and the widget and device-proof specs unchanged. The frame bundle has a new content hash, because the fork's code inside it changed.

- [ ] **Step 3: Root checks.** `pnpm lint && pnpm typecheck && pnpm test && pnpm build`. Expected: exit 0.

- [ ] **Step 4: Remove the throwaway Postgres and the scratch clone.**

## Release note

For the release that carries this plan:

- `@nazr/thumbmark` 0.1.1 is based on ThumbmarkJS v1.14.0. No thumbmark changes, for the fork or for a stock client; client and server can be upgraded in either order.
- New exports: `classifyUserAgent`, `declaredBotSignals` and their types. Without an API response, `info.signals` holds four `declared_bot*` keys. Code that tested `info.signals === undefined` to detect "no API" changes behaviour; `info.uniqueness.score === "api only"` still marks that case.
- `info.signals` is typed as an open object. TypeScript code that read a key the type does not name got `boolean | undefined` and now gets `unknown`: a comparison with `=== true` still compiles, an assignment to a `boolean` needs a check.
- The sampled log no longer carries `options.metadata` or `options.nonce`.
- Upstream's environment observations are not collected or sent by the fork. A stock client from 1.13.0 sends them; nazr ignores and does not store them.
- The widget's frame bundle has a new name, as in every release that changes it.
