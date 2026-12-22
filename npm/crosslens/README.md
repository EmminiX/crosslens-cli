# crosslens

crosslens is a local command-line tool that audits one committed snapshot of a Git repository,
checks that every finding cites lines that exist in it, and writes a Markdown, JSON, SARIF or HTML
report. It finds and documents problems; it does not fix them, and it can miss some.

## Install

```sh
npm install -g @mayart-labs/crosslens && crosslens version
```

You need Node.js 18 or later and Git, on macOS or Linux (x64 or arm64). A Windows x64 binary is
built, not yet tested.

Keep optional dependencies enabled. This package holds only a small launcher; the binary comes
from one optional platform package that npm installs with it. No install script runs.

`npx`, a project install without `-g`, pnpm, yarn and bun do not work. They put the platform
package outside this package's own `node_modules`, and the launcher looks nowhere else, so that a
repository you audit can never supply the binary. The launcher then names the missing package and
exits with 70.

## First commands

Run them in a directory outside the repository you want to review.

```sh
REPO=/absolute/path/to/your/repository
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T0)"
crosslens preview --run "$RUN"
crosslens packet --run "$RUN" --pass A --out "$PWD/packet-a.md"
```

`prepare` pins the commit, `preview` lists what will be read, and `packet` writes the file that
tells you, or a coding assistant, how to do the review. The
[quick start](https://github.com/EmminiX/crosslens-cli#quick-start) goes on from there to the
finished report.

## Exit codes

The launcher exits with the binary's own code, listed by `crosslens --help`, or with 128 plus the
signal number when a signal ended the binary. **70** means the launcher refused and your command
did not run: the platform package is missing or built for another system, a link leads out of the
package, or the binary does not match the digest from the signed release or fails its version check.

## Links

- Source, documentation and signed release archives: https://github.com/EmminiX/crosslens-cli
- Website: https://crosslense.eu
