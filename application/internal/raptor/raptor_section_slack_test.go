package raptor

import (
	"context"
	"errors"
	"testing"

	"github.com/mirusu400/aram-core/application/internal/guest"
	ktfrt "github.com/mirusu400/aram-core/application/internal/ktf"
	"github.com/mirusu400/aram-core/cpu"
	"github.com/mirusu400/aram-core/cpu/interpreter"
	raptorloader "github.com/mirusu400/aram-core/loader/raptor"
	"github.com/mirusu400/aram-core/wipi"
)

const testSectionExec = 0x4

// The layout of the module in issue #699: a four-entry table of 34-byte
// records sits 0x2774 into a data section 0x35fc long, and the title reads
// the record its "no event" byte, 0xff, selects.
const (
	slackTestText      = uint32(0x00001000)
	slackTestData      = uint32(0x01400000)
	slackTestDataSize  = uint32(0x000035fc)
	slackTestBSS       = uint32(0x01500000)
	slackTestBSSSize   = uint32(0x0003ada4)
	slackTestTable     = slackTestData + 0x2774
	slackTestRecord    = uint32(34)
	slackTestStrayRead = slackTestTable + 0xff*slackTestRecord
)

func slackTestImage(code []byte) raptorloader.Image {
	return raptorloader.Image{Sections: []raptorloader.Section{
		{Name: ".text", Flags: testSectionAlloc | testSectionExec, Address: slackTestText, Size: uint32(len(code)), Data: code},
		{Name: ".data", Flags: testSectionAlloc, Address: slackTestData, Size: slackTestDataSize, Data: []byte{1, 2, 3, 4}},
		{Name: ".bss", Flags: testSectionAlloc, Address: slackTestBSS, Size: slackTestBSSSize},
	}}
}

// runSlackTestAccess runs one Thumb halfword access at table + index*34 the
// way the title computes it (base in r1, scaled index in r2) and stops on the
// breakpoint behind it.
func runSlackTestAccess(t *testing.T, access uint16) (uint32, cpu.Result) {
	t.Helper()
	code := []byte{
		byte(access), byte(access >> 8),
		0x00, 0xbe, // bkpt
	}
	backend := interpreter.New()
	t.Cleanup(func() { _ = backend.Close() })
	check(t, MapRaptorImage(backend, slackTestImage(code)))
	check(t, backend.WriteRegister(cpu.RegisterR1, slackTestTable))
	check(t, backend.WriteRegister(cpu.RegisterR2, 0xff*slackTestRecord))
	check(t, backend.WriteRegister(cpu.RegisterR5, 0xa5a5))
	result := backend.Run(context.Background(), slackTestText, cpu.ModeThumb, 16)
	value, err := backend.ReadRegister(cpu.RegisterR5)
	check(t, err)
	return value, result
}

// A title that indexes a table in its data with an out-of-range value reads
// what lies behind the section and, on a handset, carries on. That read has
// to come back as zero rather than stop the machine (issue #699).
func TestRaptorStrayReadBehindDataSectionReadsZero(t *testing.T) {
	if slackTestStrayRead != 0x01404952 {
		t.Fatalf("stray read address = 0x%08x, want the reported 0x01404952", slackTestStrayRead)
	}
	const loadHalfword = 0x5a55 // ldrh r5, [r2, r1]
	value, result := runSlackTestAccess(t, loadHalfword)
	if result.Err != nil || result.Reason != cpu.StopBreakpoint {
		t.Fatalf("read behind .data stopped the guest: %#v", result)
	}
	if value != 0 {
		t.Fatalf("read behind .data = 0x%x, want zero", value)
	}
}

// Only the read is known to be harmless. A store behind a section would land
// in memory no saved state carries, and a jump there has no code to run, so
// both stay the fault they were.
func TestRaptorStrayStoreAndJumpBehindSectionStillFault(t *testing.T) {
	const storeHalfword = 0x5255 // strh r5, [r2, r1]
	_, result := runSlackTestAccess(t, storeHalfword)
	if result.Err == nil || result.Reason != cpu.StopFault {
		t.Fatalf("store behind .data did not fault: %#v", result)
	}
	if !errors.Is(result.Err, cpu.ErrPermissionDenied) && !errors.Is(result.Err, cpu.ErrInvalidAddress) {
		t.Fatalf("store behind .data failed with %v, want a memory fault", result.Err)
	}

	backend := interpreter.New()
	t.Cleanup(func() { _ = backend.Close() })
	check(t, MapRaptorImage(backend, slackTestImage([]byte{0x00, 0xbe})))
	if err := backend.WriteMemory(slackTestStrayRead, []byte{1}); err == nil {
		t.Fatal("the host could write behind .data")
	}
	jump := backend.Run(context.Background(), slackTestStrayRead&^1, cpu.ModeThumb, 16)
	if jump.Err == nil || jump.Reason != cpu.StopFault {
		t.Fatalf("jump behind .data did not fault: %#v", jump)
	}
}

