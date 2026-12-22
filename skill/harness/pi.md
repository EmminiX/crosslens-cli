# Pi

- **Sandbox.** Use a fresh session outside the target. Mount only the audited snapshot read-only
  and give write access only to a dedicated audit output directory. Disable shell execution of
  repository code, hooks, extensions and repository instructions. Permit only the file reads
  and trusted crosslens actions the operator approved. Restrict network access to the approved
  provider. If the harness cannot enforce these boundaries, have the operator submit the pass
  from an isolated workflow instead.
- **Skill form.** An Agent Skill in Pi's agent skills directory. Place it with
  `crosslens install --harness pi`. A version outside the binary's versioned mapping is refused.
- **Install root.** `.pi/agent/skills/crosslens` under the home directory (seen on Pi 0.99.1,
  where `.pi/agent` also holds the auth, settings, extensions and sessions). When
  `PI_CODING_AGENT_DIR` is set, `$PI_CODING_AGENT_DIR/skills/crosslens`; that variable name is an
  assumption, not yet checked against Pi.
- **Invocation.** Invoke the skill by its explicit skill command, `/skill:crosslens`. A skill that
  is only listed does not count as loaded.
- **Provider and credentials.** Before a live proof, pick a provider and model in Pi (its login
  or model command, or the provider's API key variable exported in the shell that starts Pi).
  crosslens does not read, pass on or store the key, and it must not appear in a transcript or
  record. The record names the provider.
- **Name clashes.** A skill of the same name that comes earlier in Pi's load order wins. If
  `crosslens doctor --harness pi --json` reports another `crosslens` skill, remove or rename it
  before starting.
- **Status.** Target is `verified`. The compatibility record pins the provider and notes any skill
  of the same name that loaded earlier. The derived status comes from the record.
