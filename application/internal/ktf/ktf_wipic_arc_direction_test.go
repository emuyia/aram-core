package ktf

import (
	"context"
	"testing"
)

// The firmware's arc routine takes the first angle as the start and adds the
// second to it for the end, after scaling both by 64; the specification counts
// both counter-clockwise from three o'clock. Counted clockwise, a quarter turn
// from zero filled the quarter below the centre instead of the one above it.
func TestKTFWIPICArcAnglesRunCounterClockwise(t *testing.T) {
	const (
		side  = 16
		paint = uint16(0xf800)
	)
	quarters := []struct {
		name string
		x, y int
	}{
		{"upper right", 12, 3},
		{"upper left", 3, 3},
		{"lower left", 3, 12},
		{"lower right", 12, 12},
	}
	for _, testCase := range []struct {
		name         string
		start, sweep int32
		painted      string
	}{
		{"a quarter turn from three o'clock", 0, 90, "upper right"},
		{"a quarter turn from twelve o'clock", 90, 90, "upper left"},
		{"a quarter turn from nine o'clock", 180, 90, "lower left"},
		{"a quarter turn from six o'clock", 270, 90, "lower right"},
		{"a quarter turn backwards from three o'clock", 0, -90, "lower right"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			runtime := newScratchKTFRuntime(t)
			framebufferHandle, err := runtime.createWIPICFramebuffer(side, side, false)
			check(t, err)
			graphicsContext := heapAlloc(t, runtime, 60, true)
			contextWords := make([]uint32, 15)
			contextWords[5] = uint32(paint)
			check(t, runtime.writeWords(graphicsContext, contextWords))
			setKTFWIPICCallArguments(t, runtime, []uint32{
				framebufferHandle, 0, 0, side, side,
				uint32(testCase.start), uint32(testCase.sweep), graphicsContext,
			})
			if _, err := ktfWIPICGraphicsFillArc(context.Background(), runtime); err != nil {
				t.Fatal(err)
			}
			for _, quarter := range quarters {
				want := uint16(0)
				if quarter.name == testCase.painted {
					want = paint
				}
				if got := readKTFWIPICPixel(t, runtime, framebufferHandle, quarter.x, quarter.y); got != want {
					t.Errorf("%s quarter = %04x, want %04x", quarter.name, got, want)
				}
			}
		})
	}
}
