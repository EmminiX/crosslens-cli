# crosslens launcher

This package holds only a small launcher script. The crosslens binary comes from one optional
platform package in the same scope, which npm installs inside this package's own
`node_modules`.

## Install

These candidate packages are private. Public installation requires a verified
publisher and a signed release. After release, obtain the approved package
name and version independently and use npm's global install with optional
dependencies enabled. Node.js 18 or later is required.

A local install, `npx`, pnpm, yarn and bun place the platform package where the launcher does not
look. That is by design: the launcher resolves the binary only inside its own package tree
(plan.md 2.3), never from the current directory or a parent `node_modules`. With those tools the
launcher reports the missing package and exits.

Do not run crosslens with `npx` inside a repository you do not trust.

## Exit codes

The launcher exits with the binary's own exit code, or with 128 plus the signal number when a
signal ended the binary. When the launcher itself refuses to run (the platform package is missing
or built for another system, a link leads out of the package, or the binary does not match the
trusted launcher's digest), it exits with **70** before probing the binary. A failed version probe
also returns **70** without starting the requested command.
