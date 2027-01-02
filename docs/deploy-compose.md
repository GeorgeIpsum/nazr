# Deploying with Docker Compose

The compose stack in `deploy/compose` runs nazr, PostgreSQL and a one-shot certificate generator. It starts on a fresh machine with no `.env` file: a self-signed certificate is generated, migrations run on start, and `/readyz` returns 200.

## Quick start

Prerequisites: Docker with Compose v2.24.4 or newer (for `env_file.required` and the `!override` tag), plus `curl` and `jq` for the smoke script.

The image embeds the [widget](widget.md) only if its assets were synced into `apps/api` before the build. With Node 26 and pnpm, run this once first, and again after widget changes:

```bash
pnpm install && pnpm build --filter=@nazr/widget && pnpm --filter @nazr/api sync-widget
```

Without it the widget routes (`/widget/v1/*`) return 404 while everything else works.

The image is built from `apps/api/Dockerfile` with the repository root as its build context. Besides the `/nazr` binary and an empty `/data` it holds `/licenses`: the repository's `LICENSE` and `NOTICE`, the ThumbmarkJS notice, and the licence files of the Go distribution, of every Go module linked into the binary and of the npm packages bundled into the widget. The image has no shell, so copy the directory out to read it: `id=$(docker create nazr-api:dev) && docker cp "$id:/licenses" . && docker rm "$id"`.

```bash
docker compose -f deploy/compose/docker-compose.yml up -d --build
for i in $(seq 30); do curl -skf https://localhost/readyz && break; sleep 1; done
```

Compose healthchecks already gate the API: it starts only after PostgreSQL is healthy and the certificate has been generated. `up -d` returns before the API is listening and has migrated, so the loop polls `/readyz` for up to 30 seconds.

The API is then at `https://localhost` (port 443, with a 308 redirect from port 80). Metrics are on `http://127.0.0.1:9090/metrics`, bound to localhost only. Create an API key with:

```bash
docker compose -f deploy/compose/docker-compose.yml exec -T api /nazr keys create --label mysite
```

It prints the API key, then the key's siteverify secret (for [widget](widget.md) tokens), then an `id  prefix  label` line. Only the first line is the API key; both secrets are shown once. The API creates its widget signing key on first start.

To verify the stack end to end, run `pnpm smoke:compose` on a throwaway stack: one freshly brought up with `up -d --build` for the test. By default (`KEEP=0`) it runs `down -v` on the whole stack on exit, deleting its data and any key you created; `KEEP=1 pnpm smoke:compose` leaves it running for debugging. After a complete run, what is left running is the plain stack of the fourth pass, on port 8080, not the default one; a run that failed earlier leaves the stack of the pass it failed in. `docker compose -f deploy/compose/docker-compose.yml up -d` restores the normal stack. The Redis container of the second pass stays up after that; `docker compose -f deploy/compose/docker-compose.yml --profile redis rm -sf redis` removes it. The script (`deploy/compose/smoke.sh`) checks `/readyz`, creates a key, posts a stock request over HTTP/2, asserts the thumbmark, the JA4 and HTTP/2 fingerprints and the new/returning visitor flow, deletes that visitor with `nazr visitors delete` and asserts that its stored id then gets a new one, reads `/metrics`, exercises the widget routes (loader, frame, JWKS, `report`, `siteverify` and `interact`), and checks `/healthz`, the 308 redirect from port 80, that `/admin/keys` answers 404 while no admin token is set, and that `/beacon` and `/log` answer 204 to a malformed body, and it finds the request log line of the first `/thumbmark` request in the API logs by its request id. A second pass restarts the API with the `redis` profile, `NAZR_REDIS_URL=redis://redis:6379` and an admin token, checks `/thumbmark` again, asserts that `/admin/keys` lists the keys with the token and answers 403 without it or with a wrong one, and asserts Redis holds `nazr:*` keys. A third pass restarts the API from `compose.proxied.yml` and posts twice with a JA4 header and a client-address header, once with the edge secret and once without it. It asserts that the supplied address and JA4 are used only in the first response, and that `nazr_edge_requests_total` on `/metrics` counts trusted requests and rises for `trusted="false"` with the second. A fourth pass restarts the API from `compose.plain.yml` and asserts that `/readyz` reports `tls_mode` `plain` and that a `/thumbmark` response on port 8080 has no `tls` or `h2` component. That is 44 checks in all. Every pass also fails if `permission denied` appears in the API logs. The base pass expects the stack as it starts with no `.env`: an admin token set there fails the 404 check.

Two more scripts check the files without starting anything, and CI runs both before the smoke test. `bash deploy/compose/check-env-example.sh` fails when `.env.example` and the `NAZR_*` variables the API reads (`apps/api/internal/config/config.go`) differ. `bash deploy/compose/check-overrides.sh` renders the base file and each override with `docker compose config`, and asserts that `compose.proxied.yml` and `compose.ghcr.yml` refuse to render without the variables they require, what `compose.ghcr.yml` produces, and that `NAZR_POSTGRES_PASSWORD` reaches both PostgreSQL and the default database URL. `compose.ghcr.yml` is rendered but never started by a test: starting it needs the published image and a public host for ACME.

