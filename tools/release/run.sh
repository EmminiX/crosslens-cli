#!/usr/bin/env bash
# run.sh <target> <binary> [args...]: run a release binary on its target and exit with its exit
# code. darwin-arm64 runs natively, darwin-x64 through Rosetta 2; a launch that fails before the
# binary starts maps to 70 in both. linux-* runs in a fresh container of the pinned image with no
# network: it sees $PWD read-only and the binary's own directory read-only, each at its physical
# host path, and it gets CROSSLENS_STATE_DIR passed through when set. $CROSSLENS_RUN_MOUNT is
# mounted read-write at its caller-visible absolute path and at its physical alias, so both
# spellings of a symlinked directory (such as a macOS temporary directory) work. When it names
# the binary's directory, the writable mount replaces that read-only mount. Naming $PWD itself is
# a conflict, because the working directory stays read-only, and is refused with exit 70.
# win32-x64 cannot run on this host.
# Exit 2: usage. Exit 70: run.sh could not start the binary. Exit 77: this host cannot run the
# target (win32-x64, darwin-x64 without Rosetta 2, linux-* without a working docker engine).
set -euo pipefail
shopt -s execfail

IMAGE=golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0

fail() { echo "RUN FAIL: $1" >&2; exit "$2"; }

[ $# -ge 2 ] || fail "usage: bash tools/release/run.sh <target> <binary> [args...]" 2
target=$1
binary=$2
shift 2
case $target in
  darwin-arm64 | darwin-x64 | linux-arm64 | linux-x64 | win32-x64) ;;
  *) fail "usage: unknown target '$target'" 2 ;;
esac
[ -f "$binary" ] || fail "no such binary: $binary" 70
[ -x "$binary" ] || fail "binary is not executable: $binary" 70
bin=$(cd "$(dirname "$binary")" && pwd -P)/$(basename "$binary")

case $target in
  win32-x64)
    fail "win32-x64 is built and not tested: no Windows host and no Wine here" 77 ;;
  darwin-arm64)
    [ "$(uname -m)" = arm64 ] || fail "darwin-arm64 needs an Apple silicon host" 77
    # bash 3.2 exits on a failed exec whenever -e is active, even in a condition, so -e is off
    # around the exec; execfail makes exec return instead of exiting the shell.
    set +e
    if ! exec "$bin" "$@"; then
      fail "could not start $bin" 70
    fi ;;
  darwin-x64)
    if arch -x86_64 /usr/bin/true >/dev/null 2>&1; then
      # arch(1) itself starts, so a failed exec of the binary must be mapped inside an x86_64
      # launcher shell; its 70 then becomes the exit code of this script.
      set +e
      if ! exec arch -x86_64 /bin/bash -c '
        shopt -s execfail
        if ! exec "$0" "$@"; then
          echo "RUN FAIL: could not start $0" >&2
          exit 70
        fi
      ' "$bin" "$@"; then
        fail "could not start arch -x86_64" 70
      fi
    fi
    fail "darwin-x64 needs Rosetta 2" 77 ;;
  linux-arm64 | linux-x64)
    arch=${target#linux-}
    [ "$arch" = x64 ] && arch=amd64
    command -v docker >/dev/null 2>&1 || fail "linux targets need a docker engine on this host" 77
    docker info >/dev/null 2>&1 || fail "linux targets need the docker daemon up" 77
    docker image inspect "$IMAGE" >/dev/null 2>&1 ||
      fail "image $IMAGE is not pulled; run tools/release/build.sh first" 70
    pwdp=$(pwd -P)
    bindir=$(dirname "$bin")
    # Resolve mount roles before building docker arguments. mntdst is the caller-visible absolute
    # path of CROSSLENS_RUN_MOUNT, mntsrc its physical path; the writable mount uses mntsrc only
    # as the host source and is mounted at both spellings when they differ.
    mntsrc=
    mntdst=
    if [ -n "${CROSSLENS_RUN_MOUNT:-}" ]; then
      [ -d "$CROSSLENS_RUN_MOUNT" ] || fail "CROSSLENS_RUN_MOUNT is not a directory: $CROSSLENS_RUN_MOUNT" 70
      mntdst=$(cd "$CROSSLENS_RUN_MOUNT" && pwd -L)
      mntsrc=$(cd "$CROSSLENS_RUN_MOUNT" && pwd -P)
      if [ "$mntsrc" = "$pwdp" ]; then
        fail "CROSSLENS_RUN_MOUNT is the working directory, which stays read-only: $CROSSLENS_RUN_MOUNT" 70
      fi
    fi
    mounts=(-v "$pwdp:$pwdp:ro")
    case $bindir in
      "$pwdp" | "$pwdp"/*) ;; # already reachable through the read-only $PWD mount
      *) [ "$bindir" = "$mntsrc" ] || mounts+=(-v "$bindir:$bindir:ro") ;;
    esac
    if [ -n "$mntsrc" ]; then
      # The writable request wins over a coincident read-only binary-directory mount.
      mounts+=(-v "$mntsrc:$mntdst")
      [ "$mntdst" = "$mntsrc" ] || mounts+=(-v "$mntsrc:$mntsrc")
    fi
    envs=()
    if [ -n "${CROSSLENS_STATE_DIR:-}" ]; then
      envs+=(-e "CROSSLENS_STATE_DIR=$CROSSLENS_STATE_DIR")
    fi
    # docker run's status is ambiguous: a failed OCI exec and a program which itself exits
    # 125, 126, 127, or 255 can produce the same number. Create and then attach to start so
    # the caller keeps stdin, stdout, stderr, and signals. State.Error is the launch handshake:
    # only a non-empty error means the command never started.
    if ! cid=$(docker create -i --network none --platform "linux/$arch" \
      ${mounts[@]+"${mounts[@]}"} ${envs[@]+"${envs[@]}"} -w "$pwdp" \
      "$IMAGE" "$bin" "$@"); then
      fail "docker could not create the binary container" 70
    fi
    start_rc=0
    docker start -ai "$cid" || start_rc=$?
    if ! state_error=$(docker inspect -f '{{.State.Error}}' "$cid"); then
      docker rm -f "$cid" >/dev/null 2>&1 || true
      # The process may already have run. Preserve docker start's result rather than claiming
      # a startup failure when the post-start observation path is unavailable.
      exit "$start_rc"
    fi
    if [ -n "$state_error" ]; then
      docker rm -f "$cid" >/dev/null 2>&1 || true
      fail "docker could not start the binary" 70
    fi
    docker rm "$cid" >/dev/null 2>&1 || true
    exit "$start_rc" ;;
esac
