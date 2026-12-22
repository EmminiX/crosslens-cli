package runner

import "errors"

// Error is a refusal or limit with a stable kind and the exit code the spec gives it
// (spec section 7.2). Compare with errors.Is against one of the sentinels below.
type Error struct {
	Kind string
	Code int
}

func (e *Error) Error() string { return e.Kind }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Kind == e.Kind
}

// Code returns the exit code for err, or 1 for anything that is not an *Error.
func Code(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return 1
}

var (
	// Safety refusals, code 9.
	ErrEscape       = &Error{"path-escapes-root", 9}
	ErrPeerStore    = &Error{"pass-store-refused", 9}
	ErrSecret       = &Error{"secret-path-refused", 9}
	ErrSymlink      = &Error{"symlink-refused", 9}
	ErrUnknownTool  = &Error{"unknown-tool", 9}
	ErrServeRedact  = &Error{"redaction-changed-lines", 9}
	ErrNotInventory = &Error{"path-not-in-inventory", 3}
	ErrBadArguments = &Error{"bad-arguments", 3}

	// Receipt binding, code 5 (spec section 8.2).
	ErrReceiptUnbound = &Error{"receipt-unbound", 5}

	// Limits, code 6.
	ErrBudgetTokens  = &Error{"limit-tokens", 6}
	ErrBudgetUSD     = &Error{"limit-usd", 6}
	ErrBudgetMinutes = &Error{"limit-minutes", 6}
	ErrRequestCap    = &Error{"limit-requests", 6}
	ErrRoundCap      = &Error{"limit-rounds", 6}
	ErrRetryCap      = &Error{"limit-retries", 6}
	ErrOutputLimit   = &Error{"limit-output", 6}

	// Input and environment, code 3. A budget the runner cannot use is a usage error, code 2.
	ErrUnpriced = &Error{"unpriced-model", 3}
	ErrNoBudget = &Error{"no-token-or-cost-budget", 2}
	ErrProvider = &Error{"provider-error", 3}

	// The provider ended the turn on purpose, code 3: not a malformed reply, so never retried.
	// A safety refusal is the model's, not crosslens's, so it is not one of the code 9 refusals above.
	ErrModelRefusal = &Error{"model-refusal", 3}
	// pause_turn means the provider stopped a long turn to be resumed. The runner does not resume
	// one: it ends the pass and says so, because a partial turn is not a reply.
	ErrPauseTurn = &Error{"pause-turn", 3}
)

// ErrNoOutputLimit is a bug in crosslens, code 1: every request carries the provider's output limit.
var ErrNoOutputLimit = &Error{"no-output-limit", 1}

// ErrBadRequest is a bug in crosslens, code 1: a request the ledger cannot account for.
var ErrBadRequest = &Error{"bad-request", 1}

// ErrSnapshotRead means an inventory file can no longer be read, code 4 (spec section 7.2). It
// ends the pass: a partial search or a short read would be evidence the tool does not have.
var ErrSnapshotRead = &Error{"snapshot-unreadable", 4}
