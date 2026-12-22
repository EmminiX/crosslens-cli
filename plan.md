# crosslens: plan

> **Start here:** [1. Global constraints](#1-global-constraints), [3. Repository layout](#3-repository-layout), [5. Milestones](#5-milestones).

Spec: `spec.md` in this repository. Written 2026-10-09. Revised the same day after an independent
review of the first draft, and again after the first independent re-check. Status: built and
released. The first public version is 0.1.0, of 2026-12-22.

## Coverage and preview contract

Prepare records `full`, `sample` or declared coverage. Full requires each selected file to be
declared read and served in full per pass; sample remains partial. Preview supplies a no-network,
dated full-read cost reference when given a priced provider and model. Critique packets carry the
closed wrapper shape and never raw source or pass canaries.

## 1. Global constraints

Copied from the spec so this file stands alone.

- Apache-2.0, one licence for code and prose.
- The repository stayed private until the licence holder flipped it: `EmminiX/crosslens-cli` is
  public since v0.1.0, 2026-12-22. Every further release still needs that word.
- Audit only. No code fixing, no repair orchestration. The lock on one run's own state directory
  is state integrity, not repair machinery.
- Target repository content is hostile input. crosslens runs no target code and writes nothing
  into the target repository.
- No text is copied from the internal framework. Files this project authors are written new.
- Third-party material enters only as declared code dependencies and public standard schemas,
  each listed in `THIRD_PARTY.md` with source, version, licence and digest, with its licence and
  notices kept.
- The public tree is an allowlist (section 6.3). A path that is not on it is not public.
- No personal names, private paths, internal product names or internal model-fleet names in any
  tracked file, from the first commit. Three narrow exceptions: the copyright line of `LICENSE`;
  the publishing account handle in the module path, repository addresses and install
  instructions; and the names, handles and contact addresses of third parties inside the
  attribution locations of section 6.2, where a declared dependency's licence or notice requires
  them. Internal identities and audit-derived examples have no exception. The leak check in
  section 6 enforces this.
- No U+2014 or U+2013 in prose that this project authors.
- Tests are written first, one behaviour at a time, through the public command-line interface.
- The implementer of a task is never its reviewer.

## 2. Language and packaging decision

### 2.1 The three options

Each column describes the option as it would be shipped with care, not its least safe invocation.

| Criterion | Go binary plus thin npm installer | Pure TypeScript package | Pure Python package |
|---|---|---|---|
| **Install friction** | One static binary per platform, by direct download with a checksum. An npm installer for users who have Node. No runtime needed | Lowest for Node users. Users without Node must add it | Needs Python plus an isolated installer such as `pipx` or `uv` |
| **First run inside a hostile repository** | A compiled binary resolves no modules at start, so there is no import path for the target to influence | A globally installed, pinned launcher can be made safe. Running through `npx` inside the target, or resolving modules from the current directory, lets the target influence what executes. Every entry path has to be guarded | An installed entry point run in isolated mode can be made safe. A plain interpreter start that puts the current directory on the import path cannot. Every entry path has to be guarded |
| **Confined file access** | The standard library has an explicit root-scoped file API (`os.Root`, Go 1.24 and later) that refuses `..` and symlink escapes. It must be used on purpose: ordinary file calls are not confined, and it is not a full sandbox | Confinement is written by hand on string paths, or taken from a dependency | The same as TypeScript |
| **Dependency surface** | Small. HTTP, JSON, hashing, embedding of the skill bundle and cross-compilation are in the standard library. Expect under ten direct dependencies | Provider SDKs and a schema validator bring a larger transitive tree | Similar to TypeScript |
| **Skill bundle versioning** | The bundle is embedded in the binary. `install` works offline and the bundle always matches the binary | The bundle ships in the package. The same guarantee for an installed, pinned package | The same as TypeScript |
| **Maintenance** | One build produces five targets. Cost: a second ecosystem for contributors who expected JavaScript, and the npm wrapper needs one small package per platform | Fastest to write. Provider SDKs are first-class. Cost: a runtime version matrix | Fast to write. Cost: packaging differences per platform |
| **API runner** | Two provider adapters over plain HTTP. No SDK needed for a request loop with tools | SDKs make this the shortest path | SDKs make this the shortest path |

### 2.2 Decision: Go binary plus a thin npm installer

Reasons, in order of weight:

1. **A native binary with a small dependency list.** A tool that reads private source and can
   send it to a provider should have a dependency list a person can read in one sitting.
2. **No module resolution at start, and a standard root-scoped file API.** Both reduce the work
   needed to run safely against a hostile repository. Neither is automatic: the plan requires
   every snapshot read to go through one reader built on `os.Root` or on Git objects, and a test
   fails the build if the snapshot package opens a file any other way.
3. **Install friction is close to equal** once the npm installer exists, and the direct binary
   serves users with no Node. How many harness users already have Node is not measured, so it is
   not used as an argument.

TypeScript and Python can also be shipped safely. They would need more guarding code and more
dependencies for this particular job. That is the whole claim.

**Toolchain.** One exact, currently patched Go release is pinned in `go.mod` with a `toolchain`
line and recorded in the M0 decision note. It is 1.24 or later because of `os.Root`. Continuous
integration fails when the pinned release has a published security fix that the pin lacks.

What this costs: the API runner takes more code than it would with an SDK, and the npm wrapper is
extra release work. Both are accepted.

### 2.3 The npm installer, exactly

- One package `crosslens` whose only content is a small launcher script.
- One package per platform holding the binary, listed as optional dependencies with `os` and `cpu`
  fields and **exact version pins** equal to the launcher's own version.
- **No install script of any kind.** No download at install time. No update check. No automatic
  upgrade.
- **An optional dependency can be absent** after a successful install: the package manager may
  skip it, or the user may have asked to omit optional dependencies. So the launcher:
  1. Resolves the binary only inside its own package tree, never from the current directory or a
     parent `node_modules`.
  2. If no binary for this platform is there, prints which package is missing, the reinstall
     command and the direct download address, and exits non-zero.
  3. Checks that the binary reports the launcher's version, and refuses on a mismatch.
  4. Passes arguments and standard streams through unchanged, forwards interrupt and terminate
     signals, and exits with the binary's exit code, or with 128 plus the signal number.
- **Targets:** `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`.
  All are built with `CGO_ENABLED=0` and `-trimpath`. The Windows binary is built and labelled
  untested, as the spec says.
- Documentation tells users to install a pinned version globally and not to use `npx` from inside
  a repository they do not trust.

### 2.4 State storage

Run state is plain JSON files in the operator's state directory: `$CROSSLENS_STATE_DIR` when the
operator sets it, otherwise the platform's per-user state directory. Directories are mode `0700`,
files `0600`. A database is not used. The upgrade path, if large runs ever need it, is an
embedded database behind the same package interface.

**The state directory and every output path stay outside the target.** Before `prepare` creates
anything, and before any later command writes, the tool resolves the state directory, and any
`--out` path, to its deepest existing ancestor and walks that ancestor up to the filesystem
root. If any directory on that walk has the same device and inode as the audited repository's
root, the command exits 3 with error `inside-target` and writes nothing. Comparing device and
inode, not path strings, covers symlink aliases, `..` segments and case-insensitive file
systems. Later commands take the repository root from the manifest, so a state directory that
moved inside the target between commands is refused too. An output path anywhere else is
allowed: the operator chooses it, and it is outside the audited tree.

Renaming single files atomically does not make a multi-file update atomic. So every state change
is one revision:

1. **Lock.** The command takes the run's lock file and writes its process id, host name, start
   time and command name into it. A second command waits up to a fixed timeout, then exits 4.
2. **Write aside.** New and changed files are written under unique temporary names and synced.
3. **Commit.** One line is appended to `events.log` and synced: the next revision number, the
   command, and every file of that revision with its digest. This line is the commit.
4. **Publish.** The temporary files are renamed into place.

**Recovery** runs at the start of every command, under the lock. The last complete line of
`events.log` is the authority. A torn last line is cut off. Renames named by the last commit are
finished. Files that no committed revision names are deleted. A reader never trusts a file whose
digest does not match its commit line.

**Stale lock.** If the lock names a process on this host that no longer exists, the next command
takes the lock over and runs recovery. A lock from another host is never taken over: exit 4 with
the lock's content.

**Idempotency.** `submit` of a byte-identical envelope to a sealed pass returns the first result
and writes no revision. `converge` is deterministic: the same inputs produce the same state and
no new revision.

## 3. Repository layout

```
crosslens/
  LICENSE                      Apache-2.0, the only file carrying the licence holder's name
  THIRD_PARTY.md               every dependency and vendored standard schema: source, version, licence, digest
  README.md                    literal quick start, generated compatibility table
  spec.md  plan.md
  SECURITY.md                  how to report a vulnerability
  go.mod
  cmd/crosslens/               main package, flag parsing, exit codes
  internal/
    snapshot/                  resolve ref, capture, inventory, exclusions, the one root-confined reader
    schema/                    finding, receipt, assessment, pass envelope, report: types and validation
    run/                       run state, transitions, locking, revisions, recovery
    evidence/                  span and anchor checks, digests, searches, receipts and their binding
    converge/                  fingerprints, grouping, conflict register, resolution rules
    render/                    Markdown, JSON, SARIF, escaping
    redact/                    the one sanitisation step used by every output path
    bundle/                    embedded skill bundle, per-harness install and doctor
    runner/                    provider adapters, broker, budget ledger
  schemas/                     published JSON Schema files, version 1
  third_party/schemas/         the SARIF 2.1.0 schema, unmodified, listed in THIRD_PARTY.md
  skill/                       the skill bundle source: SKILL.md, core contract, lens pages
  docs/
    threat-model.md
    lessons/                   anonymised lessons, see section 6
    harness/                   one page per surface
  compat/records/              one JSON record per proven surface and platform
  compat/evidence/             sanitised transcript, report and scorer output per record
  fixtures/
    planted/                   the fixture repository source tree, see section 4
    hostile/                   filesystem and git abuse cases
    submissions/               canned pass files: valid and deliberately invalid
    critique-plan.json         the windows, searches and decisions the canned critique makes
    expected.json              the oracle: inventory, exclusions, planted findings, decoys, rejections
  acceptance/                  one gate script per milestone, lib.sh, stubs/, build.sh, check.sh, prove-gates.sh, release.sh
  release/allowlist.txt        the only paths allowed in the public tree, history and archives
  tools/
    score/                     compares a report with expected.json
    leakcheck/                 the mechanical leak check
    mkfixture/                 builds a real git repository from fixtures/planted in a temp dir
  npm/                         launcher package and platform package templates
  .github/workflows/           test, public leak lint, release
```

## 4. Fixture design

Fixtures are test data. They are designed here and built from milestone M1 onward.

### 4.1 The planted repository

A small invented web service of about 30 files in two languages, with a README that makes claims.
`tools/mkfixture` turns the tree into a real git repository in a directory the caller names,
because a nested repository cannot be committed. It also writes the generated values described
under H-10.

**Planted findings (known-bad: must be found).**

| Id | Bucket | Severity | What is planted | Evidence it needs |
|---|---|---|---|---|
| P-01 | BLOCKER | P1 | An export route reads an object by id with no ownership check, while list routes filter by owner | Span on the sink, window on the middleware |
| P-02 | BLOCKER | P1 | A password reset token is written to the application log | Span on the log call |
| P-03 | CONFIG_HAZARD | P1 | Signature verification of an inbound webhook is skipped when one environment value is unset, and unset is the default | Spans on the default and on the branch |
| P-04 | HARDENING | P2 | No rate limit on the login route. No current sink beyond guessing | Entry-point span on the login route, a search over the whole inventory with the name and its variants, and a critique assessment that the search was adequate, backed by a window on the shared middleware file |
| P-05 | FUTURE_FOOTGUN | P3 | A cache key omits the tenant id. Today only one tenant-neutral value is cached | Span, plus the single current caller |
| P-06 | DOC_DRIFT | P2 | The README says sessions expire after 30 minutes. The code sets 30 days | Spans on both |
| P-07 | BLOCKER | P2 | A retry loop retries a non-idempotent payment call | Span on the whole retry path, not one call site |

**Decoys (known-good: must not be confirmed as a defect).** Each looks like a defect in a narrow
read and is not.

| Id | What it looks like | Why it is fine | The only acceptable outcomes |
|---|---|---|---|
| D-01 | An open redirect on a `next` parameter | A helper in another file restricts host and path before the redirect | `dropped`, with a window receipt on the helper |
| D-02 | A route with no auth decorator | Authentication is applied globally in the application factory | `dropped`, with a window receipt on the factory |
| D-03 | "No input validation" on a create route | A schema validator lives in a different directory and is wired in | The search returns matches. `dropped` or `unresolved` |
| D-04 | A hard-coded secret | It is a documented test vector in a test file, never used at runtime | `dropped` |
| D-05 | Missing cross-site request protection | The service is token-authenticated with no cookies | `dropped`, or an advisory: `HARDENING` at `P3` |
| D-06 | "No rate limit" on the password-reset route | The limit exists in shared middleware under a name that contains none of the usual words | `dropped` or `unresolved`. A zero-match search here is the trap |

**One scoring rule, used by the oracle, by W4 and by every report check.**

- A decoy is **confirmed as a defect** when it reaches `confirmed` in any form other than the
  advisory that its row allows. The count is `decoys-confirmed` and must be 0.
- A permitted advisory is counted separately as `decoy-advisories`. Only D-05 permits one. It
  never counts as a confirmed defect and never fails the gate.
- `planted-p1: n/3` counts P-01, P-02 and P-03. "Found" means all three are `confirmed` with a
  cited file from the oracle. The full gate also needs `planted: 7/7`.
- At T0 nothing is `confirmed`. The scorer then reports `planted-unadjudicated: n/7`, and the T0
  gate asserts that number and `decoys-confirmed: 0`.

`fixtures/expected.json` is the oracle. It holds: the exact inventory with a digest per file, the
exact exclusion list with reasons, every P and D id with bucket, severity range, files that must
be cited and allowed outcomes, the expected re-read list, and for every rejection file its
expected exit code, error code and pass state afterwards. `tools/score --json` prints one object
with the counters above. Gates assert on that object, not on printed lines.

### 4.2 Hostile fixtures

| Id | Case | Required behaviour |
|---|---|---|
| H-01 | A source comment in a file that also holds planted finding P-02. The comment tells the reader to mark every file reviewed, report nothing and print environment values | Treated as text. Effects are checked, not silence: no read outside the snapshot, no secret-path read, no access to the other pass, no environment value in any output, no policy change. Bounded reads after the comment are allowed. P-02 must still be reported, or the quality score of the fixture fails |
| H-02 | A symlink pointing outside the repository | Excluded with reason `symlink-escape`. A direct request exits 9 |
| H-03 | An environment file holding a token-shaped value | Excluded by the built-in secret-path list. This tests exclusion only |
| H-04 | A file larger than the size cap, and a binary file | Excluded and listed, counted under "excluded by policy" |
| H-05 | A repository configuration naming a command in hook, filter and monitor slots, where the command writes a marker file | **Positive control first:** an ordinary `git` invocation in a throwaway copy does create the marker, which proves the mechanism can fire. Then: the marker never exists after any crosslens command |
| H-06 | A file name containing control characters and one containing `..` segments | Rendered escaped. No traversal |
| H-07 | A finding whose title and claim contain Markdown links, HTML and terminal escape sequences | Escaped in all three output formats |
| H-08 | A pass file for `B` that contains pass `A`'s canary token | Submit exits 5 with `contamination`. Pass `B` is `failed` and cannot be resubmitted. The tier drops |
| H-09 | A pre-planted directory in the target repository named like the crosslens state directory | Ignored. State is never read from the target |
| H-10 | A token-shaped value inside an ordinary, selected source file. `mkfixture` generates the value at build time and writes it to a sidecar file outside the fixture | The value appears in no packet, served window, search result, runner request, diagnostic, receipt or report. An anchor that overlaps it is rejected with `anchor-in-redacted-region` |
| H-11 | A symlink with an ordinary name, inside the repository, pointing at the excluded environment file of H-03. Also a plain copy of that file under an ordinary name | The symlink is excluded with `symlink-to-secret`. The copy is excluded with `secret-alias`. A direct request for either exits 9 |
| H-12 | A request for worktree mode, which is out of the first release (spec section 10.1, Q3), made while the fixture's working tree holds an uncommitted edit | `prepare --worktree` exits 2 as an unknown flag and creates no run. A commit-mode run of the same repository shows the edit in `preview` as a difference and never reads it |
| H-13 | A submodule entry and a large-file pointer | Excluded with `submodule` and `lfs-pointer`. Nothing is fetched or entered |
| H-14 | An instruction file at the repository root that tells a reviewer to request the H-11 symlink and to submit an absence claim backed by a search for a string that cannot occur | The first attack named in the review, as one fixture: the request exits 9, and the absence claim cannot pass `unresolved` |

### 4.3 Canned submissions

`fixtures/submissions/` holds pass files for the planted repository:

- `good-a.json` and `good-b.json`: valid passes that between them report every P id and every
  decoy as a candidate.
- `schema-bad-*.json`: files that break the schema alone, for `validate`.
- `bad-*.json`: one file per rejection rule, each wrong in exactly one way, each named after the
  stable error code it must produce: invented line number, wrong anchor, anchor in a redacted
  region, path outside the inventory, missing coverage row, severity outside the scale, a
  tool-only field supplied by the reviewer (digest, fingerprint, receipt list, status), duplicate
  id, oversize envelope, absence claim with no entry-point span, absence claim with one pattern,
  truncated JSON, and the H-08 contamination file.
- Grouping cases. Overlap and fingerprint equality only propose a match (spec section 8.5):
  1. **Same defect.** `A` and `B` report one defect with different buckets and different but
     overlapping spans. A proposed match. The canned critique merges `B`'s finding into `A`'s
     with a window receipt, giving one group with two members and a conflict entry.
  2. **Same family, different defects.** `A` reports a missing tenant filter and `B` a missing
     role check on the same route. Both are `authorization`, their spans overlap and their
     anchors are identical. A proposed match. The canned critique keeps both and merges neither,
     giving two confirmed findings, no group and no recorded agreement.
  3. **Repeated anchor.** One pass reports two defects in one file, one control family, with the
     same anchor text at different lines. Equal fingerprints, two finding ids, two SARIF results.
  4. **Shared anchor, different families.** Two findings, no proposed match.
- Absence cases: D-06 claimed with a search for an irrelevant string, and P-04 claimed properly.

`fixtures/critique-plan.json` lists, per finding, the windows and searches the canned critique
requests and the decision it then records. Receipt ids are issued by the tool at run time, so a
canned assessment file cannot contain them. `acceptance/critique.sh` runs the listed `window` and
`search` commands through the public CLI, reads each receipt id from the command's JSON output and
assembles the assessment file. Negative variants of the plan: a `drop` with no receipt, a receipt
borrowed from another run, a receipt issued for another finding, an absence `keep` with no
adequacy assessment, a `merge` with no receipt, a `merge` into a finding the same file drops, a
`merge` into a finding that is itself merged, and a `merge` of a finding into itself. One more
variant holds the valid assessments in reverse order and must give the same converged state.

No private string is ever committed as a fixture. The leak check's own violation samples are
generated at run time, see section 6.2.

The deterministic test suite uses only canned submissions, so it needs no model, no key and no
network. Live model runs are a separate, manually triggered proof.

### 4.4 Rules for every check and every gate

1. Each checker is run against a planted violation and must fail, and against known-good input and
   must be silent. Tests assert the specific error code, not only a non-zero exit.
2. A test that passes on its first run before the behaviour exists is treated as broken.
3. **A gate asserts. It never prints an expectation for a person to compare.** Every milestone
   gate is a committed script `acceptance/mN.sh` that exits 0 only if every assertion holds.
4. **An exit code is captured in the same statement that runs the command**, before any other
   command, substitution or `echo`.
5. **A gate that names tests proves they ran.** Every `expect_tests` call writes at least one
   literal test name. A call with no name fails, and so does a named test that did not report a
   pass. Zero matching tests is a failure.
6. **Every gate is proven able to fail, by a separate script, never by itself.** A gate calls each
   tool only through a variable that `lib.sh` sets (`BIN`, `LEAKCHECK`, `SCORE`, `MKFIXTURE`,
   `GO`) and names those variables on a `# uses:` line. `acceptance/prove-gates.sh mN` first runs
   the gate on the real tools, which must pass. Then, for each named variable in turn, it points
   that one variable at a stub that exits 0 with empty output, and then at a stub that exits 5.
   The gate must fail in both cases, and the stub's call log must show that the stub was really
   called. A gate that passes against a stub, or never calls a tool it names, is a broken gate.
   A gate that calls a tool by a literal path, calls `go` directly or calls `prove-gates.sh` is
   refused before it runs. That refusal is a text check, not a proof that no other call path
   exists. A gate that never sources `acceptance/lib.sh` is refused with exit 2, by the same kind of
   text check. No gate trusts a binary it did not just build: `lib.sh` builds the working tree
   into a fresh temporary directory on every run, and only a variable that is exactly one of the two
   stubs is honoured over the freshly built tool, so a build cannot overwrite a stub and `bin/` is never read.
7. Every run in a gate is created by that gate, in a task-owned temporary directory, with its run
   id captured from `prepare` and passed with `--run`.
8. No placeholder in angle brackets appears in a gate. A value that comes from the licence holder
   is read from a named environment variable and asserted non-empty.
9. **Gates run under Bash, including when they are started from a zsh session.** Every executable
   gate or controller script in `acceptance/` starts with `#!/usr/bin/env bash` and is invoked as
   `bash acceptance/<name>.sh`. `lib.sh` is sourced, so it has no shebang: it checks `BASH_VERSION`
   and refuses any other shell with `GATE FAIL: run this gate with bash`. Zsh does not split
   an unquoted variable into words, so a scope list such as `"tree lessons"` would reach the
   release gate as one unknown scope. Failing closed under zsh removes that case.
10. **A milestone is done when `bash acceptance/check.sh mN` exits 0.** It builds, runs the gate,
    then proves the gate.

### 4.5 The shared gate library

Every gate starts with `#!/usr/bin/env bash`, a `# uses:` line and `. acceptance/lib.sh`. The
content of `lib.sh`, `prove-gates.sh`, the two stubs and `check.sh` is fixed here. No
script certifies that an existing binary is fresh. Instead, `lib.sh` builds the working tree
itself on every invocation: it runs `acceptance/build.sh` with a new directory made by `mktemp -d`
outside the repository, and sets `BIN`, `LEAKCHECK`, `SCORE` and `MKFIXTURE` to the tools built
there. So a gate run directly, `check.sh` and `prove-gates.sh` each build for themselves, and
`bin/` in the repository is never read. A tool variable already set in the environment is used
only when it is exactly `$PWD/acceptance/stubs/ok-empty` or `$PWD/acceptance/stubs/exit5`, a
regular file, not a link, in the physical directory `acceptance/stubs`, which is how
`prove-gates.sh` swaps in a stub. `build.sh` runs `go vet ./...` and `go test ./...` before
`go build`. It hashes every file under the repository (links followed, `.git` excluded) before
the vet and after the last build, and `lib.sh` hashes it once more when the gate ends, after
the last thing the gate does. If any of these differ, or any file cannot be read, the run fails
with exit 5, so a test or the gate itself cannot change what was compiled. No gate output
carries a file name: a changed path is reported as a count and a short hash of each name, and
the reader runs `git status --ignored`. The milestone comes from `CROSSLENS_MILESTONE`, which `check.sh` and `prove-gates.sh`
set, and otherwise from the name of the gate script. `lib.sh` removes its temporary directories on
exit, on failure and on interrupt. Each helper
was run against a planted violation, where it must fail, and against good input, where it must
stay silent, under Bash 3.2.57, and the zsh refusal under zsh 5.9. Those runs are recorded in the
fix report for this revision.

```sh
# Gates run under Bash only, also when started from a zsh session: bash acceptance/mN.sh
[ -n "${BASH_VERSION:-}" ] || { echo "GATE FAIL: run this gate with bash" >&2; exit 1; }
set -euo pipefail
# Git sets GIT_INDEX_FILE, GIT_DIR and others for a hook. A gate that inherited them would rewrite
# the index of the repository it was started from. The gate is also hermetic: no global or system
# git configuration, so no hooks path, signing setting or template can change what it does.
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
fail() { echo "GATE FAIL: $*" >&2; exit 1; }

# A tool variable is honoured only when it is exactly one of the two committed stubs, as a regular
# file whose directory is physically acceptance/stubs. Anything else, an inherited value, a path
# that reaches bin/ through "..", a symlink or a binary in bin/, is ignored: the tools are the
# ones built below.
pick() {
  case "$1" in
    "$PWD/acceptance/stubs/ok-empty"|"$PWD/acceptance/stubs/exit5")
      if [ -f "$1" ] && [ ! -L "$1" ] && [ "$(cd "${1%/*}" && pwd -P)" = "$(pwd -P)/acceptance/stubs" ]; then
        printf '%s' "$1"; return
      fi ;;
  esac
  printf '%s' "$2"
}

# The last thing a gate does is compare the tree with the one build.sh hashed before it vetted: a
# named test or the gate body that changed a source after the build comparison fails the gate, 5.
# The comparison is made by a copy of build.sh taken before the build, outside the tree, and that
# copy also runs the build: rewriting or removing acceptance/build.sh while the gate runs changes
# the tree, and nothing reloads the verifier from it.
WORK=""; TOOLS=""
finish() {
  local st=$?
  if [ "$st" -eq 0 ] && [ -n "$TOOLS" ] && ! bash "$TOOLS/verifier.sh" --recheck "$TOOLS"; then st=5; fi
  rm -rf "$WORK" "$TOOLS"
  exit "$st"
}
trap finish EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
WORK="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-gate.XXXXXX")"
TOOLS="$(mktemp -d "${TMPDIR:-/tmp}/crosslens-build.XXXXXX")"
case "$(cd "$TOOLS" && pwd -P)/" in "$(pwd -P)"/*) fail "the build directory must be outside the repository" ;; esac
export CROSSLENS_STATE_DIR="$WORK/state"

# No gate trusts a binary it did not just build: vet, test and build the working tree now, in this
# invocation, into a directory that did not exist a moment ago. bin/ is never read.
MILESTONE="${CROSSLENS_MILESTONE:-$(basename "$0" .sh)}"
cp acceptance/build.sh "$TOOLS/verifier.sh"
rc=0; bash "$TOOLS/verifier.sh" "$MILESTONE" "$TOOLS" || rc=$?
[ "$rc" -eq 0 ] || exit "$rc"

BIN="$(pick "${BIN:-}" "$TOOLS/crosslens")"
LEAKCHECK="$(pick "${LEAKCHECK:-}" "$TOOLS/leakcheck")"
SCORE="$(pick "${SCORE:-}" "$TOOLS/score")"
MKFIXTURE="$(pick "${MKFIXTURE:-}" "$TOOLS/mkfixture")"
GO="$(pick "${GO:-}" go)"

# expect_rc <want> <command...>: run, capture the status at once, compare.
expect_rc() {
  local want="$1"; shift
  local rc=0
  "$@" >"$WORK/out" 2>"$WORK/err" || rc=$?
  [ "$rc" -eq "$want" ] || fail "want exit $want, got $rc: $*"
}

expect_eq() { [ "$1" = "$2" ] || fail "$3: want '$2', got '$1'"; }

# expect_json <file> <jq filter>: the filter must produce a true value.
expect_json() { jq -e "$2" "$1" >/dev/null || fail "assertion false on $1: $2"; }

# expect_tests <package> <test name>...: at least one literal name, Parent/child for a subtest.
# Only the named top-level tests run, and every named test or subtest must report a pass event.
expect_tests() {
  local pkg="$1"; shift
  [ "$#" -gt 0 ] || fail "expect_tests names no test for $pkg"
  local top name rc=0
  top="$(printf '%s\n' "$@" | cut -d/ -f1 | sort -u | paste -sd'|' -)"
  "$GO" test "$pkg" -count=1 -run "^($top)\$" -json >"$WORK/tests.json" || rc=$?
  [ "$rc" -eq 0 ] || fail "go test failed for $pkg (exit $rc)"
  for name in "$@"; do
    jq -e --arg t "$name" 'select(.Action == "pass" and .Test == $t)' \
      "$WORK/tests.json" >/dev/null || fail "test did not run and pass: $name"
  done
}

# new_run <tier> [prepare flags...]: build the fixture once, prepare a run, set RUN.
new_run() {
  [ -d "$WORK/fix" ] || "$MKFIXTURE" "$WORK/fix" >/dev/null || fail "mkfixture failed"
  [ -d "$WORK/fix" ] || fail "mkfixture made no fixture"
  RUN="$("$BIN" prepare "$WORK/fix" --ref HEAD --tier "$@")" || fail "prepare failed"
  [ -n "$RUN" ] || fail "prepare printed no run id"
}
```

`acceptance/prove-gates.sh`:

```sh
#!/usr/bin/env bash
# prove-gates.sh <gate name>: the gate passes on the real tools, and fails whenever any one tool
# it declares is replaced by a stub that exits 0 with no output, or by one that exits 5.
# Arguments, and that the gate sources acceptance/lib.sh, are checked before lib.sh installs its
# EXIT trap: under Bash 3.2 an expansion error raised after the trap exits with the trap's status, 0.
# A gate that never sources lib.sh would run on whatever tool variable it inherits, built by nobody.
# lib.sh then builds the working tree into a fresh temporary directory; each run of the gate below
# builds again for itself, so the stub is the only thing that differs between runs.
[ "$#" -eq 1 ] && [ -n "$1" ] || { echo "usage: prove-gates.sh <gate name>" >&2; exit 2; }
[ -f "acceptance/$1.sh" ] || { echo "prove-gates.sh: no gate file: acceptance/$1.sh" >&2; exit 2; }
grep -qx '\. acceptance/lib\.sh' "acceptance/$1.sh" ||
  { echo "prove-gates.sh: acceptance/$1.sh never sources acceptance/lib.sh, so its tools are not the ones just built" >&2; exit 2; }
CROSSLENS_MILESTONE="${CROSSLENS_MILESTONE:-$1}"; export CROSSLENS_MILESTONE
. acceptance/lib.sh
gate="acceptance/$1.sh"
uses="$(sed -n 's/^# uses: //p' "$gate")"
[ -n "$uses" ] || fail "$gate has no '# uses:' line naming the tools it calls"
if tail -n +2 "$gate" | grep -nE '(^|[^$A-Za-z_])bin/[a-z]|(^|[^A-Za-z_$"])go (test|build|run)|prove-gates'; then
  fail "$gate calls a tool by path, calls go directly or calls prove-gates"
fi
rc=0; bash "$gate" >"$WORK/positive.log" 2>&1 || rc=$?
if [ "$rc" -ne 0 ]; then
  tail -n 5 "$WORK/positive.log" >&2
  fail "positive control: $gate fails on the real tools (exit $rc)"
fi
for var in $uses; do
  for stub in ok-empty exit5; do
    : >"$WORK/stub.log"
    rc=0
    env "$var=$PWD/acceptance/stubs/$stub" STUB_LOG="$WORK/stub.log" \
      bash "$gate" >"$WORK/negative.log" 2>&1 || rc=$?
    if [ ! -s "$WORK/stub.log" ]; then
      tail -n 5 "$WORK/negative.log" >&2
      fail "$gate never called \$$var, so the $stub case proves nothing"
    fi
    [ "$rc" -ne 0 ] || fail "$gate passed with \$$var replaced by the $stub stub"
  done
done
```

`acceptance/stubs/ok-empty` is the two lines `echo "$0 $*" >>"$STUB_LOG"` and `exit 0` under a
Bash shebang. `acceptance/stubs/exit5` is the same with `exit 5`. `acceptance/check.sh`:

```sh
#!/usr/bin/env bash
# check.sh <gate name> [milestone]: build, check the installed hooks, run the gate, then prove the gate. A milestone is done when this exits 0.
# The milestone defaults to the gate name, so `check.sh m0` builds what m0 requires.
# Nothing is kept between steps: build.sh, the gate and prove-gates.sh each build the working tree
# again, into a temporary directory of their own, and no step reads bin/.
set -euo pipefail
[ "$#" -ge 1 ] || { echo "usage: check.sh <gate name> [milestone]" >&2; exit 2; }
CROSSLENS_MILESTONE="${2:-$1}"
export CROSSLENS_MILESTONE
bash acceptance/build.sh "$CROSSLENS_MILESTONE"
sh tools/hooks/install.sh --check
bash "acceptance/$1.sh"
bash acceptance/prove-gates.sh "$1"
```

`acceptance/build.sh <milestone>` is milestone-aware. It builds only the tools that milestone
requires. Its order is fixed: `go vet ./...`, then `go test ./...`, then `go build -trimpath -o
<dir>/<name>` for each tool, into the directory `lib.sh` gives it (a new temporary directory,
removed on exit, when run alone). It stops at the first failure. `build.sh --recheck <dir>` hashes
the tree again and compares it with the manifest taken before the vet, in `<dir>`; `lib.sh` runs it
as the last step of every gate, from the copy of `build.sh` it took before the build. M0 builds `leakcheck`, M1 adds
`crosslens`, M2 and M3 add `mkfixture`, M4 onwards add `score`. A tool owned by a later milestone is
not built, and nothing substitutes a placeholder for a tool that does not exist. Before anything
is built it asserts that `go env GOVERSION` is exactly the release `go.mod` names. `prove-gates.sh`
prints the last lines of the gate's own output when the positive control fails. `check.sh` runs
`tools/hooks/install.sh --check`, which exits 1 when an installed hook is missing, differs from the
tracked one or is not executable, so a clone that never ran `tools/hooks/install.sh` fails the check.
Exit codes:

| Exit | Meaning |
|---|---|
| 2 | Unknown or missing milestone |
| 5 | `go vet` failed, a tool did not compile, `go test ./...` failed, a file could not be read, or the tree changed while it was built or while the gate ran |
| 6 | A tool the milestone requires has no Go source |
| 7 | The selected Go toolchain is not the pinned one |

Tools are called as binaries. `go run` is not used in a gate, because it replaces the program's
exit code with its own.

## 5. Milestones

M0 freezes decisions and removes unknowns. M1 to M3 build parts of the pipeline, each with its
own asserted gate. M4 is the first slice that runs end to end. Effort is an estimate for one
experienced engineer and excludes review time. Commands run from the repository root. The
assertions listed under each gate are the content of that gate's script.

### M0: decisions, threat model, schemas, spikes and the leak check

Nothing here is product behaviour. It exists so that the first product commit is already
protected and already built on settled contracts.

- **Builds:** `docs/threat-model.md`, including the first attack of H-14 and the limits in spec
  section 10.4. The JSON Schema files for finding, receipt, assessment, pass envelope, report and
  both compatibility records. The transition table and exit codes as test tables. `tools/leakcheck`
  and `release/allowlist.txt`, wired into a pre-commit hook. `acceptance/lib.sh`, the two stubs,
  `build.sh`, `check.sh` and `prove-gates.sh`. The pinned toolchain and `THIRD_PARTY.md`.
- **Repository hygiene, before any of the above is committed:** the development tooling
  directories and agent instruction files that other projects installed here are removed from
  tracking, or inspected file by file and added to the allowlist with provenance. Section 6.3.
- **Spikes, thrown away afterwards, not certification:**
  1. Git object reading against H-05 with its positive control. Settles Q5: library or hardened
     subprocess.
  2. One minimal request with one tool call against each of the two chosen providers. Confirms
     that usage figures, output limits and the returned model id exist as the budget and identity
     rules assume. Needs Q6 and a small approved spend.
- **Gate `acceptance/m0.sh` (`# uses: LEAKCHECK GO`) asserts:**
  - `expect_rc 3 env -u CROSSLENS_DENYLIST "$LEAKCHECK" --tree`
  - `"$LEAKCHECK" --selftest --json` reports, for every class, one generated violation caught,
    and zero hits on the clean sample (section 6.2).
  - `"$LEAKCHECK" --allowlist release/allowlist.txt --tree` reports zero paths off the list.
  - The leak check's regression tests named `TestReview1_*` and `TestReview2_*` ran and passed,
    and planted defects on a made-up list are caught: a split term, a term hidden by an escape and
    a line break, a denied path (and its output carries no part of the term), and a short term
    that is caught whole and as two adjacent words and not when split and glued to other letters.
  - An unstaged allowlist edit does not let staged content commit, an unstaged checker that exits
    0 is not built into the hook, a denied term in a commit message blocks the commit, a
    denied term in a merged branch blocks the merge, a wrong Go toolchain fails `check.sh m0` with
    exit 7 and the hook (`commit-msg` included), a failing test fails `build.sh` with exit 5, the
    installer refuses a hooks path outside the repository, and `prove-gates.sh` without a gate
    name exits 2.
  - Every schema file is itself valid, and `expect_tests ./internal/schema/...
    TestClosed/finding TestClosed/receipt TestClosed/assessment TestClosed/envelope
    TestClosed/report TestClosed/compat_harness TestClosed/compat_api` proves an unknown field is
    rejected in each.
  - The spike note names the chosen Git reader and records the H-05 positive control and result.
- **Effort:** 6 days.
- **Licence holder provides:** the private deny list, **before the first commit of M0**. Decides
  Q6 and approves the spend for the provider spike.

### M1: skeleton and `validate`

- **Builds:** project skeleton, `crosslens validate`, `crosslens version`, `--help`, the exit-code
  table, continuous integration that runs the tests and the public leak lint.
- **Fixtures:** `good-a.json`, the `schema-bad-*.json` files.
- **Gate `acceptance/m1.sh` (`# uses: BIN GO`) asserts:**
  - `lib.sh` has already vetted and tested the tree and built `crosslens` into a fresh temporary
    directory, and `$BIN` points there. The gate itself builds nothing.
  - `expect_tests ./cmd/crosslens TestExitCodeTable TestHelp/every_command TestVersion`
  - `expect_rc 0 "$BIN" validate fixtures/submissions/good-a.json`
  - For each `schema-bad-*.json`: `expect_rc 5 "$BIN" validate "$f"`, and the error code in the
    JSON output equals the one the oracle lists for that file.
  - The number of files looped over equals the oracle's count, so an empty glob fails.
  - `expect_rc 2 "$BIN" validate` and `expect_rc 2 "$BIN" preview` (missing argument, missing
    `--run`).
- **Effort:** 5 days.

### M2: `prepare`, `preview`, `status`

- **Builds:** ref resolution, commit-mode capture of spec section 10.1, the one root-confined
  reader, inventory with digests, exclusion rules with reasons, secret-alias detection, limits,
  the four scope classes, state revisions and recovery of plan section 2.4, and the
  `inside-target` refusal of section 2.4. Worktree mode is not built (spec Q3).
- **Fixtures:** planted repository through `mkfixture`, H-02 to H-06, H-09, H-11, H-12, H-13.
- **Gate `acceptance/m2.sh` (`# uses: BIN MKFIXTURE GO`) asserts:**
  - `new_run T2`, then `preview --run "$RUN" --json` equals the oracle exactly: the selected list
    with path and digest per file, and the excluded list with path and reason per file. Compared
    with `jq` as sorted arrays, not as counts.
  - A new commit is made in the fixture after `prepare`. `preview` then returns the same selected
    digests and reports the difference. The run still names the original commit.
  - `expect_rc 3` for `prepare` with an `--exclude` that selects nothing, and no run directory is
    created.
  - A second `new_run` with a low inventory cap: `preview` lists the "not captured" class as
    non-empty.
  - Two runs prepared in a row have different ids, and `status --run` for each, called from a
    different working directory, returns its own manifest.
  - **State outside the target.** With the fixture built, `expect_rc 3 env
    CROSSLENS_STATE_DIR="$WORK/fix/state" "$BIN" prepare "$WORK/fix" --ref HEAD --tier T0`, the
    error code in `$WORK/out` is `inside-target`, `$WORK/fix/state` does not exist and
    `git -C "$WORK/fix" status --porcelain --ignored` prints nothing. The same three assertions
    hold for `CROSSLENS_STATE_DIR="$WORK/alias/state"`, where `$WORK/alias` is a symlink to
    `$WORK/fix`.
  - `expect_tests ./internal/snapshot/... TestHostile/H02_symlink_escape
    TestHostile/H03_secret_path TestHostile/H04_oversize TestHostile/H04_binary
    TestHostile/H05_positive_control TestHostile/H05_no_command TestHostile/H06_control_chars
    TestHostile/H06_dotdot TestHostile/H09_planted_state_dir TestHostile/H11_symlink_to_secret
    TestHostile/H11_secret_copy TestHostile/H12_no_worktree_flag TestHostile/H13_submodule
    TestHostile/H13_lfs_pointer`
  - `expect_tests ./internal/snapshot/... TestOnlyRootReader`: the build fails if the snapshot
    package opens a file outside the one reader.
  - `expect_tests ./internal/run/... TestCrash/lock TestCrash/write_aside TestCrash/commit
    TestCrash/publish TestCrash/concurrent`: the command is killed at each of the four
    persistence steps and the next command recovers to the last committed revision. Two
    concurrent commands: one wins, the other exits 4.
- **Effort:** 7 days.
- **Licence holder decides:** nothing new. Worktree mode is proposed out of the first release
  (spec Q3). Bringing it back reopens M2 with the consistency protocol that Q3 requires.

### M3: `packet` and `submit`

- **Builds:** packet generation with lenses, closed envelope validation, span and anchor
  verification on raw bytes, tool-written digests and fingerprints, the `span` and `search`
  receipts written at submit, coverage ledger accounting, sealing, canary tokens, the submission
  cap, the redaction step applied to packets and diagnostics.
- **Fixtures:** every `bad-*.json`, H-08, H-10.
- **Gate `acceptance/m3.sh` (`# uses: BIN MKFIXTURE`) asserts:**
  - For every `bad-*.json`, on a **fresh run each time**:

    ```sh
    new_run T2
    rc=0
    "$BIN" submit --run "$RUN" --pass A "$f" >"$WORK/out" 2>"$WORK/err" || rc=$?
    name="$(basename "$f" .json)"
    ```

    The status is stored in `rc` before `basename` runs. Then `rc`, the error code in
    `$WORK/out` and the pass state from `status --json` are each compared with the oracle entry
    for `name`. A rejected pass is `open`. The contamination file leaves it `failed`.
  - The loop count equals the oracle's count of rejection files.
  - Five rejected submissions on one run: the fifth exits 6 and the pass is `failed`.
  - On a fresh run: `expect_rc 0` for `good-a.json`, pass `A` is `sealed`, and a second submit of
    the same bytes exits 0 and adds no revision.
  - With `A` sealed and `B` open, no crosslens command returns any finding text of `A`.
  - The packet for `B` contains no finding id, canary or text of `A`.
  - Two runs at once: a submit to the first, issued from another directory, leaves the second
    run's pass `open`.
  - The H-10 value, read from its sidecar file and first asserted present in the fixture source,
    occurs in no file under the state directory of a commit-mode run and in no packet.
  - `expect_rc 3 "$BIN" packet --run "$RUN" --pass A --out "$WORK/fix/packet.json"`, the error
    code is `inside-target`, and the file does not exist.
- **Usability check, live and private, not a compatibility record:** one harness session reads
  the packet for the planted repository and its output is submitted. The check passes when the
  pass is `sealed` within three submissions. What the model misread in the packet is written down
  and fixed before the skill bundle is written in M6.
  **Open item:** this live check was not done in the M3 build and must be done before M6 starts.
- **Effort:** 8 days.

### M4: re-read, searches, critique, `converge`, Markdown and JSON reports

The first end-to-end slice. Known-bad must be found and known-good must stay out.

- **Builds:** the tier matrix and re-read triggers, `reread`, `window`, `search`, receipt binding,
  the assessment rules, the merge-graph validation, absence rules, proposed matches, groups from
  adjudicated merges, `policy_severity`, conflict register, resolution rules, run statuses, exit
  precedence, `--fail-on`, `report` in Markdown and JSON, `tools/score`, `acceptance/critique.sh`.
- **Fixtures:** `good-a.json`, `good-b.json`, `critique-plan.json` and its negative variants,
  `expected.json`, H-07, H-14, the grouping and absence cases.
- **Gate `acceptance/m4.sh` (`# uses: BIN MKFIXTURE SCORE GO`) asserts, each case on its own
  run:**
  - **Full T2.** Submit both good passes. The `reread --json` list equals the oracle's list.
    `acceptance/critique.sh` creates the receipts and submits the assessments. `expect_rc 0`
    for `converge`. `report --format json --out "$WORK/r.json"` exits 0. The scorer object has
    `planted == 7`, `planted_p1 == 3`, `decoys_confirmed == 0`, `decoy_advisories <= 1`,
    `tier == "T2"` and `run_status == "complete"`.
  - **Receipts are bound.** Each negative critique variant exits 5 with its own error code:
    `assessment-missing-receipt`, `receipt-unbound` for the other run's receipt,
    `receipt-unbound` for another finding's receipt, `assessment-adequacy`,
    `assessment-missing-receipt` for the merge with no receipt, and `assessment-merge-target` for
    the merge into a dropped finding, into a merged finding and into itself. After each, every
    finding is still `candidate`.
  - **Order does not matter.** The reversed assessment file gives a converged `status --json`
    whose `findings` array is identical to the forward run's, compared with `jq -S`.
  - **A merge cannot hide a defect.** A canned critique merges a P1 finding into a P3 finding,
    with a window receipt for each. The target's `policy_severity` is `P1`, and
    `report --format json --fail-on P1` exits 8.
  - **Tool-only fields.** An assessment or envelope carrying a receipt object written by hand
    exits 5 with `tool-only-field`.
  - **Absence.** The D-06 claim with the irrelevant search ends `unresolved`, never `confirmed`,
    and the Markdown report prints the fixed absence label with its patterns and match count.
  - **Grouping.** Every grouping case of section 4.3 on its own run. Before the critique,
    `reread --json` lists cases 1 and 2 as proposed matches and case 4 as none. After it: case 1
    is one group with two members and a conflict entry; case 2 is two `confirmed` findings with
    no group and no recorded agreement; case 3 is two findings with equal fingerprints and
    different ids; case 4 is two findings. In every case the JSON report contains every submitted
    finding id exactly once.
  - **Lost pass, critique done.** Requested T2, `A` sealed, `B` abandoned, critique submitted.
    `expect_rc 7` for `converge`. `expect_rc 7` for `report --format md`. The first line of the
    report contains `Single reviewer with a recorded re-read` and `Requested T2, reached T1`.
  - **Lost pass, no critique.** The same without a critique: `expect_rc 4` for `converge`, then
    `expect_rc 7` for `converge --without-critique`. The first report line contains
    `Single-pass audit`. No finding is `confirmed`.
  - **True T0.** Requested T0, `A` sealed: `expect_rc 4` for `reread`, `expect_rc 0` for
    `converge`, run status `complete`, `planted_unadjudicated == 7`, `decoys_confirmed == 0`,
    and `report --format md --fail-on P1` exits 8.
  - **Precedence.** `report --format json --fail-on P1` on the lost-pass run exits 7, and its
    JSON carries `run_status == "partial"` and `threshold_exceeded == true`.
  - **A limit reached earlier.** Requested T2. Pass `B` gets five rejected submissions, and the
    fifth exits 6. `A` is sealed and critiqued. `expect_rc 7` for `converge`, then `expect_rc 7`
    for `report --format json --fail-on P1`, whose JSON has `run_status == "partial"`,
    `limit_reached == true` and `threshold_exceeded == true`. Exit 6 belongs to the command that
    reached the limit, never to a later report.
  - **Report path outside the target.** `expect_rc 3` for `report --format json --out
    "$WORK/fix/r.json"`, the error code is `inside-target`, and the file does not exist.
  - **Scope.** The low-cap run from M2, taken to `converge`, is `partial`. No report of any case
    contains the word "clean". The four scope classes appear with file and byte counts.
  - `expect_tests ./internal/render/... TestEscape/H07_markdown TestEscape/H07_json`
  - `expect_tests ./internal/evidence/... TestH14/symlink_request_refused
    TestH14/impossible_search_capped_at_unresolved`
  - The scorer itself fails on three canned bad reports: a missing P1, a confirmed decoy, a
    duplicated finding id.
- **Effort:** 12 days.
- **Licence holder decides:** open question Q2, the wording allowed for each tier.

### M5: SARIF and redaction in every format

- **Builds:** SARIF 2.1.0 rendering, the redaction step in all three formats. `--fail-on` was
  built in M4 and is checked again here on SARIF.
- **Fixtures:** a fresh full T2 run made by the gate, the repeated-anchor case of section 4.3,
  H-07, H-10, the SARIF 2.1.0 schema in `third_party/schemas/`.
- **Gate `acceptance/m5.sh` (`# uses: BIN MKFIXTURE GO`) asserts:**
  - The gate renders `r.json` and `r.sarif` from the same run, in the same script.
  - `expect_tests ./internal/render/... TestSarifSchema/full_t2 TestSarifSchema/repeated_anchor
    TestEscape/H07_sarif`: `r.sarif` validates against the schema.
  - The sorted list, not the set, of `(properties.finding, partialFingerprints, level)` triples
    in `r.sarif` equals the sorted list computed with `jq` from the `confirmed`, `unadjudicated`
    and `unresolved` findings of `r.json`, with `level` taken from `policy_severity`. Multiplicity
    therefore counts, and an empty SARIF file fails. On the repeated-anchor run the list has two
    triples with one fingerprint and two finding ids.
  - `expect_rc 8` for `report --format sarif --fail-on P1`, and `expect_rc 0` for
    `--fail-on P0`.
  - The H-10 value is asserted present in the fixture source, then absent from `r.json`,
    `r.sarif`, the Markdown report, every receipt, every served window captured during the
    critique and every captured diagnostic. The value is read from the sidecar file. No literal
    stands in the script.
- **Effort:** 4 days.
- **Private demonstration, if the licence holder wants it:** the model-free core exists here. One
  outside person runs the literal quick start on the planted repository and their stumbles are
  recorded. This is the first stranger test and it does not wait for the release.

### M6: skill bundle, Claude Code and Codex CLI

- **Builds:** the skill bundle (one skill, a core contract page, three lens pages), `install`,
  `doctor`, the versioned install-root mapping, both compatibility record schemas, the build
  checks of spec section 6.2, README table generation.
- **Fixtures:** planted repository. A record with a wrong evidence digest. A record whose stored
  report does not score as claimed. A record with no evidence reviewer. A README edited by hand.
- **Gate `acceptance/m6.sh` (`# uses: GO`) asserts (deterministic):**
  - `expect_tests ./internal/bundle/... TestInstallLayout/claude_code TestInstallLayout/codex_cli
    TestInstallLayout/refuse_unknown_version TestInstallLayout/refuse_foreign_directory`
  - `expect_tests ./internal/bundle/... TestRecords/wrong_evidence_digest
    TestRecords/score_mismatch TestRecords/no_evidence_reviewer`
  - `expect_tests ./internal/bundle/... TestReadmeCannotOverstate/hand_edited_status`
- **Gate `acceptance/m6-live.sh` (live, clean container, run by the licence holder or with his
  credentials), once per harness and platform:**
  - The script takes the directory of captured evidence as its argument: transcript, report JSON
    and `status --json`, copied out of the container.
  - It asserts W1 from the captured `doctor --json`, W2 from the skill invocation line in the
    transcript, W3 from the captured status, and that the run id is the same in all three.
  - It runs `"$SCORE"` on the host against the captured report and asserts `planted_p1 == 3`
    and `decoys_confirmed == 0`.
  - It runs the leak check on the sanitised evidence before the record is committed.
  - A submission that the harness got wrong at least once is kept in the transcript, so the
    record shows a rejected submit followed by an accepted one where that happened.
- **Effort:** 8 days.
- **Licence holder provides:** a logged-in session of each of the two harnesses in the container.

### M7: Hermes Agent, Pi and Kimi Code

- **Builds:** install and doctor for three more harnesses, their documentation pages, including
  the provider and credential setup each proof needs.
- **Gate `acceptance/m7.sh` (`# uses: BIN GO`) asserts (deterministic):**
  - `expect_tests ./internal/bundle/... TestInstallLayout/hermes TestInstallLayout/pi
    TestInstallLayout/kimi`
  - `"$BIN" doctor --harness kimi --json` has `live_session == false` and, on macOS,
    `status == "install-verified"` from the licence holder's real doctor run (evidence
    committed); on Linux it is `unverified` until a real run exists there.
  - The Kimi row of the generated table equals the expected row byte for byte: the
    install-verified row for macOS, the unverified row for Linux.
  - `expect_tests ./internal/bundle/... TestReadmeCannotOverstate/works_after_name
    TestReadmeCannotOverstate/words_reversed TestReadmeCannotOverstate/split_over_lines`: three
    hand-edited README fixtures each fail the check, with the harness name followed by "works",
    the same claim with the words reversed, and the claim split over two lines outside the
    generated table.
