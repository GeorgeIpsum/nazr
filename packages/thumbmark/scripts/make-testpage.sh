#!/usr/bin/env bash
# Create testpage/ for Playwright e2e (mirrors upstream's Makefile `bld` step,
# which copied the UMD bundle into ./testpage). Specs load /index.html (which
# exposes the global ThumbmarkJS), /dist/thumbmark.umd.js and /dist/thumbmark.esm.js. Idempotent.
#
# dist/ is rebuilt when dist/thumbmark.umd.js is missing or older than any file
# the build reads (src/, the Rollup config, the obfuscation script, package.json
# and the tsconfig), so the e2e never runs against a bundle from older source.
set -euo pipefail

PKG="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PKG"

BUILD_INPUTS=(src rollup.config.mjs scripts/obfuscate.mjs package.json tsconfig.json)
if [ ! -f dist/thumbmark.umd.js ] || [ ! -f dist/thumbmark.esm.js ]; then
  echo "make-testpage: dist/ is missing, building" >&2
  pnpm build
else
  newer="$(find "${BUILD_INPUTS[@]}" -type f -newer dist/thumbmark.umd.js -print -quit)"
  if [ -n "$newer" ]; then
    echo "make-testpage: dist/ is older than $newer, rebuilding" >&2
    pnpm build
  fi
fi

rm -rf testpage
mkdir -p testpage/dist
cp dist/thumbmark.umd.js testpage/dist/thumbmark.umd.js
cp dist/thumbmark.umd.js testpage/thumbmark.umd.js
# The readable ESM build, so e2e can check the obfuscated UMD against it.
cp dist/thumbmark.esm.js testpage/dist/thumbmark.esm.js
cat > testpage/index.html <<'HTML'
<!doctype html>
<html>
  <head><meta charset="utf-8"><title>thumbmark e2e</title></head>
  <body>
    <script src="/dist/thumbmark.umd.js"></script>
  </body>
</html>
HTML
# Strict CSP (no unsafe-eval): the obfuscated bundle must run without eval.
cat > testpage/csp.html <<'HTML'
<!doctype html>
<html>
  <head>
    <meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="script-src 'self'">
    <title>thumbmark e2e csp</title>
  </head>
  <body>
    <script src="/dist/thumbmark.umd.js"></script>
  </body>
</html>
HTML
