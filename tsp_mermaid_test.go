//go:build !gorexserver

package main

import (
	"image/color"
	"math"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Diagrams as agents write them are drawn whole: laid out, drawn as an
// SVG, and shown from top to bottom, however tall. boot-flow is taller
// than one picture MyGo makes, which once showed as an empty figure.
func TestMermaidDiagramsDraw(t *testing.T) {
	for _, d := range []struct{ file, kind string }{
		{"boot-flow.mmd", "flowchart-v2"},
		{"boot-sequence.mmd", "sequence"},
	} {
		t.Run(d.file, func(t *testing.T) {
			src, err := os.ReadFile("testdata/mermaid/" + d.file)
			if err != nil {
				t.Fatal(err)
			}
			kind, pic, w, h, err := renderMermaid(string(src), "dark")
			if err != nil {
				t.Fatal(err)
			}
			if kind != d.kind {
				t.Errorf("kind %q, want %q", kind, d.kind)
			}
			if _, ok := pic.(*ui.SVG); !ok {
				t.Errorf("drawn as a %T, not as its SVG", pic)
			}
			view := func(c *ui.Context) {
				ui.Column(c).Fill().Background(ui.RGB(255, 255, 255)).AlignItems(ui.Start).Children(func() {
					ui.Image(c, pic).Size(w, h).Label("diagram")
				})
			}
			tt := ui.NewTester(view, int(math.Ceil(float64(w))), int(math.Ceil(float64(h))))
			img := tt.Image()
			r, ok := tt.Find("diagram")
			if !ok {
				t.Fatal("no diagram")
			}
			// Every eighth of the diagram, top to bottom, draws something.
			const bands = 8
			white := color.RGBA{255, 255, 255, 255}
			for band := range bands {
				y0, y1 := int(r.Y+r.H*float32(band)/bands), int(r.Y+r.H*float32(band+1)/bands)
				drawn := false
				for y := y0; y < y1 && !drawn; y++ {
					for x := int(r.X); x < int(r.X+r.W); x++ {
						if img.RGBAAt(x, y) != white {
							drawn = true
							break
						}
					}
				}
				if !drawn {
					t.Errorf("nothing drawn from %d to %d pixels down the %vx%v diagram", y0, y1, w, h)
				}
			}
		})
	}
}