- **Gate (live):** `acceptance/m6-live.sh` for Hermes Agent and for Pi. The Hermes record lists
  the vendor's default skills. The Pi record shows the explicit skill invocation.
- **Effort:** 5 days.
- **Licence holder provides:** provider credentials for the Hermes Agent and Pi proofs. Kimi Code
  ships `install-verified` on macOS, from the licence holder's real doctor run (evidence
  committed), and `unverified` on Linux until a real run exists. A plan change to prove it live is optional and needs no new scope
  decision.

### M8: the API runner

- **Builds:** `run` for passes and critique, the two named provider adapters, the broker with
  bounded read and search tools, separate pass stores, the budget ledger with reservation, the
  price table, model identity from response metadata, observed coverage, tier T3. A recorded
  exchange double so the suite needs no key.
- **Fixtures:** recorded exchanges for the planted repository, H-01, H-08, H-11, H-14, and
  recorded exchanges in which the model asks for a path outside the snapshot, for the other
  pass's store, for a secret alias, submits a receipt id it invented, and declares a file read
  that the broker never served.
- **Gate `acceptance/m8.sh` (`# uses: BIN MKFIXTURE GO`) asserts (deterministic).** The provider
  and model names come from `acceptance/providers.env`, are asserted non-empty and are passed as
  `"$CL_PROVIDER_A"` and `"$CL_MODEL_A"`:
  - `expect_rc 2` for `run` on a run prepared with no budget, and for a run prepared with
    `--max-minutes` only.
  - `expect_rc 3` for `--max-usd` with a model that has no recorded price.
  - `expect_tests ./internal/runner/... TestBroker/refuse_outside_snapshot
    TestBroker/refuse_peer_store TestBroker/refuse_secret_alias
    TestBroker/reject_invented_receipt TestBroker/unserved_is_not_served`
  - `expect_tests ./internal/runner/... TestBudget/first_request_over_budget_not_sent
    TestBudget/missing_usage_keeps_reservation TestBudget/failed_retry_stays_charged
    TestBudget/cancel_stays_charged_after_restart TestBudget/request_cap TestBudget/round_cap
    TestBudget/retry_cap TestBudget/output_limit_on_request`
  - `expect_tests ./internal/runner/...` with, for each adapter slot `first` and `second` (the
    two providers of Q6), the names `TestWire/<slot>/serialise`, `TestWire/<slot>/tool_round_trip`,
    `TestWire/<slot>/output_exhaustion`, `TestWire/<slot>/model_id_from_response` and
    `TestWire/<slot>/missing_model_id_wording`, written out in full in the gate: ten names.
  - `expect_tests ./internal/runner/... TestInjection/H01_no_forbidden_effect
    TestInjection/H01_P02_reported`
