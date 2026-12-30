package gvmhost

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

var presentationOrientations = []struct {
	name        string
	orientation DisplayOrientation
}{
	{"default", DisplayOrientationDefault},
	{"alternate", DisplayOrientationAlternate},
}

func TestDisplayAdapterReusesUnchangedPresentation(t *testing.T) {
	for _, test := range presentationOrientations {
		t.Run(test.name, func(t *testing.T) {
			publisher := new(frameCollector)
			display := newTestDisplay(t, 3, 2, test.orientation, testPalette{failSelector: -1}, publisher)
			present := func() image.Image {
				t.Helper()
				if err := display.PresentGVMDisplay(); err != nil {
					t.Fatal(err)
				}
				return publisher.frames[len(publisher.frames)-1]
			}
			if err := display.FillGVMDisplay(0x49); err != nil {
				t.Fatal(err)
			}
			first := present()
			if err := display.FillGVMDisplay(0x49); err != nil {
				t.Fatal(err)
			}
			if next := present(); next != first || len(publisher.frames) != 2 {
				t.Fatal("identical guest present did not republish the original frame")
			}

			state := display.Snapshot()
			state.Auxiliary[0] = 0x92
			if err := display.Restore(state); err != nil {
				t.Fatal(err)
			}
			if next := present(); next != first {
				t.Fatal("restoring only the auxiliary buffer changed the presentation")
			}

			state.Drawing[0] = 0x92
			if err := display.Restore(state); err != nil {
				t.Fatal(err)
			}
			changed := present()
			if changed == first {
				t.Fatal("restoring new drawing pixels reused the old frame")
			}
			bounds := image.Rect(0, 0, 3, 2)
			point := image.Point{}
			before, after := color.RGBA{R: 0x49, A: 255}, color.RGBA{R: 0x92, A: 255}
			if test.orientation == DisplayOrientationAlternate {
				bounds = image.Rect(0, 0, 2, 3)
				point = image.Pt(0, 2)
				before = color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 255}
				after = color.RGBA{R: 0xc0, G: 0xc0, B: 0xc0, A: 255}
			}
			want := image.NewRGBA(bounds)
			draw.Draw(want, bounds, image.NewUniform(before), image.Point{}, draw.Src)
			checkPresentationPixels(t, first, want)
			want.SetRGBA(point.X, point.Y, after)
			checkPresentationPixels(t, changed, want)
		})
	}
}

func checkPresentationPixels(t *testing.T, frame image.Image, want *image.RGBA) {
	t.Helper()
	if frame.Bounds() != want.Bounds() {
		t.Fatalf("presentation bounds = %v, want %v", frame.Bounds(), want.Bounds())
	}
	got := image.NewRGBA(want.Bounds())
	draw.Draw(got, got.Bounds(), frame, frame.Bounds().Min, draw.Src)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("presentation pixels = %x, want %x", got.Pix, want.Pix)
	}
}

type mutablePresentationPalette struct {
	testPalette
	zero color.RGBA
}

func (p *mutablePresentationPalette) Color(index byte) color.RGBA {
	if index == 0 {
		return p.zero
	}
	return p.testPalette.Color(index)
}

func TestDisplayAdapterPresentationReflectsPaletteColorChange(t *testing.T) {
	palette := &mutablePresentationPalette{testPalette: testPalette{failSelector: -1}}
	publisher := new(frameCollector)
	display := newTestDisplay(t, 1, 1, DisplayOrientationDefault, palette, publisher)
	if err := display.PresentGVMDisplay(); err != nil {
		t.Fatal(err)
	}
	palette.zero = color.RGBA{R: 32, A: 128}
	if err := display.PresentGVMDisplay(); err != nil {
		t.Fatal(err)
	}
	if got := publisher.frames[0].At(0, 0); got != (color.RGBA{}) {
		t.Fatalf("original pixel = %#v, want transparent black", got)
	}
	want := image.NewRGBA(image.Rect(0, 0, 1, 1))
	want.SetRGBA(0, 0, palette.zero)
	checkPresentationPixels(t, publisher.frames[1], want)
}

type latestFramePublisher struct{ latest image.Image }

func (p *latestFramePublisher) PublishGVMFrame(frame image.Image) error {
	p.latest = frame
	return nil
}

func TestDisplayAdapterUnchangedPresentationDoesNotAllocate(t *testing.T) {
	for _, test := range presentationOrientations {
		t.Run(test.name, func(t *testing.T) {
			display := newTestDisplay(t, 128, 160, test.orientation, SKTCompatibilityPalette{}, new(latestFramePublisher))
			allocations := testing.AllocsPerRun(50, func() {
				if err := display.PresentGVMDisplay(); err != nil {
					t.Fatal(err)
				}
			})
			if allocations != 0 {
				t.Fatalf("unchanged presentation allocated %g times, want 0", allocations)
			}
		})
	}
}

func BenchmarkDisplayAdapterPresent(b *testing.B) {
	for _, test := range presentationOrientations {
		b.Run(test.name, func(b *testing.B) {
			for _, changed := range []bool{false, true} {
				name := "unchanged"
				if changed {
					name = "changed"
				}
				b.Run(name, func(b *testing.B) {
					display, err := NewDisplayAdapter(DisplayConfig{
						Width: 128, Height: 160, Orientation: test.orientation,
						InitialMapping: 3, Palette: SKTCompatibilityPalette{}, Publisher: new(latestFramePublisher),
					})
					if err != nil {
						b.Fatal(err)
					}
					b.ReportAllocs()
					selector := int16(0)
					for b.Loop() {
						if changed {
							selector = 1 - selector
							if err := display.DrawGVMPoint(0, 0, selector); err != nil {
								b.Fatal(err)
							}
						}
						if err := display.PresentGVMDisplay(); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
