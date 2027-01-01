# Upstream sync: porting ThumbmarkJS changes after v1.12.0 into the fork

Date: 2026-12-31
Status: approved by the owner on 2026-12-31, every open decision settled at the recommended baseline. Section 16.1 lists the author's calls, which the owner accepted. Section 16.2 lists the decisions the owner made, each with its ruling. Built by the plan [2026-12-31-thumbmarkjs-upstream-sync.md](../plans/2026-12-31-thumbmarkjs-upstream-sync.md); section 19 says where the build differs from the text as first written and what it settled.
Parent spec: [2026-10-21-nazr-design.md](2026-10-21-nazr-design.md) (section 12, the client fork)

Every statement about upstream ThumbmarkJS, npm or jsDelivr in this document carries one of three statuses. **Verified** means a primary source was read or a test was run on 2026-12-31, and section 18.1 names it. **Inferred** means the statement follows from verified facts or from nazr's code and nothing was run to show it. **Unverified** means it was not checked, and section 18.3 names the test that settles it. Statements about nazr's own code were read in the working tree on 2026-12-31: commit `7011808` plus the uncommitted work that was in the tree that day. Each carries a file path.

## 1. Purpose

`packages/thumbmark` is a fork of ThumbmarkJS at the tag `v1.12.0` (`packages/thumbmark/UPSTREAM`). Upstream has released three versions since. This document classifies every upstream change between `v1.12.0` and the latest release, says how each collides with the fork's own changes, and designs the sync: what is taken, what is refused, in which order, and how the three cross-language invariants are kept. It also defines the procedure for a future sync whose changes do alter the thumbmark, because this one does not.

## 2. What the research found

1. The latest upstream release on 2026-12-31 is **v1.14.0**, published to npm on 2026-12-21. The tags after `v1.12.0` are `v1.13.0`, `v1.13.1` and `v1.14.0`. (Verified.)
2. **No upstream change between `v1.12.0` and `v1.14.0` alters the thumbmark hash.** The diff touches no file under `src/components/`, and does not touch `src/factory.ts`, `src/functions/filterComponents.ts`, `src/utils/stableStringify.ts`, `src/utils/hash.ts`, `src/utils/collect.ts`, `src/utils/cache.ts` or `src/thumbmark.ts`. The diff of `src/options.ts` is three doc comments; `stabilizationExclusionRules` is unchanged. (Verified with `git diff v1.12.0 v1.14.0`.)
3. The upstream changes are two features that sit beside the fingerprint and one privacy fix:
   - **Environment observations** (v1.13.0): the client sends a new top-level request field, `observations`, to `/thumbmark` and to the sampled log.
   - **Declared bots** (v1.14.0): a user-agent classifier, exported, and four `declared_bot*` keys in `info.signals` when the result has no API `info`.
   - **Log redaction** (v1.13.0): the sampled log no longer carries `api_key` or `metadata`.
4. The audit's premise that the sync brings a hash break does not hold for this range. Section 10 still defines the hash-break procedure, because a later sync will need it.
5. The files the stock-client test loads are the npm files: `dist/thumbmark.umd.js` from jsDelivr is byte-identical to the file in the npm tarball, for 1.12.0 and for 1.14.0. All 40 files under `src/` in the 1.14.0 tarball are byte-identical to the tag `v1.14.0`. The tarball records a `gitHead` (`0db8f32…`) that is not in the public repository, so whether its `dist/` was built from exactly the tag is not shown (section 18.3). (Verified.)

## 3. Goals, non-goals, anti-goals

Goals:

1. The fork is based on a named upstream tag, recorded in `UPSTREAM`, with every upstream change since the last tag either taken or refused in writing.
2. The thumbmark of a given browser is the same before and after this sync, for the fork and for the stock client.
3. The nazr server accepts the fork at its old revision, the fork at its new revision, the stock client 1.12.0 and the stock client 1.14.0 at the same time, with no setting.
4. The three lockstep invariants hold after the sync and CI proves it: stabilization rules, stable stringify and hashing, fixtures.
5. A future sync follows a written procedure, including what to do when a change alters the hash.

Non-goals:

- No change to any component, stabilization rule, the stringify or the hash.
- No new server signal and no change to classification or the danger score in the baseline (section 8 describes an optional one).
- No migration in the baseline.
- Turning on npm publishing. The `npm` job of `.github/workflows/release.yml` publishes `@nazr/thumbmark` only when the repository variable `NPM_PUBLISH` is `true`, and the package is not on the registry today (section 18.1).
- Changing the obfuscator settings of the UMD build.

Anti-goals, which would make this a failure even if it works:

- A thumbmark that changes for existing visitors with no announcement.
- A stabilization rule present on one side of the language boundary only.
- A stock client that needs a setting other than `api_endpoint`.
- The fork starting to collect data that the nazr server has no use for.

## 4. Constraints

1. **Stabilization rules.** `stabilizationExclusionRules` in `packages/thumbmark/src/options.ts` is mirrored by `apps/api/internal/fingerprint/rules.go`. A rule changed on one side is changed on the other in the same commit.
2. **Stable stringify and hashing.** `apps/api/internal/fingerprint` (`stringify.go`, `murmur.go`, `surrogate.go`) and `apps/api/internal/jsnum` port the client's `stableStringify`, hash and number formatting.
3. **Fixtures.** `pnpm --filter @nazr/thumbmark fixtures` (`scripts/gen-fixtures.ts`, which calls `buildFixtures` in `scripts/fixtures.ts`) writes `apps/api/testdata/fixtures/{stringify,numbers,filter}.json` from the client code. The CI job `fixtures` in `.github/workflows/ci.yml` regenerates them and fails on a diff.
4. **Wire format.** Component keys and option names are wire format. The stock client works against nazr by setting only `api_endpoint` (`apps/demo/e2e/stock-client.spec.ts`).
5. **The UMD build is obfuscated** with a fixed seed, `renameGlobals: false` and `renameProperties: false` (`packages/thumbmark/scripts/obfuscate.mjs`).
6. **Biome formats the fork's sources.** Upstream code was rewritten by `biome check --write` on import, so an upstream patch does not apply to a fork file as text (`packages/thumbmark/scripts/upstream-diff.sh`, header comment).
7. **The widget frame is built from the fork** and is embedded in the server binary (section 5.5). A change to component output would change the frame's device hash (`widget_reports.device_hash`, the token's `fp`) when the server is upgraded, not when a site ships a client. This sync makes no such change.
8. This document names no FoxIO-licensed method. The upstream range adds none: `src/utils/collect.ts`, which carries JA4, is unchanged.

## 5. How it works today

### 5.1 The fork

- `packages/thumbmark/UPSTREAM` holds one line, `v1.12.0`. `packages/thumbmark/LICENSE.upstream` is the upstream MIT text. `packages/thumbmark/NOTICE` names the tag and lists the files nazr added or changed. The repository's root `NOTICE` names the tag three times in its section 2.1.
- `packages/thumbmark/package.json` has version `0.1.0`, and had it at the repository tags `v0.1.0` to `v0.3.0`. `getVersion()` returns it (`src/utils/version.ts`) and the client sends it as the request's `version` field (`src/functions/api.ts`, line 206).
- `files` in `package.json` packs `dist` and all of `src` except `*.test.ts`. A new file under `src/` is packed without a change to the list. (Read on 2026-12-31; another change in the same tree is rewriting the list.)
- The stock-client test loads `https://cdn.jsdelivr.net/npm/@thumbmarkjs/thumbmarkjs@1.12.0/dist/thumbmark.umd.js` (`apps/demo/public/e2e/stock-client.html`, line 9). Two specs open that page: `apps/demo/e2e/stock-client.spec.ts` and the second test of `apps/demo/e2e/hash-agreement-proxied.spec.ts`. The script tag has no `integrity` attribute. The page sets `logging: false`.
- The demo e2e suite runs on `chromium`, `firefox` and `webkit` (`apps/demo/e2e/playwright.config.ts`, `projects`), and the CI job `e2e` installs and runs all three.

### 5.2 The `upstream:diff` script

`pnpm --filter @nazr/thumbmark upstream:diff [tag]` runs `packages/thumbmark/scripts/upstream-diff.sh`. The script:

1. Reads the tag from its argument or from `UPSTREAM`.
2. Clones `https://github.com/thumbmarkjs/thumbmarkjs.git` at that tag with `--depth 1` into a temporary directory.
3. Copies the clone's `src/` to `<tmp>/norm/packages/thumbmark/src`, copies the repository's `biome.json` beside it, and runs the repository's Biome over the copy. Biome's output and exit code are discarded. It runs nothing from the clone.
4. Prints `diff -ruN` of the normalized upstream `src/` against the fork's `src/`, excluding by name `webgpu`, `clienthints`, `clientrects`, `mediaqueries`, `privacy`, `endpoints.ts` and `endpoints.test.ts`. It always exits 0.

What it does not do: it does not show what changed in upstream between two tags; it compares only `src/` (not `package.json`, `jest.config.js`, `rollup.config.mjs`, `e2e/`, `README.md` or `LICENSE`); and the exclusions are fixed in the script.

