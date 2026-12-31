package raptor

import (
	"encoding/binary"
	"fmt"

	"github.com/mirusu400/aram-core/application/internal/guest"
	wipirt "github.com/mirusu400/aram-core/application/internal/wipi"
	"github.com/mirusu400/aram-core/cpu"
)

// LGT exports the InputMethod HAL as module 507 ordinals 300..304.
// These are mode count/list/set/get and handleInput, not filesystem volumes.
// The six-argument handleInput ABI and separate committed/preedit byte buffers
// are documented at https://mirusu400.github.io/wipi-wiki/hal/input-method.md.
// Wild Frontier's name widget calls this ABI directly rather than MC_uic*.
const IMEModeTable = uint32(0x01008c00)

func (r *Runtime) inputMethod() *wipirt.InputMethod {
	if r.ime == nil {
		method := wipirt.NewInputMethod()
		r.ime = &method
	}
	return r.ime
}

func (r *Runtime) installInputMethodModes() error {
	return r.CPU.WriteMemory(IMEModeTable, wipirt.InputMethodModeTable(IMEModeTable))
}

func (r *Runtime) dispatchInputMethod(ordinal uint32) (guest.WIPIReturn, string, bool, error) {
	switch ordinal {
	case 300:
		return guest.WIPIReturn{Low: wipirt.InputMethodModeCount}, "RAPTOR.IMAgetSupportModeCount", true, nil
	case 301:
		return guest.WIPIReturn{Low: IMEModeTable}, "RAPTOR.IMAgetSupportedModes", true, nil
	case 302:
		mode, err := r.CPU.ReadRegister(cpu.RegisterR0)
		if err != nil {
			return guest.WIPIReturn{}, "RAPTOR.IMAsetCurrentMode", true, err
		}
		if !r.inputMethod().SetMode(mode) {
			return guest.WIPIReturn{}, "RAPTOR.IMAsetCurrentMode", true, nil
		}
		return guest.WIPIReturn{Low: 1}, "RAPTOR.IMAsetCurrentMode", true, nil
	case 303:
		return guest.WIPIReturn{Low: r.inputMethod().Mode()}, "RAPTOR.IMAgetCurrentMode", true, nil
	case 304:
		result, err := r.handleInputMethod()
		return result, "RAPTOR.IMAhandleInput", true, err
	}
	return guest.WIPIReturn{}, "", false, nil
}

func (r *Runtime) handleInputMethod() (guest.WIPIReturn, error) {
	var args [6]uint32
	for i := 0; i < 4; i++ {
		v, err := r.CPU.ReadRegister(uint32(i))
		if err != nil {
			return guest.WIPIReturn{}, err
		}
		args[i] = v
	}
	// The import dispatcher has already unwound the Raptor veneer. Extra
	// arguments therefore start at the caller's SP, as for public WIPI calls.
	sp, err := r.CPU.ReadRegister(cpu.RegisterSP)
	if err != nil {
		return guest.WIPIReturn{}, err
	}
	if uint64(sp)+8 > 1<<32 {
		return guest.WIPIReturn{}, fmt.Errorf("IMA argument address overflow")
	}
	var stack [8]byte
	if err = r.CPU.ReadMemory(sp, stack[:]); err != nil {
		return guest.WIPIReturn{}, err
	}
	args[4] = binary.LittleEndian.Uint32(stack[:4])
	args[5] = binary.LittleEndian.Uint32(stack[4:])
	if args[1] != raptorKeyPressEvent {
		return guest.WIPIReturn{}, nil
	}
	return r.Public.HandleInputMethod(r.inputMethod(), args)
}
