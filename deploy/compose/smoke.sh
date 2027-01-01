#!/usr/bin/env bash
# End-to-end smoke test for the compose stack. Assumes the stack is already up
# (docker compose -f deploy/compose/docker-compose.yml up -d --build).
# The second pass restarts the API with Redis and an admin token, the third from compose.proxied.yml
# (proxied mode on plain HTTP, port 8080) and the fourth from compose.plain.yml (plain HTTP, port 8080).
# The stack is torn down on exit (down -v); KEEP=1 leaves it running.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
ROOT="$(cd ../.. && pwd)"
BODY="$ROOT/apps/api/testdata/requests/stock-client-body.json"
COMPOSE=(docker compose -f docker-compose.yml)

for tool in curl jq docker; do
  command -v "$tool" >/dev/null || { echo "FAIL: required tool not found: $tool" >&2; exit 1; }
done

cleanup() {
  if [ "${KEEP:-0}" = 1 ]; then
    echo "KEEP=1: leaving the stack running"
  else
    "${COMPOSE[@]}" --profile redis --profile dev down -v >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

PASSED=0
fail() { echo "FAIL: $*" >&2; echo "RESULT: FAIL (${PASSED} checks passed before failure)" >&2; exit 1; }
ok() { PASSED=$((PASSED + 1)); echo "ok   - $*"; }

wait_ready() {
  local url="${1:-https://localhost}" i code
  for i in $(seq 1 90); do
    code=$(curl -sk -o /dev/null -w '%{http_code}' "$url/readyz" || true)
    [ "$code" = 200 ] && return 0
    sleep 1
  done
  return 1
}

check_widget() {
  local key="$1" secret="$2" h b code
  h=$(curl -sk -D - -o /dev/null https://localhost/widget/v1/loader.js)
  echo "$h" | head -n1 | grep -q ' 200' || fail "[base] loader.js not 200: $h"
  echo "$h" | grep -iq '^content-type: *text/javascript' || fail "[base] loader.js content-type: $h"
  ok "[base] widget loader.js 200 text/javascript"

  h=$(curl -sk -D - "https://localhost/widget/v1/frame?k=$key")
  echo "$h" | head -n1 | grep -q ' 200' || fail "[base] widget frame not 200: $h"
  echo "$h" | grep -q 'data-challenge="' || fail "[base] widget frame lacks data-challenge"
  echo "$h" | grep -q 'data-worker="' || fail "[base] widget frame lacks data-worker"
  echo "$h" | grep -i '^content-security-policy:' | grep -q "worker-src 'self'" || fail "[base] widget frame CSP lacks worker-src 'self'"
  ok "[base] widget frame 200 with challenge, worker and worker-src CSP"

  h=$(curl -sk -D - https://localhost/widget/v1/jwks.json)
  echo "$h" | head -n1 | grep -q ' 200' || fail "[base] jwks not 200: $h"
  echo "$h" | grep -iq '^cache-control:.*max-age=3600' || fail "[base] jwks cache-control: $h"
  b=$(curl -sk https://localhost/widget/v1/jwks.json)
  echo "$b" | jq -e '.keys[0].kty == "EC" and .keys[0].crv == "P-256"' >/dev/null || fail "[base] jwks key shape: $b"
  ok "[base] widget jwks.json 200, EC P-256, max-age=3600"

  b=$(curl -sk -w '\n%{http_code}' -X POST https://localhost/widget/report -H "x-api-key: $key" \
    -H 'content-type: application/json' --data '{"challenge":"x.y","pow":"0","components":{}}')
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 200 ] || fail "[base] widget report status $code: $b"
  echo "$b" | jq -e '.verdict == "invalid"' >/dev/null || fail "[base] widget report verdict: $b"
  ok "[base] widget report 200 verdict=invalid"

  b=$(curl -sk -w '\n%{http_code}' -X POST https://localhost/widget/v1/siteverify \
    -H 'content-type: application/json' --data "{\"secret\":\"$secret\",\"token\":\"a.b.c\"}")
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 200 ] || fail "[base] siteverify status $code: $b"
  echo "$b" | jq -e '.error_codes == ["invalid-token"]' >/dev/null || fail "[base] siteverify body: $b"
  ok "[base] siteverify 200 invalid-token"

  b=$(curl -sk -w '\n%{http_code}' -X POST https://localhost/widget/v1/siteverify \
    -H 'content-type: application/json' --data '{"secret":"nzs_bogus","token":"a.b.c"}')
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 401 ] || fail "[base] bogus siteverify status $code: $b"
  echo "$b" | jq -e '.error_codes == ["invalid-secret"]' >/dev/null || fail "[base] bogus siteverify body: $b"
  ok "[base] siteverify bogus secret 401 invalid-secret"

  b=$(curl -sk -w '\n%{http_code}' -X POST https://localhost/widget/interact -H "x-api-key: $key" \
    -H 'content-type: application/json' --data '{"challenge":"x.y","pow":"0","trace":{}}')
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 200 ] || fail "[base] widget interact status $code: $b"
  echo "$b" | jq -e '.verdict == "invalid" and (has("token") | not)' >/dev/null || fail "[base] widget interact body: $b"
  ok "[base] widget interact 200 verdict=invalid, no token"
}