## Profiles

- `dev`: publishes PostgreSQL on `127.0.0.1:5432` (`--profile dev`). Without it, 5432 is not exposed.
- `redis`: starts `redis:8.12.2-alpine`. Set `NAZR_REDIS_URL=redis://redis:6379` to use it for the shared rate limiter and key cache:

  ```bash
  NAZR_REDIS_URL=redis://redis:6379 docker compose -f deploy/compose/docker-compose.yml --profile redis up -d
  ```

## Configuration

Compose defaults are inline in `docker-compose.yml`. Copy `deploy/compose/.env.example` to `deploy/compose/.env` and uncomment lines to override them; every `NAZR_*` variable the API reads is listed (see [configuration.md](configuration.md)), and `check-env-example.sh` keeps it so. Two more are read only by the compose files: `NAZR_VERSION` and `NAZR_POSTGRES_PASSWORD`. Images are pinned to a tag and a digest (`postgres:19.0-alpine`, `redis:8.12.2-alpine`, `alpine/openssl:3.5.9`, `alpine/socat:1.8.1.3`); Dependabot proposes updates, and the tag and digest are bumped together. When `redis` is enabled the API waits for Redis to be healthy. Set `NAZR_VERSION` to change the image tag and reported version.

`NAZR_POSTGRES_PASSWORD` is the password of the bundled PostgreSQL (default `nazr`). The compose file gives it to PostgreSQL and puts it in the default `NAZR_DATABASE_URL`, so set it in `.env`, or export it for every `docker compose` command, and leave `NAZR_DATABASE_URL` unset. Two limits:

- PostgreSQL reads it only when the `pgdata` volume is first initialised. On a stack that already has data, changing it changes the URL but not the server, and the API can no longer log in. Change the server first (`docker compose -f deploy/compose/docker-compose.yml exec postgres psql -U nazr -c "ALTER USER nazr PASSWORD '...'"`), or start from a fresh volume.
- It goes into the URL unescaped. Use letters, digits and `-`, `.`, `_`, `~` only.

PostgreSQL is not published outside the compose network unless the `dev` profile is on, but set a password of your own for anything other than a local test.

## TLS certificate

The `certgen` service runs once before the API and writes a 10-year self-signed certificate for `localhost` (SAN `DNS:localhost,IP:127.0.0.1`) to the `certs` volume, only if it is missing. Browsers and `curl` will warn about it; use `curl -k` locally.

The key is written with mode 0644 because the API image runs as distroless `nonroot` and reads it from a shared volume. The volume is mounted read-only into the API and is not otherwise exposed, but anything that can mount the volume can read the key. Do not reuse this certificate outside local testing.

To use a real certificate:

- Replace the `certs` volume with a bind mount of a directory holding your `cert.pem` and `key.pem` (readable by uid 65532), or set `NAZR_TLS_CERT_FILE` and `NAZR_TLS_KEY_FILE` to other paths in `.env`. Files are reloaded on `SIGHUP` and every 12 hours.
- Or let nazr obtain one with ACME: set `NAZR_ACME_DOMAINS` and `NAZR_ACME_EMAIL` and make ports 80 and 443 reachable.
- Or terminate TLS elsewhere. `compose.plain.yml` switches to `NAZR_TLS_MODE=plain` on port 8080:

  ```bash
  docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/compose.plain.yml up -d
  ```

  Plain mode captures no JA4 or HTTP/2 fingerprints.
- Or run behind an edge that terminates TLS and reports what it saw in headers. `compose.proxied.yml` switches to `NAZR_TLS_MODE=proxied` on port 8080:

  ```bash
  docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/compose.proxied.yml up -d
  ```

  It has no default secret and refuses to start until `NAZR_PROXY_SECRET` is set in `.env` or the environment. See [deploy-proxied.md](deploy-proxied.md).

  The override defaults `NAZR_PROXY_SECRET_HEADER` to `x-origin-verify`; the other files do not. nazr requires both variables or neither in every TLS mode, so with only `NAZR_PROXY_SECRET` in `.env` the base stack and `compose.plain.yml` exit at start. Set both in `.env`, or keep the secret out of `.env` and pass it in the environment when you run the proxied variant.

  The override publishes plain HTTP on port 8080 on all interfaces. The origin therefore stays directly reachable (direct callers are served as untrusted), and the secret crosses the hop from the edge unencrypted. Restrict port 8080 to the edge.

## Pointing the demo at it

The endpoint is `https://localhost`. The demo (`apps/demo`, a Vite app) calls it from the browser:

```bash
pnpm install && pnpm --filter @nazr/thumbmark build
KEY=$(docker compose -f deploy/compose/docker-compose.yml exec -T api /nazr keys create --label demo | head -1)
echo "$KEY"
pnpm --filter @nazr/demo dev
```