Run on 2026-12-31 it reported 17 differing files against `v1.12.0` and 25 against `v1.14.0`. The normalization still reproduces the fork: `src/utils/hash.ts`, `src/utils/stableStringify.ts` and the thirteen upstream component directories of the formatted upstream tree equal the fork's files byte for byte (section 18.1).

### 5.3 The fork's own changes against `v1.12.0`

From the script's output against `v1.12.0`, tests left out:

| File | The fork's change |
|---|---|
| `src/factory.ts` | Registers five components: `webgpu`, `clienthints`, `clientrects`, `mediaqueries`, `privacy`. Removes a comment about experimental signals. |
| `src/options.ts` | Adds the options `canvas_probe` and `nonce`. `defaultOptions.logging` is `false`. Adds two rules to `private`: `clientrects` for Firefox and Brave, `clienthints` for Brave. |
| `src/functions/api.ts` | Resolves the endpoint with `resolveApiEndpoint`. Adds `classification.private_relay`, `uniqueness.visitors_sharing`, `uniqueness.visitors_total`, and types `signals` as `{ [name: string]: boolean \| undefined; timezone_country_mismatch?; ua_tls_mismatch? }`. `getApiPromise` takes a third parameter `canvasProbe?: string`. `canvas_probe` and `nonce` are removed from the echoed options and sent as top-level fields. |
| `src/functions/index.ts` | Computes the canvas probe after the components resolve and passes it to `getApiPromise`. |
| `src/index.ts` | Also exports `hash`. |
| `src/utils/log.ts` | Posts to `resolveLogEndpoint(options)`. Sends `experimental: null`. Removes `api_key` and `canvas_probe` from the logged options. It still sends `metadata` and `nonce`. |
| `src/utils/collect.ts` | Resolves the endpoint with `resolveCollectEndpoint`. |
| `src/utils/experimental.ts` and its test | Deleted. The fork fetches no experimental payload. |
| `src/utils/canvasProbe.ts`, `src/utils/endpoints.ts`, five component directories | Added by nazr. |

`simple_request` is not a fork change: the option and its `text/plain` request are upstream's at `v1.12.0`, and the range does not touch them. The fork also replaced ESLint with Biome, obfuscates the UMD build, and has its own `package.json` (`packages/thumbmark/README.md`, "Differences from upstream").

### 5.4 What the server does with a request

- `handleThumbmark` decodes the body with `fingerprint.Decode` into a generic map, and `parseThumbmarkBody` reads only the keys `components`, `options`, `clientHash`, `version`, `path`, `visitorId`, `canvas_probe`, `nonce` and `metadata` (`apps/api/internal/server/thumbmark.go`, lines 151 to 182). Any other top-level key is ignored. A body that is not one JSON object, or a `components` that is not an object, gets `400`; a wrong `Content-Type` also gets `400`, and a body over `NAZR_BODY_LIMIT` (default 262144 bytes, `apps/api/internal/config/config.go`, line 54) gets `413`.
- The server does not filter or re-derive the client's components. It filters its own components with the request's `include`, `exclude` and `stabilize` and hashes the merge: `fingerprint.Merge(body.components, filterServer(sc, body.components, opts))` (same file, lines 307 to 309). `POST /widget/report` does the same with fixed options (`apps/api/internal/server/widget.go`, lines 258 to 262 and 395 to 398). These are the only two places that compute a hash. So in production the Go rule table acts only on the server's keys (`tls`, `h2`, `header`, `ip`); the client applies the same table to its own keys before it sends them (`resolveClientComponents` in `src/functions/index.ts`). The Go table still carries the client's rules, and `filter.json` tests them.
- `body.version` is parsed and then not read: it is not stored on the event and not used in any decision. The response's `version` is the server's own.
- `info.signals` is `map[string]bool` (`thumbmark.go`, line 94; `apps/api/internal/classify/classify.go`, line 30). Every value is a boolean. `events.signals` is written and never read back.
- A visitor is resolved in this order: a `visitorId` in the body that exists under the key, else a visitor that showed this thumbmark within `NAZR_VISITOR_MATCH_WINDOW` (default `720h`), else a new visitor (`Resolve` in `apps/api/internal/visitor/resolver.go`). The client keeps the id in `localStorage` (`packages/thumbmark/src/utils/visitorId.ts`).
- `POST /log` accepts at most 16 KiB. It stores a valid JSON body as it is when `NAZR_LOG_RETENTION` is set, and otherwise discards it (`apps/api/internal/server/log.go`). Nothing reads `client_logs` back.

### 5.5 Other users of the fork

- **The widget frame.** `packages/widget/src/frame.ts` (line 167) calls `getThumbmark({ collect_beacon: false, cache_api_call: false })` with no key, so no API call is made. It uses only `thumbmark` and `components` from the result and builds its own body for `POST /widget/report`. The frame bundle is content-addressed (`frame.<hash>.js`, `packages/widget/scripts/build.mjs`) and embedded in the server binary; the server answers `404` for any bundle name its manifest does not list (`apps/api/internal/server/widget.go`, `handleWidgetBundle`).
- **The demo.** `apps/demo/src/render.ts` (lines 166 to 168) draws every key of `info.signals` as an on or off chip from `!!value`.

## 6. Every upstream change from `v1.12.0` to `v1.14.0`

Classes: **(a)** changes component output or adds or removes a component; **(b)** changes stabilization rules or filtering; **(c)** changes stable stringify, hashing or number formatting; **(d)** changes options, endpoints or wire format; **(e)** bug fix with no output change; **(f)** build, tooling, docs, tests.

There are 19 commits that are not merges, listed oldest first. No row is class (a), (b) or (c). (Verified: `git log --no-merges --name-only v1.12.0..v1.14.0`.)

| # | Commit | Subject | Files | Class | Collision with the fork |
|---|---|---|---|---|---|
| 1 | `cd0d0e6` | chore(perf): land the benchmark suite on main | `perf/*`, `package.json` (`perf` script) | f | None. The fork has no `perf/` directory. |
| 2 | `01955c2` | fix(api): type `info.signals` as open with nullable `timezone_country_mismatch` | `src/functions/api.ts` | d (types only) | Text conflict: the fork retyped the same `signals` block. |
| 3 | `69cd9e6` | feat(api): send raw environment observations alongside components | `src/utils/observations.ts` (new), `src/functions/api.ts`, `src/functions/index.ts`, `src/index.ts`, `src/options.ts`, tests, `README.md`, `package.json` (`files`) | d (new request field `observations`) | `api.ts`: the fork added a third parameter to `getApiPromise` at the same position. `index.ts`: beside the fork's canvas-probe block. |
| 4 | `284bec6` | feat(api): add `canvasReadbackDiffBytes` observation | `src/utils/observations.ts`, test, `README.md` | d | None beyond row 3. Unrelated to the fork's `canvas_probe`, which hashes a caller's drawing. |
| 5 | `5ab77f8` | feat(log): include observations in the sampled diagnostic log | `src/utils/log.ts`, `src/functions/index.ts`, `src/options.ts`, `src/utils/observations.ts`, test, `README.md` | d (new `/log` field) | `log.ts`: the fork rewrote the endpoint, the options and the `experimental` line in the same function. |
| 6 | `616bdb3` | fix(log): never send `api_key` or `metadata` in the diagnostic log | `src/utils/log.ts`, `src/utils/log.test.ts` | d (two fields leave the `/log` payload) and e | `log.ts`: the fork already removes `api_key` and `canvas_probe` on the same line. It still sends `metadata`. |
| 7 | `c027f76` | chore(release): v1.13.0 | `package.json`, `package-lock.json` | f | None. The fork has its own version and uses pnpm. |
| 8 | `0a22f39` | fix(api): drop the `mediaDecode` observation and cap collection at 50 ms | `src/utils/observations.ts`, `src/functions/api.ts`, `src/utils/log.ts`, tests, `README.md` | d | As rows 3 and 5. Superseded by row 9, which restores `mediaDecode` and removes the cap. |
| 9 | `ea77aa0` | refactor(api): collect observations while components run, never wait for them | same files as row 8 | d and e | As rows 3 and 5. |
| 10 | `33327e5` | chore(perf): add a cold-start benchmark and gate on it | `perf/*`, `.gitignore` | f | None. |
| 11 | `3725fe9` | refactor(observations): always collect, drop exclude opt-out | `src/utils/observations.ts`, `src/functions/index.ts`, `src/options.ts` (comments), tests, `README.md`, `perf/*` | d | As row 3. After this commit a caller cannot turn observations off. Tag `v1.13.0` points here. |
| 12 | `afa540a` | Bump to 1.13.1 | `package.json`, `package-lock.json` | f | None. `v1.13.1` differs from `v1.13.0` in those two files only. |
| 13 | `1b77ef3` | feat(utils): export `classifyUserAgent` for self-declared bots | `src/utils/declaredBot.ts` (new), `src/index.ts`, test, `package.json` (`files`) | d (new export) | `index.ts`: the fork added `hash` to the same export list. |
| 14 | `7174fcb` | feat(signals): report self-declared bots in `info.signals` without an API | `src/functions/api.ts`, `src/functions/index.ts`, `src/index.ts`, `src/utils/declaredBot.ts`, tests, `README.md` | d (result shape without an API; type of `info.signals`) | `api.ts`: the same `signals` block as row 2. |
| 15 | `a1c525d` | refactor(signals): build local `info.signals` in `buildLocalSignals()` | `src/functions/signals.ts` (new), `src/functions/index.ts`, tests, `CONTRIBUTING.md`, `package.json` (`files`) | e and f | None beyond row 14. |
| 16 | `371d01d` | refactor(signals): rename `client_declared_bot*` to `declared_bot*` | the files of rows 14 and 15 | d | None beyond row 14. The older names are in no `1.x` release; npm also holds `0.0.0-beta.*` builds from those days, which were not read. |
| 17 | `2477185` | Bump to 1.14.0 | `package.json`, `package-lock.json` | f | None. |
| 18 | `8dadfd3` | chore(deps): patch vulnerable dev dependencies in the lockfile | `package-lock.json` | f | None. The fork has no `package-lock.json`. |
| 19 | `e5724f4` | chore(deps): fix the glob advisory with Jest 30 and commonjs 29 | `jest.config.js` (the `transform` form of the ts-jest setting), `package.json` (`jest` and `jest-environment-jsdom` `^30.5.2`, `@rollup/plugin-commonjs` `^29.1.2`, `ts-jest` `^29.4.15`, two `overrides`), `package-lock.json` | f | The fork is already on `jest ^30.5.2`. It keeps `jest-environment-jsdom ^29.7.0`, `@rollup/plugin-commonjs ^25.0.7` and the `globals` form (`packages/thumbmark/jest.config.js`, `package.json`). |

