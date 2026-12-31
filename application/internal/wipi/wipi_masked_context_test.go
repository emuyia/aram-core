package wipi

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
)

// newMaskedContext returns a runtime on the SKT context spelling with a 16-bit
// screen, the screen's handle, and an initialised context placed in the middle
// of a block of 0xa5 bytes so that a write past either end shows.
func newMaskedContext(t *testing.T) (*Runtime, uint32, uint32) {
	t.Helper()
	runtime := newPublicRuntime(t)
	runtime.MaskedGraphicsContext = true
	runtime.framebufferBits = 16
	screen := dispatchPublicAPI(t, runtime, "MC_grpGetScreenFrameBuffer", 0).Low
	block, err := runtime.Heap.Allocate(maskedGraphicsContextSize+16, false)
	check(t, err)
	check(t, runtime.CPU.WriteMemory(block, bytes.Repeat([]byte{0xa5}, maskedGraphicsContextSize+16)))
	contextAddress := block + 8
	dispatchPublicAPI(t, runtime, "MC_grpInitContext", contextAddress)
	return runtime, screen, contextAddress
}

func maskedWord(t *testing.T, runtime *Runtime, address uint32) uint32 {
	t.Helper()
	value, err := runtime.ReadU32(address)
	check(t, err)
	return value
}

func screenPixel16(t *testing.T, runtime *Runtime, screen uint32, x, y int) uint16 {
	t.Helper()
	framebuffer := runtime.Framebuffers[screen]
	var raw [2]byte
	check(t, runtime.CPU.ReadMemory(framebuffer.Pixels+uint32(y*framebuffer.Width+x)*2, raw[:]))
	return binary.LittleEndian.Uint16(raw[:])
}

// The SKT context is sixteen words. A title reads the font it set straight
// out of offset 0x38, so that member's place is part of the contract; the
// others are reached through MC_grpSetContext and MC_grpGetContext, which
// have to agree with each other and stay inside the struct.
func TestMaskedGraphicsContextLayout(t *testing.T) {
	runtime, _, contextAddress := newMaskedContext(t)
	if before, after := maskedWord(t, runtime, contextAddress-4),
		maskedWord(t, runtime, contextAddress+maskedGraphicsContextSize); before != 0xa5a5a5a5 || after != 0xa5a5a5a5 {
		t.Fatalf("MC_grpInitContext wrote outside the struct: %#x before, %#x after", before, after)
	}
	if mask, alpha := maskedWord(t, runtime, contextAddress), maskedWord(t, runtime, contextAddress+0x20); mask != 0 || alpha != 255 {
		t.Fatalf("initialised context: mask %#x, alpha %d", mask, alpha)
	}

	set := func(index, value uint32) {
		t.Helper()
		dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, index, value)
	}
	set(7, 0x00c0ffee)
	if font := maskedWord(t, runtime, contextAddress+0x38); font != 0x00c0ffee {
		t.Fatalf("font word at +0x38 = %#x", font)
	}
	set(1, 0x0000f800)
	set(2, 0x000007e0)
	set(3, 0x0000f81f)
	set(8, 2)
	output, err := runtime.Heap.Allocate(16, true)
	check(t, err)
	for index, want := range map[uint32]uint32{1: 0xf800, 2: 0x07e0, 3: 0xf81f, 4: 255, 7: 0x00c0ffee, 8: 2} {
		dispatchPublicAPI(t, runtime, "MC_grpGetContext", contextAddress, index, output)
		if got := maskedWord(t, runtime, output); got != want {
			t.Errorf("MC_grpGetContext(%d) = %#x, want %#x", index, got, want)
		}
	}
	clip, err := runtime.Heap.Allocate(16, true)
	check(t, err)
	for index, value := range []uint32{1, 2, 9, 7} {
		check(t, runtime.WriteU32(clip+uint32(index)*4, value))
	}
	set(0, clip)
	offset, err := runtime.Heap.Allocate(8, true)
	check(t, err)
	check(t, runtime.WriteU32(offset, 3))
	check(t, runtime.WriteU32(offset+4, 4))
	set(10, offset)
	if after := maskedWord(t, runtime, contextAddress+maskedGraphicsContextSize); after != 0xa5a5a5a5 {
		t.Fatalf("MC_grpSetContext wrote past the struct: %#x", after)
	}

	decoded, err := runtime.context(contextAddress)
	check(t, err)
	want := wipiGraphicsContext{
		left: 1, top: 2, right: 9, bottom: 7, clipEnabled: true,
		foreground: 0xf800, background: 0x07e0, alpha: 255,
		font: 0x00c0ffee, style: 2, offsetX: 3, offsetY: 4,
		transparentKey: true, transparentPixel: 0xf81f,
	}
	if decoded != want {
		t.Fatalf("decoded context = %+v, want %+v", decoded, want)
	}

	// MC_grpInitContext puts every optional member out of force again.
	dispatchPublicAPI(t, runtime, "MC_grpInitContext", contextAddress)
	decoded, err = runtime.context(contextAddress)
	check(t, err)
	if decoded.clipEnabled || decoded.transparentKey || decoded.alpha != 255 ||
		decoded.offsetX != 0 || decoded.offsetY != 0 || decoded.font != 0 {
		t.Fatalf("re-initialised context = %+v", decoded)
	}
}

