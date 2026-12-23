package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func tspWaitBlobs(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for a.tspBlobs.busy != nil {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for a blob decode")
		}
		runtime.Gosched()
		a.runPosted()
	}
}

func tspBlobPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tspLoadBlob(t *testing.T, a *App, p *Pane, id string) ui.ImageSource {
	t.Helper()
	a.tspBlob(&lightColors, p, id)
	tspWaitBlobs(t, a)
	pic, _, _, reason := a.tspBlob(&lightColors, p, id)
	if pic == nil || reason != "" {
		t.Fatalf("loading %q: %v, %q", id, pic, reason)
	}
	return pic
}

func TestTSPBlobOnDemand(t *testing.T) {
	a, p := new(App), new(Pane)
	if pic, _, _, reason := a.tspBlob(&lightColors, p, "a"); pic != nil || reason == "" {
		t.Fatalf("missing image: %v, %q", pic, reason)
	}
	data := tspBlobPNG(t, 11, 7)
	a.tspStoreBlob("a", "image/png", data)
	a.tspStoreBlob("b", "image/png", tspBlobPNG(t, 2, 2))
	rev := a.tspBlobRev("a")
	if rev == 0 || a.tspBlobs.busy != nil {
		t.Fatal("arrival or geometry lookup started a decode or lost the revision")
	}
	for _, id := range []string{"a", "a", "b"} {
		if pic, _, _, reason := a.tspBlob(&lightColors, p, id); pic != nil || reason == "" {
			t.Fatalf("loading %s: %v, %q", id, pic, reason)
		}
	}
	a.tspStoreBlob("a", "image/png", data)
	tspWaitBlobs(t, a)
	pic, w, h, reason := a.tspBlob(&lightColors, p, "a")
	if _, ok := pic.(*ui.Bitmap); !ok || w != 11 || h != 7 || reason != "" || a.tspBlobRev("a") == rev {
		t.Fatalf("decoded: %T %v×%v, %q, rev %d", pic, w, h, reason, a.tspBlobRev("a"))
	}
	if a.tspBlobs.decoded != 1 || a.tspBlobs.byID["b"].pic != nil {
		t.Fatal("decoded more than one picture before the next draw")
	}
	tspLoadBlob(t, a, p, "b")
	if got := tspLoadBlob(t, a, p, "a"); got != pic {
		t.Fatal("a repeated read replaced the decoded picture")
	}
}

func TestTSPBlobReplacedStream(t *testing.T) {
	a, p := new(App), &Pane{stream: new(rex.Stream)}
	data := tspBlobPNG(t, 5, 3)
	a.tspStoreBlob("image", "image/png", data)
	rev := a.tspBlobRev("image")
	a.tspBlob(&lightColors, p, "image")
	// The UI thread has not applied the completion yet.
	p.stream = new(rex.Stream)
	a.tspStoreBlob("image", "image/png", data)
	tspWaitBlobs(t, a)
	if a.tspBlobRev("image") != rev || a.tspBlobs.byID["image"].pic != nil {
		t.Fatal("published a decode from the replaced stream")
	}
	tspLoadBlob(t, a, p, "image")
}

func TestTSPBlobSVGTheme(t *testing.T) {
	a, p := new(App), new(Pane)
	a.tspStoreBlob("chart", "image/svg+xml; charset=utf-8", []byte(`<svg viewBox="0 0 8 4"><rect width="8" height="4" fill="var(--fg)"/></svg>`))
	for _, v := range []struct {
		dark bool
		fg   color.RGBA
	}{
		{false, color.RGBA{255, 0, 0, 255}},
		{true, color.RGBA{0, 255, 0, 255}},
	} {
		a.dark = v.dark
		k := &colors{text: ui.RGB(v.fg.R, v.fg.G, v.fg.B)}
		if pic, _, _, _ := a.tspBlob(k, p, "chart"); pic != nil {
			t.Fatal("displayed an SVG before parsing for this theme")
		}
		tspWaitBlobs(t, a)
		pic, w, h, reason := a.tspBlob(k, p, "chart")
		s, ok := pic.(*ui.SVG)
		if !ok || w != 8 || h != 4 || reason != "" {
			t.Fatalf("chart: %T %v×%v, %q", pic, w, h, reason)
		}
		if got := s.Image(8, 4, color.Black).RGBAAt(4, 2); got != v.fg {
			t.Fatalf("dark=%v: foreground %v, want %v", v.dark, got, v.fg)
		}
		if got, _, _, _ := a.tspBlob(k, p, "chart"); got != pic {
			t.Fatal("did not reuse the current theme's chart")
		}
	}
}

