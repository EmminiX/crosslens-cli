# Pi

```sh
crosslens install --harness pi
crosslens doctor --harness pi --json
```

- **Versions and root.** `pi --version` from 0.50.0 up to, not including, 1.0.0.
  `.pi/agent/skills/crosslens` under the home directory, or `$PI_CODING_AGENT_DIR/skills/crosslens`
  when `PI_CODING_AGENT_DIR` is set to an absolute path. That variable name is an assumption that
  has not been checked against Pi.
- **Provider.** Pick a provider and model in Pi itself. crosslens does not read, pass on or store its key.
- **Invoke the skill** with `/skill:crosslens`. A skill that is only listed does not count as loaded.
- **Standard input.** In print mode, close standard input with `</dev/null`; an open input stream can delay output.
- **Name clashes.** A skill of the same name earlier in Pi's load order wins. Remove or rename it
  before starting.
- **Status.** Derived from the compatibility record, which pins the provider.
