package skvm

import (
	"errors"
	"testing"

	shared "github.com/mirusu400/aram-core/runtime"
)

func TestSKVMCollectsUnusedGraphics2DAliases(t *testing.T) {
	vm, err := New(nil)
	check(t, err)
	const graphics2DClass = "com/skt/m/Graphics2D"
	newAlias := func(graphics uint32) uint32 {
		return mustReference(t, invokeTestNative(t, vm, graphics2DClass, "getGraphics2D",
			"(Ljavax/microedition/lcdui/Graphics;)Lcom/skt/m/Graphics2D;", 0, ReferenceValue(graphics)))
	}
	screen := vm.ScreenGraphics()
	kept := newAlias(screen)
	vm.SetApplicationReference(kept)
	check(t, vm.collectGarbage())
	baseline := len(vm.heap)
	for range 4 {
		for range 64 {
			newAlias(screen)
		}
		check(t, vm.collectGarbage())
		if got := len(vm.heap); got != baseline {
			t.Fatalf("heap after collection = %d objects, want %d", got, baseline)
		}
	}
	graphics, err := vm.graphics(screen)
	check(t, err)
	alias, err := vm.graphics(kept)
	check(t, err)
	if alias != graphics {
		t.Fatal("live aliases lost their shared drawing state")
	}

	const imageClass = "javax/microedition/lcdui/Image"
	image := mustReference(t, invokeTestNative(t, vm, imageClass, "createImage", "(II)L"+imageClass+";", 0, IntValue(2), IntValue(2)))
	base := mustReference(t, invokeTestNative(t, vm, imageClass, "getGraphics", "()Ljavax/microedition/lcdui/Graphics;", image))
	aliasReference := newAlias(base)
	vm.SetApplicationReference(aliasReference)
	check(t, vm.collectGarbage())
	if _, live := vm.Object(base); live {
		t.Fatal("Graphics2D kept an unused Graphics wrapper alive")
	}
	state, err := vm.image(image)
	check(t, err)
	invokeTestNative(t, vm, graphics2DClass, "setPixel", "(III)V", aliasReference, IntValue(0), IntValue(0), IntValue(0x123456))
	pixel, err := vm.services.Graphics.Pixel(vm.serviceOwner, state.surface, 0, 0)
	check(t, err)
	if pixel != (shared.Color{R: 0x12, G: 0x34, B: 0x56, A: 0xff}) {
		t.Fatalf("pixel drawn through the surviving alias = %+v", pixel)
	}
}

func TestSKVMGraphicsKeepsOnlyOneCachedKWISImage(t *testing.T) {
	for _, version := range []string{"linked", "legacy"} {
		t.Run(version, func(t *testing.T) {
			vm, err := New(nil)
			check(t, err)
			const imageClass = "org/kwis/msp/lcdui/Image"
			const graphicsClass = "org/kwis/msp/lcdui/Graphics"
			check(t, vm.SetResourcesChecked(map[string][]byte{"shared.png": testPNG(t, 1)}))
			name := ReferenceValue(vm.NewString("/shared.png"))
			vm.RegisterStaticField("Probe", "name", "Ljava/lang/String;", name)
			newImage := func() uint32 {
				return mustReference(t, invokeTestNative(t, vm, imageClass, "createImage", "(Ljava/lang/String;)L"+imageClass+";", 0, name))
			}
			first := newImage()
			origin := newImage()
			graphics := mustReference(t, invokeTestNative(t, vm, imageClass, "getGraphics", "()L"+graphicsClass+";", origin))
			state, err := vm.graphics(graphics)
			check(t, err)
			wantOwner, wantDiscard := origin, first
			if version == "legacy" {
				// A snapshot written before graphics owned an Image carries zero
				// in the native Reference field, even for an offscreen surface.
				state.image = 0
				wantOwner, wantDiscard = first, origin
			}
			snapshot, err := vm.MarshalBinary()
			check(t, err)
			check(t, vm.UnmarshalBinary(snapshot))
			vm.SetApplicationReference(graphics)
			check(t, vm.collectGarbage())
			if _, live := vm.Object(wantDiscard); live {
				t.Fatalf("graphics retained unrelated image %d", wantDiscard)
			}
			owner, err := vm.image(wantOwner)
			check(t, err)
			baseline := len(vm.heap)
			for range 4 {
				for range 64 {
					newImage()
				}
				check(t, vm.collectGarbage())
				if got := len(vm.heap); got != baseline {
					t.Fatalf("heap after collection = %d objects, want %d", got, baseline)
				}
			}
			surface, asset := owner.surface, owner.asset
			_, err = vm.services.Graphics.Descriptor(vm.serviceOwner, surface)
			check(t, err)
			vm.SetApplicationReference(0)
			check(t, vm.collectGarbage())
			if _, err := vm.services.Graphics.Descriptor(vm.serviceOwner, surface); !errors.Is(err, shared.ErrNotFound) {
				t.Fatalf("released image surface returned %v, want not found", err)
			}
			if _, err := vm.services.Assets.Info(vm.serviceOwner, asset); !errors.Is(err, shared.ErrNotFound) {
				t.Fatalf("released image asset returned %v, want not found", err)
			}
		})
	}
}
