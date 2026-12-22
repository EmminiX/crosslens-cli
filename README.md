# crosslens

![crosslens banner: checked citations and recorded decisions](docs/launch/assets/crosslens-banner-b.svg)

Audit a committed source snapshot with checked citations and recorded decisions. crosslens supports one-pass and two-pass workflows, a critique step, and Markdown, JSON, SARIF and HTML reports. It finds and documents. It does not fix. `spec.md` is the contract and `plan.md` the build plan.

## Install

**With npm** (Node.js 18 or later, on macOS or Linux):

```sh
npm install -g @mayart-labs/crosslens && crosslens version
```

It ends with `crosslens 0.1.1`. Keep optional dependencies enabled: the binary
for your system is one of them. No install script runs. `npx`, pnpm, yarn and bun do not work,
because they put that binary where the launcher does not look. Do not use `npx` inside a
repository you do not trust.

**From a release archive.** Each
[release](https://github.com/EmminiX/crosslens-cli/releases) holds one archive per system with
signed checksums. It needs no Node.js. Follow [Download and verify](#download-and-verify).

**From source**, with Git and Go 1.26.12 or later, as below. The first build may download Go
dependencies. Start in an empty directory. The commands put crosslens on the search path for the
current terminal session. To use it in a new terminal, add the same bin directory to your user
PATH.

### Build on macOS and Linux

```sh
git clone --depth 1 --branch v0.1.1 https://github.com/EmminiX/crosslens-cli.git crosslens-source &&
  cd crosslens-source &&
  mkdir -p "$HOME/.local/bin" &&
  go build -o "$HOME/.local/bin/crosslens" ./cmd/crosslens &&
  export PATH="$HOME/.local/bin:$PATH" CROSSLENS_REPO="$PWD" &&
  crosslens version
```

### Build on Windows x64

Use Windows PowerShell 5.1 or PowerShell 7, and Git for Windows. Windows is built, not yet
tested: no native Windows test has been run, whichever way you install.

```powershell
& {
  $ErrorActionPreference = 'Stop'
  git clone --depth 1 --branch v0.1.1 https://github.com/EmminiX/crosslens-cli.git crosslens-source
  if ($LASTEXITCODE -ne 0) { throw 'clone failed' }
  Set-Location -LiteralPath crosslens-source
  $BinDir = Join-Path $HOME '.local/bin'
  New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
  go build -o "$BinDir/crosslens.exe" ./cmd/crosslens
  if ($LASTEXITCODE -ne 0) { throw 'build failed' }
  $env:PATH = "$BinDir$([IO.Path]::PathSeparator)$env:PATH"
  crosslens.exe version
}
```

Both builds print `crosslens 0.1.1`. Stop on any error or version mismatch.

## A recorded fixture run

The banner contains the recorded fixture capture. The linked [raw terminal output](docs/launch/evidence/terminal.txt) and [score JSON](docs/launch/evidence/fixture-score.json) show the actual `converge` and scorer stdout captured on 2026-10-13. Pass and critique inputs come from the repository fixture. No live model or provider was used.

The fixture is a regression test, not a precision or recall benchmark. It recovered 7 / 7 planted defects, 3 / 3 planted P1 defects, and confirmed zero decoys. The numbers are the recorded [score JSON](docs/launch/evidence/fixture-score.json).

## Name and status

crosslens is a local source-repository audit tool from MayArt Labs.

Use `crosslens` to refer to the official project and unmodified releases. A fork or substantially
changed version must use a different main name. It may truthfully say that it is based on
crosslens, subject to the Apache 2.0 licence, without implying endorsement.

## Important

crosslens is a tool, not a security guarantee. It can miss real problems and can report things
that are not problems. A report is evidence to review, not proof that a repository is secure,
private, correct or compliant.

The software is provided under Apache License 2.0 without warranties or conditions except those
required by law. You are responsible for deciding what source may be read by a harness or sent to
a model provider, for checking provider retention terms, for protecting credentials and for
reviewing the output before acting on it. See `PRIVACY.md`, `SECURITY.md`, `CONTRIBUTING.md`,
`CODE_OF_CONDUCT.md`, `GOVERNANCE.md`, `LICENSE`, `NOTICE` and `THIRD_PARTY.md`.

`crosslens --help` lists commands and exit codes. Use `crosslens <command> --help` for command flags.

## Commands

Every command's flags and exit codes are listed in [docs/cli.md](docs/cli.md).

Order of a run: `prepare`, `packet`, `submit`, `converge`, `report`. With a critique tier, `reread` and the
critique `submit` come before `converge` (see below). After `prepare`, `preview` and `status` work at any point.

- `prepare <repo> --ref <ref> --tier T0|T1|T2|T3` snapshots a repository at a ref and declares the passes and coverage mode. Prints the run id. The path must be the repository root: a path inside a repository is refused with exit 3 unless `--whole-repo` is given, because prepare always snapshots the whole enclosing repository.
- `preview --run <id>` shows what a run will read, what it excludes, the scope denominators and an optional dated cost reference.
- `packet --run <id> --pass A|B --out <file>` writes the packet a harness reviews, including `--critique` for the critique packet.
- `run --run <id> --pass A|B --provider <name> --model <id>` runs a pass with the operator's own provider key.
- `submit --run <id> --pass A|B <envelope.json>` submits a pass envelope (`--critique` for the critique assessments).
- `reread --run <id> --json` lists the findings that need a decision.
- `window --run <id> (--finding <fid>|--pass A|B) --path <p> --lines <a>-<b>` serves a finding receipt or a pass-bound discovery coverage window.
- `search --run <id> --finding <fid> --pattern <s>... --scope <prefix>` runs a fixed-string search and issues a receipt for it.
- `converge --run <id>` settles the findings and ends the run complete, partial or failed.
- `report --run <id> --format md|json|sarif|html` renders the converged run as `md`, `json`, `sarif` or `html`.
- `status --run <id>` shows the state of a run.
- `abandon --run <id>` abandons one pass, or the whole run when no pass is named.
- `validate <file>` checks a pass file against the schema, with no run.
- `install --harness <name>` places the skill bundle for a harness.
- `doctor --harness <name>` reports what is installed and which harness was detected.
- `version` prints the version.

## Quick start

[Install](#install) crosslens first. It needs Git to read a repository. A manual review needs no
harness or provider key.

### Review a repository

Set `REPO` to the absolute path of the Git repository you want to review.

```sh
cd "$(mktemp -d)"
PASS_A="$PWD/pass-a.json"
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T0)"
crosslens preview --run "$RUN"
crosslens packet --run "$RUN" --pass A --out "$PWD/packet-a.md"
# Review the selected snapshot and write the pass envelope described in packet-a.md to PASS_A.
crosslens submit --run "$RUN" --pass A "$PASS_A"
crosslens converge --run "$RUN"
crosslens report --run "$RUN" --format md --out "$PWD/report.md"
```

In PowerShell, set `$env:REPO` to the absolute path of your target repository.
Pause after `packet` to prepare the review as described below.

```powershell
$Work = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $Work | Out-Null
Set-Location -LiteralPath $Work
$PassA = Join-Path $Work 'pass-a.json'
$Run = crosslens.exe prepare "$env:REPO" --ref HEAD --tier T0
crosslens.exe preview --run $Run
crosslens.exe packet --run $Run --pass A --out "$Work/packet-a.md"
# Review the snapshot and save the pass envelope to $PassA.
crosslens.exe validate "$PassA"
crosslens.exe submit --run $Run --pass A "$PassA"
crosslens.exe converge --run $Run
crosslens.exe report --run $Run --format md --out "$Work/report.md"
```

Run the commands outside the audited repository. `prepare` pins the commit and
`preview` lists the selected and excluded files. Before `submit`, review the
snapshot and write the pass envelope as described in `packet-a.md`. A finding
must cite lines and anchor text that exist in the selected snapshot. Use the
[manual envelope example](#without-a-harness) for the format and
`crosslens validate "$PASS_A"` to check the schema before submitting.

For tool-observed full coverage, add `--coverage full` to `prepare` and serve
all selected lines using `crosslens window --run "$RUN" --pass A --path "$FILE" --lines 1-20`,
adjusting the line range for each file. Otherwise label coverage as declared.
A T0 report presents cited findings without a separate re-read decision.

**With a harness.** Install and sign in to a compatible harness separately.
Check its version and permissions in the [harness pages](docs/harness/README.md).
Use `crosslens install --harness claude-code` or the matching harness name, then
`crosslens doctor --harness claude-code --json` to check the installation. Start
the harness outside the target, invoke the installed skill by name, and give it
`packet-a.md` to prepare `PASS_A`. `install` refuses an unrelated skill directory
unless you pass `--force`. The configured harness may send source to its provider.

**With the API runner.** `crosslens run` runs a pass (or the critique with `--critique`) with your
own provider key, `ANTHROPIC_API_KEY` or `OPENAI_API_KEY`, and a token or cost budget set at
`prepare`. It prints the provider, the endpoint host and the most bytes that can leave the machine
before the first request. The quick-start test does not run it, because it sends source to a
provider; the recorded-double tests in `cmd/crosslens` do.

```sh
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T3 --max-tokens 200000)"
crosslens run --run "$RUN" --pass A --provider anthropic --model "$MODEL"
```

Pass B, the critique and `converge` follow as in "Critique, converge and report" below.

## Without a harness

For a complete example on macOS or Linux you need a source checkout and Go. Use the
terminal where you [built from source](#build-on-macos-and-linux), or clone the repository and
set `CROSSLENS_REPO` to the checkout. This walkthrough supplies an example pass, so you can run it
without writing any files yourself. On Windows, use the manual review
above and the pass in `fixtures/submissions/good-a.json` as a format guide.

**On the fixture repository.** The committed fixture submission completes a single-pass T0
run. The fixture repository is invented for this project and the canned pass file belongs
to it, so the block first builds that repository from the committed planted source.

```sh
REPO="$(mktemp -d)/planted"
(cd "$CROSSLENS_REPO" && go run ./tools/mkfixture "$REPO")
cd "$(mktemp -d)"
PASS_A="$PWD/pass-a.json"
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T0)"
crosslens preview --run "$RUN"
crosslens packet --run "$RUN" --pass A --out "$PWD/packet-a.md"
sed "s/run-placeholder/$RUN/" "$CROSSLENS_REPO/fixtures/submissions/good-a.json" > "$PASS_A"
crosslens submit --run "$RUN" --pass A "$PASS_A"
crosslens converge --run "$RUN"
crosslens report --run "$RUN" --format md --out "$PWD/report.md"
```

**On your own repository.** Set `REPO` to the root of your repository (a committed `--ref`
is read; uncommitted edits are not) and run the same steps from a new directory outside it.
Do not use `good-a.json`: its findings cite the fixture's files, so `submit` rejects it with
exit 5 and `path-not-in-inventory`. You write the pass file yourself. The envelope schema is
the `schemas.envelope` field of `packet-a.md`, and `crosslens validate "$PASS_A"` checks a
file with no run. This block submits a pass that reports no findings and lists every
inventory file as read, which needs `jq`; it proves the flow, and it is not an audit. A
pass with findings cites lines and anchors that exist in your snapshot (see
`fixtures/submissions/good-a.json` for the shape).

```sh
REPO=/path/to/your/repo
cd "$(mktemp -d)"
PASS_A="$PWD/pass-a.json"
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T0)"
crosslens preview --run "$RUN"
crosslens packet --run "$RUN" --pass A --out "$PWD/packet-a.md"
jq --arg run "$RUN" '{schema:"crosslens.pass/1", run:$run, pass:"A", lens:"contract",
  reviewer:{kind:"harness", name:"by-hand", model:"none"}, findings:[],
  coverage:[.inventory[] | {path, state:"read", reason:null}]}' "$PWD/packet-a.md" > "$PASS_A"
crosslens submit --run "$RUN" --pass A "$PASS_A"
crosslens converge --run "$RUN"
crosslens report --run "$RUN" --format md --out "$PWD/report.md"
```

**Exit 4 from `converge` or `report`** is a state error, not a bad repository. The usual
causes: `submit` was rejected (exit 5) or not run, so `converge` says `pass-open`; `report`
ran before `converge` (`not-converged`); or the run id is not in this shell's state
directory (`run-not-found`), for example after changing `CROSSLENS_STATE_DIR`. Fix the
earlier step and run the command again.

## Download and verify

Every [release](https://github.com/EmminiX/crosslens-cli/releases) holds five archives:

| Target | Archive |
|---|---|
| darwin-arm64 | `crosslens-<v>-darwin-arm64.tar.gz` |
| darwin-x64 | `crosslens-<v>-darwin-x64.tar.gz` |
| linux-arm64 | `crosslens-<v>-linux-arm64.tar.gz` |
| linux-x64 | `crosslens-<v>-linux-x64.tar.gz` |
| win32-x64 | `crosslens-<v>-win32-x64.zip` (built, not yet tested) |

darwin-arm64 is a Mac with Apple silicon and darwin-x64 a Mac with an Intel processor. Beside the
archives are `SHA256SUMS` and `provenance.json`, a [Minisign](https://jedisct1.github.io/minisign/)
signature for each (`.minisig`), and the public key, `crosslens-release.pub`. `provenance.json`
names the source commit, the build image and the digest of every binary.

Every archive ships the licence material with the binary: `LICENSE`, `NOTICE`,
`README.md`, `SECURITY.md`, `THIRD_PARTY.md`, `THIRD_PARTY_NOTICES` and the
`third_party/` licence files. `THIRD_PARTY_NOTICES` is generated from the modules
linked into the built binary. Regenerate it with `go run ./tools/gen-notices` and
verify it with `go run ./tools/gen-notices --check` before a release.

**1. Get the key fingerprint**, the 64 lowercase hex characters of the SHA-256 of the whole public
key file. It is published on a separate channel, the documentation page
<https://crosslense.eu/docs>. Never take it from the page that serves the archive: whoever could
replace the archive there could replace the fingerprint too. That is why this file does not
print it. Stop if you cannot get it from the separate channel.

**2. Install Minisign** from your package manager, not from the release page.

**3. Download and check, before extracting.** Work in an empty directory. Do not edit the files.

**macOS and Linux** need `curl` and `shasum`. Set `ARCHIVE` to the exact file name and
`CROSSLENS_SIGN_PUB_SHA256` to the fingerprint, for example
`export ARCHIVE=crosslens-0.1.1-darwin-arm64.tar.gz`.

```sh
for file in "$ARCHIVE" SHA256SUMS SHA256SUMS.minisig provenance.json provenance.json.minisig crosslens-release.pub; do
  curl -fLO "https://github.com/EmminiX/crosslens-cli/releases/download/v0.1.1/$file" || break
done
```

```sh
(
  set -eu
  actual=$(shasum -a 256 <crosslens-release.pub | cut -d' ' -f1)
  [ "${#actual}" = 64 ] && [ "$actual" = "${CROSSLENS_SIGN_PUB_SHA256:-}" ] ||
    { echo "public key fingerprint refused" >&2; exit 1; }
  minisign -V -m SHA256SUMS -p crosslens-release.pub
  minisign -V -m provenance.json -p crosslens-release.pub
  expected=$(awk -v file="$ARCHIVE" '$2 == file { print $1 }' SHA256SUMS)
  [ "${#expected}" = 64 ] && [ "$expected" = "$(shasum -a 256 <"$ARCHIVE" | cut -d' ' -f1)" ] ||
    { echo "archive refused" >&2; exit 1; }
  echo "Checksum matches $ARCHIVE"
)
```

**Windows x64** uses Windows PowerShell 5.1 or PowerShell 7. Download the same six files, with
`crosslens-0.1.1-win32-x64.zip` as the archive, from the release page. Set
`$env:CROSSLENS_SIGN_PUB_SHA256` to the fingerprint from the separate channel.
Copy the whole block, including the first and last lines. They make it stop as one unit.

```powershell
& {
  $ErrorActionPreference = 'Stop'
  $Pin = (Get-FileHash -Algorithm SHA256 -LiteralPath 'crosslens-release.pub').Hash.ToLowerInvariant()
  if ($Pin -cne $env:CROSSLENS_SIGN_PUB_SHA256) { throw 'public key fingerprint refused' }
  minisign -V -m SHA256SUMS -p crosslens-release.pub
  if ($LASTEXITCODE -ne 0) { throw 'SHA256SUMS signature refused' }
  minisign -V -m provenance.json -p crosslens-release.pub
  if ($LASTEXITCODE -ne 0) { throw 'provenance.json signature refused' }
  $Archive = 'crosslens-0.1.1-win32-x64.zip'
  $Digest = (Get-FileHash -Algorithm SHA256 -LiteralPath $Archive).Hash.ToLowerInvariant()
  if ((Get-Content -LiteralPath SHA256SUMS) -cnotcontains "$Digest  $Archive") { throw 'archive refused' }
  "Checksum matches $Archive"
}
```

Continue only if the final line says `Checksum matches` followed by your file name.
Extract into a new folder. Run `./crosslens version` there on macOS or
Linux, or `./crosslens.exe version` on Windows. The expected output is
`crosslens 0.1.1`. Then move the binary to a directory on your PATH.

## Compatibility

`crosslens install --harness <name>` places the skill bundle in the harness's user-level skills
directory, found through a versioned mapping from the harness version to the install root. A
harness version outside the mapping is refused, and so is a skill directory crosslens did not write
(`--force` replaces it). `crosslens doctor --harness <name> --json` reports the bundle digest, the
detected version and the status below.

"Unverified" means no compatibility record exists yet for that surface and platform.
A row gains a recorded status when a live run record is committed to `compat/records/`
and its evidence replays in the gate.

The table is generated from `compat/records/` by `go run ./tools/readmetable` and compared with the
records, byte for byte, by a test. A status is derived from a record whose evidence the build
replays. It is never typed by hand, and a record applies to one crosslens minor version only.

<!-- compat-table:start -->
| Surface | Platform | Status | Tested surface version | Date |
|---|---|---|---|---|
| Claude Code | linux | unverified | - | - |
| Claude Code | macos | unverified | - | - |
| Codex CLI | linux | unverified | - | - |
| Codex CLI | macos | unverified | - | - |
| Hermes Agent | linux | unverified | - | - |
| Hermes Agent | macos | unverified | - | - |
| Pi | linux | unverified | - | - |
| Pi | macos | unverified | - | - |
| Kimi Code | linux | unverified | - | - |
| Kimi Code | macos | install verified, not yet run in a live session | 2.1.1 | 2026-10-11 |
| Plain API | linux | unverified | - | - |
| Plain API | macos | unverified | - | - |
<!-- compat-table:end -->

## Preparing a run

`crosslens prepare <repo> --ref <ref> --tier T0|T1|T2|T3 [--coverage full|sample|declared]` pins the commit the ref names, prints the
run id and writes the run's state under the state directory. `preview --run <id> [--provider <name> --model <id>]` shows what will be
read and what will not, and `status --run <id>` shows where the state lives. Only committed
content is audited; an uncommitted edit is shown by `preview` as a difference and is never read
into a pass.

**Which repository is audited.** The root is found from the path you name, by walking up to the
first directory that holds a `.git` directory (or that is a bare repository). When the path you
name is inside a repository but is not its root, `prepare` refuses with exit 3 and the error
`not-repository-root`, naming the path you gave and the repository root it would prepare; pass
`--whole-repo` to accept that scope (stderr then names the root), or name the repository root.
Git must agree with the choice of root: the same git directory, bare or not, and for a work tree the same top
directory. Exactly these are refused, with exit 3, because each would let the audited repository
choose which repository is read:

| Refused | Error |
|---|---|
| a `core.worktree` or `core.bare` that disagrees with the path you named | `repository-redirected` |
| a `.git/commondir` file (`git rev-parse --git-common-dir` is not the git directory) | `repository-redirected` |
| any symlink anywhere inside the git directory (`objects/pack`, `objects/<xx>`, `objects/info`, `refs/heads`, a single ref file, `HEAD`, `packed-refs`, at any depth), or `objects`, `refs`, `HEAD`, `packed-refs` of the wrong type | `repository-redirected` |
| an `objects/info/alternates` file (a clone made with `--reference` or `--shared`; run `git repack -a -d` to make it standalone) | `repository-redirected` |
| a `.git` that is a file (`gitdir:` elsewhere, as in linked worktrees and submodules) or a link | `gitdir-file` |

For a linked worktree or a submodule, name the repository that holds the objects and pick the
commit with `--ref`. This is the list the code checks; it does not claim that no other way of
building a repository can confuse Git, and a repository you do not own is refused by Git itself.
**Where state lives.** `$CROSSLENS_STATE_DIR`, or else the per-user state directory. A state
directory or `--out` path inside the audited repository, through any link, is refused with exit 3
and the error `inside-target`. If a run's repository has since been moved or deleted, `status` and
`preview` still work. Runs are kept on disk under `$CROSSLENS_STATE_DIR/runs/<id>` after they finish or are abandoned; remove a run by deleting its directory.

**A stale run lock.** A command that is killed leaves its lock record behind. On the same machine
the next command takes it over. A record from another machine (compared by a machine identifier,
not the host name) is never taken over: the error `lock-foreign-host` prints the lock file path.
If you know that process is dead, delete that file and run the command again.

**Operator limits.** Set these in the environment of the command. They are never flags and nothing
inside the audited repository can change them. A value that is not a positive whole number is
exit 3 with the error `invalid-environment`, and the message names the variable.

| Variable | Meaning | Default |
|---|---|---|
| `CROSSLENS_MAX_FILE_BYTES` | Largest file selected, in bytes; a larger one is excluded as `oversize` | 1048576 |
| `CROSSLENS_MAX_FILES` | Most files selected; later files are `not captured` and the run can only end partial | 5000 |
| `CROSSLENS_MAX_BYTES` | Most bytes selected in total, with the same effect | 67108864 |
| `CROSSLENS_MAX_DEPTH` | Deepest directory level captured; deeper files are `not captured` | 32 |
| `CROSSLENS_TIMEOUT_SECONDS` | Time limit for the capture, 1 to 86400; reaching it is exit 6 | 120 |
| `CROSSLENS_SECRET_GLOBS` | Comma-separated globs added to the built-in secret paths, which cannot be removed; an invalid glob is exit 3 with the error `invalid-secret-glob` | none |

A file whose bytes equal those of a non-empty secret-path file is excluded as `secret-alias`.
A one-line, non-empty secret file aliases identical files, and an empty secret file aliases nothing.
Each exclusion is listed with its reason in `preview`.

## Contributing

Go is pinned in `go.mod`. Before the first commit, and again after every pull that changes
`tools/hooks/`, install the hooks:

```sh
sh tools/hooks/install.sh
```

`acceptance/check.sh` fails when an installed hook is missing or stale, so the gate does not run
until this is done. `sh tools/hooks/install.sh --check` reports what is wrong. The hooks are a
convenience, not the control: the release gate is. Never commit with `--no-verify`.

Run a milestone gate with Bash, from the repository root:

```sh
export CROSSLENS_DENYLIST=/path/to/your/private/denylist.txt   # maintainers only
bash acceptance/check.sh m1
```

A contributor without the private deny list runs the public check alone:

```sh
go run ./tools/leakcheck --public-only --tree
```

## Test

```sh
go vet ./...
go test ./...
go run ./cmd/crosslens --help
```

Exit codes are the same for every command and are printed by `crosslens --help`.

## Critique, converge and report

Once every declared pass is sealed, failed or abandoned (and at least one is sealed):

1. `crosslens reread --run <id> --json` lists every finding with the re-read triggers that apply
   and the proposed matches. A proposed match is only a proposal: it never groups or confirms.
2. `window --finding <fid> --path <p> --lines <a>-<b>` serves redacted source and
   `search --finding <fid> --pattern <s>... --scope <prefix>` runs a fixed-string search. Each
   writes a receipt, bound to this run, this snapshot and that finding. A path that is a secret, an
   alias of one or a symlink is exit 9. A search pattern that shares eight or more characters with
   a secret in the snapshot is exit 3, `pattern-overlaps-secret`, with no count; a critique reason
   that does has those characters masked before it is stored.
   `window --pass A|B --path <p> --lines <a>-<b>` records a discovery coverage observation; it is
   not a critique receipt.
3. `submit --run <id> --critique <file>` takes the assessments: one JSON object with `schema`
   (`crosslens.critique/1`), `run`, `reviewer` and `assessments`, each a `crosslens.assessment/1`.
   The file is checked as a whole and rejected whole, with exit 5 and one stable error code
   (`receipt-unbound`, `assessment-missing-receipt`, `assessment-adequacy`,
   `assessment-merge-target`, `assessment-transition`, `tool-only-field`). The order of the
   assessments in the file does not matter.
4. `converge --run <id>` settles the run. Exit 4 while a finding still needs an assessment, 7 when
   the run is not `complete`. `--without-critique` is the operator's recorded downgrade to the T0
   rules: every finding is `unadjudicated` and the run is `partial` if a higher tier was asked for.
5. `report --run <id> --format md|json|sarif|html [--out <file>] [--fail-on P0|P1|P2|P3]`. The report is
   always written. Exit 7 when the run is not `complete`, else 8 when a counted finding is at or
   above `--fail-on`, else 0. It is never 6: a limit reached earlier shows as 7 and in the
   `limit_reached` field next to `run_status` and `threshold_exceeded`.

`abandon --run <id> --pass A|B` ends a pass that is open or failed. `tools/score` compares a JSON
report with `fixtures/expected.json`.

## Roadmap

A live proof of each harness surface is a compatibility record, not a quick-start step; the
compatibility table above shows which exist. How to report a vulnerability is in `SECURITY.md`.
