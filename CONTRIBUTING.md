# Contributing to crosslens

Thank you for helping improve crosslens. It is a community project that welcomes focused issues,
documentation, tests and code.

## Before you start

- Read `README.md`, `spec.md`, `docs/threat-model.md` and `GOVERNANCE.md`.
- Search existing issues and pull requests.
- Open an issue before a large feature, security-boundary change, new network path, new dependency
  or change to the public format.
- Do not open a public issue for a vulnerability. Follow `SECURITY.md`.
- Do not include private source, credentials, internal names, customer data or model-provider keys
  in an issue, test or commit.

## Development setup

Go is pinned in `go.mod`. Install the repository hooks:

    sh tools/hooks/install.sh

Run the public checks before opening a pull request:

    go vet ./...
    go test ./...
    go run ./cmd/crosslens --help
    go run ./tools/leakcheck --public-only --tree

Maintainers run the private release gate that uses the private deny list. Contributors are not
expected to have that file.

## Pull requests

Keep one purpose per pull request. Explain the problem, the approach, the security or privacy
effect, and the tests you ran. Add or update tests for changed behaviour. Update public
documentation when flags, output, data flow, limits or supported versions change.

A pull request may be declined when it conflicts with the threat model, expands the trusted
boundary without an adequate control, lacks evidence, duplicates work or does not fit the current
scope.

## Certificate of origin

crosslens uses Developer Certificate of Origin 1.1. By adding a `Signed-off-by` line, you certify
that you have the right to submit the contribution under the project's licence.

Read the DCO: https://developercertificate.org/

Sign each commit with:

    git commit -s

The sign-off must use a name and email address that identify the contributor. If you submit work
made for an employer or another rights holder, make sure you are authorised to do so.

## Licence of contributions

Unless you state otherwise in a separate written agreement accepted by the maintainer, an
intentional contribution submitted for inclusion is provided under Apache License 2.0, consistent
with section 5 of that licence.

Do not copy third-party material into the project unless its source, version, licence and required
notices are identified and compatible with the project.

## Review and decisions

Maintainers review changes against the specification, threat model, tests, maintenance cost and
project direction. Discussion is public except for security and conduct matters. A contribution is
not accepted until a maintainer merges it.

Be respectful and follow `CODE_OF_CONDUCT.md`.