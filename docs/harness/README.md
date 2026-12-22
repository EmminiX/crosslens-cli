# Harness pages

One page per surface. A page states what the code does for that surface and the literal commands.
Whether a surface is `verified` is not decided by any page: it is derived from the records in
`compat/records/` and printed by `crosslens doctor --harness <name> --json` and in the README table.

| Surface | Page | `--harness` value |
|---|---|---|
| Claude Code | [claude-code.md](claude-code.md) | `claude-code` |
| Codex CLI | [codex-cli.md](codex-cli.md) | `codex-cli` |
| Hermes Agent | [hermes.md](hermes.md) | `hermes` |
| Pi | [pi.md](pi.md) | `pi` |
| Kimi Code | [kimi.md](kimi.md) | `kimi` |
| Plain API | [plain-api.md](plain-api.md) | none: `crosslens run` |

## The same on every harness surface

`install` finds the harness by running its own version command (`claude --version`, `codex --version`,
`hermes --version`, `pi --version`, `kimi --version`), takes the first `major.minor.patch` in the
output and looks it up in a versioned mapping. A version outside the mapping is refused with exit 3
and the error `unknown-harness-version`; a missing command is `harness-not-found`. The bundle goes to
`<root>/crosslens` under the home directory, or under `$<VAR>/skills/crosslens` when the surface's
configuration variable is set to an absolute path. A directory there that crosslens did not write is
refused with `foreign-directory`; `--force` replaces it. `--home <dir>` places the bundle under
another home.

```sh
crosslens install --harness NAME
crosslens doctor --harness NAME --json
```

`doctor` prints the harness version, the install root, `bundle` (`present`, `modified`, `foreign` or
`absent`), whether the installed files match this binary and the derived `status`.

The flow after install is the quick start in the top-level README: start the session in a directory
outside the audited repository, `prepare`, `preview`, `packet --pass A`, the harness writes its pass
file, `submit --pass A`, `converge`, `report`. Run state lives in `$CROSSLENS_STATE_DIR`, or else the
per-user state directory. Do not read it from the harness. crosslens does not read, pass on or store a
harness's provider key.
