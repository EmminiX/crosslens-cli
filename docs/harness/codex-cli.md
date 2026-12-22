# Codex CLI

```sh
crosslens install --harness codex-cli
crosslens doctor --harness codex-cli --json
```

- **Versions and root.** `codex --version` from 0.60.0 up to, not including, 1.0.0.
  `.codex/skills/crosslens` under the home directory, or `$CODEX_HOME/skills/crosslens` when
  `CODEX_HOME` is set to an absolute path.
- **Sandbox.** Run the session with the audited repository read-only and the crosslens state
  directory as the one writable root. If the installed version cannot express that, submit the pass
  file yourself: `crosslens submit --run "$RUN" --pass A "$PASS_A"`. The compatibility record then
  says `operator` in `submitted_by`.
- **Invoke the skill by name.**
- **Status.** Derived from the compatibility record. `doctor` prints it.
