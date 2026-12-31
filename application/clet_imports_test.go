package application

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
	"github.com/mirusu400/aram-core/cpu"
	shared "github.com/mirusu400/aram-core/runtime"
)

// cletSlot calls the function the guest finds at one slot of a package table,
// through the pointer stored there, with the arguments a title would pass.
func cletSlot(t *testing.T, machine *Machine, pkg int, slot uint32, args ...uint32) uint32 {
	t.Helper()
	sp := guest.DefaultStackBase + guest.DefaultStackSize - 0x100
	check(t, machine.cpu.WriteRegister(cpu.RegisterSP, sp))
	check(t, machine.cpu.WriteRegister(cpu.RegisterLR, guest.ReturnSentinel|1))
	for index, value := range args {
		if index < 4 {
			check(t, machine.cpu.WriteRegister(uint32(index), value))
			continue
		}
		check(t, machine.wipi.WriteU32(sp+uint32(index-4)*4, value))
	}
	pointer, err := machine.wipi.ReadU32(cletImportTableBase + uint32(pkg*cletImportSlots*4) + slot)
	check(t, err)
	handled, err := machine.wipi.DispatchTrap(context.Background(), pointer&^1)
	check(t, err)
	if !handled {
		handled, err = machine.clet.dispatchUnboundTrap(machine.wipi, pointer&^1)
		check(t, err)
	}
	if !handled {
		t.Fatalf("package %d slot %#x is not answered", pkg, slot)
	}
	result, err := machine.cpu.ReadRegister(cpu.RegisterR0)
	check(t, err)
	return result
}

func cletString(t *testing.T, machine *Machine, address uint32) string {
	t.Helper()
	text, err := machine.wipi.ReadCString(address)
	check(t, err)
	return string(text)
}

// SKT's graphics table goes on from MC_grpPostEvent to the input method. A
// title's text field finds the Korean mode by name, selects it by index, and
// feeds it keys, keeping the completed text apart from the character still
// being composed. A saved state keeps the composition.
func TestCletInputMethodSlots(t *testing.T) {
	machine := newSyntheticClet(t)
	check(t, machine.Start(context.Background()))
	call := func(slot uint32, args ...uint32) uint32 {
		t.Helper()
		return cletSlot(t, machine, cletGraphicsPackage, slot, args...)
	}
	word := func(address uint32) uint32 {
		t.Helper()
		value, err := machine.wipi.ReadU32(address)
		check(t, err)
		return value
	}

	modes, count := call(0xa4), call(0xa0)
	korean := ^uint32(0)
	for index := range count {
		if cletString(t, machine, word(modes+index*4)) == "KO" {
			korean = index
		}
	}
	if count != 4 || korean == ^uint32(0) {
		t.Fatalf("%d modes, Korean at %d", count, int32(korean))
	}
	if mode := call(0x9c); mode == korean {
		t.Fatalf("mode before it is selected = %d", mode)
	}
	call(0x98, korean)
	if mode := call(0x9c); mode != korean {
		t.Fatalf("mode = %d, want %d", mode, korean)
	}
	call(0x98, count)
	if mode := call(0x9c); mode != korean {
		t.Fatalf("an unknown mode replaced the current one with %d", mode)
	}

	buffers, err := machine.wipi.Heap.Allocate(0x220, true)
	check(t, err)
	completed, completedLength := buffers, buffers+0x210
	composing, composingLength := buffers+0x100, buffers+0x214
	press := func(key, event uint32) (uint32, string, string) {
		t.Helper()
		check(t, machine.wipi.WriteU32(completedLength, 0x100))
		check(t, machine.wipi.WriteU32(composingLength, 0x100))
		handled := call(0x94, key, event, completed, completedLength, composing, composingLength)
		var text [2]string
		for index, field := range [2][2]uint32{{completed, completedLength}, {composing, composingLength}} {
			length := word(field[1])
			if length > 0x100 {
				t.Fatalf("text length = %#x", length)
			}
			if handled == 0 {
				if length != 0x100 {
					t.Fatalf("unhandled key %#x changed a length to %d", key, length)
				}
				continue
			}
			encoded := make([]byte, length)
			check(t, machine.cpu.ReadMemory(field[0], encoded))
			decoded, err := machine.wipi.Services.Text.Decode(encoded, shared.EncodingEUCKR)
			check(t, err)
			text[index] = decoded
		}
		return handled, text[0], text[1]
	}
	for _, step := range []struct {
		key                  uint32
		completed, composing string
	}{
		{'4', "", "ㄱ"}, {'1', "", "기"}, {'2', "", "가"}, {'5', "", "간"}, {'1', "가", "니"},
	} {
		if handled, done, pending := press(step.key, cletKeyPressEvent); handled != 1 ||
			done != step.completed || pending != step.composing {
			t.Fatalf("key %c: handled %d, %q + %q; want %q + %q",
				step.key, handled, done, pending, step.completed, step.composing)
		}
	}
	// The title gives these meanings of its own, so they must come back
	// unhandled and leave the composition alone, as a release must.
	for _, ignored := range [][2]uint32{{'*', 2}, {'#', 2}, {0xfffffffc, 2}, {'4', 3}} {
		if handled, _, _ := press(ignored[0], ignored[1]); handled != 0 {
			t.Fatalf("key %#x event %d was handled", ignored[0], ignored[1])
		}
	}

	var saved bytes.Buffer
	check(t, machine.SaveState(&saved))
	press(^uint32(98), cletKeyPressEvent)
	call(0x98, 0)
	check(t, machine.LoadState(bytes.NewReader(saved.Bytes())))
	if mode := call(0x9c); mode != korean {
		t.Fatalf("restored mode = %d, want %d", mode, korean)
	}
	// MH_IMA_FLUSH completes what the restored state was composing.
	if handled, done, pending := press(^uint32(98), cletKeyPressEvent); handled != 1 || done != "니" || pending != "" {
		t.Fatalf("flush after restore: handled %d, %q + %q", handled, done, pending)
	}
	if names := machine.WIPIUnimplementedAPIs(); len(names) != 0 {
		t.Fatalf("unimplemented calls: %v", names)
	}
}

