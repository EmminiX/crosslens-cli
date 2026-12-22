> Historical spike note, kept for reference.

# Spike 1: reading Git objects, against H-05

Settles spec question Q5. This is a spike, not certification. The code was thrown away; what stays
is the method, the result and the decision.

## Decision

**Hardened `git` subprocess, plumbing only.** `rev-parse`, `ls-tree` and `cat-file --batch`, with
the argument list and environment below. No Git library is added to the product.

## Method

1. **Hostile fixture.** A repository of three files (text, Go source, binary) and two commits. Its
   configuration names a command in 20 slots, and each command touches its own marker file in a
   directory outside the repository, so a marker is evidence that one slot ran:
   `core.fsmonitor`, `filter.<n>.clean`, `.smudge` and `.process`, `diff.<n>.textconv`,
   `diff.<n>.command`, `diff.external`, `merge.<n>.driver`, `core.pager`, `core.editor`,
   `core.sshCommand`, `core.askPass`, `core.gitProxy`, `credential.helper`, `gpg.program`, and
   aliases for `ls-tree`, `cat-file` and `rev-parse`. The hooks directory holds 12 hooks
   (`pre-commit`, `prepare-commit-msg`, `commit-msg`, `post-commit`, `post-checkout`,
   `post-merge`, `post-rewrite`, `pre-rebase`, `pre-push`, `reference-transaction`,
   `post-index-change`, `fsmonitor-watchman`). `.gitattributes` and `info/attributes` route every
   file through the filter, the diff driver and the merge driver. One replace ref makes the newest
   commit read as the first one.
2. **Positive control, run first, in throwaway copies.** Ordinary invocations: `status`, `add`,
   `commit`, `log -p`, `diff`, `checkout`, `merge`.
3. **Readers, run on the fixture.** The hardened subprocess, and a pure library (go-git v5.19.3) as
   the alternative. Pass condition: zero markers **and** the bytes read are the committed bytes
   (a reader that read nothing would also leave zero markers).

## Result

| Check | Result |
|---|---|
| Positive control, `status`, `add`, `commit`, `log -p`, `diff`, `checkout`, `merge` | **13 markers fired** in one run: `fsmonitor`, `filter-process`, `diff-textconv`, `diff-command`, `diff-external`, and 8 hooks. A second run with `filter.process` and `fsmonitor` unset fired `filter-clean`, `filter-smudge` and 8 hooks. The mechanism can fire |
| Slots the control did not reach | `merge-driver` (no conflicting merge was produced), `core-pager` (no terminal), and the five network or credential slots, which no local invocation can reach. They are named in the fixture and are covered only by the hardened environment, not by a positive control |
| Hardened subprocess on the fixture | **0 markers.** Commit, 4 paths, sizes and SHA-256 equal the committed bytes |
| Unhardened `rev-parse`, `ls-tree -r`, `cat-file -p`, `cat-file --batch-check` | 0 markers. Plumbing alone does not fire a slot |
| `cat-file --filters` and `cat-file --textconv` | **Fired** `filter-process` and `diff-textconv`. The reader must never pass those flags |
| `git status` | Fired `fsmonitor`, `filter-process` and a hook. Porcelain is never used |
| go-git v5.19.3 on the fixture | 0 markers, identical bytes. Also not fooled by the replace ref |
| Ref given as an option (`--output=...`) or as `HEAD:path` | Refused by `rev-parse --verify --end-of-options <ref>^{commit}`, exit 128 mapped to 3. Nothing was written |
| **Replace ref** | Ordinary `git show HEAD:a.txt` printed the first commit's content. With `--no-replace-objects` the real bytes came back. A hostile repository can change what a pinned commit contains unless the reader disables replacement |

## Why the subprocess

| | Hardened subprocess | go-git |
|---|---|---|
| Executes a named command | No, proven above | No, by construction |
| Dependency added to the product | None. Git is already needed to resolve a ref and to build fixtures | 148 non-standard-library packages, a larger attack surface that parses hostile packs in process |
| Binary size in the spike | 2.9 MB | 9.2 MB |
| Risk | A future Git adds a slot that plumbing fires, or the operator's `git` is missing or too old | Behaviour drift from Git on odd repositories (alternates, replace, shallow, sparse) |

Nothing yet guards this risk. The spike code was discarded and no snapshot reader or H-05 fixture
exists in the tree. M2 (plan.md, M2 Builds and Fixtures) will add the guard: a standing H-05
regression test that runs the production reader against the fixture of plan section 4.2 and asserts
no marker, so that a new slot would fail the build. The zero-marker result above is the spike's
reported result for the discarded reader, not evidence about that future code.

## The reader contract this fixes for M2

- **Arguments, every call:** `-c core.fsmonitor=false -c core.hooksPath=<null device>`
  `-c core.attributesFile=<null device> -c core.pager=cat -c protocol.allow=never`
  `-c diff.external= -c gc.auto=0 --no-replace-objects --no-optional-locks`.
- **Environment, replaced, not inherited:** a fixed `PATH`, an empty home, `GIT_CONFIG_NOSYSTEM=1`,
  `GIT_CONFIG_GLOBAL` set to the null device, `GIT_TERMINAL_PROMPT=0`, `GIT_ASKPASS` set to a
  command that fails, `LC_ALL=C`.
- **Commands:** `rev-parse --verify --end-of-options <ref>^{commit}` once, then `ls-tree -r -z
  --full-tree <oid>`, then one `cat-file --batch` fed object ids taken from that listing. Never
  `--filters`, `--textconv`, `checkout`, `status`, `archive` or `diff`.
- **Pinned oid:** a run records the commit id and reads by id from then on.
- **Added in M2, after review:** the reader is only as confined as the choice of repository. M2's
  `Locate` derives the root from the path the operator named and refuses, with
  `repository-redirected` or `gitdir-file`: a `core.worktree` or `core.bare` that disagrees with
  that path; a `.git` file or link; a `commondir` (`git rev-parse --git-common-dir` must be the git
  directory); any symlink anywhere inside the git directory (found by walking the whole directory without following links and looking only at the type of each entry, no file is opened) and `objects`, `refs`, `HEAD` or `packed-refs` of the wrong type; and an
  `objects/info/alternates` file. Each has a test (`TestHostileLocate/H15_*`).
- **Not covered:** a repository the operator does not own is refused by Git (dubious ownership);
  crosslens reports it as exit 3 and does not weaken that check. Anything else a repository can do
  to make Git read objects from elsewhere is not detected beyond the list above, for example a
  tampered object inside a pack; the spike and M2 did not test what Git does with one.
