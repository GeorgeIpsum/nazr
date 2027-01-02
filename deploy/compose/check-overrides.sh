#!/usr/bin/env bash
# Static check of the compose files: the base file and each override must
# interpolate and merge (docker compose config), the overrides that need a
# variable must refuse to render without it, and NAZR_POSTGRES_PASSWORD must
# reach both PostgreSQL and the default NAZR_DATABASE_URL. Starts nothing.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
for tool in docker jq; do
  command -v "$tool" >/dev/null || { echo "FAIL: required tool not found: $tool" >&2; exit 1; }
done

# A .env beside the compose files would be read too; --env-file /dev/null keeps the check to the
# files and the variables set here. env -u drops what the caller exported.
clean() {
  env -u NAZR_ACME_DOMAINS -u NAZR_ACME_EMAIL -u NAZR_PROXY_SECRET -u NAZR_PROXY_SECRET_HEADER \
    -u NAZR_POSTGRES_PASSWORD -u NAZR_DATABASE_URL -u NAZR_VERSION "$@"
}

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok   - $*"; }

out=$(clean docker compose --env-file /dev/null -f docker-compose.yml config -q 2>&1) || fail "docker-compose.yml: $out"
ok "docker-compose.yml renders"
out=$(clean docker compose --env-file /dev/null -f docker-compose.yml -f compose.plain.yml config -q 2>&1) || fail "compose.plain.yml: $out"
ok "compose.plain.yml renders"
out=$(clean env NAZR_PROXY_SECRET=check-check-check-check docker compose --env-file /dev/null -f docker-compose.yml -f compose.proxied.yml config -q 2>&1) ||
  fail "compose.proxied.yml: $out"
ok "compose.proxied.yml renders with NAZR_PROXY_SECRET"
out=$(clean env NAZR_ACME_DOMAINS=nazr.example.com NAZR_ACME_EMAIL=ops@example.com docker compose --env-file /dev/null -f docker-compose.yml -f compose.ghcr.yml config -q 2>&1) ||
  fail "compose.ghcr.yml: $out"
ok "compose.ghcr.yml renders with NAZR_ACME_DOMAINS and NAZR_ACME_EMAIL"

# A refusal must be the one about the missing variable: any other failure would pass as one.
if out=$(clean docker compose --env-file /dev/null -f docker-compose.yml -f compose.proxied.yml config -q 2>&1); then
  fail "compose.proxied.yml rendered without NAZR_PROXY_SECRET"
fi
grep -q 'NAZR_PROXY_SECRET' <<<"$out" || fail "compose.proxied.yml failed for another reason than the missing NAZR_PROXY_SECRET: $out"
ok "compose.proxied.yml refuses to render without NAZR_PROXY_SECRET"
if out=$(clean env NAZR_ACME_EMAIL=ops@example.com docker compose --env-file /dev/null -f docker-compose.yml -f compose.ghcr.yml config -q 2>&1); then
  fail "compose.ghcr.yml rendered without NAZR_ACME_DOMAINS"
fi
grep -q 'NAZR_ACME_DOMAINS' <<<"$out" || fail "compose.ghcr.yml failed for another reason than the missing NAZR_ACME_DOMAINS: $out"
ok "compose.ghcr.yml refuses to render without NAZR_ACME_DOMAINS"
if out=$(clean env NAZR_ACME_DOMAINS=nazr.example.com docker compose --env-file /dev/null -f docker-compose.yml -f compose.ghcr.yml config -q 2>&1); then
  fail "compose.ghcr.yml rendered without NAZR_ACME_EMAIL"
fi
grep -q 'NAZR_ACME_EMAIL' <<<"$out" || fail "compose.ghcr.yml failed for another reason than the missing NAZR_ACME_EMAIL: $out"
ok "compose.ghcr.yml refuses to render without NAZR_ACME_EMAIL"

# What the ACME override must produce: the published image, no cert files, no certgen dependency.
json=$(clean env NAZR_ACME_DOMAINS=nazr.example.com NAZR_ACME_EMAIL=ops@example.com NAZR_VERSION=v9.9.9 \
  docker compose --env-file /dev/null -f docker-compose.yml -f compose.ghcr.yml config --format json)
echo "$json" | jq -e '.services.api | (.image == "ghcr.io/georgeipsum/nazr:v9.9.9") and (has("build") | not)
  and .environment.NAZR_TLS_CERT_FILE == "" and .environment.NAZR_TLS_KEY_FILE == ""
  and .environment.NAZR_ACME_DOMAINS == "nazr.example.com" and (.depends_on | has("certgen") | not)' >/dev/null ||
  fail "compose.ghcr.yml: unexpected api service: $(echo "$json" | jq -c .services.api)"
ok "compose.ghcr.yml runs the published image with ACME and without certgen"

# The password default is today's value, and a set value reaches both sides.
json=$(clean docker compose --env-file /dev/null -f docker-compose.yml config --format json)
echo "$json" | jq -e '.services.postgres.environment.POSTGRES_PASSWORD == "nazr"
  and .services.api.environment.NAZR_DATABASE_URL == "postgres://nazr:nazr@postgres:5432/nazr?sslmode=disable"' >/dev/null ||
  fail "default PostgreSQL password or URL changed: $(echo "$json" | jq -c '[.services.postgres.environment, .services.api.environment.NAZR_DATABASE_URL]')"
ok "the default PostgreSQL password and URL are unchanged"
json=$(clean env NAZR_POSTGRES_PASSWORD=check-pw_1 docker compose --env-file /dev/null -f docker-compose.yml config --format json)
echo "$json" | jq -e '.services.postgres.environment.POSTGRES_PASSWORD == "check-pw_1"
  and .services.api.environment.NAZR_DATABASE_URL == "postgres://nazr:check-pw_1@postgres:5432/nazr?sslmode=disable"' >/dev/null ||
  fail "NAZR_POSTGRES_PASSWORD did not reach PostgreSQL and the default URL"
ok "NAZR_POSTGRES_PASSWORD reaches PostgreSQL and the default NAZR_DATABASE_URL"

echo "RESULT: PASS"
