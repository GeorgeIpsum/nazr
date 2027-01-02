# Widget embedding guide

The nazr widget is a small script you embed on your site. It loads a hidden cross-origin iframe from your nazr server, which computes a fingerprint in a browsing context your page's JavaScript cannot reach, solves a proof-of-work challenge and reports to nazr. If the visit looks clean, nazr signs a short-lived token. Your backend checks the token locally or through `POST /widget/v1/siteverify`. nazr also compares the report with the same visit's `POST /thumbmark` call, matched by a nonce you pass to both. Routes and fields are in [protocol.md](protocol.md#widget); variables are in [configuration.md](configuration.md).

The token is a verdict about the browser's connection and environment, and it names the device the frame saw: see [Device identifiers](#device-identifiers). It does not change the thumbmark, page visitor ids or the danger score.

A page can embed the widget with the loader script (next section) or call it as a function from its own bundle: see [Function-call API](#function-call-api).

## Embed

Put the loader tag inside the form you want to protect:

```html
<form method="post" action="/signup">
  <script src="https://nazr.example.com/widget/v1/loader.js" data-api-key="nzr_..."></script>
  <!-- your fields -->
</form>
```

| Attribute | Meaning |
|---|---|
| `data-api-key` | Required. The same public key you use for `/thumbmark`. It appears in the frame URL. nazr's own request log never records a query string; the value still reaches the browser's history and the logs of any proxy, load balancer or CDN in front of nazr |
| `data-response-field-name` | Name of the hidden input the loader fills with the token. Default `nazr-token` |
| `data-callback` | Name of a global function called with the token string when a token arrives |
| `data-error-callback` | Name of a global function called with a reason string when no token can be issued |
| `data-expired-callback` | Name of a global function called, without arguments, when the token expires |
| `data-container` | CSS selector of an element on your page. When it resolves, the loader mounts the widget there and enables the [interactive step](#interactive-step). Without it, or when the selector matches nothing or is invalid, the widget stays hidden |
| `data-form` | CSS selector of the `<form>` that receives the hidden token input. When it resolves to a form it wins; otherwise the loader uses the form enclosing its own tag. Needed when the loader tag is injected outside the form, for example by `next/script`, which appends it to `<body>` |
| `data-interactive-callback` | Name of a global function called, without arguments, when the frame shows its click-to-verify box |
| `data-nonce` | Ignored since Phase 2a. The loader logs a console warning. The nonce is now the server-issued challenge id |

- Load it as a classic script (not `type="module"`): the loader reads its own script tag synchronously.
- Place the loader tag before the host code that reads `window.__nazrWidget`, and do not mark it `async`: an async loader may run after your code, which then finds no widget. `defer` is fine only if the host code also runs after it.
- One widget per page. A second loader on the same page does nothing. The loader never throws and never breaks the host page; a missing key simply means no widget.
- The iframe sits in a closed shadow root. That deters casual inspection but is not a security boundary: the loader runs in your page's origin and a hostile page script can replace it. What is trustworthy is the frame, whose execution and report your page cannot touch.
- Callbacks are looked up on `window` by name when they fire, so define them before or after the loader runs. A callback that throws is logged and ignored.

### The `window.__nazrWidget` object

```ts
window.__nazrWidget = {
  ready: Promise<{ nonce: string }>,
  nonce?: string,
  token?: string,
  state: "pending" | "pass" | "interactive" | "failed",
  reset(): void,
};
```

| Member | Meaning |
|---|---|
| `ready` | Resolves with `{ nonce }` when the frame has decoded its challenge. It does not wait for the proof-of-work or the report. It always settles within 10 seconds: if no challenge arrives by then it resolves with `{ nonce: "" }` and the error callback gets `network` |
| `nonce` | The current challenge id. Set asynchronously, so it is `undefined` right after the loader runs: always `await ready` first. It changes on every `reset()` |
| `token` | The current token, or `undefined` before the first pass, after expiry and after `reset()` |
| `state` | Read-only. `pending` until the frame answers; `pass` after a `pass` token; `interactive` once the click-to-verify box is shown, and it stays `interactive` after the token that step earns; `failed` after an error, including the 10-second `ready` timeout. `interactive` alone means either "box shown, awaiting the click" or "token earned", so check `token` too |
| `reset()` | Clears the token and the hidden input, collapses the frame back to hidden, sets `state` to `pending` and reloads the frame, which fetches a fresh challenge and starts over |

When the loader did not run (blocked, failed to load, or no `data-api-key`), `window.__nazrWidget` is undefined.

### Hidden input and callbacks

When the loader script sits inside a `<form>`, the loader adds `<input type="hidden" name="nazr-token">` (or reuses an existing input with that name) and keeps it in sync with the token. Outside a form there is no input; `window.__nazrWidget.token` and the callbacks still work.

| Callback attribute | Called with | When |
|---|---|---|
| `data-callback` | the token | The server answered `pass`, or `interactive` after the click-to-verify step |
| `data-error-callback` | `inconclusive`, `pow_failed`, `invalid`, `interactive_failed` or `network` | No token. The first four relay the server verdict (`interactive_failed` only comes from the interactive step); `network` covers a failed request, an unparsable response or a failed worker |
| `data-interactive-callback` | nothing | The frame shows the click-to-verify box. Use it to scroll the box into view or show a hint |
| `data-expired-callback` | nothing | The token reached its `exp` |

When a token expires, the loader clears the hidden input, calls the expired callback and then calls `reset()` itself, so a long-lived page gets a fresh token without any host code. The refreshed token has a new `jti`.

### Host Content-Security-Policy

If your page sends a CSP, it must allow the nazr origin in `script-src` (the loader) and `frame-src` (the frame). The loader sizes the iframe with an inline `style` attribute; under a strict `style-src` without `'unsafe-inline'` that attribute is blocked, and the 0×0 iframe becomes a small bordered box in the page flow. The widget still works, but the box is visible. The frame itself runs the proof-of-work in a Web Worker served from the nazr origin, which the frame's own CSP (`worker-src 'self'`) allows.

## Function-call API

`getDeviceProof` runs the hidden frame as one function call. It needs no form, no script tag and no global object, and it returns the device's identifiers with the token.

```ts
import { getDeviceProof } from "@nazr/widget";

const proof = await getDeviceProof({
  endpoint: "https://nazr.example.com",
  apiKey: "nzr_...",
});
if (proof?.token) {
  // Send proof.token to your backend, which verifies it.
}
```

`@nazr/widget` is not published to a registry. Build it with `pnpm build --filter=@nazr/widget` and bundle `packages/widget/lib/index.js`, an ES module without imports, with its types in `lib/index.d.ts`.

```ts
interface DeviceProofOptions {
  endpoint: string;
  apiKey: string;
  bind?: string;
  timeoutMs?: number;
  fallback?: () => Promise<{ fingerprint: string; visitorId?: string } | null>;
  fallbackTimeoutMs?: number;
}

interface DeviceProof {
  fingerprint: string;
  visitorId?: string;
  token?: string;
  source: "frame" | "fallback";
}

function getDeviceProof(options: DeviceProofOptions): Promise<DeviceProof | null>;
```

| Option | Meaning |
|---|---|
| `endpoint` | Required. The nazr origin |
| `apiKey` | Required. The public `nzr_` key |
| `bind` | A value to sign into the token: see [Bind a token to your request](#bind-a-token-to-your-request) |
| `timeoutMs` | How long to wait for the frame. Default 10000, clamped to 1000 to 60000 |
| `fallback` | A function called only when the frame gives no fingerprint |
| `fallbackTimeoutMs` | How long to wait for the fallback. Default 5000, clamped to 0 to 30000. `0` never calls it |

| Outcome | Result |
|---|---|
| Token issued | `{ fingerprint, visitorId, token, source: "frame" }`. `fingerprint` and `visitorId` equal the token's `fp` and `vid`; `visitorId` is absent when the token has no `vid` |
| The server gave a fingerprint but no token, whatever the reason (`inconclusive` and `pow_failed` are the usual ones) | `{ fingerprint, source: "frame" }`. Unverified: nothing signs it |
| An error without a fingerprint (`invalid`, a failed request), or no answer within `timeoutMs` | The fallback's result with `source: "fallback"` and no token, or `null` when there is no fallback, or it throws, times out or gives no fingerprint |
| An invalid `bind` | One console error and no frame, then as the row above |
| An `endpoint` that is not an http(s) URL, an empty `apiKey`, or no `document` (server-side rendering) | `null` at once. The fallback is not called |

- It never throws and never rejects.
- It settles within `timeoutMs` plus `fallbackTimeoutMs`, 15 seconds by default. A blocked frame sends no message, so that case waits the full `timeoutMs` before the fallback. An unknown or revoked `apiKey` behaves the same way: nazr refuses the frame, and the call waits and then uses the fallback.
- To refresh a token, call it again. Each call mounts its own frame, removes it when done and gets a fresh challenge, so the new token has a new `jti` and can carry a new `bind`. The cost is one frame load, one fingerprint and one proof-of-work. Nothing refreshes by itself when a token expires.
- Calls share no state with each other, with the loader or with `window.__nazrWidget`.
- It is passive only. The [interactive step](#interactive-step) is not offered, so a visitor whom the step could rescue gets a fingerprint without a token. Use the loader with `data-container` for that step.

A runnable page is [`apps/demo/device-proof.html`](../apps/demo/device-proof.html) with [`src/device-proof.ts`](../apps/demo/src/device-proof.ts).

### Fallback examples

With the stock ThumbmarkJS client, pointed at nazr with `api_endpoint`:

```ts
import { getDeviceProof } from "@nazr/widget";
import { Thumbmark } from "@thumbmarkjs/thumbmarkjs";

const page = new Thumbmark({
  api_key: "nzr_...",
  api_endpoint: "https://nazr.example.com",
  logging: false,
});

const proof = await getDeviceProof({
  endpoint: "https://nazr.example.com",
  apiKey: "nzr_...",
  fallback: async () => {
    const { thumbmark, visitorId } = await page.get();
    return { fingerprint: thumbmark, visitorId };
  },
});
```

With `@nazr/thumbmark`:

```ts
import { getThumbmark } from "@nazr/thumbmark";
import { getDeviceProof } from "@nazr/widget";

const proof = await getDeviceProof({
  endpoint: "https://nazr.example.com",
  apiKey: "nzr_...",
  fallback: async () => {
    const { thumbmark, visitorId } = await getThumbmark({
      api_key: "nzr_...",
      api_endpoint: "https://nazr.example.com",
    });
    return { fingerprint: thumbmark, visitorId };
  },
});
```

A fallback fingerprint is a different value from `fp`, and a fallback `visitorId` is a page visitor id, not a `vid`. A device seen once through the fallback and later through the frame shows two fingerprints. Keep `source` with what you store, and do not compare values across sources.

### CSP for the function call

The host page needs the nazr origin in `frame-src`, and nothing else for the frame: the module is part of your bundle, so there is no `script-src` entry. A fallback that calls the nazr API also needs the origin in `connect-src`.

## Token lifecycle

1. **Challenge.** The frame document is served with a challenge minted by nazr: an HMAC-signed payload holding a ULID `id`, an expiry 10 minutes out, the required difficulty `bits` (`NAZR_POW_BITS`), the signing key id, the embedding origin read from the `Referer` header, the id of the API key the frame was served for and the host's [bound value](#bind-a-token-to-your-request) when there is one. The `id` is the nonce the loader exposes. A challenge is only redeemed under the key it was minted for; challenges minted before the key id was added are accepted without it for their 10-minute window.
2. **Proof-of-work.** A Web Worker finds the smallest decimal counter for which `sha256(id + ":" + counter)` has at least `bits` leading zero bits. With `NAZR_POW_BITS=0` any counter passes. The difficulty is the one in the signed challenge, so a client cannot lower it.
3. **Report.** The frame posts `{challenge, pow, components, clientHash}` to `POST /widget/report`. nazr verifies the challenge, checks the proof-of-work, classifies the frame's own request, stores the report and answers with a verdict. The body also carries the [continuity ticket](#the-continuity-ticket) when the frame has one.
4. **Token.** Only a `pass` carries a token, and so does an `interactive` verdict from the [interactive step](#interactive-step).

| Verdict | Meaning | Token |
|---|---|---|
| `pass` | Challenge and proof-of-work valid; the visit is not classified as a bot and its danger level is at most `NAZR_WIDGET_PASS_MAX_DANGER`, and the request passed the [edge check](protocol.md#connection-modes-and-fingerprint-capture), when one is configured | yes |
| `inconclusive` | Challenge and proof-of-work valid, but the classification is not clean (a bot, or a danger level above the limit). Automated browsers, where `navigator.webdriver` is true (Playwright, Selenium and the like), land here. So does a report from a request that fails the edge check, whatever its classification | no |
| `pow_failed` | The counter does not meet the difficulty | no |
| `invalid` | Malformed body, challenge with a bad MAC, unknown key or past its expiry, or a challenge id that was already reported | no |
| `interactive` | From `POST /widget/interact`: the visitor passed the click-to-verify step. See [Interactive step](#interactive-step) | yes |
| `interactive_failed` | From `POST /widget/interact`: a scoring rule fired on the interaction trace, or the request failed the edge check | no |

A challenge can be reported once. A second report for the same challenge is `invalid` and the first token stays valid. If the database is unavailable at report time, a would-be `pass` is downgraded to `inconclusive`: an outage never mints credentials.

### No verdict, no silence

A visit that earns no token still gets a fingerprint, so a host is not left with nothing. The report's answer carries `fingerprint`, the frame's [device hash](#device-identifiers), on every verdict except `invalid`:

| Verdict | In the answer |
|---|---|
| `pass`, `interactive` | `token` and `fingerprint`, plus `visitor_id` and `ticket` when a visitor was resolved |
| `inconclusive`, `pow_failed`, `interactive_failed` | `fingerprint` only (and the interactive offer, when there is one) |
| `invalid` | Neither |

Without a token the fingerprint is unsigned: a page script can change it before it reaches your backend. Use it as a hint, never as proof. `getDeviceProof` returns it with `source: "frame"` and no `token`. The script-tag loader does not expose it; its error callback gets the reason only.

A `pass` or `interactive` answer can lack its token when nazr could not sign one. The loader then reports `network`, and `getDeviceProof` returns the unverified fingerprint.

### What the token is

A bearer credential: anyone holding it can present it, once at siteverify, or until its `exp` to a backend that verifies offline. It is an ES256 JWS (`typ: JWT`) with these claims:

| Claim | Value |
|---|---|
| `iss` | `NAZR_WIDGET_ISSUER`, or `https://<Host>` of the request when empty. Set `NAZR_WIDGET_ISSUER` in production so `iss` does not depend on the `Host` header a request arrives with |
| `aud` | The id of the API key the widget was loaded with (the key's `id`, not the `nzr_` string) |
| `jti` | The challenge id. Single use at siteverify |
| `iat`, `exp` | Issue time and expiry, `NAZR_WIDGET_TOKEN_TTL` apart (default 5 minutes) |
| `hostname` | The embedding origin nazr observed from the frame's `Referer`, such as `https://example.com`. Empty when the host page sends `Referrer-Policy: no-referrer` or `same-origin`, which send no `Referer` to a cross-origin frame, so such a host cannot use the `hostname` check |
| `verdict` | `pass`, or `interactive` for a token earned through the interactive step |
| `fp` | The frame's device hash, 32 characters. In every new token |
| `vid` | The frame visitor id, 26 characters. Absent when nazr could not resolve a visitor, for example on a database error |
| `vsrc` | How `vid` was found: `ticket`, `fp` or `new`. Present with `vid` |
| `bind` | The host's [bound value](#bind-a-token-to-your-request). Present when the host supplied one |

The last four are optional: treat an absent claim as unknown, not as an error. [Device identifiers](#device-identifiers) describes `fp`, `vid` and `vsrc`. No claim carries an IP address, a user agent or raw components.

The token is bound to the key and to the observed origin and, when the host supplies one, to the host's bound value. It is not bound to an IP or a session. Tie it to a session with a [bound value](#bind-a-token-to-your-request), verify it in the same request that carries it, and pass `remoteip` to siteverify.

### Token size

A token is ASCII. A typical one, with a 43-character `bind`, is about 620 bytes. It is never longer than 1280 bytes, so a header, column or field that holds 1280 bytes holds every token.

The issuer and the embedding origin have no fixed length, so nazr enforces the ceiling when it signs. A token that would be longer is not issued: nazr logs the failure, and the answer has its verdict and fingerprint but no token. The report is already stored and its frame visitor resolved by then, so a frame visitor row remains although no token was issued. Keep `NAZR_WIDGET_ISSUER` short.

## Device identifiers

The token carries two identifiers, both computed by nazr from the frame's own report. A page script can neither choose nor alter them. As with any fingerprint, a client that speaks the protocol itself can report components that are not its own.

| | `fp` | `vid` |
|---|---|---|
| What it is | A hash of the frame's report: the device hash | The id of a frame visitor, per API key |
| Format | `^[0-9a-f]{32}$`: exactly 32 characters, lowercase hexadecimal | `^[0-9A-HJKMNP-TV-Z]{26}$`: exactly 26 characters, an uppercase ULID |
| Stable across | Sessions, browser restarts, private windows and networks, for one browser on one device | The same, and a change of `fp` when the frame has a [continuity ticket](#the-continuity-ticket) |
| Differs between | Browsers on the same device | API keys, and browsers on the same device |
| Use it as | Evidence from the current connection | The long-lived identifier |

### When `fp` changes

`fp` changes when anything it hashes changes:

- The browser version. The user agent string is hashed, so expect a change on a browser update.
- The operating system, the graphics driver or the hardware, when the change alters a collected component.
- The browser's TLS or HTTP/2 fingerprint.
- The time zone, the browser language, accessibility settings (contrast, reduced motion, inverted or forced colours), or an attached pointing device or display that changes what the browser reports.
- nazr's own configuration, when it alters what the server observes, such as `NAZR_TLS_MODE`, `NAZR_PROXY_PRESET` or `NAZR_PROXY_HASH_TLS`.

nazr has no measured change rate for `fp`. It never includes the client address, so a new network or a VPN does not change it by itself.

`fp` is not unique. Two identical devices with identical browsers can share one.

### How `vid` is resolved

nazr resolves a frame visitor only when it issues a token, in this order:

| `vsrc` | The visitor is |
|---|---|
| `ticket` | The one named by the frame's continuity ticket |
| `fp` | The one that most recently showed this `fp` under this key, within `NAZR_VISITOR_MATCH_WINDOW` (default 720h) |
| `new` | A new one |

- A `vid` can be shared. A match by `fp` is only as unique as `fp`, so an identical device without a ticket gets the `vid` of the first one. That visitor then gets a ticket for the same `vid`, so two identical devices that were matched once keep sharing it, later with `vsrc: "ticket"`, even after their `fp` values differ. No `vsrc` value proves that a `vid` belongs to one device.
- Frame visitors are separate from page visitors. A `vid` is never a page `visitorId`, and frame visitors do not count in `visitor_count` or the uniqueness score.
- Without a ticket, `vid` lasts as long as the same `fp` returns within the match window.
- A frame visitor not seen for `NAZR_VISITOR_MATCH_WINDOW` is deleted. A visitor that keeps returning loses each device hash it has not shown within that window, so it holds only the hashes of the last window.
- A frame visitor can also be deleted on request, by its `vid` or by an `fp` ([operations.md](operations.md#deleting-one-visitors-data)). What then happens to a token and a ticket that name it is under [After a visitor is deleted](#after-a-visitor-is-deleted).
- If the database fails while resolving, the token is issued without `vid` and `vsrc`.

### The continuity ticket

The ticket is what lets `vid` outlive a browser update. It is a small value signed by nazr that names the frame visitor. The frame gets a fresh one with each token that has a `vid`, keeps it in its own `localStorage` on nazr's origin and sends it with its next report. It is valid for `NAZR_VISITOR_MATCH_WINDOW`, under the same API key only. It is never posted to your page and never in the token, so a page script cannot read it. A ticket that is invalid or expired is ignored, and the visitor is resolved by `fp`.

Its limits:

- **It can be copied.** A ticket is as strong as a first-party cookie on nazr's origin. Someone who copies it out of a browser profile can carry the `vid` to another device. `fp` is evidence from the current connection; `vid` with `vsrc: "ticket"` is continuity. If the difference matters to you, look at both.
- **It keeps an earlier match.** A ticket names whichever visitor was found before it, also one found by `fp` alone. It continues a `vid` that two identical devices share; it does not separate them.
- **It needs storage.** Browsers partition third-party storage by embedding site, or block it. Where the frame cannot store a ticket, or has none for this site yet, the visitor is resolved by `fp`. In Chromium the frame's storage worked in a third-party context; other browsers have not been measured.
- **It depends on the signing key.** A ticket stops verifying 24 hours after the key that signed it retires (see [the trust boundary](#trust-boundary-and-deployment)). Visitors who return before then get a fresh ticket.

To turn tickets off, set `NAZR_WIDGET_VISITOR_TICKET=false`. nazr then issues and accepts none, the frame stores nothing, and `vid` is found by `fp` only.

### After a visitor is deleted

An operator can delete everything nazr stores about a frame visitor: the visitor, its device hashes and its reports ([operations.md](operations.md#deleting-one-visitors-data)). Neither a token nor a ticket is stored by nazr, so neither can be recalled.

- **A token already issued** keeps verifying offline against the JWKS, with its `fp` and `vid`, until its `exp`: at most `NAZR_WIDGET_TOKEN_TTL`, 5 minutes by default and never more than an hour. **Siteverify refuses it at once** with `invalid-token`, because its report row is gone. A token whose report was pruned by age is refused the same way. No revocation list exists; the exposure is bounded by the token lifetime.
- **An interactive offer** for a deleted report fails: `POST /widget/interact` finds no report to upgrade.
- **A token whose report stays while the page's event was deleted** verifies as before, with `correlation.matched: false`.
- **A ticket already issued** stays valid as a signature until it expires, `NAZR_VISITOR_MATCH_WINDOW` after it was issued. It names a visitor that no longer exists and is therefore ignored. The deleted `vid` stays inside that ticket, in the frame's storage on nazr's origin, until the next ticket replaces it. nazr cannot remove it, and it is never sent to your page.
- **The next report** from that browser gets a new frame visitor: a new `vid` with `vsrc: "new"`, and a new ticket. The `fp` is the same value as before, because it is computed from the browser. An id is never reused.

Deletion is not opt-out. The browser is recorded again from its next visit.

When a frame visitor is pruned by age and not deleted on request, its reports keep its `visitor_id` and `device_hash` until they are pruned themselves under `NAZR_EVENT_RETENTION`.

## Bind a token to your request

A bound value ties a token to one request or session of yours. nazr signs it into the token as the `bind` claim and does nothing else with it: it is not a lookup key and is compared with nothing.

Pass it as `bind` to `getDeviceProof`, or as the `b` parameter when you build the frame URL yourself (`/widget/v1/frame?k=<key>&b=<value>`). The script-tag loader has no attribute for it.

- **Format:** 1 to 128 characters from `A-Z a-z 0-9 . _ ~ -`, `^[A-Za-z0-9._~-]{1,128}$`.
- **What to put there:** a hash of a nonce that your backend issued for this request or session. Never a secret, and not the nonce itself. The value is in the frame URL. nazr's own request log never records a query string; the value still reaches the browser's history and the logs of any proxy, load balancer or CDN in front of nazr, the same exposure as the API key.
- **It cannot change later.** The value is part of the signed challenge. The report and interact bodies have no field for it, and the interactive step keeps it.
- **An invalid value is refused, not dropped.** The frame route answers `400` and serves no frame when `b` is empty, repeated or malformed, or when the URL's query string does not parse. The route sends no CORS headers, so a page script cannot read that status. `getDeviceProof` checks the value first: it logs a console error, loads no frame and uses the fallback.
- **It is unrelated to `data-nonce`**, which stays ignored, and to the challenge id that the loader exposes as `nonce`.

In the browser, with a `nonce` your backend issued:

```ts
const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(nonce));
const bind = btoa(String.fromCharCode(...new Uint8Array(digest)))
  .replaceAll("+", "-")
  .replaceAll("/", "_")
  .replaceAll("=", ""); // 43 characters

const proof = await getDeviceProof({
  endpoint: "https://nazr.example.com",
  apiKey: "nzr_...",
  bind,
});
```

On the backend, compute the value again from the nonce you issued and compare it with the claim:

```ts
import { createHash } from "node:crypto";

const expectedBind = createHash("sha256").update(nonce).digest("base64url");
```

## Verify the token on your backend

There are two ways. Both need the token from the form field (`nazr-token` by default), from your `data-callback` or from `getDeviceProof`. A backend that is not the embedding site should also read [Verify as a third party](#verify-as-a-third-party).

### Siteverify

`POST /widget/v1/siteverify` takes the key's verify secret. Each key has its own secret, printed once by `nazr keys create` (line 2 of the output) or returned as `secret` by `POST /admin/keys`. Rotate it with `nazr keys secret-rotate <id>` or `POST /admin/keys/{id}/secret`; the old secret stops working immediately. Keys created before Phase 2a have no secret and every siteverify with them is `invalid-secret` until you rotate one in.

```bash
curl -s https://nazr.example.com/widget/v1/siteverify \
  -H 'Content-Type: application/json' \
  -d '{"secret":"nzs_...","token":"<jws>","remoteip":"203.0.113.7"}'
```

```json
{
  "success": true,
  "challenge_ts": "2026-10-30T12:00:00Z",
  "hostname": "https://example.com",
  "verdict": "pass",
  "correlation": {
    "matched": true, "ip_match": true, "ja4_match": true, "ua_match": true,
    "page_thumbmark": "d23387a19642f11a9c62d69b1474241a",
    "page_visitor_id": "01M5J6QG9ZRXG7KFE55GTVZ6J3"
  },
  "classification": { "tor": false, "vpn": false, "bot": false, "datacenter": false, "private_relay": false, "danger_level": 0 },
  "signals": {},
  "fingerprint": "5f0c8e1b7a3d49260e9b4c7d1a2f8365",
  "visitor_id": "01M5K2T7Q4C8W3N6R9V0X1Y2ZB",
  "visitor_source": "ticket",
  "bind": "n4bQgYhMfWWaL-qgxVrQFaO_TxsrC4Is0V1sFbDwCgg",
  "error_codes": []
}
```

A token earned through the interactive step has `"verdict": "interactive"` and adds an `interaction` block; see [Interactive step](#interactive-step). `remoteip` is optional. Field details and statuses are in [protocol.md](protocol.md#post-widgetv1siteverify). Checks run in this order and the first failure wins:

| Result | HTTP | `error_codes` |
|---|---|---|
| Unknown or revoked secret | 401 | `invalid-secret` |
| Rate limit exceeded | 429 | none (`rate_limited` error, with `Retry-After`) |
| Malformed token, unknown `kid`, bad signature, or `aud` is not the secret's key | 200 | `invalid-token` |
| Past `exp` | 200 | `token-expired` |
| Token already verified | 200 | `replayed` |
| Valid, but `remoteip` differs from the frame's IP | 200 | `remoteip-mismatch` |

- An expired token is rejected before it is spent, so it cannot burn the row.
- `remoteip-mismatch` still returns `hostname`, `verdict`, `correlation`, `classification`, `signals` and the device fields with `success: false`, and the token is spent. Treat it as a failure.
- Siteverify shares the key's rate-limit bucket (`rate_limit_per_minute`) with page traffic, so budget for it. One client can exhaust that bucket for everyone: see [Rate limits and storage](#rate-limits-and-storage).
- A store failure before the token is spent answers 503 `store_unavailable`, and a retry with the same token works. `correlation` is absent when nazr could not compute it after spending the token; the rest of the answer is unaffected.
- On success and on `remoteip-mismatch`, `hostname` is always present (`""` when nazr did not observe the embedding origin) and `signals` is always an object (`{}` when empty).
- `fingerprint`, `visitor_id`, `visitor_source` and `bind` are the token's `fp`, `vid`, `vsrc` and `bind`. nazr reads them from the stored report, and they normally equal the claims. Each is absent when the report has none.
- `remoteip` is compared with the IP stored for the frame's request. Under `NAZR_STORE_IP=raw` that is the address itself; under `hash` nazr compares the salted identifier, so `NAZR_IP_HASH_SALT` must not change between report and verify. An unparseable `remoteip` never matches. IPv4-mapped IPv6 addresses are unmapped first.
- `correlation` is the Phase 1 comparison of the frame's report with the `/thumbmark` event carrying the same nonce. `matched: false` means no such event. A refreshed token (after expiry and `reset()`) has a new `jti`, so its `correlation` is `matched: false` unless the host sends `/thumbmark` again with the new `nonce`. Behind an edge that terminates TLS, `ja4_match` is unreliable: the report and the `/thumbmark` request can carry different edge JA4 values for one browser.

### When the page and the frame differ

The token and the siteverify device fields always describe the frame. They never carry anything from the page's `/thumbmark` call.

`fingerprint` is not expected to equal the page's thumbmark. The two contexts use different stabilization and differ on several components, so an honest visitor has two different values. nazr therefore reports no "mismatch" flag for them.

Siteverify gives you the pair instead. When `correlation.matched` is true, `correlation` also has `page_thumbmark` and `page_visitor_id`, the identifiers of the matched `/thumbmark` event, beside `ip_match`, `ja4_match` and `ua_match`. Both are absent without a match. To notice a page identifier that changes while the frame's stays the same, store the pair and compare it with the next one.

This is in siteverify and not in the token because the page's call can arrive after the token is signed. Offline verification gives no correlation.

### Verify locally

The public keys are at `GET /widget/v1/jwks.json`. Verifying locally needs no secret and no round trip, but it cannot detect replay: the token stays valid until `exp`. Use siteverify when single use matters.

The snippets below make every check listed in [Verify as a third party](#verify-as-a-third-party). For one site and one key, the lists have one entry each. Cache the JWKS (the response is `Cache-Control: public, max-age=3600`) and refetch it once when a token carries an unknown `kid`: `nazr signing rotate` publishes the new signing key at once but only starts signing with it about an hour later (62 minutes: the JWKS cache time plus two reload periods), and the previous key stays published for 24 hours after that.

Node, with `jose`:

```ts
import { createRemoteJWKSet, jwtVerify } from "jose";

const issuer = "https://nazr.example.com"; // NAZR_WIDGET_ISSUER
const keyIds = ["<your key id>"]; // the ids of the API keys you accept
const origins = ["https://example.com", "https://app.example.com"]; // the sites you accept
const verdicts = ["pass", "interactive"]; // drop "interactive" to accept only a passive pass

// createRemoteJWKSet caches the set and refetches on an unknown kid.
const jwks = createRemoteJWKSet(new URL("https://nazr.example.com/widget/v1/jwks.json"), {
  cacheMaxAge: 3_600_000,
});

export interface NazrDevice {
  fingerprint?: string;
  visitorId?: string;
  visitorSource?: string; // how visitorId was found: ticket, fp or new
}

function absentOr(format: RegExp, value: unknown): value is string | undefined {
  return value === undefined || (typeof value === "string" && format.test(value));
}

/** expectedBind is the value you bound the token to, or "" when you bind none. */
export async function verifyNazrToken(
  token: string,
  expectedBind: string,
): Promise<NazrDevice | null> {
  try {
    const { payload } = await jwtVerify(token, jwks, {
      algorithms: ["ES256"],
      issuer,
      audience: keyIds, // any one of them
      requiredClaims: ["exp"], // jwtVerify checks it
    });
    const { iat, hostname, verdict, bind = "", fp, vid, vsrc } = payload;
    if (iat === undefined || iat > Date.now() / 1000 + 30) return null;
    if (!origins.includes(hostname as string)) return null; // "" is never in the list
    if (!verdicts.includes(verdict as string)) return null;
    if (bind !== expectedBind) return null;
    if (!absentOr(/^[0-9a-f]{32}$/, fp)) return null;
    if (!absentOr(/^[0-9A-HJKMNP-TV-Z]{26}$/, vid)) return null;
    if (!absentOr(/^(ticket|fp|new)$/, vsrc)) return null;
    return { fingerprint: fp, visitorId: vid, visitorSource: vsrc };
  } catch {
    return null;
  }
}
```

Go, with `github.com/golang-jwt/jwt/v5` and a JWKS you fetched and cached (decode each key's `x` and `y` into an `*ecdsa.PublicKey` on P-256, keyed by `kid`):

```go
var (
	keyIDs   = []string{"<your key id>"}                                  // the ids of the API keys you accept
	origins  = []string{"https://example.com", "https://app.example.com"} // the sites you accept
	verdicts = []string{"pass", "interactive"}                            // drop "interactive" to accept only a passive pass

	fpFormat   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	vidFormat  = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	vsrcFormat = regexp.MustCompile(`^(ticket|fp|new)$`)
)

type nazrClaims struct {
	jwt.RegisteredClaims
	Hostname      string `json:"hostname"`
	Verdict       string `json:"verdict"`
	Fingerprint   string `json:"fp"`   // "" when absent
	VisitorID     string `json:"vid"`  // "" when absent
	VisitorSource string `json:"vsrc"` // how VisitorID was found: ticket, fp or new; "" when absent
	Bind          string `json:"bind"` // "" when absent
}

// verifyNazrToken checks a token offline. expectedBind is the value you bound
// the token to, or "" when you bind none.
func verifyNazrToken(tokenString, expectedBind string, keys map[string]*ecdsa.PublicKey) (*nazrClaims, error) {
	c := &nazrClaims{}
	_, err := jwt.ParseWithClaims(tokenString, c,
		func(t *jwt.Token) (any, error) {
			kid, _ := t.Header["kid"].(string)
			if k, ok := keys[kid]; ok {
				return k, nil
			}
			return nil, fmt.Errorf("unknown kid %q", kid) // refetch the JWKS once, then retry
		},
		jwt.WithValidMethods([]string{"ES256"}),
		jwt.WithIssuer("https://nazr.example.com"), // NAZR_WIDGET_ISSUER
		jwt.WithExpirationRequired(),
	)
	switch {
	case err != nil:
		return nil, err
	case len(c.Audience) != 1 || !slices.Contains(keyIDs, c.Audience[0]):
		return nil, errors.New("unexpected aud")
	case c.IssuedAt == nil || c.IssuedAt.After(time.Now().Add(30*time.Second)):
		return nil, errors.New("iat missing or in the future")
	case !slices.Contains(origins, c.Hostname): // "" is never in the list
		return nil, errors.New("unexpected hostname")
	case !slices.Contains(verdicts, c.Verdict):
		return nil, errors.New("unexpected verdict")
	case c.Bind != expectedBind:
		return nil, errors.New("unexpected bind")
	case c.Fingerprint != "" && !fpFormat.MatchString(c.Fingerprint):
		return nil, errors.New("malformed fp")
	case c.VisitorID != "" && !vidFormat.MatchString(c.VisitorID):
		return nil, errors.New("malformed vid")
	case c.VisitorSource != "" && !vsrcFormat.MatchString(c.VisitorSource):
		return nil, errors.New("unknown vsrc")
	}
	return c, nil
}
```

A token issued before the device claims existed has no `fp`, `vid`, `vsrc` or `bind`. It still verifies, with absent identifiers, when you expect no bound value.

### Verify as a third party

The token can be verified by a backend that is not the embedding site and never saw the browser's connection, such as a service behind the site's own backend. It needs the JWKS and three public values: the nazr issuer, the ids of the API keys it accepts and the origins it accepts. Nothing on this path needs a shared secret.

| Check | Rule |
|---|---|
| Signature | ES256, with the JWKS key that the header's `kid` names. Refuse any other `alg` |
| `iss` | Equal to the nazr issuer you expect |
| `aud` | In your list of API key ids |
| `exp` | Not passed |
| `iat` | Not in the future, beyond a small leeway for clock differences |
| `hostname` | Not empty, and in your list of origins. Compare the whole origin, with scheme and port |
| `verdict` | One you accept: `pass`, or also `interactive` |
| `bind` | Equal to the hash of your own request's nonce |
| `fp`, `vid` | Match their [formats](#device-identifiers) before you store or index them. Either can be absent |
| `vsrc` | `ticket`, `fp` or `new`, or absent. It does not prove that a `vid` belongs to one device: see [How `vid` is resolved](#how-vid-is-resolved) |

- **One key for several origins.** A key's `allowed_origins` can list several. `aud` is the same for all of them, and `hostname` tells them apart. A backend that serves several keys checks `aud` against a list too, as the snippets do.
- **`hostname` can be empty.** nazr reads it from the frame's `Referer`. A host page that sends `Referrer-Policy: no-referrer` or `same-origin` sends no `Referer` to a cross-origin frame and gets tokens with an empty `hostname`; reject them, and have the site change its policy.
- **`hostname` is what the browser reported.** Set `allowed_origins` on the key as well: browsers then refuse to show the frame on any other origin. A client that is not a browser can send any `Referer`.
- **Offline verification cannot detect a second use** of a token before its `exp`. `bind` stops a token from being replayed into another session, as long as each session has its own nonce. Single use needs siteverify, and siteverify needs the key's verify secret.
- **Rotation needs nothing special.** Cache the JWKS for an hour and refetch it once on an unknown `kid`.
- **A compromised signing key does.** Deleting the key in nazr does not reach a JWKS you already cached: you keep accepting tokens signed with it, forged ones included, until the cache expires, up to an hour. When the nazr operator reports a compromised key, drop the cached JWKS at once. See [the trust boundary](#trust-boundary-and-deployment).

## Interactive step

Some visitors are not bots but still do not pass on reputation alone: a VPN or datacenter exit, or a danger level above `NAZR_WIDGET_PASS_MAX_DANGER`. For them the frame can show a small click-to-verify box. A visitor who clicks it earns a token with the verdict `interactive`.

### When it runs

All of these must hold:

- The report was `inconclusive` and the classification is not a bot. Automated browsers (`navigator.webdriver`, headless user agents) are never offered the step.
- `NAZR_WIDGET_INTERACTIVE` is on (the default).
- The request passed the [edge check](protocol.md#connection-modes-and-fingerprint-capture), when one is configured.
- The host opted in with `data-container`, so the loader asked the frame for the step (`i=1` in the frame URL).

The server's offer is an `interactive` object in the report response: a second challenge for the same id at `NAZR_POW_BITS` plus `NAZR_WIDGET_INTERACTIVE_EXTRA_BITS` difficulty. Without `data-container` the offer is ignored and the widget behaves as in Phase 2a: the error callback gets `inconclusive`.

### Opt in from the host

```html
<div id="nazr-box"></div>
<form method="post" action="/signup">
  <script
    src="https://nazr.example.com/widget/v1/loader.js"
    data-api-key="nzr_..."
    data-container="#nazr-box"
    data-callback="onToken"
    data-interactive-callback="onBox"
  ></script>
</form>
```

The loader mounts the iframe inside `#nazr-box`. It stays 0x0 until the frame announces the step, then grows to 300x65 and `window.__nazrWidget.state` becomes `interactive`. The box holds one button, "Verify you are human". It reads "Verifying…" while the proof-of-work and the request finish, then "Verified ✓" or "Verification failed". The step needs no host styling, and the box keeps its size.

A runnable page is [`apps/demo/widget-host.html`](../apps/demo/widget-host.html) with [`src/widget-host.ts`](../apps/demo/src/widget-host.ts).

### What the frame sends

While the visitor reaches the button, the frame records a small trace, never raw coordinates: when the button was shown and clicked, whether the event was trusted, the input kind (`pointer` or `keyboard`), the pointer type, the number of pointer moves over its own box, path length, straightness and document visibility. It solves the harder proof-of-work while the visitor reads the box, then posts `{challenge, pow, trace}`, with its [continuity ticket](#the-continuity-ticket) if it has one, to `POST /widget/interact`. The server scores the trace against the [interaction rules](signals.md#interaction-rules).

### What `interactive` proves

The trace is self-reported: the frame produces it, and any client that speaks the protocol can post whatever trace it likes, against rules that are published. For such a client the real barriers are the passive classification (only a visitor not classified as a bot is offered the step) and the proof-of-work. What the trace does reject is a canned script that runs the frame's own code: a synthetic `click()`, a dispatched event, an instant click, a click in a hidden tab. It does not reject a driven browser. A real browser controlled through the browser's input channel (CDP or WebDriver input commands) produces trusted events, so a patient automation that moves the mouse over the box passes. The extra proof-of-work raises the cost per attempt, not the bar. With `NAZR_WIDGET_INTERACTIVE_EXTRA_BITS=0` it costs nothing beyond the passive proof-of-work (the challenge has the same id, so the passive counter satisfies it); use at least `1` in production.

Treat `interactive` as weaker than `pass`. Both are accepted for low-risk actions; for high-risk ones, require `pass` only or add your own checks. `straight_path` is advisory: the frame sees only moves over its own box, which is too short a window to fail someone on, so it is recorded in `interaction.signals` and never fails the attempt.

An abandoned interactive challenge is not cancelled. The offer stays redeemable by whoever holds it until the challenge `exp` (10 minutes from the frame load), and a redeemed offer cannot be redeemed twice. `reset()` loads a fresh frame with a fresh challenge but does not revoke the old one.

### After a failure

`interactive_failed` and `invalid` leave the box in its failed state ("Verification failed"); the frame also answers `invalid` on its own once the interactive challenge expires before the click. It times this from the offer's `ttl_ms` (the time left by nazr's clock), not from its own clock, so a visitor whose clock is wrong is not cut short, and it stops the interactive proof-of-work worker at that moment. Nothing retries by itself. Call `window.__nazrWidget.reset()` from `data-error-callback` (here `data-error-callback="onNazrError"`) to start a fresh passive run with a new challenge:

```js
function onNazrError(reason) {
  if (reason === "interactive_failed" || reason === "invalid") window.__nazrWidget.reset();
}
```

### Verify on the backend

Accept `pass`, and `interactive` if you want the step to unlock the action. In siteverify, `verdict` carries the token's verdict, and an `interaction` block is present when the report was upgraded:

```json
{
  "success": true,
  "challenge_ts": "2026-10-31T12:00:00Z",
  "hostname": "https://example.com",
  "verdict": "interactive",
  "classification": { "tor": false, "vpn": true, "bot": false, "datacenter": false, "private_relay": false, "danger_level": 3 },
  "signals": {},
  "interaction": {
    "input": "pointer",
    "pointer_type": "mouse",
    "trusted": true,
    "moves": 14,
    "path_px": 212.5,
    "straightness": 0.71,
    "elapsed_ms": 1840,
    "signals": {}
  },
  "fingerprint": "5f0c8e1b7a3d49260e9b4c7d1a2f8365",
  "visitor_id": "01M5K2T7Q4C8W3N6R9V0X1Y2ZB",
  "visitor_source": "fp",
  "error_codes": []
}
```

| Field | Meaning |
|---|---|
| `input` | `pointer` or `keyboard` |
| `pointer_type` | `mouse`, `touch`, `pen`, or `""` for keyboard |
| `trusted` | Every recorded event, the pointer moves and the activation, had `isTrusted` set |
| `moves`, `path_px`, `straightness` | Pointer moves over the box, path length in CSS pixels, and chord over path length (0 to 1) |
| `elapsed_ms` | Milliseconds between the button being shown and activated |
| `signals` | Only the interaction rules that fired, `{}` when none did. A passing token can carry `{"straight_path": true}`, which is advisory; see [signals.md](signals.md#interaction-rules) |

`interaction` is absent when the token came from a plain `pass`. The `jose` and `golang-jwt/jwt/v5` snippets above already accept both verdicts when verifying locally; local verification gives no `interaction` block.

## Correlate with the page call

Pass the widget's nonce to `@nazr/thumbmark` through the `nonce` option. The nonce is set asynchronously, so await `ready`; never read `window.__nazrWidget.nonce` synchronously:

```ts
import { getThumbmark } from "@nazr/thumbmark";

// undefined when the loader did not run; the page call still goes ahead.
const nonce = (await window.__nazrWidget?.ready)?.nonce;
const result = await getThumbmark({
  api_key: "nzr_...",
  api_endpoint: "https://nazr.example.com",
  ...(nonce ? { nonce } : {}),
  cache_api_call: false,
});
```

The optional chaining matters: an ad blocker, a CSP or a network error can stop the loader, and an unguarded `window.__nazrWidget.ready` would then throw and skip the page call. A page call without a nonce is simply uncorrelated.

`ready` always settles within 10 seconds. When the loader ran but the frame never delivered a challenge (it was blocked or failed to load), `ready` resolves with an empty `nonce` and the `data-error-callback` global gets `network`. The `nonce ? { nonce } : {}` guard above then sends the page call without a nonce, so it goes ahead uncorrelated.

`nonce` is sent as a top-level field of the `POST /thumbmark` body. It is never part of `components`, never in the hash, and not echoed in `options` or the response, so the thumbmark is unchanged. A runnable page is [`apps/demo/widget-host.html`](../apps/demo/widget-host.html) with [`src/widget-host.ts`](../apps/demo/src/widget-host.ts): it loads the widget inside a form with a `data-callback`, awaits `ready`, then calls `getThumbmark` with the nonce.

Set `cache_api_call: false` when you pass a nonce. By default the client caches the API call's promise; a cached promise sends no request, so the nonce would never reach the server and the page event would stay uncorrelated.

**Stock client caveat.** The stock `@thumbmarkjs/thumbmarkjs` client has no `nonce` option. A page using it still gets the widget report and token, but its `/thumbmark` events carry no nonce, so they can never be correlated. Use `@nazr/thumbmark` for correlation.

**Function-call API.** `getDeviceProof` returns no nonce. Its token's `jti` is the challenge id, so a page call that sends the `jti` as its `nonce` correlates; without one, `correlation` is `matched: false`.

## What the summary shows

`GET /admin/keys/{id}/widget` (admin token) summarises the key's reports and nonce-carrying `/thumbmark` events over the last 30 days; see [protocol.md](protocol.md#admin-api). A report matches the most recent `/thumbmark` event with the same key and nonce within 10 minutes, in either direction, so arrival order does not matter. The correlation verdict is computed when you read the summary and is advisory: it is not part of the danger score. The summary also counts the token outcomes: `pass`, `inconclusive`, `pow_failed`, `verified` (tokens spent at siteverify) and `replayed` (reports whose spent token was presented again). `interactive` and `interactive_failed` count reports upgraded by the interactive step; an upgraded report leaves the `inconclusive` count. `interaction_signals` breaks the `interactive_failed` reports down by the [interaction rules](signals.md#interaction-rules) that fired, for tuning; it is `{}` when there are none.

For a matched pair the summary compares the client IP hash, the raw JA4 string and the raw `User-Agent` string. `ja4_unknown` counts matched reports where either side has no JA4 (every request in `plain` mode). A nonce reused across many reports yields many rows, each matched independently.

It detects:

- a `/thumbmark` call carrying a nonce with no widget report within the window (the iframe was blocked or never ran, or the caller never loaded the page), shown as `events_unmatched`;
- a widget report with no page call carrying the same nonce (a stock client, a cached call, or a forged report), shown as `unmatched`;
- a page call routed through a different IP or TLS stack than the frame (replay of a captured body from a script, or a proxied page call), shown as `ip_mismatch`, `ja4_mismatch` or `ua_mismatch`. Behind an edge that terminates TLS, `ja4_mismatch` also counts real browsers; see [what changes for the signals](deploy-proxied.md#what-changes-for-the-signals).

It does not detect in-page JavaScript tampering that spoofs navigator, screen or WebGL values: that page call still shares the browser's IP, JA4 and UA with the frame. Detecting that needs a comparison of components that must be equal across the two contexts, and that subset is not yet known (the iframe legitimately differs on `clientrects`, viewport-sized values, `permissions` and blocked third-party storage). nazr stores the frame's components so the stable subset can be measured on real traffic.

A forged report can only attribute a fabricated fingerprint to a nonce the attacker chose; correlation then flags it as a mismatch against the real page event, or leaves it unmatched. But a forged report sent over the real browser's own connection, with the same nonce as its page call, correlates cleanly: same IP, JA4 and UA. The nonce is opaque and not a secret. The nonce is now a single-use, server-issued challenge id, so an attacker cannot pick it, but it is still not a secret from the page. The consistency verdict stays advisory and unscored.

## The stored thumbmark

The server computes a `thumbmark` for each widget report with the frame client's default stabilization (`private` and `iframe`), so it is comparable with the frame's `clientHash`, but it is still an analysis value and is not expected to equal the page's thumbmark. A report never creates or touches a page visitor. A report that earns a token resolves a frame visitor, which is separate: see [Device identifiers](#device-identifiers).

The device hash is a second hash of the same report, computed with `private`, `iframe` and `vpn`, which leaves out the client address. It is stored beside the thumbmark, never replaces it, and is what the token carries as `fp`.

## Trust boundary and deployment

- **Signing keys.** The server needs a signing key to serve frames, report and verify. `nazr serve` creates one on first start (guarded by a database advisory lock, so replicas do not race) and each replica reloads the set every 60 seconds. Rotate with `nazr signing rotate`, which prints `<kid> activates at <time>`; `nazr signing list` shows `KID`, `CREATED`, `ACTIVATES` and `RETIRED`. Rotation takes effect after about an hour (62 minutes: the JWKS cache time plus two reload periods, so every replica has loaded the key before it signs): the new key is in the JWKS from the start, so consumers that cache the JWKS hold it before its first token, while the old key keeps signing until then. The old key then retires and stays published in the JWKS and usable for challenges and verification for 24 hours, so tokens and open frames survive a rotation. Rotation is not a response to a compromised key, because the old key keeps signing for the publish window. For a compromised key, delete its row from `signing_keys` and restart: each replica reloads within a minute, the key is no longer found, and every token it signed fails `siteverify` with `invalid-token` at once. A backend that verifies offline with a cached JWKS keeps accepting that key's tokens until its cache expires, up to an hour, so tell those backends to drop their cache.
- **Plaintext in Postgres.** The signing keys' private halves and HMAC secrets are stored unencrypted in the database, alongside the API-key hashes. Whoever can read the database can mint tokens, challenges and continuity tickets. Restrict database access and backups accordingly. Verify secrets, by contrast, are stored as SHA-256 hashes.
- **The frame decides.** The verdict comes from the frame's own connection and the report it posts; the loader and your page only relay a token. A hostile page script can drop or replace the loader, but it cannot obtain a token for a visit the frame did not pass, and a token is single use at siteverify.

## Moving from Phase 1

| Phase 1 | Phase 2a |
|---|---|
| Loader generated a nonce or took `data-nonce` | `data-nonce` is ignored with a console warning. The nonce is the server's challenge id, set asynchronously: `await window.__nazrWidget.ready` |
| `window.__nazrWidget = { nonce, ready }` | `{ ready, nonce, token, reset }` |
| `POST /widget/report` body `{nonce, components, clientHash}`, answer `204` | Body `{challenge, pow, components, clientHash}`, answer `200 {verdict, token?}` |
| Frame URL `?k=&n=` | `n` is ignored; the frame carries a challenge and the CSP gains `worker-src 'self'` |
| Server thumbmark unfiltered | Default stabilization (`private`, `iframe`) |
| No host-side check | Verify the token with siteverify or the JWKS |
| A Phase 1 loader still in a browser cache (at most 300 s) | It gets the new frame, because the frame document is `no-store`. That frame earns a token the old loader ignores, and the page call carries the old loader's own nonce, so correlation is unmatched for at most 300 s |

The `/thumbmark` `nonce` field, the correlation summary, retention and the admin counts are unchanged. Remove any synchronous read of `window.__nazrWidget.nonce` from host code.

## Moving from Phase 2a to 2b

Phase 2b is additive. A host that changes nothing behaves as before.

| Phase 2a | Phase 2b |
|---|---|
| Token `verdict` is always `pass` | `pass` or `interactive`. A host that checks `verdict == "pass"` rejects interactive tokens, which is safe; add `interactive` to accept them |
| No interactive step | Opt in with `data-container`; without it nothing changes |
| `window.__nazrWidget` has `ready`, `nonce`, `token`, `reset` | Adds read-only `state` |
| Error callback reasons `inconclusive`, `pow_failed`, `invalid`, `network` | Adds `interactive_failed` |
| Siteverify has no `interaction` | Adds the optional `interaction` block |
| Summary counts `pass`, `inconclusive`, `pow_failed` | Adds `interactive` and `interactive_failed` |
| Challenge payload `{id, exp, bits, kid, origin}` | May carry `stage`, set to `interactive` on the second challenge |

## Moving to device proof

Device proof is additive. A host that changes nothing behaves as before.

| Before | With device proof |
|---|---|
| Token claims `iss`, `aud`, `jti`, `iat`, `exp`, `hostname`, `verdict` | Adds the optional `fp`, `vid`, `vsrc` and `bind`. Tokens without them still verify |
| Token length not stated | About 620 bytes is typical, and 1280 bytes is the maximum. Check any column or header limit you set |
| Report and interact answers `{verdict, token?, interactive?}` | Add `fingerprint`, `visitor_id` and `ticket` |
| Report and interact bodies | Accept an optional `ticket` |
| Frame URL `?k=` | Accepts an optional `b` |
| Challenge at most 768 bytes, payload `{id, exp, bits, kid, origin, key, stage?}` | At most 1024 bytes, and the payload may carry `bind` |
| Frame messages `nazr:token` and `nazr:error` | Add `fingerprint`, and `nazr:token` also `visitorId`. The loader ignores them |
| Siteverify has no device fields | Adds `fingerprint`, `visitor_id`, `visitor_source` and `bind`, and `page_thumbmark` and `page_visitor_id` in `correlation` |
| Loader script only | Adds `getDeviceProof`. The loader and `window.__nazrWidget` are unchanged |
| A report writes no visitor | A report that earns a token writes a frame visitor. Page visitors are untouched |

## Origin scoping

The frame document is served with `Content-Security-Policy: frame-ancestors` set to the key's `allowed_origins` (or `*` when the key has none), so only those origins can embed the widget. The report itself skips the key's origin check, because the frame posts from nazr's own origin, which is never in a key's list.

## Rate limits and storage

Reports and siteverify calls count against the key's `rate_limit_per_minute` together with `/thumbmark` calls. Each page view makes one of each of the first two, plus one siteverify per protected action, so budget accordingly. Each `getDeviceProof` call makes one report.

The budget is per key, not per visitor, and nazr has no limit per client address on these routes. The API key is public: it is in your page and in the frame's URL. One client that holds it can spend the whole budget of the key. Until the clock minute ends, every other visitor's `/thumbmark` call and report are answered 429, and so are your backend's siteverify calls, so a protected action cannot be verified during that time. Origin scoping does not prevent it, because a client outside a browser can send any `Origin`. Two mitigations exist today: a higher rate, and a per-address rate limit in front of nazr, at an edge or a firewall. A key's `rate_limit_per_minute` is set when the key is created and cannot be changed afterwards, so a higher rate means a new key, or a higher `NAZR_DEFAULT_RATE_LIMIT` for a key that has no rate of its own; it only raises what an attacker must send. Decide beforehand what your backend does when siteverify answers 429.

Reports are stored with the same privacy settings as events: `NAZR_STORE_IP` controls the raw address and `NAZR_STORE_COMPONENTS` whether the merged components are kept. They are pruned under `NAZR_EVENT_RETENTION`. A report also stores its device hash, frame visitor id and bound value. Frame visitors are pruned once they have not been seen for `NAZR_VISITOR_MATCH_WINDOW`; a report keeps the `visitor_id` and `device_hash` of a pruned frame visitor until the report itself is pruned.

## Serving the assets

The nazr binary embeds the built widget when its assets were synced before the Go build. `pnpm build` builds `@nazr/widget` and the API's build step (`sync-widget`) copies its `dist/` into the Go embed directory before `go build`. The release workflow does this; local builds of the image or binary must do it themselves first:

```bash
pnpm install && pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api sync-widget
# or: pnpm build --filter=@nazr/api, which builds the widget and runs the sync
```

Without it the widget routes return 404 while everything else works. When the widget build is missing, `sync-widget` clears the embed directory and warns, so a stale widget is never embedded.

To serve from disk instead, for development, set `NAZR_WIDGET_DIR`; nazr logs a warning at startup when that directory holds no widget. The directory also holds the proof-of-work worker bundle named in `manifest.json`. If no assets are present, the `GET /widget/v1/` asset routes (loader, frame, bundles) return 404 and the rest of the server is unaffected; `POST /widget/report`, `GET /widget/v1/jwks.json` and `POST /widget/v1/siteverify` always exist.