# The routes that need no key: liveness, the port 80 redirect, the admin routes with no token
# configured, and the two endpoints that swallow whatever a client sends.
check_surface() {
  local b code
  b=$(curl -sk -w '\n%{http_code}' https://localhost/healthz)
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 200 ] && [ "$b" = ok ] || fail "[base] /healthz answered $code: $b"
  ok "[base] /healthz 200 ok"

  b=$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' 'http://localhost/thumbmark?smoke=1') || fail "[base] port 80 did not answer"
  [ "$b" = '308 https://localhost/thumbmark?smoke=1' ] || fail "[base] port 80 answered '$b', expected a 308 to https://localhost/thumbmark?smoke=1"
  ok "[base] port 80 redirects to https with a 308"

  # The token the redis pass configures, so a 404 says the routes are off and not that the token is wrong.
  # It is sent from the variable: gitleaks reports a literal bearer token in a curl command.
  b=$(curl -sk -w '\n%{http_code}' https://localhost/admin/keys -H "authorization: Bearer $ADMIN_TOKEN")
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 404 ] || fail "[base] /admin/keys answered $code, expected 404 with no admin token (is NAZR_ADMIN_TOKEN set in .env or the environment?): $b"
  ok "[base] /admin/keys 404 with no admin token configured"

  code=$(curl -sk -o /dev/null -w '%{http_code}' -X POST https://localhost/beacon -H 'content-type: text/plain' --data 'not json')
  [ "$code" = 204 ] || fail "[base] /beacon with a malformed body answered $code, expected 204"
  ok "[base] /beacon malformed body 204"

  code=$(curl -sk -o /dev/null -w '%{http_code}' -X POST https://localhost/log -H 'content-type: text/plain' --data 'not json')
  [ "$code" = 204 ] || fail "[base] /log with a malformed body answered $code, expected 204"
  ok "[base] /log malformed body 204"
}

# The redis pass also sets NAZR_ADMIN_TOKEN, so the admin routes exist there.
check_admin() {
  local token="$1" wrong="wrong-$1" b code
  b=$(curl -sk -w '\n%{http_code}' https://localhost/admin/keys -H "authorization: Bearer $token")
  code=${b##*$'\n'}; b=${b%$'\n'*}
  [ "$code" = 200 ] || fail "[admin] /admin/keys with the token answered $code: $b"
  echo "$b" | jq -e 'any(.[]; .label == "smoke-base") and all(.[]; (has("key") or has("secret")) | not)' >/dev/null ||
    fail "[admin] /admin/keys does not list the smoke-base key, or returns a plaintext: $b"
  ok "[admin] /admin/keys with the token lists the keys without plaintexts"

  code=$(curl -sk -o /dev/null -w '%{http_code}' https://localhost/admin/keys)
  [ "$code" = 403 ] || fail "[admin] /admin/keys without a token answered $code, expected 403"
  code=$(curl -sk -o /dev/null -w '%{http_code}' https://localhost/admin/keys -H "authorization: Bearer $wrong")
  [ "$code" = 403 ] || fail "[admin] /admin/keys with a wrong token answered $code, expected 403"
  ok "[admin] /admin/keys 403 without the token and with a wrong one"
}

check_api() {
  local pass="$1" key secret keyid created r1 r2 r3 id1 id2 id3 del m logs rid
  wait_ready || fail "[$pass] /readyz did not return 200 within 90s"
  ok "[$pass] /readyz 200"

  created=$("${COMPOSE[@]}" exec -T api /nazr keys create --label "smoke-$pass")
  key=$(echo "$created" | sed -n 1p | tr -d '\r\n')
  secret=$(echo "$created" | sed -n 2p | tr -d '\r\n')
  [ -n "$key" ] || fail "[$pass] could not create API key"
  ok "[$pass] key created"

  post() {
    curl -sk --http2 -X POST https://localhost/thumbmark \
      -H "x-api-key: $key" -H 'content-type: application/json' --data-binary "@$BODY"
  }
  r1=$(post)
  echo "$r1" | jq -e '.thumbmark | test("^[0-9a-f]{32}$")' >/dev/null || fail "[$pass] thumbmark format: $r1"
  ok "[$pass] thumbmark is 32 hex"
  if [ "$pass" = base ]; then
    echo "$r1" | jq -e '.components.tls.ja4 | type == "string" and length > 0' >/dev/null || fail "[$pass] missing tls.ja4: $r1"
    ok "[$pass] components.tls.ja4 present"
    echo "$r1" | jq -e '.components.h2.fingerprint | type == "string" and length > 0' >/dev/null || fail "[$pass] missing h2.fingerprint: $r1"
    ok "[$pass] components.h2.fingerprint present"
    echo "$r1" | jq -e '.info.visitor.isNew == true' >/dev/null || fail "[$pass] first visit not new: $r1"
    ok "[$pass] first visit isNew=true"
    r2=$(post)
    echo "$r2" | jq -e '.info.visitor.isNew == false' >/dev/null || fail "[$pass] second visit still new: $r2"
    id1=$(echo "$r1" | jq -r '.visitorId')
    id2=$(echo "$r2" | jq -r '.visitorId')
    [ -n "$id1" ] && [ "$id1" != null ] && [ "$id1" = "$id2" ] || fail "[$pass] visitorId changed: $id1 vs $id2"
    ok "[$pass] second visit isNew=false, same visitorId"
    # Deletion on request. The id goes in on standard input, as the docs tell operators to do it.
    keyid=$(echo "$created" | sed -n 3p | awk '{print $1}')
    del=$(echo "$id1" | "${COMPOSE[@]}" exec -T api /nazr visitors delete --key "$keyid" --visitor - --json 2>/dev/null) ||
      fail "[$pass] nazr visitors delete failed: $del"
    echo "$del" | jq -e '.complete and .matched and .deleted.visitors == 1 and .deleted.visitor_thumbmarks == 1 and .deleted.events == 2 and (.deletion_id | length == 26)' >/dev/null ||
      fail "[$pass] nazr visitors delete result: $del"
    ok "[$pass] nazr visitors delete removed the visitor, its thumbmark row and its two events"
    # The browser still sends the id it stored. It names nothing now.
    r3=$(jq -c --arg v "$id1" '.visitorId = $v' "$BODY" | curl -sk --http2 -X POST https://localhost/thumbmark \
      -H "x-api-key: $key" -H 'content-type: application/json' --data-binary @-)
    id3=$(echo "$r3" | jq -r '.visitorId')
    echo "$r3" | jq -e '.info.visitor.isNew == true' >/dev/null && [ -n "$id3" ] && [ "$id3" != null ] && [ "$id3" != "$id1" ] ||
      fail "[$pass] the deleted visitor came back: $id1 then $r3"
    ok "[$pass] after the deletion the old visitorId gets a new one, isNew=true"
    m=$(curl -sf http://127.0.0.1:9090/metrics) || fail "[$pass] /metrics did not answer"
    grep -q nazr_requests_total <<<"$m" || fail "[$pass] /metrics lacks nazr_requests_total"
    ok "[$pass] /metrics has nazr_requests_total"
    check_widget "$key" "$secret"
    check_surface
  fi
  # Captured first: at the end of a pipe grep -q can stop the writer, and pipefail then hides the match.
  logs=$("${COMPOSE[@]}" logs api 2>&1) || fail "[$pass] could not read the API logs: $logs"
  if grep -q 'permission denied' <<<"$logs"; then
    fail "[$pass] 'permission denied' found in API logs"
  fi
  ok "[$pass] no 'permission denied' in API logs"
  if [ "$pass" = base ]; then
    # The request log is on by default: the first /thumbmark has one line, found by its request id.
    rid=$(echo "$r1" | jq -r '.requestId')
    grep -qE "\"msg\":\"access\",\"request_id\":\"$rid\",\"route\":\"thumbmark\".*\"status\":200" <<<"$logs" ||
      fail "[$pass] no access line for the /thumbmark request $rid in the API logs"
    ok "[$pass] the API log has the access line of the /thumbmark request"
  fi
}

# Set for the API only in the redis pass; the base pass sends it to routes that must be off.
ADMIN_TOKEN=smoke-admin-token
check_api base

echo "--- redis pass ---"
out=$(NAZR_REDIS_URL=redis://redis:6379 NAZR_ADMIN_TOKEN=$ADMIN_TOKEN "${COMPOSE[@]}" --profile redis up -d 2>&1) || fail "[redis] could not start the redis pass: $out"
check_api redis
check_admin "$ADMIN_TOKEN"
keys=$("${COMPOSE[@]}" exec -T redis redis-cli dbsize | tr -dc '0-9')
[ "${keys:-0}" -ge 1 ] || fail "[redis] redis dbsize is ${keys:-empty}, expected >= 1"
ok "[redis] redis dbsize=$keys"
[ -n "$("${COMPOSE[@]}" exec -T redis redis-cli --scan --pattern 'nazr:*' | head -n1)" ] || fail "[redis] no nazr:* keys in redis"
ok "[redis] nazr:* keys present"

# edge_count LABEL prints nazr_edge_requests_total{trusted="LABEL"}, 0 when the series is absent.
edge_count() {
  local m
  m=$(curl -sf http://127.0.0.1:9090/metrics) || return 1
  awk -v s="nazr_edge_requests_total{trusted=\"$1\"}" '$1 == s { n = $2 } END { print n + 0 }' <<<"$m"
}

check_proxied() {
  # The JA4 test vector has a line to itself: gitleaks reports it when it directly follows $NAZR_PROXY_SECRET.
  local ja4=t13d1516h2_8daaf6152771_02713d6af862
  local url=http://localhost:8080 secret=$NAZR_PROXY_SECRET
  local created key trusted untrusted before after logs
  wait_ready "$url" || fail "[proxied] /readyz did not return 200 within 90s"
  ok "[proxied] /readyz 200"

  created=$("${PROXIED[@]}" exec -T api /nazr keys create --label smoke-proxied)
  key=$(echo "$created" | sed -n 1p | tr -d '\r\n')
  [ -n "$key" ] || fail "[proxied] could not create API key"
  ok "[proxied] key created"

  # Every post carries the edge headers; only the first carries the secret.
  ppost() {
    curl -s -X POST "$url/thumbmark" -H "x-api-key: $key" -H 'content-type: application/json' \
      -H "x-ja4: $ja4" -H 'x-client-addr: 198.51.100.10:46532' "$@" --data-binary "@$BODY"
  }
  trusted=$(ppost -H "x-origin-verify: $secret")
  echo "$trusted" | jq -e '.thumbmark | test("^[0-9a-f]{32}$")' >/dev/null || fail "[proxied] thumbmark format: $trusted"
  ok "[proxied] with the secret: thumbmark is 32 hex"
  echo "$trusted" | jq -e '.info.ip_address.ip_address == "198.51.100.10"' >/dev/null || fail "[proxied] client address not taken from the edge header: $trusted"
  ok "[proxied] with the secret: client address is the supplied one"
  echo "$trusted" | jq -e --arg ja4 "$ja4" '.components.tls.ja4 == $ja4' >/dev/null || fail "[proxied] tls.ja4 not taken from the edge header: $trusted"
  ok "[proxied] with the secret: components.tls.ja4 is the supplied one"

  # The readiness probes count as untrusted too, so only the change over the next post says anything.
  before=$(edge_count false) || fail "[proxied] /metrics did not answer"
  untrusted=$(ppost)
  echo "$untrusted" | jq -e '(.thumbmark | test("^[0-9a-f]{32}$")) and .info.ip_address.ip_address != "198.51.100.10" and (.components | has("tls") | not)' >/dev/null ||
    fail "[proxied] request without the secret was rejected or its edge headers were honoured: $untrusted"
  ok "[proxied] without the secret: served, edge headers ignored"

  after=$(edge_count false) || fail "[proxied] /metrics did not answer"
  [ "$after" -gt "$before" ] || fail "[proxied] the post without the secret was not counted as trusted=false: $before before, $after after"
  after=$(edge_count true) || fail "[proxied] /metrics did not answer"
  [ "$after" -ge 1 ] || fail "[proxied] /metrics counts no nazr_edge_requests_total trusted=true"
  ok "[proxied] /metrics counts trusted and untrusted requests"

  logs=$("${PROXIED[@]}" logs api 2>&1) || fail "[proxied] could not read the API logs: $logs"
  if grep -q 'permission denied' <<<"$logs"; then
    fail "[proxied] 'permission denied' found in API logs"
  fi
  ok "[proxied] no 'permission denied' in API logs"
}

echo "--- proxied pass ---"
PROXIED=(docker compose -f docker-compose.yml -f compose.proxied.yml)
# Exported, so that up, exec and logs all interpolate the override (it refuses to run without
# NAZR_PROXY_SECRET), and set here, so that the caller's environment cannot change what the pass sends.
# Other proxied-mode variables in deploy/compose/.env (NAZR_PROXY_PRESET, NAZR_JA4_HEADER,
# NAZR_PROXY_HASH_TLS, NAZR_TRUSTED_PROXIES) still reach the API and can fail this pass.
export NAZR_PROXY_SECRET_HEADER=x-origin-verify NAZR_PROXY_SECRET=smoke-smoke-smoke-smoke NAZR_CLIENT_ADDR_HEADER=x-client-addr
out=$("${PROXIED[@]}" up -d 2>&1) || fail "[proxied] could not start the API from compose.proxied.yml: $out"
check_proxied

check_plain() {
  local url=http://localhost:8080 b created key r logs
  wait_ready "$url" || fail "[plain] /readyz did not return 200 within 90s"
  b=$(curl -s "$url/readyz")
  echo "$b" | jq -e '.tls_mode == "plain" and .store == "ok"' >/dev/null || fail "[plain] /readyz body: $b"
  ok "[plain] /readyz 200, tls_mode=plain"

  created=$("${PLAIN[@]}" exec -T api /nazr keys create --label smoke-plain)
  key=$(echo "$created" | sed -n 1p | tr -d '\r\n')
  [ -n "$key" ] || fail "[plain] could not create API key"
  ok "[plain] key created"

  r=$(curl -s -X POST "$url/thumbmark" -H "x-api-key: $key" -H 'content-type: application/json' --data-binary "@$BODY")
  echo "$r" | jq -e '(.thumbmark | test("^[0-9a-f]{32}$")) and (.components | (has("tls") or has("h2")) | not)' >/dev/null ||
    fail "[plain] thumbmark format, or a tls or h2 component on plain HTTP: $r"
  ok "[plain] thumbmark is 32 hex, no tls or h2 component"

  logs=$("${PLAIN[@]}" logs api 2>&1) || fail "[plain] could not read the API logs: $logs"
  if grep -q 'permission denied' <<<"$logs"; then
    fail "[plain] 'permission denied' found in API logs"
  fi
  ok "[plain] no 'permission denied' in API logs"
}

echo "--- plain pass ---"
PLAIN=(docker compose -f docker-compose.yml -f compose.plain.yml)
# The proxied pass exported an edge secret and its header. compose.plain.yml does not pass them
# on, but unset them so that nothing of the proxied pass can reach this one.
unset NAZR_PROXY_SECRET_HEADER NAZR_PROXY_SECRET NAZR_CLIENT_ADDR_HEADER
out=$("${PLAIN[@]}" up -d 2>&1) || fail "[plain] could not start the API from compose.plain.yml: $out"
check_plain

echo "RESULT: PASS ($PASSED checks)"
