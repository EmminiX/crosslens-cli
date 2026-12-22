// Package snapshot pins a repository state and describes it: ref resolution, commit-mode capture
// of spec section 10.1, the inventory with digests, the exclusion rules and the one root-confined
// reader. Everything that touches the operating system lives in reader.go.
package snapshot

import "fmt"

// Error is a refusal that carries its place in the exit-code table of spec section 7.2 and a stable
// code for scripts. The command line prints the code and returns Exit.
type Error struct {
	Exit int
	Code string
	Msg  string
}

func (e *Error) Error() string   { return e.Msg }
func (e *Error) ExitCode() int   { return e.Exit }
func (e *Error) ErrCode() string { return e.Code }

// Exit codes used here, named as in the table.
const (
	exitInput  = 3
	exitState  = 4
	exitLimit  = 6
	exitSafety = 9
)

func fail(exit int, code, format string, a ...any) *Error {
	return &Error{Exit: exit, Code: code, Msg: fmt.Sprintf(format, a...)}
}
