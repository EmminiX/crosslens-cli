# Plain API

No harness is involved: `crosslens run` sends the pass to a provider with the operator's own key and
seals the answer as the pass file. The source the pass reads goes to that provider, so read
`crosslens preview --run "$RUN"` first; before the first request `run` also prints the provider, its
endpoint host and the most selected bytes that can leave the machine.

```sh
RUN="$(crosslens prepare "$REPO" --ref HEAD --tier T3 --max-tokens 200000)"
crosslens run --run "$RUN" --pass A --provider anthropic --model "$MODEL"
crosslens run --run "$RUN" --critique --provider openai --model "$MODEL"
```

Providers are `anthropic` (key in `ANTHROPIC_API_KEY`) and `openai` (key in `OPENAI_API_KEY`). The key
is named in a refusal and never printed or stored. After the passes and the critique, `converge` and
`report` work as in the top-level README.

What the command refuses, in this order, before anything is sent:

- `--pass A|B` or `--critique` not given exactly once, a provider other than the two above, or no
  `--model`: exit 2.
- A run that does not exist, or whose state cannot be opened: exit 4.
- A run with no `--max-tokens` or `--max-usd` (a time limit alone bounds no spending): exit 2.
- `--max-usd` for a provider and model with no recorded price: exit 3.
- No key in the provider's variable: exit 3, `missing-key`.
- A pass that is not open, or a critique the run is not ready for: exit 4.

Once requests go out, a cost, token, time, round or retry limit ends the command with exit 6 and the
pass `failed` with the limit as its reason. A provider failure leaves the pass open and commits nothing.

An interrupted request retains its conservative spending reservation. Under `--max-minutes`,
an unsettled request can count up to the five-minute request timeout, even after a restart.
If the existing run has no remaining time, keep it for evidence and prepare a fresh run only
after reviewing and approving a new budget. The runner does not reset the old reservation.
