package wipi

import (
	"encoding/binary"
	"fmt"
	"unicode/utf8"

	"github.com/mirusu400/aram-core/application/internal/guest"
	"github.com/mirusu400/aram-core/internal/ime"
	shared "github.com/mirusu400/aram-core/runtime"
)

// inputMethodModes names the handset's input modes in the order their
// numbers count.
var inputMethodModes = [...]string{"EN/S", "EN/L", "N123", "KO"}

// InputMethodModeCount is the number of modes InputMethodModeTable lists.
const InputMethodModeCount = uint32(len(inputMethodModes))

// InputMethodModeTableSize bounds the encoded mode table.
const InputMethodModeTableSize = 0x28

// InputMethodStateWords is the length of an InputMethod's encoded state.
const InputMethodStateWords = 10

// InputMethodModeTable encodes the supported-mode list for the guest address
// it will be written to: one string pointer per mode, then the strings.
func InputMethodModeTable(address uint32) []byte {
	data := make([]byte, InputMethodModeTableSize)
	offset := len(inputMethodModes) * 4
	for index, mode := range inputMethodModes {
		binary.LittleEndian.PutUint32(data[index*4:], address+uint32(offset))
		copy(data[offset:], mode)
		offset += len(mode) + 1
	}
	return data[:offset]
}

// InputMethod is the keypad input method behind the WIPI-C HandleInput call:
// the multi-tap automata and the one character still being composed.
type InputMethod struct {
	automata ime.Automata
	preedit  rune
}

// NewInputMethod starts in the first supported mode with nothing composed.
func NewInputMethod() InputMethod {
	return InputMethod{automata: ime.New(ime.ModeENLower)}
}

// SetMode selects a mode by number, dropping any composition, and reports
// whether the number names one.
func (m *InputMethod) SetMode(mode uint32) bool {
	if mode >= InputMethodModeCount {
		return false
	}
	m.automata.SetMode(ime.Mode(mode))
	m.preedit = 0
	return true
}

// Mode is the current mode's number.
func (m *InputMethod) Mode() uint32 { return uint32(m.automata.CurrentMode()) }

// Preedit is the character still being composed, or zero.
func (m *InputMethod) Preedit() rune { return m.preedit }

// Words encodes the input method for a saved state.
func (m *InputMethod) Words() [InputMethodStateWords]uint32 {
	s := m.automata.Snapshot()
	composing := int32(0)
	if s.Composing {
		composing = 1
	}
	var words [InputMethodStateWords]uint32
	for index, value := range [InputMethodStateWords]int32{
		s.Mode, s.ComposingKey, s.ComposingIndex, s.Choseong, s.Jungseong,
		s.Jongseong, composing, s.LastKey, s.LastIndex, m.preedit,
	} {
		words[index] = uint32(value)
	}
	return words
}

// InputMethodFromWords decodes what Words encoded and refuses anything the
// automata could not have been in.
func InputMethodFromWords(words [InputMethodStateWords]uint32) (InputMethod, bool) {
	s := ime.State{
		Mode: int32(words[0]), ComposingKey: int32(words[1]), ComposingIndex: int32(words[2]),
		Choseong: int32(words[3]), Jungseong: int32(words[4]), Jongseong: int32(words[5]),
		Composing: words[6] != 0, LastKey: int32(words[7]), LastIndex: int32(words[8]),
	}
	preedit := rune(words[9])
	if s.Mode < 0 || s.Mode >= int32(ime.ModeCount) ||
		(s.ComposingKey != 0 && (s.ComposingKey < '0' || s.ComposingKey > '9')) ||
		s.ComposingIndex < 0 || s.ComposingIndex > 4 || s.Choseong < -1 || s.Choseong > 18 ||
		s.Jungseong < -3 || s.Jungseong > 20 || s.Jongseong < 0 || s.Jongseong > 27 ||
		words[6] > 1 || (s.LastKey != 0 && (s.LastKey < '0' || s.LastKey > '9')) ||
		s.LastIndex < 0 || s.LastIndex > 2 || !utf8.ValidRune(preedit) {
		return InputMethod{}, false
	}
	method := InputMethod{preedit: preedit}
	method.automata.Restore(s)
	return method, true
}

