# Claude Code

```sh
crosslens install --harness claude-code
crosslens doctor --harness claude-code --json
```

- **Versions and root.** `claude --version` from 2.0.20 up to, not including, 3.0.0.
  `.claude/skills/crosslens` under the home directory, or `$CLAUDE_CONFIG_DIR/skills/crosslens` when
  `CLAUDE_CONFIG_DIR` is set to an absolute path.
- **Start outside the audited repository.** This harness loads repository skills and parent
  instruction files, so a session inside the audited repository may read the repository's own
  instructions before the packet. Start in a neutral directory and pass the repository path to `prepare`.
- **Invoke the skill by name.** A skill that is only listed does not count as loaded.
- **Status.** Derived from the compatibility record for this crosslens minor version. `doctor` prints it.
