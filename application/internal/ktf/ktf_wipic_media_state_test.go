package ktf

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/mirusu400/aram-core/application/internal/guest"
	shared "github.com/mirusu400/aram-core/runtime"
)

func newKTFTestCallbackWave(t *testing.T, r *Runtime) uint32 {
	t.Helper()
	mediaType, err := r.allocateBytes([]byte("audio/wav"), true)
	check(t, err)
	wave := shortKTFWave()
	setKTFWIPICCallArguments(t, r, []uint32{mediaType, uint32(len(wave)), 0x001139c9})
	handle, err := ktfWIPICMediaCreate(context.Background(), r)
	check(t, err)
	if handle == 0 || putKTFTestMediaData(t, r, handle, wave) != uint32(len(wave)) {
		t.Fatal("could not prepare a clip with a callback")
	}
	return handle
}

func TestKTFWIPICMediaCallbackLimitPreservesCommandsAndSave(t *testing.T) {
	r := newTestRuntime(t)
	ctx := context.Background()
	handle := newKTFTestCallbackWave(t, r)
	setKTFWIPICCallArguments(t, r, []uint32{handle, 1})
	if result, err := ktfWIPICMediaPlay(ctx, r); result != 0 || err != nil {
		t.Fatalf("play = %d, %v", int32(result), err)
	}
	for index := 1; index < maxKTFMediaCallbacks; index++ {
		setKTFWIPICCallArguments(t, r, []uint32{handle})
		command := ktfWIPICMediaResume
		if index%2 != 0 {
			command = ktfWIPICMediaPause
		}
		if result, err := command(ctx, r); result != 0 || err != nil {
			t.Fatalf("command %d = %d, %v", index, int32(result), err)
		}
	}
	if result, err := ktfWIPICMediaResume(ctx, r); result != ktfWIPICError || err != nil {
		t.Fatalf("resume with a full callback queue = %d, %v", int32(result), err)
	}
	clip := r.wipicMediaClips[handle]
	info, err := r.Services.Media.Info(r.ServiceOwner, r.wipicMediaServices[handle])
	check(t, err)
	if clip.state != 2 || info.State != shared.ClipPaused || len(r.pendingMediaCallbacks) != maxKTFMediaCallbacks {
		t.Fatalf("backpressure changed clip state or queue: %d, %v, %d", clip.state, info.State, len(r.pendingMediaCallbacks))
	}
	state, _ := saveKTFTestState(t, r)
	restoreKTFTestState(t, r, state)
	for index, pending := range r.pendingMediaCallbacks {
		want := guest.WIPIMediaResume
		switch {
		case index == 0:
			want = guest.WIPIMediaStart
		case index%2 != 0:
			want = guest.WIPIMediaPause
		}
		if pending.handle != handle || pending.event != want {
			t.Fatalf("restored callback %d = %+v, want handle %#x and event %d", index, pending, handle, want)
		}
	}
	r.pendingMediaCallbacks = append(r.pendingMediaCallbacks, ktfPendingMediaCallback{handle: handle})
	var buffer bytes.Buffer
	if err := WriteState(r, r.CPU, true, guest.NewStateWriter(&buffer)); err == nil || buffer.Len() != 0 {
		t.Fatalf("save beyond the callback limit = %v, wrote %d bytes", err, buffer.Len())
	}
}

func TestKTFWIPICMediaCompletionWaitsForCallbackRoom(t *testing.T) {
	r := newTestRuntime(t)
	handle := newKTFTestCallbackWave(t, r)
	setKTFWIPICCallArguments(t, r, []uint32{handle, 0})
	if result, err := ktfWIPICMediaPlay(context.Background(), r); result != 0 || err != nil {
		t.Fatalf("play = %d, %v", int32(result), err)
	}
	for len(r.pendingMediaCallbacks) < maxKTFMediaCallbacks {
		r.pendingMediaCallbacks = append(r.pendingMediaCallbacks, ktfPendingMediaCallback{handle: handle, event: guest.WIPIMediaPause})
	}
	check(t, r.Services.Advance(r.ServiceOwner, 100*time.Millisecond))
	check(t, r.DrainServiceEvents(r.Services.Clock.Monotonic()))
	if event, ok := r.Services.Events.Peek(); !ok || event.Kind != shared.EventAudioComplete || r.wipicMediaClips[handle].endedUnstopped {
		t.Fatalf("full callback queue consumed the completion: %+v, present %v", event, ok)
	}
	check(t, r.activateDueWIPICTimers())
	tail := r.pendingMediaCallbacks[len(r.pendingMediaCallbacks)-1]
	if r.Services.Events.Len() != 0 || len(r.pendingMediaCallbacks) != maxKTFMediaCallbacks ||
		tail.handle != handle || tail.event != guest.WIPIMediaEnd || !r.wipicMediaClips[handle].endedUnstopped {
		t.Fatalf("completion was not queued in the newly available slot: %+v", tail)
	}
}

