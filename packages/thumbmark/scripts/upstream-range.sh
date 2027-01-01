#!/usr/bin/env bash
# Show what changed in upstream ThumbmarkJS between two tags and prepare the
# two source trees a sync merges from.
# Usage: upstream-range.sh <new tag>             (old tag: contents of UPSTREAM)
#        upstream-range.sh <old tag> <new tag>
#
# It does steps 2 and 4 (preparation and check) of the sync procedure in
# docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md,
# section 12.1:
#
#   1. Clones upstream with full history into a new temporary directory.
#   2. Prints the commits of the range that are not merges, with their files,
#      then every merge commit whose combined diff is not empty, then the diff
#      of the range.
#   3. Builds <dir>/old and <dir>/new: upstream's src/ at each tag, rewritten by
#      this repository's Biome as the import did (see upstream-diff.sh).
#   4. When the old tag is the one in UPSTREAM, checks that the old tree still
#      reproduces the fork: every upstream file that is not a test, that NOTICE
#      does not list as changed and that UPSTREAM.exclude does not name must
#      equal the fork's file. A difference means the formatter no longer
#      reproduces the import, and the script exits 1.
#   5. Prints the directory. It is not removed: the merge reads it.
#
# Nothing from the clone is run, installed or sourced. The clone is data.
set -euo pipefail

# shellcheck source=upstream-lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/upstream-lib.sh"

case $# in
  1) old="$(upstream_tag)"; new="$1" ;;
  2) old="$1"; new="$2" ;;
  *) echo "usage: upstream-range.sh [<old tag>] <new tag>" >&2; exit 2 ;;
esac

dir="$(mktemp -d)"
# Until both tags are known to exist there is nothing in the directory to keep.
trap 'rm -rf "$dir"' EXIT
# No hooks, no filters and no submodules: only objects are fetched and read.
git clone --quiet -c advice.detachedHead=false -c core.hooksPath=/dev/null --no-checkout "$UPSTREAM_URL" "$dir/clone"
g() { git -C "$dir/clone" -c core.hooksPath=/dev/null "$@"; }

for tag in "$old" "$new"; do
  if ! g rev-parse --verify --quiet "refs/tags/$tag^{commit}" >/dev/null; then
    echo "upstream-range: upstream has no tag $tag" >&2
    exit 2
  fi
done
trap - EXIT

echo "== commits $old..$new that are not merges, oldest first =="
g --no-pager log --no-merges --reverse --name-only --format='%n%h %s' "$old..$new"

echo
echo "== merge commits $old..$new with a change of their own =="
found=0
for merge in $(g rev-list --merges --reverse "$old..$new"); do
  if [ -n "$(g --no-pager show --cc --format= "$merge")" ]; then
    found=1
    g --no-pager show --cc --format='%h %s' "$merge"
  fi
done
[ "$found" = 1 ] || echo "(none)"

echo
echo "== diff $old $new =="
g --no-pager diff "$old" "$new"

for side in old new; do
  tag="$old"; [ "$side" = new ] && tag="$new"
  mkdir -p "$dir/raw-$side"
  g archive "$tag" src | tar -x -C "$dir/raw-$side"
  format_tree "$dir/raw-$side/src" "$dir/$side"
done

echo
if [ "$old" != "$(upstream_tag)" ]; then
  echo "== check skipped: the fork is based on $(upstream_tag), not on $old =="
else
  echo "== check: the formatted $old tree reproduces the fork's unchanged files =="
  # The files NOTICE lists under "nazr's changes to these upstream files".
  changed="$(awk '/changes to these upstream files:/ {on=1; next} on && /^[[:space:]]*$/ {exit} on {print $1}' "$PKG/NOTICE")"
  if [ -z "$changed" ]; then
    echo "upstream-range: NOTICE lists no changed upstream file; its format changed" >&2
    exit 1
  fi
  excluded="$(upstream_excludes)"
  bad=0
  while IFS= read -r file; do
    rel="src/${file#"$dir/old/packages/thumbmark/src/"}"
    case "$rel" in *.test.ts) continue ;; esac
    if printf '%s\n' "$changed" | grep -Fxq "$rel"; then continue; fi
    skip=0
    while IFS= read -r name; do
      case "/$rel/" in */"$name"/*) skip=1 ;; esac
    done <<< "$excluded"
    [ "$skip" = 1 ] && continue
    if ! cmp -s "$file" "$PKG/$rel"; then
      echo "differs: $rel"
      bad=1
    fi
  done < <(find "$dir/old/packages/thumbmark/src" -type f | sort)
  if [ "$bad" = 1 ]; then
    echo "upstream-range: the formatted $old tree does not reproduce the fork. Do not merge until this is understood." >&2
    exit 1
  fi
  echo "ok"
fi

echo
echo "== trees =="
echo "old ($old): $dir/old/packages/thumbmark/src"
echo "new ($new): $dir/new/packages/thumbmark/src"
echo "merge a file the fork changed with: git merge-file <fork file> <old file> <new file>"
