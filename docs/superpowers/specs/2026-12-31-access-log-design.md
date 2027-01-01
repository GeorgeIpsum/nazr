# Request log: one structured line per request

Date: 2026-12-31
Status: approved by the owner on 2026-12-31, every open decision settled at the recommended baseline. Section 13.1 lists the rulings. Implemented by the plan [2026-12-31-access-log.md](../plans/2026-12-31-access-log.md); section 15.5 lists what the build corrected in this text.
Parent spec: [2026-10-21-nazr-design.md](2026-10-21-nazr-design.md)

## 1. Purpose

The parent spec lists logging among the server's middleware (section 3.1, the `server` row: "routes, CORS, middleware (auth, rate limit, body cap, request ID, logging)"). `docs/widget.md` tells a host twice that a value in the frame URL reaches "access logs" (the `data-api-key` row and the bound-value section). The server writes no per-request line. `docs/protocol.md` records this under "Deviations from the design spec": "There is no per-request access log."

What an operator cannot see today:

- A request that is refused before a handler does its work. A `403` for a wrong, revoked or origin-scoped key, a `429` from the rate limiter and a `413` are counted in `nazr_requests_total` by route and status and leave nothing else. Which key was limited, and from which origin, is not recorded anywhere.
- A request id that a client reports. Routed responses carry `X-Request-Id` (`apps/api/internal/server/server.go`, `requestID`). The id appears in a log only when a handler logged a failure with it, and in the database only as `events.id` of a successful `/thumbmark`.
- Requests that write no row. Only a successful `/thumbmark` writes an `events` row and only a widget report writes a `widget_reports` row.

This design adds one structured `slog` line per request on the public listener.

## 2. Goals, non-goals, anti-goals

Goals:

1. One line per request that reached the public handler, written when the handler returns, with a fixed field list (section 5.2).
2. Refused requests are logged: CORS preflight, authentication and origin refusals, rate-limit refusals, oversized bodies, unknown paths, and the answers the mux writes itself.
3. The line names the API key by its id when a key was resolved, including when the request was then refused.
4. The line carries the request id that the client received.
5. No secret reaches the log (section 5.3). The form of the client address and of the user agent is a setting.
6. The log can be turned off, reduced to failures, sampled, and filtered by route.
7. No change to any response body, to the thumbmark, or to stored rows.

Non-goals:

- A log of requests that never reach the handler: a failed TLS handshake, a malformed request line, a header block over `MaxHeaderBytes`, a connection that times out before its headers are read, and `OPTIONS *`, which `net/http` answers itself (section 5.8).
- Logging on the plain-HTTP redirect listener (`NAZR_HTTP_ADDR`) or the metrics listener (`NAZR_METRICS_ADDR`). They are separate `http.Server` values in `apps/api/cmd/nazr/serve.go`, and the request metrics do not cover them either (`docs/operations.md`, "Metrics").
- Storing request lines in PostgreSQL, a log file, rotation, shipping, or retention inside nazr. The line goes to the process's standard error with every other log line. Retention is the operator's log pipeline (section 7).
- An audit trail of admin actions. Admin requests get the same line as any other; the line does not say what changed.
- Asynchronous or buffered log writing.
- A common or combined log format. The line is `slog` output in the format `NAZR_LOG_FORMAT` selects.

Anti-goals, which would make this a failure even if it works:

- An API key, verify secret, admin token, edge secret, widget token, challenge, continuity ticket or request body in a log line.
- A middleware that consumes the queued header order, or evaluates the edge check a second time. Both are single-use per request (`conn.Holder.OrderFor`, `edgeConfig.evaluate`).
- A response writer wrapper that breaks `http.ResponseController` or a streamed response.
- A line a client can forge or split by choosing a path, a host or a header.

## 3. Constraints

### 3.1 The cross-language invariants

`CLAUDE.md` names three things that stay in lockstep between `packages/thumbmark` and `apps/api`: the stabilization rules, stable stringify and hashing, and the fixtures. It also says component keys and option names are wire format.

This design touches none of them. No stabilization rule, component, fixture, option name or response field is added, removed or renamed, and `pnpm --filter @nazr/thumbmark fixtures` output does not change. The stock ThumbmarkJS client is unaffected.

There is one change on the wire: the answers the mux writes itself (section 4, finding 1) gain an `X-Request-Id` header, because `requestID` moves outside the mux (5.1). No other response changes in status, headers or body.

### 3.2 Other constraints

- **The header order is claimed once.** `headerOrder` calls `OrderFor` for every routed request so that a rejected request cannot leave its entry queued (`server.go`). The log code does not call `OrderFor` or `requestOrder`.
- **The edge check runs once.** `edgeConfig.evaluate` deletes the secret header from `r.Header` (`apps/api/internal/server/edge.go`). For a routed request the log code uses the result of the `edge` middleware. For a request the mux answered itself, where no `edge` middleware ran, it evaluates once after the mux has returned (5.4).
- **An edge header value must not reach a log.** `countEdge` states it: "a caller can force these at will, and an edge header value must not reach a log" (`edge.go`). The line carries the edge decision (`true`, `false`, `unchecked`) and no edge header value.
- **JA4+ methods.** The line carries no JA4+ method. JA4H, JA4T and every other JA4+ method except JA4 are FoxIO-licensed methods; they are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO. This design adds none of them, and no field, setting, stub or test vector for one. The line does not carry JA4 itself either (section 13.1, ruling 6).
- **No schema change.** `apps/api/migrations` holds `00001` to `00007`. This design adds no migration.
- **Go builds use the `http2legacy` tag.** The design adds no build tag and does not touch `internal/conn`.
- **Every `NAZR_*` setting is listed in `deploy/compose/.env.example`.** `deploy/compose/check-env-example.sh` compares the `env` tags of `config.go` with that file, and CI runs it.

## 4. How it works today

Read in the working tree at `7011808` plus the uncommitted changes present on 2026-12-31.

- **Logger.** `newLogger` in `apps/api/cmd/nazr/serve.go` builds a `slog` JSON or text handler from `NAZR_LOG_FORMAT` at the level `NAZR_LOG_LEVEL`, writing to standard error. `runServer` passes it to `server.Deps.Logger`. Nothing outside one test calls `slog.SetDefault`, and no `http.Server` sets `ErrorLog`.
- **What is logged.** Start-up notices, background work (retention, intelligence refresh, signing keys) and failures. Handler failures carry `request_id`; see `thumbmark.go`, `widget.go`, `siteverify.go`, `beacon.go`, `log.go`. The only line that carries a method and a path is the panic line in `recoverer`.
- **The chain.** `server.New` returns an `http.ServeMux`. Every registered pattern is wrapped by `route(name, h)`: `recoverer -> requestID -> headerOrder -> edge -> withMetrics(name) -> h`. Inside `h` the order is route-specific. For `POST /thumbmark` it is `globalCORS -> bodyLimit -> auth.Middleware -> keyCORS -> handleThumbmark`.
- **Route names.** `route` passes a fixed name to `withMetrics`: `thumbmark`, `preflight`, `widget_report`, `widget_interact`, `beacon`, `log`, `healthz`, `readyz`, `admin`, `widget_jwks`, `widget_siteverify`, `widget`, `demo`, `root`, `not_found`. They are the `route` label of `nazr_requests_total` and `nazr_request_duration_seconds` (`metrics.go`).
- **Status capture.** `statusRecorder` in `metrics.go` records the first status and has `Unwrap`. It does not count bytes and has no `Flush`. Two of them wrap each routed response: one in `recoverer`, one in `withMetrics`.
- **Panics.** `withMetrics` counts a panic as `500` and re-raises it. `recoverer` logs it, writes `500 internal` when nothing was written, and re-raises `http.ErrAbortHandler`. No code in `apps/api` raises `http.ErrAbortHandler`.
- **Where a key is resolved.** In `auth.MiddlewareOpts` (`apps/api/internal/auth/middleware.go`) for `/thumbmark`, `/widget/report` and `/widget/interact`: the key is looked up, then checked for revocation, origin and rate, and placed in the context only when `next` runs. A refused request never exposes its key to an outer middleware. Three handlers resolve a key themselves: `handleWidgetFrame` from the `k` query parameter (`widget.go`), `handleLog` from an optional `x-api-key` and only when `NAZR_LOG_RETENTION` is set (`log.go`), and `handleSiteverify` from the verify secret (`siteverify.go`).
- **Where the key travels in a URL.** `GET /widget/v1/frame?k=<key>&b=<bind>`. No other route reads the query string.
- **Client address.** `edgeConfig.client` (`clientip.go`) returns the address under the edge decision. It reads headers and the holder and changes nothing. `ipintel.Identifier(addr, salt)` is the first 16 hexadecimal characters of SHA-256 over the salt followed by the address (`apps/api/internal/ipintel/component.go`). It is what `events.ip_hash`, `widget_reports.ip_hash` and the response's `info.ip_address.ip_identifier` hold.
- **Connection facts.** `conn.Holder.Snapshot` gives the TLS result, the HTTP/2 result, `RemoteAddr`, `PeerAddr` and the two capture errors (`apps/api/internal/conn/holder.go`). The HTTP version is `r.Proto`. The TLS mode is `cfg.TLSMode`, one value per process, reported by `/readyz`.
- **Streaming, hijacking and goroutines.** No handler uses `http.Flusher`, `http.Hijacker`, `http.Pusher` or `http.ResponseController`, and no code in `internal/server` or `internal/auth` starts a goroutine (a search of `apps/api` outside tests).
- **Timeouts.** The public server sets `ReadHeaderTimeout` 10s, `ReadTimeout` 30s, `WriteTimeout` 30s, `IdleTimeout` 120s and `MaxHeaderBytes` 64 KiB (`serve.go`). No `http.TimeoutHandler` is used.
- **Tests.** `defaultConfig` in `internal/server/helpers_test.go` loads the defaults through `config.Load`, so every server test runs with whatever default a new setting has. Most tests log to `slog.DiscardHandler`; a few read a captured JSON log (`newEnvLogging`, or `newEnvFull` with a buffer).

