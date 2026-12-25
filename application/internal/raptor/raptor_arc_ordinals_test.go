package raptor

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
	"github.com/mirusu400/aram-core/cpu"
)

// A Clet reaches MC_grpCopyArea, MC_grpDrawArc and MC_grpFillArc through
// module 507 ordinals 215, 216 and 217. They had been read one slot early, as
// 214, 215 and 216, so each call did the next function's work with the
// arguments of its own: a copy drew an arc, an outline was filled, and a fill
// reached nothing. The three take the same eight words, which is why none of
// that failed; it only drew the wrong thing.
func TestRaptorCopyAreaAndArcOrdinalsDoTheirOwnWork(t *testing.T) {
	public := newPublicRuntime(t)
	runtime := &Runtime{CPU: public.CPU, Public: public}
	stack, err := public.CPU.ReadRegister(cpu.RegisterSP)
	check(t, err)
	call := func(ordinal uint32, arguments ...uint32) uint32 {
		t.Helper()
		for index, value := range arguments {
			if index < 4 {
				check(t, public.CPU.WriteRegister(cpu.RegisterR0+uint32(index), value))
				continue
			}
			var word [4]byte
			binary.LittleEndian.PutUint32(word[:], value)
			check(t, public.CPU.WriteMemory(stack+uint32(index-4)*4, word[:]))
		}
		check(t, public.CPU.WriteRegister(cpu.RegisterSP, stack))
		check(t, public.CPU.WriteRegister(cpu.RegisterLR, guest.ReturnSentinel|1))
		check(t, runtime.dispatchImport(context.Background(), raptorImportKey{
			Module: 507, Ordinal: ordinal,
		}))
		result, err := public.CPU.ReadRegister(cpu.RegisterR0)
		check(t, err)
		return result
	}

	const (
		side  = 16
		paint = uint32(0x00a1b2c3)
	)
	graphics, err := public.Heap.Allocate(60, true)
	check(t, err)
	call(205, graphics)
	call(206, graphics, 1, paint)
	surface := func() uint32 {
		t.Helper()
		handle := call(204, side, side)
		if handle == 0 {
			t.Fatal("no offscreen framebuffer")
		}
		return handle
	}
	pixel := func(handle uint32, x, y int) uint32 {
		t.Helper()
		value, err := public.ReadU32(public.Framebuffers[handle].Pixels + uint32(y*side+x)*4)
		check(t, err)
		return value
	}

	// 216 draws the ellipse's edge and leaves its middle alone.
	outline := surface()
	call(216, outline, 0, 0, side, side, 0, 360, graphics)
	if got := pixel(outline, side/2, 0); got != paint {
		t.Errorf("ordinal 216 left the top of the circle at 0x%08x, want 0x%08x", got, paint)
	}
	if got := pixel(outline, side/2, side/2); got != 0 {
		t.Errorf("ordinal 216 painted the centre of the circle 0x%08x", got)
	}

	// 217 fills. A quarter turn from zero is the quarter above and to the
	// right of the centre: angles run counter-clockwise from three o'clock.
	filled := surface()
	call(217, filled, 0, 0, side, side, 0, 90, graphics)
	for _, point := range []struct {
		x, y int
		want uint32
		name string
	}{
		{12, 3, paint, "upper right"},
		{3, 3, 0, "upper left"},
		{3, 12, 0, "lower left"},
		{12, 12, 0, "lower right"},
	} {
		if got := pixel(filled, point.x, point.y); got != point.want {
			t.Errorf("ordinal 217 left the %s quarter at 0x%08x, want 0x%08x",
				point.name, got, point.want)
		}
	}

	// 215 moves a rectangle within one framebuffer: here every row but the
	// first, up by one.
	scrolled := surface()
	var mark [4]byte
	binary.LittleEndian.PutUint32(mark[:], paint)
	check(t, public.CPU.WriteMemory(public.Framebuffers[scrolled].Pixels+uint32(7*side+5)*4, mark[:]))
	call(215, scrolled, 0, 0, side, side-1, 0, 1, graphics)
	if got := pixel(scrolled, 5, 6); got != paint {
		t.Errorf("ordinal 215 left the row above the mark at 0x%08x, want 0x%08x", got, paint)
	}
	if got := pixel(scrolled, 5, 7); got != 0 {
		t.Errorf("ordinal 215 left the mark's own row at 0x%08x, want it moved", got)
	}

	for _, name := range []string{"MC_grpCopyArea", "MC_grpDrawArc", "MC_grpFillArc"} {
		if public.Observed[name] != 1 {
			t.Errorf("%s observed %d times, want 1", name, public.Observed[name])
		}
	}
	if public.Stats.UnimplementedCalls != 0 {
		t.Errorf("unimplemented calls = %d (%v)", public.Stats.UnimplementedCalls, public.Unimplemented)
	}
}
