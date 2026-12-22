#!/usr/bin/env bash
# build.sh <outdir>: build the five release targets from HEAD in a fresh container of the pinned
# golang image and write the BINDIR layout (contract section 1 rule 3) into <outdir>.
# <outdir> must not exist and must not be inside the repository (rule 5). The container gets the
# source as `git archive <commit>` on stdin and streams the binaries back as a tar on stdout, so
# the script itself never writes inside the repository. The commit is captured once; the go.mod
# pin, the release version and the source all come from that commit via `git show` and
# `git archive`, so a dirty working tree cannot leak into the binary or build.json. Two runs at
# the same HEAD give byte-identical files: fixed build path /build/crosslens, -trimpath,
# -buildvcs=false, empty build id, modules pinned by go.sum, and the image pinned by its
# multi-arch digest. Module egress is pinned to the Go proxy: GOPROXY without the direct
# fallback, checksum verification kept on. The image version probe uses --network none.
# Exit 0: done. Exit 2: usage or bad outdir. Exit 3: no container engine or the daemon is down.
# Exit 5: a build failed. Exit 7: the image Go version is not the go.mod pin.
set -euo pipefail

IMAGE=golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0

fail() { echo "BUILD FAIL: $1" >&2; exit "$2"; }

[ $# -eq 1 ] || fail "usage: bash tools/release/build.sh <outdir>" 2
case $1 in
  -* | "") fail "usage: bash tools/release/build.sh <outdir>" 2 ;;
esac
[ -e "$1" ] && fail "outdir already exists: $1" 2
parent=$(dirname "$1")
[ -d "$parent" ] || fail "parent directory does not exist: $parent" 2
abs=$(cd "$parent" && pwd -P)/$(basename "$1")
root=$(cd "$(dirname "$0")/../.." && pwd -P)
case $abs in
  "$root" | "$root"/*) fail "outdir is inside the repository: $abs" 2 ;;
esac

command -v docker >/dev/null 2>&1 || fail "no container engine (docker) on PATH" 3
docker info >/dev/null 2>&1 || fail "the docker daemon is down" 3

commit=$(git -C "$root" rev-parse HEAD)
epoch=$(git -C "$root" log -1 --format=%ct "$commit")
want="go$(git -C "$root" show "$commit:go.mod" | sed -n 's/^go //p')"
imgver=$(docker run --rm --network none "$IMAGE" go version) || fail "could not run the pinned image" 3
set -- $imgver
imgv=${3:-}
[ "$imgv" = "$want" ] || fail "image Go version is '$imgv', go.mod pins '$want'" 7

version=$(git -C "$root" show "$commit:npm/crosslens/package.json" | sed -n 's/^  "version": "\([^"]*\)".*/\1/p')
[ -n "$version" ] || fail "could not read .version from npm/crosslens/package.json" 5
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "release build requires a final version" 5

tmptar=$(mktemp "${TMPDIR:-/tmp}/crosslens-release.XXXXXX")
trap 'rm -f "$tmptar"' EXIT

read -r -d '' inner <<'EOS' || true
set -euo pipefail
mkdir -p /build/crosslens /out
tar -x -C /build/crosslens
cd /build/crosslens
export CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org
for t in darwin-arm64:darwin:arm64 darwin-x64:darwin:amd64 linux-arm64:linux:arm64 linux-x64:linux:amd64 win32-x64:windows:amd64; do
  n=${t%%:*}; r=${t#*:}; x=crosslens
  [ "$n" = win32-x64 ] && x=crosslens.exe
  mkdir -p "/out/$n"
  GOOS="${r%:*}" GOARCH="${r#*:}" go build -trimpath -buildvcs=false \
    -ldflags "-s -w -buildid= -X main.version=$VERSION" -o "/out/$n/$x" ./cmd/crosslens
done
tar -c -f - -C /out .
EOS

if ! git -C "$root" archive "$commit" | docker run --rm -i -e VERSION="$version" "$IMAGE" bash -c "$inner" >"$tmptar"; then
  fail "a build failed" 5
fi
[ -s "$tmptar" ] || fail "the container produced no output" 5

mkdir "$abs"
tar -x -f "$tmptar" -C "$abs" || fail "could not unpack the build output" 5
printf '{"version":"%s","commit":"%s","source_date_epoch":%s,"go_version":"%s","image":"%s"}\n' \
  "$version" "$commit" "$epoch" "$imgv" "$IMAGE" >"$abs/build.json"
echo "built five targets ($version, commit $commit) into $abs"