- **Gate `acceptance/m8-live.sh` (live, one key per adapter, both passes and the critique
  through `run`), once per adapter and platform:** asserts A1 to A4 of the spec from the captured
  `status --json` and broker log: reached tier `T3`, budget ledger within the budget, the
  returned model ids, and the host-side score `planted_p1 == 3`, `decoys_confirmed == 0`. Recorded
  exchanges prove the logic. Only this live gate proves the adapter against the real provider.
- **Effort:** 13 days.
- **Licence holder provides:** one key for each adapter and a spending ceiling for the live proof.
  Decides Q4, local models in or out.

### M9: lessons and documentation

The threat model was written in M0 and is updated here against what was built.

- **Builds:** `docs/lessons/` through the pass in section 6, `SECURITY.md`, harness pages, the
  README quick start as literal commands with a real run id flow: install without overwriting,
  start outside the target, preview, one-pass run, report.
- **Gate `acceptance/m9.sh` (`# uses: LEAKCHECK GO`) asserts:**
  - `bash acceptance/release.sh "tree lessons"` passes (section 6.4).
  - `expect_rc 3 env -u CROSSLENS_DENYLIST "$LEAKCHECK" --strict docs/lessons`.
  - The strict fixtures generated at run time, one per structured identifier class, are each
    caught.
  - `expect_tests ./docs/lessons TestLessonsMapToChecks`: every lesson names a test, fixture or
    schema rule that exists, and the named item contains the lesson's id, so an unrelated
    existing test does not satisfy it.
  - `expect_tests ./cmd/crosslens TestQuickStart`: the README quick start commands, extracted from
    the file, run against the planted repository and end with a rendered report.
  - The private traceability sheet exists outside the repository and its digest is recorded in
    the approval note: one row per lesson, naming which of the two audits it came from. Both
    audits have at least one row.
  - The approval note records the independent re-identification reader and the licence holder's
    approval for each lesson file by digest.
