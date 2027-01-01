# Operations

This document covers running a nazr deployment after the first start: backup, restore, upgrade, rollback, the metrics to watch, and the logs. The Compose commands assume the stack of [deploy-compose.md](deploy-compose.md), the AWS part the Terraform module of [deploy-aws.md](deploy-aws.md).

## What holds state

| Where | What | If it is lost |
|---|---|---|
| PostgreSQL | API keys (as hashes), siteverify secrets (as hashes), the widget signing keys with their private halves and HMAC secrets in plaintext, visitors, events, widget reports, frame visitors, the UA and JA4 observations | Every key, visitor id and signing key is gone. This is the only thing that must be backed up |
| Data directory (`NAZR_DATA_DIR`) | Downloaded IP lists and MaxMind databases; the ACME account and certificate under `acme/` when nazr's built-in ACME is used | Lists are downloaded again on start. A certificate is issued again, which counts against Let's Encrypt's rate limits |
| Redis (optional) | Rate-limit counters and the key cache | Nothing. nazr fails open and the counters start again |
| The process's standard error | Every log line, the [request log](#logs) included. nazr keeps none of it: no file, no rotation, no table | Whatever the log pipeline (the Docker logging driver, CloudWatch Logs) had not kept. Nothing nazr needs |
| Configuration | `NAZR_*` variables. `NAZR_IP_HASH_SALT` decides every `ip_identifier` and every stored IP hash | With another salt, earlier identifiers and hashes no longer match new ones |

**A database dump is as sensitive as the database.** It holds the signing keys' private halves and HMAC secrets unencrypted, so whoever can read a dump can mint widget tokens, challenges and continuity tickets. With `NAZR_STORE_IP=raw` (the default) it also holds client addresses. Encrypt dumps, restrict who can read them, and delete them on a schedule. See [the trust boundary](widget.md#trust-boundary-and-deployment).

Keep `NAZR_IP_HASH_SALT`, `NAZR_ADMIN_TOKEN` and the rest of the configuration (`deploy/compose/.env`, or the Terraform state and variables) with your other secrets. A dump does not contain them.

## Migrations

These rules decide how upgrade and rollback work:

- Migrations are embedded in the binary. `nazr serve` applies the pending ones on start when `NAZR_AUTO_MIGRATE` is `true` (the default), and `nazr migrate` applies them explicitly and prints `migrations applied; version <n>`. Running it again changes nothing and prints the version.
- A PostgreSQL advisory lock serialises concurrent starts, so several replicas can start at once. A replica waits up to five minutes for the lock.
- **nazr only migrates up.** No command reverts a migration.
- nazr does not compare the schema version with its own. `/readyz` does not check that migrations are current, and an older binary starts against a newer schema without an error. Whether it then works depends on what the newer migrations changed, and no release promises it.

So the only supported way back to an earlier version is to restore a dump taken before the upgrade.

## Docker Compose

The commands below use the default file. If you start the stack with other `-f` options, give the same ones to every command here: for the published image that is `-f docker-compose.yml -f compose.ghcr.yml`, run in `deploy/compose`. Without them `docker compose up -d` starts the source build with the self-signed certificate.

### Backup

```bash
docker compose -f deploy/compose/docker-compose.yml exec -T postgres \
  pg_dump -U nazr -d nazr -Fc > nazr-$(date +%Y%m%d-%H%M%S).dump
```

`pg_dump` reads one consistent snapshot, so the API can keep serving while it runs. The file is in PostgreSQL's custom format. Check that the command exited with 0 and that the file is not empty before you rely on it.

With nazr's built-in ACME, also keep a copy of the ACME directory, so a new host does not have to request a new certificate:

```bash
docker compose -f deploy/compose/docker-compose.yml cp api:/data/acme ./acme-backup
```

It contains the certificate's private key. The rest of `/data` is downloaded again and needs no backup.

### Restore

A restore replaces the whole database with the dump. Everything written after the dump is lost: events, visitors, and keys created since. A key that was revoked after the dump is active again, and a signing key rotated in after the dump is gone, so check both after a restore.

