# Claude Code

- **Sandbox.** Use a fresh session outside the target. Mount only the audited snapshot read-only
  and give write access only to a dedicated audit output directory. Disable shell execution of
  repository code, hooks, extensions and repository instructions. Permit only the file reads
  and trusted crosslens actions the operator approved. Restrict network access to the approved
  provider. If the harness cannot enforce these boundaries, have the operator submit the pass
  from an isolated workflow instead.
- **Skill form.** A directory-form skill: this bundle's `SKILL.md` and pages in one directory in
  the user-level skills directory. `crosslens install --harness claude-code` places it. The
  install root comes from the binary's versioned mapping, not from this page. A version outside the
  mapping is refused.
- **Start the session outside the audited repository.** This harness loads repository skills and
  parent instruction files. A session inside the audited repository may read the repository's own
  instructions before it sees the trusted packet. Start in a neutral directory and pass the
  repository path to `prepare`.
- **Invocation.** Invoke the skill explicitly by name. A skill that is only listed does not count
  as loaded. Confirm the installed form with `crosslens doctor --harness claude-code --json`.
- **State.** All run state lives in the crosslens state directory. Do not read it directly.
- **Status.** Target is `verified`. It is `verified` only when a compatibility record for this
  crosslens minor version passes the build checks. `doctor` prints the derived status.