The 13 merge commits in the range carry no change of their own: `git show --cc` prints an empty diff for each. They are pull requests 155 to 164, 166 and 167, and 154, whose tree equals the tagged commit `v1.12.0`.

The end state by file, which is what the sync works from: `src/utils/observations.ts`, `src/utils/declaredBot.ts` and `src/functions/signals.ts` are new; `src/functions/api.ts`, `src/functions/index.ts`, `src/index.ts`, `src/options.ts` and `src/utils/log.ts` are changed; four test files are new (`src/functions/observations.test.ts`, `src/functions/signals.test.ts`, `src/utils/declaredBot.test.ts`, `src/utils/observations.test.ts`) and two are changed (`src/functions/functions.test.ts`, `src/utils/log.test.ts`).

### 6.1 What the new upstream code does

**Observations** (`src/utils/observations.ts` at `v1.14.0`). `collectObservations()` starts twelve probes when a request or a sampled log will be built, and `snapshot()` returns whatever has resolved. The object is sent as `observations`, a sibling of `components`, outside `clientHash`. Its keys: `v` (always `1`), `webglVendorUnmasked`, `webglRendererUnmasked`, `mediaDecode`, `webdriver`, `automationGlobals`, `engineApiMarkers`, `navigatorAccessorOverrides`, `getterNativeSourceTamper`, `hardwareConcurrency`, `overriddenPrototypeMethods`, `adBaitBlocked`, `canvasReadbackDiffBytes`. The `adBaitBlocked` probe appends one off-screen container holding eight elements with advertising class names to `document.body`, reads their geometry and removes it: it detects a content blocker. `include`, `exclude` and `stabilize` do not apply, and no option turns collection off.

**Declared bots** (`src/utils/declaredBot.ts`, `src/functions/signals.ts`). `classifyUserAgent(ua)` returns `{ name, operator, kind }` or `null` from a list of 45 rules, the last of which is `headlesschrome`, and one generic pattern. `declaredBotSignals(ua)` turns that into `declared_bot` (`boolean | null`), `declared_bot_name`, `declared_bot_operator` and `declared_bot_kind` (`string | null`). `getThumbmark` puts these keys into `info.signals` only when the API gave no `info`: `apiResult?.info || { uniqueness: …, signals: buildLocalSignals(…) }`. That is the case with no `api_key` and no `simple_request`, and also when the API call failed with an error other than `403`. A call that timed out has `info: { timed_out: true }` and gets no local signals. With an API response the API's `info` is used as it is.

## 7. The sync

### 7.1 Target

The target is **v1.14.0** (decision 1). `v1.13.1` has the same sources as `v1.13.0`, so the only other meaningful target is `v1.13.0`, which would take log redaction and leave declared bots for later.

### 7.2 Dispositions

| Upstream change | Rows | Disposition | Reason |
|---|---|---|---|
| Open, nullable `info.signals` type | 2, 14, 16 | **Take**, merged with the fork's keys (section 7.3). | A type only. It lets the fork's types describe what a stock-compatible API may return. |
| Log redaction: no `metadata` in the log | 6 | **Take.** | `metadata` is the integrator's own data. The fork posts the log to the operator's nazr, where `NAZR_LOG_RETENTION` stores it. |
| `classifyUserAgent`, `declaredBotSignals`, `buildLocalSignals`, local `info.signals` | 13 to 16 | **Take** (decision 4 covers the server side: it returns none of the keys). | No request is made and nothing is sent. The export gives a host the same answer in the browser and in Node. |
| Observations: collection, the request field, the log field, the `ObservationsInterface` export | 3, 4, 5, 8, 9, 11 | **Refuse in this sync** (decision 3). | The nazr server reads none of it (section 5.4), so the fork would collect data with no consumer. nazr already reads `navigator.webdriver` from the fork's `privacy` component (`thumbmark.go`, line 463). One probe changes the host page's DOM to detect a content blocker, which `docs/signals.md` does not describe. Using the observations for classification is a feature that needs its own spec. |
| `getServedFromCache`, `isApiServedFromCache` | 3, 9 | **Take.** | A refactor of the cache check inside `getApiPromise` with the same order of checks. Taking it keeps `api.ts` close to upstream. `isApiServedFromCache` has no caller in the fork while observations are refused, and the package entry does not export it. |
| Doc comments in `options.ts` | 3, 5, 11 | **Take** the comment on `exclude` and the first sentence of the comments on `include` and `stabilize`. **Refuse** the two sentences that mention observations. | They would describe a feature the fork does not have. |
| Jest configuration: the `transform` form | 19 | **Take.** | The `globals` form is the deprecated one. |
| `jest-environment-jsdom ^30` | 19 | **Take, in its own commit**, if the fork's DOM tests pass unchanged; otherwise leave it at `^29.7.0` (section 18.3). | The fork runs Jest 30 with the jsdom environment of Jest 29. |
| `@rollup/plugin-commonjs ^29`, `ts-jest ^29.4.15`, `overrides`, upstream version bumps, `package-lock.json` | 7, 12, 17, 18, 19 | **Refuse.** | Dependency versions in this repository move through Dependabot and `pnpm audit` (`.github/dependabot.yml`, `CONTRIBUTING.md`). The fork has its own version and uses pnpm. |
| `perf/`, `CONTRIBUTING.md`, `.gitignore` | 1, 10, 15, 16 | **Refuse.** | The fork has no `perf/`. Root `CONTRIBUTING.md` is nazr's own. |
| Upstream `README.md` sections | 3 to 16 | **Port the meaning** into `packages/thumbmark/README.md` (section 13). | The fork's README is its own text. |

### 7.3 File by file

Paths without a prefix are under `packages/thumbmark/`.

