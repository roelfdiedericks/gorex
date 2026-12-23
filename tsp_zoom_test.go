package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A pane with its own page shortcuts and a window with its own Escape.
// Exercise the viewer above both, without opening a session or a file.
func zoomTester(t *testing.T, a *App, p *Pane) *ui.Tester {
	t.Helper()
	tab := &Tab{Focus: p}
	tt := ui.NewTester(func(c *ui.Context) {
		a.frame++
		if c.Shortcut(0, ui.KeyEscape) {
			t.Error("window received the viewer's Escape")
		}
		host := ui.Box(c).Fill()
		host.Children(func() {
			ui.Box(c.Key("terminal")).Fill().Focusable().AutoFocus().HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputKeyDown {
					t.Errorf("terminal received key %v", ev.Key)
				}
				return false
			})
			a.surfaceZoom(c, a.k, tab, p)
		})
		if host.Shortcut(0, ui.KeyPageUp) || host.Shortcut(0, ui.KeyPageDown) {
			t.Error("pane scrolled behind the viewer")
		}
	}, 640, 400)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	return tt
}

func zoomRun(t *testing.T, a *App, p *Pane, sf *rex.Surface) []workShot {
	t.Helper()
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	p.surfaces = p.mirror.List()
	runs := wkRuns(a.workItems(p, sf, sf.Root))
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want one gallery", len(runs))
	}
	return runs[0].shots
}

func zoomRead(id, blob, name, href string) *rex.TSPNode {
	tool := wkTool("read-"+id, "read", "read a picture", 1000, 100)
	tool.Children = []*rex.TSPNode{{ID: id, Kind: "image", Props: map[string]any{"blob": blob, "alt": name, "href": href}}}
	return tool
}

const zoomWide = `<svg width="1200" height="300"><rect width="1200" height="300"/></svg>`

