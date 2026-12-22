package run

import "fmt"

// Error is a refusal that carries its place in the exit-code table of spec section 7.2 and a
// stable code for scripts. The command line prints the code and returns Exit.
type Error struct {
	Exit int
	Code string
	Msg  string
}

func (e *Error) Error() string   { return e.Msg }
func (e *Error) ExitCode() int   { return e.Exit }
func (e *Error) ErrCode() string { return e.Code }

const (
	exitInput = 3
	exitState = 4
)

func fail(exit int, code, format string, a ...any) *Error {
	return &Error{Exit: exit, Code: code, Msg: fmt.Sprintf(format, a...)}
}
