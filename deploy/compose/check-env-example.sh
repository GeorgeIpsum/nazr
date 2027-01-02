#!/usr/bin/env bash
# Fails when .env.example and the variables the API reads have drifted apart:
# every NAZR_* name in an `env:"..."` tag of apps/api/internal/config/config.go
# needs a commented `# NAME=` line here, and every such line must name a
# variable the API reads or one that only the compose files use.
# Needs no Docker. Arguments, for testing: the config file, then the example file.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
CONFIG="${1:-../../apps/api/internal/config/config.go}"
EXAMPLE="${2:-.env.example}"
# Interpolated by the compose files, never read by the API.
COMPOSE_ONLY=(NAZR_POSTGRES_PASSWORD NAZR_VERSION)

read_names() { grep -oE "$1" "$2" | grep -oE 'NAZR_[A-Z0-9_]+' | sort -u; }

# No closing quote in the pattern: a tag with options (env:"NAZR_X,required") must count too.
config=$(read_names 'env:"NAZR_[A-Z0-9_]+' "$CONFIG") || { echo "FAIL: no env tags found in $CONFIG" >&2; exit 1; }
example=$(read_names '^# NAZR_[A-Z0-9_]+=' "$EXAMPLE") || { echo "FAIL: no '# NAZR_X=' lines found in $EXAMPLE" >&2; exit 1; }
allowed=$(printf '%s\n' "$config" "${COMPOSE_ONLY[@]}" | sort -u)

missing=$(comm -23 <(echo "$config") <(echo "$example"))
unknown=$(comm -13 <(echo "$allowed") <(echo "$example"))
status=0
if [ -n "$missing" ]; then
  echo "FAIL: read by the API but not listed in $EXAMPLE:" >&2
  echo "$missing" | sed 's/^/  /' >&2
  status=1
fi
if [ -n "$unknown" ]; then
  echo "FAIL: listed in $EXAMPLE but not read by the API or the compose files:" >&2
  echo "$unknown" | sed 's/^/  /' >&2
  status=1
fi
[ "$status" = 0 ] && echo "ok   - $EXAMPLE lists all $(echo "$config" | wc -l | tr -d ' ') variables of $CONFIG"
exit "$status"
