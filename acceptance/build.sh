#!/usr/bin/env bash
# build.sh <milestone> [outdir]: vet and test the working tree, then build the tools that milestone
# requires into outdir (a new temporary directory, removed on exit, when none is given).
# Order: go vet ./..., go test ./..., go build. Every file under the repository is hashed before the
# vet and again after the last build; if anything differs, a test or a build step changed what gets
# compiled and the build fails. lib.sh hashes once more when the gate ends: build.sh --recheck <outdir>.
# No output carries a file name: a changed or unreadable path is reported as a count and short hashes
# of the names. Nothing is read from bin/.
# A required tool whose source is missing fails the build (exit 6). A tool owned by a later
# milestone is not built. Nothing here substitutes a placeholder for a tool that does not exist.
# The Go toolchain must be exactly the version go.mod names, checked before anything is built.
# Exit 2: unknown milestone. Exit 5: vet, a test or a compilation failed, a file could not be read,
# or the tree changed while building or while the gate ran. Exit 6: a required tool is missing.
# Exit 7: the selected Go toolchain is not the pinned one.
set -euo pipefail
# sum reads stdin, so the hash tool never prints a file name.
sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi; }
# One line per file or link under the repository, with the hash of the bytes a link points at.
# Any read or traversal error fails the manifest, and no error text names a path.
manifest() {
  find -L . -path ./.git -prune -o \( -type f -o -type l \) -print0 2>/dev/null | LC_ALL=C sort -z |
    while IFS= read -r -d '' f; do
      if [ -e "$f" ]; then
        h="$(sum 2>/dev/null <"$f")" || exit 1
        h="${h%% *}"
        [ "${#h}" -eq 64 ] || exit 1
        case "$h" in *[!0-9a-f]*) exit 1 ;; esac
        printf '%s  %s\n' "$h" "$f"
      else
        printf 'dangling  %s\n' "$f"
      fi
    done
}
# compare_tree <dir>: the tree as it is now against <dir>/.tree-before, exit 5 on any difference.
compare_tree() {
  [ -f "$1/.tree-before" ] || { echo "BUILD FAIL: no tree manifest to compare with" >&2; exit 5; }
  manifest >"$1/.tree-after" || { echo "BUILD FAIL: could not read the tree" >&2; exit 5; }
  cmp -s "$1/.tree-before" "$1/.tree-after" && return 0
  local hashes
  hashes="$({ diff "$1/.tree-before" "$1/.tree-after" || true; } | sed -n 's/^[<>] [^ ]*  //p' | sort -u |
    while IFS= read -r p; do printf '%s' "$p" | sum | cut -c1-8; done | paste -sd' ' -)"
  echo "BUILD FAIL: the tree changed while it was being tested, built or run: $(printf '%s' "$hashes" | wc -w | tr -d ' ') path(s) differ, short hashes of the names: $hashes; run git status --ignored to list them" >&2
  exit 5
}
if [ "${1:-}" = --recheck ]; then compare_tree "${2:?usage: build.sh --recheck <outdir>}"; exit 0; fi
case "${1:-}" in
  m0)                           tools="leakcheck" ;;
  m1)                           tools="leakcheck crosslens" ;;
  m2|m3)                        tools="leakcheck crosslens mkfixture" ;;
  m4|m5|m6|m7|m8|m9|m10)        tools="leakcheck crosslens mkfixture score" ;;
  *) echo "BUILD FAIL: unknown milestone '${1:-}', use m0 to m10" >&2; exit 2 ;;
esac
want="go$(sed -n 's/^go //p' go.mod)"
have="$(go env GOVERSION)"
[ "$have" = "$want" ] || { echo "BUILD FAIL: toolchain is '$have', go.mod pins '$want'" >&2; exit 7; }
out="${2:-}"
if [ -z "$out" ]; then
  out="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-build.XXXXXX")"
  trap 'rm -rf "$out"' EXIT
  trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
fi
mkdir -p "$out"
for tool in $tools; do
  dir="tools/$tool"
  [ "$tool" = crosslens ] && dir="cmd/crosslens"
  ls "$dir"/*.go >/dev/null 2>&1 || { echo "BUILD FAIL: $1 requires tool $tool but $dir has no Go source" >&2; exit 6; }
done
manifest >"$out/.tree-before" || { echo "BUILD FAIL: could not read the tree" >&2; exit 5; }
go vet ./... || { echo "BUILD FAIL: go vet failed" >&2; exit 5; }
go test ./... || { echo "BUILD FAIL: go test ./... failed" >&2; exit 5; }
for tool in $tools; do
  dir="tools/$tool"
  [ "$tool" = crosslens ] && dir="cmd/crosslens"
  go build -trimpath -o "$out/$tool" "./$dir" || { echo "BUILD FAIL: $tool did not compile" >&2; exit 5; }
done
compare_tree "$out"
