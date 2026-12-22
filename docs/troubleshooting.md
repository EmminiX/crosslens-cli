# Troubleshooting

Common user-facing error messages in crosslens, their cause, and remediation steps.

## `unknown flag <flag>`

- **Source**: `parse` in `cmd/crosslens/main.go`
- **What it means**: An argument starting with `-` or `--` was passed that does not match any recognized flag for the command. Only the `--name` form of a flag is accepted (`-run x` gives `unknown flag -run`).
- **What to do**: Check `crosslens <command> --help` to see supported flags, and remove or correct the unknown flag.

## `--<name> takes no value`

- **Source**: `parse` in `cmd/crosslens/main.go`
- **What it means**: A boolean flag was passed with an explicit value assignment (`--flag=value`).
- **What to do**: Pass the boolean flag without an assignment or value (for example, `--json` or `--whole-repo`).

## `--<name> needs a value`

- **Source**: `parse` in `cmd/crosslens/main.go`
- **What it means**: A flag that requires a parameter value was passed at the end of arguments without its value.
- **What to do**: Provide the parameter value following the flag (for example, `--run <id>` or `--out <file>`).

## `missing --run`

- **Source**: `parse` in `cmd/crosslens/main.go`
- **What it means**: The command requires a run identifier via `--run`, but none was given.
- **What to do**: Pass `--run <id>` naming the run id produced during `crosslens prepare`.

## `takes <n> argument(s), got <m>: <usage>`

- **Source**: `parse` in `cmd/crosslens/main.go`
- **What it means**: The number of positional arguments passed does not match the command signature.
- **What to do**: Pass the exact number of positional arguments specified by the command usage.

## `give --provider and --model once each together`

- **Source**: `parsePreviewCost` in `cmd/crosslens/preview_cost.go`
- **What it means**: In `crosslens preview`, `--provider` or `--model` was passed without the other, specified multiple times, or set to an empty string.
- **What to do**: Provide both `--provider <name>` and `--model <id>` once each when requesting cost estimation during preview.

## `--output-tokens requires --provider and --model`

- **Source**: `parsePreviewCost` in `cmd/crosslens/preview_cost.go`
- **What it means**: `--output-tokens` was specified on `crosslens preview` without also providing `--provider` and `--model`.
- **What to do**: Pass both `--provider <name>` and `--model <id>` when using `--output-tokens <n>`.

## `--output-tokens must be a positive whole number`

- **Source**: `parsePreviewCost` in `cmd/crosslens/preview_cost.go`
- **What it means**: The value given to `--output-tokens` is not a positive whole number or was passed multiple times.
- **What to do**: Pass a single positive integer for `--output-tokens` (for example, `--output-tokens 16000`).

## `critique packet still holds a secret after redaction`

- **Source**: `buildCritiquePacket` in `cmd/crosslens/critique_packet.go`
- **What it means**: A learned value survived the scrubber's redaction in the critique packet payload or in an inventory path.
- **What to do**: Prepare again with `--exclude` for the selected path that repeats the learned value, then rerun the command. Nothing is written while it remains.

## `the runner state directory is not a plain directory`

- **Source**: `keepRejected` in `cmd/crosslens/run.go`
- **What it means**: The check is on `<state dir>/runs/<id>/runner` (`$CROSSLENS_STATE_DIR` when set, otherwise the per-user state directory). It could not be read, it is not a directory, or it is a symlink, which is refused even when it points to a directory.
- **What to do**: Check that the `runner` entry exists and is readable, and replace it with a real directory if it is a file or a symlink.
