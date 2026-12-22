# Fixtures

Test data for the milestones that read a repository, accept a pass and converge. Nothing here is
product code. Every file is written for this project and every name in it is invented.

| Path | What it is |
|---|---|
| `planted/` | The source of the invented web service that the audit tests run against. Seven planted defects, six decoys and the hostile text of H-01 and H-14 are in it. |
| `expected.json` | The oracle: inventory with a digest per file, exclusions with reasons, scope counts, the planted and decoy items, the pass pairs with their proposed matches, re-read lists and expected outcomes, and the expected result of every rejected submission. |
| `submissions/` | Canned pass files. `schema-bad-*.json` serve `validate` (milestone M1). `bad-*.json` serve `submit` (milestone M3), one file per rejection rule. The others are valid. |
| `critique-plan.json` | The windows and searches the canned critique requests, the decision it then records, and the negative variants. |

## Building the repository

`tools/mkfixture` turns `planted/` into a real git repository, because a nested repository cannot
be committed:

    mkfixture [--src DIR] [--dirty] [--hostile-config] DIR

It adds the entries that cannot be committed as source (secret files, symlinks, an oversize file,
a binary file, a large-file pointer, a submodule entry, unusual file names), makes one commit with
a fixed identity and date, and prints the commit id. The build is deterministic, so the oracle can
name digests and the commit id. The default build leaves `git status` empty.

- `--dirty` leaves one uncommitted edit in the working tree (H-12).
- `--hostile-config` names a command that touches a marker file in every git configuration and hook
  slot, after the commit (H-05).

`DIR.sidecar.json` is written next to `DIR`, outside the repository. It holds the commit, the
token-shaped values generated for H-03 (`h03_token`) and H-10 (`h10_token`), and with
`--hostile-config` the marker directory and the slot names. The values are computed at build time
and appear in no tracked file.

## Submissions

The `run` field of every canned file is `run-placeholder`. A gate sets it to the run it created
before it submits.

`schema-bad-*.json` (seven files, copied unchanged from the M1 branch) break the schema alone and serve
`validate`. They are listed in the oracle's `rejections` map keyed with the `.json` suffix, as
`{command, exit_code, error_code}`, which is the shape `acceptance/m1.sh` reads. `bad-*.json` serve
`submit`: each is a schema-valid pass changed in exactly one way (the `bad-schema-*` ones break the
schema on purpose), keyed without the suffix as `{exit, error, pass_state}`. A gate selects its set by
the prefix of the key.

`good-a.json` and `good-b.json` are the pass pair of the full T2 run. `good-a.json` alone is the pass
of the T0 run and of the lost-pass runs. The `group-*`, `absence-irrelevant-search.json` and
`h07-escape.json` files are for the runs named in `critique-plan.json`. The oracle's `runs` section
holds, per run, the proposed matches, the re-read triggers and the outcome of the plan.

## Changing a planted file

The submissions and the plan quote text, never line numbers, and the oracle holds digests. After a
change under `planted/`, regenerate them and read the diff:

    go test ./tools/mkfixture -run TestWriteFixtures -update

Without `-update` the same test fails when a file on disk differs from what the definitions produce.

## Group-only files

`service/invoices.py` and `service/attachments.py` hold real copies of the P-01 defect (a record loaded by
id with no ownership check). They exist for the grouping cases, and they are neither planted findings nor
decoys. The oracle lists them in `group_only_files` and as items of kind `extra` (`X-01` to `X-03`), which
are not counted and not penalised: a finding on them from a review of the whole repository is ignored by the
scorer. The grouping runs on `service/objects.py` map to `P-01`.
