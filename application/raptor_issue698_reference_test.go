package application

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	machinecore "github.com/mirusu400/aram-core/core"
)

// 테일즈위버 이스핀편 gives every image back through module 507 ordinal 235:
// each opening screen releases its picture before the next one is built, and
// a map releases its sprites when the player leaves it. While that ordinal
// was read as MC_grpDecodeNextImage nothing was released. A few dozen map
// changes filled the runtime's image table, CreateImage answered out of
// memory, and the title reloaded each missing sprite for every object until
// its own arena overran its allocator and a memset faulted (issue #698).
//
// The opening screens are enough to see it: three of their pictures have been
// released by the time the title screen is up.
func TestRaptorIssue698OpeningScreensReleaseTheirImages(t *testing.T) {
	path, data := findAuthorizedPackage(t, "1045007289d80420f2f11808f6312e57e9d287f21da0186d57cdded92363e984")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	factory := NewFactory()
	factory.NewCPU = fastestCPUFactory()
	factory.RunBudget = DefaultHandsetRunBudget
	factory.FrameRunBudget = DefaultHandsetRunBudget
	factory.RaptorFrameRunBudget = DefaultRaptorFrameRunBudget
	created, err := factory.Create(ctx, machinecore.Source{
		Name: filepath.Base(path), Path: path,
		ReaderAt: bytes.NewReader(data), Size: int64(len(data)),
	})
	check(t, err)
	machine := created.(*Machine)
	t.Cleanup(func() { _ = machine.Close() })
	check(t, machine.Start(ctx))

	public := machine.raptor.Public
	framebuffers := len(public.Framebuffers)
	built := public.Observed["MC_grpCreateImage"]
	released := public.Observed["MC_grpDestroyImage"]
	for frame := 0; frame < 600; frame++ {
		if frame == 100 || frame == 102 {
			check(t, machine.QueueInput(machinecore.InputEvent{Control: "ok", Pressed: frame == 100}))
		}
		if err := machine.StepFrame(ctx); err != nil {
			t.Fatalf("frame %d: %v", frame, err)
		}
	}
	built = public.Observed["MC_grpCreateImage"] - built
	released = public.Observed["MC_grpDestroyImage"] - released
	if released < 3 {
		t.Fatalf("the opening screens released %d of their %d images, want at least 3", released, built)
	}
	if kept := len(public.Framebuffers) - framebuffers; kept > int(built)-int(released) {
		t.Fatalf("%d framebuffers were kept for %d images built and %d released", kept, built, released)
	}
}