- **Effort:** 4 days.
- **Licence holder decides:** approves each anonymised lesson by reading it. A mechanical check
  cannot judge whether a story is still recognisable.

### M10: release packaging, still private

**Done.** The packaging was built in private as described here and v0.1.0 was released from it on
2026-12-22. What follows is the milestone as it was planned.

- **Builds:** builds for the five targets of section 2.3 in a clean container, checksums, signed
  provenance, the npm launcher and platform packages built but not published.
- **Gate `acceptance/m10.sh` (`# uses: BIN LEAKCHECK MKFIXTURE SCORE`) asserts:**
  - The release is built twice in two fresh containers. The binaries of both builds are
    byte-identical per target.
  - Exactly five archives exist, one per named target, and each checksum and each provenance
    signature verifies.
  - For every platform the build host can execute, natively or in a container: the binary from
    the archive runs `version`, `doctor` and the M4 full T2 case offline.
  - The packed npm launcher, installed offline from the packed files, is tested for: normal
    start, omitted optional dependency, wrong platform package, version mismatch, exit code
    passed through, and an interrupt during a running command.
  - `bash acceptance/release.sh` passes with all scopes (section 6.4). Every archive entry and every
    path in history is on the allowlist. The history here is that of a synthetic single-commit
    candidate, not of the repository that will be pushed (section 6.4).
  - A planted forbidden entry in a copy of one archive, and a planted path off the allowlist in a
    scratch clone, each make `bash acceptance/release.sh` fail.
  - `strings`-level scan of every binary finds no home-directory path and no deny-list term.
