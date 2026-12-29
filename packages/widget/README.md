# @nazr/widget

The browser side of the nazr widget. A host page embeds the loader from the nazr origin:

```html
<script src="https://nazr.example/widget/v1/loader.js" data-api-key="nzr_..."></script>
```

The loader mounts a hidden, cross-origin iframe inside a closed shadow root and exposes
`window.__nazrWidget = { ready, nonce, token, state, reset }`. The nonce is the server-issued challenge
id, set asynchronously: `await window.__nazrWidget.ready` (it resolves with `{ nonce }`) before
reading it. `data-nonce` is ignored with a console warning. The frame computes a thumbmark with
`@nazr/thumbmark`, solves the proof-of-work in a worker and POSTs
`{ challenge, pow, components, clientHash, ticket? }` to `/widget/report` on the nazr origin; on a
`pass` the server answers with a signed token that names the device.

When the script tag sits inside a `<form>`, the loader keeps a hidden input (name `nazr-token`, or
`data-response-field-name`) in sync with the token. `data-callback`, `data-error-callback` and
`data-expired-callback` name global functions called with the token, the failure reason, and
nothing. When a token expires the loader clears the input, calls the expired callback and calls
`reset()`, which fetches a fresh challenge and token.

`data-container` is a CSS selector for an element on the host page. When it resolves, the loader
mounts there (instead of under `<body>`) and asks the frame for the click-to-verify step, which
resizes the iframe to 300x65 and calls `data-interactive-callback` (no argument). The read-only
`window.__nazrWidget.state` is `pending`, `pass`, `interactive` (stays so after the token) or
`failed`; `reset()` collapses the frame and returns it to `pending`.

`data-form` is a CSS selector for the host `<form>` that receives the hidden token input. When it
resolves to a form it wins; otherwise the loader uses the form enclosing its own tag. Set it when a
framework injects the loader outside the form (for example `next/script`, which appends to `<body>`).

## Function-call API

A host that bundles its own code can call `getDeviceProof` instead of adding the script tag:

```ts
import { getDeviceProof } from "@nazr/widget";

const proof = await getDeviceProof({
  endpoint: "https://nazr.example",
  apiKey: "nzr_...",
  bind: hashOfRequestNonce,
});
// { fingerprint, visitorId?, token?, source: "frame" | "fallback" } or null
```

Each call mounts its own hidden frame, waits for one terminal message, removes the frame and
resolves once. It never rejects, and it shares no state with other calls, the loader or
`window.__nazrWidget`. Call it again for a fresh token.

- With a `token`, `fingerprint` and `visitorId` are the token's `fp` and `vid`.
- `source: "frame"` without a `token`: the server answered with a fingerprint but issued no token, so
  `fingerprint` is unverified.
- `source: "fallback"`: the frame gave no fingerprint (blocked, timed out, `invalid` or a network
  error) and the optional `fallback` function supplied one. It is a different value from the
  frame's for the same device. Without a `fallback`, or when it fails, the result is `null`.
- An `endpoint` that is not an http(s) URL, an empty `apiKey`, or no `document` resolves `null` at once,
  without calling the `fallback`. An unknown or revoked `apiKey` behaves like a blocked frame: the call
  waits the full `timeoutMs`, then uses the `fallback`.

Options:

- `bind`: 1 to 128 characters from `A-Z a-z 0-9 . _ ~ -`, signed into the token as its `bind` claim.
  It is visible in the frame URL, so send a hash of a per-request nonce, never a secret. An invalid
  value logs a console error and goes straight to the fallback.
- `timeoutMs`: the wait for the frame, 10000 by default, clamped to 1000..60000.
- `fallback`: `() => Promise<{ fingerprint, visitorId? } | null>`, called only when needed.
- `fallbackTimeoutMs`: the wait for the fallback, 5000 by default, clamped to 0..30000; `0` never
  calls it.

A host page with a Content Security Policy needs the nazr origin in `frame-src`. The module lives in
`src/module/` and imports nothing from the rest of the package.

## Build outputs

`pnpm --filter @nazr/widget build` writes `dist/`:

- `loader.js`: the loader, served at `/widget/v1/loader.js`.
- `frame.<hash>.js`: the frame bundle; `<hash>` is the first 8 hex digits of its SHA-256.
- `worker.<hash>.js`: the proof-of-work Web Worker, hashed the same way.
- `frame.html`: the frame page, a Go `html/template` with `{{.Bundle}}`, `{{.Worker}}`, `{{.Challenge}}`, `{{.PowBits}}`, `{{.Origin}}` and `{{.Ticket}}` placeholders. They become `data-worker`, `data-challenge`, `data-pow-bits`, `data-origin` and `data-ticket` on the bundle's script tag. `Ticket` is a boolean: `data-ticket` is `1` when the frame may store the continuity ticket and empty otherwise.
- `manifest.json`: `{"frame":"frame.<hash>.js","worker":"worker.<hash>.js"}`.

It also writes `lib/`, outside `dist/` so that the API server does not embed it: `index.js`, the
`getDeviceProof` ES module (not minified), and `index.d.ts`, its type declarations.

The API server (`apps/api`) embeds the files in `dist/`. It reads `manifest.json` to learn the bundle
names, renders `frame.html` with them as `Bundle` and `Worker`, and serves both under `/widget/v1/`.

## Protocols

Worker: the frame posts `{ id, bits }` (the challenge id and required leading zero bits); the
worker replies `{ counter }`, the smallest decimal counter for which `sha256(id + ":" + counter)`
has at least `bits` leading zero bits (`"0"` when `bits <= 0`).

Frame to parent (`postMessage`, targeted at `data-origin`, or `*` when absent):

- `{ type: "nazr:challenge", id }`: sent first, once the challenge id is decoded.
- `{ type: "nazr:interactive" }`: the frame is showing its click-to-verify box (see below). It comes before the terminal messages.
- `{ type: "nazr:token", token, fingerprint?, visitorId? }`: the server verdict was `pass` (or `interactive`, from the interactive step). `fingerprint` (32 lowercase hex digits) and `visitorId` (a 26-character ULID) come from the server's answer; one that is missing or malformed there is left out.
- `{ type: "nazr:error", reason, fingerprint? }`: `fingerprint` is present when the server answered the report with one, never with `invalid`; without a token it is unsigned. `inconclusive`, `pow_failed` or `invalid` relay the server verdict; `interactive_failed` only comes from the interactive step. `invalid` is also sent without a request when the challenge cannot be decoded. `network` covers a non-OK response, a failed fetch, an unparsable body, an unknown verdict, and a failed worker (no proof-of-work, so `network` is the closest reason in the contract).

Interactive step: when the report answers `inconclusive` with an `interactive` offer and the
frame URL carries `i=1` (the loader sets it when it has a visible container), the frame posts
`nazr:interactive`, renders a 300×65 box with one "Verify you are human" button, solves the
offer's harder proof-of-work while recording a trace summary of how the button was reached,
then POSTs `{ challenge, pow, trace, ticket? }` to `/widget/interact`. It relays `interactive` as
`nazr:token` and `interactive_failed` or `invalid` as `nazr:error` with that reason; anything
else is `network`. Without `i=1` the offer is ignored and the frame sends `inconclusive`.

Continuity ticket: when `data-ticket` is `1`, the frame keeps the `ticket` from the server's answer
in its own `localStorage` under `nazr:vt:<api key>` and sends it back as `ticket` in later report
and interact bodies. It is never posted to the parent. Where the browser denies storage, the frame
works without it.

The frame stays silent when the `k` query parameter or `data-challenge` is missing.

## Embedding and docs

The embedding guide, including the function-call API, the device identifiers, verifying the token, correlating the page call with `nonce` and what the server-side summary detects, is [docs/widget.md](../../docs/widget.md). Runnable host pages are `apps/demo/widget-host.html` (loader) and `apps/demo/device-proof.html` (`getDeviceProof`). The package is private. `apps/api` consumes `dist/`: its build step (`sync-widget`) copies `dist/` into the Go embed directory, and `NAZR_WIDGET_DIR` serves a directory from disk instead.
