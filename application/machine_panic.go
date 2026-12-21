package application

import (
	"github.com/mirusu400/aram-core/application/internal/guest"
	machinecore "github.com/mirusu400/aram-core/core"
)

// faultOnPanic turns a Go panic raised under a machine's entry point into a
// fault of that machine, as Machine.execute does for the WIPI machine.
//
// The BREW, GNEX32 and PXO machines run each entry point with their mutex
// held and released by a deferred unlock. An entry point that runs guest
// code defers this after that unlock, so it runs first, while the mutex is
// still held, and the state it writes is the state every later call sees.
// Without it the panic left the entry point: the process ended, or, under a
// caller that recovered, the machine stayed "running" on whatever half of
// its work was done and accepted the next frame (issue #697).
//
// It has to be the deferred call itself: recover works nowhere else.
func faultOnPanic(state *machinecore.State, err *error) {
	value := recover()
	if value == nil {
		return
	}
	*state = machinecore.StateFaulted
	*err = guest.NewPanicError(value)
}