func saveKTFTestState(t *testing.T, r *Runtime) ([]byte, uint32) {
	t.Helper()
	var buffer bytes.Buffer
	check(t, WriteState(r, r.CPU, true, guest.NewStateWriter(&buffer)))
	header := guest.StateDecoder{Reader: bytes.NewReader(buffer.Bytes())}
	header.U8()
	header.Reserved(3)
	schema := header.U32()
	check(t, header.Err)
	return buffer.Bytes(), schema
}

func restoreKTFTestState(t *testing.T, r *Runtime, state []byte) {
	t.Helper()
	decoder := guest.StateDecoder{Reader: bytes.NewReader(state)}
	saved, err := ParseState(r, &decoder)
	check(t, err)
	started := false
	check(t, RestoreState(r, r.CPU, saved, &started))
}

// A native media clip the title holds a handle to is still a clip after a
// state is loaded. The tables were not saved, so every MC_mda* call on a
// restored handle answered invalid and the title stayed silent (issue #667).
func TestKTFWIPICMediaClipsSurviveSaveRestore(t *testing.T) {
	r := newTestRuntime(t)
	handle := newKTFTestMediaClip(t, r, 4096)
	clip := r.wipicMediaClips[handle]
	clip.callback, clip.volume, clip.state = 0x1234, 37, 2
	clip.repeat, clip.endedUnstopped = true, true
	clip.data = []byte{1, 2, 3, 4, 5}
	service := r.wipicMediaServices[handle]
	r.pendingMediaCallbacks = []ktfPendingMediaCallback{{handle: handle, event: -3}}
	r.terminationRequested = true

	state, schema := saveKTFTestState(t, r)
	if schema != ktfStateSchemaV23 {
		t.Fatalf("a state with a native clip was written as schema %d", schema)
	}

	// The timeline being abandoned: the clip is gone and another one exists.
	delete(r.wipicMediaClips, handle)
	delete(r.wipicMediaServices, handle)
	r.wipicMediaClips[0x7777] = &ktfWIPICMediaClip{}
	r.wipicMediaServices[0x7777] = 99
	r.pendingMediaCallbacks, r.terminationRequested = nil, false

	restoreKTFTestState(t, r, state)
	got := r.wipicMediaClips[handle]
	if len(r.wipicMediaClips) != 1 || len(r.wipicMediaServices) != 1 || got == nil {
		t.Fatalf("restored %d clips and %d services", len(r.wipicMediaClips), len(r.wipicMediaServices))
	}
	if got.mediaType != clip.mediaType || got.capacity != 4096 || got.callback != 0x1234 ||
		got.volume != 37 || got.state != 2 || !got.repeat || got.rewindPending ||
		!got.endedUnstopped || !bytes.Equal(got.data, []byte{1, 2, 3, 4, 5}) {
		t.Fatalf("restored clip = %+v", *got)
	}
	if r.wipicMediaServices[handle] != service ||
		r.Services.Registry.Validate(service, r.ServiceOwner, shared.KindClip) != nil {
		t.Fatalf("restored clip service %d is not the saved clip %d", r.wipicMediaServices[handle], service)
	}
	if len(r.pendingMediaCallbacks) != 1 || r.pendingMediaCallbacks[0].handle != handle ||
		r.pendingMediaCallbacks[0].event != -3 || !r.terminationRequested {
		t.Fatalf("restored callbacks = %+v, terminating = %t", r.pendingMediaCallbacks, r.terminationRequested)
	}
}

// A runtime with no native clip writes the schema older releases read, and a
// state of that schema loads: it empties the tables instead of leaving the
// abandoned timeline's entries behind.
func TestKTFStateWithoutMediaClipsStaysOnTheOlderSchema(t *testing.T) {
	r := newTestRuntime(t)
	state, schema := saveKTFTestState(t, r)
	if schema >= ktfStateSchemaV23 {
		t.Fatalf("a state without native clips was written as schema %d", schema)
	}

	r.wipicMediaClips[0x7777] = &ktfWIPICMediaClip{}
	r.wipicMediaServices[0x7777] = 99
	r.pendingMediaCallbacks = []ktfPendingMediaCallback{{handle: 0x7777, event: 1}}
	r.terminationRequested = true

	restoreKTFTestState(t, r, state)
	if len(r.wipicMediaClips) != 0 || len(r.wipicMediaServices) != 0 ||
		len(r.pendingMediaCallbacks) != 0 || r.terminationRequested {
		t.Fatalf("an older state left %d clips, %d services, %d callbacks, terminating = %t",
			len(r.wipicMediaClips), len(r.wipicMediaServices), len(r.pendingMediaCallbacks), r.terminationRequested)
	}
}

// A saved clip whose service is not a clip of this owner is refused.
func TestKTFMediaStateRejectsAClipWithoutItsService(t *testing.T) {
	r := newTestRuntime(t)
	handle := newKTFTestMediaClip(t, r, 4096)
	r.wipicMediaServices[handle] = 0x7fff_0000_0001
	state, _ := saveKTFTestState(t, r)
	decoder := guest.StateDecoder{Reader: bytes.NewReader(state)}
	if _, err := ParseState(r, &decoder); err == nil {
		t.Fatal("a clip mapped to a service that is not a clip was accepted")
	}
}
