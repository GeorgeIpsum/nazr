#!/bin/sh
# Collects, for the container image, the licence files of the Go toolchain and
# of every Go module that the nazr binary links.
#
#   image-licenses.sh <binary> <output directory>
#
# Run it from apps/api with the GOOS, GOARCH and GOFLAGS (build tags) of the
# build that made <binary>. It reads the module cache only and needs no
# network. It fails when
#   - the modules that "go list -deps" names differ from the ones recorded in
#     the binary ("go version -m"), or
#   - a linked module has no licence file at its root.
#
# Output:
#   <out>/go/                      LICENSE and PATENTS of the Go distribution
#   <out>/gomod/<module>@<version>/  the module's LICENSE*, LICENCE*, COPYING*,
#                                  UNLICENSE*, NOTICE* and PATENTS* files, from
#                                  the module root and from every directory
#                                  between it and a linked package (a module
#                                  may carry third-party code with its own
#                                  licence file in a subdirectory)
set -eu

bin=$1
out=$2
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

goroot=$(go env GOROOT)
mkdir -p "$out/go" "$out/gomod"
cp "$goroot/LICENSE" "$out/go/LICENSE"
chmod 0644 "$out/go/LICENSE"
if [ -f "$goroot/PATENTS" ]; then
    cp "$goroot/PATENTS" "$out/go/PATENTS"
    chmod 0644 "$out/go/PATENTS"
fi

# One line per linked package outside the main module and the standard
# library: module@version, module directory, package directory.
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}	{{.Dir}}	{{$.Dir}}{{end}}{{end}}' ./cmd/nazr >"$tmp/packages"

cut -f1 "$tmp/packages" | sort -u >"$tmp/listed"
go version -m "$bin" | awk '$1 == "dep" { print $2 "@" $3 }' | sort -u >"$tmp/linked"
if ! diff "$tmp/listed" "$tmp/linked" >"$tmp/diff"; then
    echo "image-licenses: the modules of 'go list -deps' (<) and of the binary (>) differ:" >&2
    cat "$tmp/diff" >&2
    exit 1
fi
if [ ! -s "$tmp/linked" ]; then
    echo "image-licenses: no modules found in $bin" >&2
    exit 1
fi

# Copies the licence files in directory $1 to $2 (Go sources are skipped: a
# file such as notice_response.go is not a notice). Module cache files are
# read-only, so the copies are made writable for the owner.
copy_from() {
    find "$1" -maxdepth 1 -type f ! -name '*.go' \( \
        -iname 'licen[sc]e*' -o -iname 'copying*' -o -iname 'unlicense*' \
        -o -iname 'notice*' -o -iname 'patents*' \) | while IFS= read -r f; do
        mkdir -p "$2"
        cp "$f" "$2/"
        chmod 0644 "$2/$(basename "$f")"
    done
}

while IFS='	' read -r mod moddir pkgdir; do
    if [ -z "$moddir" ] || [ ! -d "$moddir" ]; then
        echo "image-licenses: $mod is not in the module cache" >&2
        exit 1
    fi
    dir=$pkgdir
    while :; do
        rel=${dir#"$moddir"}
        copy_from "$dir" "$out/gomod/$mod$rel"
        if [ "$dir" = "$moddir" ]; then break; fi
        case $dir in
        "$moddir"/*) dir=$(dirname "$dir") ;;
        *)
            echo "image-licenses: package directory $pkgdir is outside $moddir" >&2
            exit 1
            ;;
        esac
    done
done <"$tmp/packages"

missing=0
while IFS= read -r mod; do
    found=$(find "$out/gomod/$mod" -maxdepth 1 -type f ! -name '*.go' \( \
        -iname 'licen[sc]e*' -o -iname 'copying*' -o -iname 'unlicense*' \) 2>/dev/null | head -n 1)
    if [ -z "$found" ]; then
        echo "image-licenses: no licence file found at the root of $mod" >&2
        missing=1
    fi
done <"$tmp/linked"
if [ "$missing" -ne 0 ]; then exit 1; fi

echo "image-licenses: licence files of $(wc -l <"$tmp/linked" | tr -d ' ') Go modules written to $out/gomod"
