package gvm_test

import (
	"errors"
	"testing"

	"github.com/mirusu400/aram-core/gvm"
)

func TestIntegerSquareRoot(t *testing.T) {
	for _, test := range []struct {
		name  string
		value uint16
		want  uint16
	}{
		{"negative", 0xffff, 0},
		{"zero", 0, 0},
		{"one", 1, 1},
		{"rounds_down", 15, 3},
		{"exact", 16, 4},
		{"largest_signed_word", 0x7fff, 181},
	} {
		t.Run(test.name, func(t *testing.T) {
			program := []byte{0x06, byte(test.value >> 8), byte(test.value), 0xc8, 0xff}
			vm := gvm.New(program)
			if err := vm.Run(3); err != nil {
				t.Fatal(err)
			}
			if got := vm.Stack(); len(got) != 1 || got[0] != test.want {
				t.Fatalf("sqrt(%d) stack = %v, want [%d]", int16(test.value), got, test.want)
			}
		})
	}
}

func TestIntegerSquareRootUnderflowIsSticky(t *testing.T) {
	vm := gvm.New([]byte{0xc8})
	err := vm.Step()
	if !errors.Is(err, gvm.ErrStackUnderflow) || vm.PC() != 1 {
		t.Fatalf("first step pc=%d err=%v", vm.PC(), err)
	}
	if next := vm.Step(); next != err || vm.PC() != 1 {
		t.Fatalf("sticky step pc=%d err=%v, want %v", vm.PC(), next, err)
	}
}