// A context nothing has initialised, and one a state saved under the earlier
// sixty-byte spelling still holds, have no mask bit set. They draw opaque and
// unclipped in their foreground instead of vanishing behind a zero alpha.
func TestMaskedGraphicsContextWithoutMaskDrawsOpaque(t *testing.T) {
	runtime, screen, _ := newMaskedContext(t)
	earlier, err := runtime.Heap.Allocate(maskedGraphicsContextSize, true)
	check(t, err)
	for offset, value := range map[uint32]uint32{
		8: 0x7fffffff, 12: 0x7fffffff, // clip rectangle, never enabled
		20: 0x0000f800, 24: 0x0000ffff, 28: 255, // foreground, background, alpha
	} {
		check(t, runtime.WriteU32(earlier+offset, value))
	}
	dispatchPublicAPI(t, runtime, "MC_grpFillRect", screen, 1, 1, 2, 2, earlier)
	if got := screenPixel16(t, runtime, screen, 2, 2); got != 0xf800 {
		t.Fatalf("pixel filled through an earlier-spelling context = %#04x, want 0xf800", got)
	}

	blank, err := runtime.Heap.Allocate(maskedGraphicsContextSize, true)
	check(t, err)
	check(t, runtime.WriteU32(blank+0x14, 0x000007e0))
	dispatchPublicAPI(t, runtime, "MC_grpFillRect", screen, 5, 5, 2, 2, blank)
	if got := screenPixel16(t, runtime, screen, 6, 6); got != 0x07e0 {
		t.Fatalf("pixel filled through an uninitialised context = %#04x, want 0x07e0", got)
	}
}

// A title whose art is opaque over one background colour names that colour
// with MC_grpSetContext and draws with MC_grpDrawImage. The colour is skipped
// only once it has been set, only by MC_grpDrawImage, and only for that
// context: a plain framebuffer copy still moves every pixel.
func TestMaskedGraphicsContextKeysDrawImage(t *testing.T) {
	runtime, screen, contextAddress := newMaskedContext(t)
	const magenta, red, blue = uint16(0xf81f), uint16(0xf800), uint16(0x001f)

	sprite := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	sprite.SetNRGBA(0, 0, color.NRGBA{R: 0xff, B: 0xff, A: 0xff})
	sprite.SetNRGBA(1, 0, color.NRGBA{R: 0xff, A: 0xff})
	var encoded bytes.Buffer
	check(t, png.Encode(&encoded, sprite))
	source, err := runtime.Heap.Allocate(uint32(encoded.Len()), false)
	check(t, err)
	check(t, runtime.CPU.WriteMemory(source, encoded.Bytes()))
	output, err := runtime.Heap.Allocate(4, true)
	check(t, err)
	if status := dispatchPublicAPI(t, runtime, "MC_grpCreateImage",
		output, source, 0, uint32(encoded.Len())); status.Low != uint32(guest.WIPIImageDone) {
		t.Fatalf("MC_grpCreateImage returned %d", int32(status.Low))
	}
	handle := maskedWord(t, runtime, output)

	paint := func() {
		t.Helper()
		dispatchPublicAPI(t, runtime, "MC_grpInitContext", contextAddress)
		dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, 1, uint32(blue))
		dispatchPublicAPI(t, runtime, "MC_grpFillRect", screen, 0, 0, 16, 12, contextAddress)
	}
	draw := func(x, y uint32) {
		t.Helper()
		dispatchPublicAPI(t, runtime, "MC_grpDrawImage", screen, x, y, 2, 1, handle, 0, 0, contextAddress)
	}

	paint()
	draw(4, 4)
	if left, right := screenPixel16(t, runtime, screen, 4, 4), screenPixel16(t, runtime, screen, 5, 4); left != magenta || right != red {
		t.Fatalf("unkeyed draw = %#04x, %#04x; want the image's own %#04x, %#04x", left, right, magenta, red)
	}

	paint()
	dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, 3, uint32(magenta))
	draw(4, 4)
	if left, right := screenPixel16(t, runtime, screen, 4, 4), screenPixel16(t, runtime, screen, 5, 4); left != blue || right != red {
		t.Fatalf("keyed draw = %#04x, %#04x; want the background %#04x beside %#04x", left, right, blue, red)
	}

	// The same context, handed to a framebuffer copy, hides nothing.
	framebuffer := dispatchPublicAPI(t, runtime, "MC_grpGetImageFrameBuffer", handle).Low
	dispatchPublicAPI(t, runtime, "MC_grpCopyFrameBuffer", screen, 8, 8, 2, 1, framebuffer, 0, 0, contextAddress)
	if left, right := screenPixel16(t, runtime, screen, 8, 8), screenPixel16(t, runtime, screen, 9, 8); left != magenta || right != red {
		t.Fatalf("framebuffer copy = %#04x, %#04x; want %#04x, %#04x", left, right, magenta, red)
	}
}

// SKT's runtime hands a pixel operation the destination first: a title's
// procedures return their first argument when the second is the colour its
// sprites are keyed with.
func TestMaskedGraphicsContextPixelOperationOrder(t *testing.T) {
	runtime, screen, contextAddress := newMaskedContext(t)
	dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, 1, 0x00001234)
	dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, 5, 0x02000001)
	dispatchPublicAPI(t, runtime, "MC_grpSetContext", contextAddress, 6, 9)
	var callback GuestCallback
	runtime.InvokeSync = func(_ context.Context, current GuestCallback) (uint32, error) {
		callback = current
		return 0x0000beef, nil
	}
	dispatchPublicAPI(t, runtime, "MC_grpPutPixel", screen, 2, 3, contextAddress)
	if callback.Procedure != 0x02000001 || callback.Args[0] != 0 ||
		callback.Args[1] != 0x1234 || callback.Args[2] != 9 {
		t.Fatalf("pixel callback = %+v, want (destination 0, source 0x1234, parameter 9)", callback)
	}
	if got := screenPixel16(t, runtime, screen, 2, 3); got != 0xbeef {
		t.Fatalf("pixel written = %#04x, want the procedure's 0xbeef", got)
	}
}
