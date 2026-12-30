# Deploy behind a CDN (proxied mode)

This guide is for running nazr behind an edge that terminates TLS, such as a CDN with a load balancer behind it. The edge replaces the browser's connection with its own, so nazr runs with `NAZR_TLS_MODE=proxied` and reads what the edge reports in request headers. The examples use CloudFront and an application load balancer. For an edge without a preset, see [Other edges](#other-edges).

If you can choose, use the NLB passthrough design of [deploy-aws.md](deploy-aws.md). It is the one that gives the full signal set, and the only one its Terraform module builds.

In this guide the viewer is the browser, the edge is the CDN, and the origin is nazr with the balancer in front of it. Every variable is described in [configuration.md](configuration.md#core), and the exact rules for each header are in [protocol.md](protocol.md#connection-modes-and-fingerprint-capture).

**The `cloudfront` preset is provisional.** It is built from CloudFront's documentation and has not been tested on a real distribution. A corrective release may change how nazr handles the header order, and so change thumbmarks once more. These points are not confirmed yet:

- whether CloudFront replaces a `CloudFront-Viewer-*` header that a viewer sends itself;
- whether the reported header order and header count always agree, for example with cookies or repeated headers;
- whether one browser always shows the same JA4, and whether it is the value nazr computes in `terminate` mode;
- how `CloudFront-Viewer-Address` writes an IPv6 address (nazr accepts the three forms listed in [protocol.md](protocol.md#connection-modes-and-fingerprint-capture));
- whether every header that nazr fingerprints arrives unmodified;
- which header names CloudFront adds to an origin request. Its documentation confirms `X-Amz-Cf-Id`. It does not say whether CloudFront adds `Via`. The preset strips both.

## Cutover order

The edge must send the secret before nazr asks for it. If nazr starts first, every request is untrusted until the edge catches up: no widget token is issued, and thumbmarks are computed without the edge's headers. Work in this order:

1. Create [the origin request policy](#the-origin-request-policy) and attach it.
2. Add [the custom header with the secret](#the-origin-secret) at the edge, and wait until the change has reached every edge location.
3. Start nazr with [its settings](#nazrs-settings).
4. Run the checks of [the first hour](#the-first-hour).

If nazr already serves traffic behind this edge, the secret header's name can appear in `header.order`, and so change thumbmarks, between steps 2 and 3. In proxied mode nazr removes the name once `NAZR_PROXY_SECRET_HEADER` is set.

## What is lost

nazr never sees the viewer's TLS handshake or its HTTP/2 frames. These are absent:

- from the `tls` component: `tls.extensions`, `tls.ciphers`, `tls.groups`, `tls.sig_algs`, `tls.version`, `tls.sni`, `tls.alpn` and `tls.ja4_r`;
- the whole `h2` component and the stored `events.h2fp`;
- the `h2_automation` signal, which never fires.

No edge function recovers them. A CloudFront Function or a Lambda@Edge function gets the request and the same `CloudFront-Viewer-*` values, and nothing of the handshake or the HTTP/2 frames.

## nazr's settings

```text
NAZR_TLS_MODE=proxied
NAZR_LISTEN_ADDR=:8080
NAZR_HTTP_ADDR=off
NAZR_PROXY_PRESET=cloudfront
NAZR_PROXY_SECRET_HEADER=x-origin-verify
NAZR_PROXY_SECRET=<secret>
NAZR_TRUSTED_PROXIES=192.0.2.0/25,192.0.2.128/25
NAZR_WIDGET_ISSUER=https://nazr.example.com
```

The block holds only the settings that proxied mode needs. The rest of nazr's configuration is still required, for example `NAZR_DATABASE_URL`; see [configuration.md](configuration.md).

| Variable | Why |
|---|---|
| `NAZR_TLS_MODE` | `proxied` makes nazr read edge headers. The listener then speaks plain HTTP/1.1. **Changing the mode changes every thumbmark of the deployment**; see [Continuity](#continuity) |
| `NAZR_LISTEN_ADDR` | The default is `:443`, also in this mode. Set the port the balancer connects to |
| `NAZR_HTTP_ADDR` | The redirect listener runs only in `terminate` mode. `off` avoids a log line that says so |
| `NAZR_PROXY_PRESET` | `cloudfront` fills in the edge header names, the strip list and `NAZR_PROXY_HASH_TLS`; see [the preset's values](configuration.md#proxied-mode-presets). **Changing the preset changes every thumbmark of the deployment**; see [Continuity](#continuity) |
| `NAZR_PROXY_SECRET_HEADER`, `NAZR_PROXY_SECRET` | The header and the value that prove a request came through your edge; see [The origin secret](#the-origin-secret). Set both or neither: a half-set pair stops startup in every TLS mode |
| `NAZR_TRUSTED_PROXIES` | The subnets of the balancer, which is the peer that connects to nazr. Write IPv4 ranges as IPv4. An IPv4-mapped IPv6 entry such as `::ffff:192.0.2.0/121` matches no peer and gives no hint at start, so every request would be untrusted |
| `NAZR_WIDGET_ISSUER` | The public origin. Without it the issuer of a [widget token](widget.md#what-the-token-is) is taken from the `Host` header that reaches nazr |
| `NAZR_PROXY_HASH_TLS` | Not in the block, because the preset sets it to `false`: the edge's JA4 stays out of the thumbmark. No later release changes the preset's value. Set it to `true` only if you want the JA4 in the thumbmark. **Changing it changes every thumbmark of the deployment**; see [Continuity](#continuity) |

The preset sets no secret and no peer list. Check the effective values, with secrets redacted, before you start:

```bash
nazr serve --print-config
```

### How a request becomes trusted

nazr checks each request against what you configured:

| Configured | A request is trusted when |
|---|---|
| `NAZR_TRUSTED_PROXIES` and the secret | its socket peer is in the list and it carries the secret |
| Only the secret | it carries the secret |
| Only `NAZR_TRUSTED_PROXIES` | its socket peer is in the list |
| Neither | Nothing is checked. Edge headers are used, whoever sent them |

Configure both. The peer list alone proves only that a request came through the balancer, so anyone who can reach the balancer without the edge could forge every edge header.

With neither, `serve` logs this warning at start:

```text
proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES
```

When entries of `NAZR_TRUSTED_PROXIES` do not parse, it logs this one, with their number in `count`:

```text
NAZR_TRUSTED_PROXIES has entries that are not an address or a prefix; they match no peer
```

## The origin request policy

CloudFront sends its viewer headers to the origin only when an origin request policy asks for them. Create a custom policy with the header behaviour `allViewerAndWhitelistCloudFront` and these six headers:

| Header | nazr uses it for |
|---|---|
| `CloudFront-Viewer-JA4-Fingerprint` | Classification and `events.ja4` |
| `CloudFront-Viewer-JA3-Fingerprint` | `events.ja3_hash` |
| `CloudFront-Viewer-Header-Order` | `header.order`, part of the thumbmark |
| `CloudFront-Viewer-Header-Count` | Detecting a truncated order |
| `CloudFront-Viewer-Address` | The client address and port |
| `CloudFront-Viewer-TLS` | `events.edge_tls` |

Save this as `nazr-origin-request-policy.json`:

```json
{
  "Name": "nazr-viewer-and-edge-headers",
  "Comment": "All viewer headers plus the six edge headers nazr reads",
  "HeadersConfig": {
    "HeaderBehavior": "allViewerAndWhitelistCloudFront",
    "Headers": {
      "Quantity": 6,
      "Items": [
        "CloudFront-Viewer-JA4-Fingerprint",
        "CloudFront-Viewer-JA3-Fingerprint",
        "CloudFront-Viewer-Header-Order",
        "CloudFront-Viewer-Header-Count",
        "CloudFront-Viewer-Address",
        "CloudFront-Viewer-TLS"
      ]
    }
  },
  "CookiesConfig": { "CookieBehavior": "all" },
  "QueryStringsConfig": { "QueryStringBehavior": "all" }
}
```

```bash
aws cloudfront create-origin-request-policy \
  --origin-request-policy-config file://nazr-origin-request-policy.json
```

Attach it to the cache behaviour that serves nazr.

- **Why not `whitelist`.** With `whitelist` only the listed headers reach the origin. The viewer headers nazr needs would then share the policy's default quota of ten headers with the six above, and they do not fit.
- **Why not a managed policy.** `AllViewerAndCloudFrontHeaders-2022-06` lacks the JA3, JA4, header-order and header-count headers.
- **Query strings must pass.** The widget frame reads its API key and the bound value from the URL.

## What must reach the origin unmodified

The edge and the balancer must pass these through as the browser sent them:

| What | Why |
|---|---|
| `User-Agent`, `Accept`, `Accept-Encoding`, `Accept-Language` and the client hints (`Sec-CH-UA*`) | They are fingerprint inputs. A rewritten value changes the thumbmark |
| `x-api-key` | Authentication |
| `Origin` | The key's allowed origins, and CORS |
| `Referer` | The widget frame takes the embedding origin from it |
| `Content-Type` | nazr refuses a type it does not accept |
| `Host` | The widget token's issuer, when `NAZR_WIDGET_ISSUER` is not set |
| The `OPTIONS` method | nazr answers CORS preflights itself. Do not answer them at the edge |

The cache behaviour must allow `POST` and `OPTIONS`.

CloudFront rewrites `Accept-Encoding` when the cache policy enables compressed objects (Gzip or Brotli). Use a cache policy with both switched off, such as the managed `CachingDisabled`.

## The origin secret

The edge adds a header with a secret value to every request it sends to the origin. nazr trusts the edge headers of a request only when it carries exactly one such header with an accepted value.

1. Generate a value. It needs at least 16 characters and cannot contain a comma, because the variable is a comma-separated list:

   ```bash
   openssl rand -hex 32
   ```

2. Add it to the distribution's origin as a custom header, for example `x-origin-verify`. The name cannot begin with `x-amz-` or `x-edge-`, which CloudFront cannot add. It also cannot be a header nazr reads for another purpose; [configuration.md](configuration.md#core) has the list. nazr refuses to start with such a name.
3. Set the same name and value in `NAZR_PROXY_SECRET_HEADER` and `NAZR_PROXY_SECRET`. Keep the value in your secret store.

CloudFront overwrites a header of that name that a viewer sends, so a viewer cannot pass a guess through the edge.

nazr removes the header from the request once it is checked. In proxied mode the header never reaches a stored component or `header.order`, and its value never reaches a log line. `--print-config` shows the value as `<redacted>`.

Send the secret over HTTPS from the edge to the balancer. nazr has no TLS listener in this mode, so the hop from the balancer to nazr is plain HTTP and carries the secret unencrypted. Keep that hop inside a private network.

### Rotate the secret

nazr accepts one value or two, so that the old and the new one can be valid at once. It reads them at start, so each change needs a restart of every instance.

1. Set `NAZR_PROXY_SECRET=<old secret>,<new secret>` and restart every nazr instance.
2. Change the custom header at the edge to the new value. The edge always sends one value, never both.
3. Wait until the change has reached every edge location, and check that the `trusted="true"` rate holds; see [The first hour](#the-first-hour).

   ```bash
   aws cloudfront wait distribution-deployed --id <distribution id>
   ```

4. Set `NAZR_PROXY_SECRET=<new secret>` and restart every instance again.

If the edge switches before nazr knows the new value, every request becomes untrusted. The service stays up, but thumbmarks change, no widget token is issued, and every client that comes through the balancer shares its address, and so one rate limit on `/beacon` and `/log`.

## Reachability

Make the origin reachable only through the edge:

- Let the balancer accept connections only from the CDN's origin-facing addresses. For CloudFront, AWS maintains a managed prefix list you can use in a security group. Other CloudFront customers use the same addresses, so this does not replace the secret.
- Let nazr's port accept connections only from the balancer, and from the private callers of the next point.
- Give private backends and operators that call nazr directly, for `siteverify` or the admin routes, an allow rule of their own to nazr's port. The two rules above block them otherwise. Without such a rule they must call through the edge.

nazr does not refuse a request that fails the edge check. It serves it as untrusted:

- Its edge headers and `NAZR_CLIENT_IP_HEADER` are ignored.
- The client is the socket peer: the caller itself when it reaches nazr directly, the balancer when it comes through the balancer.
- The event or widget report it creates is stored with `edge_trusted = false`, so you can exclude the row.
- It never earns a [widget token](widget.md#token-lifecycle) and is never offered the interactive step. A report is `inconclusive` at best.

Some callers arrive this way by design and keep working: the balancer's health checks, backends that call `siteverify` without passing the edge, and admin calls on the private network. The last two need the allow rule above.

## Viewer-sent edge header names

A viewer can send a header named `CloudFront-Viewer-Address` itself. It is not confirmed that CloudFront replaces it, and nazr cannot tell a value the edge wrote from one the edge only forwarded. nazr drops an edge header that arrives twice, but that does not cover a single forwarded one.

Until this is tested, block at the edge's web firewall any viewer request that carries a header with one of the six names in [The origin request policy](#the-origin-request-policy). Whether your firewall can match on the presence of a header name is for you to confirm. Send a request with such a header after you add the rule, and check that it is blocked:

```bash
curl -s -o /dev/null -w '%{http_code}\n' \
  -H 'CloudFront-Viewer-Address: 203.0.113.7:46532' https://nazr.example.com/healthz
```

## Protocol settings

| Setting | Value | Why |
|---|---|---|
| Viewer protocol | Redirect HTTP to HTTPS | CloudFront sends the JA3 and JA4 headers only for HTTPS requests. nazr does not redirect in this mode |
| HTTP/3 on the distribution | Off | HTTP/3 in front of nazr is unsupported until live tests prove it. It is not confirmed that CloudFront sends a JA4 for HTTP/3 viewers. A browser that switches between HTTP/2 and HTTP/3 could then have a JA4 on some requests only |
| Protocol from the balancer to nazr | HTTP/1.1, without TLS | It is what the listener speaks in this mode |
| Health check | HTTP, `GET /healthz`, expect 200 | It needs no secret. `/healthz` says that the process is up; `/readyz` also checks the database |
| Caching | Disabled | Every answer on the dynamic routes belongs to one request: `/thumbmark`, `/beacon`, `/log`, `/widget/v1/frame`, `/widget/report`, `/widget/interact`, `/widget/v1/siteverify` and `/admin/*` |

A cache policy with a minimum TTL above 0 caches even an answer marked `no-store`, such as the widget frame. The managed `CachingDisabled` policy has all TTLs at 0. The widget's `loader.js` and its content-hashed bundles are the same for every viewer and may be cached in a behaviour of their own; see [the cache policy](protocol.md#cache-policy).

## No header editing at viewer-request

Do not attach a function to nazr's paths that adds, removes or rewrites request headers at viewer-request. That covers CloudFront Functions and Lambda@Edge. It is not tested whether such an edit changes the header order and count that CloudFront reports. If it does, `header.order` describes the function's output and not the browser.

## What changes for the signals

- **The JA4 is not in the thumbmark.** Under the preset nazr stores the edge's JA4 on the event and the widget report and uses it for classification, but the response has no `tls` component. A browser that resumes a TLS session can send a different handshake, so the edge's JA4 is not assumed to be one value per browser.
- **`correlation.ja4_match` is unreliable.** The widget report and the `/thumbmark` call can carry different JA4 values for one browser. Do not reject a visit in [siteverify](widget.md#siteverify) because it is `false`. The `ja4_mismatch` count of the admin summary is affected in the same way.
- **`ua_tls_mismatch` needs `NAZR_JA4DB_URL`.** nazr learns JA4 values from beacons and asks for one only when a request has no JA4. Behind an edge that always sends one, trusted requests are not asked, and a beacon that fails the edge check is not recorded, so little reaches that table. Rely on the external database for the signal. See [signals.md](signals.md#ua_tls_mismatch-and-the-ja4-corpus).

## Continuity

Three switches change every thumbmark of a deployment:

- `NAZR_TLS_MODE`;
- `NAZR_PROXY_PRESET`;
- `NAZR_PROXY_HASH_TLS`.

They also change every widget device hash (`fp`), because both hashes include the same `tls` and `header` components. Decide on them before you collect data you want to keep.

The server's part of the hash differs by mode:

| Component | `terminate`, HTTP/2 | `terminate`, HTTP/1.1 over TLS | `proxied`, `cloudfront` preset | `proxied`, no preset, only a JA4 header and a client-IP header | `plain` |
|---|---|---|---|---|---|
| `tls` | full | full | absent | only `ja4` | absent |
| `h2` | present | absent | absent | absent | absent |
| `header.order` | the browser's HTTP/2 order | sorted names | the order the edge reports | the proxy's HTTP/1.1 order, with the names it adds | the client's HTTP/1.1 order |
| `ip` | connection or PROXY protocol v2 | connection or PROXY protocol v2 | client-address header | walk of the client-IP header | connection or PROXY protocol v2 |

`ip` is in the thumbmark and never in `fp`. Under the preset, `header.order` is the sorted header names when the edge's report is not usable.

After such a change:

- **Page visitors.** A browser that still holds its visitor id in `localStorage` sends it and keeps its visitor, which gains a second thumbmark. Every other browser becomes a new visitor. The uniqueness score starts again for the new thumbmarks.
- **Widget visitors.** The visitor id in a widget token (`vid`) survives only where the frame still holds its [continuity ticket](widget.md#the-continuity-ticket). Every other frame becomes a new visitor. A backend that stores `fp` sees a new value for every device.

The settings that decide `header.order` change thumbmarks too: `NAZR_HEADER_ORDER_HEADER`, `NAZR_HEADER_COUNT_HEADER` and `NAZR_PROXY_STRIP_HEADERS`. Change them with the same care.

## The first hour

First send one `/thumbmark` request through the edge. In its response, `info.ip_address.ip_address` is your own address, `components.header.order` lists your browser's headers in lowercase and in the order the browser sent them, and under the preset `components` has no `tls`.

An alphabetical `header.order` is not a pass. It is the sorted fallback. On a trusted request it usually means that the order or count header is missing, or that the two disagree. `nazr_edge_header_order_total{source="edge"}` rises by one for each request whose reported order was used.

Then watch the counters. They are on the metrics listener, `127.0.0.1:9090` by default:

```bash
curl -s http://127.0.0.1:9090/metrics | grep -E '^nazr_(edge|fingerprint_parse_errors)'
```

| Metric | How to read it |
|---|---|
| `nazr_edge_requests_total{trusted}` | Watch the rate of `trusted="true"`. It drops when a secret rotation or an upgrade fails. `trusted="false"` is never zero, because health checks arrive without the secret. `trusted="unchecked"` means that no check is configured |
| `nazr_edge_header_order_total{source}` | `edge` is the order the edge reported, `fallback` the sorted names. Under the preset `sniffed` does not occur |
| `nazr_fingerprint_parse_errors_total{kind="edge_order"}` | Rises together with `fallback`: with an order header configured, every request that takes the fallback is counted here, also one that failed the edge check |
| `nazr_fingerprint_parse_errors_total`, kinds `edge_ja4`, `edge_ja3`, `edge_addr`, `edge_tls` | A value arrived but was malformed or repeated. A request that failed the edge check never moves these. A missing header is not counted |

Read `fallback` and `edge_order` beside `trusted`:

| You see | It means |
|---|---|
| `fallback` and `edge_order` rise, the `trusted="true"` rate holds | The order header does not reach nazr, usually because it is missing from the origin request policy, or the edge's count and order disagree |
| `fallback` and `edge_order` rise together with `trusted="false"` | Requests that failed the edge check. A caller that reaches the origin directly can cause this at will |
| `trusted="true"` drops and `trusted="false"` rises by as much | The secret or the peer list no longer matches the edge |

A missing `CloudFront-Viewer-Address` moves no counter. nazr then walks `NAZR_CLIENT_IP_HEADER`, and behind a CDN and a balancer that usually gives an address of the CDN. If many clients share a few addresses, check the origin request policy.

The stored rows show the same split:

```sql
SELECT edge_trusted, count(*) FROM events
WHERE created_at > now() - interval '1 hour' GROUP BY edge_trusted;
```

`edge_trusted` is NULL when no check is configured, and on rows from before the upgrade.

## Other edges

`cloudfront` is the only preset. For any other edge, leave `NAZR_PROXY_PRESET` empty and set the variables by hand:

```text
NAZR_TLS_MODE=proxied
NAZR_LISTEN_ADDR=:8080
NAZR_HTTP_ADDR=off
NAZR_PROXY_SECRET_HEADER=x-origin-verify
NAZR_PROXY_SECRET=<secret>
NAZR_TRUSTED_PROXIES=192.0.2.0/24
NAZR_JA4_HEADER=x-ja4
NAZR_CLIENT_ADDR_HEADER=x-client-addr
NAZR_HEADER_ORDER_HEADER=x-header-order
NAZR_PROXY_STRIP_HEADERS=x-forwarded-*,via,x-ja4,x-client-addr,x-header-order
NAZR_PROXY_HASH_TLS=false
```

As above, these are the proxied-mode settings only, and `NAZR_DATABASE_URL` and the rest are still required. Without `NAZR_LISTEN_ADDR` nazr listens on `:443`, where it speaks plain HTTP in this mode.

- **Set only what the edge supplies.** `NAZR_JA4_HEADER` has the default `x-ja4`, so set it to `off` when the edge sends no JA4. The accepted form of each value is in [protocol.md](protocol.md#connection-modes-and-fingerprint-capture). The edge must replace or remove any header of these names that a viewer sends.
- **List the names the edge adds in `NAZR_PROXY_STRIP_HEADERS`, the JA4, JA3, client address and edge TLS input headers included.** Without a preset nazr does not strip those by itself. The sorted fallback order, and so the thumbmark, would then depend on which of them arrived. Only the secret header's name and the names of the order and count headers are always stripped.
- **The client address needs its port.** Send `203.0.113.7:46532` or `[2001:db8::5]:46532`. An IPv6 address without brackets and without a port can be misread: `2001:db8::5:1234` is taken as the address `2001:db8::5` and the port 1234. If the edge cannot send a port, use `NAZR_CLIENT_IP_HEADER` instead.
- **Without an order header, `header.order` is the order of the edge's own request**, minus the strip list. It describes the browser only if the edge keeps the browser's order.
- **Decide on `NAZR_PROXY_HASH_TLS` before you start.** Without a preset it is `true`, so the edge's JA4 is in the thumbmark. Use `false` when the edge resumes TLS sessions and the JA4 can vary for one browser.
- **Write `NAZR_JA4_HEADER` and `NAZR_CLIENT_IP_HEADER` without surrounding spaces.** nazr uses these two names exactly as written. It trims the other header names.

### Try it locally

`deploy/compose/compose.proxied.yml` is a local stand-in for trying the settings, with `curl` in the role of the edge. It starts only with `NAZR_PROXY_SECRET` set. It publishes plain HTTP on port 8080 on all interfaces, so the origin is directly reachable and the secret crosses the hop unencrypted. If you put a real edge in front of it, restrict port 8080 to that edge.

Run this from the repository root. It needs `openssl` and `jq`:

```bash
export NAZR_PROXY_SECRET=$(openssl rand -hex 32) NAZR_CLIENT_ADDR_HEADER=x-client-addr
dc() { docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/compose.proxied.yml "$@"; }
dc up -d --build
for i in $(seq 30); do curl -sf http://localhost:8080/readyz && break; sleep 1; done
KEY=$(dc exec -T api /nazr keys create --label proxied | head -1)

post() {
  curl -s http://localhost:8080/thumbmark -H "x-api-key: $KEY" -H 'content-type: application/json' \
    -H 'x-client-addr: 198.51.100.10:46532' "$@" \
    --data-binary @apps/api/testdata/requests/stock-client-body.json | jq .info.ip_address.ip_address
}
post -H "x-origin-verify: $NAZR_PROXY_SECRET"
post
```

The first `post` carries the secret, so it is trusted and prints the supplied address, `"198.51.100.10"`. The second does not. It is untrusted and prints the socket peer, usually the address of the Docker network's gateway.

Remove the stack and its data in the same shell. The override belongs to the same Compose project as the normal stack, so this also removes a normal Compose deployment on this machine and its database:

```bash
dc down -v
```

`down` reads the override too, so it also needs `NAZR_PROXY_SECRET` set. In another shell leave the override out, which removes the same stack:

```bash
docker compose -f deploy/compose/docker-compose.yml down -v
```

The override takes `NAZR_PROXY_SECRET`, `NAZR_PROXY_SECRET_HEADER` (default `x-origin-verify`) and `NAZR_CLIENT_ADDR_HEADER` from the environment or from `deploy/compose/.env`. The other proxied-mode variables, `NAZR_PROXY_PRESET` among them, reach nazr only from `deploy/compose/.env`. The rest of the stack is described in [deploy-compose.md](deploy-compose.md).
