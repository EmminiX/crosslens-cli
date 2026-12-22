#!/usr/bin/env bash
set -euo pipefail

# dist.sh: write release archives, SHA256SUMS, provenance.json and minisign signatures.
#
# Interface: CROSSLENS_SIGN_KEY=<minisign secret key> CROSSLENS_SIGN_PUB=<public key>
#            CROSSLENS_SIGN_PUB_SHA256=<independent public key file digest>
#            [CROSSLENS_SIGN_PASSWORD_FILE=<mode-600 password file>]
#            bash tools/release/dist.sh <bindir> <outdir>
#
# Exit codes: 0 done, 2 usage, 3 missing variable/minisign/binary, 5 verify failed.

usage() {
  echo "usage: set CROSSLENS_SIGN_KEY, CROSSLENS_SIGN_PUB and CROSSLENS_SIGN_PUB_SHA256, then bash tools/release/dist.sh <bindir> <outdir>" >&2
  exit 2
}

# Resolve a path to a physical absolute form, even when the final components do not exist.
# Walks up to the first existing ancestor, resolves it with pwd -P, then appends the tail.
resolve_physical() {
  local d="$1"
  # Make absolute.
  if [ "${d#/}" = "$d" ]; then
    d="$PWD/$d"
  fi
  # If the path exists as a directory, resolve it directly.
  local resolved
  if resolved="$(cd "$d" 2>/dev/null && pwd -P)"; then
    echo "$resolved"
    return
  fi
  # Walk up to the first existing ancestor.
  local parent="$d"
  local tail=""
  while [ "$parent" != "/" ] && [ ! -d "$parent" ]; do
    tail="/$(basename "$parent")$tail"
    parent="$(dirname "$parent")"
  done
  resolved="$(cd "$parent" 2>/dev/null && pwd -P || echo "$parent")"
  echo "${resolved}${tail}"
}

# The repository is the one that holds this script, whatever the caller's directory is.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO="$(cd "${SCRIPT_DIR}/../.." && pwd -P)"

STAGE=""
# Literal cleanup: the trap holds no caller bytes, it reads the global at exit time.
cleanup() { [ -z "${STAGE}" ] || rm -rf -- "${STAGE}"; }
trap cleanup EXIT

fail() { echo "dist.sh: $2" >&2; exit "$1"; }

password_file_mode() {
  local mode
  if mode="$(stat -c '%a' "$1" 2>/dev/null)"; then
    printf '%s\n' "${mode}"
    return
  fi
  mode="$(stat -f '%Lp' "$1")" || return
  printf '%s\n' "${mode}"
}

sign_file() {
  local message="$1" signature="$2"
  set -- -S -s "$CROSSLENS_SIGN_KEY" -m "$message" -x "$signature" -t "crosslens ${message##*/}"
  if [ -n "${CROSSLENS_SIGN_PASSWORD_FILE:-}" ]; then
    minisign "$@" < "$CROSSLENS_SIGN_PASSWORD_FILE"
  elif [ -t 0 ]; then
    minisign "$@"
  else
    minisign "$@" </dev/null
  fi
}

main() {
  [ $# -eq 2 ] || usage
  local outdir_arg="${2}"
  # A literal ".." cannot be resolved safely while parts of the path do not exist yet.
  case "/${outdir_arg}/" in
    */../*) fail 2 "outdir must not contain .. segments" ;;
  esac

  # Guard: outdir must not be inside the repository. Resolve physically, then compare.
  local abs_outdir bindir
  abs_outdir="$(resolve_physical "${outdir_arg}")"
  case "${abs_outdir}" in
    "${REPO}"|"${REPO}"/*) fail 2 "outdir must not be inside the repository" ;;
  esac
  local out_parent
  out_parent="$(dirname "${abs_outdir}")"
  [ -d "${out_parent}" ] || fail 2 "parent of outdir does not exist"
  [ ! -e "${abs_outdir}" ] && [ ! -L "${abs_outdir}" ] || fail 2 "outdir already exists"
  bindir="$(resolve_physical "${1}")"

  [ -n "${CROSSLENS_SIGN_KEY:-}" ] || fail 3 "CROSSLENS_SIGN_KEY is required"
  [ -n "${CROSSLENS_SIGN_PUB:-}" ] || fail 3 "CROSSLENS_SIGN_PUB is required"
  if [ -n "${CROSSLENS_SIGN_PASSWORD_FILE:-}" ]; then
    [ -e "${CROSSLENS_SIGN_PASSWORD_FILE}" ] \
      || fail 3 "CROSSLENS_SIGN_PASSWORD_FILE must exist"
    [ -f "${CROSSLENS_SIGN_PASSWORD_FILE}" ] && [ ! -L "${CROSSLENS_SIGN_PASSWORD_FILE}" ] \
      || fail 3 "CROSSLENS_SIGN_PASSWORD_FILE must be a regular file"
    [ "$(password_file_mode "${CROSSLENS_SIGN_PASSWORD_FILE}")" = 600 ] \
      || fail 3 "CROSSLENS_SIGN_PASSWORD_FILE must have mode 600"
    [ -r "${CROSSLENS_SIGN_PASSWORD_FILE}" ] \
      || fail 3 "CROSSLENS_SIGN_PASSWORD_FILE must be readable"
  fi
  command -v minisign >/dev/null 2>&1 || fail 3 "minisign not found"
  [ -f "${bindir}/build.json" ] || fail 3 "${bindir}/build.json not found"

  # Everything is built in a staging directory next to the destination, then moved in one step.
  STAGE="$(mktemp -d "${out_parent}/.dist-stage.XXXXXX")"
  local out="${STAGE}/out"
  cp "$CROSSLENS_SIGN_PUB" "$STAGE/release.pub"
  bash "$SCRIPT_DIR/pin.sh" "$STAGE/release.pub"

  (cd "${REPO}" && go build -trimpath -o "${STAGE}/mkdist" ./tools/mkdist) || fail 3 "failed to build tools/mkdist"
  (cd "${REPO}" && "${STAGE}/mkdist" "${bindir}" "${out}") || fail 3 "mkdist failed"

  local f
  for f in SHA256SUMS provenance.json; do
    sign_file "${out}/${f}" "${out}/${f}.minisig" \
      || fail 3 "minisign sign ${f} failed"
  done
  for f in SHA256SUMS provenance.json; do
    minisign -V -q -m "${out}/${f}" -p "$STAGE/release.pub" || fail 5 "${f} signature verification failed"
  done

  mv "${out}" "${abs_outdir}" || fail 3 "could not publish to ${abs_outdir}"
}

main "$@"
