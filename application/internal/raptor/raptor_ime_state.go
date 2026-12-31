package raptor

import (
	"github.com/mirusu400/aram-core/application/internal/guest"
	wipirt "github.com/mirusu400/aram-core/application/internal/wipi"
)

func writeInputMethodState(r *Runtime, w *guest.StateWriter) {
	for _, value := range r.inputMethod().Words() {
		w.U32(value)
	}
}

func parseInputMethodState(d *guest.StateDecoder) *wipirt.InputMethod {
	var words [wipirt.InputMethodStateWords]uint32
	for index := range words {
		words[index] = d.U32()
	}
	state, ok := wipirt.InputMethodFromWords(words)
	if !ok {
		d.Fail("invalid Raptor input-method state")
		return nil
	}
	return &state
}
