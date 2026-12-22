# Lens: contract

Ask of every selected file: what does this code, document or configuration promise, and does the
rest of the repository keep the promise?

Read every selected file in full from the pinned snapshot before final submission. In full coverage
mode, record each read through discovery windows; an observation is serving evidence, not proof of understanding.

## Look for

- A written claim the code does not honour: a README, comment, schema, route table or error
  message that says one thing while the code does another. A claim of that kind with no current
  harm is `DOC_DRIFT`. With harm, it is whatever bucket the harm earns.
- A guarantee given by one component that another component silently breaks: an invariant that
  list views enforce and an export route skips, a validator that one entry point bypasses.
- A default that contradicts its documentation, especially a default that is unsafe when a value
  is unset.
- A public function, endpoint or message whose documented inputs, outputs or error behaviour
  differ from the implementation.
- A limit, timeout, retention period or size stated in two places with two values.

## How to work

1. Collect the promises first: documentation, comments, type signatures, schemas, configuration
   defaults. Note each with its path and line.
2. For each promise, find the code that is meant to keep it. Cite both sides when they disagree:
   the promise as a `doc` or `config` span, the behaviour as a `sink` or `guard` span.
3. Decide the bucket from the effect today, not from how wrong the text looks.

## Do not report

A promise that is vague, aspirational or marked as a plan. A difference of wording with the same
meaning. Anything you can only support with a claim that something does not exist, unless you
follow the absence rules in `core-contract.md`.
