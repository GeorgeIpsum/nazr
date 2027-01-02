#!/usr/bin/env bash
# Shared by upstream-diff.sh and upstream-range.sh. Sourced, not run.
# Nothing here runs anything from an upstream clone: a clone is data.

PKG="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO="$(cd "$PKG/../.." && pwd)"
UPSTREAM_URL="https://github.com/thumbmarkjs/thumbmarkjs.git"

# Prints the names in UPSTREAM.exclude, one per line, without comments.
upstream_excludes() {
  sed -e 's/#.*$//' -e 's/[[:space:]]*$//' -e 's/^[[:space:]]*//' "$PKG/UPSTREAM.exclude" | grep -v '^$' || true
}

# Prints the tag in UPSTREAM.
upstream_tag() {
  tr -d '[:space:]' < "$PKG/UPSTREAM"
}

# format_tree <src dir> <out dir>
# Copies an upstream src/ to <out dir>/packages/thumbmark/src and rewrites it
# with this repository's Biome and biome.json, as the import did. Biome's
# output and exit code are discarded: upstream code has lint findings.
format_tree() {
  mkdir -p "$2/packages/thumbmark"
  cp -R "$1" "$2/packages/thumbmark/src"
  cp "$REPO/biome.json" "$2/biome.json"
  # Biome resolves biome.json from the cwd, so run it from the tree's root.
  (cd "$2" && "$REPO/node_modules/.bin/biome" check --write packages/thumbmark/src) >/dev/null 2>&1 || true
}