Three findings from this reading that the design depends on:

1. **Some requests are answered without a `route` wrapper.** Measured with a scratch test against the same pattern shapes on Go 1.26.12, over HTTP/1.1:
   - A path that is not clean gets `307` to the clean path from the mux, whatever the method: `POST //thumbmark`, `POST /a/../thumbmark`, `GET /healthz/.`. `GET /demo` gets `307` to `/demo/` when the `GET /demo/` pattern is registered. The `Location` keeps the query string.
   - A request target `*` with a method other than `OPTIONS` gets `400` from the mux.
   - `CONNECT host:443` gets `405` from the mux, with `Allow: GET, HEAD`.
   - `OPTIONS *` gets `200` from `net/http`'s server before any handler is called.

   None of these has an `X-Request-Id`, none is counted in `nazr_requests_total`, and none claims its queued header order. `docs/protocol.md` says that every response carries `X-Request-Id`, and that a path or method outside its route table returns the JSON `404`; both statements hold for routed requests only. A wrong method on a known path does reach the `/` pattern and is a `404` under `not_found`, as `docs/protocol.md` says.
2. **Seven log lines, and `net/http`'s own, do not go through the configured logger.** `auth/middleware.go` calls the top-level `slog` functions six times: three in the middleware ("auth: key lookup failed", "auth: rate limiter failed, allowing request", "auth: touch key failed") and three in the key cache (Redis get, set and invalidate failures). `widgettoken/keys.go` has one ("widgettoken: signing key refresh failed"). Since nothing sets the default logger, these lines are written in the `log` package's plain-text form at its default level. They do not follow `NAZR_LOG_FORMAT` or `NAZR_LOG_LEVEL` and carry no request id. `net/http` and `x/net/http2` write their own errors (handshake errors, panics they catch) as plain text through the `log` package too, because `ErrorLog` is unset. A pipeline that parses standard error as JSON already receives non-JSON lines. This design does not need that fixed. Ruling 8 of section 13.1 moves the three middleware lines to the configured logger and leaves the other four and `net/http`'s as they are.
3. **`events.id` is the request id.** `handleThumbmark` stores `requestIDFrom(ctx)` as the event's id and returns it as `requestId` (`thumbmark.go`; `docs/protocol.md`, "Every response carries an `X-Request-Id` header"). A request line for a successful `/thumbmark` therefore joins to its `events` row by `request_id`, exactly. `widget_reports.id` is the challenge id, not the request id.

## 5. Design

### 5.1 Placement

`server.New` returns the mux wrapped twice:

```
requestID -> accessLog -> mux -> route: recoverer -> headerOrder -> edge -> withMetrics -> handler chain
```

- `requestID` moves out of `route` and wraps the mux, whether the log is on or off. `accessLog` reads the id from the context. `recoverer` keeps reading it from the response header.
- `accessLog` is outside the mux because of finding 1: a middleware inside `route` never sees the mux's own answers.
- `accessLog` is outside everything that can refuse a request. CORS preflight is a route of its own (`preflight`). The global CORS wrapper, the body cap, the auth middleware with its rate limiter, and the per-address limiter inside `handleBeacon` and `handleLog` all run inside it. A refused request is logged with the status it was refused with.
- When the log is off (5.10), `accessLog` is not installed, the context holds no record and the response writer is not wrapped. Every setter in 5.4 is a no-op without a record.

The middleware creates one record per request, puts a pointer to it in the request context, wraps the response writer (5.6) and writes the line in a deferred function. Inner middleware and handlers fill the record. The line is written before `net/http` flushes a buffered response, so `duration_ms` does not include that flush.

New file: `apps/api/internal/server/accesslog.go`, with `accesslog_test.go`.

### 5.2 The line

Message: `access`. The standard `slog` keys `time`, `level` and `msg` come first. The fields:

| Field | Type | Present | Value |
|---|---|---|---|
| `request_id` | string | always | The ULID sent as `X-Request-Id`. For a successful `/thumbmark` it is also `events.id` |
| `route` | string | always | The route name given to `route`, the same value as the metric label. `unrouted` when the mux answered by itself |
| `method` | string | always | `r.Method`, at most 16 bytes |
| `path` | string | always | `r.URL.Path`, at most 256 bytes. Never the query |
| `status` | int | always | The first status written to the response. `200` when the handler returned without writing. `0` when a panic or an abort passed through before anything was written |
| `error` | string | when the response was written by `auth.WriteError` | The error code of the JSON body. Today's set: `unauthorized`, `key_revoked`, `origin_not_allowed`, `rate_limited`, `payload_too_large`, `store_unavailable`, `signing_unavailable`, `bad_request`, `not_found`, `internal` |
| `bytes_in` | int | always | Request body bytes the handlers read. Not the declared `Content-Length`: a request refused before its body is read has `0` |
| `bytes_out` | int | always | Response body bytes the handlers wrote and the underlying writer accepted. For a `HEAD` request this counts bytes that were not sent |
| `duration_ms` | float | always | Time from entry into `accessLog` to the handler's return, in milliseconds with microsecond resolution |
| `proto` | string | always | `r.Proto`: `HTTP/1.1` or `HTTP/2.0` |
| `host` | string | when non-empty | `r.Host`, at most 255 bytes |
| `origin` | string | when the request has an `Origin` header | Its value, at most 256 bytes |
| `key_id` | string | when a key was resolved | `api_keys.id`, a UUID. Present on refusals that happen after the lookup |
| `edge` | string | in `proxied` mode | `true`, `false` or `unchecked`: `edgeResult.label()` |
| `client_ip_hash` | string | per 5.9 | 16 hexadecimal characters |
| `client_ip` | string | per 5.9 | A truncated or a whole address |
| `ua_family` | string | per 5.9 | `ua.Family` of the `User-Agent` header |
| `user_agent` | string | per 5.9, when the request has the header | The header, at most 512 bytes |
| `aborted` | bool | only when true | The request context was already cancelled when the handler returned, or `http.ErrAbortHandler` passed through (5.8) |
| `panic` | bool | only when true | `recoverer` caught a panic |
| `sample_rate` | float | only when the line was subject to sampling at a rate below 1 | The configured rate, so counts can be scaled |

