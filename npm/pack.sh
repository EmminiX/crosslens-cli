#!/usr/bin/env bash
# Verify uses the same npm version as packing. It reproduces each tarball
# from the signed source commit and its signed binary digest, then compares
# all bytes, including modes, extra entries, the launcher and its trust map.
set -euo pipefail

[ "$#" = 4 ] || { echo "usage: $0 <bindir|--verify> <package-dir> <signed-provenance.json> <trusted-public-key>" >&2; exit 2; }
bindir=$1 outdir=$2 provenance=$3 pubkey=$4
root=$(cd "$(dirname "$0")/.." && pwd)
refuse() { echo "$*" >&2; exit 3; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cp "$pubkey" "$tmp/release.pub"
bash "$root/tools/release/pin.sh" "$tmp/release.pub"
cp "$provenance" "$tmp/provenance.json"
cp "$provenance.minisig" "$tmp/provenance.json.minisig"
minisign -Vqm "$tmp/provenance.json" -p "$tmp/release.pub" || refuse "release provenance signature refused"
commit=$(git -C "$root" rev-parse HEAD)
git -C "$root" archive "$commit" -- npm | tar -xf - -C "$tmp"
version=$(jq -er .version "$tmp/npm/crosslens/package.json")
jq -e --arg version "$version" --arg commit "$commit" '
  .version == $version and .commit == $commit and
  ((.artifacts | map(.target) | sort) == ["darwin-arm64","darwin-x64","linux-arm64","linux-x64","win32-x64"])
' "$tmp/provenance.json" >/dev/null || refuse "release provenance does not match HEAD"

if [ "$bindir" = --verify ]; then
  [ -d "$outdir" ] && [ ! -L "$outdir" ] || refuse "package directory required"
  shopt -s nullglob dotglob
  files=("$outdir"/*)
  [ "${#files[@]}" = 6 ] || refuse "expected exactly six package tarballs"
else
  [ ! -e "$outdir" ] && [ ! -L "$outdir" ] || refuse "output directory already exists"
  jq -e --arg commit "$commit" --arg version "$version" '.commit == $commit and .version == $version' \
    "$bindir/build.json" >/dev/null || refuse "build does not match HEAD"
fi

tarball() {
  local name
  name=$(jq -er --arg version "$version" 'select(.version == $version) | .name' "$1/package.json")
  [[ "$name" =~ ^@[a-z0-9-]+/crosslens(-[a-z0-9-]+)?$ ]] || refuse "invalid scoped name"
  name=${name#@}
  echo "${name/\//-}-$version.tgz"
}

for target in darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-x64; do
  bin=crosslens
  [ "$target" = win32-x64 ] && bin=crosslens.exe
  dir="$tmp/npm/platforms/$target"
  staged="$dir/bin/$bin"
  mkdir "$dir/bin"
  if [ "$bindir" = --verify ]; then
    file="$outdir/$(tarball "$dir")"
    [ -f "$file" ] && [ ! -L "$file" ] || refuse "missing tarball for $target"
    # Stream one entry to a fixed, size-limited destination. No file names
    # or links in the candidate archive are used to write into the tree.
    (ulimit -f 131072 && tar -xOzf "$file" "package/bin/$bin" >"$staged") || refuse "invalid payload for $target"
  else
    cp "$bindir/$target/$bin" "$staged"
  fi
  expected=$(jq -er --arg target "$target" '.artifacts[] | select(.target==$target) | .binary_sha256' "$tmp/provenance.json")
  actual=$(shasum -a 256 <"$staged" | cut -d' ' -f1)
  [ "$expected" = "$actual" ] || refuse "binary hash refused for $target"
  chmod 755 "$staged"
done
jq '{version, targets: (.artifacts | map({key: .target, value: .binary_sha256}) | from_entries)}' \
  "$tmp/provenance.json" >"$tmp/npm/crosslens/integrity.json"
git -C "$root" archive "$commit" -- LICENSE NOTICE THIRD_PARTY.md THIRD_PARTY_NOTICES third_party >"$tmp/notices.tar"
mkdir "$tmp/packed"
for dir in "$tmp/npm/crosslens" "$tmp/npm/platforms"/*; do
  tar -xf "$tmp/notices.tar" -C "$dir"
  file=$(tarball "$dir")
  (cd "$dir" && npm pack --ignore-scripts --offline --silent --pack-destination "$tmp/packed") || refuse "npm pack failed"
  [ -f "$tmp/packed/$file" ] || refuse "npm did not emit the expected file"
  if [ "$bindir" = --verify ]; then
    [ ! -L "$outdir/$file" ] && [ -f "$outdir/$file" ] &&
      cmp -s "$tmp/packed/$file" "$outdir/$file" || refuse "noncanonical package: $file"
  fi
done
if [ "$bindir" = --verify ]; then
  echo "verified six tarballs against signed provenance for $commit"
else
  bash "$root/npm/pack.sh" --verify "$tmp/packed" "$tmp/provenance.json" "$tmp/release.pub"
  mv "$tmp/packed" "$outdir"
fi
