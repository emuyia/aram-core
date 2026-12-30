package daf_test

import (
	"os"
	"testing"

	"github.com/mirusu400/aram-core/loader/daf"
)

// TestReferencePackage validates an authorized SKT native WIPI-C package
// without making proprietary application bytes part of the repository.
func TestReferencePackage(t *testing.T) {
	path := os.Getenv("ARAM_DAF_REFERENCE")
	if path == "" {
		t.Skip("ARAM_DAF_REFERENCE is not configured")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := daf.Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkg.Image.Text) == 0 || len(pkg.Image.Data) == 0 || pkg.Image.BSSSize == 0 {
		t.Fatalf("incomplete image: text=%d data=%d bss=%d",
			len(pkg.Image.Text), len(pkg.Image.Data), pkg.Image.BSSSize)
	}
	t.Logf("%s: text=%d data=%d bss=%d relocations=%d resources=%d",
		pkg.DAFName,
		len(pkg.Image.Text),
		len(pkg.Image.Data),
		pkg.Image.BSSSize,
		len(pkg.Image.TextRelocations)+len(pkg.Image.DataRelocations),
		len(pkg.Image.Resources),
	)
}