Truncation cuts at a UTF-8 boundary at or below the limit and appends nothing.

An example in the JSON format: a terminate-mode `/thumbmark` success under the defaults.

```json
{"time":"2026-12-31T17:25:47.041234567Z","level":"INFO","msg":"access","request_id":"01KDP3Z8Q4V7M2X9T6B5N1C0RA","route":"thumbmark","method":"POST","path":"/thumbmark","status":200,"bytes_in":18234,"bytes_out":2311,"duration_ms":12.345,"proto":"HTTP/2.0","host":"nazr.example.com","origin":"https://app.example.com","key_id":"6f1c1e0a-7b1d-4b8e-9a53-0d2f6c1b7e44","client_ip_hash":"a3f1c9d2e4b57086","ua_family":"chrome"}
```

The line does not carry the TLS mode. It is one value per process and `/readyz` reports it.

### 5.3 What is never logged

- The `x-api-key` header, in whole or in part. The key is named by `key_id` only. A key that fails the format check or is unknown leaves no trace of its value.
- The `Authorization` header (the admin token), the edge secret header, and every other request header except `Origin`, `Host` and, by setting, `User-Agent`.
- The query string. `r.URL.RawQuery` is never read by the log code. This keeps the `k` and `b` parameters of the frame URL out of the log. The mux's `307` repeats the query in its `Location` header; no response header is logged.
- The `Referer` header. On the frame request it is the embedding page's full URL.
- Request and response bodies: components, tokens, challenges, tickets, the verify secret in a siteverify body, `/log` bodies.
- Any edge input value: the JA4 header, the JA3 header, the client-address header, the edge-TLS header, the header-order header.
- The thumbmark, the visitor id, the frame device hash. They belong to `events` and `widget_reports`, where retention and `NAZR_STORE_IP` apply.

Two things are logged that a reader should know about:

- `path` is chosen by the client. A client that puts a secret into a path gets it logged, cut at 256 bytes. Admin paths contain a key id (`/admin/keys/{id}`). The id is not a secret: it is the `aud` claim of every widget token.
- `request_id` is `events.id` for a successful `/thumbmark` (finding 3). While the event row exists, the line joins to it, and through it to the visitor id, the thumbmark and the stored address. Section 7 says what that means for deletion.

### 5.4 Filling the record

| Field | Written by | Change |
|---|---|---|
| `route` | `route` | `route` sets the name on the record before calling the chain |
| `edge`, client address | `edge` middleware | It stores its `*edgeResult` on the record. The address is computed only when a line is built, with `s.edgeCfg.client(r, holder, er)`, which has no side effect. Handlers keep calling `s.clientIP` as today |
| `key_id` | `auth.MiddlewareOpts`, three handlers | Section 5.5 |
| `error` | `auth.WriteError` | Section 5.5 |
| `panic` | `recoverer` | Sets the flag in its deferred function, before writing the `500` |
| `status`, `bytes_out` | the wrapper | Section 5.6 |
| `bytes_in` | `accessLog` | It replaces `r.Body` with a reader that counts and forwards `Read` and `Close`, unless the body is nil or `http.NoBody`. `bodyLimit` already replaces `r.Body` |

A request the mux answers itself passes through none of the inner writers. Its line has `route` `unrouted` and no `key_id`. For its address and `edge` value, `accessLog` calls `s.edgeCfg.evaluate(r, holder, nil)` once, after the mux has returned and only when a line is built and needs them. This is what the exported `ClientIP` does: a nil sniffed order consumes nothing from the queue, and nothing reads the request afterwards. It does not count in `nazr_edge_requests_total`. Without this, a client probing with unclean paths in `proxied` mode would be logged with no address, or with the edge's.

### 5.5 The key id and the error code

The key must reach a middleware that wraps the auth middleware, for requests the auth middleware refuses.

- `auth.MiddlewareOptions` gains `OnKey func(r *http.Request, key *store.APIKey)`. `MiddlewareOpts` calls it once, directly after the lookup returned a non-nil key and before the revocation, origin and rate checks. A nil `OnKey` is skipped. The key is shared with the cache and read-only, as `KeyFromContext` already documents.
- `server.New` builds both auth middlewares with `MiddlewareOpts` and an `OnKey` that writes `key.ID` to the record. `auth.Middleware` stays as the option-less form for other callers and tests.
- `auth.MiddlewareOptions` also gains `Logger *slog.Logger` (ruling 8). The middleware's three lines go through it, each with the `request_id` read from the `X-Request-Id` response header when one is set, as `recoverer` reads it. `server.New` passes `Deps.Logger`. A nil `Logger` keeps `slog`'s default logger and adds no request id.
- `handleWidgetFrame`, `handleSiteverify` and `handleLog` set the id on the record as soon as their lookup returns a non-nil key, before they check revocation. `handleLog` does not gain a lookup: with `NAZR_LOG_RETENTION` unset it resolves no key today and its line has no `key_id`.
- A revoked key is named. A key that does not exist is not.

The error code tells four different `403` answers apart. `auth.WriteError` is the single writer of the `{"error","message"}` body (`server.writeError` calls it) and receives no request, so the code travels through the response writer. After writing, `WriteError` walks the writer's `Unwrap` chain and calls `NoteErrorCode(code)` on the first writer that has that method. Only the access writer of 5.6 has it. `statusRecorder` does not, so the two inner recorders are passed over through their `Unwrap`. The first code noted is kept. With the log off no writer has the method and the walk ends at the server's own writer. The walk is bounded at 16 steps, so a writer whose `Unwrap` returns itself cannot hold a request.

Two refusals are not written by `WriteError` and have no `error`: the frame's `403`, which has an empty body, and siteverify's `401`, whose body is `{"success":false,"error_codes":["invalid-secret"]}`.

### 5.6 The response writer wrapper

Two changes, in two types.

`statusRecorder` in `metrics.go` gains two methods, which all three layers then have:

- `FlushError() error`, which returns `http.NewResponseController(s.ResponseWriter).Flush()`. A flush sends the response header, as a `200` when the handler set no status, so the recorder takes `200` as its first status then, unless the error is `http.ErrNotSupported`: a writer that cannot flush has sent nothing. Without this a handler that flushed and then set a `500` would be logged and counted as `500` while the client received `200`, and `recoverer` would write its `500` body into a response that had begun.
- `Flush()`, which calls `FlushError` and drops the result.

A handler that type-asserts `http.Flusher` then succeeds through any number of wrappers; today the assertion fails. `FlushError` is needed beside `Flush`: `http.ResponseController.Flush` stops at the first writer that has either method, and with `Flush` alone it would return nil even when the flush below failed or is unsupported (measured, section 15.1). `Unwrap` stays, so `ResponseController` still reaches `SetReadDeadline`, `SetWriteDeadline`, `EnableFullDuplex` and `Hijack` on the server's own writer.

`accessWriter`, new in `accesslog.go`, embeds a `statusRecorder` and adds:

- `Write`, which calls the embedded `Write` and adds the returned count to a byte counter.
- `NoteErrorCode(string)` (5.5).

It is the outermost wrapper, created in `accessLog`. What neither type has:

- No `Hijack` method. No handler hijacks. A later handler that does can use `http.ResponseController`, which works through `Unwrap`; its line would show the status and bytes written before the hijack. Adding `Hijack` is left for the change that introduces such a handler.
- No `ReadFrom`, `WriteString` or `Push`. `statusRecorder` hides them today, so nothing is lost, and every body byte passes through `Write` and is counted: `http.ServeContent` and the `/demo/` file server already copy without `sendfile`.

`recoverer` and `withMetrics` keep their own recorders. Merging the three into one is left to the builder (section 14).

### 5.7 HTTP/2

