# Hermes Agent

- **Sandbox.** Use a fresh session outside the target. Mount only the audited snapshot read-only
  and give write access only to a dedicated audit output directory. Disable shell execution of
  repository code, hooks, extensions and repository instructions. Permit only the file reads
  and trusted crosslens actions the operator approved. Restrict network access to the approved
  provider. If the harness cannot enforce these boundaries, have the operator submit the pass
  from an isolated workflow instead.
- **Skill form.** A directory-form skill in the Hermes skill tree. Place it with
  `crosslens install --harness hermes`. A version outside the binary's versioned mapping is
  refused.
- **No orchestration plugin.** All run state stays with crosslens. Do not use any memory, task or
  orchestration feature of the harness to keep findings between passes. Pass `B` must not be able
  to reach what pass `A` produced.
- **Vendor skills.** The harness ships default skills. They stay installed. The compatibility
  record lists them, so a reader can tell what else was loaded.
- **Install root.** `$HERMES_HOME/skills/crosslens` when `HERMES_HOME` is set, else
  `.hermes/skills/crosslens` under the home directory (a flat directory of skill folders, seen on
  Hermes Agent 0.21.5). `crosslens doctor --harness hermes --json` prints the root it uses.
- **Provider and credentials.** Before a live proof, configure a model provider in Hermes Agent
  itself (its own setup command or its configuration file under `$HERMES_HOME`) and export that
  provider's API key in the shell that starts Hermes. crosslens does not read, pass on or store
  the key, and it must not appear in a transcript or record.
- **Invocation.** Invoke the skill by name with `/crosslens`. The compatibility record lists the
  vendor's default skills (`vendor_default_skills`).
- **Status.** Target is `verified`. The derived status comes from the compatibility record.
