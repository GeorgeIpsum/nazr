# Configuration

nazr is configured entirely through `NAZR_*` environment variables. Inspect the effective configuration, with secrets replaced by `<redacted>`:

```bash
nazr serve --print-config
```

Unset secrets print empty. The listing below is that output from an empty environment (`env -i PATH=$PATH HOME=$HOME nazr serve --print-config`), annotated. Durations use Go syntax (`720h`, `30m`); lists are comma separated; booleans are `true` or `false`. Invalid values (bad `NAZR_TLS_MODE`, `NAZR_STORE_IP`, a sample rate outside 0-1, an unknown `NAZR_ACCESS_LOG`, `NAZR_ACCESS_LOG_IP` or `NAZR_ACCESS_LOG_UA` value, a name in `NAZR_ACCESS_LOG_SKIP` that is not a route name, a non-positive body limit, ACME domains combined with inline PEM, `NAZR_POW_BITS` outside 0-32, a positive `NAZR_VISITOR_RETENTION` shorter than `NAZR_VISITOR_MATCH_WINDOW`, a `NAZR_WIDGET_TOKEN_TTL` not greater than 0 or above 1h, `NAZR_WIDGET_PASS_MAX_DANGER` outside 0-5, a negative `NAZR_WIDGET_INTERACTIVE_EXTRA_BITS`, `NAZR_POW_BITS` plus `NAZR_WIDGET_INTERACTIVE_EXTRA_BITS` above 32 while `NAZR_WIDGET_INTERACTIVE` is on, an unknown `NAZR_PROXY_PRESET`, a `NAZR_PROXY_SECRET` without `NAZR_PROXY_SECRET_HEADER` or the reverse, more than two secrets, a secret shorter than 16 characters, or a `NAZR_PROXY_SECRET_HEADER` that is not a valid HTTP header name or that nazr reads for another purpose) stop startup with an error.

Secrets (redacted in `--print-config` and in the debug log): `NAZR_DATABASE_URL`, `NAZR_REDIS_URL`, `NAZR_TLS_KEY_PEM`, `NAZR_MAXMIND_LICENSE_KEY`, `NAZR_ADMIN_TOKEN`, `NAZR_IP_HASH_SALT`, `NAZR_JA4DB_TOKEN`, `NAZR_PROXY_SECRET`.

Related: [protocol.md](protocol.md), [signals.md](signals.md), [deploy-proxied.md](deploy-proxied.md), [operations.md](operations.md).

## Core