- In `terminate` mode HTTP/2 is served by `x/net/http2` through the `TLSNextProto["h2"]` hook that `conn.ConfigureServer` installs (`apps/api/internal/conn/h2tee.go`). The hook passes `net/http`'s handler to `ServeConn`, and that handler calls `http.Server.Handler`, which is what `server.New` returned. Every stream is one request and gets one line, with `proto` `HTTP/2.0`.
- Streams of one connection run in separate goroutines, each with its own record. They share the connection's holder, which is read through `Snapshot` under its lock.
- The frame tee is below the handler: `h2Conn.Read` feeds the parser. The log code reads nothing from the connection. It adds no read path and does not change what the tee sees.
- The `x/net/http2` response writer (v0.65.0, the version in `go.mod`) has `Flush`, `FlushError`, `CloseNotify`, `Push`, `SetReadDeadline`, `SetWriteDeadline`, `EnableFullDuplex` and `WriteString`, and no `Hijack`. Section 5.6 holds for it unchanged.
- `x/net/http2` closes the request body through its own reference to the stream's body, and `net/http` through its own `reqBody`. Replacing `r.Body` with the counting reader does not change how either finishes a request.
- A stream the client resets cancels the request context. So does `WriteTimeout`: under HTTP/2 it resets the stream when it fires (`onWriteTimeout` in `http2/server.go`). Both give `aborted` true for a handler that is still at work when the cancellation lands. `closeStream` fails the stream's body before it cancels the context, so a handler that was blocked in a body read, and returns as soon as the read fails, usually returns first: its line has the status it chose and no `aborted` (5.8).
- `x/net/http2` ends the stream of a `HEAD` response when it sends the header, and it sends the header inside the handler once the handler has written more than 4 KiB (`handlerChunkWriteSize`). The stream is then closed and its context cancelled while the handler runs, so such a request has `aborted` true although the client received its whole response, and `bytes_out` stops at what the writer accepted (5.8).
- HTTP/1.1 over TLS and plain HTTP/1.1 need no special case.

### 5.8 Refusals, failures and what gets no line

| Case | Line |
|---|---|
| CORS preflight (`OPTIONS /thumbmark`, `/beacon`, `/log`) | `route` `preflight`, `status` 204 |
| Missing, malformed or unknown key | `status` 403, `error` `unauthorized`, no `key_id` |
| Revoked key, origin not allowed | `status` 403, `error` `key_revoked` or `origin_not_allowed`, with `key_id` |
| Rate limited by key, siteverify included | `status` 429, `error` `rate_limited`, with `key_id` |
| Rate limited by address on `/beacon` or `/log` | `status` 429, `error` `rate_limited` |
| Body over the limit | `status` 413, `error` `payload_too_large` |
| Frame request with a missing, unknown or revoked key | `status` 403, no `error`; `key_id` when the key exists and is revoked |
| Siteverify with a malformed, unknown or revoked secret | `status` 401, no `error`; `key_id` when the secret names a revoked key |
| Unknown path, or wrong method on a known path | `route` `not_found`, `status` 404, `error` `not_found` |
| Admin routes with no admin token configured | `route` `admin`, `status` 404 |
| The mux's own answers (finding 1) | `route` `unrouted`, `status` 307, 400 or 405 |
| Panic, nothing written yet | `status` 500, `error` `internal`, `panic` true. `recoverer` also logs its own line with the panic value |
| Panic after the status was written | The status that was written, `panic` true. `nazr_requests_total` counts this request as `500` |
| `http.ErrAbortHandler`, or any panic that reaches `accessLog` | `aborted` true and the status written so far, or `0`. The deferred function recovers, writes the line and re-raises the same value, as `withMetrics` does |
| Client went away | The status the handler chose, `aborted` true when the request context was cancelled before the handler returned. `bytes_out` counts what the writer accepted, which can be more than what reached the client |
| Body read or response write past `ReadTimeout` or `WriteTimeout` | HTTP/1.1: the timeouts are connection deadlines and cancel nothing; the handler sees a read or write error, and the line has the status it chose. HTTP/2: a read past `ReadTimeout` fails the body read; `WriteTimeout` resets the stream, so the line has `aborted` true |
| Shutdown | A request in flight is logged when its handler returns, within `shutdownTimeout`. A request cut off after that gets no line |

`aborted` is as good as the detection of `net/http` and `x/net/http2`, and it is a hint, not a count. What was measured on the built server:

- **HTTP/1.1, a client that closes the connection in the middle of a `/thumbmark` body:** `status` 400, `error` `bad_request` and `aborted` true, every time. `net/http` cancels the request context in the read that fails, before the handler sees the error. A closed connection is otherwise noticed by `net/http`'s background read, which runs once the body has been read to its end. A handler that never reads an unfinished body does not see the client leave.
- **HTTP/1.1, a client that closes only its sending side after the request** and still reads the response: `net/http` takes the end of input for a departure and cancels the context. A handler that is still at work then gives `aborted` true although the response was delivered.
- **HTTP/2, a client that leaves in the middle of a `/thumbmark` body:** `status` 400 and `error` `bad_request`, and in 13 of 13 runs no `aborted`, for the reason given in 5.7. One earlier run of the same request had `aborted` true; the order of the two events is not fixed.
- **HTTP/2, a `HEAD` request whose handler writes more than 4 KiB:** `aborted` true and a complete response (5.7). Measured with `HEAD /admin/keys` and a key list of 12.5 KiB; the frame page, `/readyz` and the JWKS are below 4 KiB, and the static files are served by `http.ServeContent`, which writes no body for `HEAD`.

No line is written for a request that never reaches the handler: a TLS handshake that fails, a ClientHello the peek rejects, a request line or header block that does not parse, a header block over 64 KiB, a connection that sends nothing within `ReadHeaderTimeout`, an HTTP/2 connection error, and `OPTIONS *`. These are answered or closed inside `net/http`, `x/net/http2` or `internal/conn`. This is a stated limit of the design.

### 5.9 The client address and the user agent

The address is the one `edgeConfig.client` returns: the same address the handlers classify, rate-limit and store. Four forms, selected by `NAZR_ACCESS_LOG_IP`:

| Value | Field | Content |
|---|---|---|
| `none` | none | Nothing about the address |
| `hash` | `client_ip_hash` | `ipintel.Identifier(addr, NAZR_IP_HASH_SALT)`: the value in `events.ip_hash`, `widget_reports.ip_hash` and the response's `ip_identifier` |
| `truncated` | `client_ip` | The address with the host part zeroed: the first 24 bits of an IPv4 address, the first 48 bits of an IPv6 address, written as an address |
| `raw` | `client_ip` | The whole address |

An invalid address (nothing parsed) gives no field in any form.

Properties to state in the documentation:

- `hash` lets an operator find the events and widget reports of the address a line names, without the address being in the log. It also means the log and the database share an identifier.
- With `NAZR_IP_HASH_SALT` empty, which is the default (`config.go`), the hash is unsalted and an IPv4 address can be recovered from it by hashing all 2^32 addresses. The same is true today of `ip_identifier`, which is returned to the page. The documentation says to set the salt.
- The setting is independent of `NAZR_STORE_IP`. With `NAZR_STORE_IP=hash` the database holds no raw address; `NAZR_ACCESS_LOG_IP=raw` would then put into the log what the operator kept out of the database. Start-up logs a warning for that combination and does not refuse it. With `NAZR_ACCESS_LOG=off` there is no warning: nothing is written.
- `truncated` groups clients of one network and cannot be matched to a row by address.

The user agent, selected by `NAZR_ACCESS_LOG_UA`:

| Value | Field | Content |
|---|---|---|
| `none` | none | Nothing |
| `family` | `ua_family` | `ua.Family(header)`, which is `other` for a request without the header: one of `chrome`, `edge`, `opera`, `samsung`, `firefox`, `safari`, `curl`, `wget`, `python`, `go`, `node`, `okhttp`, `other` (`apps/api/internal/ua/ua.go`) |
| `raw` | `user_agent` | The header, at most 512 bytes. No field when the request has no `User-Agent` |

