#!/usr/bin/env bash
# Synthetic build, disposable signing fixture and local pack only.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
git clone -q --no-local --single-branch --no-tags "$PWD" "$tmp/source"
cp npm/pack.sh "$tmp/source/npm/"
cd "$tmp/source"
for target in darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-x64; do
  bin=crosslens
  [ "$target" = win32-x64 ] && bin=crosslens.exe
  mkdir -p "$tmp/build/$target"
  printf '%s\n' "$target" >"$tmp/build/$target/$bin"
done
printf '{"version":"%s","commit":"%s","source_date_epoch":%s,"go_version":"go%s","image":"fixture"}\n' \
  "$(jq -r .version npm/crosslens/package.json)" "$(git rev-parse HEAD)" "$(git log -1 --format=%ct)" "$(sed -n 's/^go //p' go.mod)" >"$tmp/build/build.json"
pub="$tmp/fixture.pub"
bash acceptance/fixture-dist.sh "$pub" "$tmp/build" "$tmp/dist"
CROSSLENS_SIGN_PUB_SHA256=$(shasum -a 256 <"$pub" | cut -d' ' -f1)
export CROSSLENS_SIGN_PUB_SHA256
prov="$tmp/dist/provenance.json"
printf '\n// local edit\n' >> npm/crosslens/crosslens.js
bash npm/pack.sh "$tmp/build" "$tmp/packages" "$prov" "$pub" >"$tmp/log" 2>&1 || { cat "$tmp/log"; exit 1; }
file=$(find "$tmp/packages" -name '*-crosslens-[0-9]*.tgz')
git show HEAD:npm/crosslens/crosslens.js >"$tmp/approved"
tar -xOf "$file" package/crosslens.js | cmp -s "$tmp/approved" - ||
  { echo 'a working-tree launcher edit was shipped'; exit 1; }
echo 'launcher bytes match the signed source commit'
verify() { bash npm/pack.sh --verify "$tmp/packages" "$prov" "$pub"; }
expect_refusal() {
  if verify >"$tmp/refusal" 2>&1 || ! grep -F "$1" "$tmp/refusal"; then
    cat "$tmp/refusal"
    echo "expected refusal: $1"
    exit 1
  fi
}
verify
# The launcher and manifest must be canonical, as well as the five binaries.
for part in crosslens.js integrity.json; do
  cp "$file" "$tmp/original"
  mkdir "$tmp/stage"
  tar -xzf "$file" -C "$tmp/stage"
  printf '\n' >> "$tmp/stage/package/$part"
  COPYFILE_DISABLE=1 tar -czf "$file" -C "$tmp/stage" package
  expect_refusal 'noncanonical package'
  mv "$tmp/original" "$file"
  rm -rf -- "$tmp/stage"
done
platform=$(find "$tmp/packages" -name '*-linux-x64-*.tgz')
tar -xzf "$platform" -C "$tmp"
printf 'changed' >> "$tmp/package/bin/crosslens"
COPYFILE_DISABLE=1 tar -czf "$platform" -C "$tmp" package
expect_refusal 'binary hash refused for linux-x64'
printf 'changed' >> "$prov"
expect_refusal 'release provenance signature refused'
echo 'rejected launcher, manifest, binary and provenance changes'
