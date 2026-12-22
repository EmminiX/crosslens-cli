# Codex CLI

- **Skill form.** A directory-form Agent Skill in the user-level skills directory that the
  binary's versioned mapping gives for the installed Codex CLI version. Place it with
  `crosslens install --harness codex-cli`. A version outside the mapping is refused.
- **Sandbox.** Use a fresh session outside the target. Mount only the audited snapshot read-only
  and give write access only to a dedicated audit output directory. Disable shell execution of
  repository code, hooks, extensions and repository instructions. Permit only the file reads
  and trusted crosslens actions the operator approved. Restrict network access to the approved
  provider. If the harness cannot enforce these boundaries, have the operator submit the pass
  from an isolated workflow instead.
- **Invocation.** Invoke the skill explicitly by name. Confirm the installed form with
  `crosslens doctor --harness codex-cli --json`.
- **Status.** Target is `verified`. The derived status comes from the compatibility record, never
  from this page.
