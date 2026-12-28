package skvm

import (
	"errors"
	"strings"
	"testing"

	shared "github.com/mirusu400/aram-core/runtime"
)

// A MIDlet that never calls System.gc must still shed its temporaries, without
// losing what only a static, or only the host, still names (issue #662).
func TestCollectIfGrownReclaimsUnreferencedObjects(t *testing.T) {
	vm, err := New(map[string][]byte{})
	check(t, err)
	vm.classes["Holder"] = &runtimeClass{
		class:  &Class{Name: "Holder", SuperName: "java/lang/Object"},
		static: map[string]Value{},
	}
	kept := vm.NewString("kept")
	vm.classes["Holder"].static["kept"] = ReferenceValue(kept)
	application := vm.NewObject("Holder", nil)
	vm.SetApplicationReference(application)
	baseline := len(vm.heap)

	for index := 0; index < autoCollectMinimumObjects/2; index++ {
		vm.NewString("temporary")
	}
	check(t, vm.CollectIfGrown())
	if len(vm.heap) != baseline+autoCollectMinimumObjects/2 {
		t.Fatalf("collected a heap of %d objects, below the threshold", len(vm.heap))
	}
	for index := 0; index < autoCollectMinimumObjects; index++ {
		vm.NewString("temporary")
	}
	check(t, vm.CollectIfGrown())
	if len(vm.heap) > baseline {
		t.Fatalf("heap holds %d objects after collection, want at most %d", len(vm.heap), baseline)
	}
	for _, reference := range []uint32{kept, application} {
		if _, ok := vm.Object(reference); !ok {
			t.Fatalf("live object %d was collected", reference)
		}
	}
}

// A handful of large arrays is one object each but megabytes of host memory.
// Counting objects alone let them pile up until 65,536 objects had gone by
// (issue #681).
func TestCollectIfGrownReclaimsLargeArraysBeforeTheObjectThreshold(t *testing.T) {
	vm, err := New(map[string][]byte{})
	check(t, err)
	vm.classes["Holder"] = &runtimeClass{
		class:  &Class{Name: "Holder", SuperName: "java/lang/Object"},
		static: map[string]Value{},
	}
	const elements = 64 << 10
	kept := vm.newArray("[I", make([]Value, elements))
	vm.classes["Holder"].static["kept"] = ReferenceValue(kept)
	baseline := len(vm.heap)

	// Below the element budget nothing is collected.
	dropped := autoCollectArrayElements/elements - 2
	for index := 0; index < dropped; index++ {
		vm.newArray("[I", make([]Value, elements))
	}
	check(t, vm.CollectIfGrown())
	if len(vm.heap) != baseline+dropped {
		t.Fatalf("collected at %d array elements, below the budget", vm.arrayElementsSinceCollect)
	}

	// Past it the arrays go, long before the heap holds 65,536 objects.
	for index := 0; index < 4; index++ {
		vm.newArray("[I", make([]Value, elements))
	}
	if len(vm.heap) >= autoCollectMinimumObjects {
		t.Fatalf("test heap of %d objects reaches the object threshold", len(vm.heap))
	}
	check(t, vm.CollectIfGrown())
	if len(vm.heap) != baseline {
		t.Fatalf("heap holds %d objects after collection, want %d", len(vm.heap), baseline)
	}
	if _, ok := vm.Object(kept); !ok {
		t.Fatal("live array was collected")
	}
	if vm.arrayElementsSinceCollect != 0 || vm.arrayCollectAt != elements {
		t.Fatalf("after collection: %d elements counted, next at %d; want 0 and %d",
			vm.arrayElementsSinceCollect, vm.arrayCollectAt, elements)
	}
}

func TestCollectIfGrownReclaimsTemporaryImageSurfaces(t *testing.T) {
	vm, err := New(nil)
	check(t, err)
	const width, height = 512, 256
	newImage := func() (uint32, shared.ServiceID) {
		value := invokeTestNative(t, vm, "javax/microedition/lcdui/Image", "createImage", "(II)Ljavax/microedition/lcdui/Image;", 0, IntValue(width), IntValue(height))
		reference := mustReference(t, value)
		state, err := vm.image(reference)
		check(t, err)
		return reference, state.surface
	}
	kept, keptSurface := newImage()
	vm.SetApplicationReference(kept)
	var dropped shared.ServiceID
	for range autoCollectNativeBytes / (width * height * 4) {
		_, dropped = newImage()
	}
	check(t, vm.CollectIfGrown())
	if vm.nativeBytesSinceCollect != 0 {
		t.Fatalf("collection left native pressure at %d bytes", vm.nativeBytesSinceCollect)
	}
	if _, err := vm.services.Graphics.Descriptor(vm.serviceOwner, dropped); !errors.Is(err, shared.ErrNotFound) {
		t.Fatalf("temporary surface: got %v, want not found", err)
	}
	_, err = vm.services.Graphics.Descriptor(vm.serviceOwner, keptSurface)
	check(t, err)
}

func TestCollectIfGrownReclaimsResourceStreams(t *testing.T) {
	vm, err := New(nil)
	check(t, err)
	const size = 1 << 20
	check(t, vm.SetResourcesChecked(map[string][]byte{"large": []byte(strings.Repeat("a", size))}))
	class := vm.NewObject("java/lang/Class", "java/lang/Object")
	name := vm.NewString("/large")
	open := func() uint32 {
		value := invokeTestNative(t, vm, "java/lang/Class", "getResourceAsStream", "(Ljava/lang/String;)Ljava/io/InputStream;", class, ReferenceValue(name))
		return mustReference(t, value)
	}
	kept := open()
	vm.SetApplicationReference(kept)
	var dropped uint32
	for range autoCollectNativeBytes / size {
		dropped = open()
	}
	check(t, vm.CollectIfGrown())
	if _, exists := vm.Object(dropped); exists {
		t.Fatal("unreachable resource stream survived collection")
	}
	value := invokeTestNative(t, vm, "java/io/InputStream", "read", "()I", kept)
	if value != IntValue('a') {
		t.Fatalf("read from live resource stream: got %v, want 'a'", value)
	}
}

func TestDecodedImagesAccountSharedSurfacesOnce(t *testing.T) {
	vm, err := New(nil)
	check(t, err)
	data := testPNG(t, 0)
	first, err := vm.newImage(data)
	check(t, err)
	vm.SetApplicationReference(first)
	bytes := vm.nativeBytesSinceCollect
	if bytes == 0 {
		t.Fatal("decoded image did not account for its surface")
	}
	_, err = vm.newImage(data)
	check(t, err)
	if vm.nativeBytesSinceCollect != bytes {
		t.Fatalf("asset cache hit accounted shared pixels again: %d → %d", bytes, vm.nativeBytesSinceCollect)
	}
	check(t, vm.collectGarbage())
	_, err = vm.newImage(data)
	check(t, err)
	if vm.nativeBytesSinceCollect != 0 {
		t.Fatal("live shared surfaces were counted again after collection")
	}
	saved, err := vm.MarshalBinary()
	check(t, err)
	check(t, vm.UnmarshalBinary(saved))
	_, err = vm.newImage(data)
	check(t, err)
	if vm.nativeBytesSinceCollect != 0 {
		t.Fatal("restored shared surfaces were counted again after a cache hit")
	}
}