`events.user_agent` and `widget_reports.user_agent` already hold the whole string for requests that write a row. The log setting decides only what the log holds.

### 5.10 Settings

Five fields in `apps/api/internal/config/config.go`, validated in `Validate`, and five commented lines in `deploy/compose/.env.example`. The defaults are the rulings of section 13.1.

| Variable | Values | Default | Meaning |
|---|---|---|---|
| `NAZR_ACCESS_LOG` | `all`, `errors`, `off` | `all` (ruling 1) | `all`: every request. `errors`: only status 400 and above, and aborted or panicked requests. `off`: no line and no middleware |
| `NAZR_ACCESS_LOG_SKIP` | list of route names, or `none` | `healthz,readyz` | Routes that get no line, whatever their status. `none` gives an empty list; an empty value cannot, because the env library treats it as unset, which is the reason `config.AddrOff` exists. The word is not `off`, so that it cannot be read as turning the log off |
| `NAZR_ACCESS_LOG_IP` | `none`, `hash`, `truncated`, `raw` | `hash` (ruling 2) | Section 5.9 |
| `NAZR_ACCESS_LOG_UA` | `none`, `family`, `raw` | `family` (ruling 4) | Section 5.9 |
| `NAZR_ACCESS_LOG_SAMPLE_RATE` | number from 0 to 1 | `1` | The share of lines with status below 400 that are written. Status 400 and above, aborted and panicked requests are always written |

Rules:

- An unknown value, an unknown route name in the skip list, or a rate outside 0 to 1 stops start-up with an error, like every other invalid setting. `unrouted` is a valid route name. `none` is valid only as the whole value. The list of valid names lives in `config` (`config.AccessLogRoutes`); a test in `internal/server` asserts it equals the names passed to `route` plus `unrouted`.
- None of the five is a secret. `Redacted` prints them.
- The settings are read once at start. Changing one needs a restart.
- A `config.Config` zero value has `AccessLog` empty, and the server treats empty as `off`. The server tests do not use a zero value: `defaultConfig` loads the defaults, so they run with the log at its default. Section 10 says what that does to them.
- A skipped `/readyz` that answers `503` is still counted in `nazr_requests_total`, and `computeReadyz` logs the failed ping itself.
- `/metrics` is not on the public handler, so a scrape is never logged and needs no filter. A request for `/metrics` on the public listener is a `404` under `not_found` like any unknown path.
- The mode, the skip list and the sample draw are applied after the handler returns, because the route and the status are known only then. The draw uses `Deps.Rand` and is made only for a line that the rate could drop: rate below 1 and above 0, status below 400, not aborted, not panicked. At a rate of 0 such a line is dropped without a draw.

### 5.11 Level

- Status below 500: `INFO`.
- Status 500 and above, or `panic` true: `WARN`. The cause is logged at `ERROR` by the handler or by `recoverer`; the access line is the request's summary and does not raise a second error-level line.
- `NAZR_LOG_LEVEL` applies as to any line. With `warn`, only the 5xx lines appear. `Logger.Enabled` is checked before the address is computed or any field is built.
- `/beacon`, `/log` and preflight lines are written at `INFO` like every other route (ruling 3). There is no rule per route.

### 5.12 Volume and cost

Measured on 2026-12-31 with a scratch benchmark (Go 1.26.12, Apple M4 Pro, `slog` handlers writing to `io.Discard`, the example line of 5.2):

- 423 bytes in the JSON format and 355 bytes in the text format. A `429` line for the same route is 439 bytes in JSON. `NAZR_ACCESS_LOG_UA=raw` adds the length of the header.
- About 1.0 microsecond, 392 bytes and 2 allocations per line in JSON. The write to standard error is not in that figure.

Derived, not measured:

- About 0.42 GB per million logged requests in JSON, before whatever the container runtime adds around each line.
- A key at the default rate limit of 600 requests per minute, sustained, is 864,000 lines and about 365 MB a day.

The deployment facts that matter:

- Docker's default `json-file` driver does not rotate: "By default, no log-rotation is performed", and `max-size` "Defaults to -1 (unlimited)". `deploy/compose/docker-compose.yml` set no `logging` options when this was written. With the access log on, the compose stack's log would grow without bound, so the file now gives the `api` service `max-size: 20m` and `max-file: 5` (ruling 9).
- Docker's default delivery mode is "direct, blocking delivery from container to driver". The `non-blocking` mode keeps messages in a buffer of 1 MB by default, and "When the buffer is full, new messages will not be enqueued".
- The AWS module sends the task's output to CloudWatch Logs with `log_retention_days`, 30 by default, and sets no `mode` (`deploy/terraform/aws/modules/service/main.tf`, `task.tf`). Amazon ECS then uses `non-blocking`, its default since 2025-06-25 unless the account setting `defaultLogDriverMode` says otherwise, with a 10 MB buffer: "Logs that cannot be stored are lost." Ingestion is billed by volume; the price is not quoted here (section 15.3).

### 5.13 Relation to the metrics and the request id

- For a routed request, with `NAZR_ACCESS_LOG=all`, a sample rate of 1 and a route not in the skip list, there is exactly one line per increment of `nazr_requests_total`, with the same `route` and the same `status`. The one exception is a panic after the status was written (5.8).
- `unrouted` lines have no counterpart in `nazr_requests_total`. This design does not change the metric (ruling 7); `docs/operations.md` states the gap.
- `duration_ms` starts earlier than `nazr_request_duration_seconds`, which starts inside `withMetrics`. The difference is the mux's match and the cost of `recoverer`, `headerOrder` and `edge`.
- The metrics stay the source for rates and alerts: they are complete under sampling and filtering. The log answers "which request".
- `request_id` equals the `X-Request-Id` response header, the `requestId` of a `/thumbmark` response, `events.id`, and the `request_id` field of every failure line the handlers already write. A client report with an id finds its access line, its failure lines and its event by one value.
- The request id is generated by nazr. A client-supplied `X-Request-Id` request header is not read, today or in this design.

### 5.14 Concurrency, deploys and failure modes

- **Concurrency.** One record and one access writer per request. Only the request's goroutine writes to them; no handler starts a goroutine (section 4), and nothing keeps the record after the line is written. So the record has no lock. `slog`'s built-in handlers write a record with one `Write` call under a mutex, so access lines never interleave with each other or with the other lines of `Deps.Logger`.
- **Rolling deploy.** The feature has no shared state, no schema and nothing two replicas must agree on. While a deploy rolls, tasks on the old version write no access line and tasks on the new one do; the log of that window is incomplete by design, and the metrics are not. Each replica draws its own samples. A rollback is the same in reverse.
- **A write that fails.** `slog.Logger` discards the handler's error. A failed write loses the line and changes nothing for the request.
- **A write that blocks.** The write is synchronous, in the request's goroutine, before the buffered response is flushed. If standard error stops accepting writes, every request stalls at its end, behind the handler's mutex. The existing log lines have the same property and are rare; this design makes it apply to every request. Under Docker's default blocking mode this depends on the daemon keeping up; under the ECS default the buffer drops lines and the request goes on (5.12). It is named in the documentation. Buffering inside nazr is a non-goal.
- **A panic in the log code.** `accessLog` runs outside `recoverer`. A panic in it is caught only by `net/http`, which closes the connection. The line-building code therefore takes no input it has not bounded, and section 8 feeds it hostile values.
- **A crash or a kill.** Lines of requests in flight are lost.

## 6. Security