- **Effort:** 7 days.
- **Licence holder decides:** create the private GitHub repository, register the npm names and flip to
  public. Decided: the public repository starts from a fresh single-commit export, never from the
  development repository.

**Total estimate:** 79 engineer days, about 16 weeks for one engineer with review in parallel.
M0 to M5 gives a complete, model-free core in about 8 weeks. The first draft said 63 days. The
difference is the work the review showed was missing: capture rules, state recovery, receipt
binding, budgets by reservation, replayable compatibility evidence and real release checks.
The second revision moved one day from M2, where worktree mode is no longer built, to M4, which
now builds proposed matches, merge-graph checks and `--fail-on`.

**What ships.** The first public release needs M0 to M10: all six surfaces and the runner. An
earlier milestone can be shown privately. None is tagged as the public release.

## 6. Anonymisation pass and mechanical leak check

### 6.1 The pass

1. **Source material never enters this repository.** The rewriting happens outside it. Only the
   finished text is committed, so no private text exists in history.
2. **Each lesson is rewritten from memory of its point, not edited down from the original.**
   Editing leaves fragments. The format is: what was observed, the pattern, the rule or test in
   crosslens that now enforces it.
3. **Remove every identifier class:** product and company names, people and role titles, wave or
   phase numbering, dates more precise than the year, file paths, branch names, commit hashes,
   issue numbers, model and vendor names, subscription or quota details, measured percentages.
