# Device proof: identifiers in the widget token and a function-call API

Date: 2026-12-29
Status: implemented (released in v0.2.0). The reference is [widget.md](../../widget.md#device-identifiers).
Parent spec: [2026-10-21-nazr-design.md](2026-10-21-nazr-design.md)
Builds on: [2026-10-30-widget-phase2a-design.md](2026-10-30-widget-phase2a-design.md), [2026-10-31-widget-phase2b-design.md](2026-10-31-widget-phase2b-design.md)

## 1. Purpose

Today the widget token is a verdict. It says "this visit looked clean" and names no device. This change makes the token say which device it vouches for, so that a backend which never saw the browser's connection can take a device identifier from a signed claim instead of from what a page sent.

The motivating consumer is a service that tags the devices of a signed-in person. Its browser code calls a host-supplied function on page load:

```ts
() => Promise<{ fingerprint: string; visitorId?: string; token?: string } | null>
```

It attaches the result to its requests. Its server sits behind the application's own backend. Later it verifies `token` offline and reads the device identifier from the token.

## 2. Goals, non-goals, anti-goals

Goals:

1. The token carries signed identifiers computed from the frame's own report.
2. A host can bind a token to its own request with an opaque value that nazr signs and never interprets.
3. A function-call API returns `{ fingerprint, visitorId, token }` without a form, never throws, and settles within a stated time. Calling it again gives a fresh token.
4. A third party serving several embedding origins can verify a token offline with the JWKS alone.
5. When no token is issued, the function still returns an unverified fingerprint.
6. The new claims carry no IP address, no user agent and no raw components, and the token has a stated maximum size.

Non-goals:

- No change to the thumbmark hash, the stabilization rules, the classification rules or the danger score.
- No change to the behaviour of the script-tag loader, `window.__nazrWidget`, or any existing response field.
- The interactive (click-to-verify) step is not offered through the function-call API in this change. Hosts that want it keep using the script-tag loader.
- Publishing `@nazr/widget` to a registry. That waits for the licensing decision (section 12).

Anti-goals, which would make this a failure even if it works:

- A token whose identifier a page script could choose or alter.
- A frame visitor that inflates `visitor_count` or skews the uniqueness score of page visitors.
- A bound value that can be set or changed after the challenge is issued.
- A function that can throw into, or hang, the host page.

## 3. How it works today

- The frame document (`GET /widget/v1/frame?k=<key>`) is rendered with an HMAC-signed challenge: `{id, exp, bits, kid, origin, key, stage?}`. The challenge id is a ULID and becomes the token's `jti`.
- The frame computes a fingerprint, solves the proof-of-work and posts `{challenge, pow, components, clientHash}` to `POST /widget/report`. The server adds its own components (`tls`, `h2`, `header`, `ip`), filters with the frame's stabilization (`private`, `iframe`), hashes, and stores the result as `widget_reports.thumbmark`. No visitor is created or touched.
- A `pass` answer carries a token with `iss`, `aud`, `jti`, `iat`, `exp`, `hostname`, `verdict`. An `inconclusive` answer may carry an interactive offer, redeemed at `POST /widget/interact`.
- The frame posts `nazr:challenge`, `nazr:token`, `nazr:interactive` or `nazr:error` to its parent. The loader relays the token into a hidden input and `window.__nazrWidget`.
- `@nazr/widget` is private and builds three script bundles only. There is no importable module.

## 4. Approaches considered

### 4.1 Frame visitors and page visitors

| Option | Trade-off |
|---|---|
| **A. A separate namespace for frame visitors** (chosen by the owner) | The token's visitor id is not the page's `visitorId`. Page visitor counts and uniqueness are untouched. |
| B. Share the `visitors` table | Simpler, but the frame's thumbmark never equals the page's, so every device becomes two visitors and uniqueness skews. |
| C. Adopt the page's visitor through the nonce | One id, but it comes from the page's `/thumbmark` call, which the requirement rules out. |

### 4.2 The function-call module

| Option | Trade-off |
|---|---|
| **Thin module with an optional host fallback** (chosen by the owner) | The host bundle holds only message-passing code. The frame supplies the identifiers. A fully blocked frame yields the host's fallback, or `null`. |
| Thin module only | Smallest, but a blocked frame always yields `null`. |
| Module bundles `@nazr/thumbmark` | Survives a blocked frame, but ships the GPL fingerprinting code in the host bundle and returns a page identifier that never equals the token's. |

### 4.3 Order against Phase A

Device proof is built before Phase A (the owner's choice). This change takes migration `00006`. Phase A's plan and the public spec are amended to `00007` as the last task of this change (section 11).

## 5. Identifiers

### 5.1 `fp`: the frame device hash

The stored `widget_reports.thumbmark` cannot serve as the identifier. It hashes the server's `ip` component, which holds the client address, so it changes on every network change: Wi-Fi to mobile, a new lease, a VPN toggle. Only the `vpn` stabilization removes `ip`, and the frame's report uses `private` and `iframe`.

Decided by the owner: a second hash without the address.

- **What it is:** a second hash of the same frame report, computed with the stabilization `private`, `iframe` and `vpn`. The `vpn` rule already exists on both sides and removes exactly the `ip` component. No rule is added or changed, and `widget_reports.thumbmark` keeps its value and meaning. The new hash is stored in a new column, `widget_reports.device_hash`, and it is what the visitor tables key on.
- **Format:** exactly 32 characters, lowercase hexadecimal, `^[0-9a-f]{32}$`.
- **Stability:** the same across sessions, browser restarts, private windows and networks, for one browser on one device. It differs between browsers on the same device.
- **When it changes:** when a hashed component changes. The user agent string is hashed, so expect a change on each browser version update, roughly monthly for an evergreen browser. Also on an operating system, graphics driver or hardware change that alters a collected component, on a change of the browser's TLS or HTTP/2 fingerprint, on a change of the time zone, the browser language, accessibility settings (contrast, reduced motion, inverted or forced colours) or an attached pointing device or display that changes what the browser reports, and on a change in nazr's own configuration that alters the server components (the TLS mode, or the Phase A hashing switch). nazr has no measured change rate; the docs say so and do not invent a number.
- **Uniqueness:** two identical devices with identical browsers can share an `fp`.

The rejected alternative was to keep `fp` equal to the stored thumbmark and document it as a per-network value.

### 5.2 `vid`: the frame visitor id

- **What it is:** an id in a new namespace of frame visitors, per API key. It is never a page visitor id and never appears in `visitors`.
- **Format:** exactly 26 characters, a canonical uppercase ULID, `^[0-9A-HJKMNP-TV-Z]{26}$`.
- **Resolution, in order:**
  1. A valid **continuity ticket** from the frame's storage (section 5.3) naming a frame visitor that exists under this key.
  2. The most recent frame visitor under this key that showed this `fp` within `NAZR_VISITOR_MATCH_WINDOW` (default 720h).
  3. A new frame visitor.
- **`vsrc` claim:** says which of the three applied: `ticket`, `fp` or `new`.
- **When it is resolved:** only when a token is issued (a `pass` report, or a successful interactive upgrade). A report that earns no token writes no visitor row. This is the author's call: it keeps forged and inconclusive reports from growing the tables.
- **Stability:** the long-lived identifier. With a ticket it survives a change of `fp`. Without one it lasts as long as the same `fp` returns within the match window.

The client never names a visitor directly. The page-side rule "a `visitorId` in the body that exists under this key is adopted" is not carried over, because the token's `vid` is public to the page and would otherwise let any client claim any visitor.

### 5.3 The continuity ticket (included by the owner's decision)

Without a ticket, a frame visitor is found only by its `fp`, so `vid` would change every time `fp` does and would add nothing to `fp`. The ticket is what makes `vid` outlive a browser update.

- **Form:** `<payload>.<mac>`: base64url JSON `{vid, key, kid, exp}` and an HMAC-SHA256 under the signing key's HMAC secret. `exp` is the issue time plus `NAZR_VISITOR_MATCH_WINDOW`.
- **Domain separation:** the MAC input is the encoded payload prefixed with the fixed string `nazr-ticket-v1:`, so a ticket can never verify as a challenge. `ParseChallenge` also rejects a challenge with an empty `id`.
- **Issue:** returned in the report or interact response next to the token, as `ticket`. A fresh ticket is issued with every token.
- **Storage:** the frame keeps it in its own `localStorage`, on nazr's origin. It is sent back in the next report body as `ticket`, and in the interact body. It is never posted to the parent page and never placed in the token, so a page script cannot read it.
- **Verification:** MAC, expiry, and the key id must equal the request's key. Anything else is ignored silently and resolution falls through to the `fp` match.
- **Limits, to be documented plainly:**
  - A ticket is as strong as a first-party cookie on nazr's origin. Someone who copies it out of a browser profile can carry the `vid` to another device. `fp` is the evidence from the current connection; `vid` with `vsrc: "ticket"` is continuity. A consumer that cares should look at both.
  - Browsers partition or block third-party storage. Where the frame cannot store, resolution uses `fp` only.
  - A ticket signed by a retired signing key stops verifying 24 hours after rotation. Visitors who return within that time get a fresh ticket.
- **Switch:** `NAZR_WIDGET_VISITOR_TICKET`, default `true`. When `false`, no ticket is issued or accepted and the frame is told not to store one.

### 5.4 Storage

Migration `00006_device_proof.sql`:

- `widget_visitors (id char(26) primary key, api_key_id uuid references api_keys on delete cascade, first_seen, last_seen, token_count bigint)`.
- `widget_visitor_hashes (api_key_id, visitor_id references widget_visitors on delete cascade, device_hash, first_seen, last_seen, primary key (visitor_id, device_hash))`, with an index on `(api_key_id, device_hash, last_seen desc)`.
- `widget_reports` gains `device_hash text null`, `visitor_id char(26) null`, `visitor_source text null` and `bind text null`. They are not added to the positional column list in a way that breaks rows written before the migration: null reads as absent.

Rules:

- Resolution, the hash upsert and the write of `widget_reports.visitor_id` happen in one transaction, serialised per `(key, device_hash)` with an advisory lock, as `RecordVisit` does for page visitors.
- Nothing here reads or writes `visitors`, `visitor_thumbmarks`, `thumbmark_counts` or `api_keys.visitor_count`.
- Frame visitors whose `last_seen` is older than `NAZR_VISITOR_MATCH_WINDOW` are pruned. The retention job gains a query and a cutoff for this; today it prunes only events, widget reports and client logs. Their tickets have expired by then.
- If visitor resolution fails on a store error, the token is still issued, without `vid` and `vsrc`, and the failure is logged. Consumers must treat `vid` as optional.

## 6. The bound value

- **Input:** the frame URL takes an optional `b` parameter. Valid values are 1 to 128 characters from the URL unreserved set, `^[A-Za-z0-9._~-]{1,128}$`.
- **Invalid input:** a `b` that is present but invalid gets `400` and no frame. A silently dropped value would produce a token the consumer later rejects with no explanation.
- **Signing:** the value goes into the HMAC-signed challenge as `bind`, is copied into the interactive-stage challenge, is stored in `widget_reports.bind`, and is signed into the token as the `bind` claim. An absent `b` means no `bind` anywhere.
- **Immutability:** the report and interact bodies have no field that sets it. A `bind` key in either body is ignored. Changing it means changing the challenge payload, which breaks the MAC.
- **What nazr does with it:** nothing. It is never the challenge id, never a lookup key, never compared with anything.
- **What the docs tell the host:** put a hash of a per-request nonce there, never a secret. The value appears in the frame URL, so it reaches nazr's access logs and the browser's history, the same exposure as the API key.
- **Bounds:** the challenge length limit rises from 768 to 1024 bytes, in the parser and in the report and interact body checks, to hold a 128-character value.
- **Relation to `data-nonce`:** none. `data-nonce` stays ignored with its warning. The script-tag loader gets no `bind` attribute in this change.

## 7. Token and protocol changes

### 7.1 Claims

| Claim | Value | Present |
|---|---|---|
| `fp` | Section 5.1 | Every new token |
| `vid` | Section 5.2 | When resolution succeeded |
| `vsrc` | `ticket`, `fp` or `new` | With `vid` |
| `bind` | Section 6 | When the host supplied one |

- All four are optional when parsing. A token issued before this change, with none of them, still verifies at siteverify and with the documented offline snippets.
- `aud` stays the API key id. `iss`, `jti`, `iat`, `exp`, `hostname`, `verdict`, the ES256 algorithm, the header and the JWKS rotation rules are unchanged.
- No claim carries an IP address, a user agent or raw components.

### 7.2 Token size

The token is base64url ASCII. Before this change a typical token is about 440 bytes. After it:

| Case | Size |
|---|---|
| Typical: 24-byte issuer, 19-byte origin, 43-character `bind` | about 640 bytes |
| Issuer and origin at 64 bytes each, 128-character `bind` | about 860 bytes |

The issuer and the observed origin have no fixed length today, so the server enforces a hard ceiling: a token longer than **1280 bytes** is not issued, and the report is answered as if signing had failed (logged, no token). The docs state 1280 bytes as the maximum.

### 7.3 `POST /widget/report` and `POST /widget/interact`

- Request: optional `ticket` (string, at most 512 bytes). Unknown or invalid tickets are ignored.
- Response, new optional fields:
  - `fingerprint`: the report's `fp`. Present on `pass`, `inconclusive`, `pow_failed` and `interactive`. Absent on `invalid`. On verdicts without a token it is unsigned and therefore unverified.
  - `visitor_id`: with a token, when resolved.
  - `ticket`: with a token, when the switch is on.
- `POST /widget/interact` answers `fingerprint` from the stored report row.

### 7.4 Frame messages

- `nazr:token` gains `fingerprint` and optional `visitorId`.
- `nazr:error` gains optional `fingerprint`.
- The existing loader ignores the new fields, so its behaviour is unchanged.

### 7.5 Siteverify

New fields on success and on `remoteip-mismatch`, read from the report row:

- `fingerprint`, `visitor_id` (absent when unresolved), `visitor_source`, `bind` (absent when none).
- `correlation` gains `page_thumbmark` and `page_visitor_id`, taken from the matched `/thumbmark` event, present only when `matched` is true.

### 7.6 When the page and the frame differ

- The token always carries the frame's identifiers. It never carries anything from the page's `/thumbmark` call.
- The frame's `fp` is not expected to equal the page's thumbmark: the two contexts use different stabilization and legitimately differ on several components. A boolean "mismatch" would be true for every honest visitor, so none is added.
- What is exposed instead is the pair itself, in siteverify's `correlation`: `page_thumbmark` and `page_visitor_id` beside the existing `ip_match`, `ja4_match` and `ua_match`. A consumer that wants to notice a page identifier changing under a constant frame identifier can compare the pair with what it stored.
- This is a siteverify field and not a signed claim, because the page's call can arrive after the token is signed. Offline verification gives no correlation.

## 8. The function-call API

### 8.1 Shape

A new ES module in `@nazr/widget`:

```ts
export interface DeviceProofOptions {
  endpoint: string;            // the nazr origin, e.g. https://nazr.example.com
  apiKey: string;              // the public nzr_ key
  bind?: string;               // section 6
  timeoutMs?: number;          // default 10000, clamped to 1000..60000
  fallback?: () => Promise<{ fingerprint: string; visitorId?: string } | null>;
  fallbackTimeoutMs?: number;  // default 5000, clamped to 0..30000
}

export interface DeviceProof {
  fingerprint: string;
  visitorId?: string;
  token?: string;
  source: "frame" | "fallback";
}

export function getDeviceProof(options: DeviceProofOptions): Promise<DeviceProof | null>;
```

The result is assignable to the consumer's `{ fingerprint; visitorId?; token? } | null`. `source` is the author's addition: it tells the host whether `fingerprint` is the frame's value or the fallback's.

### 8.2 Behaviour

- Each call mounts its own hidden frame, waits for one terminal message, removes the frame and resolves once. Calls share no state with each other, with the script-tag loader or with `window.__nazrWidget`.
- **Refresh** is another call. It gets a fresh challenge and so a fresh token, and it can carry a new `bind`. The cost is one frame load, one fingerprint and one proof-of-work.
- **Never throws:** every path resolves. Bad options, a throwing fallback and a missing `document` resolve `null`.
- **Settles within** `timeoutMs + fallbackTimeoutMs`, 15 seconds by default.
- Messages are accepted only from the frame's own window and the endpoint's origin.

| Outcome | Result |
|---|---|
| Token issued | `{ fingerprint: fp, visitorId: vid, token, source: "frame" }`, equal to the token's claims |
| Report answered without a token (`inconclusive`, `pow_failed`) | `{ fingerprint: fp, source: "frame" }`, unverified |
| `invalid`, a network error, or no answer within `timeoutMs` | the fallback's result with `source: "fallback"`, or `null` when there is no fallback or it fails |
| Invalid `bind` | a console error, no frame is loaded, then as the row above |

- The fallback is called only when needed, so a page that gets a frame answer makes no extra request.
- The fallback's fingerprint is a different value from `fp`. The docs say so: a device seen through the fallback and later through the frame shows two fingerprints.
- The docs show a fallback built on the stock ThumbmarkJS client pointed at nazr with `api_endpoint`, and one built on `@nazr/thumbmark`.

### 8.3 Packaging

- Source in `packages/widget/src/module/`. It imports nothing from the loader, the frame, the proof-of-work code or `@nazr/thumbmark`, so that it can carry its own licence if the owner decides so (section 12). Shared helpers, if any, live in the module and are imported by the loader, not the other way round.
- The build writes an ES module and type declarations to a directory outside `dist/`, so that `sync-widget` does not copy it into the Go binary. `package.json` gains `exports`, and stays `private`.
- The script bundles (`loader.js`, frame, worker) keep their names and behaviour. The loader's existing tests pass unmodified.
- Host CSP: the nazr origin in `frame-src`. No `script-src` entry is needed, because the module is part of the host bundle.

## 9. Verification by a third party

To be written into `docs/widget.md` as its own section:

- **Checks, offline:** ES256 signature with a key from the JWKS, selected by `kid`; `iss` equal to the expected nazr issuer; `aud` in the verifier's list of key ids; `exp` not passed and `iat` not in the future beyond a small leeway; `hostname` non-empty and in the verifier's list of origins; `verdict` accepted; `bind` equal to the hash of the verifier's own request nonce; `fp` and `vid` matching their formats before they are stored or indexed.
- **One key, several origins:** yes. A key's `allowed_origins` may list several, `aud` is the same for all of them, and `hostname` tells them apart. A backend serving several keys checks `aud` against a list as well.
- **`hostname` caveats:** it is read from the frame's `Referer`. It is empty when the host page sends `Referrer-Policy: no-referrer`, and such a token must be rejected by a verifier that checks origins. Setting `allowed_origins` on the key makes the browser enforce the same list through `frame-ancestors`.
- **What offline verification cannot do:** detect a token used twice before `exp`. `bind` prevents replay into another session; single use still needs siteverify, which needs the key's verify secret. Nothing on the offline path needs a shared secret.
- **Rotation:** unchanged. Cache the JWKS for an hour and refetch once on an unknown `kid`.
- The Node (`jose`) and Go (`golang-jwt`) snippets are extended to the list-based checks.

## 10. Testing

Go:

- Claims: a token with the new claims signs and parses; a token without them parses; siteverify succeeds for a token and report row from before the migration.
- Challenge: one with `bind` round-trips; one without parses; a payload edited to change `bind` fails its MAC; a `bind` field in the report or interact body is ignored; the interactive offer carries the same `bind`; invalid `b` values get `400`; a 128-character value fits.
- Visitors: `new`, `fp` and `ticket` resolution; `fp` unchanged when only the client address changes, and `widget_reports.thumbmark` unchanged by this work; expiry of the match window; a ticket for another key, with a bad MAC or past `exp` is ignored; no row in `visitors`, `visitor_thumbmarks` or `thumbmark_counts` changes and `visitor_count` stays; no visitor row for `inconclusive`, `pow_failed`, `invalid` or a duplicate report; concurrent first reports of one `fp` yield one visitor; the switch off.
- Token size: an oversized issuer or origin yields no token.
- Siteverify: the new fields, and `correlation.page_*` when matched.

Widget (Vitest): the module's outcomes table, the timeout, a throwing fallback, messages from the wrong origin or window, frame removal, and that it never rejects. Frame: ticket storage, storage that throws, the new message fields. The loader's tests are untouched.

Demo e2e (Playwright), a new page and spec:

- A passing run returns a token; verified against the JWKS, its `fp`, `vid` and `bind` equal the function's result and the value sent.
- A second call returns a new `jti` with the same `fp` and `vid`.
- An automated browser (`navigator.webdriver`) returns a fingerprint, no token, `source: "frame"`.
- A blocked frame returns the fallback's result, and `null` without a fallback.
- Siteverify returns the same identifiers.

## 11. Documents and the Phase A amendment

- `docs/widget.md`: the identifiers (format, stability, change), the bound value, the function-call API, third-party verification, "no verdict, no silence", the token size, the ticket and its limits. The sentence "a report never creates or touches a visitor" becomes "never a page visitor".
- `docs/protocol.md`, `docs/configuration.md`, `packages/widget/README.md`, `CLAUDE.md`: the new fields, the new variable, the module.
- **Phase A:** its plan and the public JA4+ spec name migration `00006`. The last task of this change rewrites that to `00007` in both, updates the plan's parameter positions in `InsertWidgetReport` and its expected file list, and notes that device proof landed first. No private file is read or quoted.
- **Release order:** Phase A's ruling 8 says the Phase 0 release ships first and alone. Tagging and releasing are the owner's steps. The plan's first task records the commit it starts from and reports that the Phase 0 release must be tagged at that commit or an ancestor. No task creates a tag, a release or a push.

## 12. Licensing: for the owner to decide

Facts, not a recommendation:

- The repository is GPL-3.0. `packages/widget` has no licence file of its own. `packages/thumbmark` is upstream MIT with GPL-3.0 additions, and its `package.json` still says `MIT`, which is already an open decision.
- Commits to `packages/widget`, `packages/thumbmark` and `apps/api` are by the owner and by Dependabot only. No third-party contributor's consent would be needed to relicense the owner's own code.
- With the thin module, a consumer's bundle contains only the module: frame mounting and message passing. The frame, the proof-of-work worker and the fingerprinting code are served by the nazr server and run in a separate browsing context that the bundle reaches only through `postMessage`.

Options:

1. **A permissive licence for the module only.** Relicense `packages/widget/src/module/` (new files, written for this change) under MIT or Apache-2.0. Nothing else changes. Section 8.3 keeps the module free of imports from GPL files so that this is possible.
2. **Relicense more.** If a consumer should also bundle the fallback from `@nazr/thumbmark`, the fork's GPL additions would need a permissive licence or an exception. The alternative that needs no relicensing is the stock ThumbmarkJS client (MIT) as the fallback, which nazr supports by design.
3. **An exception or a separate licence for a named consumer**, leaving the public licence as it is.
4. **Leave everything GPL-3.0.** The consumer then needs its own view on whether a GPL module in a proprietary bundle is acceptable.

Whether loading a GPL frame from a server through `postMessage` puts any obligation on the embedding bundle is a legal question this document does not answer.

## 13. Left to the builder

- Names of Go functions, store methods and test files.
- The `localStorage` key for the ticket.
- Whether the module and the loader share a small frame-mounting helper, within section 8.3.
- The exact wording of the documentation.
