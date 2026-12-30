package application

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	machinecore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-core/loader"
)

// TestCletReferencePackageLoads validates an authorized SKT native WIPI-C
// package through the product loading path without checking proprietary bytes
// into the repository.
func TestCletReferencePackageLoads(t *testing.T) {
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
}