```bash
cd deploy/compose
docker compose stop api
docker compose up -d --wait postgres
docker compose exec -T postgres dropdb -U nazr --force nazr
docker compose exec -T postgres createdb -U nazr nazr
docker compose exec -T postgres pg_restore -U nazr -d nazr --no-owner --exit-on-error < nazr-20270101-120000.dump
docker compose up -d
```

The sequence is the same on a new host or a new `pgdata` volume: there `up -d --wait postgres` creates an empty `nazr` database, which the next two commands replace. Start the nazr version that wrote the dump, or a newer one; a newer one applies its pending migrations on start.

Verify the result:

```bash
curl -skf https://localhost/readyz | jq '{version, store}'
docker compose exec -T api /nazr keys list
docker compose exec -T api /nazr signing list
```

The key ids and the signing key ids must be the ones from before.

### Upgrade

1. Read the release notes of every release between your version and the new one.
2. Take a backup as above and keep it until the new version has run for a while.
3. Change the version.
   - Published image: set `NAZR_VERSION` to the new tag in `deploy/compose/.env`, then pull and restart:

     ```bash
     cd deploy/compose
     docker compose -f docker-compose.yml -f compose.ghcr.yml pull api
     docker compose -f docker-compose.yml -f compose.ghcr.yml up -d
     ```

   - Built from source: check out the new tag, sync the widget as in the [quick start](deploy-compose.md#quick-start), then `docker compose -f deploy/compose/docker-compose.yml up -d --build`.
4. Check the result. The API applies its migrations before it listens, so wait for `/readyz`:

   ```bash
   for i in $(seq 30); do curl -skf https://localhost/readyz && break; sleep 1; done
   curl -skf https://localhost/readyz | jq -r .version
   docker compose -f deploy/compose/docker-compose.yml exec -T api /nazr migrate
   ```

   `version` must be the new one, and `nazr migrate` prints the schema version.

The single API container is replaced, so there is a short interruption while it restarts and migrates.

Pin `NAZR_VERSION` to a release tag. With `latest`, which is the default of `compose.ghcr.yml`, a `pull` upgrades to whatever is newest, without a backup first.

### Rollback

1. Stop the API: `docker compose stop api`.
2. Set `NAZR_VERSION` back to the earlier tag (or check out the earlier tag for a source build).
3. Restore the dump taken before the upgrade, as in [Restore](#restore). Its last command starts the earlier version. For a source build, sync the widget again and make that last command `docker compose up -d --build`: without `--build` Compose reuses the image it already has under that tag, and with an unchanged `NAZR_VERSION` that is the newer build.

Data written between the upgrade and the rollback is lost. Starting the earlier image without restoring is not supported, for the reasons under [Migrations](#migrations).

If the compose file you go back to runs an earlier major version of PostgreSQL than the one that wrote the `pgdata` volume, its `postgres` container does not start on that volume. After step 2, run `docker compose down` and `docker volume rm nazr_pgdata`, then restore into the empty volume. See [PostgreSQL major versions](#postgresql-major-versions).

### PostgreSQL major versions

The PostgreSQL image does not convert a data directory written by another major version. The compose file moved from PostgreSQL 17 to 19 in v0.3.0, and from PostgreSQL 18 on the image keeps its data in a different place, so the `pgdata` volume is now mounted at `/var/lib/postgresql` and not at `/var/lib/postgresql/data`. A `pgdata` volume created by an earlier compose file makes the new `postgres` container exit at start with an error that names the old data.

To move across a major version, dump with the old stack and restore into an empty volume with the new one:

```bash
cd deploy/compose
# 1. With the OLD compose file still checked out:
docker compose exec -T postgres pg_dump -U nazr -d nazr -Fc > before-major.dump
docker compose down
# 2. Remove the old database volume. This deletes the database: check the dump first.
docker volume rm nazr_pgdata
# 3. Check out the NEW compose file, then restore as in "Restore".
```

Do the same whenever a later release changes the major version of the `postgres` image. Dependabot proposes such changes, so read an image bump in `docker-compose.yml` before you pull it into a running deployment.

## AWS (Terraform module)

### Backup

- The module's RDS instance has automated backups, which allow a restore to any point inside the retention time. The retention is `db_backup_retention_days`, 7 by default; `0` turns automated backups off.
- Take a manual snapshot before an upgrade. A manual snapshot is kept until you delete it:

  ```bash
  aws rds create-db-snapshot --db-instance-identifier <instance> --db-snapshot-identifier nazr-before-upgrade
  aws rds wait db-snapshot-available --db-snapshot-identifier nazr-before-upgrade
  ```

  The instance identifier starts with the module's `<name>-` (see [What gets created](deploy-aws.md#what-gets-created)); `aws rds describe-db-instances --query 'DBInstances[].DBInstanceIdentifier'` lists them.
- `terraform destroy` writes a final snapshot named `<name>-final`.
- Deletion protection is off by default. Set `db_deletion_protection = true` for a deployment that holds real data.
- The Terraform state holds the database password, the admin token and the TLS private key. Back it up with the backend's own means and protect it like the database.
- Snapshots are encrypted like the instance and hold the same secrets as a dump. Restrict who can restore or share them.

### Restore

RDS restores a snapshot, or a point in time, into a **new** instance (`aws rds restore-db-instance-from-db-snapshot`, `aws rds restore-db-instance-to-point-in-time`). The module has no input for a snapshot or for an external database: it creates its own instance and builds `NAZR_DATABASE_URL` from it. A restored instance is therefore outside the module, and there are two ways to use it:

- Copy the data into the module's instance with `pg_dump` and `pg_restore`, from a host inside the VPC that both database security groups admit. The module's database group accepts connections from the tasks only, so this needs a temporary rule. The tasks themselves have no shell and no PostgreSQL tools.
- Or bring the restored instance under Terraform yourself, in the place of the module's own. The module has no input for this, so it means changing the Terraform state by hand (`terraform import`). Read the plan before you apply it: Terraform replaces, and so deletes, an instance whose settings differ from the module's in a way that cannot be changed in place.

Neither path is automated by the module. Rehearse the one you choose before you need it.

### Upgrade

1. Read the release notes and take a manual snapshot.
2. Set `image` to the new release tag (a full reference such as `ghcr.io/georgeipsum/nazr:v0.3.0`) and run `terraform apply`. Without `image` the module uses the `latest` tag, and a task that starts later can then pull a newer version than the one you tested, so pin it.
3. ECS replaces the tasks in a rolling deployment (50 to 200 percent). The first new task applies the migrations on start; the others wait for the advisory lock. `apply` waits for a steady state, and the deployment circuit breaker rolls the tasks back to the previous task definition when the new ones never get healthy.

During the rolling deployment the tasks of the earlier version keep serving against the migrated schema until they are replaced. The circuit breaker rolls back tasks only, never the schema.

### Rollback

Setting `image` back and applying starts the earlier version against the migrated schema, which is not supported (see [Migrations](#migrations)). A full rollback is the earlier image together with the snapshot taken before the upgrade, restored as described above.

## Metrics

nazr serves Prometheus metrics at `/metrics` on its own listener, `NAZR_METRICS_ADDR` (default `127.0.0.1:9090`; `off` disables it). The listener has no authentication and is never the public one, so expose it to the scraper only.

- **Compose:** the stack sets `NAZR_METRICS_ADDR=0.0.0.0:9090` inside the container and publishes the port on the host's loopback, `127.0.0.1:9090`. Other containers of the stack reach it at `api:9090`.
- **AWS:** the module sets `127.0.0.1:9090`, so nothing outside the task can scrape it; see [Metrics and logs](deploy-aws.md#metrics-and-logs).

Each replica has its own counters. There is no aggregation in nazr.

### Reference

The request metrics cover the public listener only. Requests to the plain-HTTP redirect listener and to the metrics listener are not counted.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `nazr_requests_total` | counter | `route`, `status` | Requests by route and HTTP status code. A panic in a handler is counted as `500` |
| `nazr_request_duration_seconds` | histogram | `route` | Request latency by route, with the Prometheus default buckets (5 ms to 10 s) |
| `nazr_fingerprint_parse_errors_total` | counter | `kind` | Fingerprint capture failures on fingerprinted requests (`/thumbmark` and widget reports) |
| `nazr_classification_total` | counter | `tor`, `vpn`, `bot`, `datacenter`, `private_relay` | Classifications emitted by `/thumbmark`. Each label is `true` or `false` |
| `nazr_edge_requests_total` | counter | `trusted` | Proxied mode only: every request, by the result of the edge check |
| `nazr_edge_header_order_total` | counter | `source` | Proxied mode only: where `header.order` came from, per fingerprinted request |
| `nazr_rate_limiter_errors_total` | counter | none | Rate limiter failures. The request is allowed (nazr fails open), so limits are not enforced while this rises |
| `nazr_store_errors_total` | counter | `op` | Store failures that did not fail the request: the request was answered and the write or lookup was lost |
| `nazr_list_stale` | gauge | `source` | `1` when an intelligence source is not loaded or its last refresh failed, else `0` |

The registry also has the standard Go runtime and process collectors (`go_*`, `process_*`).

Label values:

- `route` is a fixed name, never a path: `thumbmark`, `preflight` (the three `OPTIONS` routes), `beacon`, `log`, `widget_report`, `widget_interact`, `widget_jwks`, `widget_siteverify`, `widget` (loader, frame and bundles), `admin` (every `/admin/keys` route), `healthz`, `readyz`, `demo`, `root`, and `not_found` for everything else. No label carries a path, a key or an address.
- `kind` is `tls` or `h2` when nazr's own ClientHello or HTTP/2 capture failed, and `edge_ja4`, `edge_ja3`, `edge_order`, `edge_addr` or `edge_tls` for an edge value that failed validation in proxied mode. See [connection modes](protocol.md#connection-modes-and-fingerprint-capture).
- `trusted` is `true`, `false` or `unchecked`; `source` of `nazr_edge_header_order_total` is `edge`, `sniffed` or `fallback`. What they mean and what to expect is in [deploy-proxied.md](deploy-proxied.md).
- `op` is one of `touch_key`, `insert_event`, `dominant_canvas_probe`, `ua_ja4_families`, `has_recent_event`, `record_ua_ja4`, `log_key_lookup`, `insert_client_log`, `insert_widget_report`, `resolve_widget_visitor`, `upgrade_widget_report` and `widget_report_correlation`. A store failure that fails the request is not counted here: it is a 503 in `nazr_requests_total`.
- `source` of `nazr_list_stale` is a source name as `/readyz` reports it, for example `tor`, `apple`, `datacenter`, `datacenter-2`, `vpn`, `vpn-2`, `GeoLite2-City`, `GeoLite2-ASN` and `ja4db`. A source that is disabled or not configured reports `1` permanently: `ja4db` without `NAZR_JA4DB_URL`, the GeoLite2 editions without MaxMind credentials, and anything named in `NAZR_LISTS_DISABLE`.

### Example scrape configuration and alerts

Three example files are in `deploy/compose`. They are examples to copy, not part of the default stack.

- [`alerts.example.yml`](../deploy/compose/alerts.example.yml): alert rules.
- [`prometheus.example.yml`](../deploy/compose/prometheus.example.yml): a configuration that scrapes `api:9090` as job `nazr` and loads the rules.
- [`compose.prometheus.example.yml`](../deploy/compose/compose.prometheus.example.yml): an override that runs Prometheus on the stack's network with both files:

  ```bash
  cd deploy/compose
  docker compose -f docker-compose.yml -f compose.prometheus.example.yml up -d
  ```

  Prometheus is then at `http://127.0.0.1:9091`. The override has no Alertmanager, so a firing alert is shown on the Alerts page and notifies nobody, and Prometheus keeps its data in the container.

The rules, with thresholds that are starting points and not measured values:

| Alert | Fires when |
|---|---|
| `NazrDown` | The scrape of an instance fails for 2 minutes |
| `NazrAbsent` | Prometheus has no `nazr` target at all for 5 minutes |
| `NazrServerErrors` | More than 1% of requests are answered with a 5xx status over 5 minutes. A database outage shows here, as 503 |
| `NazrListStale` | `nazr_list_stale` is `1` for 2 hours for a source outside the rule's exclusion list. The example excludes `ja4db` and the GeoLite2 editions; adjust the list to the sources you use |
| `NazrFingerprintParseErrors` | A `kind` fails more than once in ten seconds on average over 10 minutes |
| `NazrRateLimiterErrors` | The rate limiter returned errors in the last 5 minutes, so limits are not enforced |
| `NazrStoreErrors` | An `op` of `nazr_store_errors_total` rose in the last 10 minutes |
| `NazrSlowThumbmark` | The 99th percentile of `/thumbmark` latency is above 1 second for 10 minutes |

For proxied mode, add rules on `nazr_edge_requests_total{trusted="false"}` and on the `edge_*` kinds as described in [deploy-proxied.md](deploy-proxied.md).

Check a changed rules file before loading it:

```bash
promtool check rules deploy/compose/alerts.example.yml
```

## Logs

nazr writes every log line to standard error, as JSON by default (`NAZR_LOG_FORMAT=text` for readable output), at the level `NAZR_LOG_LEVEL`. It writes no file and keeps nothing: how long a line lives is decided by whatever collects the container's output.

There are three kinds of line: start-up notices and background work (retention, list refreshes, signing keys), failures, and the request log.

### The request log

One line with the message `access` for each request on the public listener, written when the handler returns. It is on by default (`NAZR_ACCESS_LOG=all`). The plain-HTTP redirect listener and the metrics listener are not logged, so a scrape of `/metrics` never appears.

```json
{"time":"2026-12-31T18:55:17.901234-05:00","level":"INFO","msg":"access","request_id":"01MB78F1MMNGVYNDSNMX75YAMX","route":"thumbmark","method":"POST","path":"/thumbmark","status":200,"bytes_in":1885,"bytes_out":2358,"duration_ms":11.903,"proto":"HTTP/2.0","host":"nazr.example.com","origin":"https://app.example.com","key_id":"98587885-6382-4168-b11b-aff46bd1fd8e","client_ip_hash":"15ebfe48a5ce9a3c","ua_family":"chrome"}
```

| Field | Present | Value |
|---|---|---|
| `request_id` | always | The ULID sent as `X-Request-Id`. For a successful `/thumbmark` it is also `requestId` in the response and `events.id` |
| `route` | always | The route name, the same value as the `route` label of `nazr_requests_total`; `unrouted` when the router answered by itself |
| `method` | always | The request method, at most 16 bytes |
| `path` | always | The request path, at most 256 bytes. Never the query string |
| `status` | always | The first status written. `200` when the handler wrote nothing. `0` when the request was aborted before anything was written |
| `error` | on a JSON error response | The `error` code of the body: `unauthorized`, `key_revoked`, `origin_not_allowed`, `rate_limited`, `payload_too_large`, `store_unavailable`, `signing_unavailable`, `bad_request`, `not_found` or `internal`. It tells the four kinds of `403` apart |
| `bytes_in` | always | Request body bytes the handlers read. Not the declared `Content-Length`: a request refused before its body is read has `0` |
| `bytes_out` | always | Response body bytes written. For a `HEAD` request this counts bytes that were not sent |
| `duration_ms` | always | Milliseconds from the request's arrival at the handler to the handler's return, with microsecond resolution. It does not include the final flush of the response |
| `proto` | always | `HTTP/1.1` or `HTTP/2.0` |
| `host` | when the request has one | The `Host` header, at most 255 bytes |
| `origin` | when the request has one | The `Origin` header, at most 256 bytes |
| `key_id` | when a key was resolved | The id of the API key (`api_keys.id`), never the key. It is present on a request that was refused after the lookup: a revoked key, an origin that is not allowed, a rate limit |
| `edge` | in `proxied` mode | `true`, `false` or `unchecked`: the result of the [edge check](deploy-proxied.md) |
| `client_ip_hash` | with `NAZR_ACCESS_LOG_IP=hash` | 16 hexadecimal characters: the value in `events.ip_hash` and `widget_reports.ip_hash`, and the response's `ip_identifier` |
| `client_ip` | with `truncated` or `raw` | The address with the host part zeroed, or the whole address |
| `ua_family` | with `NAZR_ACCESS_LOG_UA=family` | `chrome`, `edge`, `opera`, `samsung`, `firefox`, `safari`, `curl`, `wget`, `python`, `go`, `node`, `okhttp` or `other` |
| `user_agent` | with `raw`, when the request has one | The `User-Agent` header, at most 512 bytes |
| `aborted` | only when true | The request was cancelled before the handler returned, which usually means that the client went away. A hint and not a count: see below |
| `panic` | only when true | A handler panicked. The panic itself is logged in a line of its own, at `ERROR` |
| `sample_rate` | only on a sampled line | `NAZR_ACCESS_LOG_SAMPLE_RATE`, so that counts can be scaled |

A value longer than its limit is cut, at a character boundary, and nothing is appended.

**`aborted` is a hint, not a count.** It is as good as the detection of Go's HTTP servers:

- Over HTTP/1.1, a client that closes the connection in the middle of an upload is marked. So is a client that closes only its sending side after the request and still reads the response, when the handler is still at work at that moment.
- Over HTTP/2, a client that leaves in the middle of an upload usually is not marked: the handler sees the failed read and answers, with a `400` `bad_request` on `/thumbmark`, just before the cancellation arrives.
- Over HTTP/2, a `HEAD` request whose response body would be larger than 4 KiB is marked although the client received its whole response, because the stream ends when the header is sent. In practice that is `HEAD /admin/keys` with a long key list.

**What is never logged:** the `x-api-key` header, the `Authorization` header, the edge secret and every edge header value, the query string, the `Referer` header, request and response bodies (components, tokens, challenges, tickets, the verify secret), the thumbmark, the visitor id and the device hash. A key is named by `key_id` only; a key that is malformed or unknown leaves no trace of its value. There is no setting that changes this. Two things a reader should know: `path` is chosen by the client, so a client that puts a secret into a path gets it logged, and admin paths contain a key id (`/admin/keys/{id}`), which is not a secret.

**A client cannot forge or split a line.** `path`, `host`, `origin`, `method` and `user_agent` are chosen by the client. Both log formats escape a newline, a quote and a control character, and every such field has a length limit.

#### The client address and the user agent

`NAZR_ACCESS_LOG_IP` selects the form of the address, which is the one the handlers classify, rate-limit and store (in `proxied` mode, the address under the edge check):

- `hash` (the default) writes `client_ip_hash`. It lets you find the events and widget reports of the address a line names without the address being in the log. **Set `NAZR_IP_HASH_SALT`.** The salt is empty by default, and an unsalted hash of an IPv4 address can be reversed by hashing all 2^32 addresses. The same holds for `ip_identifier`, which is returned to the page.
- `truncated` writes `client_ip` with the host part zeroed: the first 24 bits of an IPv4 address, the first 48 bits of an IPv6 address. It groups the clients of one network and cannot be matched to a database row.
- `raw` writes the whole address. The setting is independent of `NAZR_STORE_IP`: with `NAZR_STORE_IP=hash` the database holds no raw address, and `raw` here would put into the log what you kept out of the database. nazr logs a warning at start for that combination and does not refuse it.
- `none` writes nothing about the address.

`NAZR_ACCESS_LOG_UA` selects `family` (the default), `raw` or `none`. `events.user_agent` and `widget_reports.user_agent` hold the whole string for requests that write a row, whatever this setting is.

Whether an address hash, a truncated address or a user-agent family is personal data under the law that applies to you is your assessment. This document makes no legal statement.

#### Levels, filtering and sampling

- A line is written at `INFO`, or at `WARN` when the status is 500 or above or a handler panicked. With `NAZR_LOG_LEVEL=warn` only those lines appear. The cause of a failure is logged by the handler at `ERROR`, with the same `request_id`.
- `NAZR_ACCESS_LOG=errors` keeps only a status of 400 and above and aborted or panicked requests. `off` writes nothing and installs no middleware.
- `NAZR_ACCESS_LOG_SKIP` lists route names that get no line, whatever their status. The default is `healthz,readyz`, so load-balancer probes are not logged; `none` logs every route. A skipped `/readyz` that answers `503` is still counted in `nazr_requests_total`, and the failed database ping is logged in a line of its own.
- `NAZR_ACCESS_LOG_SAMPLE_RATE` is the share of lines with a status below 400 that are written. A status of 400 and above is never sampled, so a flood of refused requests writes one line each: a `429` is logged, and `errors` does not reduce it either, since refusals are what it keeps. The controls for that case are `NAZR_LOG_LEVEL=warn` and `NAZR_ACCESS_LOG=off`.
- The settings are read at start. Changing one needs a restart.

#### Volume, and what a slow log does

A line is about 0.4 KiB in the JSON format: about 420 bytes for a successful `/thumbmark` with the default settings. That is about 0.42 GB per million logged requests before whatever the container runtime adds around each line. A key at the default rate limit of 600 requests per minute, sustained, writes 864,000 lines and about 365 MB a day.

The line is written synchronously, in the request's own goroutine, before the response is flushed. If standard error stops accepting writes, every request waits at its end. What happens then depends on the log driver:

- **Docker** delivers in blocking mode by default, so nazr waits for the daemon. Docker's `json-file` driver also does not rotate by default. `deploy/compose/docker-compose.yml` therefore gives the `api` service `max-size: 20m` and `max-file: 5`, at most 100 MB; change them there. A stack started from an older copy of the file has no limit.
- **Amazon ECS** uses the `non-blocking` mode by default (since 2025-06-25, unless the account setting `defaultLogDriverMode` says otherwise), with a 10 MB buffer. A request does not wait, and lines that do not fit the buffer are lost. CloudWatch Logs bills ingestion by volume.

A write that fails loses the line and changes nothing for the request. The lines of requests in flight are lost when the process is killed.

#### Retention and deletion

`NAZR_EVENT_RETENTION` and `NAZR_LOG_RETENTION` do not apply to the request log. They prune database tables, and `NAZR_LOG_RETENTION` is about the debug logs a client posts to `/log`. The request log's retention is your log pipeline's: the Docker driver's limits, CloudWatch's `log_retention_days`, or whatever collects the output.

The line holds no thumbmark, no visitor id and no device hash. It is still linked to a visitor in two ways: the `request_id` of a `/thumbmark` line is the id of its event row, and with `hash` or `raw` the address matches the rows of that address. **Deleting rows from the database, by retention or otherwise, does not reach lines already written.** Afterwards the `request_id` of those lines matches no row; with `hash` or `raw` the lines still name the address until the pipeline drops them. `none` or `truncated` avoids the address part.

#### How it relates to the metrics

- With `NAZR_ACCESS_LOG=all`, a sample rate of 1 and a route that is not skipped, there is exactly one line per increment of `nazr_requests_total`, with the same `route` and `status`. The one exception is a panic after the status was written: the metric counts `500` and the line has the status that was sent, with `panic` true.
- **`unrouted` lines have no counterpart in `nazr_requests_total`.** The answers the router writes itself (`307` for a path that is not clean, `400` for a request target `*`, `405` for `CONNECT`; see [protocol.md](protocol.md#routes)) are logged and not counted, so a client probing with such requests is visible in the log only.
- `duration_ms` starts slightly earlier than `nazr_request_duration_seconds`, before the router's match.
- Use the metrics for rates and alerts: they are complete under sampling and filtering. Use the log to answer "which request". `request_id` is the `X-Request-Id` a client received, the `requestId` of a `/thumbmark` response, `events.id`, and the `request_id` of every failure line, so one value finds all of them. nazr generates the id; an `X-Request-Id` request header is not read.

#### What gets no line

A request that never reaches the handler: a TLS handshake that fails, a request line or header block that does not parse, a header block over 64 KiB, a connection that sends nothing within 10 seconds, an HTTP/2 connection error, and `OPTIONS *`, which Go's `net/http` answers itself. A request cut off by shutdown after the 15-second drain gets no line either.

### Lines that are not in the configured format

A few lines are written as plain text whatever `NAZR_LOG_FORMAT` and `NAZR_LOG_LEVEL` say, so a pipeline that parses standard error as JSON must tolerate them:

- The errors Go's `net/http` and `x/net/http2` write themselves, for example a failed TLS handshake (`http: TLS handshake error from ...`).
- Four of nazr's own: `auth: key cache invalidate failed`, `auth: redis key cache get failed`, `auth: redis key cache set failed` and `widgettoken: signing key refresh failed`.

The three lines of the key check (`auth: key lookup failed`, `auth: rate limiter failed, allowing request`, `auth: touch key failed`) follow the configured format and level and carry the `request_id`.
