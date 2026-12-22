> Historical spike note, kept for reference.

# Spike 2: provider response metadata

Confirms that the usage figures, output-limit behaviour and returned model id that the budget and
identity rules of spec sections 9 and 10.3 assume are in the two providers' real responses. This
is a spike, not certification. The code was thrown away. The request content was a synthetic
fixture and nothing from a working machine.

## Scope and spend

| Item | Value |
|---|---|
| Date | 10 October 2026 |
| Requests | 3 generation requests per provider, plus 1 model-list call each. Cap was 5 per provider |
| Providers and models | Anthropic `claude-haiku-5-5`, OpenAI `gpt-5.4-nano`. Smallest tier with tool calls that each provider listed for the account. Other OpenAI families exist under names that carry no tier, so `nano` of the newest family with a tier name was taken |
| Spend, computed | Under 0.001 USD in total (cap 1 USD). Computed from the token counts below and prices read from third-party summaries, not from the providers' own pages |
| Key handling | Read in process from the operator's environment file, never printed, never in an argument list, a file or a log |

## What each request did

1. A request with one tool defined (`read_span`, three required arguments) and the tool forced.
2. The tool result sent back with the assistant turn, asking for the final text.
3. A request with an output limit of 16 and no tool, asking for a long text.

## Results

| Field | Anthropic | OpenAI |
|---|---|---|
| Returned model id | `claude-haiku-5-5`, equal to the one configured | `gpt-5.4-nano-2026-03-17`, **a dated id, different from the configured `gpt-5.4-nano`** |
| Where the id is | top-level `model` | top-level `model` |
| Usage input | `usage.input_tokens` | `usage.prompt_tokens` |
| Usage output | `usage.output_tokens`, which includes `output_tokens_details.thinking_tokens` | `usage.completion_tokens`, with `completion_tokens_details.reasoning_tokens` |
| Cache figures | `cache_creation_input_tokens`, `cache_read_input_tokens` | `prompt_tokens_details.cached_tokens` |
| Request 1 tokens in / out | 572 / 87 | 161 / 29 |
| Request 2 tokens in / out | 570 / 34 | 215 / 17 |
| Request 3 tokens in / out | 24 / 16 | 16 / 16 |
| Tool call | A `tool_use` content block with `name` and an `input` object. Stop reason `tool_use` | `message.tool_calls[0].function` with `name` and `arguments` **as a JSON string**. Finish reason `tool_calls` |
| Tool result turn | A `tool_result` block in a user turn, by `tool_use_id` | A `tool` role message, by `tool_call_id` |
| Limit of 16 | Stop reason `max_tokens`. **All 16 output tokens were thinking tokens**, so the response held no usable text | Finish reason `length`. 16 output tokens, 75 characters of text |
| Latency, requests 1 / 2 / 3 | 1122 / 840 / 955 ms | 1560 / 805 / 796 ms |
| Cost, computed | about 0.0002 USD | about 0.0002 USD |

## What this means for the rules

- **Usage exists in both, under different names.** The adapter maps each to one internal pair
  (input tokens, output tokens). When a field is absent the reservation stays charged, as the
  spec says. That branch was not exercised here: every response carried usage.
- **Returned id and configured id can differ.** OpenAI returned a dated snapshot for an undated
  alias. The tier sentence of spec section 9 compares returned ids, so it holds. The report must
  print both ids, and "same model" must be judged on the returned id, which the spec already says.
  Anthropic returned the configured id unchanged.
- **The output limit can be spent on reasoning.** At a limit of 16 the Anthropic response had no
  text at all. The runner's `output_limit_on_request` and `output_exhaustion` tests need a case
  where the stop reason says the limit was reached and the content is empty or cut, and that case
  must end the request as a limit (exit 6), never as a valid submission.
- **Tool arguments are a string in one wire format and an object in the other.** The wire tests
  `tool_round_trip` need both shapes, and the validator must parse OpenAI arguments with the same
  closed schema as an Anthropic input object.
- **No cost figure comes from either provider.** Cost stays computed from the dated price table.

## Not confirmed

- A missing `model` field and a missing `usage` field: neither provider omitted them, so the
  wording for those cases is still tested only against recorded doubles.
- Behaviour under a rate limit, a timeout or a malformed tool call.
- Other models of the same providers, and any use of streaming.