- **Forgery and splitting.** `path`, `host`, `origin`, `method` and `user_agent` are chosen by the client. Measured with a scratch test on Go 1.26.12: the JSON handler writes a newline as `\n` and an escape character as `\u001b`, and the text handler quotes the value and writes them as `\n` and `\x1b`. A client cannot start a second line or a second field. Each client-chosen field has a length limit (5.2), applied before escaping. The limits sum to 1,295 bytes; a byte can grow to six when escaped, so one line stays under 9 KiB.
- **Secrets.** Section 5.3. The log code reads four request properties beyond method and path: `Host`, `Origin`, `User-Agent` and the count of body bytes read. A test sends a request with a distinctive key, admin token, edge secret, query string, `Referer` and body and asserts none of the values appears in the output (section 8).
- **Amplification.** A flood of refused requests writes one line each. The rate limiter does not reduce it: a `429` is logged. `NAZR_ACCESS_LOG=errors` does not help either, since refusals are what it keeps. The controls are `NAZR_LOG_LEVEL=warn` and `NAZR_ACCESS_LOG=off`. Refusals are not sampled (ruling 5).
- **`key_id` is an identifier, not a credential.** It is public in every widget token as `aud`.
- **No new endpoint, no new input.** The design reads no new header and accepts no new parameter.

## 7. Privacy and retention

- The line can hold a client address in one of three forms and a user agent in one of two. Whether either is personal data under the law that applies to an operator is the operator's assessment; this document makes no legal statement (section 15.3).
- nazr does not store, rotate or delete the log. It writes to standard error. How long a line lives is decided by the operator's log pipeline: the Docker logging driver, CloudWatch's `log_retention_days`, or whatever collects the container's output.
- `NAZR_EVENT_RETENTION` and `NAZR_LOG_RETENTION` do not apply. They prune database tables (`retention` in `serve.go`). `NAZR_LOG_RETENTION` is about `/log` bodies sent by clients, not about this log; the documentation must say so, because the names invite the confusion.
- The line holds no thumbmark, no visitor id and no device hash. It is still linked to a visitor in two ways: a `/thumbmark` line's `request_id` is the id of its event row (finding 3), and with `hash` or `raw` the address matches the rows of that address.
- Deleting a visitor's rows from the database, by retention or by any later deletion feature, does not reach log lines already written. Afterwards the `request_id` of those lines matches no row. With `hash` or `raw` the lines still name the address until the pipeline drops them. The documentation says so, and says that `none` or `truncated` avoids the address part.

## 8. Testing

Go, in `apps/api/internal/server/accesslog_test.go` unless noted. Each test builds the server with a `slog` JSON handler writing to a buffer.

- **One line per request**, with the fields of 5.2, for: a `/thumbmark` success whose `request_id` equals the stored event's id, a preflight, an unknown path, a wrong method on a known path, and `GET /healthz` with and without the skip list.
- **The mux's own answers:** `POST //thumbmark` (307), `GET *` (400) and `CONNECT host:443` (405) each give one line with `route` `unrouted`, an `X-Request-Id` on the response and, with the address form on, the client address. With the log off the response still has `X-Request-Id`.
- **Refusals:** every row of the table in 5.8 down to the admin row. Each asserts `status`, `error`, and the presence or absence of `key_id`.
- **Key id from the handlers:** the frame request, siteverify, and `/log` with retention on and off.
- **No secret in the output:** one request carrying a valid key, an admin token, an edge secret in `proxied` mode, `?k=<key>&b=<value>`, a `Referer` with a query, and a body with a marker string. The buffer is searched for each value.
- **Address forms:** the four values, IPv4 and IPv6, an invalid address, and equality of `client_ip_hash` with the `ip_hash` the same request stored. In `proxied` mode: a trusted request logs the client address, an untrusted one logs the socket peer, and `edge` has the matching value.
- **User agent forms**, and the 512-byte limit.
- **Hostile values:** a path and a host with a newline, a quote, an escape character and invalid UTF-8 produce one parseable line and no panic. A 4 KiB path is cut at 256 bytes on a rune boundary.
- **Panics:** before and after the status is written; `http.ErrAbortHandler` is re-raised and logged with `aborted`.
- **Client abort:** a cancelled request context gives `aborted` true.
- **Wrapper:** `http.NewResponseController(w).Flush()` and `SetWriteDeadline` succeed inside a handler behind the full chain; over a writer that cannot flush, `ResponseController.Flush` still returns `http.ErrNotSupported`; a type assertion to `http.Flusher` succeeds; `bytes_out` equals the body length for a `ServeContent` response; `bytes_in` is the body length for a read body and `0` for a request refused before the read; of two statuses and of two error codes the first is kept; a flush before any status makes `200` the status of the line, a later `500` and a later panic included, and over a writer that cannot flush it does not; `http.NewResponseController(w).Hijack()` succeeds behind the full chain.
- **HTTP/2:** a test server built with `conn.Listen` and `conn.ConfigureServer` and a real HTTP/2 client. `apps/api/internal/conn/conn_test.go` has such a server; no test in `internal/server` has one today, so this test is new work. One line per stream with `proto` `HTTP/2.0`, and the request still gets its `h2` fingerprint and header order. This is the proof that the log code does not disturb the tee or the order queue.
- **Order and edge are not consumed:** with a pushed header order and an edge secret, the handler still sees the order and the edge result with the log on, and `nazr_edge_requests_total` rises by one per routed request and by none for an unrouted one.
- **Modes:** `off` installs nothing and writes nothing; `errors` writes only failures; a sample rate of 0 writes failures only and of 0.5 follows an injected `Rand`, which is not called for a failure; `sample_rate` appears only below 1.
- **Level:** 5xx at `WARN`, others at `INFO`; with the logger at `warn`, no record for a 200 reaches the `slog` handler, and the edge check of an unrouted request in `proxied` mode is not evaluated for a line the level drops.
- **Metric agreement:** after a mixed batch of routed requests, the number of lines per `(route, status)` equals the increase of `nazr_requests_total`.
- **Config** (`internal/config`): defaults, each invalid value, `none` for the skip list, the route-name list against the server's.
- **`auth`:** `OnKey` is called once for a found key and never for an unknown one, before a refusal; `WriteError` notes the code through two wrappers that have only `Unwrap` and is a no-op on a plain writer.
- **`cmd/nazr`:** `serve --print-config` lists the five variables (`serve_test.go`).

No fixture changes. No demo e2e spec is added: the log is not visible to a browser. The default is on, so `deploy/compose/smoke.sh` gains one check, in its base pass, that the API log holds an `access` line for the `/thumbmark` request it posted, found by its request id.

## 9. Documentation changes

- **`docs/protocol.md`:** the deviation bullet "There is no per-request access log…" is removed, whatever the default: the middleware exists, and the configuration reference states the default. The sentence "Every response carries an `X-Request-Id` header" gains its exceptions: `OPTIONS *` and the errors `net/http` writes before the handler is called. The routes section and the bullet "Wrong method on a known path returns the JSON 404 rather than 405" gain the mux's own answers of finding 1: `307` for an unclean path, `400` for a target `*`, `405` for `CONNECT`.
- **`docs/configuration.md`:** five rows in the Core table after `NAZR_LOG_FORMAT`, the five lines in the reference output, the invalid values in the opening paragraph, and a sentence at `NAZR_LOG_RETENTION` that it is unrelated to the request log.
- **`docs/operations.md`:** a new section "Logs" beside "Metrics": the field reference of 5.2, what is never logged, the address and user-agent forms with the unsalted-hash warning, levels, sampling and the skip list, the volume figures of 5.12, the synchronous write and the two delivery modes, that retention is the log pipeline, that a database deletion does not reach the log, how a line relates to `nazr_requests_total` and to `events.id`, what gets no line (5.8), and the plain-text lines of finding 2 for as long as they exist. The table under "What holds state" gains a row for the log.
- **`docs/widget.md`:** two sentences change. The `data-api-key` row says the key "appears in the frame URL, so it lands in nazr's access logs and browser history". The bound-value section says the value "can reach access logs and the browser's history". Both become: nazr's own request log never records a query string; the value still reaches the browser's history and the logs of any proxy, load balancer or CDN in front of nazr.
- **`docs/deploy-compose.md`** ("Logs and data"), **`docs/deploy-aws.md`** ("Metrics and logs") and **`docs/deploy-sst.md`** ("Health checks and logs"): that the output now includes one line per request; for compose that Docker does not rotate by default; for the two AWS pages that lines can be dropped under the ECS default delivery mode.
- **`deploy/compose/.env.example`:** five commented lines. CI fails without them (section 3.2).
- **`CLAUDE.md`:** one sentence in the connection-capture paragraph naming the request log and its settings prefix. It is a shared file; the edit is small.
- **The smoke check count.** With the smoke check of section 8 the count in `CLAUDE.md`, `CONTRIBUTING.md` and `docs/deploy-compose.md` rises from 41 to 42.
- **`deploy/compose/docker-compose.yml`:** gains `logging` options with a size limit for the `api` service (ruling 9). It is a deployment file, not a document.
- The parent spec is not edited. Its section 3.1 already says what this design builds.