func TestTSPBlobBadData(t *testing.T) {
	for _, tc := range []struct {
		name, mime string
		data       []byte
	}{
		{"empty", "image/png", nil},
		{"corrupt", "image/png", []byte("not a picture")},
		{"wide", "image/png", tspBlobPNG(t, mediaSide+1, 1)},
		{"broken SVG", "image/svg+xml", []byte("not XML")},
		{"zero SVG", "image/svg+xml", []byte(`<svg width="0" height="12"/>`)},
		{"large SVG", "image/svg+xml", []byte(`<svg width="10" height="9000"/>`)},
		{"long SVG", "image/svg+xml", make([]byte, mediaSVGMax+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, p := new(App), new(Pane)
			a.tspStoreBlob("bad", tc.mime, tc.data)
			a.tspBlob(&lightColors, p, "bad")
			if len(tc.data) > mediaSVGMax && a.tspBlobs.busy != nil {
				t.Fatal("started parsing an oversized SVG")
			}
			tspWaitBlobs(t, a)
			for range 3 {
				a.frame++
				pic, _, _, reason := a.tspBlob(&lightColors, p, "bad")
				if pic != nil || reason == "" || a.tspBlobs.busy != nil {
					t.Fatalf("bad image displayed or retried: %v, %q", pic, reason)
				}
			}
		})
	}
}

func TestTSPBlobSourceLimits(t *testing.T) {
	// Size accounting is per hash. Share one backing array in the test
	// rather than allocating a whole session's worth of compressed data.
	for _, tc := range []struct{ size, limit int }{
		{1, tspBlobSources},
		{1 << 20, tspBlobBytes >> 20},
	} {
		a := new(App)
		data := make([]byte, tc.size)
		for i := range tc.limit {
			a.tspStoreBlob(strconv.Itoa(i), "image/png", data)
		}
		if a.tspBlobRev("0") == 0 {
			t.Fatal("evicted before reaching the limit")
		}
		a.tspStoreBlob("new", "image/png", data)
		if a.tspBlobRev("0") != 0 || a.tspBlobRev("1") == 0 || a.tspBlobRev("new") == 0 {
			t.Fatalf("did not replace only the oldest source at %d entries", tc.limit)
		}
	}
}

func TestTSPBlobPictureLRU(t *testing.T) {
	a, p := new(App), new(Pane)
	data := tspBlobPNG(t, 5, 3)
	for i := range tspBlobPictures {
		id := strconv.Itoa(i)
		a.tspStoreBlob(id, "image/png", data)
		tspLoadBlob(t, a, p, id)
	}
	c := &a.tspBlobs
	first, second, third := c.byID["0"].pic, c.byID["1"].pic, c.byID["2"].pic
	a.tspStoreBlob("extra", "image/png", data)
	if pic, _, _, reason := a.tspBlob(&lightColors, p, "extra"); pic != nil || reason == "" || c.busy != nil {
		t.Fatal("evicted a visible picture or started decoding with the screen full")
	}
	a.frame++
	a.tspZoom = &tspViewer{pic: first}
	a.tspBlob(&lightColors, p, "1")
	a.frame++
	tspLoadBlob(t, a, p, "extra")
	if c.byID["0"].pic != first || c.byID["1"].pic != second || c.byID["2"].pic != nil {
		t.Fatal("expected eviction of the oldest unzoomed picture")
	}
	if pic, w, h, _ := a.tspBlob(&lightColors, p, "2"); pic != nil || w != 5 || h != 3 {
		t.Fatalf("lost geometry during rehydration: %v %v×%v", pic, w, h)
	}
	tspWaitBlobs(t, a)
	if got := tspLoadBlob(t, a, p, "2"); got == third || c.decoded != tspBlobPictures || c.pixels != 15*tspBlobPictures {
		t.Fatalf("rehydration: %d pictures, %d pixels", c.decoded, c.pixels)
	}
}

func TestTSPBlobPixelBudget(t *testing.T) {
	a, p := new(App), new(Pane)
	for _, id := range []string{"old", "visible"} {
		a.tspStoreBlob(id, "image/png", tspBlobPNG(t, 2, 2))
		tspLoadBlob(t, a, p, id)
		a.frame++
	}
	// Exercise admission with the known size of a discarded picture, not
	// a 256 MiB allocation. Even one pinned pixel keeps it from fitting.
	full := &tspBlobEntry{w: mediaSide, h: mediaSide}
	for range 3 {
		a.tspBlob(&lightColors, p, "visible")
		if a.tspBlobRoom(full, false) || a.tspBlobs.byID["old"].pic == nil {
			t.Fatal("admitted over budget or evicted scrollback for a refused picture")
		}
		a.frame++
	}
	if !a.tspBlobRoom(full, false) || a.tspBlobs.pixels != 0 {
		t.Fatal("could not make room once both pictures were off screen")
	}
}