// IsInputMethodFlush reports whether a HandleInput key is MH_IMA_FLUSH. The
// prototype spells the key as char, so both the sign extension of -99 and the
// zero-extended low byte emitted by a char caller name it.
func IsInputMethodFlush(key uint32) bool { return int32(key) == -99 || key == 157 }

// HandleInputMethod feeds one pressed key to method and writes what it
// completed and what is still being composed to the caller's two buffers.
//
// The six HandleInput arguments are key, event type, completed text and its
// length, composing text and its length; the caller has already checked the
// event type, whose value differs between vendors. A length word holds the
// buffer's capacity on entry. The result is one when the key was consumed;
// otherwise neither the buffers nor method change.
func (r *Runtime) HandleInputMethod(method *InputMethod, args [6]uint32) (guest.WIPIReturn, error) {
	next := *method
	var text []rune
	if next.preedit != 0 {
		text = append(text, next.preedit)
	}
	if IsInputMethodFlush(args[0]) {
		next.automata.Commit()
	} else {
		ops, handled := next.automata.Press(int32(args[0]))
		if !handled {
			return guest.WIPIReturn{}, nil
		}
		for _, op := range ops {
			switch op.Kind {
			case ime.OpInsert:
				text = append(text, op.Char)
			case ime.OpReplace:
				if len(text) > 0 {
					text[len(text)-1] = op.Char
				} else {
					text = append(text, op.Char)
				}
			case ime.OpDelete:
				if len(text) > 0 {
					text = text[:len(text)-1]
				}
			}
		}
	}
	next.preedit = 0
	snapshot := next.automata.Snapshot()
	if (snapshot.Composing || snapshot.ComposingKey != 0) && len(text) > 0 {
		next.preedit = text[len(text)-1]
		text = text[:len(text)-1]
	}
	preedit := ""
	if next.preedit != 0 {
		preedit = string(next.preedit)
	}
	outputs := [2]string{string(text), preedit}
	var encoded [2][]byte
	for i, value := range outputs {
		var err error
		encoded[i], err = r.Services.Text.Encode(value, shared.EncodingEUCKR)
		if err != nil {
			return guest.WIPIReturn{}, err
		}
		lengthAddress := args[3+i*2]
		if lengthAddress == 0 {
			return guest.WIPIReturn{}, nil
		}
		capacity, err := r.ReadU32(lengthAddress)
		if err != nil {
			return guest.WIPIReturn{}, err
		}
		address := args[2+i*2]
		if capacity == 0 && lengthAddress > address && lengthAddress-address <= 16 {
			// Some LGT callers initialize the output size to zero while placing
			// it immediately after a fixed byte buffer. Use that bounded span as
			// capacity; never let output overlap the size word.
			capacity = lengthAddress - address
		}
		if capacity > 1<<20 || uint32(len(encoded[i])) > capacity {
			return guest.WIPIReturn{}, nil
		}
		if len(encoded[i]) > 0 {
			if address == 0 || uint64(address)+uint64(len(encoded[i])) > 1<<32 {
				return guest.WIPIReturn{}, nil
			}
			// Validate both outputs before committing any bytes or composition state.
			if err := r.CPU.ReadMemory(address, make([]byte, len(encoded[i]))); err != nil {
				return guest.WIPIReturn{}, fmt.Errorf("input method output: %w", err)
			}
		}
	}
	for i, data := range encoded {
		if len(data) > 0 {
			if err := r.CPU.WriteMemory(args[2+i*2], data); err != nil {
				return guest.WIPIReturn{}, err
			}
		}
		if err := r.WriteU32(args[3+i*2], uint32(len(data))); err != nil {
			return guest.WIPIReturn{}, err
		}
	}
	*method = next
	return guest.WIPIReturn{Low: 1}, nil
}
