package main

// One table for every command, spec 7.2. A code never changes meaning between commands.
const (
	exitOK         = 0
	exitInternal   = 1
	exitUsage      = 2
	exitInput      = 3
	exitState      = 4
	exitValidation = 5
	exitLimit      = 6
	exitIncomplete = 7
	exitPolicy     = 8
	exitSafety     = 9
)

var exitTable = []struct {
	code          int
	name, meaning string
}{
	{exitOK, "success", "Success"},
	{exitInternal, "internal", "Internal error. A bug in crosslens"},
	{exitUsage, "usage", "Usage error: unknown flag, missing argument, missing --run, run on a run with no budget"},
	{exitInput, "invalid-input", "Invalid input or environment: not a repository, unresolvable ref, empty selection, missing key, unpriced model under --max-usd, unreadable file, a state directory or --out path inside the target"},
	{exitState, "state", "State error: wrong stage order, run not found, pass not open, lock not obtained, snapshot bytes no longer match the manifest"},
	{exitValidation, "validation", "Validation failed: the submitted file breaks the schema or an evidence rule"},
	{exitLimit, "limit", "Limit reached by this command: cost, tokens, time, round, retry or submission cap"},
	{exitIncomplete, "incomplete", "Run did not end complete: it is partial or failed"},
	{exitPolicy, "policy", "Policy threshold: a counted finding is at or above --fail-on"},
	{exitSafety, "safety", "Safety refusal: a path escapes the root, a secret path or its alias was requested, a symlink was requested"},
}