The first command builds the client that the demo imports. `echo` prints the key, which is shown only once: paste it into the demo. The demo runs on `http://localhost:5173`.

1. Visit `https://localhost/healthz` once and accept the self-signed certificate; otherwise the browser blocks the demo's cross-origin requests.
2. Open the demo, keep the endpoint `https://localhost`, paste the key and press Run. A wrong key or disallowed origin shows a red "Unauthorized" panel.
3. The "simple request" box sends no key (a proxy in front must inject it). "Clear visitor" removes the client's `thumbmark_*` localStorage keys.

## Logs and data

```bash
docker compose -f deploy/compose/docker-compose.yml logs -f api
```

Logs are JSON by default (`NAZR_LOG_FORMAT=text` for readable output), and include one line per request, the [request log](operations.md#logs) (`NAZR_ACCESS_LOG`, on by default). Docker's `json-file` driver does not rotate by default, so the compose file limits the `api` service's log to five files of 20 MB (`logging` in `docker-compose.yml`); older lines are dropped. Raise the limit there, or ship the output elsewhere, if you need the lines for longer. The `nazrdata` volume (`/data`) holds downloaded IP lists and MaxMind databases, so they survive restarts; PostgreSQL data lives in `pgdata`. Set `NAZR_MAXMIND_ACCOUNT_ID` and `NAZR_MAXMIND_LICENSE_KEY` to enable GeoLite2 downloads.

## Running the published image

`deploy/compose/compose.ghcr.yml` is an override that runs the released image (`ghcr.io/georgeipsum/nazr:${NAZR_VERSION:-latest}`) instead of building from source, and uses nazr's built-in ACME (Let's Encrypt) instead of the self-signed certificate. In `deploy/compose/.env` (mode 0600, never committed) set `NAZR_VERSION` (pin the release tag; the override defaults to `latest`), `NAZR_ACME_DOMAINS`, `NAZR_ACME_EMAIL`, `NAZR_ADMIN_TOKEN`, `NAZR_IP_HASH_SALT` and `NAZR_POSTGRES_PASSWORD` (before the first start: PostgreSQL applies it only to a new `pgdata` volume), point the domain's DNS at the host, then:

```bash
cd deploy/compose
docker compose -f docker-compose.yml -f compose.ghcr.yml up -d
```

The override clears `NAZR_TLS_CERT_FILE` and `NAZR_TLS_KEY_FILE` (nazr prefers cert files over ACME, and an empty value in `.env` would fall back to the base file's default), stores the ACME account and certificate under `/data/acme` on the `nazrdata` volume, and drops the `certgen` dependency. Ports 80 and 443 must be reachable from the internet, and `NAZR_HTTP_ADDR` must stay `:80`: it serves the ACME HTTP-01 challenge.

Releases after v0.1.0 carry a build provenance attestation. Check an image against it with:

```bash
gh attestation verify oci://ghcr.io/georgeipsum/nazr:<tag> --repo GeorgeIpsum/nazr
```

v0.1.0 predates attestations, so it has none. Pinning `NAZR_VERSION` to a release tag is the recommended setting.

### IPv6 clients

**The stack does not handle IPv6 clients correctly as shipped.** The compose file defines no network, so the services run on Compose's default bridge network, and that network is IPv4-only unless IPv6 is enabled on it. The following is Docker's expected behaviour; it has not been measured in this repository.

- Docker publishes ports 443 and 80 on the host's IPv6 addresses as well. A client that connects over IPv6 is forwarded by Docker's userland proxy to the container's IPv4 address, so nazr sees the bridge gateway (a private address such as `172.18.0.1`) as the client. On a host where the userland proxy is off, such a client may not connect at all.
- Every IPv6 visitor then has the same private address. `info.ip_address` and the `ip` component show it, there is no country or ASN, and the Tor, VPN, datacenter and Private Relay lists never match, so the classification of these visitors has no IP intelligence behind it.
- The per-address limit on `/beacon` and `/log` puts all IPv6 visitors in one bucket.
- `siteverify` with `remoteip` answers `remoteip-mismatch` for them: the host's backend sees the visitor's IPv6 address and nazr stored the gateway's.

There are two ways out:

- Publish no `AAAA` record for the nazr hostname. Clients then connect over IPv4, which the stack handles.
- Enable IPv6 in the Docker daemon and on the compose network (`enable_ipv6: true` on the `default` network, in an override file), so that the container has an IPv6 address of its own and sees the client's. This needs a Linux host with routable IPv6 and has not been tested with this stack. Check the result with a `/thumbmark` request over IPv6: `info.ip_address.ip_address` must be the client's address.

The AWS module avoids the question: its load balancer is IPv4-only and the module creates only an `A` record.

## Backups and upgrades

Backup, restore, upgrade and rollback are in [operations.md](operations.md), with the metrics reference and example alert rules.

## Teardown

```bash
docker compose -f deploy/compose/docker-compose.yml --profile redis --profile dev down -v
```

`-v` deletes the certificate, database and downloaded data. Omit it to keep them.
