package raptor

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
	wipirt "github.com/mirusu400/aram-core/application/internal/wipi"
	"github.com/mirusu400/aram-core/cpu"
)

// A Clet gives an image back through module 507 ordinal 235. The runtime
// holds a bounded number of images at once, and a title that changes maps
// creates and releases far more than that over a session, so the call has to
// release what CreateImage built. While it was read as another function every
// image stayed, and CreateImage began to answer out of memory once the table
// was full (issue #698).
func TestRaptorImageReleaseOrdinalGivesTheImageBack(t *testing.T) {
	public := newPublicRuntime(t)
	runtime := &Runtime{CPU: public.CPU, Public: public}
	output, err := public.Heap.Allocate(4, true)
	check(t, err)
	call := func(ordinal uint32, arguments ...uint32) uint32 {
		t.Helper()
		for index, value := range arguments {
			check(t, public.CPU.WriteRegister(cpu.RegisterR0+uint32(index), value))
		}
		check(t, public.CPU.WriteRegister(cpu.RegisterLR, guest.ReturnSentinel|1))
		check(t, runtime.dispatchImport(context.Background(), raptorImportKey{
			Module: 507, Ordinal: ordinal,
		}))
		result, err := public.CPU.ReadRegister(cpu.RegisterR0)
		check(t, err)
		return result
	}

	framebuffers := len(public.Framebuffers)
	allocations := len(public.Heap.Root().Allocations)
	// More images than the runtime can hold at one time, each one different so
	// that none is answered from the decoded-asset cache.
	for index := 0; index < wipirt.MaxSavedFramebuffers+16; index++ {
		picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
		picture.Set(0, 0, color.RGBA{R: byte(index), G: byte(index >> 8), A: 0xff})
		var encoded bytes.Buffer
		check(t, png.Encode(&encoded, picture))
		buffer, err := public.Heap.Allocate(uint32(encoded.Len()), false)
		check(t, err)
		check(t, public.CPU.WriteMemory(buffer, encoded.Bytes()))

		result := call(233, output, buffer, 0, uint32(encoded.Len()))
		if result != uint32(guest.WIPIImageDone) {
			t.Fatalf("image %d: CreateImage = %d", index, int32(result))
		}
		handle, err := public.ReadU32(output)
		check(t, err)
		if handle == 0 {
			t.Fatalf("image %d: CreateImage left no handle", index)
		}
		call(235, handle)
		if _, live := public.Heap.Root().Allocations[handle]; live {
			t.Fatalf("image %d: ordinal 235 left the image allocated", index)
		}
		// A whole-buffer decode already took the encoded bytes with it.
		public.Heap.Release(buffer)
	}

	if got := len(public.Framebuffers); got != framebuffers {
		t.Errorf("framebuffers after the last release = %d, want %d", got, framebuffers)
	}
	if got := len(public.Services.Assets.Snapshot().Assets); got != 0 {
		t.Errorf("decoded assets after the last release = %d, want 0", got)
	}
	if got := len(public.Heap.Root().Allocations); got != allocations {
		t.Errorf("heap allocations after the last release = %d, want %d", got, allocations)
	}
	if public.Observed["MC_grpDestroyImage"] == 0 || public.Stats.UnimplementedCalls != 0 {
		t.Errorf("ordinal 235 observed as %v, unimplemented calls %d",
			public.Observed, public.Stats.UnimplementedCalls)
	}
}