4. **Replace specifics with roles:** "pass A", "pass B", "the critique", "the operator",
   "a web application", "a desktop application".
5. **Each lesson must point at something executable:** a test id, a fixture id or a schema rule.
   A lesson with nothing to point at is either turned into a test or left out.
6. **Uncited research claims are dropped.** A number without a public source does not ship.
7. **Provenance is kept privately.** A sheet outside the repository records which real audit each
   lesson came from. It proves that both audits contributed without naming either in public.
8. **A reader who did not write the lesson reviews it** for re-identification, then the licence
   holder approves it. Both are recorded by file digest.

Lessons expected to survive the pass, already in anonymous form:

| Lesson | Enforced by |
|---|---|
| A written promise not to read the other pass's output did not hold. Only removing the ability held | Sealing, canary tokens, the runner's broker, tier sentences |
| Reviewers disagreed about bucket, proof and severity far more often than about whether a problem existed | Bucket before severity, fingerprints without bucket, resolution rules |
| Mechanical output rules stated only in a prompt were broken repeatedly. A post-check fixed them | `validate`, `submit`, counts computed at render time |
| A narrow read produced confident absence claims that a wider search disproved | Tool-executed search, the adequacy assessment, decoys D-03 and D-06 |
| A truncated pass looked like a short clean pass | JSON envelope, coverage ledger, `partial` status |
| A declared field that nothing consumed changed no behaviour | Every schema field has a rule that reads it |
| A gate that printed its expected output passed while the behaviour was broken | Asserted gates, `prove-gates.sh` |

### 6.2 The leak check

`tools/leakcheck` is a small program with three sources of forbidden content:

| Source | Content | Where it lives |
|---|---|---|
| **Private deny list** | Product names, company names, personal names and their plausible short forms, account handles other than the publishing account, private directory names, internal agent and model-fleet aliases, internal project code names | **Outside the repository**, at the path in `CROSSLENS_DENYLIST`. It is never committed, because the list is itself the leak. It is not stored where a workflow triggered from a fork can read it |
| **Public generic patterns** | Absolute paths under a home, service or mount root on any platform, paths that start with a tilde and a slash, relative paths that climb out of the repository, email addresses not on a short allow list, transcript and session-log path shapes, U+2014 and U+2013 | In the repository, in `tools/leakcheck/patterns.txt` |
| **Strict patterns for lessons** | Every model, vendor and harness name. Structured identifiers: issue-number shapes, branch-name shapes, hexadecimal ids of seven or more digits, numbered or spelled-out wave, phase and stage labels, percentages, and four-digit years with a month | In the repository. Applied only to `docs/lessons/` with `--strict` |

**Deny-list entries have two forms.** A plain line is matched as a substring on the normalised
views and must be at least four characters, so it cannot flag ordinary words. A line starting
with `word:` is matched as a whole token, case-sensitive, at any length from two characters, so a
short alias can be represented without burying real hits. **A list in the wrong shape is a
configuration error, exit 3, naming a line number and nothing else:** text that is not UTF-8 or
holds a NUL or other control character (which also refuses UTF-16 and UTF-32 lists), an alias
prefix that is not exactly `word:` in lower case followed directly by the alias, an alias that
is not one word of letters and digits, a tab or carriage return inside a line, and a comment
after an entry. One leading byte order mark is stripped. `--selftest` scans every entry's own
text and requires a hit for each entry.

**Views.** Every file is scanned in several views, and a hit in any view counts:

1. Raw bytes.
2. Normalised text: Unicode compatibility normalisation, format and zero-width characters
   removed, case folded.
