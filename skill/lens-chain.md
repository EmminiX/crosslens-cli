# Lens: chain

Ask of the repository as a whole: how does data, trust or a failure travel from where it starts to
where it does damage, and across which boundaries?

Read every selected file in full from the pinned snapshot before final submission. In full coverage
mode, record each read through discovery windows; an observation is serving evidence, not proof of understanding.

## Look for

- A value from outside (a request, a file, a message, an environment value) that reaches a
  sensitive use (a query, a path, a log, a redirect, a command, a response) without the
  transformation each use needs.
- A trust boundary crossed without a check on the far side: one component assumes the other
  already validated.
- Two small weaknesses that are harmless apart and serious together, such as a verbose error and
  a predictable identifier.
- Secrets and tokens: where they are created, stored, logged, copied and compared.
- Configuration that is safe in one deployment shape and unsafe in another.
- A change that would break a protection that holds today: a cache key, a filter or an assumption
  that depends on there being exactly one tenant, caller or value.

## How to work

1. Name the source and the sink, then trace the chain in between file by file.
2. Cite each link that matters as its own span: `source`, `guard` (or the place a guard is
   missing, as the `entry_point`), `sink`. A chain with one cited end is a guess.
3. State the preconditions an attacker or a failure needs. Say if the chain needs two weaknesses.
4. Put a chain with no current sink in `HARDENING` or `FUTURE_FOOTGUN`, not `BLOCKER`.

## Do not report

A chain you could only complete by assuming code you did not read. A theoretical weakness with no
path from outside. A test vector or example value that is documented as one and is never used at
runtime.
