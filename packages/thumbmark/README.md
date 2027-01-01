# @nazr/thumbmark

A self-hostable browser fingerprinting client. It is a fork of
[ThumbmarkJS](https://github.com/thumbmarkjs/thumbmarkjs) v1.14.0 that talks to a
nazr API when `api_endpoint` names one. The default endpoints are upstream's, the
hosted ThumbmarkJS service (see Usage).

## Attribution

This package is derived from ThumbmarkJS by Ilkka Peltola, released under the MIT
license. The original license text is kept in [LICENSE.upstream](./LICENSE.upstream).
The upstream tag this fork is based on is recorded in [UPSTREAM](./UPSTREAM).
[NOTICE](./NOTICE) says which files come from upstream and which nazr added or
changed (see License).

## Install

```bash
pnpm add @nazr/thumbmark
```

## Usage

```ts
import { Thumbmark } from "@nazr/thumbmark";

const tm = new Thumbmark({
    api_endpoint: "https://nazr.example.com",
    api_key: "your-api-key", // or `simple_request: true` when a proxy injects the key
});
const result = await tm.get();
console.log(result.thumbmark, result.visitorId);
```

Without `api_key` (or `simple_request`) no server call is made: the thumbmark is
computed locally and `visitorId` is absent from the result. `info` then holds
`uniqueness.score: "api only"` and the local `signals` (see Declared bots).

When `api_endpoint` is set, the thumbmark URL is `<api_endpoint>/thumbmark`, the
log URL is `<api_endpoint>/log` and the beacon URL is `<api_endpoint>/beacon`. A
trailing slash on `api_endpoint` is ignored. A path in `api_endpoint` is used
verbatim as the thumbmark URL, with `/log` and `/beacon` appended to it.

**Always set `api_endpoint`.** The fork keeps upstream's defaults. Without
`api_endpoint`, a client that has an `api_key` or `simple_request` posts its
components to `https://api.thumbmarkjs.com/thumbmark`, the hosted ThumbmarkJS
service, and not to a nazr server. The log URL then defaults to
`https://api.thumbmarkjs.com/log` (used only when `logging` is on, which is off
by default) and the beacon URL to `https://collect.thumbmarkjs.com/beacon`.

## Canvas probe

`canvas_probe` lets you supply your own canvas drawing routine as an extra consistency check. When set, the client runs `draw` three times, applies common-pixels noise reduction, hashes the result and sends the hash.

```ts
const tm = new Thumbmark({
    api_endpoint: "https://nazr.example.com",
    api_key: "your-api-key",
    canvas_probe: {
        draw: (ctx, canvas) => {
            ctx.font = "16px serif";
            ctx.fillStyle = "#f60";
            ctx.fillRect(10, 10, 80, 30);
            ctx.fillStyle = "#069";
            ctx.fillText("my-site probe", 12, 32);
        },
        width: 200, // optional
        height: 50, // optional
    },
});
```

The hash is sent as a top-level `canvas_probe` field on `POST /thumbmark`, never inside `components`. The server stores it and, only if the operator enables `NAZR_CANVAS_PROBE_SCORING`, compares it with the visitor's cohort to raise `canvas_probe_anomaly`. See [signals.md](../../docs/signals.md#consumer-canvas-probe-and-the-entropy-report).

**Builder beware.**

- The probe contributes nothing to the thumbmark or visitor identity.
- It is only as private as the bundle. Anyone who loads the page can read the routine and replay its output; the UMD obfuscation only slows that down.
- A low-entropy routine (`too_low`) barely distinguishes visitors. A randomized one (`too_unique`) is useless as a consistency check and will produce noise.
- Keep `NAZR_CANVAS_PROBE_SCORING` off until the entropy report (`GET /admin/keys/{id}/canvas-probe`) reads `ok`.

Caching caveat: when `cache_api_call` is on and a cached or in-flight API response short-circuits the request, a probe passed on that call is not sent.

## Declared bots

Some automated clients name themselves in their user agent: search and AI
crawlers, assistants that fetch a page for a person, agents that drive a
browser, and headless Chrome. The package exports upstream's classifier for
them. It reads a string and makes no request, so it gives the same answer in
the browser and in Node.

```ts
import { classifyUserAgent, declaredBotSignals } from "@nazr/thumbmark";

classifyUserAgent(navigator.userAgent);
// null, or { name: "claude-agent", operator: "anthropic", kind: "agent" }

declaredBotSignals(navigator.userAgent);
// { declared_bot, declared_bot_name, declared_bot_operator, declared_bot_kind }
```

`kind` is one of `crawler`, `fetcher`, `agent` and `automation`. The types
`DeclaredBot`, `DeclaredBotKind` and `DeclaredBotSignals` are exported too.

`getThumbmark` puts the four `declared_bot*` keys into `info.signals` only when
the API gave no `info`: with no `api_key` and no `simple_request`, or when the
API call failed with an error other than `403`. `declared_bot` is `true`, `false`
or `null` (no user agent to read, for example when `system` is excluded); the
other three are strings, or `null` unless `declared_bot` is `true`. A call that
timed out gets no local signals.

- **A claim, not proof.** The user agent is chosen by the client. The keys say
  what the client claims to be, not what it is. A client that wants to hide
  declares nothing. Do not lower a risk score because of them.
- **Against a nazr server the keys appear only when the API call failed.** With
  an API response the client uses the server's `info` as it is, and a nazr
  server does not send these keys. A host that needs the answer calls
  `classifyUserAgent(navigator.userAgent)` itself.

## Builds

| File                    | Format                    | Readable       | Source map |
| ----------------------- | ------------------------- | -------------- | ---------- |
| `dist/thumbmark.esm.js` | ES module                 | yes, minified  | yes        |
| `dist/thumbmark.cjs`    | CommonJS                  | yes, minified  | yes        |
| `dist/thumbmark.umd.js` | UMD, global `ThumbmarkJS` | no, obfuscated | no         |

Bundlers resolve the ESM or CJS build through `exports`. The UMD build is the
drop-in `<script>` bundle served from CDNs, and it is obfuscated with
[javascript-obfuscator](https://github.com/javascript-obfuscator/javascript-obfuscator)
to resist analysis: rc4-encoded string array, mangled names, control-flow
flattening, light dead-code injection, self-defending code and a one-shot
debugger trap. It produces the same components and thumbmark as the ESM build,
runs under a `script-src 'self'` Content Security Policy, and is roughly 10x
larger gzipped. Options live in `scripts/obfuscate.mjs`; `e2e/obfuscated-umd.spec.ts`
checks equivalence, CSP and that literals are hidden.

Under a policy without `'unsafe-eval'` the debugger trap's one `Function` call is
blocked at load. The bundle catches the error and still computes the thumbmark,
and the browser raises one `script-src` violation per page load, which a host
that collects CSP reports will receive. This is accepted behaviour of the
obfuscator's `debugProtection` option, which stays on.

Component keys stay readable in the UMD build. The obfuscator will not move the
keys of an object whose values contain arrow functions, and the keys are sent in
plain JSON on every request regardless.

## Components

Upstream (13): `audio`, `canvas`, `fonts`, `hardware`, `locales`, `math`,
`permissions`, `plugins`, `screen`, `speech`, `system`, `webgl`, `webrtc`.

Added by nazr (5): `webgpu`, `clienthints`, `clientrects`, `mediaqueries`, `privacy`.
Each returns `null` when its API is unavailable, so the key is omitted, except `privacy`, which always returns an object.

## Differences from upstream

- `defaultOptions.logging` is `false`.
- Logging posts to `${api_endpoint}/log`; the beacon default is `${api_endpoint}/beacon`.
  Without `api_endpoint`, upstream's hosted defaults are used.
- The experimental payload fetch from `experimental.thumbmarkjs.com` is removed;
  `logThumbmarkData` sends `experimental: null`.
- Five new components (see above) and matching stabilization rules.
- Extra result types: `classification.private_relay`, `uniqueness.visitors_sharing`,
  `uniqueness.visitors_total`, `signals.ua_tls_mismatch`.
- Upstream's environment observations (from v1.13.0) are refused. The fork does
  not collect them and does not send an `observations` field to `/thumbmark` or
  to the log, and `ObservationsInterface` is not exported. A nazr server reads
  none of them, and one of upstream's probes adds advertising-named elements to
  the host page to detect a content blocker. `getApiPromise` keeps the fork's
  third parameter, the canvas probe hash.
- The logged options omit `metadata`, as upstream's do from v1.13.0, and also
  `canvas_probe` and `nonce`. `api_key` was already left out.
- Dependency versions are the repository's own. Upstream's `perf/` benchmark
  suite is not carried.
- `hash` is additionally exported from the package entry point.
- ESLint is replaced by Biome; the package manager is pnpm.
- The UMD build is obfuscated and ships without a source map (see Builds).

## Syncing with upstream

```bash
pnpm --filter @nazr/thumbmark upstream:diff [tag]
pnpm --filter @nazr/thumbmark upstream:range [old-tag] <new-tag>
```

`upstream:diff` prints a unified diff of upstream `src/` (default: the tag in
`UPSTREAM`) against this package: the fork's own changes. It leaves out the names
listed in [UPSTREAM.exclude](./UPSTREAM.exclude), which is the record of what the
fork adds to upstream and what it refuses from it, with the reason for each.

`upstream:range` shows what changed in upstream between two tags (the old tag
defaults to the one in `UPSTREAM`): the commits, any merge with a change of its
own, and the diff. It then builds both source trees, formatted by this
repository's Biome, checks that the old one still reproduces the fork's unchanged
files, and prints where the trees are, ready for `git merge-file`. Neither script
runs anything from the upstream clone.

A refused upstream change can merge without a conflict, so a sync is not done
when the conflicts are resolved. `scripts/upstream-refusals.test.ts` fails when a
refused change is back. The whole procedure, including what to do when a change
alters the thumbmark, is section 12 of the
[upstream sync design](../../docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md).

The package version takes a minor bump for a release with a client-side change of
the thumbmark and a patch bump otherwise.

## License

The package's `license` field is `GPL-3.0-only AND MIT`. Upstream-derived code
remains MIT, see [LICENSE.upstream](./LICENSE.upstream). The fork's own additions
and changes are under the repository's GPL-3.0, and the package as a whole is
distributed under it. [NOTICE](./NOTICE) lists which files are which.

The npm tarball contains `LICENSE` (the GPL-3.0 text), `LICENSE.upstream`,
`NOTICE`, `UPSTREAM`, this README, `dist/` and `src/` without the unit tests.
`LICENSE` is not checked in here: the `prepack` script (`scripts/prepack.mjs`)
copies it from the repository root, so there is one copy of the text in the
repository. The same script stops `npm pack`, `pnpm pack` and both `publish`
commands when `LICENSE.upstream`, `NOTICE`, `UPSTREAM`, this README or a built
file is missing. The bundles in `dist/` carry no licence header of their own.

`dist/thumbmark.umd.js` also holds helper code that javascript-obfuscator
(BSD-2-Clause) writes into the file it obfuscates. `NOTICE` section 4 reproduces
that licence text.
