# crosslens: spec

> **Start here:** [1. Vocabulary](#1-vocabulary), [5. Behaviour](#5-behaviour), [15. Decisions and open questions](#15-decisions-and-open-questions).

Written 2026-10-09. Revised the same day after an independent review of the first draft, and
again after the first independent re-check. Status: draft for re-review.
No product code exists yet.
This file records what was decided and what is proposed. Section 2 separates the two.

`crosslens` is a local audit tool for source repositories. Two passes read the same pinned
snapshot without seeing each other. The tool checks every citation mechanically and records what
it observed. A critique step settles disagreements by named rules. The tool attests observations.
The model supplies assessments. The report never presents one as the other. It finds and
documents. It does not fix.

## 1. Vocabulary

| Word | Meaning here |
|---|---|
| **run** | One audit of one snapshot. Has an id, a state directory and a terminal status |
| **snapshot** | The exact bytes being audited: the tree of one resolved commit, read from immutable Git objects |
| **inventory** | The list of snapshot files selected for review, each with size and SHA-256 |
| **pass** | One reviewer's complete read of the inventory. A run declares pass `A`, and pass `B` when the requested tier needs it |
| **critique** | The stage after the passes that re-reads findings against wider source and records a decision for each |
| **lens** | The focus a pass is asked to apply: `contract`, `control-flow`, `chain` or `security` |
| **packet** | The file the tool hands to a reviewer: trusted policy, the inventory, the schema, the lens |
| **finding** | One claimed problem, as a JSON object that follows the finding schema |
| **anchor** | A short exact string the reviewer quotes from the cited lines, so the tool can check the citation is real |
| **receipt** | A tool observation: bytes the tool checked or served, or a search the tool executed. Written only by the tool. It contains no judgment |
| **assessment** | A model's declared judgment about a finding: a decision and a reason. Stored by the tool, always labelled as declared, never as observed |
| **coverage ledger** | Every inventory file with the state a reviewer declares: `read`, `skipped` with a reason, or `failed` |
| **observed coverage** | Observed coverage is the set of files served in full to one pass by the discovery window command or the runner broker; it does not prove that the reviewer read or understood them. |
| **tier** | The independence level a run actually reached. It limits what the report may claim |
| **harness** | An AI coding tool that hosts a model session: Claude Code, Codex CLI, Hermes Agent, Pi, Kimi Code |
| **runner** | The opt-in part of crosslens that calls a model provider API directly |
| **operator** | The person who starts the run. The only source of trusted instructions |

## 2. What is decided and what is proposed

### 2.1 Decided by the licence holder on 2026-10-09

1. The first release is the fuller tool: a local command-line core that owns the deterministic
   steps, a self-contained skill bundle as the interface to harnesses, and an opt-in API runner
   for mechanically independent passes.
2. The name is `crosslens`. It is published under the licence holder's personal GitHub account
   `EmminiX`. The licence is Apache-2.0.
3. Six surfaces are supported on day one: Claude Code, Codex CLI, Hermes Agent, Pi, Kimi Code
   and plain API use.
4. Lessons from two real audits ship anonymised: no product names, no wave numbers, no people,
   no paths.
5. Audit only. Multi-agent repair machinery (locks, leases, worktrees, handoff queue) stays out.
   The single lock that protects one run's own state directory is state integrity, not repair
   machinery.
6. The repository starts private and becomes public only when the licence holder says so.

### 2.2 Proposed in this spec, not yet approved

Everything else in this file is a proposal. The items most likely to be changed are listed in
section 15 as open questions. A reviewer should treat an unlisted design choice as proposed too.

## 3. Problem

A person who asks an AI harness to "audit this repository" gets a list of plausible complaints.
Nothing separates a current, reachable defect from a guess, a stale reading or a style opinion.
Nothing records which files were never read. A second opinion from another model usually sees the
first opinion before it forms its own, so agreement proves little.

The method that fixes this exists as a set of long process documents that an agent has to
remember. Rules that depend on an agent remembering them fail under load. The parts that can be
checked by a program should be checked by a program.

## 4. First user

**Proposed, see open question Q1.** One developer or maintainer who already works inside an AI
harness and wants a whole-repository audit before a release or a handover. They are not asking for
a pull-request comment bot.

After install, this person can:

1. Pin a repository state and see exactly which files will be reviewed and which will not, before
   any model is called and before any money is spent.
2. Run one or two review passes inside the harness they already use, or through a provider API.
3. Submit each pass and be told, by a program, which findings cite lines that do not exist, files
   outside the inventory, or absences nobody searched for.
4. Get a merged report in Markdown, JSON and SARIF where every surviving finding has a bucket, a
   severity, a checked source span and its receipts, and every dropped finding has a reason.
5. Read, on the first line of the report, which independence tier the run reached and what that
   tier does and does not prove.

## 5. Behaviour

Numbered so the plan can reference each item.

- **B1 Pin immutable bytes.** `prepare` resolves the requested ref to one commit SHA and reads
  that commit's tree from Git objects. No later command reads a moving ref or the live working
  tree. Uncommitted changes are not audited in the first release (Q3). Section 10.1 has the
  capture rules.
- **B2 Show scope first.** `preview` lists selected files, excluded files with a reason each, the
  size and estimated token count per file, the exposure for the chosen mode (section 10.2) and
  any difference between the working tree and the snapshot. Preview shows the coverage mode, source token estimate per pass, and a dated cost reference when the operator gives a priced provider and model; it calls no model.
- **B3 Hand out packets.** `packet` writes the packet for one pass. The packet for pass `B` never
  contains anything from pass `A`. The critique packet contains the reread worklist, decision rules, assessment schema and exact critique file shape; it contains no pass canaries or raw source.
- **B4 Check submissions.** `submit` accepts a pass only if every finding validates against the
  closed schema, every cited span exists in the snapshot, every anchor occurs inside its span,
  every cited path is in the inventory and the coverage ledger accounts for every inventory file.
- **B5 Seal passes.** An accepted pass is sealed. Its content is not readable through any crosslens
  command until the other declared pass is sealed, failed or abandoned.
- **B6 Execute searches itself, and claim only what a search shows.** A claim that something is
  missing must carry a search that crosslens runs over the snapshot. The model proposes the
  search. The tool records the result. A zero-match result proves that those strings do not occur
  in that scope. It does not prove the control is missing. Section 8.4 has the rule.
- **B7 Require re-reads where the tier has a critique.** `reread` lists the findings that must be
  read again against a wider source window before a critique decision is accepted. At tier T0
  there is no critique, and no finding is called confirmed. Section 7.4 has the matrix.
- **B8 Converge by rule.** `converge` merges the passes: proposed matches that only the critique
  can turn into one root cause (section 8.5), a conflict register for disagreements, and a named
  rule for each resolution. A finding with checked evidence that only one pass reported
  survives. Agreement is not required for survival.
- **B9 Report from one state.** `report` renders Markdown, JSON and SARIF from the same converged
  state. The three formats cannot disagree.
- **B10 Never report clean after skipping work.** A run with a failed or abandoned pass, a
  selected file no pass read, a capture error or an exhausted cap ends as `partial`, with a
  distinct exit code. Section 7.6 separates a scoped exclusion from skipped work.
- **B11 State the tier.** Every report carries the tier and the fixed sentence for that tier from
  section 9. No flag removes it.
- **B12 Install the bundle.** `install --harness <name>` places the skill bundle where that
  harness loads skills. The bundle is embedded in the binary, so its version always matches.
- **B13 Run passes through an API on request.** `run` executes a pass through a provider API with
  only bounded read and search tools over the snapshot. It refuses to start on a run that has no
  token or cost budget. Section 10.3 states what each budget guarantees.
- **B14 Write nothing into the target repository.** Run state lives in the operator's state
  directory, outside the audited repository. A state directory or an `--out` path that resolves
  inside the target, through any alias, is refused with code 3 and error `inside-target` before
  anything is written. Plan section 2.4 has the check.
- **B15 Select the run explicitly.** Every command that reads or changes run state takes
  `--run <id>`. There is no implicit current run, so two runs in two terminals cannot be confused.

## 6. The six surfaces

### 6.1 What "works" means

A **harness** surface works when all four of these are true on a clean machine:

| # | Check | How it is observed |
|---|---|---|
| W1 | `crosslens install --harness <name>` exits 0 and places the bundle | `crosslens doctor --harness <name> --json` reports `bundle: present` with the bundle digest and the detected harness version |
| W2 | A new session of the harness loads the `crosslens` skill by explicit invocation | The harness's own skill invocation, captured in the session transcript. A skill that is merely listed or discoverable does not pass W2 |
| W3 | Invoking the skill on the fixture repository produces a pass that `submit` accepts | `crosslens status --run <id> --json` shows pass `A` as `sealed`, for the same run id that appears in the transcript |
| W4 | After `converge`, the report of that same run contains every planted P1 finding and no decoy confirmed as a defect | The scoring tool, run against `expected.json`, prints `planted-p1: 3/3` and `decoys-confirmed: 0`. Section 4.1 of the plan fixes the truth conditions |

The **plain API** surface has no skill and no harness session, so W1 and W2 do not apply to it.
It works when these four are true:

| # | Check | How it is observed |
|---|---|---|
| A1 | `crosslens run` completes both passes and the critique against a named provider adapter within the run's budget | The budget ledger in `status --json`, with the endpoint host and the model id returned by the provider |
| A2 | Both passes are sealed and the run reaches T3 | `status --json` |
| A3 | The broker refused every out-of-bounds request in the isolation fixtures | The broker log in the run state |
| A4 | The same scoring as W4 | The scoring tool |

A **clean machine** is a fresh Linux container, or a fresh macOS user account, that contains only
the harness as its vendor ships it, its credentials and the crosslens binary. "As its vendor
ships it" means vendor defaults only: skills that the harness bundles by default stay and are
listed in the record. No operator-added skills, no user configuration.

Scoring runs on the host, from the report captured out of the container. The container does not
hold the Go toolchain or this source tree, and the proof does not pretend otherwise.

Linux and macOS are certified separately. A record for one platform says nothing about the other.

W4 checks one planted regression fixture. It is not a measure of audit quality.

### 6.2 Compatibility records keep the claims honest

Each proof is stored as `compat/records/<surface>-<platform>.json`. Two closed schemas exist:
`crosslens.compat.harness/1` with W1 to W4, and `crosslens.compat.api/1` with A1 to A4. Both
carry: surface, platform, surface version, crosslens version, date, the install root used, the
exact invocation, how the pass was submitted (`model` or `operator`), the check results, the
reviewer role that checked the evidence, and the SHA-256 of each evidence file.

**Evidence is replayable, not asserted.** The sanitised transcript, the report JSON and the
scorer output are committed under `compat/evidence/<surface>-<platform>/`, after they pass the
leak check. The build:

1. Recomputes each evidence digest and compares it with the record.
2. Re-runs the scoring tool on the stored report and compares the result with the record's W4 or
   A4 value.
3. Checks that the run id in the transcript is the run id in the report.
4. Rejects a record whose evidence reviewer is missing or equals its author role.

A record never stores a status. The status is derived:

| Status | Meaning |
|---|---|
| `verified` | All four checks passed in a live session and the four build checks above hold |
| `install-verified` | W1 passed and the bundle layout matches the vendor's published skill format. No live session was run |
| `unverified` | No record, or a record the build checks reject |

A record applies to the crosslens minor version and the surface version it names. A record for
another crosslens minor version is ignored, so each minor release is proven again. The generated
table prints the tested surface version and the date beside every status.

The compatibility table in the README is generated from these records and compared byte for byte
by a test. A hand-written `verified`, in a record or in the README, fails the build.

### 6.3 Per surface

Install locations below come from each vendor's documentation as read on 2026-10-09. The binary
holds a versioned mapping from harness version range to install root. `install` and `doctor`
detect the installed version with the harness's own version command. A version outside the
mapping gets a clear refusal, not a guess. `install` never overwrites an existing skill directory
that it did not write, unless the operator passes `--force`.

| Surface | How the user reaches crosslens | What is specific | Proof on a clean machine |
|---|---|---|---|
| **Claude Code** | Directory-form skill in the user-level skills directory. The skill calls the installed binary | Target is `verified` at first release. The session is started outside the target repository, because this harness loads repository skills and parent instruction files | Container, W1 to W4 |
| **Codex CLI** | Directory-form Agent Skill in the user-level skills directory given by the versioned mapping | Target is `verified` at first release. The proof runs with the target repository read-only and the crosslens state directory as the one writable root. Where the installed version cannot express that, the operator submits the pass file and the record says `operator` | Container, W1 to W4 |
| **Hermes Agent** | Directory-form skill in the Hermes skill tree. All state stays with crosslens. No orchestration plugin | Target is `verified` at first release. The vendor's default bundled skills are present and listed in the record | Container, W1 to W4 |
| **Pi** | Agent Skill in the agent skills directory, invoked explicitly by its skill command | Target is `verified` at first release. Needs a provider key for the proof. The record pins the provider and notes any skill of the same name earlier in the load order | Container, W1 to W4 |
| **Kimi Code** | Directory-form skill, loaded through the harness's skills directory option when needed | See 6.4 | See 6.4 |
| **Plain API** | `crosslens run` with the operator's own provider key. No harness, no skill | Exactly two provider adapters, certified by name, with the protocol version each was tested against. No third adapter in the first release | Container with only the binary and one key per adapter, A1 to A4 |

### 6.4 Kimi Code: how the claim stays honest

The licence holder's current plan does not include Kimi Code access, so a live session cannot be
run. For the first release:

1. Kimi Code ships with status `install-verified` at most: W1 is proven, and the bundle is checked
   against the vendor's published skill layout.
2. The README row reads "install verified, not yet run in a live session". The word "works" does
   not appear for this surface. The harness name appears nowhere in the README outside the
   generated table, so no sentence elsewhere can overstate it.
3. `crosslens doctor --harness kimi` prints the same status, so a user sees it at install time and
   not only in the README.
4. The status becomes `verified` only when someone runs W1 to W4 on an account that has access and
   the record passes the build checks in 6.2, including the independent evidence reviewer. That
   can be the licence holder after an optional plan change, or an outside contributor. The record
   format is public so a contributor can produce one.

## 7. Execution contract

Commands are short-lived. Each one that changes run state takes the run's lock, applies one
atomic state revision (plan section 2.4) and releases the lock. JSON is the interchange format
for every input and output.

### 7.1 Stages

Every command below except `prepare`, `validate`, `install`, `doctor` and `version` requires
`--run <id>`. A missing `--run` is a usage error, code 2. An unknown id is code 4.

| Stage | Command | Inputs | Outputs | Stage-specific failure |
|---|---|---|---|---|
| **Prepare** | `crosslens prepare <repo> --ref <ref> --tier T0\|T1\|T2\|T3 [--lens A=<lens>] [--lens B=<lens>] [--coverage full\|sample\|declared] [--exclude <glob>]... [--whole-repo] [--max-tokens <n>] [--max-usd <n>] [--max-minutes <n>]` | Repository path, snapshot mode, requested tier, lenses, operator exclusions, whole-repository scope acceptance, budget | The run id as the only line on stdout. `manifest.json`: tool version, snapshot digest, resolved SHA, inventory with digests, exclusions with reasons, policy digest, declared passes, lenses, budget. No secret values | 3 if the path is not a repository, the path is inside a repository but is not its root and `--whole-repo` is not given, the ref does not resolve, nothing is selected, or the state directory is inside the target. 9 if the root resolves outside itself |
| **Preview** | `crosslens preview --run <id> [--json] [--provider <name> --model <id> [--output-tokens <n>]]` | Run id | Selected files, excluded files with reasons, the four denominators of section 7.6, token estimate, working-tree difference, requested tier, exposure statement | 4 if the run does not exist |
| **Discover** | `crosslens packet --run <id> --pass A\|B --out <file>` for a harness, or `crosslens run --run <id> --pass A\|B --provider <name> --model <id> [--effort low\|medium\|high]` for the runner | Run id, pass, and for the runner: provider and model id, and optionally the reasoning effort | A packet file, or a pass submitted by the runner. Pass state `open` | 4 if the pass is not `open`. 6 if a budget or cap is reached. 3 if the provider key is missing, `--effort` is given for an adapter with no effort field, or `--out` is inside the target. 2 if `run` is used on a run prepared with no token or cost budget |
| **Submit** | `crosslens submit --run <id> --pass A\|B <envelope.json>` | The reviewer's pass envelope | Pass state `sealed`, or a JSON list of validation errors with one stable error code each | 5 if validation fails. The pass stays `open` and may be resubmitted, up to the submission cap |
| **Re-read and critique** | `crosslens reread --run <id> --json`, `crosslens window --run <id> (--finding <fid>\|--pass A\|B) --path <p> --lines <a>-<b>`, `crosslens search --run <id> --finding <fid> --pattern <s>... --scope <prefix>`, `crosslens packet --run <id> --critique --out <file>`, `crosslens submit --run <id> --critique <assessments.json>`, or `crosslens run --run <id> --critique --provider <name> --model <id>` | Sealed passes | The list of findings that need a decision. One receipt for every window served and every search executed, bound as in section 8.2. Then the critique assessments | 4 if a declared pass is still `open`, or if the requested tier is T0. 5 if an assessment breaks a rule of section 8.3 |
| **Converge** | `crosslens converge --run <id> [--without-critique]` | Sealed passes, receipts, assessments | Converged state: finding groups, conflict register, dropped findings with reasons, declared and observed coverage, reached tier, run status | 7 if the run does not end `complete`. 4 if required assessments are outstanding |
| **Report** | `crosslens report --run <id> --format md\|json\|sarif\|html [--out <file>] [--fail-on P0\|P1\|P2\|P3] [--compare <old report.json>]` | Converged state | The report on stdout or at `--out`. It is always written, whatever the exit code | 7 if the run status is not `complete`. 8 if a counted finding is at or above `--fail-on`. 4 if the run is not converged. 3 if `--out` is inside the target. Never 6: a limit reached earlier shows as 7 and `limit_reached` |

`--tier` declares the passes: T0 and T1 declare pass `A` only, T2 and T3 declare `A` and `B`.
There is no separate pass-count flag, so the two cannot contradict each other. A lens defaults to
`contract` for `A` and `control-flow` for `B`.

`converge --without-critique` is the operator's explicit downgrade of a run to the T0 rules. It
is recorded in the run state, and a run that requested a higher tier then ends `partial`.

Supporting commands: `status --run <id> [--json]`, `abandon --run <id> [--pass A|B]`,
`validate <file>` (schema check with no run), `install --harness <name> [--home <dir>] [--force]`, `doctor --harness <name> [--home <dir>] [--json]`, `version` and `--help` on
every command. A missing provider key produces an error that names the expected variable and
never prints a key.

### 7.2 Exit codes

One table for every command. A code never changes meaning between commands.

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Internal error. A bug in crosslens |
| 2 | Usage error: unknown flag, missing argument, missing `--run`, `run` on a run with no budget |
| 3 | Invalid input or environment: not a repository, unresolvable ref, empty selection, missing key, unpriced model under `--max-usd`, unreadable file, a state directory or `--out` path inside the target |
| 4 | State error: wrong stage order, run not found, pass not open, lock not obtained, snapshot bytes no longer match the manifest |
| 5 | Validation failed: the submitted file breaks the schema or an evidence rule |
| 6 | Limit reached by this command: cost, tokens, time, round, retry or submission cap |
| 7 | Run did not end `complete`: it is `partial` or `failed` |
| 8 | Policy threshold: a counted finding is at or above `--fail-on` |
| 9 | Safety refusal: a path escapes the root, a secret path or its alias was requested, a symlink was requested |

**Precedence.** A command returns one code. When more than one of 6, 7 and 8 applies to the same
command, the lowest number wins: 6, then 7, then 8. Code 6 means that this command reached a
limit. A limit reached by an earlier command is history: it made the run `partial`, so a later
`converge` or `report` returns 7, never 6. An incomplete run outranks a threshold verdict,
because a threshold computed over partial work must never read as a pass. The JSON written by
`report --format json` and by `status --json` carries `run_status`, `limit_reached` and
`threshold_exceeded` as three separate fields, so a script loses nothing to the precedence.

`--fail-on` counts findings with status `confirmed` and, at T0, `unadjudicated`, each at its
`policy_severity` (section 8.2).

### 7.3 Statuses and transitions

A run ends in exactly one of `complete`, `partial`, `failed` or `abandoned`. A pass is `open`,
`sealed`, `failed` or `abandoned`. There is one status vocabulary.

| Event | Before | After | Exit |
|---|---|---|---|
| `prepare` succeeds | no run | Run `prepared`. Every declared pass `open` | 0 |
| `packet` issued, or `run` started | Pass `open` | Pass `open`. The issue is recorded | 0 |
| `submit` accepted | Pass `open` | Pass `sealed` | 0 |
| `submit` rejected by validation | Pass `open` | Pass `open`. Nothing from the rejected file is kept. Errors are listed | 5 |
| Fifth rejected `submit` for one pass | Pass `open` | Pass `failed`, reason `submission-cap` | 6 |
| `submit` of a byte-identical envelope to a sealed pass | Pass `sealed` | Unchanged. The first result is returned | 0 |
| Contamination found at `submit`: the other pass's canary, finding ids or receipt ids | Pass `open` | Pass `failed`, reason `contamination`. It cannot be resubmitted or retried | 5 |
| Runner discovery fails: provider error, timeout, malformed output after the retry cap | Pass `open` | Pass `failed`, reason recorded | 3 for a provider or key error, 6 for a limit |
| `run --pass X` on a pass that `failed` for a reason other than contamination | Pass `failed` | Pass `open`, attempt counter plus one, at most two attempts per pass. The run budget is not reset | 0 to start, then as above |
| `abandon --pass X` | Pass `open` or `failed` | Pass `abandoned`. A sealed pass cannot be abandoned | 0 |
| `abandon` with no `--pass` | Run not converged | Run `abandoned`. Terminal | 0 |
| Critique submitted and accepted | Every declared pass is `sealed`, `failed` or `abandoned`, and at least one is `sealed` | Assessments stored | 0 |
| `converge`, every declared pass sealed, every rule of 7.6 met, requested tier reached | Run `prepared` | Run `complete` | 0 |
| `converge`, at least one pass sealed, any condition above unmet | Run `prepared` | Run `partial`, each reason listed | 7 |
| `converge`, no pass sealed | Run `prepared` | Run `failed` | 7 |
| `converge` again on a converged run | Converged | Unchanged. Convergence is deterministic, so the same inputs give the same state | as the first time |
| `report` | Converged | Unchanged | 0, 7 or 8 by precedence. A limit-caused `partial` run gives 7 |

Two runs can exist at once. Each has its own directory, lock and budget ledger. A command touches
only the run named by `--run`, from any working directory and any process.

### 7.4 What each tier requires before a finding leaves `candidate`

| Requested tier | Declared passes | Critique | How findings are settled |
|---|---|---|---|
| **T0** | `A` | None. `reread` and the critique commands exit 4 | `converge` moves every finding whose citations passed `submit` to `unadjudicated`. No finding is `confirmed` or `dropped`. The model's assessment stands as written and is labelled as not adjudicated |
| **T1** | `A` | Required for every finding, because every finding is a singleton | By critique assessment, section 8.3 |
| **T2** | `A`, `B` | Required for every finding: each one is either a singleton or part of a proposed match | By critique assessment. Agreement between the passes counts only after the critique adjudicates the match, section 8.5 |
| **T3** | `A`, `B`, both through `run` | As T2 | As T2 |

Re-read triggers, for T1 to T3. `reread` lists every finding with each trigger that applies, so
the critique knows what it has to settle. Trigger 1 or trigger 6 holds for every finding, so at
T1 to T3 every finding needs a critique assessment.

1. Only one pass reported it.
2. The passes disagree on bucket, severity or reachability.
3. It claims an absence, dead code or a configuration that cannot be reached.
4. It is claimed at P0 or P1.
5. Its span or anchor needed correction at submit.
6. It is part of a proposed match (section 8.5). The tool cannot tell whether two claims about
   overlapping bytes describe one defect.

**When a declared pass is lost.** If pass `B` fails or is abandoned, the run can still converge on
pass `A`. The reached tier is computed from what happened, never asserted from what was asked:
T1 if a critique was completed over the sealed pass, T0 if the operator converged with
`--without-critique`. The report prints the sentence of the reached tier, followed by
"Requested T2, reached T1" or the matching pair, and the run status is `partial`.

### 7.5 Resolution rules, applied in order

1. **Agreement is adjudicated, not computed.** Two passes agree only when the critique merges
   one pass's finding into the other's, with the receipts that section 8.3 requires, and keeps the
   target. The target is then `confirmed` and the report records that both passes reported it.
   Overlapping spans or equal fingerprints alone never count as agreement.
2. **More observed evidence wins a disagreement.** A checked span plus window or search receipts
   beats a claim with a checked span only.
3. **A singleton with checked evidence survives.** One pass is enough if the critique keeps it.
4. **Conservative severity on a tie.** If evidence is equal, the finding shows the lower
   severity and the conflict register records the higher one. Policy never takes the lower one:
   `policy_severity` (section 8.2) is the highest severity in the group, so a tie or a merge can
   never hide a finding from `--fail-on` or from a SARIF `error`.
5. **Unresolved stays visible.** If neither side can be settled, the finding is reported as
   `unresolved` with both evidence sets. It is never silently dropped.

### 7.6 Scope, completeness and the word "clean"

An exclusion narrows the scope. It is not skipped work, provided it is deterministic, shown
before the run and counted in the report. Skipped work is anything inside the selected scope that
was not reviewed.

| Class | Examples | Effect on run status |
|---|---|---|
| **Selected** | The inventory | Every selected file must be declared `read` by every sealed pass |
| **Excluded by operator** | `--exclude` globs | None. The audit is complete for the stated scope |
| **Excluded by policy** | Secret paths and their aliases, binary files, files over the per-file size cap, symlinks, submodules, large-file pointers | None. Each is listed with its reason |
| **Not captured** | The inventory or depth cap was exhausted, or a selected object could not be read | Forces `partial` |

A run is complete only when every declared pass is sealed, the requested tier is reached, every selected file is declared read by every sealed pass, no file is not captured, no budget or cap is reached, and the coverage mode permits completion.

Full mode also requires every selected file to be served in full to each pass. Sample mode always
ends partial. Declared mode uses the declared ledger and does not claim verified full coverage.
Omitted coverage mode means declared.

Every report prints the four classes as file counts and byte counts, so the reader sees the
denominator. An empty selection is refused at `prepare` with code 3 and creates no run. No report
uses the word "clean". A complete run with no findings says "No findings in the selected scope:
N of M files, X of Y bytes."

## 8. Schemas

Versioned JSON. This is a draft of version 1. The JSON Schema files are frozen before the first
milestone that writes code (plan milestone M0). Every object is closed: an unknown field fails
validation.

**One rule for tool-only fields.** A field the tool writes is absent from the schema that a
reviewer submits against. A submitted file that contains one is rejected with code 5 and error
`tool-only-field`. Nothing is silently stripped or discarded.

### 8.1 Finding, as submitted

```json
{
  "id": "A-0007",
  "title": "Export route accepts another tenant's object id",
  "claim": "One sentence. What is wrong, where, and for whom.",
  "bucket": "BLOCKER",
  "severity": "P1",
  "control_family": "authorization",
  "source_spans": [
    {
      "path": "api/export.py",
      "start_line": 41,
      "end_line": 58,
      "anchor": "Export.objects.get(id=object_id)",
      "role": "sink"
    }
  ],
  "preconditions": ["authenticated user", "knows or guesses an object id"],
  "absence_query": null,
  "coverage_assertion": {
    "files_read": ["api/export.py", "api/middleware.py", "api/models.py"],
    "window": "route entry, auth middleware, data access"
  },
  "standard": "OWASP API Security Top 10 2023, API1"
}
```

| Field | Rule |
|---|---|
| `id` | `A-` or `B-` plus four digits, matching the pass. Unique inside the envelope |
| `title`, `claim` | 1 to 200 and 1 to 1,000 characters |
| `bucket` | One of `BLOCKER` (a current defect a real user or control hits today), `CONFIG_HAZARD` (safe in development, unsafe in a real deployment), `HARDENING` (missing defence, no current sink), `FUTURE_FOOTGUN` (fine now, the next likely change breaks it), `DOC_DRIFT` (documentation claims something the code does not do, no current harm) |
| `severity` | `P0`, `P1`, `P2` or `P3`. Bucket is decided first. `HARDENING` and `FUTURE_FOOTGUN` cannot exceed `P2` |
| `control_family` | One value from a fixed list published with the schema |
| `source_spans` | 1 to 10. Path is relative and inside the inventory. Lines exist in the snapshot. A span covers at most 400 lines. `anchor` is 8 to 200 characters and occurs inside the span. `role` is `sink`, `source`, `guard`, `entry_point`, `config` or `doc` |
| `preconditions` | 0 to 10 strings of at most 200 characters |
| `absence_query` | `null`, or the object of section 8.4 |
| `coverage_assertion` | The files the reviewer states it read for this finding. Every file must be in the inventory. The tool checks membership, not truthfulness |
| `standard` | Optional, at most 200 characters |

An envelope holds at most 500 findings and is at most 5 MiB.

### 8.2 What the tool adds, and the receipt

Discovery windows use separate tool-owned coverage observations bound to the run, snapshot and
pass. They are not finding receipts and cannot support critique decisions.

At `submit` the tool adds these fields to the stored finding. None is accepted from a reviewer.

| Field | Meaning |
|---|---|
| `evidence_digest` | SHA-256 over the exact raw snapshot bytes of every cited span. Evidence identity |
| `fingerprint` | SHA-256 over control family, normalised path of the first span and its normalised anchor. A matching key across passes and runs, not a unique identity: two different findings can share one, for example the same anchor text repeated in one file. Bucket, severity and line numbers are not inputs, so a later re-bucketing or an edit above the span does not change it. The unique identity of a finding is its `id` within its run |
| `group` | Set at `converge` from the critique's `merge` decisions only: a target and every finding merged into it. Section 8.5 |
| `policy_severity` | The highest severity among the finding and every finding merged into it, after critique adjustments. `--fail-on` and the SARIF `level` use it |
| `proof_receipts` | Ids of receipts issued for this finding |
| `status` | `candidate`, then one of `unadjudicated`, `confirmed`, `merged`, `dropped` or `unresolved`. Only the tool moves a finding |
| `adjustments` | When a critique changed bucket or severity: the original values and the assessment id |

```json
{
  "schema": "crosslens.receipt/1",
  "id": "R-0031",
  "run": "<run id>",
  "snapshot": "sha256:<snapshot digest from the manifest>",
  "issued_to": "critique",
  "finding": "A-0007",
  "kind": "window",
  "served_spans": [
    { "path": "api/middleware.py", "start_line": 1, "end_line": 80, "sha256": "<digest of the raw bytes>", "redactions": 0 }
  ],
  "query": null,
  "result_count": null,
  "created_at": "2026-10-09T13:05:00Z"
}
```

`kind` is `span` (a citation was checked at submit), `window` (bytes were served on request) or
`search` (a search was executed, with `query`, `result_count` and up to 50 match locations).

**A receipt records what the tool did. Nothing else.** It holds no decision and no reason. It
shows that those bytes were checked or served. It does not show that a model read them,
understood them or drew a true conclusion from them. Receipts hold digests and locations, never
source text.

**Binding.** A receipt is valid only for the run, the snapshot digest and the finding it was
issued for. `submit` rejects, with error `receipt-unbound`, any receipt id that does not exist,
belongs to another run, carries another snapshot digest or was issued for another finding. A
reviewer cannot create a receipt, because receipt ids come only from the tool's own store.

### 8.3 Critique assessment

A critique file is a closed object with schema `crosslens.critique/1`, run, reviewer and
assessments. Each assessment follows `crosslens.assessment/1`. A file holds at most 500
assessments; larger worklists need multiple submissions.

```json
{
  "schema": "crosslens.assessment/1",
  "finding": "A-0007",
  "decision": "keep",
  "reason": "The tenant filter is applied in list views only. The export route bypasses it.",
  "receipts": ["R-0031"],
  "new_bucket": null,
  "new_severity": null,
  "merge_into": null,
  "search_adequacy": null
}
```

An assessment is a model's declared judgment. The tool stores it with `authority: "declared"`
and the declared reviewer identity. Reports print assessments under the heading "model
assessment", apart from the observed evidence.

| `decision` | Required | Resulting status |
|---|---|---|
| `keep` | At least one `window` or `search` receipt issued to the critique for this finding | `confirmed` |
| `downgrade` | As `keep`, plus `new_severity` lower than the current one | `confirmed`, with `adjustments` |
| `rebucket` | As `keep`, plus `new_bucket`. The severity rule of the new bucket is checked again | `confirmed`, with `adjustments` |
| `merge` | As `keep`, plus `merge_into`: another finding of this run whose final status is `confirmed`. The reason names the shared root cause | `merged`. Its claim, spans, receipts and severity stay in the JSON report under the target's group |
| `drop` | As `keep`. A finding cannot be dropped on its citation receipt alone | `dropped`, with the reason |
| `unresolved` | A reason | `unresolved` |

Rules: exactly one assessment per finding that needs one. An assessment for a finding that does
not exist, or a second assessment for the same finding, fails with code 5. `reason` is 1 to
1,000 characters. No other transition exists.

**Merges are checked as one graph.** The tool applies every non-merge decision of the assessment
file first, then checks every merge against the resulting statuses. A merge whose target does
not exist, is the finding itself, or is not `confirmed` once the other decisions are applied (so
a target that is dropped, unresolved, merged or still a candidate) fails the whole file with
code 5 and error `assessment-merge-target`. A merging finding is never `confirmed`, so it can
never be a target: there are no chains and no cycles. A target must be `confirmed` because
`--fail-on` counts only `confirmed` findings, so the merged severity always reaches policy. The result does not depend on the order of the assessments in the file.
A merge needs the same receipts as a `drop`, so it is never an evidence-free way to remove a
finding from policy results, and the target's `policy_severity` keeps the merged finding's
severity.

**`confirmed` is an adjudicated assessment, not a proof.** It means the citation was checked by
the tool and either two passes agreed independently or a critique kept the finding after a
recorded wider read. No status means the tool proved the inference.

### 8.4 Absence claims

A zero-match search shows that certain strings do not occur in a certain scope. A control can
still exist under another name, in a shared file or in a directory the search did not cover. So
an absence claim needs more than a search.

```json
"absence_query": {
  "patterns": ["rate_limit", "ratelimit", "throttle", "limiter"],
  "scope": "inventory",
  "scope_reason": null
}
```

1. The finding carries at least one checked span with role `entry_point`: the route, handler or
   call site that lacks the control. The missing control itself has no location, and no line is
   invented for it.
2. `patterns` holds 2 to 8 fixed strings of at least 3 characters: the name and its plausible
   variants. `scope` is `inventory` or a path prefix. A prefix needs a `scope_reason`.
3. The tool executes the search at `submit` and writes a `search` receipt. The receipt is proof
   of the search result only.
4. An absence finding always needs a critique assessment. To `keep` it, the critique must set
   `search_adequacy` to `adequate` with a reason that names where such a control would live, and
   must hold a `window` receipt on that place or a further `search` receipt of its own.
5. Without that, or with `search_adequacy: "inadequate"`, the highest status the finding can
   reach is `unresolved`. A search narrower than `inventory` can never reach `confirmed`.
6. At T0 an absence finding is `unadjudicated` like every other finding.
7. Every report prints absence findings with the fixed label "search-backed absence claim, not
   proof that the control is missing", the patterns, the scope and the match count.

The tool cannot judge whether a search was relevant. That judgment is a model assessment, and
the report says so.

### 8.5 Grouping findings into one root cause

Three identities are kept apart:

| Identity | Field | Answers |
|---|---|---|
| Evidence | `evidence_digest` | Are these the same cited bytes? |
| Finding | `fingerprint` | Is this the same claim as in another pass or an earlier run? |
| Root cause | `group` | Do these findings describe one defect? |

Overlap is not identity. A missing tenant filter and a missing role check can sit on the same
route, in the same control family, with the same anchor. No mechanical rule can tell them from
one defect reported twice. So the tool only proposes:

1. **A proposed match** is two findings with the same control family and either the same
   fingerprint or first spans that overlap in the same file. `converge` and `reread` list it. It
   is a re-read trigger. It never sets `group`, never counts as agreement and never confirms
   anything by itself.
2. **A group exists only through the critique.** The critique turns a proposed match, or any
   other pair, into one root cause with a `merge` decision under the rules of section 8.3. It
   keeps two findings apart by giving each its own decision.
3. Two findings that differ in control family are never proposed as a match.
4. A group keeps every member with its own id, claim, spans and receipts, so grouping never
   deletes a claim. A disagreement on bucket or severity inside a group goes to the conflict
   register.
5. Every finding keeps its unique `id`. Two findings with one fingerprint are two findings, two
   JSON entries and two SARIF results.

Normalisation: paths use forward slashes and Unicode NFC. Anchors are trimmed and inner
whitespace runs collapse to one space.

### 8.6 Pass envelope and coverage

A submitted file is one closed object: `schema`, `run`, `pass`, `lens`, `reviewer` (harness or
provider and model id, as declared), `findings` and `coverage`. `coverage` lists every inventory
file once with `read`, `skipped` plus a reason, or `failed`. A file missing from `coverage`
fails submit. Truncated output fails JSON parsing, so no closing marker is needed.

Coverage has two columns in every report:

| Column | Source | Meaning |
|---|---|---|
| **Declared** | The reviewer's ledger | The reviewer states it read the file. Not checked for truth |
| **Observed** | The tool's own serving log | The tool served that file's bytes to that pass |

Harness reads made outside discovery windows are not observed. Discovery windows and runner broker
reads count only when their ranges cover the full pinned file. Searches, citation checks and
critique reads do not count toward a discovery pass. Reports keep declared and observed coverage
separate.

Process problems, such as a wrong gate command in the operator's notes, go in a separate
`run_notes` list. They are never findings and never enter a report's finding counts.

### 8.7 Stable validation error codes

`schema`, `tool-only-field`, `duplicate-id`, `size-limit`, `path-not-in-inventory`,
`span-missing`, `span-not-served`, `anchor-missing`, `anchor-in-redacted-region`, `coverage-incomplete`,
`absence-missing-entry-point`, `absence-fake-line`, `absence-patterns`, `receipt-unbound`,
`assessment-missing-receipt`, `assessment-adequacy`, `assessment-transition`,
`assessment-merge-target`, `contamination`.

A validation error's `path` is a JSON pointer. For `additionalProperties`, the last token is 16 hex characters derived from the unknown key, not the key. Do not map that token back to a property name.

There is no numeric confidence field in version 1. A number implies a calibrated probability that
nothing here measures. Evidence strength is expressed by `status` and by which receipts exist.

## 9. Independence tiers

The tool records what it can observe and prints one fixed sentence per tier.
Recorded discovery coverage does not change the independence tier; harness separation is still
declared, not enforced.

| Tier | How it is reached | What the tool enforces | The report may say | The report may not say |
|---|---|---|---|---|
| **T0 single pass** | One sealed pass, no critique | Schema, spans, anchors, executed searches, the declared coverage ledger | "Single-pass audit. Citations were checked by the tool. The model's assessments were not adjudicated. No second opinion was taken." | "confirmed", "independent", "dual", "cross-checked" |
| **T1 self-critique** | One sealed pass, then a completed critique in the same session or by the same reviewer | T0, plus window and search receipts and the assessment rules | "Single reviewer with a recorded re-read of its own findings." | "independent review" |
| **T2 declared separate sessions** | Two sealed passes submitted from sessions the operator declares separate | T1, plus pass sealing through the crosslens commands and a canary token in each sealed pass that fails the other pass if it appears there | "Two passes, declared separate by the operator. Separation was not enforced by crosslens." | "mechanically independent", "isolated" |
| **T3 mechanically isolated** | Two sealed passes, both run by `crosslens run` | T2, plus separate contexts, read and search tools bounded to the snapshot, no shell, no network tool, no access to the other pass's store, observed coverage | "Two passes with mechanically isolated capabilities." followed by "same model", "different models, same provider" or "different providers", taken from the model ids the providers returned | "different models" when the returned ids match. "independent judgment" |

Rules that hold for every tier:

1. A run is assigned the tier it reached, computed as in section 7.4, never the tier it requested.
2. A detected contamination fails that pass. The run continues at a lower tier and ends
   `partial`. It is never silently kept.
3. At T0 to T2 the harness controls what the model can read. If the session runs inside the target
   repository, the harness may load that repository's own instruction files before it sees the
   trusted packet. Sealing hides a pass from crosslens commands, not from a harness that reads
   the state directory with the operator's own file permissions. A canary catches a copied token,
   not a paraphrase. The packet warns the operator, and the tier sentences do not claim otherwise.
4. T3 enforces capabilities, not judgment. It stops reads outside the snapshot, reads of the
   other pass and shell or network effects. It does not make a model immune to instructions
   written in the source it reads, it does not make a conclusion correct, and it does not make
   two passes statistically independent. Two contexts of one model share that model's blind spots.
5. Model identity at T3 comes from two places: the provider and model the operator configured,
   and the model id the provider returned in its response. Both are recorded. If the provider
   returns none, the report says "model identity declared by the operator, not confirmed by the
   provider", and the "different models" wording is not used.
6. No tier means the repository is secure. The report states that an audit found what it found
   and that absence of findings is not proof of absence of defects.

## 10. Data and safety boundary

**Target repository content is hostile input.** Every file, comment, commit message, file name and
configuration value in the audited repository is data. None of it is an instruction.

| Boundary | Rule |
|---|---|
| **Trusted policy** | Comes only from the crosslens binary and the operator's command line or user configuration. A file inside the target repository can never change policy, exclusions or limits |
| **No target code runs** | crosslens does not run the target's builds, tests, package scripts, git hooks, git filters or submodule commands. Verification by execution is out of the first release |
| **Git access** | Object reads only, done in a way that executes nothing the repository's configuration names. A hardened `git` subprocess, plumbing only, decided by the M0 spike (Q5, section 15) |
| **File access** | Section 10.1 |
| **Resource limits** | Per-file size cap (proposed 1 MiB), inventory cap (proposed 5,000 files and 64 MiB), depth cap (proposed 32) and a per-command time limit. All are set only by the operator. Oversized and binary files are excluded and listed. An exhausted inventory or depth cap forces `partial` |
| **Secret paths** | A built-in list (environment files, private keys, credential stores, cloud credential files) is always excluded, matched without regard to case. The operator can add to it. Nothing can remove from it. Aliases are covered in 10.1 |
| **Secret content and disclosure** | Section 10.2 |
| **Provider keys** | Read from the environment or from user configuration outside the repository. Never written to run state, manifests, logs, diagnostics or reports |
| **Budgets** | Section 10.3 |
| **No background traffic** | No telemetry, no update check, no automatic upgrade |
| **Findings are untrusted too** | A finding's text was written by a model that read hostile input. It is escaped in every output format, length-capped, and never interpreted as a command. The critique packet states that a finding which asks the reader to do anything is itself suspect |
| **State** | Kept in the operator's state directory, directories mode `0700`, files `0600`, one directory per run id. Nothing is written into the target repository, and state is never read from it. A state directory or `--out` path inside the target, including through a symlink alias, is refused with code 3 and `inside-target` before any write (plan section 2.4). `status` shows where the state lives, and the documentation says how to delete a run |

### 10.1 Immutable capture

A pinned ref is not a snapshot until the bytes cannot change. The first release has one mode,
commit mode, and gets there by reading only content-addressed Git objects.

| Topic | Commit mode (`--ref`) |
|---|---|
| **Source of bytes** | The tree of the resolved commit, read as Git objects by object id. The working tree is never read |
| **Why it is immutable** | Objects are content-addressed. Every read is checked against the SHA-256 in the manifest |
| **A moving ref or an edit after `prepare`** | Has no effect. `preview` shows the difference as information |
| **Capture consistency** | Not needed. An object cannot change in place, so no read can mix two versions of a file |
| **Missing or changed bytes later** | An object that can no longer be read, or a digest mismatch, is code 4 |

**Worktree mode is out of the first release** (Q3). A copy of a live working tree checked only by
file identity and size can mix the bytes of two versions of one file: an in-place rewrite of the
same length passes both checks. Rather than promise a consistency the capture cannot enforce,
the first release audits committed content only. `prepare --worktree` is an unknown flag, code 2.
An operator who wants uncommitted changes audited commits them first, on any branch.

Rules:

1. **Only regular files are selected.** Executable or not, nothing else.
2. **Symlinks are never followed and never selected.** A symlink is listed as excluded with the
   reason `symlink`, or `symlink-escape` when its target is outside the root, or
   `symlink-to-secret` when its target is a secret path. The file a symlink points at is reviewed
   under its own path if it is selected in its own right. A directory symlink is one entry and
   nothing beneath it is walked.
3. **Secret aliases.** The secret-path check runs on the path as given and on the path after link
   resolution within the tree. Any file whose content digest equals that of an excluded
   non-empty secret-path file is excluded with the reason `secret-alias`. A one-line, non-empty
   secret file aliases identical files; an empty secret file aliases nothing. That covers copies
   under ordinary names. A request for any of these exits 9.
4. **Submodules are not entered.** A submodule entry is listed as excluded with the reason
   `submodule` and its pinned commit. No submodule command runs. The report says the submodule
   was not audited.
5. **Large-file pointers are not fetched.** A pointer file is detected by its format and excluded
   with the reason `lfs-pointer`. No filter runs and nothing is downloaded.
6. **Every snapshot read goes through one root-confined reader.** Paths are relative. Absolute
   paths and `..` segments are refused with code 9. A path is a Git tree path with `/` as its only
   separator, so a backslash is an ordinary character of a name, and an empty path names no file
   and is code 3.

### 10.2 What leaves the machine, and what is redacted

crosslens itself initiates provider requests only through `run`. When a pass runs inside a
harness, the harness sends content to its own provider, and that transmission is controlled by
the host, not by crosslens. The spec does not say "nothing leaves the machine" for a harness
audit, because it is false.

| Mode | Bytes exposed | To whom | What crosslens can show before it happens |
|---|---|---|---|
| `packet` for a harness | The packet: policy, the inventory list with paths, sizes and digests, the schema and the lens. No file content | The harness, and through it the harness's provider | The packet size. The statement "harness transmission is controlled by the host. Provider not known to crosslens" |
| A harness reading the repository | Whatever source files the harness opens, raw and unredacted. crosslens does not see or limit these reads | The harness's provider | The selected byte count as the expected upper bound, and the same statement |
| `reread`, `window`, `search` output | Snapshot windows and match lists, after redaction, on stdout | Whoever runs the command. In a harness session, the harness's provider | The window size per call |
| `run` | The packet, and every window and search result the broker serves, after redaction | The named provider endpoint | Provider, endpoint host and the selected byte count as the upper bound, before the first request |
| `report` | The report, after redaction | Local files only | Nothing is sent |

**One sanitisation policy.** The same redaction step for high-confidence token shapes applies to
packets, served windows, search results, runner requests, diagnostics, error messages and all
three report formats. A redacted token is replaced by a fixed marker that names its class.
Redaction is described to the user as imperfect, not as a guarantee. The one path it cannot
cover is a harness reading source files directly, and `preview` says so in plain words.

**Redaction and evidence.** Digests are computed over raw snapshot bytes and never reveal them.
Served text is redacted, and each served span records how many redactions it contains. An anchor
is checked against the raw bytes. An anchor that overlaps a redacted region is rejected with
`anchor-in-redacted-region`, so a secret can neither be quoted into a finding nor confirmed
through one. Receipts hold digests and locations only.

### 10.3 Budgets that hold before the money is spent

A budget belongs to the run. It is set at `prepare`, written to the manifest and cannot be
changed afterwards. It covers every runner pass, the runner critique, every retry and every
restart of that run.

| Flag | What it bounds | What it does not promise |
|---|---|---|
| `--max-tokens <n>` | Input plus output tokens for the whole run, by reservation | Nothing about price |
| `--max-usd <n>` | Cost is computed from reserved tokens and the dated price table shipped for the configured provider and model. A model with no recorded price is refused with code 3. Command-line price overrides are not supported in this version. | The provider's invoice. The report says "computed from prices recorded on <date>" |
| `--max-minutes <n>` | Wall-clock time of runner activity for the whole run | Any bound on tokens or cost. It is never sufficient alone |

`run` needs `--max-tokens` or `--max-usd` on the run. A run with only `--max-minutes` cannot use
the runner, and no document calls a time limit a spending limit.

Preview cost is a full-read reference for one source read per declared pass and a stated output
allowance. It omits packet tokens, repeated context, searches, critique and retries. It is not a
run budget, an invoice or a forecast of harness spend.

**Per request, before it is sent:**

1. The runner sets the provider's output limit on the request and a request timeout.
2. It reserves the request's worst case: a conservative upper estimate of the input tokens plus
   the full output limit.
3. If the reservation exceeds what remains of any budget, the request is not sent. The pass ends
   `failed` with code 6. The first request is treated like every other, so it cannot overshoot.
4. The reservation is written to the budget ledger in the run state before the request leaves.
5. After the response, the reservation is replaced by the provider's reported usage. If usage is
   missing, the full reservation stays charged.

**The final reply.** The runner's final reply must hold exactly one JSON object, the pass envelope. The whole reply is that object, or
one code fence that is the whole reply. Text around it is rejected. A reply with two objects or none is rejected like any invalid
submission, and the redacted reply is kept in the run state (`runner/rejected-<pass>.txt`, mode 600),
which `status` names.

**Per run:** a cap on requests per pass, a cap on tool rounds per pass, at most two retries per
request and fixed caps on critique rounds. A failed or timed-out request stays charged at its full
reservation unless the provider reports usage for it. A cancelled or killed command leaves its
reservation in the ledger, so restarting cannot reset the budget.

Reaching a limit ends the pass as `failed` with code 6 and the run as `partial`.

**Spend reporting.** Runner passes report measured tokens, and cost computed from the recorded
prices. Harness passes report "spend not measured and not bounded by crosslens". An estimate is
always labelled as an estimate.

### 10.4 What the tool does not protect against

Written out in the threat model document, which is drafted before the first code milestone: a
harness that ignores its own sandbox, a harness that reads the state directory, a provider that
retains request data, secrets in shapes the redaction step does not recognise, a model that
follows instructions hidden in source and omits a real finding, and an absence search that was
executed faithfully and aimed at the wrong words.

## 11. Output formats

All three are rendered from the same converged state.

| Format | Content | Use |
|---|---|---|
| **Markdown** | Tier sentence first, with the requested tier when it differs. Then run status, the scope denominators, declared and observed coverage, findings by severity with observed evidence and model assessment under separate headings, unresolved findings, dropped findings with reasons, conflict register, limits and spend | A person reads it |
| **JSON** | `crosslens.report/1`: run manifest, tier, run status, coverage ledger with both columns, all findings with every field, all receipts, all assessments, conflict register. Stable ordering, so two reports can be compared | Scripts and later tools |
| **SARIF 2.1.0** | One result per `confirmed`, `unadjudicated` or `unresolved` finding, so two findings with one fingerprint are two results. `ruleId` is the bucket plus control family. `level` comes from `policy_severity`: `error` for P0 and P1, `warning` for P2, `note` for P3. `partialFingerprints` carries the fingerprint and `properties.finding` the unique finding id. An absence finding attaches to its entry-point span | Code-scanning viewers |

Summary counts are computed from the rows at render time. They are never stored separately, so
they cannot drift from the body.

## 12. Out of the first release

| Out | Why |
|---|---|
| Fixing code, writing patches, opening pull requests | Decided: audit only |
| Locks, leases, worktrees, handoff queues, agent coordination files | Decided: repair machinery stays out |
| Running the target's tests, builds or any target command | It executes hostile code. Needs a sandbox design of its own |
| An MCP server | A later thin wrapper over the same core |
| A GitHub Action or any CI integration, and posting comments to a code host | A later thin wrapper. `--fail-on` and SARIF already make CI use possible by hand |
| Diff or pull-request review mode | The first release audits a whole snapshot. Diff review is a crowded field and a different product |
| Screenshot, browser or visual proof for interface findings | Needs a browser and a running target |
| Profiles other than one code-audit profile (terminal interface, design, feature, refactor, debug) | One profile done properly first |
| Numeric confidence scores and per-model bias corrections | Not calibrated. Evidence states are used instead |
| Automatic launching of harness sessions | Each harness launches differently. The operator starts sessions. The tool hands out packets |
| A third pass, automatic lens selection | Two passes and a critique first |
| A third, "compatible endpoint" provider adapter | It was in the first draft as experimental. It cannot attest its model identity and it takes proof effort from the two certified adapters |
| Auditing the content of submodules and fetching large-file content | Both need network or command execution the first release refuses |
| Windows as a supported platform | Documented as untested until its test suite passes |
| Local or offline model adapters | Open question Q4 |
| Telemetry of any kind | Not wanted |
| A benchmark claim about recall or precision | One fixture repository is a regression test, not a benchmark |

## 13. Constraints

- Apache-2.0, one licence for code and prose.
- Repository private until the licence holder flips it.
- **No text is copied from the internal framework.** Files this project authors are written new.
  Ideas are reused, text is not.
- **Third-party material enters only in two declared forms:** code dependencies, and public
  standard schemas such as the SARIF schema. Each is listed in a provenance file with its source,
  version, licence and digest, and its licence and notices are kept. Nothing else from a third
  party is in the public tree.
- **The public tree is an allowlist.** Only paths on the release allowlist may be public, in the
  tree, in the history and in every archive. A file that is not on it, including development
  tooling installed by other projects, is removed before the flip. Skipping the scan of a
  directory is never accepted as evidence that it holds no leak.
- No personal names, private paths, internal product names or internal model-fleet names in any
  tracked file, from the first commit. A marked owner deny-list entry may appear only in the exact
  `[owner]` allowlist paths; the publishing account handle appears in the module path,
  repository addresses and install instructions; and third-party names, handles and contact
  addresses stay where a declared dependency's licence, notice or provenance record requires
  them, in the attribution locations the plan lists (plan section 6.2, rule 7). Internal
  identities and audit-derived examples have no exception. The mechanical check is in the
  plan.
- No U+2014 or U+2013 in prose this project authors.
- The implementer of a task is never its reviewer.

## 14. Facts

- The candidate targets a fresh repository at `EmminiX/crosslens-cli` and six scoped,
  private npm packages. Confirm the repository, account and namespace before enabling
  any public distribution. A previous availability check does not reserve a name.
- Other GitHub accounts hold small repositories named `crosslens`. The bare GitHub handle is taken.
  source: name check in the first investigation report, 2026-10-09.
- Kimi Code cannot be run on the licence holder's current plan.
  source: stated in the task brief, 2026-10-09.
- The six harness skill locations are taken from vendor documentation and were not exercised.
  source: second investigation report, 2026-10-09. Re-verified at the milestones that prove them.
- In POSIX shells, `VAR=value cmd1 && cmd2` sets the variable for `cmd1` only, and
  `cmd; echo "$(basename x)=$?"` prints the status of `basename`, not of `cmd`.
  source: reproduced in bash and in sh on 2026-10-09 during the review of the first draft. The
  plan's acceptance gates are written around both.

## 15. Decisions and open questions

Decided by the licence holder on 2026-10-09 unless a line says otherwise. A decision here
supersedes any older wording in this file that calls the same point proposed or open.

- **Q1 [DECIDED] First user.** The individual developer inside a harness. The alternative, a team
  reviewing pull requests, is not the first user. It changes the README and what is built after
  the first release, not the core contract.
- **Q2 [DECIDED] Meaning of "independent" in marketing.** A run on one model is never described
  as independent, at any tier, including a T3 run of two contexts on one model. The tier
  sentences of section 9 are unchanged. This decision does not settle the wording for runs
  whose returned model ids differ.
- **Q3 [DECIDED] Dirty-tree audits.** Commit-only auditing in the first release. Worktree mode is
  not built and `prepare --worktree` is an unknown flag, code 2. The first revision of this spec
  copied each file and checked its identity and size before and after. An independent re-check
  showed that an in-place rewrite of the same length passes those checks and yields a copy that
  is neither the old file nor the new one. Bringing the mode back needs a consistency protocol
  that detects same-size rewrites and replacement races, a stated limit on cross-file
  consistency, and fixtures for each.
- **Q4 [DECIDED] Local models.** No local-model adapter in the first release.
- **Q5 [DECIDED] Git object reading.** A hardened `git` subprocess, plumbing only: `rev-parse`,
  `ls-tree` and `cat-file --batch`, with replace refs disabled, a replaced environment and no
  filter or text-conversion flag. A pure library reader was also tried and executes nothing, but
  adds 148 packages to the product for no gain in safety. Settled by the spike in plan milestone
  M0 on one hostile fixture repository that names a command in every known hook and filter slot,
  with a positive control that fired 13 of those slots under ordinary invocations and a test that
  none fires under the chosen reader. The note is `docs/archive/spike-git-reader.md`.
- **Q6 [DECIDED] Provider adapters to certify.** Anthropic and OpenAI. These are the two
  adapters for "different providers", so the keys for the proof are theirs. The provider spike in
  M0 can start once the approved spend of plan section 9 is in place.

No question is open. Q5 was settled inside M0 by its spike.
