package wipi

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
)

// Under the indirect convention a memory ID is the address of a cell holding
// the data pointer. MC_knlAlloc hands such IDs out, MC_knlGetResource takes
// one as its destination, and a framebuffer handle is an ID for a descriptor
// in the standard field order whose pixels are named by an ID as well.
func TestIndirectMemoryIDs(t *testing.T) {
	runtime := newPublicRuntime(t)
	runtime.IndirectMemoryIDs = true

	id := dispatchPublicAPI(t, runtime, "MC_knlCalloc", 16).Low
	pointer, err := runtime.ReadU32(id)
	check(t, err)
	if id == 0 || pointer == 0 || pointer == id {
		t.Fatalf("memory ID %#x holds pointer %#x", id, pointer)
	}

	resource := runtime.RegisterResource("note.txt", []byte("resource"))
	if got := int32(dispatchPublicAPI(t, runtime, "MC_knlGetResource", uint32(resource), id, 16).Low); got != 0 {
		t.Fatalf("MC_knlGetResource = %d", got)
	}
	data := make([]byte, 8)
	check(t, runtime.CPU.ReadMemory(pointer, data))
	if !bytes.Equal(data, []byte("resource")) {
		t.Fatalf("resource was read to %q; the ID's own cell must stay intact", data)
	}
	if again, err := runtime.ReadU32(id); err != nil || again != pointer {
		t.Fatalf("memory ID cell = %#x, %v; want %#x", again, err, pointer)
	}
	dispatchPublicAPI(t, runtime, "MC_knlFree", id)
	if _, live := runtime.Heap.Allocations[id]; live {
		t.Fatal("MC_knlFree left the block allocated")
	}

	handle := dispatchPublicAPI(t, runtime, "MC_grpGetScreenFrameBuffer", 0).Low
	descriptor, err := runtime.ReadU32(handle)
	check(t, err)
	field := func(index uint32) uint32 {
		value, err := runtime.ReadU32(descriptor + index*4)
		check(t, err)
		return value
	}
	bounds := runtime.Frame.Bounds()
	framebuffer := runtime.Framebuffers[handle]
	if field(0) != uint32(bounds.Dx()) || field(1) != uint32(bounds.Dy()) ||
		field(2) != uint32(bounds.Dx()*framebuffer.BitsPerPixel/8) ||
		field(3) != uint32(framebuffer.BitsPerPixel) {
		t.Fatalf("descriptor = %d x %d, %d bytes per line, %d bits",
			field(0), field(1), field(2), field(3))
	}
	pixels, err := runtime.ReadU32(field(4))
	check(t, err)
	if pixels != framebuffer.Pixels {
		t.Fatalf("pixel ID resolves to %#x, want %#x", pixels, framebuffer.Pixels)
	}
}

func TestCreateImageMarksTransparentPixels(t *testing.T) {
	runtime := newPublicRuntime(t)
	runtime.IndirectMemoryIDs = true
	runtime.TransparentImagePixel = 0xfff7
	runtime.framebufferBits = 16

	source := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	source.SetNRGBA(0, 0, color.NRGBA{R: 0xff, A: 0xff})
	source.SetNRGBA(1, 0, color.NRGBA{R: 0xff, B: 0xff})
	var encoded bytes.Buffer
	check(t, png.Encode(&encoded, source))
	length := uint32(encoded.Len())

	output := dispatchPublicAPI(t, runtime, "MC_knlCalloc", 4).Low
	id := dispatchPublicAPI(t, runtime, "MC_knlCalloc", length).Low
	pointer, err := runtime.ReadU32(id)
	check(t, err)
	check(t, runtime.CPU.WriteMemory(pointer, encoded.Bytes()))
	if got := dispatchPublicAPI(t, runtime, "MC_grpCreateImage", output, id, 0, length).Low; got != uint32(guest.WIPIImageDone) {
		t.Fatalf("MC_grpCreateImage = %d", int32(got))
	}
	handle, err := runtime.ReadU32(output)
	check(t, err)
	framebuffer := runtime.Framebuffers[dispatchPublicAPI(t, runtime, "MC_grpGetImageFrameBuffer", handle).Low]
	pixels, err := runtime.ReadU32(framebuffer.Pixels)
	check(t, err)
	if pixels != 0xfff7f800 {
		t.Fatalf("pixels = %#08x, want red and the transparent pixel", pixels)
	}
}
