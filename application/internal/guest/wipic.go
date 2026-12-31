package guest

import (
	"sort"

	shared "github.com/mirusu400/aram-core/runtime"
)

// WIPIReturn carries a WIPI-C native call's primary and secondary return
// words back to the guest.
type WIPIReturn struct {
	Low  uint32
	High uint32
}

const (
	WIPIShortBuffer    = int32(-2)
	WIPINoEntry        = int32(-4)
	WIPIExists         = int32(-6)
	WIPIInvalid        = int32(-8)
	WIPINoMemory       = int32(-12)
	WIPIBadFormat      = int32(-20)
	WIPIImageDone      = int32(1)
	WIPIImageFrameDone = int32(0)

	// WIPI media callback values are an event ABI, not the internal playback
	// state enum. Keep these names at the adapter boundary so the two cannot be
	// accidentally interchanged again.
	WIPIMediaError  = int32(-1)
	WIPIMediaEnd    = int32(1)
	WIPIMediaStart  = int32(2)
	WIPIMediaStop   = int32(3)
	WIPIMediaPause  = int32(4)
	WIPIMediaResume = int32(5)
	WIPIMediaRecord = int32(6)
	WIPIMediaFull   = int32(7)
)

func WIPIReturnCode(code int32) uint32 {
	return uint32(code)
}

func Abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func SortedStringKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func SortedUint32Keys[V any](values map[uint32]V) []uint32 {
	keys := make([]uint32, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// Font packs an MC_grpGetFont request into the handle the text calls take.
func Font(face, size, style uint32) uint32 {
	return face&0xe0 | style<<8 | size&0x1f
}

func FontHeight(font uint32) int {
	switch font & 0x1f {
	case 8:
		return 10
	case 16:
		return 18
	default:
		return 14
	}
}

// PointInWIPIArc reports whether the point (dx, dy) from an arc's centre, in
// screen coordinates with y growing downward, lies between the two angles
// MC_grpDrawArc and MC_grpFillArc take. The arc starts at start and covers
// sweep degrees from there. Zero is three o'clock and a positive sweep runs
// counter-clockwise, a negative one clockwise.
//
// The WIPI specification says both in those words. That the second angle is
// an extent and not an end is also what the SPH-W8300 does with it: its arc
// routine scales both angles by 64 and adds the second to the first. The
// direction shows in the titles. 지크2 rounds a rectangle's corners with
// (90, 90) in the top left, (180, 90) in the bottom left, (0, 90) in the top
// right and (270, 90) in the bottom right.
//
// The shared predicate counts clockwise, which on a screen is the same arc
// mirrored top to bottom, so it is asked about the mirrored point.
func PointInWIPIArc(dx, dy, start, sweep int) bool {
	return shared.PointInArc(int64(dx), -int64(dy), int32(start), int32(sweep))
}

const MaxStateContext = 1 << 20
