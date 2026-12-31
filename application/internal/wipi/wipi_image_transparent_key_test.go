package wipi

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
)

// A font sheet is an opaque glyph colour over a background that only the
// palette's alpha marks as transparent. A title that composes its own text
// reads the image framebuffer and skips the runtime's transparent pixel, so
// that value has to be there for exactly the transparent source pixels.
func TestCreateImageKeysTransparentPixels(t *testing.T) {
	sheet := image.NewPaletted(image.Rect(0, 0, 3, 1), color.Palette{
		color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
		color.NRGBA{G: 0x20, B: 0x08},
		color.NRGBA{R: 0xff, A: 0xff},
	})
	copy(sheet.Pix, []byte{0, 1, 2})
	var encoded bytes.Buffer
	check(t, png.Encode(&encoded, sheet))

	const key = uint32(0xfff7)
	decode := func(keyed bool) [3]uint16 {
		runtime := newPublicRuntime(t)
		runtime.framebufferBits = 16
		runtime.KeyTransparentImagePixels = keyed
		runtime.TransparentImagePixel = key
		source, err := runtime.Heap.Allocate(uint32(encoded.Len()), false)
		check(t, err)
		check(t, runtime.CPU.WriteMemory(source, encoded.Bytes()))
		output, err := runtime.Heap.Allocate(4, true)
		check(t, err)
		status := dispatchPublicAPI(t, runtime, "MC_grpCreateImage", output, source, 0, uint32(encoded.Len()))
		if status.Low != uint32(guest.WIPIImageDone) {
			t.Fatalf("create image returned %d", int32(status.Low))
		}
		handle, err := runtime.ReadU32(output)
		check(t, err)
		framebuffer := runtime.Framebuffers[dispatchPublicAPI(t, runtime, "MC_grpGetImageFrameBuffer", handle).Low]
		var raw [6]byte
		check(t, runtime.CPU.ReadMemory(framebuffer.Pixels, raw[:]))
		var pixels [3]uint16
		for index := range pixels {
			pixels[index] = binary.LittleEndian.Uint16(raw[index*2:])
		}
		return pixels
	}

	if got, want := decode(true), [3]uint16{0xffff, uint16(key), 0xf800}; got != want {
		t.Fatalf("keyed image pixels = %04x, want %04x", got, want)
	}
	// Without the key the transparent pixel keeps the colour the source hid
	// there, which is what every other runtime's titles were decoded with.
	if got, want := decode(false), [3]uint16{0xffff, 0x0101, 0xf800}; got != want {
		t.Fatalf("unkeyed image pixels = %04x, want %04x", got, want)
	}
}
