# Kimi Code

```sh
crosslens install --harness kimi
crosslens doctor --harness kimi --json
```

- **Versions and root.** `kimi --version` from 2.0.0 up to, not including, 3.0.0.
  `.kimi-code/skills/crosslens` under the home directory, or `$KIMI_CODE_HOME/skills/crosslens`
  when `KIMI_CODE_HOME` relocates the data root (the whole root moves; there is no skills-only
  variable). Checked 2026-10-14 against Kimi Code 2.1.1: `kimi --version` printed `2.1.1` and
  `ls $HOME/.kimi-code/skills` listed `crosslens`; with `KIMI_CODE_HOME` pointed at a fresh directory,
  `kimi doctor` read `config.toml` from that directory. `KIMI_SHARE_DIR` is not it: 2.1.1 reads
  that name only in the legacy `kimi migrate` path (the kimi-cli data source, default `$HOME/.kimi`),
  which logs that kimi-cli skills are not relocated by it.
- **Two products answer to `kimi`.** Kimi Code prints a bare version such as `2.1.1`. kimi-cli, a
  different product, prints `kimi, version 1.49.0`. crosslens installs into Kimi Code only and
  refuses the other with `wrong-product`.
- **Status.** At most "install verified, not yet run in a live session". The README table shows what
  the records support. Do not describe this surface as proven in a report.
- **Producing install evidence.** `crosslens doctor --harness kimi --json > doctor.json`, then store
  the file unchanged under `compat/evidence/` with its record, as `compat/records/README.md` describes.