| Variable | Type | Default | Meaning |
|---|---|---|---|
| `NAZR_DATABASE_URL` | string, secret | empty | PostgreSQL URL. Required by `serve`, `migrate` and `keys` |
| `NAZR_REDIS_URL` | string, secret | empty | Optional Redis URL. Enables a shared rate limiter and key cache across replicas; without it both are in-process. The Redis limiter needs Redis 7+. On Redis errors the limiter fails open (the request is allowed) and a warning is logged |
| `NAZR_LISTEN_ADDR` | string | `:443` | Public listener address |
| `NAZR_HTTP_ADDR` | string | `:80` | Plain-HTTP listener for ACME HTTP-01 and a 308 redirect to HTTPS. Used only when `NAZR_TLS_MODE=terminate`; set `off` to disable (an empty value means the default) |
| `NAZR_METRICS_ADDR` | string | `127.0.0.1:9090` | Prometheus `/metrics` listener; set `off` to disable (an empty value means the default). The metrics are listed in [operations.md](operations.md#metrics) |
| `NAZR_TLS_MODE` | `terminate`, `proxied`, `plain` | `terminate` | See [connection modes](protocol.md#connection-modes-and-fingerprint-capture) |
| `NAZR_TLS_CERT_PEM` | string | empty | Inline certificate chain (terminate mode). Set it together with `NAZR_TLS_KEY_PEM` or not at all; a half-set pair fails validation |
| `NAZR_TLS_KEY_PEM` | string, secret | empty | Inline private key. Inline PEM wins over files, files over ACME |
| `NAZR_TLS_CERT_FILE` | path | empty | Certificate file, reloaded on `SIGHUP` and every 12 hours. Set it together with `NAZR_TLS_KEY_FILE` or not at all; a half-set pair fails validation |
| `NAZR_TLS_KEY_FILE` | path | empty | Private key file |
| `NAZR_ACME_DOMAINS` | list | empty | Domains for automatic Let's Encrypt certificates. Cannot be combined with inline PEM |
| `NAZR_ACME_EMAIL` | string | empty | Contact address for the ACME account |
| `NAZR_ACME_DIR` | path | `<NAZR_DATA_DIR>/acme` when ACME is active | Certificate cache directory. Keep it on a persistent volume, or certificates are re-issued on restart |
| `NAZR_PROXY_PROTOCOL` | bool | `false` | Require a PROXY protocol v2 header on every connection to the public listener and take the client address from it. Enable it only when nothing but the load balancer can reach the listener: any peer can claim any address. See [PROXY protocol](protocol.md#proxy-protocol) |
| `NAZR_TRUSTED_PROXIES` | list of IPs or CIDRs | empty | Proxied mode: hops skipped when walking `NAZR_CLIENT_IP_HEADER` from the right. When non-empty it is also the list the connection's socket peer must be inside for a request's edge headers to be trusted; see [connection modes](protocol.md#connection-modes-and-fingerprint-capture). An entry that is neither an address nor a prefix matches no peer, and `serve` logs how many there are at start. Write IPv4 ranges as IPv4: an IPv4-mapped IPv6 entry such as `::ffff:10.0.0.0/104` also matches no peer, and the start-up line does not count it |
| `NAZR_CLIENT_IP_HEADER` | string | `x-forwarded-for` | Proxied mode: header carrying the client IP |
| `NAZR_JA4_HEADER` | string | `x-ja4` | Proxied mode: header carrying the JA4 computed by the edge. The value must be a JA4 and is lowercased; anything else is dropped. `off` disables the input. The name is used as written, as is that of `NAZR_CLIENT_IP_HEADER`: unlike the other header names below, neither is trimmed on load, so a name padded with spaces matches no header |
| `NAZR_PROXY_PRESET` | empty or `cloudfront` | empty | Proxied mode: supplies values for the proxied-mode variables that are absent or empty; see [Proxied-mode presets](#proxied-mode-presets). Changing it changes every thumbmark of the deployment; see [Continuity](deploy-proxied.md#continuity) |
| `NAZR_PROXY_SECRET_HEADER` | string | empty | Proxied mode: name of the request header in which the edge sends `NAZR_PROXY_SECRET`. Set it together with `NAZR_PROXY_SECRET` or not at all, in every mode; a half-set pair fails validation. Case does not matter. It must be a valid HTTP header name, so without spaces or a colon. It cannot be a header nazr reads for another purpose: `User-Agent`, `Accept`, `Accept-Encoding`, `Accept-Language`, any `Sec-CH-UA*` name, `Cookie`, `Referer`, `Host`, `Origin`, `Content-Type`, `Content-Length`, `X-API-Key`, `Authorization`, the `NAZR_CLIENT_IP_HEADER` header or a configured edge input header. With the `cloudfront` preset it cannot begin with `x-amz-` or `x-edge-` either, because that edge cannot add such a header. nazr removes the header from the request once it is checked, so its name never reaches `header.order`. In the other modes the check does not run, and the name of this header (never its value) can appear in `header.order` when a request carries it |
| `NAZR_PROXY_SECRET` | list of one or two strings, secret | empty | Proxied mode: the values accepted in `NAZR_PROXY_SECRET_HEADER`. A request must carry exactly one value of that header, equal to one of these, for its edge headers to be trusted. Each value has at least 16 characters. Two values let a rotation accept the old and the new one at once. A value cannot contain a comma, because the list is split on commas |
| `NAZR_JA3_HEADER` | string | empty | Proxied mode: header carrying the JA3 hash computed by the edge. Stored in `events.ja3_hash`, never a component. `off` disables the input |
| `NAZR_HEADER_ORDER_HEADER` | string | empty | Proxied mode: header carrying the viewer's header names in order, separated by colons. It is the source of `header.order`; when it is configured but not usable, `header.order` is the sorted header names. Its own name is always removed from the order nazr captures and from the sorted names. Without a preset, list the edge's other header names in `NAZR_PROXY_STRIP_HEADERS` (see that row). `off` disables the input. Changing it can change thumbmarks; see [Continuity](deploy-proxied.md#continuity) |
| `NAZR_HEADER_COUNT_HEADER` | string | empty | Proxied mode: header carrying the viewer's header count as a decimal integer. Used only to detect a truncated order: when the count is missing or differs from the number of names reported, the order is not used. Ignored without an order header. `off` disables the input. Changing it can change thumbmarks; see [Continuity](deploy-proxied.md#continuity) |
| `NAZR_CLIENT_ADDR_HEADER` | string | empty | Proxied mode: header carrying the viewer's address and port (`ip:port`). A valid value supplies the client address in preference to `NAZR_CLIENT_IP_HEADER`, and the client port. With an invalid value the connection address is used and `NAZR_CLIENT_IP_HEADER` is not consulted. `off` disables the input. The columns `events.client_port` and `widget_reports.client_port` have other sources too: the connection (or its PROXY protocol v2 header) in `terminate` and `plain` mode, and the socket peer for a request that fails the edge check. On any other proxied request without a valid value they are NULL |
| `NAZR_EDGE_TLS_HEADER` | string | empty | Proxied mode: header carrying the edge's description of the viewer's TLS session. Stored as sent in `events.edge_tls`, never a component. `off` disables the input |
| `NAZR_PROXY_STRIP_HEADERS` | list | empty | Proxied mode: header names the edge adds, removed from the header order nazr captures itself and from the sorted fallback, on trusted and untrusted requests alike. Case does not matter, and an entry with a trailing `*` matches every name that starts with it. It is never applied to an order the edge reported. The secret header's name is always removed, and so are the names in `NAZR_HEADER_ORDER_HEADER` and `NAZR_HEADER_COUNT_HEADER`. Without a preset, list the name of every other configured edge input header here (`NAZR_JA4_HEADER`, `NAZR_JA3_HEADER`, `NAZR_CLIENT_ADDR_HEADER`, `NAZR_EDGE_TLS_HEADER`); otherwise the sorted fallback, and so the thumbmark, depends on which of them arrived. Changing it can change thumbmarks; see [Continuity](deploy-proxied.md#continuity) |
| `NAZR_PROXY_HASH_TLS` | bool | `true` | Proxied mode: whether the edge's JA4 is the `tls` component and so part of the thumbmark. With `false` there is no `tls` component, but the JA4 is still stored on the event and the widget report and still used for classification. Changing it changes every thumbmark of the deployment; see [Continuity](deploy-proxied.md#continuity) |
| `NAZR_CORS_ORIGINS` | list | `*` | Global CORS origins; used for preflight and as the baseline on real requests |
| `NAZR_ADMIN_TOKEN` | string, secret | empty | Bearer token for `/admin/keys`. Admin routes return 404 when empty |
| `NAZR_DEFAULT_RATE_LIMIT` | int | `600` | Requests per minute per key (overridable per key), and per IP on `/beacon` |
| `NAZR_BODY_LIMIT` | int (bytes) | `262144` | Maximum request body size; larger bodies get 413 |
| `NAZR_CANVAS_PROBE_SCORING` | bool | `false` | Enable opt-in canvas-probe anomaly scoring (the `canvas_probe_anomaly` signal). Storage of the probe and the admin entropy report are unaffected by it; see [signals.md](signals.md#consumer-canvas-probe-and-the-entropy-report) |
| `NAZR_DATA_DIR` | path | `/data` | Cache for downloaded IP lists. Use a persistent volume |
| `NAZR_DEMO_DIR` | path | empty | Serve static files at `/demo/` when set |
| `NAZR_WIDGET_DIR` | path | empty (the embedded widget) | Serve the widget assets from this directory instead of the ones embedded in the binary, for development. The directory holds `loader.js`, `frame.html`, `manifest.json`, the frame bundle and the proof-of-work worker bundle, as built by `@nazr/widget`. See [widget.md](widget.md) |
| `NAZR_AUTO_MIGRATE` | bool | `true` | Apply database migrations on `serve` start. `nazr migrate` does it explicitly |
| `NAZR_LOG_LEVEL` | string | `info` | `debug`, `info`, `warn`, `error` |
| `NAZR_LOG_FORMAT` | `json`, `text` | `json` | Log encoding |
| `NAZR_ACCESS_LOG` | `all`, `errors`, `off` | `all` | The [request log](operations.md#logs): one line with the message `access` per request on the public listener, written to standard error with every other log line. `all` logs every request. `errors` logs only a status of 400 and above and aborted or panicked requests. `off` writes no line and installs no middleware. The line is written at `INFO`, or at `WARN` for a status of 500 and above, so `NAZR_LOG_LEVEL=warn` keeps only the 5xx lines |
| `NAZR_ACCESS_LOG_SKIP` | list of route names, or `none` | `healthz,readyz` | Routes that get no request log line, whatever their status. The names are the `route` label of `nazr_requests_total` (`thumbmark`, `preflight`, `widget_report`, `widget_interact`, `beacon`, `log`, `healthz`, `readyz`, `admin`, `widget_jwks`, `widget_siteverify`, `widget`, `demo`, `root`, `not_found`) and `unrouted`, the answers the router writes itself. `none` gives an empty list; an empty value means unset and gives the default |
| `NAZR_ACCESS_LOG_IP` | `none`, `hash`, `truncated`, `raw` | `hash` | The client address in the request log. `hash` writes `client_ip_hash`, the value stored in `events.ip_hash` and returned as `ip_identifier`; set `NAZR_IP_HASH_SALT` with it, because an unsalted hash of an IPv4 address can be reversed by hashing every address. `truncated` writes `client_ip` with the host part zeroed (the first 24 bits of IPv4, the first 48 of IPv6). `raw` writes the whole address. `none` writes nothing about the address. Independent of `NAZR_STORE_IP`: with `NAZR_STORE_IP=hash` and `raw` here, start-up logs a warning |
| `NAZR_ACCESS_LOG_UA` | `none`, `family`, `raw` | `family` | The user agent in the request log. `family` writes `ua_family` (`chrome`, `edge`, `opera`, `samsung`, `firefox`, `safari`, `curl`, `wget`, `python`, `go`, `node`, `okhttp` or `other`). `raw` writes `user_agent`, the header cut at 512 bytes |
| `NAZR_ACCESS_LOG_SAMPLE_RATE` | float 0-1 | `1` | The share of request log lines with a status below 400 that are written. A status of 400 and above, an aborted request and a panicked one are always written. A sampled line carries `sample_rate` |

## Proxied-mode presets

`NAZR_PROXY_PRESET` names a table of values for the proxied-mode variables:

- The preset supplies a value for each of its variables that is absent or empty. A variable set to a non-empty value overrides the preset.
- `off` (in any case) disables one input that the preset would supply. It works for `NAZR_JA4_HEADER`, `NAZR_JA3_HEADER`, `NAZR_HEADER_ORDER_HEADER`, `NAZR_HEADER_COUNT_HEADER`, `NAZR_CLIENT_ADDR_HEADER` and `NAZR_EDGE_TLS_HEADER`.
- The preset applies only when `NAZR_TLS_MODE=proxied`. In any other mode it is ignored, and `serve` logs `NAZR_PROXY_PRESET is ignored unless NAZR_TLS_MODE=proxied` at start.
- `nazr serve --print-config` shows the effective values, the preset's included.
- A preset sets no secret and no peer list. Configure `NAZR_PROXY_SECRET` with `NAZR_PROXY_SECRET_HEADER`, or `NAZR_TRUSTED_PROXIES`, or both yourself.

`cloudfront` is the only preset. It is provisional until it has been tested on a real distribution. Its `NAZR_PROXY_HASH_TLS=false` does not change in a later release; a deployment that wants the edge's JA4 in the thumbmark sets the variable to `true` itself.

| Variable | Value under `cloudfront` |
|---|---|
| `NAZR_JA4_HEADER` | `CloudFront-Viewer-JA4-Fingerprint` |
| `NAZR_JA3_HEADER` | `CloudFront-Viewer-JA3-Fingerprint` |
| `NAZR_HEADER_ORDER_HEADER` | `CloudFront-Viewer-Header-Order` |
| `NAZR_HEADER_COUNT_HEADER` | `CloudFront-Viewer-Header-Count` |
| `NAZR_CLIENT_ADDR_HEADER` | `CloudFront-Viewer-Address` |
| `NAZR_EDGE_TLS_HEADER` | `CloudFront-Viewer-TLS` |
| `NAZR_PROXY_STRIP_HEADERS` | the list below |
| `NAZR_PROXY_HASH_TLS` | `false` |

The strip list holds the names this edge adds and the name of each edge input header that is enabled. With no input overridden or switched off it is:

```text
x-forwarded-*,x-amzn-*,x-amz-cf-id,via,cloudfront-*,cloudfront-viewer-ja4-fingerprint,cloudfront-viewer-ja3-fingerprint,cloudfront-viewer-header-order,cloudfront-viewer-header-count,cloudfront-viewer-address,cloudfront-viewer-tls
```

An explicit `NAZR_PROXY_STRIP_HEADERS` replaces this list and does not extend it. To strip more names, copy the list and add to it.

## Intel

| Variable | Type | Default | Meaning |
|---|---|---|---|
| `NAZR_MAXMIND_ACCOUNT_ID` | string | empty | MaxMind account ID. Both this and the license key are required to download GeoLite2 |
| `NAZR_MAXMIND_LICENSE_KEY` | string, secret | empty | MaxMind license key |
| `NAZR_MAXMIND_EDITIONS` | list | `GeoLite2-City,GeoLite2-ASN` | Editions to download |
| `NAZR_APPLE_RELAY_URL` | URL | empty (built-in Apple URL) | Override the Private Relay CSV URL |
| `NAZR_TOR_EXIT_URL` | URL | empty (built-in Tor Project URL) | Override the Tor exit list URL |
| `NAZR_DATACENTER_URLS` | list of URLs | empty (built-in X4BNet `datacenter/ipv4.txt` and `datacenter/ipv6.txt`) | Replace the datacenter CIDR lists |
| `NAZR_VPN_URLS` | list of URLs | empty (built-in X4BNet `vpn/ipv4.txt` and `vpn/ipv6.txt`) | Replace the VPN CIDR lists |
| `NAZR_JA4DB_URL` | URL | empty | FoxIO JA4 database URL. Opt-in; the source is disabled when empty. Needs an account at ja4db.foxio.io |
| `NAZR_JA4DB_TOKEN` | string, secret | empty | Bearer token sent to `NAZR_JA4DB_URL` |
| `NAZR_LISTS_DISABLE` | list | empty | Source names or kinds to skip entirely; see [IP lists](signals.md#ip-lists) |
| `NAZR_UA_JA4_MIN_OBSERVATIONS` | int | `20` | Sightings before a locally observed UA family counts for a JA4. Raise it while `/beacon` is the only feed; see [signals.md](signals.md#ua_tls_mismatch-and-the-ja4-corpus) |
| `NAZR_COLLECT_SAMPLE_RATE` | float 0-1 | `0.01` | Fraction of requests without a JA4 that receive a `collect` directive |

## Identity and storage

| Variable | Type | Default | Meaning |
|---|---|---|---|
| `NAZR_VISITOR_MATCH_WINDOW` | duration | `720h` | How far back a thumbmark can be matched to an existing visitor. It is also how long a widget frame visitor and its continuity ticket are kept: frame visitors not seen within it are pruned. `0` does not keep them forever: tickets are expired when issued, in practice every token gets a new frame visitor, and each hourly prune deletes all frame visitors |
| `NAZR_STORE_IP` | `raw`, `hash` | `raw` | Store the client IP as is, or only its salted hash (events and widget reports) |
| `NAZR_IP_HASH_SALT` | string, secret | empty | Salt for `ip_identifier` (and stored hashes). Set it to a random value; changing it changes every identifier |
| `NAZR_STORE_COMPONENTS` | bool | `false` | Persist the full merged components with each event and each widget report |
| `NAZR_EVENT_RETENTION` | duration | `2160h` (90 days) | Events and widget reports older than this are pruned hourly; `0` keeps them forever |
| `NAZR_VISITOR_RETENTION` | duration | `0s` | A page visitor not seen for this long is deleted by the hourly retention job, and so is each of its thumbmark rows not seen for this long; `0` (or less) keeps them forever. A positive value must be at least `NAZR_VISITOR_MATCH_WINDOW`, or startup stops with an error. A visitor that returns after it gets a new `visitorId`. It deletes no event: events follow `NAZR_EVENT_RETENTION` only, so with `NAZR_EVENT_RETENTION=0` events keep the ids of pruned visitors forever, and `serve` logs a warning at start |
| `NAZR_LOG_RETENTION` | duration | `0s` | Enables storing `/log` bodies and sets their retention; `0` discards them. It is about the debug logs a client posts to `/log`, and has nothing to do with the request log (`NAZR_ACCESS_LOG`), which nazr does not store |

## Widget

| Variable | Type | Default | Meaning |
|---|---|---|---|
| `NAZR_POW_BITS` | int 0-32 | `18` | Leading zero bits of `sha256(id + ":" + counter)` the frame must find before it can get a token. Each extra bit doubles the expected work; 18 is a fraction of a second on a laptop. `0` disables proof-of-work (any counter passes), which tests use |
| `NAZR_WIDGET_TOKEN_TTL` | duration | `5m` | Lifetime of an issued token. Must be greater than 0 and at most `1h`: tokens must expire well inside the 24 h signing-key grace minus the 1 h JWKS cache. The loader also clamps its own expiry timer |
| `NAZR_WIDGET_ISSUER` | string | empty (`https://<Host>` of the request) | The token's `iss` claim. Set it in production: the default derives from the request `Host`. It is required when the `Host` seen by nazr is not the public name |
| `NAZR_WIDGET_PASS_MAX_DANGER` | int 0-5 | `2` | Highest classification danger level that still earns a token. Bots never pass, whatever their level. A visit above this level, but not a bot, is the one the interactive step can rescue |
| `NAZR_WIDGET_INTERACTIVE` | bool | `true` | Offer the click-to-verify [interactive step](widget.md#interactive-step) to a visit whose report is `inconclusive` and not classified as a bot (its danger level is above `NAZR_WIDGET_PASS_MAX_DANGER`). It also needs the host's `data-container`. `false` stops both the offer and the redemption on this instance: an offer made while it was on is answered `invalid`. Tokens already issued by any instance verify everywhere |
| `NAZR_WIDGET_INTERACTIVE_EXTRA_BITS` | int 0-32 | `4` | Proof-of-work bits added to `NAZR_POW_BITS` for the interactive challenge. While `NAZR_WIDGET_INTERACTIVE` is on, `NAZR_POW_BITS` plus this value must be at most 32, so a deployment with `NAZR_POW_BITS` above 28 must lower it or disable the step. A negative value, or a sum above 32 with the step on, stops startup. At `0` the interactive proof-of-work costs nothing beyond the passive one: the challenge has the same id, so the passive counter already satisfies it. Use at least `1` in production |
| `NAZR_WIDGET_VISITOR_TICKET` | bool | `true` | Issue and accept the widget's continuity ticket, which lets a frame visitor id survive a change of fingerprint. When `false` the frame stores nothing and the visitor id is found by fingerprint only |

Trust boundary: the signing keys' private halves and their HMAC secrets are stored in plaintext in Postgres, so anyone who can read the database can mint tokens. The server creates the first signing key on its first `serve`; see [the trust boundary](widget.md#trust-boundary-and-deployment). `NAZR_WIDGET_DIR` (in Core) also applies. How the widget works is in [widget.md](widget.md).

## Reference output

```text
NAZR_ACCESS_LOG=all
NAZR_ACCESS_LOG_IP=hash
NAZR_ACCESS_LOG_SAMPLE_RATE=1
NAZR_ACCESS_LOG_SKIP=healthz,readyz
NAZR_ACCESS_LOG_UA=family
NAZR_ACME_DIR=
NAZR_ACME_DOMAINS=
NAZR_ACME_EMAIL=
NAZR_ADMIN_TOKEN=
NAZR_APPLE_RELAY_URL=
NAZR_AUTO_MIGRATE=true
NAZR_BODY_LIMIT=262144
NAZR_CANVAS_PROBE_SCORING=false
NAZR_CLIENT_ADDR_HEADER=
NAZR_CLIENT_IP_HEADER=x-forwarded-for
NAZR_COLLECT_SAMPLE_RATE=0.01
NAZR_CORS_ORIGINS=*
NAZR_DATABASE_URL=
NAZR_DATACENTER_URLS=
NAZR_DATA_DIR=/data
NAZR_DEFAULT_RATE_LIMIT=600
NAZR_DEMO_DIR=
NAZR_EDGE_TLS_HEADER=
NAZR_EVENT_RETENTION=2160h0m0s
NAZR_HEADER_COUNT_HEADER=
NAZR_HEADER_ORDER_HEADER=
NAZR_HTTP_ADDR=:80
NAZR_IP_HASH_SALT=
NAZR_JA3_HEADER=
NAZR_JA4DB_TOKEN=
NAZR_JA4DB_URL=
NAZR_JA4_HEADER=x-ja4
NAZR_LISTEN_ADDR=:443
NAZR_LISTS_DISABLE=
NAZR_LOG_FORMAT=json
NAZR_LOG_LEVEL=info
NAZR_LOG_RETENTION=0s
NAZR_MAXMIND_ACCOUNT_ID=
NAZR_MAXMIND_EDITIONS=GeoLite2-City,GeoLite2-ASN
NAZR_MAXMIND_LICENSE_KEY=
NAZR_METRICS_ADDR=127.0.0.1:9090
NAZR_POW_BITS=18
NAZR_PROXY_HASH_TLS=true
NAZR_PROXY_PRESET=
NAZR_PROXY_PROTOCOL=false
NAZR_PROXY_SECRET=
NAZR_PROXY_SECRET_HEADER=
NAZR_PROXY_STRIP_HEADERS=
NAZR_REDIS_URL=
NAZR_STORE_COMPONENTS=false
NAZR_STORE_IP=raw
NAZR_TLS_CERT_FILE=
NAZR_TLS_CERT_PEM=
NAZR_TLS_KEY_FILE=
NAZR_TLS_KEY_PEM=
NAZR_TLS_MODE=terminate
NAZR_TOR_EXIT_URL=
NAZR_TRUSTED_PROXIES=
NAZR_UA_JA4_MIN_OBSERVATIONS=20
NAZR_VISITOR_MATCH_WINDOW=720h0m0s
NAZR_VISITOR_RETENTION=0s
NAZR_VPN_URLS=
NAZR_WIDGET_DIR=
NAZR_WIDGET_INTERACTIVE=true
NAZR_WIDGET_INTERACTIVE_EXTRA_BITS=4
NAZR_WIDGET_ISSUER=
NAZR_WIDGET_PASS_MAX_DANGER=2
NAZR_WIDGET_TOKEN_TTL=5m0s
NAZR_WIDGET_VISITOR_TICKET=true
```

## Subcommands

```bash
nazr serve [--print-config]   # run the server
nazr migrate                  # apply database migrations
nazr keys create --label site --origins https://example.com --rate 120
nazr keys list
nazr keys revoke <id>
nazr keys secret-rotate <id>  # new siteverify secret, printed once
nazr keys purge <key-id> [--delete-key] [--dry-run] [--json]
                              # delete all visitor data of one key
nazr visitors delete --key <key-id>
     (--visitor <id> | --thumbmark <hash> | --frame-visitor <id> | --device-hash <hash>)
     [--max-visitors <n>] [--follow-nonce] [--dry-run] [--json]
                              # delete everything stored about one visitor
nazr retention run [--dry-run]  # one run of the retention job, in the foreground
nazr signing rotate           # new widget signing key; prints "<kid> activates at <time>"
nazr signing list             # KID, CREATED, ACTIVATES, RETIRED
nazr lists refresh            # force-fetch all IP lists and print a table
nazr version
```

`signing rotate` takes effect after about an hour (62 minutes: the JWKS cache time plus two reload periods): the new key is published in the JWKS at once, so consumers fetch it during that time, while the old key keeps signing until then and stays valid for verification for the 24 h grace after. Rotation is not a compromise response, since the old key keeps signing for the publish window; for a compromised key, delete its row from `signing_keys` and restart (replicas reload within a minute and siteverify then refuses the tokens it signed). A backend that verifies offline accepts those tokens until its cached JWKS expires, up to an hour, so it should drop its cache; see [the trust boundary](widget.md#trust-boundary-and-deployment).

`visitors delete`, `keys purge` and `retention run` delete data and cannot be undone; each has `--dry-run`. How to use them is in [operations.md](operations.md#retention-and-deletion). In short:

- `visitors delete` takes exactly one selector. A value of `-` is read from standard input, so that the identifier is in no shell history or process list. It prints the count per table, the `linked` visitors and the deletion id, or with `--json` the object of the [admin route](protocol.md#deleting-a-visitors-data). Exit status: `0` done, also when nothing matched; `1` an error; `2` a usage error; `3` when the thumbmark or device hash selects more visitors than `--max-visitors` (default 1).
- `keys purge` keeps the key's row unless `--delete-key` is given, which is refused unless the key was revoked at least two minutes ago.
- `retention run` reads the retention variables (`NAZR_EVENT_RETENTION`, `NAZR_LOG_RETENTION`, `NAZR_VISITOR_MATCH_WINDOW`, `NAZR_VISITOR_RETENTION`) from its own environment and prints the count per table. It runs under the same lock as the server's hourly job and exits with status 1 when a server is pruning at that moment.
- The three take as long as the data needs, stop on an interrupt and can be run again. They refuse to run when the database schema is older than this release's migrations: run `nazr migrate` first.

`keys create` prints three lines: the API key, the siteverify secret and an `id  prefix  label` line. Only the first line is the API key, so scripts take it with `head -1`. Both secrets are shown once.
