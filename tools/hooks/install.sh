#!/bin/sh
# install.sh [--check]: copy the tracked hooks into this clone's own hooks directory, or with
# --check report whether the installed ones are the tracked ones. The same script serves
# pre-commit and pre-merge-commit. It never writes outside this repository's hooks directory:
# when core.hooksPath points anywhere else, it refuses.
# --check exits 1 when an installed hook is missing, differs from the tracked one, or is not
# executable, 0 otherwise.
set -e
cd "$(git rev-parse --show-toplevel)"
own="$(cd "$(git rev-parse --git-common-dir)" && pwd -P)/hooks"
if configured="$(git config --type=path --get core.hooksPath)"; then
  case "$configured" in /*) ;; *) configured="$PWD/$configured" ;; esac
  if [ "$(cd "$configured" 2>/dev/null && pwd -P)" != "$own" ]; then
    echo "install.sh: core.hooksPath is set to $configured, outside this repository's own hooks directory $own." >&2
    echo "install.sh: refusing to write there. Unset core.hooksPath for this repository, or install the hooks by hand." >&2
    exit 1
  fi
fi
# installed name:tracked file
hooks="pre-commit:pre-commit commit-msg:commit-msg pre-merge-commit:pre-commit"
if [ "${1:-}" = "--check" ]; then
  stale=0
  for h in $hooks; do
    name="${h%%:*}"
    if [ ! -f "$own/$name" ]; then
      echo "not installed: $name (run: sh tools/hooks/install.sh)" >&2
      stale=1
    elif ! cmp -s "tools/hooks/${h##*:}" "$own/$name"; then
      echo "stale: $name differs from tools/hooks/${h##*:} (run: sh tools/hooks/install.sh)" >&2
      stale=1
    elif [ ! -x "$own/$name" ]; then
      echo "stale: $name is not executable, so git does not run it (run: sh tools/hooks/install.sh)" >&2
      stale=1
    fi
  done
  exit "$stale"
fi
mkdir -p "$own"
for h in $hooks; do
  install -m 755 "tools/hooks/${h##*:}" "$own/${h%%:*}"
done
echo "installed pre-commit, commit-msg and pre-merge-commit into $own"