## 10. Backward compatibility

- **Responses:** unchanged, except that the mux's own answers gain `X-Request-Id`.
- **Thumbmark, fixtures, stored rows, the widget token, siteverify:** unchanged.
- **Metrics:** unchanged names, labels and counts.
- **Log output:** with the log on by default, an upgrade adds lines with `msg` `access` to standard error. A pipeline that alerts on line count or treats every line as a failure sees the change. Existing lines are unchanged. The release notes say how to turn it off.
- **Exported Go API:** `auth.MiddlewareOptions` gains two fields, `OnKey` and `Logger`; `config` gains `AccessLogRoutes`, `AccessLogUnrouted` and `AccessLogSkipNone`; `auth.Middleware`, `auth.MiddlewareOpts` and `auth.WriteError` keep their signatures. `server.New` still returns an `http.Handler`.
- **Existing server tests** run with the default, since `defaultConfig` loads it. Those that log to `slog.DiscardHandler` are unaffected. Those that read a captured log (in `interact_test.go`, `canvas_probe_test.go`, `siteverify_test.go`, `widget_visitor_test.go`, `device_proof_test.go` and `edge_test.go`) search it for a message, filter by `level` `ERROR`, or assert that the edge secret is absent. An added `access` line at `INFO` or `WARN` changes none of those assertions, and the edge-secret test then also covers the access line. Confirmed by the build: the whole suite passes with the log at its default.
- **The three auth middleware lines** (`auth: key lookup failed`, `auth: rate limiter failed, allowing request`, `auth: touch key failed`) change form on upgrade: from the `log` package's plain text to the configured format and level, with a `request_id`.
- **Rollback:** setting `NAZR_ACCESS_LOG=off`, or running the previous version, restores today's output. There is no schema or data to undo.

## 11. Files

| File | Change |
|---|---|
| `apps/api/internal/server/accesslog.go` (new) | The record, the context key, `accessLog`, `accessWriter`, the counting body, the address and user-agent forms, truncation, sampling and level |
| `apps/api/internal/server/accesslog_test.go` (new) | Section 8 |
| `apps/api/internal/server/server.go` | `New` wraps the mux; `route` drops `requestID` and sets the route name; `recoverer` sets `panic` |
| `apps/api/internal/server/metrics.go` | `statusRecorder` gains `Flush` and `FlushError` |
| `apps/api/internal/server/edge.go` | The `edge` middleware stores its result on the record |
| `apps/api/internal/server/widget.go`, `siteverify.go`, `log.go` | Set `key_id` where a key is already resolved |
| `apps/api/internal/auth/middleware.go` | `OnKey` and `Logger`; the code note in `WriteError` |
| `apps/api/internal/config/config.go` | Five fields, validation, the route-name list, `none` for the skip list |
| `apps/api/cmd/nazr/serve.go` | The start-up warning for `NAZR_STORE_IP=hash` with `NAZR_ACCESS_LOG_IP=raw`, beside `logProxyNotices` |
| Tests in `internal/auth` (`accesslog_test.go`, new), `internal/config`, `cmd/nazr` | Section 8 |
| `deploy/compose/.env.example` | Five commented lines |
| `deploy/compose/smoke.sh` | One check in the base pass |
| `deploy/compose/docker-compose.yml` | `logging` options for the `api` service |
| Documents | Section 9 |

No migration. No change under `internal/conn`, `internal/fingerprint`, `packages/`, or `apps/demo`.

## 12. Alternatives considered

| Option | Why not chosen |
|---|---|
| The log inside `route`, beside `withMetrics` | Smallest change, and the route name is at hand. It misses the mux's own answers (finding 1), and they would stay without a request id |
| The key placed in the context by the auth middleware before its checks, read by an outer middleware | A context value set by an inner middleware is not visible to an outer one. It needs a mutable record either way |
| `NoteErrorCode` on `statusRecorder` itself | All three wrappers would have it and the walk would stop at the innermost, which is not the one the line reads. A separate outermost type has no such ambiguity |
| Parsing the response body for the error code | Works without touching `auth.WriteError`, but buffers part of every error body and depends on its encoding |
| An `X-Nazr-Error` response header read by the wrapper | Changes the wire for every error response |
| `Content-Length` as `bytes_in` | No body wrapper, but it is the client's claim, and it is `-1` for a chunked body |
| Leaving the client address to the operator's proxy log | In `terminate` mode there is no proxy: nazr terminates TLS itself, behind TCP passthrough on AWS. The address would be nowhere |
| Logging the query string with `k` and `b` redacted | A deny-list fails open when a parameter is added. Not reading the query cannot leak one |
| A separate logger, file or format for request lines | A second output to configure, rotate and document. One stream with a fixed `msg` is filterable |

## 13. Decisions

### 13.1 Made

The owner approved this design on 2026-12-31 and settled every open decision at its recommended baseline. The rulings, numbered as the open decisions were:

1. **On or off by default: on, `NAZR_ACCESS_LOG=all`.** The parent spec lists logging, refused requests were invisible, and an operator expects a server to log requests. The cost, about 0.4 KiB per request and an address-derived value in the log pipeline on upgrade, is accepted; ruling 9 bounds the compose stack's log, and the release notes say how to turn the log off.
2. **The client address form: `hash`.** It matches `events.ip_hash` and puts no address in the log. It is reversible for IPv4 while `NAZR_IP_HASH_SALT` is empty, which is the default; the documentation says to set the salt.
3. **Every route at `INFO`.** No lower level and no default skip for `/beacon`, `/log` or preflight. `NAZR_ACCESS_LOG_SKIP` is the operator's tool for them.
4. **The user agent form: `family`.**
5. **Sampling applies only to status below 400.** There is no second rate for refusals. To be revisited if a deployment reports a flood of refused requests filling its log.
6. **No JA4 on the line.** It is a client fingerprint, and the refusals where it would help are visible by address hash. This ruling concerns JA4 only; section 3.2 covers every other JA4+ method, and none is added.
7. **`nazr_requests_total` is unchanged.** The mux's own answers are logged under `unrouted` and not counted. `docs/operations.md` states the gap.
8. **A `Logger` field on `auth.MiddlewareOptions`.** The three middleware lines follow `NAZR_LOG_FORMAT` and `NAZR_LOG_LEVEL` and carry the request id. The three key-cache lines, the `widgettoken` line and `net/http`'s own stay plain text and are named in `docs/operations.md`. `slog.SetDefault` is not called.
9. **Log rotation in the compose file.** Since the log is on by default, the `api` service in `deploy/compose/docker-compose.yml` gets `logging` options with a size limit: the `json-file` driver, `max-size: 20m`, `max-file: 5`.

The author's calls in the draft, which the owner accepted with it:

- The line goes through `Deps.Logger` with `msg` `access`, in the format `NAZR_LOG_FORMAT` selects.
- The query string, `Referer`, bodies and every credential are never logged, with no setting to change that (5.3).
- `requestID` moves outside the mux, so the mux's own answers carry `X-Request-Id` (5.1). This is the one wire change.
- The key reaches the log through `OnKey` and is named for refusals after the lookup (5.5).
- The line carries an `error` code, noted by `auth.WriteError` through the response writer (5.5).
- An unrouted request gets its address from one edge evaluation after the mux returned (5.4).
- `statusRecorder` gains `Flush` and `FlushError`. No `Hijack` method is added (5.6).
- Health probes are skipped by default through `NAZR_ACCESS_LOG_SKIP=healthz,readyz`.
- Status 500 and above is logged at `WARN`, everything else at `INFO` (5.11).
- The line carries no thumbmark, visitor id or device hash, and no TLS mode.
- No migration, and nothing stored.