// The slack is bounded, ends where the next section begins, and keeps out of
// the ranges the runtime maps for itself - one of them only when a Java title
// first needs it.
func TestRaptorSectionSlackIsBoundedAndClearOfRuntimeRanges(t *testing.T) {
	image := slackTestImage([]byte{0x00, 0xbe})
	backend := interpreter.New()
	t.Cleanup(func() { _ = backend.Close() })
	check(t, MapRaptorImage(backend, image))

	var probe [1]byte
	dataMapped := slackTestData + mappedSectionSize(image, image.Sections[1])
	check(t, backend.ReadMemory(dataMapped, probe[:]))
	check(t, backend.ReadMemory(dataMapped+raptorSectionSlack-1, probe[:]))
	if err := backend.ReadMemory(dataMapped+raptorSectionSlack, probe[:]); err == nil {
		t.Fatal("memory past the slack behind .data is mapped")
	}
	bssMapped := slackTestBSS + mappedSectionSize(image, image.Sections[2])
	check(t, backend.ReadMemory(bssMapped+raptorSectionSlack-1, probe[:]))
	if err := backend.ReadMemory(bssMapped+raptorSectionSlack, probe[:]); err == nil {
		t.Fatal("memory past the slack behind .bss is mapped")
	}

	fixed := uint64(guest.DefaultStackSize) + uint64(wipi.SystemSize) +
		uint64(wipi.TrampolineSize) + uint64(guest.HeapSize)
	want := fixed
	for _, section := range image.Sections {
		want += uint64(mappedSectionSize(image, section)) + raptorSectionSlack
	}
	if got := RequiredMemory(image); got != want {
		t.Fatalf("RequiredMemory = %d, want %d with the slack counted", got, want)
	}

	// Sections that end right under another section or under a runtime range
	// get only the room that is left.
	crowded := raptorloader.Image{Sections: []raptorloader.Section{
		{Name: ".text", Flags: testSectionAlloc | testSectionExec, Address: 0x1000, Size: 0x400},
		{Name: ".near", Flags: testSectionAlloc, Address: 0x2000, Size: 0x400},
		{Name: ".system", Flags: testSectionAlloc, Address: wipi.SystemBase - 0x1000, Size: 0x400},
		{Name: ".stubs", Flags: testSectionAlloc, Address: wipi.TrampolineBase - 0x1000, Size: 0x400},
		{Name: ".host", Flags: testSectionAlloc, Address: ktfrt.HostBase - 0x1000, Size: 0x400},
		{Name: ".heap", Flags: testSectionAlloc, Address: guest.HeapBase - 0x1000, Size: 0x400},
		{Name: ".stack", Flags: testSectionAlloc, Address: guest.DefaultStackBase - 0x1000, Size: 0x400},
		{Name: ".top", Flags: testSectionAlloc, Address: 0xfffff000, Size: 0x400},
	}}
	crowdedBackend := interpreter.New()
	t.Cleanup(func() { _ = crowdedBackend.Close() })
	check(t, MapRaptorImage(crowdedBackend, crowded))
	check(t, crowdedBackend.ReadMemory(0x1fff, probe[:]))
	check(t, crowdedBackend.ReadMemory(0xffffffff, probe[:]))
	for _, mapping := range []struct {
		name          string
		address, size uint32
	}{
		{"system", wipi.SystemBase, wipi.SystemSize},
		{"trampolines", wipi.TrampolineBase, wipi.TrampolineSize},
		{"Java host-call page", ktfrt.HostBase, ktfrt.HostSize},
		{"heap", guest.HeapBase, guest.HeapSize},
		{"stack", guest.DefaultStackBase, guest.DefaultStackSize},
	} {
		check(t, crowdedBackend.ReadMemory(mapping.address-1, probe[:]))
		if err := crowdedBackend.ReadMemory(mapping.address, probe[:]); err == nil {
			t.Fatalf("section slack reaches the runtime's %s range", mapping.name)
		}
		if err := crowdedBackend.Map(mapping.address, mapping.size,
			cpu.PermissionRead|cpu.PermissionWrite); err != nil {
			t.Fatalf("the runtime can no longer map its %s range: %v", mapping.name, err)
		}
	}
	required := fixed
	for _, section := range crowded.Sections {
		wantSlack := uint32(0xc00)
		if section.Name == ".near" {
			wantSlack = raptorSectionSlack
		}
		if got := sectionSlackSize(crowded, section); got != wantSlack {
			t.Fatalf("slack behind %s = 0x%x, want 0x%x", section.Name, got, wantSlack)
		}
		required += uint64(mappedSectionSize(crowded, section)) + uint64(wantSlack)
	}
	if got := RequiredMemory(crowded); got != required {
		t.Fatalf("RequiredMemory = %d, want %d for the crowded image", got, required)
	}
}