func TestTSPZoomGallery(t *testing.T) {
	a, p := &App{eff: builtin, k: &lightColors}, &Pane{stream: new(rex.Stream)}
	const first, last = "file:///C:/reads/a%20b.png", "file:///C:/reads/c.png"
	const middle = "A tall picture"
	main := wkMain(wkPrompt("u"), zoomRead("a", "wide", "Landscape", first),
		zoomRead("b", "tall", middle, "https://example.org/picture"),
		zoomRead("c", "wide", strings.Repeat("Long name ", 25), last),
		wkReply("r", 5000, wkWords("w", "Done.", false)))
	sf := &rex.Surface{ID: "s", Image: 7, Root: main}
	shots := zoomRun(t, a, p, sf)
	a.tspStoreBlob("wide", "image/svg+xml", []byte(zoomWide))
	a.tspStoreBlob("tall", "image/svg+xml", []byte(`<svg width="130" height="700"><rect width="130" height="700"/></svg>`))
	for _, id := range []string{"wide", "tall"} {
		a.tspBlob(a.k, p, id)
		tspWaitBlobs(t, a)
	}
	a.zoomWork(a.k, p, sf, shots, 0)
	tt := zoomTester(t, a, p)
	check := func(id, pos, href string, w, h float32) *tspViewer {
		t.Helper()
		tt.Frame()
		v := a.tspZoom
		if v == nil || v.node.ID != id || v.pic == nil || v.w != w || v.h != h || !v.fit || !tt.HasText(pos) {
			t.Fatalf("want %s fitted at %s (%v×%v), got %q", id, pos, w, h, tt.Texts())
		}
		if v.path != tspFileHref(href) || tt.HasText("Open File") != (href != "") {
			t.Fatalf("%s: Open File target %q, controls %q", id, v.path, tt.Texts())
		}
		return v
	}
	v := check("a", "1 / 3", first, 1200, 300)
	if v.zoom >= 1 || v.w*v.zoom > v.vw || v.h*v.zoom > v.vh {
		t.Fatal("opened the wide picture without fitting it")
	}
	tt.Key(0, ui.Key1)
	tt.Frame()
	if v.fit || !tt.HasText("1200×300 · 100%") {
		t.Fatalf("actual size with reduced motion: %q", tt.Texts())
	}
	center := v.cx
	tt.Key(0, ui.KeyRight)
	if v.node.ID != "a" || v.cx <= center {
		t.Fatal("Right should pan when zoomed, not change pictures")
	}
	tt.Key(0, ui.KeyPageDown)
	check("b", "2 / 3", "", 130, 700)
	if !tt.HasText(middle) {
		t.Fatalf("missing new title: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	check("c", "3 / 3", last, 1200, 300)
	tt.Key(0, ui.KeyRight)
	check("c", "3 / 3", last, 1200, 300)
	tt.SetSize(240, 280)
	tt.Frame()
	for _, name := range []string{"Previous", "Next", "Open File", "3 / 3"} {
		if r, ok := tt.Find(name); !ok || r.W <= 0 || r.X < 0 || r.X+r.W > 240 || r.Y < 0 || r.Y+r.H > 280 {
			t.Fatalf("%s out of reach in a narrow pane: %+v", name, r)
		}
	}
	if err := tt.Click("Previous"); err != nil {
		t.Fatal(err)
	}
	check("b", "2 / 3", "", 130, 700)
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	check("c", "3 / 3", last, 1200, 300)
	tt.Key(0, ui.KeyLeft)
	check("b", "2 / 3", "", 130, 700)
	tt.Key(0, ui.KeyPageUp)
	check("a", "1 / 3", first, 1200, 300)
	tt.Key(0, ui.KeyEscape)
	if a.tspZoom != nil || a.focusReq != p {
		t.Fatal("Escape did not close the viewer and return focus to its pane")
	}
}

func TestTSPZoomSinglePicture(t *testing.T) {
	a, p := &App{eff: builtin, k: &lightColors}, &Pane{}
	s := a.tspSVGFor(a.k, zoomWide)
	if s == nil {
		t.Fatal("could not parse the diagram")
	}
	a.zoomPicture(p, s.svg, s.w, s.h, "Diagram", "")
	tt := zoomTester(t, a, p)
	tt.Key(0, ui.KeyRight)
	if !tt.HasText("Diagram") || tt.HasText("Previous") || tt.HasText("Next") || tt.HasText("Open File") {
		t.Fatalf("unexpected single-picture controls: %q", tt.Texts())
	}
	tt.Key(0, ui.Key1)
	tt.Key(0, ui.KeyLeft)
	if v := a.tspZoom; v == nil || v.pic != s.svg || v.cx >= v.w/2 {
		t.Fatal("Left did not pan the full-sized diagram")
	}
	tt.Key(0, ui.Key0)
	tt.Frame()
	if v := a.tspZoom; v == nil || !v.fit || v.cx != v.w/2 || v.zoom >= 1 {
		t.Fatal("0 did not refit the diagram")
	}
	tt.Key(0, ui.KeyEscape)
	if a.tspZoom != nil {
		t.Fatal("Escape did not close the diagram")
	}
}

func TestTSPZoomLateAndReplaced(t *testing.T) {
	a, p := &App{eff: builtin, k: &lightColors}, &Pane{stream: new(rex.Stream)}
	one, two := zoomRead("a", "late", "First", ""), zoomRead("b", "late", "Second", "")
	main := wkMain(one, two, wkReply("r", 5000, wkWords("w", "Done.", false)))
	sf := &rex.Surface{ID: "s", Image: 8, Root: main}
	a.zoomWork(a.k, p, sf, zoomRun(t, a, p, sf), 1)
	tt := zoomTester(t, a, p)
	if v := a.tspZoom; v == nil || v.pic != nil || v.reason == "" || !tt.HasText(v.reason) || !tt.HasText("Second") {
		t.Fatalf("missing picture did not show its name and reason: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyPageUp)
	if !tt.HasText("First") {
		t.Fatal("could not change pictures while waiting")
	}
	a.tspStoreBlob("late", "image/svg+xml", []byte(zoomWide))
	tt.Frame()
	tspWaitBlobs(t, a)
	tt.Frame()
	if v := a.tspZoom; v == nil || v.pic == nil || !v.fit || !tt.HasText("1200×300") {
		t.Fatalf("late image did not appear: %q", tt.Texts())
	}
	tt.Key(0, ui.Key1)
	main.Children[0], main.Children[1] = two, one
	main.Rev++
	zoomRun(t, a, p, sf)
	tt.Frame()
	if v := a.tspZoom; v == nil || v.node != one.Children[0] || v.fit || !tt.HasText("2 / 2") {
		t.Fatalf("rescan switched reads or reset the zoom: %q", tt.Texts())
	}
	// Same ID, blob and index, but the original node no longer exists.
	main.Children[1] = zoomRead("a", "late", "Replacement", "file:///new.png")
	main.Rev++
	zoomRun(t, a, p, sf)
	tt.Frame()
	if a.tspZoom != nil {
		t.Fatal("replacing the selected node silently retargeted the viewer")
	}
}
