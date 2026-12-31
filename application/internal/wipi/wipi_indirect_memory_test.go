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
// the data pointer, and the data starts right after the cell. MC_knlAlloc
// hands such IDs out, MC_knlGetResource takes one as its destination, and a
// framebuffer handle is an ID for a descriptor in the standard field order
// whose pixels are named by an ID as well.
func TestIndirectMemoryIDs(t *testing.T) {
	runtime := newPublicRuntime(t)
	runtime.IndirectMemoryIDs = true

	id := dispatchPublicAPI(t, runtime, "MC_knlCalloc", 16).Low
	pointer, err := runtime.ReadU32(id)
	check(t, err)
	if id == 0 || pointer != id+4 {
		t.Fatalf("memory ID %#x holds pointer %#x, want the address after its cell", id, pointer)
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

// An image handle is a memory ID too. A title that scales or tints an image
// itself never asks the platform where the pixels are: it goes from the
// handle to the image, to the image's framebuffer handle, to that
// framebuffer's descriptor, to the pixel ID. Every step of that walk has to
// hold, and the platform's own entry points have to agree with it.
func TestIndirectImageHandleIsAMemoryID(t *testing.T) {
	runtime := newPublicRuntime(t)
	runtime.IndirectMemoryIDs = true
	runtime.framebufferBits = 16
	word := func(address uint32) uint32 {
		t.Helper()
		value, err := runtime.ReadU32(address)
		check(t, err)
		return value
	}

	sprite := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for index := range sprite.Pix {
		sprite.Pix[index] = 0xff
	}
	sprite.SetNRGBA(0, 0, color.NRGBA{R: 0xff, A: 0xff})
	var encoded bytes.Buffer
	check(t, png.Encode(&encoded, sprite))
	source := dispatchPublicAPI(t, runtime, "MC_knlCalloc", uint32(encoded.Len())).Low
	check(t, runtime.CPU.WriteMemory(word(source), encoded.Bytes()))
	output := word(dispatchPublicAPI(t, runtime, "MC_knlCalloc", 4).Low)
	if status := dispatchPublicAPI(t, runtime, "MC_grpCreateImage",
		output, source, 0, uint32(encoded.Len())); status.Low != uint32(guest.WIPIImageDone) {
		t.Fatalf("MC_grpCreateImage returned %d", int32(status.Low))
	}

	handle := word(output)
	structure := word(handle)
	if structure != handle+4 {
		t.Fatalf("image handle %#x holds %#x, want the address after its cell", handle, structure)
	}
	framebuffer := word(structure)
	if got := dispatchPublicAPI(t, runtime, "MC_grpGetImageFrameBuffer", handle).Low; framebuffer == 0 || got != framebuffer {
		t.Fatalf("image's first word = %#x, MC_grpGetImageFrameBuffer = %#x", framebuffer, got)
	}
	descriptor := word(framebuffer)
	if width, height := word(descriptor), word(descriptor+4); width != 3 || height != 2 {
		t.Fatalf("framebuffer descriptor = %d x %d, want 3 x 2", width, height)
	}
	pixels := word(word(descriptor + 16))
	if pixels != runtime.Framebuffers[framebuffer].Pixels {
		t.Fatalf("pixel ID resolves to %#x, want %#x", pixels, runtime.Framebuffers[framebuffer].Pixels)
	}
	var first [2]byte
	check(t, runtime.CPU.ReadMemory(pixels, first[:]))
	if first != [2]byte{0x00, 0xf8} {
		t.Fatalf("first pixel = % x, want RGB565 red", first)
	}
	if width := dispatchPublicAPI(t, runtime, "MC_grpGetImageProperty", handle, 4).Low; width != 3 {
		t.Fatalf("MC_grpGetImageProperty(width) = %d", width)
	}

	// A state saved before handles became IDs has each image's descriptor at
	// the handle itself. Such a handle must keep naming its image, whatever
	// size its block was rounded to.
	var saved [wipiImageDescriptorSize]byte
	check(t, runtime.CPU.ReadMemory(structure, saved[:]))
	for _, size := range []uint32{wipiImageDescriptorSize, wipiImageDescriptorSize + 16} {
		legacy, err := runtime.Heap.Allocate(size, true)
		check(t, err)
		check(t, runtime.CPU.WriteMemory(legacy, saved[:]))
		if got := dispatchPublicAPI(t, runtime, "MC_grpGetImageFrameBuffer", legacy).Low; got != framebuffer {
			t.Fatalf("%d-byte legacy handle: framebuffer = %#x, want %#x", size, got, framebuffer)
		}
		runtime.Heap.Release(legacy)
	}

	dispatchPublicAPI(t, runtime, "MC_grpDestroyImage", handle)
	if _, live := runtime.Heap.Allocations[handle]; live {
		t.Fatal("MC_grpDestroyImage left the image allocated")
	}
	if _, live := runtime.Framebuffers[framebuffer]; live {
		t.Fatal("MC_grpDestroyImage left the image's framebuffer registered")
	}
}
