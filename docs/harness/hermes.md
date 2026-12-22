# Hermes Agent

```sh
crosslens install --harness hermes
crosslens doctor --harness hermes --json
```

- **Versions and root.** `hermes --version` from 0.1.0 up to, not including, 1.0.0.
  `.hermes/skills/crosslens` under the home directory, or `$HERMES_HOME/skills/crosslens` when
  `HERMES_HOME` is set to an absolute path.
- **No orchestration plugin.** Do not use a memory, task or orchestration feature of the harness to
  keep findings between passes. Pass B must not be able to reach what pass A produced.
- **Vendor skills.** The harness ships default skills. They stay installed and the compatibility
  record lists them (`vendor_default_skills`).
- **Provider.** Configure a model provider in Hermes Agent itself and export its key in the shell that
  starts it. crosslens does not read, pass on or store that key.
- **Invoke the skill** with `/crosslens`.
- **Status.** Derived from the compatibility record. `doctor` prints it.
