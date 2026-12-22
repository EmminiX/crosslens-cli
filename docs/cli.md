# crosslens CLI reference

Generated from the command and exit-code definitions in `cmd/crosslens`. Regenerate with:

    go test ./cmd/crosslens -run TestCLIReferenceMatchesHelp -update

## prepare

```text
crosslens prepare <repo> --ref <ref> --tier T0|T1|T2|T3 [--lens A=<lens>] [--lens B=<lens>] [--coverage full|sample|declared] [--exclude <glob>]... [--whole-repo] [--max-tokens <n>] [--max-usd <n>] [--max-minutes <n>]

Snapshot a repository at a ref and declare the passes. Prints the run id.
```

## preview

```text
crosslens preview --run <id> [--json] [--provider <name> --model <id> [--output-tokens <n>]]

Show what a run will read, what it excludes and the scope denominators.
```

## packet

```text
crosslens packet --run <id> --pass A|B --out <file>

Write the packet a harness reviews. Also --critique for the critique packet.
```

## run

```text
crosslens run --run <id> --pass A|B --provider <name> --model <id> [--effort low|medium|high]

Run a pass with the operator's own provider key. Also --critique.
```

## submit

```text
crosslens submit --run <id> --pass A|B <envelope.json>

Submit a pass envelope. With --critique, the file is the critique assessments.
```

## reread

```text
crosslens reread --run <id> --json

List the findings that need a decision.
```

## window

```text
crosslens window --run <id> (--finding <fid>|--pass A|B) --path <p> --lines <a>-<b>

Serve a finding receipt or discovery coverage window.
```

## search

```text
crosslens search --run <id> --finding <fid> --pattern <s>... --scope <prefix>

Run a fixed-string search and issue a receipt for it.
```

## converge

```text
crosslens converge --run <id> [--without-critique]

Settle the findings and end the run complete, partial or failed.
```

## report

```text
crosslens report --run <id> --format md|json|sarif|html [--out <file>] [--fail-on P0|P1|P2|P3] [--compare <old report.json>]

Render the converged run. --compare marks findings new, fixed or still open in HTML.
```

## status

```text
crosslens status --run <id> [--json]

Show the state of a run. --fail-on fills threshold_exceeded.
```

## abandon

```text
crosslens abandon --run <id> [--pass A|B]

Abandon one pass, or the whole run when no pass is named.
```

## validate

```text
crosslens validate <file>

Check a pass file against the schema, with no run. Prints JSON, exits 5 on a problem.
```

## install

```text
crosslens install --harness <name> [--home <dir>] [--force]

Place the skill bundle for a harness.
```

## doctor

```text
crosslens doctor --harness <name> [--home <dir>] [--json]

Report what is installed and which harness was detected.
```

## version

```text
crosslens version

Print the version.
```

## Exit codes

The same for every command:

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Internal error. A bug in crosslens |
| 2 | Usage error: unknown flag, missing argument, missing --run, run on a run with no budget |
| 3 | Invalid input or environment: not a repository, unresolvable ref, empty selection, missing key, unpriced model under --max-usd, unreadable file, a state directory or --out path inside the target |
| 4 | State error: wrong stage order, run not found, pass not open, lock not obtained, snapshot bytes no longer match the manifest |
| 5 | Validation failed: the submitted file breaks the schema or an evidence rule |
| 6 | Limit reached by this command: cost, tokens, time, round, retry or submission cap |
| 7 | Run did not end complete: it is partial or failed |
| 8 | Policy threshold: a counted finding is at or above --fail-on |
| 9 | Safety refusal: a path escapes the root, a secret path or its alias was requested, a symlink was requested |
