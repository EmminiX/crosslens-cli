# Lens: control-flow

Ask of every selected file: along which paths can execution reach this point, and what has to be
true on each path?

Read every selected file in full from the pinned snapshot before final submission. In full coverage
mode, record each read through discovery windows; an observation is serving evidence, not proof of understanding.

## Look for

- A guard that some paths skip: a check done on the main branch but not on an early return, a
  fallback, an error handler or a retry.
- A condition that turns a protection off, in particular a protection skipped when a setting is
  unset, empty or malformed.
- Ordering mistakes: acting before checking, checking one value and using another, a check and the
  action it protects separated by something that can change the answer.
- Failure paths: an exception swallowed, a partial write left behind, an error message or log line
  that carries data it should not.
- Loops and retries around actions that are not safe to repeat, and loops with no bound.
- Resources taken and not released on every path.

## How to work

1. Pick an entry point: a route, handler, command, job or exported function.
2. Walk each branch to its effect. Write down which guards the path crosses.
3. When a path crosses fewer guards than its siblings, cite the entry point, the guard that is
   missing on that path (cite the guard on the other path as a `guard` span) and the effect.
4. For a retry or loop defect, cite the whole path, not one call site.

## Do not report

A path that cannot be reached in the code as written, unless you cite where it is made
unreachable and say so. A guard that lives in shared code you did not read: read the shared code
first, or leave the claim out.
