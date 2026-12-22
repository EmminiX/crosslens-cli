# Privacy

Last updated: 13 October 2026

crosslens is a local source-repository audit tool. This notice explains what it reads, stores and
can send.

## Local processing

crosslens reads committed content from the repository and commit that the operator selects. It
creates a pinned snapshot, packets, receipts, findings, run metadata and reports.

It writes run state under `$CROSSLENS_STATE_DIR` or the platform per-user state directory. On
macOS the default is `$HOME/Library/Application Support/crosslens`. On Linux the default is
`$HOME/.local/state/crosslens`, unless `XDG_STATE_HOME` is set. Reports are written only to paths
chosen by the operator.

crosslens does not write into the audited repository. It does not run code from that repository.

## No background telemetry

crosslens has no telemetry, advertising, background analytics or automatic update check. The
release gate must verify this claim against the dependency list before publication.

## Model providers and harnesses

A harness-based review runs under that harness's permissions and provider terms. The harness can
read or send material outside crosslens controls. Review its settings and provider retention terms
before using private source.

The built-in API runner sends review material only when the operator starts `crosslens run`. It
shows the provider host and maximum bytes before the first request. It uses the operator's provider
key from the environment. The key is not written to run state, diagnostics or reports.

Supported runner hosts are `api.anthropic.com` and `api.openai.com`. Material sent to a provider is
processed under that provider's terms, privacy notice, account settings and retention policy.

## Secret controls and limits

crosslens excludes built-in secret paths, operator-added secret globs, symlinks and identical
secret aliases. It also redacts recognised token shapes. These controls reduce risk but cannot
identify every secret. A harness that reads files directly can bypass crosslens redaction.

Use `crosslens preview` before a review. Do not audit source that you are not allowed to send to
the selected harness or provider.

## Deleting local run data

Run data remains on the operator's machine until the operator removes it. Each run is one
self-contained directory in the state directory and shares no files with another run, so
deleting one run is removing one directory and cannot change another run.

The state directory is `$CROSSLENS_STATE_DIR` when set, otherwise `$XDG_STATE_HOME/crosslens`,
otherwise `Library/Application Support/crosslens` in the user's home directory on macOS and
`.local/state/crosslens` in the user's home directory on other systems. A run lives at
`runs/<run-id>` inside it, for example `runs/run-6f6cf7faa8bd`.
`prepare` printed the run id and `crosslens status --run <id>` shows it again.

```sh
rm -rf "$CROSSLENS_STATE_DIR/runs/<run-id>"
```

When the state directory is not the environment variable, substitute the resolved path above.
Quote it on macOS, where the default contains a space. Stop crosslens commands for the run
first: deleting the directory of a run that a command is using right now fails or leaves that
command unable to find the run. `abandon` ends a run but keeps its data; the command above
removes the data. Tested with two runs in one state directory: after one was deleted, the
other still submitted, converged and reported.

## Public repository and community data

If you open an issue, pull request or discussion on GitHub, GitHub processes your account and
activity under its privacy statement. Your public contribution and its authorship can remain in
repository history. Security reports use GitHub private vulnerability reporting. Conduct reports
use the private route in `CODE_OF_CONDUCT.md`.

The project uses contribution data to review, discuss, attribute, license, secure and maintain the
project. A public contribution may be retained as part of the project record even if an account
name later changes.

GitHub privacy statement:
https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement

## Future project website

A future crosslens website must publish its own controller identity, hosting, logs, analytics,
forms, storage, retention, rights and contact details. This file must not claim that a future site
collects nothing until its deployed code and hosting settings have been checked.

## Contact

The approved privacy contact will be published with the project’s controller notice before public launch.
