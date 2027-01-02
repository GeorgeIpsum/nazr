# Operations

This document covers running a nazr deployment after the first start: backup, restore, upgrade, rollback, retention and the deletion of a visitor's data, the metrics to watch, and the logs. The Compose commands assume the stack of [deploy-compose.md](deploy-compose.md), the AWS part the Terraform module of [deploy-aws.md](deploy-aws.md).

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

**A restore brings deleted data back.** The dump holds every row as it was, so visitors that retention had pruned and visitors that were deleted on request are there again. After a restore, repeat every deletion made since the dump was taken, from your own record of the requests; see [After a restore](#after-a-restore).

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

On a large database, run the migrations as their own step before the new version serves; see [Migrate first on a large database](#migrate-first-on-a-large-database).

The single API container is replaced, so there is a short interruption while it restarts and migrates.

Pin `NAZR_VERSION` to a release tag. With `latest`, which is the default of `compose.ghcr.yml`, a `pull` upgrades to whatever is newest, without a backup first.

#### Releases that change the thumbmark

A release in this table gives a browser a different thumbmark than the release before it. Stored hashes are not rewritten. A browser that still holds its `visitorId` keeps its visitor and gains the new thumbmark; a browser without one becomes a new visitor, and uniqueness scores shift until the old rows age past `NAZR_VISITOR_MATCH_WINDOW`. Thumbmarks and `fp` values that a consumer stored in its own database stop matching. Finish a rolling deployment of such a release without pausing between tasks: while old and new tasks run together, a browser with no stored id alternates between two visitors.

| Release | What changes | When | For whom |
|---|---|---|---|
| v0.2.0 | Every thumbmark, once: a key was removed from the server's `header` component. | When the server is upgraded. | Every visitor of the deployment, on every client version. |

The sync of `@nazr/thumbmark` from ThumbmarkJS v1.12.0 to v1.14.0 (package version 0.1.1) changes no thumbmark, for the fork and for the stock client. Client and server can be upgraded in either order.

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

Two consequences for the release that adds retention and deletion are under [Migrate first on a large database](#migrate-first-on-a-large-database) and [During a rolling deployment](#during-a-rolling-deployment). A restored snapshot brings deleted data back like a restored dump does; see [After a restore](#after-a-restore).

### Rollback

Setting `image` back and applying starts the earlier version against the migrated schema, which is not supported (see [Migrations](#migrations)). A full rollback is the earlier image together with the snapshot taken before the upgrade, restored as described above.

## Retention and deletion

nazr stores identifiers of browsers and devices: visitor ids, thumbmarks, device hashes, client addresses and their hashes. This section says how long each is kept, how to delete what is held about one visitor, and what a deletion does not reach.

### What is pruned, and when

Every `nazr serve` process runs the retention job once at start and then every hour. One replica prunes at a time: a run takes a PostgreSQL advisory lock, and a replica that finds it taken skips that run. The job deletes in short batches and needs no downtime.

| Data | Deleted when | Setting |
|---|---|---|
| Events (`events`) and widget reports (`widget_reports`) | The row is older than the setting | `NAZR_EVENT_RETENTION`, default `2160h`; `0` keeps them forever |
| Stored `/log` bodies (`client_logs`) | The row is older than the setting | `NAZR_LOG_RETENTION`; unset stores none |
| Frame visitors (`widget_visitors`) and their device hashes | No token was issued for the visitor within the window. A frame visitor that keeps returning also loses each device hash it has not shown within the window | `NAZR_VISITOR_MATCH_WINDOW`, default `720h`; cannot be switched off |
| Page visitors (`visitors`) and their thumbmark rows (`visitor_thumbmarks`, `thumbmark_counts`) | **Never, by default.** With the setting: a thumbmark row not seen for that long is deleted, and a visitor not seen for that long with no thumbmark row left is deleted | `NAZR_VISITOR_RETENTION`, default `0` |
| Signing keys | 24 hours after they were retired | none |
| UA and JA4 observations (`ua_ja4_observations`) | Never | none |
| Deletion audit rows (`deletion_log`) | Never | none |

- **"Seen" for a page visitor means a `/thumbmark` call** that resolved to it. A `/beacon`, a `/log` or a widget report does not keep a page visitor alive.
- **Set `NAZR_VISITOR_RETENTION`.** The default keeps every page visitor for as long as its key exists, so that an upgrade deletes nothing you did not choose to delete. Choose a value and set it. It must be at least `NAZR_VISITOR_MATCH_WINDOW`, or startup stops with an error.
- Between the match window and the visitor retention, a visitor is found only by the id its browser stored. After it, the stored id names nothing and the browser becomes a new visitor with a new `visitorId`.
- With visitor retention on, `uniqueness.visitors_total` counts the visitors seen within it and `visitors_sharing` the visitors that showed the thumbmark within it. Both can go down, where without it they only go up.
- **Visitor retention deletes no event.** An event can outlive its visitor. With `NAZR_EVENT_RETENTION=0`, events keep the ids of pruned visitors forever, and `serve` logs a warning at start.
- A widget report keeps the `visitor_id` and `device_hash` of a pruned frame visitor until the report itself is pruned under `NAZR_EVENT_RETENTION`.
- **`ua_ja4_observations` is an aggregate.** It counts `(JA4, UA family)` pairs over all traffic and holds no key, no visitor id and no address. It grows by one row per distinct pair, is never pruned, and a deletion does not change it.
- `deletion_log` holds no identifier of a visitor (see [the audit row](#the-audit-row)).
- Deleted rows are reclaimed by autovacuum. Disk space is not necessarily returned to the operating system.
- nazr takes session-level advisory locks, for this job and for migrations. A connection pooler in transaction mode between nazr and PostgreSQL breaks both.

The job logs `retention pruned rows` with the count per table when it deleted something, and reports every run in the [metrics](#reference).

### Switching visitor retention on

The first run after `NAZR_VISITOR_RETENTION` is set deletes the whole backlog, and the only way back is a restore. Look before you switch it on:

```bash
cd deploy/compose
docker compose exec -T -e NAZR_VISITOR_RETENTION=2160h api /nazr retention run --dry-run
```

```text
dry run: nothing was deleted; a run would delete
  events              0      NAZR_EVENT_RETENTION=2160h0m0s
  widget_reports      0      NAZR_EVENT_RETENTION=2160h0m0s
  client_logs         0      NAZR_LOG_RETENTION is off
  widget_visitors     12     NAZR_VISITOR_MATCH_WINDOW=720h0m0s
  visitors            48211  NAZR_VISITOR_RETENTION=2160h0m0s
  visitor_thumbmarks  61530  NAZR_VISITOR_RETENTION=2160h0m0s
```

`nazr retention run` reads the retention variables from its own environment, which is why the example passes the value with `-e`. Without `--dry-run` it is one run of the same job in the foreground, under the same lock: it exits with status 1 and the word `skipped` when a server is pruning at that moment.

Then set the variable for the service and restart. The backlog is deleted in the background. The job logs `retention is pruning visitors` once per 100 000 deleted visitors. A server's run spends at most 30 minutes on page visitors and continues where it stopped at the next hourly run, so retention can be late by the length of a pass and is never wrong. While a batch of thumbmark rows is open, a `/thumbmark` request with one of its thumbmarks waits for it; a batch is at most 256 rows. On a developer machine a pass over one million visitors with nothing to delete took 0.6 seconds and one that deletes half of them 24 seconds; over ten million, 6.5 seconds and 8 minutes. With 16 clients on one million visitors, the slowest request during such a pass took 244 ms and none failed.

### Deleting one visitor's data

A deletion removes everything nazr stores about the visitors that one identifier names, under one API key. It cannot be undone. There is no soft delete and no grace time.

**What you need from the consumer:** the key's id (`nazr keys list`; the id, not the key) and one of four identifiers.

| Identifier | Flag | Format | Where the consumer has it |
|---|---|---|---|
| Page visitor id | `--visitor` | 26-character ULID | `visitorId` in the `/thumbmark` response; the browser's `localStorage`; `correlation.page_visitor_id` from siteverify |
| Thumbmark | `--thumbmark` | 32 lowercase hexadecimal characters | `thumbmark` in the `/thumbmark` response; `correlation.page_thumbmark` from siteverify |
| Frame visitor id | `--frame-visitor` | 26-character ULID | The token's `vid`; `visitor_id` from the report and from siteverify |
| Device hash | `--device-hash` | 32 lowercase hexadecimal characters | The token's `fp`; `fingerprint` from the report and from siteverify |

The same browser under another key has other ids. Delete there separately. nazr cannot delete by client address, by request id, by a token's `jti`, or by a `metadata` or `bind` value.

**Step by step**, for a request that names a page visitor id:

1. Record the request in your own system. nazr's audit row holds no identifier, so your record is the only place that links the person to the deletion.
2. Dry run. A value of `-` is read from standard input, so that the identifier is in no shell history and no process list:

   ```bash
   cd deploy/compose
   echo 01KDZ3M8Q2X7W5T9R4B6N0PCAV | docker compose exec -T api /nazr visitors delete \
     --key 7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11 --visitor - --dry-run
   ```

   ```text
   dry run: nothing was deleted; a run would delete
     visitors               1
     visitor_thumbmarks     2
     events                 41
     widget_visitors        0
     widget_visitor_hashes  0
     widget_reports         0
     client_logs            0
   linked: 0 page visitors, 1 frame visitors
   ```

3. Decide about `linked`. A page visitor and a frame visitor of one browser share no identifier. Their one link is the widget's challenge id, when the page sent it as `nonce` with `/thumbmark`. `linked` counts the visitors of the other kind reached that way. `--follow-nonce` deletes them too. It is off by default because the page supplies the nonce and nazr does not verify that it came from the same browser: following it can reach a visitor that a page chose to name. Otherwise ask the consumer for the frame-side identifier (`vid` or `fp`) and delete it as its own request.
4. Run it without `--dry-run`. The output ends with `deletion id: <ULID>`. Store that id with your record of the request.
5. If the person's data may be under other keys, repeat there.

Exit status: `0` done, also when nothing matched (deleting twice is not an error); `1` an error; `2` a usage error; `3` refused by the guard below. `--json` prints the object of the [admin route](protocol.md#deleting-a-visitors-data).

**A thumbmark or a device hash can be shared** by identical devices. A deletion by one of them removes each selected visitor whole, with all its thumbmarks and events, not only the rows that carry the value. So it is guarded: if the value selects more than `--max-visitors` visitors (default 1), the command deletes nothing, says how many it selected and exits with status 3. Look at `--dry-run --max-visitors <n>`, then run with that value if these are the visitors you mean. One device can be several visitors, for example after it cleared its storage and returned later than the match window, so a refusal does not by itself mean that other people share the value.

**A visitor that retention already pruned is still found**, through the events or widget reports that carry its id. A report that earned no token names no visitor and is found only by its device hash.

**Stored `/log` bodies.** When `NAZR_LOG_RETENTION` is set, a page-side deletion also deletes the log rows whose `thumbmark` is one of the deleted visitors' thumbmarks, under the key and among the rows stored without a key (the nazr client sends no key with `/log`). A log stored after the deletion started stays until `NAZR_LOG_RETENTION` removes it.

**From a backend.** `POST /admin/keys/{id}/deletions` does the same for one visitor with the admin token; see [protocol.md](protocol.md#deleting-a-visitors-data). It works for at most 20 seconds per request and answers `"complete": false` when it needs another one.

#### Repeating an interrupted deletion

A deletion works in batches and deletes the rows that carry the identifier last. Run the same command again after an interrupt, an error, `the visitor is being visited, run again`, or `"complete": false` from the route: it finds what is left.

- Only a run that reaches its end writes the audit row and prints a deletion id. If a run was interrupted after its last batch and before the audit row, the repeat matches nothing and that deletion has no audit row. Your own record is what remains.
- A repeated deletion by thumbmark or device hash selects whatever holds the value at that time. If the same or an identical device has visited since, its new visitor is selected as well, and the guard may then refuse at the default of 1.
- With `--follow-nonce`, a deletion that is interrupted and not repeated before another deletion removes the other end of the link leaves the linked visitor in place, with part of its events or reports gone. Delete it by its own id.

#### The audit row

A completed deletion or key purge leaves one row in `deletion_log`, and the process logs one line, `visitor data deleted`, with the same fields: the `deletion_id`, the key id, the kind (`visitor`, `thumbmark`, `frame_visitor`, `device_hash` or `key_purge`), the actor (`cli` or `admin`), whether the nonce link was followed, the count per table, and for the route its `X-Request-Id`.

```bash
docker compose exec -T postgres psql -U nazr -c \
  "SELECT id, api_key_id, kind, actor, follow_nonce, counts, created_at FROM deletion_log ORDER BY created_at DESC LIMIT 20"
```

The row holds no identifier, no hash of one and no visitor id. It shows that a deletion of a kind ran under a key at a time and how many rows it removed; it cannot show which visitor it was. A dry run, a refusal, a request that matched nothing and an interrupted run write none. Retention writes none either: it is in the metrics and the log. A deletion made with the command is in no replica's metrics, because it ran in another process.

### Purging a key

`nazr keys purge <key-id>` deletes all visitor-linked data of one key: its events, widget reports, frame visitors, page visitors, thumbmark rows and the `/log` bodies stored with the key. Logs stored without a key cannot be attributed and stay until `NAZR_LOG_RETENTION` removes them. The key's row stays, and `nazr keys revoke` deletes no data at all.

```bash
docker compose exec -T api /nazr keys purge 7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11 --dry-run
docker compose exec -T api /nazr keys revoke 7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11
sleep 120
docker compose exec -T api /nazr keys purge 7b0e5a52-3d0c-4d5e-9d0a-0c4a0f3f8a11 --delete-key
```

- The key may be live while it is purged. Rows created during the purge are deleted if a later batch sees them and stay otherwise. **To purge to empty, revoke the key first and wait two minutes:** a revoked key can still be served from a key cache for that long.
- `--delete-key` also deletes the key's row, with its label, prefix and origins, after the data. It is refused, with nothing deleted, unless the key was revoked at least two minutes ago.
- A purge runs for as long as the key has data, so it has no admin route. It stops on an interrupt and can be run again. On a developer machine a key with two million rows (227 000 visitors, 621 000 events, 660 000 widget reports and the rest) was purged in 22 seconds; a key with tens of millions has not been measured. The `/log` bodies are found by a table scan.
- The audit row of a purge has the kind `key_purge` and outlives the key.

### What a deletion does not reach

Deletion is not opt-out. The browser is recorded again from its next visit. Nothing in nazr stops a deleted browser from being recorded: opting a person out is the host page's job, which is to not load the client for them.

- **The next visit.** The browser still sends its stored `visitorId`. It names nothing, so the browser becomes a new visitor: a new `visitorId` and `visitor.isNew: true`. The frame still sends its ticket, which names a visitor that no longer exists: the token carries a new `vid` with `vsrc: "new"`. An id is never reused, and nothing inside nazr links the new visitor to the deleted one. The thumbmark and the device hash are the same values as before, because they are computed from the browser. A consumer that stored the old thumbmark can still recognise the device; that is the consumer's data.
- **The browser's storage.** The page visitor id and the cached API response stay in the host origin's `localStorage` until the next `/thumbmark` response replaces them, and the continuity ticket stays in the frame's storage until the next ticket replaces it or it expires after `NAZR_VISITOR_MATCH_WINDOW`. nazr cannot reach either. Clearing the host origin's storage is the host page's code.
- **A response in flight.** A `/thumbmark` request that was being answered while the deletion ran can still return the old `visitorId`. Its event is not stored, and the id names nothing at the next call.
- **Widget tokens already issued.** A token cannot be recalled. Offline verification with the JWKS accepts a token of a deleted frame visitor, with its `fp` and `vid`, until its `exp`: at most `NAZR_WIDGET_TOKEN_TTL`, 5 minutes by default and never more than an hour. Siteverify refuses it at once with `invalid-token`, because its report row is gone.
- **Backups.** See [After a restore](#after-a-restore).
- **The process logs.** The request log holds `request_id`, which on `/thumbmark` is the event's id, and the client address in the form `NAZR_ACCESS_LOG_IP` selects. A deletion does not reach lines already written; see [the request log](#the-request-log).
- **Rate limit counters** in Redis or memory, keyed by client address for `/beacon` and `/log`. They expire within 60 seconds.
- **`ua_ja4_observations`**, which no row links to a visitor, and `api_keys.last_used_at`, a timestamp per key.
- **Rows under another API key**, apart from the `/log` bodies described above.
- **Whatever the consumer stored**: the ids, thumbmarks and tokens it received.

#### After a restore

A dump or snapshot taken before a deletion still holds the deleted rows, and visitors that retention had pruned. Restoring it brings them back.

- After a restore, repeat every deletion made since the backup was taken, from your own record of requests. nazr's audit rows cannot serve for that: they are restored to their old state with everything else, and they hold no identifier.
- Retention needs nothing: the next hourly run prunes again.
- Backups age out under your own schedule: the dumps you delete, or `db_backup_retention_days` (7 by default) in the Terraform module. Until then they hold the deleted data. Say so where you document your retention.

### Upgrading to the release that adds this

#### Migrate first on a large database

That release adds three indexes, two of them on `widget_reports`, and builds them without blocking writes (`CREATE INDEX CONCURRENTLY`). On a large `widget_reports` the builds can take longer than the five minutes a starting replica waits for the migration lock, and a health check that kills the migrating task in the middle of a build leaves an invalid index behind. On a developer machine both migrations took 2 seconds on a table of one million reports while the previous release was writing to it. Larger tables have not been measured.

So on a large database, run the migrations as their own step before the new version is rolled out:

```bash
docker run --rm -e NAZR_DATABASE_URL='postgres://...' ghcr.io/georgeipsum/nazr:<new tag> migrate
```

The migrations only add a table and indexes, so the tasks of the earlier version keep working against the migrated schema. An interrupted build is repaired by running `nazr migrate` again: the migration drops each index before it builds it.

The three commands refuse to run, before they delete anything, when the schema is older than these migrations, for example with `NAZR_AUTO_MIGRATE=false` and no `nazr migrate`.

#### During a rolling deployment

While tasks of both versions run, the old ones can still store an event for a visitor that a deletion has just removed, and they answer 503 where the new ones retry. A deletion is exact once every task is on the new version. **Switch on `NAZR_VISITOR_RETENTION` and run deletions after the rollout has finished.** The uniqueness counts stay exact during the rollout either way.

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
| `nazr_retention_runs_total` | counter | `result` | Runs of the [retention job](#what-is-pruned-and-when) in this replica |
| `nazr_retention_deleted_rows_total` | counter | `table` | Rows deleted by retention. The rows of a run that failed part of the way are counted too |
| `nazr_retention_last_success_timestamp_seconds` | gauge | none | Unix time of the last retention run that ended `ok` in this replica; `0` before the first |
| `nazr_retention_last_duration_seconds` | gauge | none | Duration of that run |
| `nazr_deletion_requests_total` | counter | `kind`, `result` | Requests to `POST /admin/keys/{id}/deletions` |
| `nazr_deletion_deleted_rows_total` | counter | `table` | Rows deleted by those requests |

The registry also has the standard Go runtime and process collectors (`go_*`, `process_*`).

Label values:

- `route` is a fixed name, never a path: `thumbmark`, `preflight` (the three `OPTIONS` routes), `beacon`, `log`, `widget_report`, `widget_interact`, `widget_jwks`, `widget_siteverify`, `widget` (loader, frame and bundles), `admin` (every `/admin/keys` route), `healthz`, `readyz`, `demo`, `root`, and `not_found` for everything else. No label carries a path, a key or an address.
- `kind` is `tls` or `h2` when nazr's own ClientHello or HTTP/2 capture failed, and `edge_ja4`, `edge_ja3`, `edge_order`, `edge_addr` or `edge_tls` for an edge value that failed validation in proxied mode. See [connection modes](protocol.md#connection-modes-and-fingerprint-capture).
- `trusted` is `true`, `false` or `unchecked`; `source` of `nazr_edge_header_order_total` is `edge`, `sniffed` or `fallback`. What they mean and what to expect is in [deploy-proxied.md](deploy-proxied.md).
- `op` is one of `touch_key`, `insert_event`, `dominant_canvas_probe`, `ua_ja4_families`, `has_recent_event`, `record_ua_ja4`, `log_key_lookup`, `insert_client_log`, `insert_widget_report`, `resolve_widget_visitor`, `upgrade_widget_report` and `widget_report_correlation`. A store failure that fails the request is not counted here: it is a 503 in `nazr_requests_total`.
- `result` of `nazr_retention_runs_total` is `ok`, `error`, or `skipped` when another replica held the retention lock. A run that stopped at its time budget is `ok`. With several replicas only the one that held the lock moves the success timestamp, so alert on the newest timestamp across replicas.
- `table` of `nazr_retention_deleted_rows_total` is `events`, `widget_reports`, `client_logs`, `widget_visitors`, `visitors` or `visitor_thumbmarks`. `table` of `nazr_deletion_deleted_rows_total` is one of the seven tables in the route's `deleted` object.
- `kind` of `nazr_deletion_requests_total` is `visitor`, `thumbmark`, `frame_visitor` or `device_hash`; `result` is `ok`, `dry_run`, `no_match`, `refused` (the `max_visitors` guard), `incomplete` (the 20-second budget ran out) or `error`. A request whose `kind` is none of the four is a 400 and is counted in `nazr_requests_total` only, so a value from a request body never becomes a label. A deletion or purge made with the command line runs in another process and is in no replica's metrics; it is in `deletion_log`.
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
| `NazrRetentionStale` | The newest successful retention run across all replicas is more than three hours old. The job runs hourly, so nothing has been pruned for at least two runs. A first run that deletes a large backlog can take longer than that and fires it once |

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
