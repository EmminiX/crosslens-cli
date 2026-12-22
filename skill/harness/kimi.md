# Kimi Code

- **Sandbox.** Use a fresh session outside the target. Mount only the audited snapshot read-only
  and give write access only to a dedicated audit output directory. Disable shell execution of
  repository code, hooks, extensions and repository instructions. Permit only the file reads
  and trusted crosslens actions the operator approved. Restrict network access to the approved
  provider. If the harness cannot enforce these boundaries, have the operator submit the pass
  from an isolated workflow instead.
- **Skill form.** A directory-form skill that the harness loads through its skills directory
  option when needed. Place it with `crosslens install --harness kimi`. A version outside the
  binary's versioned mapping is refused.
- **Status.** The target is `install-verified, not yet run in a live session`, the most this
  surface claims. Until a compatibility record for Kimi Code passes the build checks, the derived
  status is `unverified`, and `crosslens doctor --harness kimi` prints the same. No live session
  has been run. Do not describe this surface as proven in a report or in a message to the operator.
- **Two products answer to `kimi`.** Kimi Code keeps its data in `.kimi-code` under the home
  directory, and `kimi --version` prints a bare version such as `2.1.1`. kimi-cli, a different
  product, keeps its data in `.kimi` and prints `kimi, version 1.49.0`. crosslens installs into
  Kimi Code only and refuses the kimi-cli form (`wrong-product`).
- **Install root.** `.kimi-code/skills/crosslens` under the home directory, or
  `$KIMI_CODE_HOME/skills/crosslens` when `KIMI_CODE_HOME` relocates the data root (the whole
  root moves; there is no skills-only variable). Checked on Kimi Code 2.1.1, 2026-10-14:
  `ls $HOME/.kimi-code/skills` listed `crosslens`, and `kimi doctor` with `KIMI_CODE_HOME` set read
  `config.toml` from that directory. Versions 2.0.0 up to 3.0.0 are accepted. `KIMI_SHARE_DIR`
  is not the variable: 2.1.1 reads it only in the legacy `kimi migrate` path, which logs that
  kimi-cli skills are not relocated by it.
- **Provider and credentials.** Not needed for the install check. A live proof, if one is ever
  added, needs a Kimi account login or a Moonshot API key set in Kimi Code itself. crosslens does
  not read, pass on or store it.
- **Becoming verified.** The status changes only when someone with access runs the four live
  checks and the compatibility record passes the build checks, including an independent
  evidence reviewer. The record format is public so a contributor can produce one.
- **Producing the install evidence.** On the machine with the real Kimi Code, from a built
  crosslens, run:

  ```
  crosslens install --harness kimi
  crosslens doctor --harness kimi --json > doctor.json
  shasum -a 256 doctor.json
  ```

  `install` has no `--json` flag (it always prints one JSON object); the evidence command is
  `doctor --harness kimi --json`. Store `doctor.json` unchanged as `compat/evidence/kimi-<platform>/doctor.json`, with kind
  `doctor` and that sha256 in `compat/records/kimi-<platform>.json`, W1 passed and the evidence
  reviewer named. The record is committed only with that real file.