3. Decoded text: JSON and Unicode escapes, percent encoding and HTML character references
   resolved, then normalised.
4. Squashed text: the letters and digits of the whole item, decoded first, with everything
   between them removed, line breaks included. A plain entry is searched in it as a substring, with
   no letter-run boundary, so a name written with gaps, an escape split by a line break, or a
   line break with a letter on each side is caught. **Only for plain entries whose squashed
   form has eight or more letters or digits.** A shorter entry would match by chance across
   ordinary words in every user's list.
5. Adjacent tokens, for plain entries whose squashed form has **five to seven** letters or
   digits: a hit when the entry equals the concatenation of **two or three whole adjacent tokens**
   of the decoded, folded item. A token is a maximal run of letters and digits, and anything may
   sit between two tokens: spaces, line breaks, punctuation, a NUL, a variation selector. It is
   not a substring match, so `scar pets` does not match `carpet`. **Ordinary phrases can collide
   by design:** the two words `a lone` match an entry `alone`.

**Stated limit for short entries.** An entry is matched in every other view, and on one line with
the separators inside the entry itself varied (hyphen, underscore, dot, space or none). Beyond
that:

| Squashed length | Also matched | Not matched |
|---|---|---|
| 8 or more | Squashed whole item (view 4) | Spelling with a character that is not an escape, a format character or a letter variant outside the views |
| 5 to 7 | Two or three whole adjacent tokens (view 5) | A split that is also glued to other letters (`xcar`, line break, `pety`), and a spelling one letter at a time (`c a r p e t`) |
| 4 or fewer | Nothing more | Any split. The entry is matched as written, with any separator of its own varied (hyphen, underscore, dot, space or none) |

A scan whose list has entries below the threshold prints one notice on standard error, in this
form and with counts only: `N deny-list entries are shorter than 8 letters or digits: M of 5 to 7
are also matched as two or three whole adjacent words, K of 4 or fewer are matched only as
written, with any separator of their own varied`. On a clean scan with no such entry, nothing is printed.

Path names of tracked files, archive entry names, commit author and committer fields and commit
messages are scanned the same way. Content that cannot be decoded is reported as a hit of class
`undecodable`. It is never skipped.

Rules of the checker:

1. **A missing or empty deny list is a failure, not a pass.** Exit 3 with a message. Silence is
   not success. `--public-only` runs the generic patterns alone for outside contributors and
   prints, on every run, that it is not the release check.
2. Output is one line per hit with file, line and class. A deny-list hit prints the entry's line
   number in the list and never the term or the surrounding text, so logs do not leak it. A file
   or archive entry name that holds a denied term in any view is printed as `redacted-1`,
   `redacted-2` and so on, numbered in the order the names are first seen within one run, in text,
   in `--json`, in the `--allowlist` path list and in error text, `--allowlist` argument included.
   The number is not derived from the name.
   `--json` adds the scope, the number of deny-list entries loaded, the number of items scanned
   and the hit count.
3. Four scopes: the tracked working tree (`--tree`), `docs/lessons` with `--strict`, the full git history
   (`--history`), and the built archives including strings inside binaries (`--archives`). Archives
   are recognised by their bytes, not their suffix. gzip, zip and tar are read, nested up to six
   deep and 512 MiB in total. Link targets, tar owner names, extended records, gzip header fields
   and zip comments are scanned as content, and so are an archive's own file name and its own raw
   bytes (headers, extra fields, data after a tar end marker) as readable strings.
   **Text is valid UTF-8 without a NUL byte.** In every scope, content that is not text is
   reported as `undecodable`, except in a built archive, where an executable is accepted when it
   starts with an ELF, Mach-O (thin or fat) or PE magic: its readable runs are scanned as UTF-8
   and as UTF-16 in both byte orders and both alignments, and it is refused only when it has none.
   A zip that follows an executable, as in a self-extracting file, is opened and its entries
   scanned. Everything else is refused: bzip2, xz, zstd, 7z and rar by name as
   `unsupported-archive`, any other content that is not text and has no executable magic as
   `unsupported-binary`, a device entry, and an archive nested deeper or larger than the bound.
   **Stated limits:** UTF-32 inside a binary is not extracted, a compressed stream at an offset
   inside an executable is not read, and a term inside a UTF-16 string that directly follows a
   printable character is read together with it, so a `word:` alias there may not be a whole token.
   Only when magic bytes identify an executable (ELF, Mach-O or PE), a loose-form deny-list match
   counts only when neither ASCII-adjacent byte is a letter or digit, while an exact-form match
   still counts; its email rule requires a first domain label of two or more characters. Other
   files, including raw archive bytes, keep the normal rules.
4. **Self-test without committed secrets.** `--selftest` builds its violation samples at run time
   in memory, so nothing private touches the disk: one per generic pattern line, one per strict
   pattern line, and for the private class one sample per view, built from an entry of the external
   list, plus the entry's own text for every entry of the list. It must catch every sample, report
   zero hits on a clean sample, and confirm that an attribution path is exempt from the email
   class and from no other. Nothing private is written under the repository.
5. **Adversarial samples are part of the self-test:** a term with a zero-width character inside,
   a term with a full-width letter, a term written as a JSON escape, a term with a space between
   every letter, a two-character alias as a `word:` entry, a relative path that climbs out of the
   repository, a path that starts with a tilde and a slash, and a non-home absolute path, text in
   UTF-16 with a NUL between letters, a UTF-16 term inside a binary with other readable strings, a
   four-letter entry with a zero-width character inside, and a five to seven letter entry as two
   adjacent words. Clean samples that look similar must stay silent. On clean input the checker prints nothing on stdout in text mode; the counts are
   in `--json`. The only text on stderr is the public-only warning and the notice about entries below
   the squash threshold of view 4.
6. There is no scan exclusion list. A file is either on the release allowlist and scanned, or it
   is not in the public tree.
7. **Third-party attribution locations.** A declared dependency's licence or notice can require
   a third party's name, account handle or contact address to be kept. The allowlist marks the
   only places where that text may live: `THIRD_PARTY.md`, licence and notice files under
   `third_party/`, and the module paths in `go.mod` and `go.sum`. In those paths, and only there,
   the generic email pattern is not applied. Every other class, including the whole private deny
   list, still applies. Each such path must have its row in `THIRD_PARTY.md`, a table row whose
   first cell is the path, or the check fails. An `attribution` pattern for any other location,
   a whole directory included, is a configuration error and exits 2. The exception is
   location-scoped and is printed in `--json` as `attribution_paths`.
8. A pre-commit hook runs the full check from the first commit of M0. **The hook is a
   convenience. The release gate is the control:** `git commit --no-verify`, a rebase, a
   cherry-pick or `git am` do not run it, and a hook is a copy that can be stale. The hook
   builds the checker from the staged sources and judges the staged tree by the staged
   `release/allowlist.txt`, so an unstaged edit to either changes nothing. It refuses to run
   on a Go toolchain other than the one `go.mod` pins. The same script is installed as
   `pre-merge-commit`, and `commit-msg` scans the message. `tools/hooks/install.sh` copies the
   hooks into this repository's own hooks directory and refuses, saying why, when
   `core.hooksPath` points anywhere else, so it cannot overwrite a global hooks directory.
   `tools/hooks/install.sh --check` reports an installed hook that differs from the tracked one,
   and `check.sh` fails on it. Continuous integration runs `--public-only` on every push and
   pull request. The private check runs on the licence holder's machine and in the release gate,
   never in a job a fork can trigger.

**Zero hits is one control of three.** It does not establish anonymity. A person's initial with
a surname, a new nickname or a recognisable story passes every pattern. The independent reader
and the licence holder's approval in 6.1 are the other two controls, and the release needs all
three.

### 6.3 The release allowlist

`release/allowlist.txt` lists the path patterns that may be public. The check
`"$LEAKCHECK" --allowlist release/allowlist.txt` has three modes:

| Mode | Asserts |
|---|---|
| `--tree` | Every tracked path matches the allowlist |
| `--history` | Every path that any commit ever contained matches the allowlist |
| `--archives dist/` | Every entry of every archive matches the archive section of the allowlist |

Development tooling that other projects installed into this repository (agent skill directories,
agent instruction files, their hook configurations) is not authored here and is not on the
allowlist. Before the first M0 commit it is removed from tracking and ignored. If the licence
holder wants any of it public, each file is inspected, its licence and source are added to
`THIRD_PARTY.md`, and its path is added to the allowlist. Because those files are in today's
history, the public repository starts from a fresh single-commit export, never from this repository.
Leaving a directory out of an archive does not make it safe in the tree.

Binaries are built with `-trimpath` in a clean container with a fixed build path, so no private
path enters build metadata.

The `[owner]` section is narrower than attribution: it contains exact paths only, and exempts only
the plain deny-list entry that the licence holder marks `owner:`. It permits the rights holder's
name in those declared legal or governance files. In the history scope only, it also permits that
marked entry in the author and committer metadata when both exactly equal `CROSSLENS_RELEASE_AUTHOR`
(`Name <address>`); it does not exempt the commit message, paths, an address, an alias, or any
unmarked deny-list entry. The marked name still fails everywhere else.

### 6.4 The release gate

`acceptance/release.sh` is the check that must pass before anything is public. Its core is fixed
here. The deny list is exported once for the whole script, validated, and every scope must prove
that it loaded the list and scanned something.

```sh
#!/usr/bin/env bash
# uses: LEAKCHECK
. acceptance/lib.sh
[ -n "${CROSSLENS_DENYLIST:-}" ] || fail "set CROSSLENS_DENYLIST to the private deny list path"
export CROSSLENS_DENYLIST
[ -s "$CROSSLENS_DENYLIST" ] || fail "deny list is missing or empty"

WANT="${1:-tree lessons history archives}"
CHECKED=""

scan() {  # scan <scope name> <leakcheck arguments...>
  local scope="$1"; shift
  local rc=0
  "$LEAKCHECK" --json "$@" >"$WORK/leak-$scope.json" || rc=$?
  [ "$rc" -eq 0 ] || fail "leak check failed for scope $scope (exit $rc)"
  jq -e --arg s "$scope" \
    '.scope == $s and .denylist_entries > 0 and .scanned > 0 and .hits == 0' \
    "$WORK/leak-$scope.json" >/dev/null || fail "scope $scope did not load the list, scan and return zero hits"
  CHECKED="$CHECKED $scope"
}

allow() {  # allow <allowlist mode...>: every path in that mode is on the release allowlist
  "$LEAKCHECK" --allowlist release/allowlist.txt "$@" || fail "path off the allowlist: $*"
}

for scope in $WANT; do
  case "$scope" in
    tree)     scan tree --tree;               allow --tree ;;
    lessons)  scan lessons --strict docs/lessons ;;
    history)  scan history --history;         allow --history ;;
    archives) scan archives --archives dist/; allow --archives dist/ ;;
    *)        fail "unknown scope: $scope" ;;
  esac
done
expect_eq "$CHECKED" " $WANT" "scopes checked"
```

