package wipi

import "testing"

// MC_grpDrawArc and MC_grpFillArc take a start angle and the angle the arc
// covers from there. The specification puts zero at three o'clock and counts
// a positive angle counter-clockwise, a negative one clockwise. The runtime
// counted the other way, which is the same arc mirrored top to bottom: a full
// circle looked no different, and anything less came out upside down. 지크2
// rounds a rectangle with four quarter arcs, (90, 90) in the top left corner,
// (180, 90) in the bottom left, (0, 90) in the top right and (270, 90) in the
// bottom right; each curved into the box instead of around it.
func TestWIPIRuntimeArcAnglesRunCounterClockwise(t *testing.T) {
	const (
		side  = 16
		paint = uint32(0x00a1b2c3)
	)
	// One point well inside each quarter of the circle.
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
		{"a quarter turn backwards from twelve o'clock", 90, -90, "upper right"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			runtime := newPublicRuntime(t)
			framebuffer := dispatchPublicAPI(
				t, runtime, "MC_grpCreateOffScreenFrameBuffer", side, side,
			).Low
			context, err := runtime.Heap.Allocate(60, true)
			check(t, err)
			dispatchPublicAPI(t, runtime, "MC_grpInitContext", context)
			dispatchPublicAPI(t, runtime, "MC_grpSetContext", context, 1, paint)
			dispatchPublicAPI(
				t, runtime, "MC_grpFillArc",
				framebuffer, 0, 0, side, side,
				uint32(testCase.start), uint32(testCase.sweep), context,
			)
			pixels := runtime.Framebuffers[framebuffer].Pixels
			for _, quarter := range quarters {
				want := uint32(0)
				if quarter.name == testCase.painted {
					want = paint
				}
				got, err := runtime.ReadU32(pixels + uint32(quarter.y*side+quarter.x)*4)
				check(t, err)
				if got != want {
					t.Errorf("%s quarter = 0x%08x, want 0x%08x", quarter.name, got, want)
				}
			}
		})
	}
}