| File | Change | Hash | Wire format |
|---|---|---|---|
| `src/utils/declaredBot.ts`, `src/functions/signals.ts` | New, copied from `v1.14.0` and formatted by Biome. No nazr change. The formatted files pass the repository's Biome with two informational notes and no error (section 18.1). | No | No |
| `src/utils/declaredBot.test.ts`, `src/functions/signals.test.ts` | New, copied. | No | No |
| `src/functions/api.ts` | The `signals` type becomes upstream's block (nullable `timezone_country_mismatch`, the four `declared_bot*` keys, `[key: string]: unknown`) plus the fork's `ua_tls_mismatch?: boolean`. The fork's `[name: string]: boolean \| undefined` index signature goes: it cannot hold the string-valued keys. `getServedFromCache` and `isApiServedFromCache` are added. `getApiPromise` keeps the fork's signature `(options, components, canvasProbe?)`; upstream's third parameter `observations` and the line that sets `requestBody.observations` are not added. | No | No |
| `src/functions/index.ts` | The default `info` becomes `{ uniqueness: { score: "api only" }, signals: buildLocalSignals(clientComponentsResult) }`. The lines that start and pass observations are not added. | No | No. The result object gains `info.signals` when the API gave no `info`. |
| `src/index.ts` | Exports `classifyUserAgent`, `declaredBotSignals`, `DeclaredBot`, `DeclaredBotKind`, `DeclaredBotSignals`. Keeps `hash`. Does not export `ObservationsInterface`. | No | No |
| `src/utils/log.ts` | `metadata` and `nonce` join `api_key` and `canvas_probe` in the destructuring that builds the logged options (`nonce` by decision 6). The fork's signature, endpoint and `experimental: null` stay. | No | Yes, `/log` only: `options.metadata` and `options.nonce` are no longer sent. The server stores the body opaquely, so nothing parses either field. |
| `src/utils/log.test.ts` | Gains upstream's redaction test, adapted to the fork's endpoint. | No | No |
| `src/functions/functions.test.ts` | Gains upstream's local-signals tests. | No | No |
| `src/functions/apiCache.test.ts`, `src/functions/signalsType.test.ts` | New, nazr's. The first holds the order of the cache check that `getServedFromCache` must keep; upstream's tests of that refactor are in a refused file. The second stops compiling when a named key leaves the `signals` type. | No | No |
| `src/options.ts` | Three doc comments, on `exclude`, `include` and `stabilize`, the last two without their sentence about observations. | No | No |
| `jest.config.js`, `package.json` | The `transform` form; `jest-environment-jsdom ^30.5.2` in its own commit, with `pnpm-lock.yaml`. `files` needs no change (section 5.1). The version is `0.1.1` (decision 11). A script entry `upstream:range` (section 12.2). | No | No |
| `apps/demo/src/render.ts`, `apps/demo/src/signals.ts` (new) | A chip is drawn only for a boolean value of `info.signals`. Any other value that is not `null` goes into the key and value list below. Without this, a failed API call would show `declared_bot_name` as a switched-off signal. The split is a function of its own, `splitSignals`, because the demo's unit tests have no DOM. | No | No |
| `UPSTREAM` | `v1.14.0`. | No | No |
| `NOTICE` (the package's) | The tag in section 1. Its list of changed upstream files already has every file this sync changes, and the two new files are unmodified upstream files, which the notice covers without naming them. The line about the removal of `src/utils/experimental.ts` gains `src/utils/observations.ts`, which is not included. | No | No |
| `NOTICE` (the repository's) | The tag in section 2.1, three places. | No | No |
| `LICENSE.upstream` | No change: it equals upstream's `LICENSE` at `v1.14.0`. | No | No |
| `README.md`, `scripts/upstream-diff.sh` | Sections 13 and 12.2. | No | No |
| `src/utils/observations.ts` and the two `observations.test.ts` files | Not copied into the fork. | – | – |

`src/factory.ts`, every component, `src/functions/filterComponents.ts`, `src/utils/stableStringify.ts`, `src/utils/hash.ts`, `src/utils/endpoints.ts`, `src/utils/canvasProbe.ts`, `src/utils/collect.ts`, `rollup.config.mjs` and `scripts/obfuscate.mjs` are not touched. `packages/widget` has no source change: it is rebuilt, and its frame bundle gets a new content hash because the fork's code inside it changed (section 9.1).

### 7.4 The merge, and why a clean merge is not enough

The merge is a three-way merge per file, `git merge-file <fork file> <old> <new>`, where `<old>` and `<new>` are upstream's file at `v1.12.0` and `v1.14.0`, each formatted by the repository's Biome as `upstream-diff.sh` does it (section 12.1, step 4). A trial run on 2026-12-31, written to a scratch directory and not to the fork, gave:

| File | Conflicts | Where |
|---|---|---|
| `src/functions/api.ts` | 3 | The imports; the `signals` type; the third parameter of `getApiPromise`. |
| `src/functions/index.ts` | 1 | The fork's canvas-probe block against upstream's `apiPromise` line. |
| `src/index.ts` | 1 | The export list. |
| `src/utils/log.ts` | 3 | The imports; the function's head; the payload. |
| `src/options.ts`, `src/functions/functions.test.ts`, `src/utils/log.test.ts` | 0 | – |

The hard part is not the conflicts. **Refused hunks merge without a conflict.** In the trial, the import of `collectObservations`, the lines `const needsObservations = …` and `const observations = …` in `index.ts`, the line `if (observations) requestBody.observations = observations.snapshot()` in `api.ts`, the `observations` parameter and payload key in `log.ts`, the `ObservationsInterface` export and the two comment sentences in `options.ts` all arrived outside any conflict marker. A merge that only resolves conflicts would ship observations.

So the merge has a guard that does not depend on the builder's reading:

- After the merge, `grep -rni observations packages/thumbmark/src` prints nothing. It prints nothing today, so any match is a refused hunk.
- A Jest test asserts that the request body built by `getApiPromise` and the payload built by `logThumbmarkData` have no `observations` key. It is `packages/thumbmark/scripts/upstream-refusals.test.ts`, under `scripts/` and not `src/`: a test under `src/` would itself match the `grep` above. The same file runs that search as a test.
- `pnpm --filter @nazr/thumbmark lint` reports the unused imports a half-removed hunk leaves behind.

### 7.5 The Go mirror and the fixtures

- `apps/api/internal/fingerprint/rules.go` does not change, because `stabilizationExclusionRules` does not.
- `apps/api/internal/fingerprint/stringify.go`, `murmur.go`, `surrogate.go` and `apps/api/internal/jsnum` do not change.
- `pnpm --filter @nazr/thumbmark fixtures` is run after the merge. The expected result is no diff under `apps/api/testdata/fixtures/`. A diff means the merge altered filtering or stringify by mistake, and the merge is fixed, not the fixtures.

### 7.6 The server

No production code changes in the baseline. One test and one fixture are added so that the compatibility claim of section 9 is held by the Go suite and not only by a browser run:

- `apps/api/testdata/requests/stock-client-body-1.14.0.json`: the existing `stock-client-body.json` with `"version": "1.14.0"` and an `observations` object carrying every key of section 6.1.
- A test in a new file, `apps/api/internal/server/stock_client_versions_test.go`, which uses `stockBody` from `helpers_test.go`: the 1.14.0 body gets `200`; its thumbmark equals the thumbmark of the 1.12.0 body sent with the same connection settings; the response has no `observations`; and with `NAZR_STORE_COMPONENTS` on, the stored event's `components` has no `observations` key.

`observations` stays an ignored key. It is not validated, so a malformed value inside valid JSON does not produce a `400`. It counts toward `NAZR_BODY_LIMIT` like the rest of the body.

### 7.7 The stock-client test

By decision 5 the test covers **both** 1.12.0 and 1.14.0.

- `apps/demo/public/e2e/stock-client.html` takes a `v` query parameter. The page accepts exactly `1.12.0` and `1.14.0` and builds the jsDelivr URL from a table; any other value sets `__stockError`. The script is added with `document.createElement("script")` in place of the static tag. By decision 9 the table also holds each version's `integrity` value and the script gets `crossOrigin = "anonymous"`. A fourth test asserts that a `v` outside the table loads nothing from another origin.
- `apps/demo/e2e/stock-client.spec.ts` runs its test once per version. For 1.14.0 it also asserts that the posted body has `observations.v === 1`, which proves the tolerated field was really sent. The existing assertion that no request goes to `thumbmarkjs.com` stays for both versions.
- One more test loads 1.12.0 and then 1.14.0 in the same browser context with the same key. It waits for each load's own `POST /thumbmark` and its `200`, so a cached answer cannot stand in for a request, and asserts equal `thumbmark`. This is the direct proof that the upstream range has no hash break. It also asserts equal `visitorId`, which shows the two versions share the storage key. It runs on all three browsers.
- The second test of `apps/demo/e2e/hash-agreement-proxied.spec.ts` runs for both versions as well.
- Both versions set `logging: false`, as the page does today, so no run posts to upstream's hosted log.

### 7.8 Order of work

1. Add the server fixture and test of section 7.6. They pass before any client change, which shows the server needs none.
2. Extend the stock-client test to both versions (section 7.7). It also passes before any client change.
3. Prepare the two formatted upstream trees, check them against the fork, merge the changed files and copy the new ones (section 12.1, step 4). Run the guard of section 7.4.
4. Port the tests. Run `pnpm --filter @nazr/thumbmark exec jest`.
5. Regenerate the fixtures and confirm no diff.
6. Change `apps/demo/src/render.ts`. Build, then run the client e2e and the demo e2e on three browsers (section 14).
7. Update `UPSTREAM`, both `NOTICE` files, `README.md`, the script and the documents of section 13, in the same commit series.

Steps 1 and 2 can be merged on their own. Commits follow the repository's convention, with the scopes `api`, `demo`, `thumbmark` and `docs`.

## 8. Not built: `declared_bot*` from the nazr server (decision 4: not in this sync)

Against nazr a caller sees the four keys only when the API call failed, because both clients use the API's `info` as it is and nazr does not send them (section 6.1). So a host cannot rely on them. A host that wants the answer calls `classifyUserAgent(navigator.userAgent)` itself; the README says so. The keys are optional in upstream's type, so their absence breaks nothing. If the owner wants the server to return them, the design is:

- **Classifier.** `apps/api/internal/ua/declaredbot.go`, `func DeclaredBot(userAgent string) (name, operator, kind string, ok bool)`, a port of `classifyUserAgent`. Go's `regexp` rejects the lookahead in the generic pattern's `^(?!mozilla)` branch, so that branch becomes a prefix check in code. The port lowercases ASCII letters and uses no `(?i)`: Go's `(?i)k` matches U+212A and `(?i)s` matches U+017F, and JavaScript's `/i` without the `u` flag matches neither (section 18.1).
- **Lockstep.** This is a fourth mirrored piece. `packages/thumbmark/scripts/fixtures.ts` gains a `declared_bot` set, `[{ ua, expected }]`, built by calling the client's `classifyUserAgent` over the user agents of upstream's test file plus non-ASCII and empty cases. `gen-fixtures.ts` writes it to `apps/api/testdata/fixtures/declared_bot.json`, and a Go test asserts every row. `CLAUDE.md` gains the pair in its lockstep list.
- **Response.** `infoBlock.Signals` in `apps/api/internal/server/thumbmark.go` becomes `map[string]any`: the booleans of `classify.Output.Signals` plus the four keys, computed from the request's `User-Agent` header. `classify.Output.Signals` stays `map[string]bool`, so the widget, interact and siteverify code that reads it does not change. `events.signals` stores the same object; nothing reads that column back.
- **Classification.** The danger score does not read the new keys. `headless_ua` (`apps/api/internal/classify/classify.go`, line 98) keeps its own list.
- **Wire format.** `info.signals` gains four keys, three of them strings or `null`. This is the first non-boolean value in `info.signals`. `docs/protocol.md` says today that it "contains every evaluated signal, true or false", so a consumer that assumes booleans would break. It does not change the hash.
- **Mixed versions.** During a rolling deployment a caller gets the keys from a new task and not from an old one. A consumer must treat them as optional, which upstream's type already says.

## 9. One server, four clients

The server must serve, at the same time: the fork before this sync, the fork after it, the stock client 1.12.0 and the stock client 1.14.0.

- **Request.** The only request differences among the four are the `observations` key of stock 1.14.0, which `parseThumbmarkBody` ignores, and the `version` string, which the server does not read (section 5.4). The fork's `canvas_probe` and `nonce` are already optional.
- **Hash.** The server hashes the client's components as sent, merged with its own filtered components. The four clients have the same upstream components and the same rule table for upstream keys, so one browser yields one thumbmark through stock 1.12.0 and stock 1.14.0. The fork differs from the stock client by its five components, as it does today.
- **Response.** All four read the same response. Stock 1.14.0 treats `info.signals` as an open object and each known key as optional (`src/functions/api.ts` at `v1.14.0`), so nazr's all-boolean map conforms.
- **Endpoints.** Upstream's endpoint resolution in `getApiPromise` did not change in the range, so `api_endpoint` alone still suffices.
- **No version switch.** The server has no branch on the client's version and this design adds none.

This holds only while the Go rule table equals the rule table of every client in use, for the server's keys. A sync that changes a rule on a server key breaks that, and section 10 covers it.

### 9.1 Mixed versions during the rollout of this sync

- **Server tasks.** The baseline changes no server production code, so an old and a new task give the same answer to the same `/thumbmark` request. No order between client and server upgrades is required.
- **The widget frame.** The release that carries this sync has a frame bundle under a new name. While old and new tasks run together, a frame document from a new task can ask an old task for the new name and get `404`, and that page load earns no token. Every release that changes the widget bundle has this window; this sync adds nothing to it. The frame's components are unchanged, so `fp` and frame visitors are unchanged.
- **Rollback.** Reverting the client or the server is safe at any time, because nothing stored depends on the sync.

## 10. When a sync changes the hash

Not exercised by this sync. By decision 2 the procedure below is the one a later sync follows.

### 10.1 Kinds of break

| Kind | Example | When the thumbmark changes | For whom |
|---|---|---|---|
| Client-side output, page | A component's output changes, or a component is added or removed (class a), or a rule on a client key changes (class b). | When a site ships the new client. | That site's visitors. Other sites on the same deployment are unaffected. |
| Client-side output, widget frame | The same change, reaching the frame bundle embedded in the server. | When the server is upgraded. | `fp` and the frame's report hash, for every site that uses the widget. |
| Server-side rule | A rule on `tls.*`, `header.*`, `h2.*` or `ip` changes (class b). | When the server is upgraded. | Every visitor of the deployment, on every client version. |
| Stringify, hash or number formatting | A change to `stableStringify` (class c). | Must land on both sides in one release. A client and server that disagree return a server thumbmark that differs from `clientHash`. | Everyone. |

### 10.2 What happens to stored data

- These hold a hash: `visitor_thumbmarks.thumbmark`, `thumbmark_counts.thumbmark`, `events.thumbmark` and `events.client_hash`, `widget_reports.thumbmark` and `widget_reports.device_hash`, and `widget_visitor_hashes.device_hash`. Nothing rewrites them: an old hash cannot be turned into the new one without the raw components and both code versions.
- A visitor whose browser still holds its `visitorId` in `localStorage` is found by the first step of `Resolve` and gets the new thumbmark attached to the same visitor. Continuity holds.
- A visitor with no stored id (cleared storage, a private window, a blocked `localStorage`) is not found by the thumbmark step and becomes a new visitor. `api_keys.visitor_count` grows and uniqueness scores shift until the old rows age past `NAZR_VISITOR_MATCH_WINDOW`.
- The widget's frame visitors behave the same way with the continuity ticket in place of the stored id, and `fp` changes.
- A consumer that stored thumbmarks or `fp` values in its own database sees them stop matching. Only a release note can tell them.

### 10.3 Rolling deployment of a breaking server

While old and new tasks run together, the same browser gets the old thumbmark from one and the new thumbmark from the other. A browser with a stored id keeps its visitor and collects both hashes. A browser without one is matched to its old visitor by an old task and to a new visitor by a new task, so it alternates between two visitors until the old tasks are gone. No row is wrong afterwards; the cost is the extra visitor that section 10.2 already counts. The release note says to finish the rollout without pausing between tasks. Nothing recomputes a stored hash, so siteverify and the beacon are not affected by the mix.

### 10.4 Versioning and announcement

1. **Batch.** Hash-changing hunks from one upstream sync, and any nazr-side hash change waiting at the time, land in one release. A sync whose changes are all classes (d), (e) and (f) is not held back for them.
2. **Version.** A nazr release with a server-side, frame or stringify break is a minor release. The fork's own version follows decision 11.
3. **Announcement.** The release note opens the way the note of `v0.2.0` did, the one release so far that changed every thumbmark (it removed a key from the server's `header` component): "Every thumbmark changes once with this release", or "thumbmarks change for sites that adopt @nazr/thumbmark x.y". It names the kind from section 10.1 and states the consequences of sections 10.2 and 10.3. `docs/operations.md` gains a table "Releases that change the thumbmark" under Upgrade, one row per release, starting with `v0.2.0`.
4. **No silent break.** A pull request whose fixture diff changes an existing `hash` or `filtered` value in `apps/api/testdata/fixtures/` must say so in its title. The CI job already fails if fixtures are not regenerated; this rule covers the case where they are.

### 10.5 Compatibility option (decision 8: none)

- **An added component** needs no new option. A site keeps its old hash by passing `exclude: ["<new component>"]`, because `exclude` removes a top-level component before hashing on the client and the server hashes what it is sent. The release note gives the exact line. The frame has no such option: its `getThumbmark` call is fixed in the bundle.
- **A changed component output** gets no compatibility switch. Keeping the old code path means keeping two implementations of a component and testing both on three browsers for as long as any site uses the switch.
- **A changed rule** gets no versioned preset. A site that needs the old result can express it with `exclude` only when the change added an exclusion; when it removed one, it cannot.
- **Stringify and hash** changes get no switch.

The alternative the owner declined is a named option that freezes output at a tag, for example `compat: "1.12"`, carried in `options` and mirrored in Go. It is a second rule table and a second set of fixtures per frozen tag.

### 10.6 Not built: recording the client version (decision 7: no, until a sync with a client-side break is planned)

The server cannot tell today which client version sent a request, so it cannot show how far a client-side break has rolled out. If wanted: one migration adds `events.client_version text NULL`, filled from the body's `version` when it matches `^[0-9A-Za-z.+-]{1,32}$` and left null otherwise. It does not enter the hash and is not returned. An old task ignores the column, so a rolling deployment is safe. The fork's `0.x` and the stock client's `1.x` share the field, so a value does not say which client it is.

This sync has no migration. `apps/api/migrations` ended at `00007_edge.sql` when this was written. The visitor retention spec of the same date takes `00008` and `00009`, and the JA4+ architecture spec writes `00008` for its Phase B, so this migration takes whichever number is free when it is built.

## 11. Security and privacy

- **Less is sent.** After the sync the fork's `/log` body no longer carries the integrator's `metadata`.
- **Nothing new is collected.** The fork does not collect observations. `classifyUserAgent` reads only `system.useragent`, which is already a component, and its result stays in the page unless the host sends it somewhere.
- **A declared bot is a claim.** The user agent is chosen by the client. Documentation repeats upstream's wording: the keys say what the client claims, not what it is. They must not lower a danger score.
- **Stock 1.14.0 sends observations to nazr.** The server discards them: they are not stored on the event (section 7.6 tests this) and are not logged. An operator who points stock 1.14.0 at nazr should know the browser still collects them, including the content-blocker probe. `docs/protocol.md` says so.
- **Stock clients log to upstream.** The stock client's sampled log goes to upstream's hosted endpoint regardless of `api_endpoint` (`src/utils/log.ts` uses `DEFAULT_API_ENDPOINT` at both tags), and `logging` is on by default there. At 1.12.0 that log carries the whole `options` object, which includes the `api_key`: a nazr key, when the client is pointed at nazr. From 1.13.0 it leaves out `api_key` and `metadata` and adds observations. `logging: false` turns it off. `docs/protocol.md` already says to set it; it gains the reason.
- **Untrusted input.** The upstream clone is data. The sync reads it, formats a copy with the repository's own Biome and copies source files. It never runs upstream's scripts, installs its dependencies or executes its tests in place.
- **The stock-client page** restricts `v` to two literal versions, so the query string cannot load an arbitrary script.
- **Regular expressions.** `declaredBot.ts` runs its patterns over `navigator.userAgent` in the visitor's own browser. If section 8 is built, the Go port runs over a request header that an attacker controls; Go's `regexp` is linear-time, and the header is already bounded by the HTTP server's header limit.
- **Licence.** The new upstream files are MIT like the rest of upstream. `LICENSE.upstream` already carries the notice and its text is unchanged at `v1.14.0`.

## 12. Procedure for this and every later sync

### 12.1 Steps

1. **Find the target.** `git ls-remote --tags https://github.com/thumbmarkjs/thumbmarkjs.git` and `npm view @thumbmarkjs/thumbmarkjs dist-tags time --json`. The target is a tag that is also the npm `latest`, or an older tag chosen on purpose.
2. **Get the range.** Clone upstream into a scratch directory outside the repository. Read `git log --no-merges --name-only <old>..<new>` and `git diff <old> <new>`. Run `git show --cc` on each merge commit; a non-empty diff is a change with no row of its own and gets one. Never run anything from the clone.
3. **Classify.** One row per non-merge commit, with the classes of section 6 and the collision with the fork (`pnpm --filter @nazr/thumbmark upstream:diff <old>` shows the fork's side). A commit that touches `src/components/`, `src/factory.ts`, `src/options.ts` outside comments, `src/functions/filterComponents.ts`, `src/utils/stableStringify.ts` or `src/utils/hash.ts` is class (a), (b) or (c) until its diff shows otherwise.
4. **Merge.** Build two trees of upstream `src/`, at the old and the new tag, each formatted by the repository's Biome exactly as `upstream-diff.sh` does. First check the old tree: every file that the package's `NOTICE` does not list as changed must equal the fork's file. If one differs, the formatter no longer reproduces the import, and the merge stops until that is understood. Then, for each upstream file that changed in the range and that the fork also changed, run `git merge-file <fork file> <old tree file> <new tree file>` and resolve conflicts by the dispositions. For a changed file the fork did not change, copy the formatted new file. For a new file that is taken, copy the formatted file. Remove every refused hunk that merged cleanly, and run the guard written for that refusal (section 7.4).
5. **Mirror.** For a class (b) change edit `apps/api/internal/fingerprint/rules.go` in the same commit. For class (c) edit the Go port in the same commit.
6. **Fixtures.** Run `pnpm --filter @nazr/thumbmark fixtures`. No class (a), (b) or (c) row means no diff is expected. Otherwise commit the diff and run `go test -tags http2legacy ./internal/fingerprint/...` from `apps/api`.
7. **Test.** Section 14.
8. **Record.** Write the new tag to `UPSTREAM`. Update the tag in both `NOTICE` files and the package notice's file lists. Compare upstream's `LICENSE` at the new tag with `LICENSE.upstream` and replace the file if it differs. Update "Differences from upstream" in the package README, including every refusal. Update the version strings listed in section 13.
9. **Break or no break.** If any row was class (a), (b) or (c), follow section 10 before release.

### 12.2 Changes to the script (author's call, accepted)

- `scripts/upstream-diff.sh` reads its exclusions from a new file, `packages/thumbmark/UPSTREAM.exclude`: one name per line, `#` comments allowed, each line followed by the reason. It starts with the seven names the script hard-codes today and gains `observations.ts`, `observations.test.ts`, `experimental.ts` and `experimental.test.ts`, so that the default output shows only real differences in shared files. The file is the written record of what the fork adds and refuses. It is not in `files`, so it is not packed.
- A second script, `scripts/upstream-range.sh [<old>] <new>`, performs step 2 and the preparation and check of step 4: it clones without `--depth` and without a checkout, prints the commit list, every merge commit whose combined diff is not empty and the diff, builds the two formatted trees, fails if the old tree does not reproduce the fork's unchanged files, and prints the directory that holds the trees. `<old>` defaults to the tag in `UPSTREAM`. The check runs only when `<old>` is that tag, because the fork reproduces no other tree; with another `<old>` the script says the check was skipped. The check covers the files that are packed: a `*.test.ts` file is not compared, because the package's `NOTICE` lists only packed files and the fork changed four upstream test files at the import (`api.test.ts`, `options.test.ts`, `collect.test.ts`, `log.test.ts`). It is exposed as `pnpm --filter @nazr/thumbmark upstream:range`. It runs nothing from the clone.
- Both scripts source `scripts/upstream-lib.sh`, which reads `UPSTREAM` and `UPSTREAM.exclude` and formats a tree.
- `scripts/upstream-record.test.ts` (Jest) holds the record together: `UPSTREAM` is one line with one tag; the package `NOTICE`, the package README and section 2.1 of the repository `NOTICE` name that tag; every file the package `NOTICE` lists exists; every name in `UPSTREAM.exclude` has a reason; the shell reads the file as the test does.
- `upstream-diff.sh` keeps exit code 0 on a non-empty diff. It is an inspection tool.
- `upstream-range.sh` keeps its temporary directory, because the merge reads the trees. It removes the directory only when it stops before there is anything to keep: the clone failed or upstream has no such tag.

## 13. Documentation changes

| File | Change |
|---|---|
| `packages/thumbmark/README.md` | The base version in the introduction. The sentence under Usage that says `info` is absent without an API becomes: `info` then holds `uniqueness.score: "api only"` and the local `signals`. A "Declared bots" section: the exports, the four keys, "a claim, not proof", that against a nazr server the keys appear only when the API call failed, and that a host that needs the answer calls `classifyUserAgent` itself (rewritten if section 8 is built). "Differences from upstream" gains: environment observations are not collected or sent, and `ObservationsInterface` is not exported; the log omits `metadata`. "Syncing with upstream" describes `UPSTREAM.exclude` and `upstream:range` and links to section 12 of this document. |
| `packages/thumbmark/NOTICE`, root `NOTICE` | The tag. The package notice also says that `src/utils/observations.ts` is not included. |
| `docs/protocol.md` | The first sentence names the stock versions tested: 1.12.0 and 1.14.0. The request section gains one paragraph: stock clients from 1.13.0 send `observations`; nazr ignores and does not store it. Beside "Keep `logging: false`": what the stock log sends and where (section 11). The example `version` stays a sample value. If section 8 is built, the sentence "true or false" about `signals` is rewritten and the four keys are documented. |
| `docs/signals.md` | Only if section 8 is built: the four keys and that they do not feed the danger score. |
| `docs/operations.md` | The table of section 10.4, with a line that this sync changes no thumbmark. |
| `CONTRIBUTING.md` | "Syncing upstream" names `upstream:range` and links to section 12. |
| `CLAUDE.md` | "This is a fork of ThumbmarkJS 1.12.0" becomes the new tag. The lockstep list gains the declared-bot pair only if section 8 is built. |
| `docs/superpowers/specs/2026-10-21-nazr-design.md` | A dated note under the title that the fork base moved, pointing here. The body is left as written. |
| `docs/superpowers/plans/*` | No change. Plans are records of what was built. |
| `apps/demo/e2e/stock-client.spec.ts`, `hash-agreement-proxied.spec.ts` | Test titles name the version under test. The page load both specs share is `loadStock` in `apps/demo/e2e/helpers.ts`. |
| `apps/api/testdata/requests/stock-client-body.json`, `apps/api/internal/server/server_test.go`, `apps/demo/src/state.test.ts` | No change. Their `"1.12.0"` strings are sample values the server does not read. |

The release note for the fork says that `info.signals` is now typed as an open object: TypeScript code that read a key the type does not name, for example `info.signals.webdriver`, got `boolean | undefined` and now gets `unknown`. A comparison with `=== true` still compiles; an assignment to a `boolean` needs a check.

## 14. Testing

Client unit tests (Jest, `pnpm --filter @nazr/thumbmark exec jest`):

- Upstream's `declaredBot.test.ts` and `signals.test.ts`, unmodified apart from formatting.
- Local signals: with no API key the result has `info.signals.declared_bot`; with an API response the API's `info` is returned unchanged and no local key is merged in; after a failed API call the local keys are present; after a timeout they are not.
- Hash invariance: for a fixed component set, the thumbmark is the same before and after the sync. The existing fixtures cover this through `stringify.json` and `filter.json`.
- Log redaction: the body has no `api_key`, no `metadata` and no `canvas_probe`; it still posts to `<api_endpoint>/log`.
- No request body and no log payload built by the fork has an `observations` key (section 7.4).
- `scripts/prepack.test.ts` passes. `pnpm --filter @nazr/thumbmark pack` lists `src/utils/declaredBot.ts` and `src/functions/signals.ts` and no `observations.ts`.

Fixtures: `pnpm --filter @nazr/thumbmark fixtures` then `git diff --exit-code apps/api/testdata/fixtures`, which is what the CI job `fixtures` runs.

Go (`go test -tags http2legacy ./...` from `apps/api`, with `NAZR_TEST_REQUIRE_DB=1` so store tests do not skip): the test of section 7.6. The fingerprint tests pass unchanged against unchanged fixtures.

Client e2e (`packages/thumbmark`, after `pnpm --filter @nazr/thumbmark build`): `e2e/obfuscated-umd.spec.ts` gains a case that the obfuscated UMD's `ThumbmarkJS.classifyUserAgent` returns the same values as the ES module for a list of user agents, one per rule kind and several for the generic pattern. `declaredBot.ts` builds a regular expression from `String.raw` template literals and holds 45 regular-expression literals, and the obfuscator rewrites strings, so this is the test that settles whether the obfuscated build is intact (section 18.3).

Demo e2e (`pnpm --filter @nazr/demo test:e2e`, on `chromium`, `firefox` and `webkit`, after rebuilding the widget and then `apps/api/bin/nazr`):

- `hash-agreement`: unchanged, and passes. The server thumbmark equals the in-page hash with the synced fork.
- `stock-client`: both versions, and the cross-version equality test (section 7.7).
- `hash-agreement-proxied`: both stock versions.
- The widget and device-proof specs pass unchanged, which shows the frame's use of the fork is intact.

Root checks: `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build`.

## 15. Backward compatibility

- **Thumbmarks.** Unchanged, for every client and every deployment.
- **Stored data.** No migration, no backfill.
- **Sites on the old fork.** Keep working against a new server. There is no server change to wait for, so client and server can be upgraded in either order.
- **Sites that upgrade the fork.** The result gains `info.signals` when the API gave no `info`. Code that tested `info.signals === undefined` to detect "no API" changes behaviour; `info.uniqueness.score === "api only"` still marks that case. The type change is in section 13.
- **Stock clients.** 1.12.0 and 1.14.0 both work by setting `api_endpoint`.
- **`/log` consumers.** Rows in `client_logs` written by the synced fork have no `options.metadata`.
- **Rollout and rollback.** Section 9.1.

## 16. Decisions

### 16.1 Made by the author, accepted by the owner on 2026-12-31

1. The sync is planned as one change, not one change per upstream release, because the three releases contain no hash change and overlap in the same five files.
2. The server gets a test and a fixture for the 1.14.0 body and no production code.
3. `observations` from a stock client stays an unvalidated, ignored key and is never stored.
4. The merge uses `git merge-file` over Biome-formatted upstream trees, with the guard of section 7.4, not hand-copying.
5. `UPSTREAM` stays a single line holding one tag, because `upstream-diff.sh` and `CLAUDE.md` rely on that. Refusals are recorded in `UPSTREAM.exclude` and the README.
6. The cache-check refactor is taken although `isApiServedFromCache` has no caller in the fork, to keep `api.ts` close to upstream.
7. The `signals` type takes upstream's `[key: string]: unknown`, which loosens what TypeScript says about nazr's own signal keys (section 13). The alternative is to name nazr's twelve signals in the fork's type, which is a list to keep in step with `classify.go`.
8. The demo draws a chip only for a boolean signal.

### 16.2 Made by the owner on 2026-12-31

The owner approved this document on 2026-12-31 and settled every question at the baseline the author recommended. Nothing is open.

| # | Question | Ruling |
|---|---|---|
| 1 | Which target tag: `v1.14.0`, or `v1.13.0` first? | **`v1.14.0`.** It is npm `latest`, and the declared-bot code is the part of the range that costs nothing to take. |
| 2 | Hash-changing hunks: take each when it appears, or batch them into one announced break? | **Batch into one announced release**, as section 10.4. Nothing in this range is affected, so the ruling first applies to the next sync that has such a hunk. |
| 3 | Observations in the fork: refuse, take and discard, or take and use? | **Refuse in this sync**, with the guard of section 7.4. Using `automationGlobals` and the tamper probes as classification inputs would be a separate spec covering which keys, where they are stored, the retention, and whether `adBaitBlocked` is left out. |
| 4 | Should the nazr server return `declared_bot*` in `info.signals`? | **No, not in this sync.** A caller sees the keys only after a failed API call, and the README tells hosts to call `classifyUserAgent` themselves. Section 8 is not built. It would add a fourth cross-language mirror and the first non-boolean values in `info.signals`. |
| 5 | Should the stock-client e2e move to the newer stock version? | **Test both 1.12.0 and 1.14.0**, with the cross-version equality test, on three browsers. |
| 6 | Should the fork's log also omit `nonce` from the logged options? | **Yes.** It is a per-page correlation value and the log has no use for it. It is a nazr-side change, not an upstream one. |
| 7 | Record the client's `version` on events (one migration)? | **No**, until a sync with a client-side break is planned. No migration. |
| 8 | A compatibility option that freezes client output at an older tag? | **None** (section 10.5). |
| 9 | Should the stock-client page pin the CDN files with `integrity` attributes? | **Yes.** The builder recomputed both values from the npm tarballs on 2026-12-31 and they equal the values of section 18.1. The test already depends on jsDelivr being reachable; this adds that a changed file fails loudly. |
| 10 | Should a scheduled CI job report when upstream's `latest` moves past `UPSTREAM`? | **No job.** The procedure of section 12 starts by hand. |
| 11 | Which version does `@nazr/thumbmark` take, and by what rule? The repository states none, and the package has been `0.1.0` through three nazr releases. | **`0.1.1` for this sync.** From here on: a minor bump for a release with a client-side hash break, a patch bump otherwise. The package README states the rule. It matters once `NPM_PUBLISH` is on, because a version can be published once. |

## 17. Left to the builder

- Names of test functions and the exact assertions' wording.
- Whether `upstream-range.sh` shares code with `upstream-diff.sh` through a sourced helper.
- The user agents in the obfuscated-UMD case.
- Whether the stock-client page takes the version from a query parameter or becomes two files, within section 7.7's restriction to two literal versions.
- The wording of the documentation.

## 18. What was verified, inferred and left unverified

### 18.1 Verified on 2026-12-31

| Statement | Source |
|---|---|
| Tags after `v1.12.0` are `v1.13.0`, `v1.13.1`, `v1.14.0`. `v1.12.0` is an annotated tag for commit `7eeda65`; `v1.13.0` is `3725fe9`; `v1.13.1` is `bcf78c1`; `v1.14.0` is `6643e53`, which is also the repository's `HEAD`. | `git ls-remote` on `https://github.com/thumbmarkjs/thumbmarkjs.git`; `git rev-parse` in a full clone |
| npm `latest` is `1.14.0`, published 2026-12-21T08:29:58Z. 1.13.0 was published 2026-11-21 and 1.13.1 on 2026-12-18. npm also holds `0.0.0-beta.*` versions published between 2026-12-18 and 2026-12-21. | `npm view @thumbmarkjs/thumbmarkjs dist-tags time --json` |
| The commit list, the files of each commit and every diff quoted in section 6. The 13 merges have an empty combined diff. | `git log --no-merges --name-only v1.12.0..v1.14.0`, `git diff v1.12.0 v1.14.0`, `git show --cc` in the clone |
| No change under `src/components/` or to `factory.ts`, `filterComponents.ts`, `stableStringify.ts`, `hash.ts`, `collect.ts`, `cache.ts`, `thumbmark.ts`, `rollup.config.mjs`, `LICENSE` or `e2e/`; `options.ts` changes are comments. `v1.13.1` differs from `v1.13.0` in `package.json` and `package-lock.json` only. | `git diff --stat` on those paths printed nothing; the `options.ts` diff was read |
| The content of `observations.ts`, `declaredBot.ts`, `signals.ts`, `api.ts`, `functions/index.ts`, `index.ts`, `log.ts` and `package.json` at `v1.14.0`, and of `log.ts`, `options.ts` and `collect.ts` at `v1.12.0`. | `git show <tag>:<path>` |
| The 40 `src/` files in the npm 1.14.0 tarball equal the tag. The tarball's integrity equals the value npm reports. Its `gitHead` is not an object in the full clone and no remote ref points to it. The package licence is MIT. For 1.12.0 the `src/` files equal the tag, and `gitHead` is the merge `7d84534`, whose tree equals the tag's. | The tarballs from `registry.npmjs.org`, compared file by file; `npm view … gitHead dist.integrity license` |
| jsDelivr's `dist/thumbmark.umd.js` equals the tarball's file, for 1.12.0 (31546 bytes, `sha384-aHYVL5I+YZfDdzyp6EIxeCZt9hOF71czkM7DS5u2CvanDXdcaBZK3O2yJ6oECmN/`) and for 1.14.0 (39640 bytes, `sha384-doMWI8+z49cd+OeHdlvrd3VDSc7+q4qgPmEAnPAWxCLVnOXKxlU/6BdxJisOazr3`). The 1.14.0 file contains the strings `observations` and `declared_bot`; the 1.12.0 file does not contain `observations`. | `curl` of both URLs, `cmp` against the tarballs, `openssl dgst -sha384` |
| Upstream's `LICENSE` at `v1.14.0` equals `packages/thumbmark/LICENSE.upstream`. | `diff` |
| `@nazr/thumbmark` is not on the npm registry. | `npm view @nazr/thumbmark` returned 404 |
| The behaviour and output of `upstream-diff.sh`. | The script was read and run against `v1.12.0` and `v1.14.0` |
| The formatted `v1.14.0` tree reproduces the fork's unchanged files. The formatted `declaredBot.ts` and `signals.ts` and their tests pass `biome check` with two informational notes (`noUselessStringRaw`) and exit code 0. | The repository's Biome and `biome.json` over a copy of the clone's `src/`; `diff` against the fork |
| The conflict counts of section 7.4, and that the refused observation hunks merge outside any conflict marker. | `git merge-file -p` for each file, output to a scratch directory |
| Go's `(?i)k` matches U+212A and `(?i)s` matches U+017F; JavaScript's `/i` without `u` matches neither. Go's `regexp` rejects `(?!`. | A Go 1.26.0 program and Node 26.15.1 |
| `v0.2.0` is the nazr release that changed every thumbmark, and its release note opens with that sentence. | `git tag --contains` on the commit that removed the key; `gh release view v0.2.0` |

### 18.2 Inferred when this was written

The build ran the tests that settle the first four. Section 19.2 gives the results.

- **A stock 1.14.0 client works against nazr unchanged.** From `parseThumbmarkBody` ignoring unknown keys and from the unchanged endpoint and response handling upstream. No 1.14.0 client was run against a nazr server for this document. The tests of sections 7.6 and 7.7 settle it, and they are the first two steps of the work for that reason.
- **Stock 1.12.0 and 1.14.0 give the same thumbmark in one browser.** From identical component, filter, stringify and hash sources. The cross-version test of section 7.7 settles it.
- **The fixtures regenerate with no diff.** From the unchanged sources that `scripts/fixtures.ts` calls.
- **With `logging: false`, stock 1.14.0 makes no request to `thumbmarkjs.com`.** From the source: the log is the only caller of the hosted endpoints besides the API call and the beacon, and the beacon is sent only when the response carries `collect`. The existing assertion in `stock-client.spec.ts` settles it.
- **`exclude` on a new top-level component restores the previous hash** (section 10.5). From how the server hashes what it is sent; no test in this document ran it.

### 18.3 Unverified when this was written

Section 19.2 gives the result of each test named here that the build ran.

| Statement | Test that settles it |
|---|---|
| The `dist/` of the npm 1.14.0 package is a build of exactly the tag's sources. The tarball's `gitHead` points outside the public repository, and built output cannot be compared with sources by reading. | The stock-client test on 1.14.0 shows it behaves as the sources say for the paths the test takes. A full answer needs a reproducible build of the tag, which this design does not ask for. |
| The obfuscated UMD keeps `classifyUserAgent` correct. | The obfuscated-UMD case of section 14. |
| `jest-environment-jsdom ^30` runs the fork's existing DOM tests without change. | The Jest run of section 14. If it does not, the environment stays at `^29.7.0` and only the `transform` form is taken. |
| Whether upstream's hosted API returns `declared_bot*` and uses observations, as its README and source comments say. | Not needed by this design. nazr does not call the hosted API. |
| Whether the `0.0.0-beta.*` npm builds carried the `client_declared_bot*` names. | Not needed by this design. No test loads them. |

## 19. Build record, 2026-12-31

Sections 1 to 18 describe the tree as it was before the sync, and section 5 in particular ("How it works today") is the state the sync started from. This section records what the build changed in this document and what it found.

### 19.1 Where the text was corrected to match the code

| Section | As first written | As built, and why |
|---|---|---|
| 7.4 | "A Jest test asserts…", with no place named. | The test is under `scripts/`, not `src/`. A test under `src/` that names the refused key would make the `grep` guard of the same section print a match. |
| 7.6 | The test sits beside the ones that use `stockBody`, in an existing file. | A new file, `stock_client_versions_test.go`. It adds one case the text implied and did not list: an `observations` value of the wrong shape (`null`, a string, a number, an array, an object with wrong types) still gets `200` and the same thumbmark. |
| 7.3 | `apps/demo/src/render.ts` alone. | Also `apps/demo/src/signals.ts`. The demo's Vitest run has no DOM, so the rule is a pure function with its own test. |
| 12.2 | `upstream-range.sh <old> <new>`, which always checks the old tree. | `<old>` is optional and defaults to `UPSTREAM`. The check runs only when `<old>` is the tag in `UPSTREAM` and skips test files. Run after the sync with `<old>` = `v1.12.0`, an unconditional check would fail on every file upstream changed in the range. |
| 13, 7.3 | The package `NOTICE` gains the name of the refused file on the line about `experimental.ts`. | It is a paragraph of its own: `experimental.ts` was removed from an imported tree, and `observations.ts` was never in the fork. |
| 14 | "`scripts/prepack.test.ts` passes" as the only check of the record. | No test tied `UPSTREAM` to the two `NOTICE` files and the README. `scripts/upstream-record.test.ts` does (section 12.2). |
| 7.2, 7.3 | `src/options.ts` gets one doc comment. | Three: upstream added a comment to `exclude`, `include` and `stabilize`. The two sentences about observations are refused and the rest of each comment is taken. |
| 7.3, 14 | The cache-check refactor is taken with no test named for it. | `src/functions/apiCache.test.ts`. The review found that no Jest test failed when `getApiPromise` stopped calling `getServedFromCache`: upstream's tests of the refactor are in `src/functions/observations.test.ts`, which is refused. The new file covers the in-memory result, a valid and an expired `localStorage` entry, their order, a request in flight and `cache_api_call: false`. |
| 7.3 | The `signals` type is described and not tested. | `src/functions/signalsType.test.ts`. Removing `ua_tls_mismatch` from the type failed no test and no type check, because the index signature accepts any name. |

Three things in the merge were not in the conflict table of section 7.4 and were handled by the dispositions:

- Upstream's v1.14.0 `index.ts` names the condition `callsApi` in the block that starts observations. The block is refused whole, so the fork keeps its own `_options.api_key || _options.simple_request` test. The behaviour is the same.
- `isApiServedFromCache` is taken into `api.ts` (section 7.2) and has no caller. `functions/index.ts` does not import it, and a test asserts the package entry does not export it.
- Upstream's redaction test in `log.test.ts` merged without a conflict but calls two helpers, `arrangeFetch` and `VALID_ARTIFACT`, that belong to the experimental-payload tests the fork removed. The call is dropped; the fork's `beforeEach` already installs the fetch mock.

### 19.2 What the build settled

| Statement | Result |
|---|---|
| A stock 1.14.0 client works against nazr unchanged (18.2). | Holds. `stock-client.spec.ts` and the second test of `hash-agreement-proxied.spec.ts` pass for 1.14.0 on `chromium`, `firefox` and `webkit`, before and after the client change. The posted body has `observations.v === 1`. |
| Stock 1.12.0 and 1.14.0 give the same thumbmark in one browser (18.2). | Holds on all three browsers: equal `thumbmark`, equal `clientHash`, equal `visitorId`. |
| The fixtures regenerate with no diff (18.2). | Holds. `git diff --exit-code apps/api/testdata/fixtures` exits 0 after `pnpm --filter @nazr/thumbmark fixtures`. |
| With `logging: false`, stock 1.14.0 makes no request to `thumbmarkjs.com` (18.2). | Holds on all three browsers. |
| The obfuscated UMD keeps `classifyUserAgent` correct (18.3). | Holds. The UMD and the ES module agree on 20 user agents on all three browsers, and the UMD build is byte-identical across two builds. |
| `jest-environment-jsdom ^30` runs the fork's DOM tests without change (18.3). | Holds. Taken at `^30.5.2`; the lockfile change swaps the Jest 29 environment and its dependencies for the Jest 30 one and touches no other package. |
| The integrity values of section 18.1. | Recomputed from the npm tarballs of 1.12.0 and 1.14.0, whose own integrity equals the registry's. Both values are unchanged, and each jsDelivr file equals the tarball's. |
| The conflict counts of section 7.4. | The same: 3, 1, 1, 3, and none in `options.ts` and `log.test.ts`. |
| Upstream's `LICENSE` at `v1.14.0` equals `LICENSE.upstream`. | Holds. The file is not changed. |
| The frame bundle gets a new content hash (7.3). | Holds: the widget's source is unchanged and its frame bundle is renamed. The widget and device-proof specs pass unchanged. |

Still unverified, as in section 18.3: whether the `dist/` of the npm 1.14.0 package is a build of exactly the tag; what upstream's hosted API returns; the `0.0.0-beta.*` builds. The inference of section 18.2 about `exclude` on a new component was not tested either: this sync adds no component.

`pnpm --filter @nazr/thumbmark upstream:diff` reports 18 differing files after the sync, where section 5.2 counted 25 against `v1.14.0` before it. Ten of the 18 are test files: nazr's own, and the upstream test files the fork changed.
