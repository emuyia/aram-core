package application

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	machinecore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-core/loader"
)

// TestCletReferencePackageRuns validates an authorized SKT native WIPI-C
// package through the product loading path without checking proprietary bytes
// into the repository.
func TestCletReferencePackageRuns(t *testing.T) {
	path := os.Getenv("ARAM_DAF_REFERENCE")
	if path == "" {
		t.Skip("ARAM_DAF_REFERENCE is not configured")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	machine, err := NewFactory().Create(context.Background(), machinecore.Source{
		Name:     filepath.Base(path),
		ReaderAt: bytes.NewReader(data),
		Size:     int64(len(data)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = machine.Close() })
	loaded, ok := machine.(*Machine)
	if !ok {
		t.Fatalf("machine type = %T", machine)
	}
	if info := loaded.ImageInfo(); info.SourceKind != loader.KindDAF ||
		info.TextSize == 0 || info.BSSSize == 0 {
		t.Fatalf("image info = %+v", info)
	}
	historyBackend, ok := loaded.cpu.(interface {
		SetPCHistoryLimit(uint32) error
		PCHistory() []uint32
	})
	if !ok {
		t.Fatalf("CPU backend %T has no PC history", loaded.cpu)
	}
	if err := historyBackend.SetPCHistoryLimit(4096); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Start(context.Background()); err != nil {
		history := historyBackend.PCHistory()
		if len(history) > 128 {
			history = history[len(history)-128:]
		}
		registers := make([]uint32, 17)
		for register := range registers {
			registers[register], _ = loaded.cpu.ReadRegister(uint32(register))
		}
		t.Fatalf("start: %v; result=%+v registers=%08x history=%08x",
			err, loaded.LastResult(), registers, history)
	}
	for frame := range 512 {
		if err := loaded.StepFrame(context.Background()); err != nil {
			history := historyBackend.PCHistory()
			if len(history) > 128 {
				history = history[len(history)-128:]
			}
			registers := make([]uint32, 17)
			for register := range registers {
				registers[register], _ = loaded.cpu.ReadRegister(uint32(register))
			}
			stack := make([]byte, 64)
			_ = loaded.cpu.ReadMemory(registers[13], stack)
			var sourceCell [4]byte
			_ = loaded.cpu.ReadMemory(registers[4], sourceCell[:])
			sourcePointer := binary.LittleEndian.Uint32(sourceCell[:])
			source := make([]byte, 64)
			_ = loaded.cpu.ReadMemory(sourcePointer, source)
			t.Fatalf("frame %d: %v; result=%+v registers=%08x history=%08x unimplemented=%v stack=%x source-id=%#x source-size=%d source-request=%d source-pointer=%#x source=%x",
				frame, err, loaded.LastResult(), registers, history,
				loaded.WIPIUnimplementedAPIs(), stack, registers[4],
				loaded.wipi.Heap.Allocations[registers[4]],
				loaded.wipi.Heap.Root().CRequestSizes[registers[4]],
				sourcePointer, source)
		}
	}
	nonBlack := 0
	for offset := 0; offset+3 < len(loaded.frame.Pix); offset += 4 {
		if loaded.frame.Pix[offset] != 0 || loaded.frame.Pix[offset+1] != 0 ||
			loaded.frame.Pix[offset+2] != 0 {
			nonBlack++
		}
	}
	if loaded.wipi.Stats.PresentCount == 0 || nonBlack == 0 {
		t.Fatalf("blank output: presents=%d non-black=%d",
			loaded.wipi.Stats.PresentCount, nonBlack)
	}
	if names := loaded.WIPIUnimplementedAPIs(); len(names) != 0 {
		t.Fatalf("unimplemented APIs: %v", names)
	}
	t.Logf("state=%s presents=%d non-black=%d",
		loaded.State(), loaded.wipi.Stats.PresentCount, nonBlack)
}