// A state written by a build with other bindings brings its import tables
// back with the system page. The loaded machine must still reach this
// build's functions, and a corrupt input-method state must not reach the
// automata.
func TestCletRestoreKeepsThisBuildsImports(t *testing.T) {
	machine := newSyntheticClet(t)
	check(t, machine.Start(context.Background()))
	slot := cletImportTableBase + uint32(cletGraphicsPackage*cletImportSlots*4) + cletInputHandle
	want, err := machine.wipi.ReadU32(slot)
	check(t, err)
	check(t, machine.wipi.WriteU32(slot, machine.wipi.Layout.StubByName["MC_grpDrawPolygon"]))
	check(t, machine.wipi.WriteU32(cletInputMethodState, 1))
	check(t, machine.cpu.WriteMemory(cletInputMethodState+4, bytes.Repeat([]byte{0xff}, 40)))
	var saved bytes.Buffer
	check(t, machine.SaveState(&saved))
	check(t, machine.LoadState(bytes.NewReader(saved.Bytes())))
	if got, err := machine.wipi.ReadU32(slot); err != nil || got != want {
		t.Fatalf("restored slot = %#x, %v; want %#x", got, err, want)
	}
	if mode := cletSlot(t, machine, cletGraphicsPackage, 0x9c); mode != 0 {
		t.Fatalf("mode read from a corrupt state = %d", mode)
	}
}

// The other extended slots titles reach while they start up.
func TestCletExtendedSlots(t *testing.T) {
	machine := newSyntheticClet(t)
	block, err := machine.wipi.Heap.Allocate(64, false)
	check(t, err)
	name, buffer := block, block+32
	text := func(value string) {
		t.Helper()
		check(t, machine.cpu.WriteMemory(name, append([]byte(value), 0)))
		check(t, machine.cpu.WriteMemory(buffer, bytes.Repeat([]byte{0xa5}, 16)))
	}

	// No indicator strip covers a Clet's screen, so the strip has no height.
	text("HEIGHT")
	if status := cletSlot(t, machine, cletGraphicsPackage, 0xb4, 0, name, buffer, 8); status != 0 {
		t.Fatalf("HEIGHT returned %d", int32(status))
	}
	if value := cletString(t, machine, buffer); value != "0" {
		t.Fatalf("HEIGHT = %q", value)
	}
	text("HEIGHT")
	if status := int32(cletSlot(t, machine, cletGraphicsPackage, 0xb4, 0, name, buffer, 1)); status >= 0 {
		t.Fatalf("HEIGHT into a one-byte buffer returned %d", status)
	}
	var untouched [4]byte
	check(t, machine.cpu.ReadMemory(buffer, untouched[:]))
	if binary.LittleEndian.Uint32(untouched[:]) != 0xa5a5a5a5 {
		t.Fatalf("short buffer was written: % x", untouched)
	}

	// The style and the small size carry through; the title's text panel
	// only holds its text when size 16 is the regular one.
	text("face")
	for _, request := range []struct{ size, style, want uint32 }{
		{0, 0, guest.Font(0, 0, 0)}, {16, 0, guest.Font(0, 0, 0)},
		{8, 0, guest.Font(0, 8, 0)}, {16, 1, guest.Font(0, 0, 1)},
	} {
		if font := cletSlot(t, machine, cletGraphicsPackage, 0xd4, name, request.size, request.style); font != request.want {
			t.Errorf("font (size %d, style %d) = %#x, want %#x", request.size, request.style, font, request.want)
		}
	}
	if font := int32(cletSlot(t, machine, cletGraphicsPackage, 0xd4, 0, 0, 0)); font != -16 {
		t.Errorf("font without a face = %d, want -16", font)
	}

	// A title saves a source's mute state, mutes it, and restores it.
	if muted := cletSlot(t, machine, cletMediaPackage, 0x64, 3); muted != 0 {
		t.Fatalf("mute state before muting = %d", muted)
	}
	cletSlot(t, machine, cletMediaPackage, 0x60, 3, 1)
	if muted := cletSlot(t, machine, cletMediaPackage, 0x64, 3); muted != 1 {
		t.Fatalf("mute state after muting = %d", muted)
	}
	if names := machine.WIPIUnimplementedAPIs(); len(names) != 0 {
		t.Fatalf("unimplemented calls: %v", names)
	}

	// A property nothing is known about is refused and stays reported.
	text("COLOR")
	if status := int32(cletSlot(t, machine, cletGraphicsPackage, 0xb4, 0, name, buffer, 8)); status >= 0 {
		t.Fatalf("unknown property returned %d", status)
	}
	if names := machine.WIPIUnimplementedAPIs(); len(names) != 1 {
		t.Fatalf("unimplemented calls = %v, want the unknown property's", names)
	}
}