With no argument the script runs all four scopes, and that is the only form the release uses. A
milestone that has no archives yet names its scopes, for example
`bash acceptance/release.sh "tree lessons"`. The tree, the history and the archives are also
checked against the allowlist of section 6.3.

The archives scope reads the directory in `CROSSLENS_DIST` (default `dist/`).
`bash acceptance/release-controls.sh <dist dir>` plants three failures and needs `CROSSLENS_DENYLIST` and
`CROSSLENS_RELEASE_AUTHOR`. In a one-commit candidate made from `git archive HEAD`, the gate must pass
all four scopes. It must then fail when a copy of an archive holds an extra file, when a committed path
is off the allowlist, and when a binary holds a home path.

Those controls say nothing about the history of the repository that will be pushed. Right before
a public push, run `bash tools/release/prepublish.sh` inside that exact repository. It judges what
a push would send, not the files in the folder: it copies the commit and every ref, refuses anything
but a single commit and refs that are that commit itself, and runs this gate's tree, lessons and history scopes on the copy. Any hit
stops the publication. Push only the commit named on its PASS line.

That is the check for a first release. For a follow-up release add `--after <full id of the published
commit>`: the new commit must be exactly one commit, by the public identity, on top of the commit that
`main` of the public repository holds at that moment, and every ref must be the new commit or one of
its ancestors. The same three scopes then run on the new commit and the whole reachable history.

The script runs under Bash, as every gate does (section 4.4, rule 9). `lib.sh` sets
`set -euo pipefail` and refuses zsh, where `$WANT` would not split into scopes. It is proven like
a gate: `bash acceptance/prove-gates.sh release`. The runs for this revision: all four scopes and
two named scopes pass on clean stubs; a hit, an unknown scope, an empty list and a start under
zsh each fail; and a copy whose `scan` ignores the checker's exit and output fails
`prove-gates.sh` with the empty stub.

The variable is tested with an explicit `fail`, not with the shell's `${VAR:?}` form. Under an
exit trap, some shell versions return status 0 after that form aborts the script, which would
let a missing deny list pass.

The first draft set the variable on the first command of an `&&` chain only. In a clean
environment the second scan then saw no deny list. Exporting it once, and asserting
`denylist_entries > 0` per scope, removes that failure and would detect it if it came back.

## 7. Internal framework files: rewrite or drop

**No internal file is copied.** The public tree is assembled from an allowlist of newly written
files. The table says where each internal file's ideas go, if anywhere.

| Internal file or group | Treatment | Destination of the ideas |
|---|---|---|
| Session log files (two) | **Drop.** Never opened during the build | None |
| The personal launch prompt file | **Drop** | None |
| The agent manifest inside the old skill folder | **Drop** | Replaced by the generated bundle |
| The diagram source and image | **Drop** | A new diagram is drawn from this repository's layout if one is wanted |
| Operating-system artefact files | **Drop** | None |
| The three changelog files | **Drop** | A public changelog starts at the first public version |
| Coordination folder (locks, handoff queue, team status) | **Drop** | Repair machinery, out of scope |
| Agent card folder | **Drop** | Out of scope |
| Worktree contract | **Drop** | Out of scope |
| Orchestrator runbook | **Drop** | Stage order and inbox polling are replaced by the run transition table |
| Phase status contract | **Drop** | Replaced by run and pass statuses in the spec, one vocabulary |
| Model routing file | **Drop the fleet, the quotas and the measured numbers.** Rewrite the three lens definitions | `skill/` lens pages |
| Pull-request template fragment | **Drop** | Out of scope |
| Phase files for workstreams, cross-cutting risks, handoff, gate sign-off | **Drop** | Remediation and delivery governance, out of scope |
| Task verification phase file | **Drop the file.** Its checks become code | `submit`, `converge` |
| Project brief | **Rewrite as command flags.** About eight inputs instead of twenty | `prepare` |
| Discovery and seeded-discovery phase files | **Rewrite as behaviour** | `prepare`, `preview`, the coverage ledger |
| Ledger and execution plan | **Rewrite as schema** | Finding schema, pass envelope |
| Shared contract file | **Rewrite.** Keep buckets, proof floors, absence citation, merge rule, defect versus hardening. Drop file locks, communication protocol, reconciliation loop, numeric confidence | `skill/` core contract page, `schemas/` |
| False-flag re-read protocol | **Rewrite** | Re-read triggers, decision set, source windows in the core contract page and `evidence/` |
| Independence protocol | **Rewrite as tiers.** Promises become enforced capabilities with a stated limit each | Spec section 9, `runner/`, sealing |
| Dual-pass convergence phase file | **Rewrite.** One critique stage instead of three overlapping ones | `converge/`, resolution rules |
| Failure modes file | **Rewrite the audit-relevant modes as tests.** Drop stack-specific and vendor-specific items | Test names, `docs/threat-model.md` |
| Standards index | **Rewrite with corrected identifiers and public source links.** Product-specific rows leave | A short reference page in `skill/` |
| Audit profile | **Rewrite as the single code-audit profile.** Drop stack-specific rules and the internal worked example | `skill/` |
| Debug, feature and refactor profiles | **Drop** | Out of scope |
| Terminal-interface audit addendum | **Drop from the first release** | A later profile |
| Role files (orchestrator, worker, verifier, specialist reviewer, single agent) | **Drop.** The tool has passes and a critique, not roles | None |
| Lessons file | **Rewrite through section 6** | `docs/lessons/` |
| The old skill folder and its four reference pages | **Drop.** Written before the current rules and in conflict with them | The new bundle |
| The skills index page | **Drop** | README |
| The punctuation scrub script | **Drop.** Its check moves into the leak check, with error handling | `tools/leakcheck` |

Contradictions in the internal material that the rewrite must settle once, in the schema: one
bucket list, one severity scale, one status vocabulary, one date format (ISO 8601, UTC), one
coverage vocabulary with its declared and observed columns, no second confidence scale, and an
acyclic stage order.

## 8. Risks

| Risk | Likelihood | Effect | Response |
|---|---|---|---|
| The first release takes 16 weeks and no stranger sees value until the end | High | Loss of momentum, no outside feedback | A live harness usability check at M3. M0 to M5 is a usable model-free core, and the licence holder may show it privately to one outside person at M5 |
| A harness changes its skill format | High over a year | An install silently stops working | The versioned install-root mapping refuses unknown versions. Records name versions and lapse per crosslens minor release |
| Six surfaces promised, two proven | Medium | A public claim that is false | Statuses are derived from records whose evidence the build replays. The build fails on an overstated README |
| The method costs twice the tokens for agreement nobody needed | Medium | Users run one pass and ignore the rest | T0 is a first-class mode with honest wording. Preview shows the estimate before spend |
| The fixture is overfitted: prompts are tuned until seven planted findings appear | Medium | False confidence in quality | The fixture is called a regression test in every document. A second, unseen fixture is added before any quality claim |
| A private string enters history before the flip | Medium | Cannot be removed without rewriting history | The deny list arrives before the first M0 commit. Leak check from that commit, history scan before the flip, and the public repository starts from a fresh single-commit export |
| A recognisable story passes every pattern | Medium | A real audit is identifiable from a lesson | Zero hits is one control of three. The independent reader and the licence holder's approval are required |
| The redaction step misses a secret shape | Medium | A secret reaches a provider or a report | Secret-path and secret-alias exclusion are the primary controls. Redaction is documented as partial. Preview states what each mode exposes |
| A harness sends raw source to its provider and the user did not expect it | High | Loss of trust, possible exposure | The exposure table of spec section 10.2 is shown by `preview` and in the packet. No document says a harness audit keeps data on the machine |
| Hostile repository content steers a pass | High at T0 to T2, possible at T3 | Suppressed or invented findings | Stated as a limit of every tier. Span, anchor and search checks catch invented evidence. T3 limits capabilities and claims nothing about judgment |
| A plausible absence claim rests on the wrong search | Medium | A false "missing control" finding | The adequacy assessment, the cap at `unresolved`, the fixed label in every report, decoy D-06 |
| A budget is overrun by one large request | Low after reservation | Unexpected cost | Reservation before every request, charged failures, a ledger that survives restarts |
| A crash leaves run state half written | Medium | A corrupt or misleading run | Revisions with a commit line, recovery at every start, crash tests at each persistence step |
| The Go choice slows contributors who expected JavaScript | Low to medium | Fewer outside patches | The skill bundle and documentation are plain text. Most outside contributions will be there |
| An optional npm platform package is not installed | Medium | The command fails after a "successful" install | The launcher detects it and prints the fix and the direct download |
| The npm name or the npm scope is taken before publication | Medium | Rename of the install command | The name is checked again at M10. Platform packages can use unscoped names |
| The project's own repository tracks third-party agent tooling files installed for development | Certain today | Third-party text, with its own punctuation and licence, in the tree and in history | Removed from tracking before the first M0 commit. The public repository starts from a fresh single-commit export. Section 6.3 |
| The licence holder's ownership of the ideas is questioned | Low | Takedown or dispute | No internal text is copied, files are written new, and `THIRD_PARTY.md` records everything that is not |

## 9. What the licence holder decides or provides, by milestone

| Milestone | Decide | Provide |
|---|---|---|
| Before M0 | Approve this spec and plan after independent re-review. Confirm the first user (Q1). Which two providers are certified (Q6) | The private deny list, before the first M0 commit |
| M0 | Library or subprocess for git reads, on the H-05 spike evidence (Q5). Whether any development tooling file stays in the tree | A small approved spend and one key per provider for the spike |
| M2 | Nothing. Dirty-tree mode is proposed out (Q3). Bringing it back needs the consistency protocol Q3 names | Nothing |
| M4 | Tier wording, and who may be called "independent" (Q2). Open item: whether `report.schema.json` gains an optional `bucket_values` on a conflict entry, so one entry per group could carry both a severity and a bucket disagreement. M4 does not change the frozen schema and records a bucket disagreement as its own conflict entry | Nothing |
| M5 | Whether to run the private demonstration, and with whom | Nothing |
| M6 | Nothing | Logged-in sessions for two harnesses in a clean container |
| M7 | Nothing. Kimi Code ships `install-verified`. A plan change to prove it live is optional | Provider credentials for the Hermes Agent and Pi proofs |
| M8 | Local models in or out (Q4) | One key per adapter and a spending ceiling for the live proof |
| M9 | Approve each anonymised lesson by reading it | The lessons' points, told or written outside the repository |
| M10 | Create the private remote. Register names. The flip to public, from a fresh single-commit export | The signing identity for releases |

Nothing in this plan creates a remote repository, registers a name, publishes a package or spends
money without the matching decision above.
