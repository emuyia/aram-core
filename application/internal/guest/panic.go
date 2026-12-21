package guest

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// PanicError reports a Go panic raised while a machine was executing: an
// index out of range, a nil dereference, or any other defect in the core
// that a title managed to reach. The machine is left faulted, as it is after
// a guest fault, and the caller gets this in place of a process that ends.
type PanicError struct {
	// Value is what was passed to panic.
	Value any
	// Site names the function and line that panicked, when the stack still
	// showed it.
	Site string
	// Stack is the executing goroutine's stack at the panic.
	Stack []byte
}

func (e *PanicError) Error() string {
	if e.Site == "" {
		return fmt.Sprintf("internal error during execution: %v", e.Value)
	}
	return fmt.Sprintf("internal error during execution: %v (%s)", e.Value, e.Site)
}

// Unwrap exposes a panic that carried an error, a runtime.Error included.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// NewPanicError describes the panic a deferred call has just recovered. It
// must be called inside that deferred call: the panicking frames stay on the
// stack until the call returns, and the site and the stack are read there.
func NewPanicError(value any) *PanicError {
	return &PanicError{Value: value, Site: panicSite(), Stack: debug.Stack()}
}

// panicSite names the frame that panicked.
func panicSite() string {
	var callers [64]uintptr
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers[:])])
	panicking := false
	for {
		frame, more := frames.Next()
		switch {
		case frame.Function == "runtime.gopanic":
			panicking = true
		case panicking && !strings.HasPrefix(frame.Function, "runtime."):
			function := strings.TrimPrefix(frame.Function, "github.com/mirusu400/aram-core/")
			return fmt.Sprintf("%s, line %d", function, frame.Line)
		}
		if !more {
			return ""
		}
	}
}

// FaultMessage fits a fault's text to what a service coordinator records:
// valid UTF-8 with no NUL, and short. A panic can carry any text at all, and
// the coordinator refuses the fault outright when the text does not fit.
func FaultMessage(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	if len(text) > 1024 {
		text = strings.ToValidUTF8(text[:1024], "")
	}
	return text
}
