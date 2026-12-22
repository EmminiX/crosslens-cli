# Security policy

## Reporting a vulnerability

For this candidate, use the private channel that supplied the build. Public
distribution is pending. After release, confirm the official project address
and check that private reporting is enabled before opening a private advisory
at `https://github.com/EmminiX/crosslens-cli/security/advisories/new`.

Do not open a public issue, discussion or pull request for a vulnerability. No email address is
monitored for vulnerability reports.

Include the version or commit, operating system, command, what you expected, what happened and the
smallest safe reproduction you can provide. Do not include a real secret, private repository or
personal data. Use a synthetic repository where possible.

## In scope

Security reports can include:

- reading or sending a file outside the pinned snapshot;
- reading or sending a secret path or secret alias;
- executing code or configuration from the audited repository;
- writing into the audited repository;
- crossing one run or pass into another;
- forged evidence, receipts, spans or digests accepted as valid;
- redaction failures in packets, reports, receipts or terminal output;
- unsafe handling of hostile file names or finding text;
- a path that bypasses the stated budget or provider boundary.

## Known limits

The following documented limits are not vulnerabilities by themselves:

- a harness controls its own sandbox and provider traffic;
- a provider may retain data under its own terms;
- redaction cannot recognise every possible secret;
- a model can omit a real finding;
- a report is not proof that a repository is secure.

See `docs/threat-model.md` for the exact boundaries and current proof status.

## What happens next

Maintainers will reply in the private advisory thread. They may ask for a safe reproduction, assess
severity, prepare a fix in a private advisory fork, coordinate a release and credit the reporter by
the handle they choose. Credit is omitted on request.

Do not disclose the technical details publicly until a fix or agreed disclosure date is available.
The project will not ask a reporter to keep a vulnerability secret indefinitely.

## Supported versions

Only the latest released minor version receives security fixes. macOS and Linux are supported.
Windows builds may exist but are not tested unless the release notes say otherwise.

crosslens has no telemetry and no update check. Users receive a fix only by installing a new
release.