### 13.2 Open

None.

## 14. Left to the builder

- The names of the record type, its setters, the context key and the test helpers.
- Whether `recoverer`, `withMetrics` and `accessLog` share one recorder per request.
- Whether the record is pooled.
- The exact rounding of `duration_ms`.
- How truncation treats a value that is not valid UTF-8.
- The wording of the documentation.

## 15. What was verified and what was not

### 15.1 Verified against a primary source on 2026-12-31

The scratch tests were run for this document and are not in the repository.

| Fact | Source |
|---|---|
| The mux's own answers and `net/http`'s `OPTIONS *` (finding 1); a wrong method on a known path reaches the `/` pattern | A scratch test with the same pattern shapes over HTTP/1.1, Go 1.26.12; `ServeMux.ServeHTTP` and `serverHandler.ServeHTTP` in `net/http/server.go` |
| `http.ResponseController` reaches the server's writer through wrappers that have only `Unwrap`; a wrapper with `Flush` and no `FlushError` makes `ResponseController.Flush` return nil over a writer that cannot flush | A scratch test; `net/http/responsecontroller.go`, Go 1.26.12 |
| The `x/net/http2` response writer's method set; `runHandler` closes the stream's own body; `WriteTimeout` resets the stream | `golang.org/x/net@v0.65.0/http2/server.go`, the module version the API builds with |
| `net/http` finishes a request through its own `reqBody`; `http.Server` logs through the `log` package when `ErrorLog` is nil | `net/http/server.go`, Go 1.26.12 |
| When a request context is cancelled | The comment on `Request.Context` in `net/http/request.go`, Go 1.26.12 |
| `slog`'s JSON and text handlers escape a newline, a quote and an escape character; a record is one `Write` under the handler's mutex; `Logger` discards the handler's error | A scratch test; `log/slog/handler.go` and `logger.go`, Go 1.26.12 |
| Line size and per-line cost | A scratch benchmark; figures and conditions in 5.12 |
| Docker's `json-file` driver: `max-size` "Defaults to -1 (unlimited)" | `docs.docker.com/engine/logging/drivers/json-file/` |
| Docker: "By default, no log-rotation is performed"; the blocking default and the `non-blocking` mode with its 1 MB buffer | `docs.docker.com/engine/logging/configure/` |
| Amazon ECS: the default `mode` is `non-blocking` since 2025-06-25 unless `defaultLogDriverMode` is set; `max-buffer-size` defaults to `10m`; "Logs that cannot be stored are lost" | `docs.aws.amazon.com/AmazonECS/latest/APIReference/API_LogConfiguration.html` |
| When `@nazr/thumbmark` sends `/log` and `/beacon` (decision 3) | `packages/thumbmark/src/options.ts`, `utils/log.ts`, `utils/collect.ts`, `functions/index.ts`; `handleThumbmark` for the `collect` directive |

### 15.2 Inferred

- A request that fails before the handler is called gets no line (5.8). It follows from where the middleware sits; no test was run for each case.
- The mux's `400` for a target `*` and `405` for `CONNECT` are the same over HTTP/2. They were measured over HTTP/1.1 only. The `307` for an unclean path was measured over HTTP/2 by the build.
- No handler flushes, so no handler ends an HTTP/2 stream early by a flush. A `HEAD` response over 4 KiB does end its stream inside the handler, and that is a false positive of `aborted`: measured, sections 5.7 and 5.8.
- Under HTTP/1.1 the server's `ReadTimeout` and `WriteTimeout` cancel no handler.
- The container runtime's wrapping adds to each line's size. No figure is given.

### 15.3 Unverified

- How often the stock `@thumbmarkjs/thumbmarkjs` client sends `/log` and `/beacon` when pointed at nazr, and how long each browser caches a preflight.
- CloudWatch Logs ingestion and storage prices.
- Whether an address hash, a truncated address or a user-agent family is personal data under any particular law, and whether 24 and 48 bits are sufficient truncation for any particular regime.
- The throughput of the real server with the log on. The benchmark measured line formatting only.
- Whether the account setting `defaultLogDriverMode` is at its default in any given AWS account.

### 15.4 Checked in nazr's code

Read in the working tree at `7011808` with the uncommitted changes of 2026-12-31: `apps/api/internal/server` (`server.go`, `metrics.go`, `edge.go`, `clientip.go`, `cors.go`, `errors.go`, `health.go`, `static.go`, `log.go`, `beacon.go`, `helpers_test.go` and the cited parts of `widget.go`, `siteverify.go`, `thumbmark.go`), `apps/api/internal/auth/middleware.go`, `apps/api/internal/conn` (`holder.go`, `h2tee.go`, `http2legacy.go`), `apps/api/internal/config/config.go`, `apps/api/internal/ipintel/component.go`, `apps/api/internal/ua/ua.go`, `apps/api/cmd/nazr/serve.go`, the file list of `apps/api/migrations` and the `events` table in `00001_init.sql`, `deploy/compose` (`docker-compose.yml`, `.env.example`, `check-env-example.sh`, `smoke.sh` for its log checks), `deploy/terraform/aws/modules/service` (searched for logging settings), and the sentences section 9 changes in `docs/protocol.md`, `docs/widget.md`, `docs/operations.md`, `docs/configuration.md`, `docs/deploy-aws.md`, `docs/deploy-compose.md` and `docs/deploy-sst.md`.

### 15.5 Corrected by the build on 2026-12-31

The implementation follows this document. Where the text was wrong or silent against the code, the text was changed in the same change:

- **Section 5.8, `aborted` under HTTP/1.1.** The draft said a closed connection is noticed only once the request body has been read to its end. `net/http` also cancels the request context when a read of the body fails, so a client that leaves in the middle of a body it is still sending gives `aborted` true. Measured against the built binary in `plain` mode.
- **Sections 5.7, 5.8 and 15.2, `aborted` under HTTP/2.** The text said a reset stream gives `aborted` true and that `aborted` has no false positive. The review measured both against the built binary in `terminate` mode. A client that leaves in the middle of a body gave no `aborted` in 13 of 13 runs, because `x/net/http2` fails the body read before it cancels the context; the first build's single run had shown `aborted` true. A `HEAD` request answered with more than 4 KiB has `aborted` true although nothing went wrong. Under HTTP/1.1 a client that closes only its sending side is also marked. The code was not changed: `aborted` stays what section 5.2 defines, and the text and `docs/operations.md` now say what it can and cannot tell.
- **Section 5.6, the status after a flush.** The text gave `FlushError` as a bare call to the writer below. A flush sends the header, so the recorder now takes `200` as the first status when a flush succeeds before any status was set. Found by the review with a handler that flushes and then sets `500`, and one that flushes and then panics; both are tests now. No handler flushes today.
- **Section 5.9.** A request without a `User-Agent` has `ua_family` `other` and, in the `raw` form, no `user_agent` field. The start-up warning for `NAZR_STORE_IP=hash` with `NAZR_ACCESS_LOG_IP=raw` is not written when the log is off.
- **Section 5.10.** At a sample rate of 0 a line that sampling could drop is dropped without a draw. `none` in the skip list is valid only as the whole value.
- **Section 5.5.** The `Unwrap` walk of `auth.WriteError` is bounded.
- **Sections 9, 10 and 11.** `CONTRIBUTING.md` also states the smoke check count. The auth middleware's three lines change form on upgrade. The files table names the compose file and the new test file in `internal/auth`.
- **Sections 10 and 15.2.** The existing server tests were run with the log at its default and pass, and the mux's `307` was measured over HTTP/2.
- **Measured against the built binary:** a JSON line for a successful `/thumbmark` under the defaults was 419 bytes in `plain` mode and 420 in `terminate` mode, against the 423 of section 5.12, which was measured with a longer host and user-agent family.
