#!/usr/bin/env bash
# Print a unified diff of upstream ThumbmarkJS src/ vs this fork's src/.
# Usage: upstream-diff.sh [tag]   (default: contents of UPSTREAM)
#
# NOTE: on import, this repo's Biome (`biome check --write`) rewrote all
# upstream source (import type, let->const, import order, formatting). To avoid
# a noise-only diff, the upstream clone's src/ is first copied to
# <tmp>/packages/thumbmark/src, the root biome.json is copied to <tmp>/biome.json,
# and Biome is run on it before diffing. Exit code is 0 even if the diff is
# non-empty (inspection tool, not a check).
#
# The names in UPSTREAM.exclude are left out of the diff: what nazr added and
# what the fork refuses from upstream. To see what changed in upstream between
# two tags, use upstream-range.sh.
set -euo pipefail

# shellcheck source=upstream-lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/upstream-lib.sh"
tag="${1:-$(upstream_tag)}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

git clone --quiet -c advice.detachedHead=false --depth 1 --branch "$tag" "$UPSTREAM_URL" "$tmp/clone"

format_tree "$tmp/clone/src" "$tmp/norm"

excludes=()
while IFS= read -r name; do
  excludes+=("--exclude=$name")
done < <(upstream_excludes)

cd "$tmp/norm/packages/thumbmark"
diff -ruN "${excludes[@]}" src "$PKG/src" | sed "s#$PKG/src#ours/src#g" || true
