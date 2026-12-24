package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPRowFeedback(t *testing.T) {
	// A growing tray must not subtract a row from the transcript.
	a, _ := tspMeasuredSize(600, 36, 18, 100)
	b, _ := tspMeasuredSize(600, 55, 18, 100)
	if a != (tspSize{34, 2}) || b != (tspSize{34, 4}) {
		t.Fatalf("tray changed the content rows: %v -> %v", a, b)
	}
	if clamped, need := tspMeasuredSize(600, 55, 18, 30); clamped != (tspSize{26, 4}) || need != 34 {
		t.Fatalf("clamped against the old dock: %v, need %d", clamped, need)
	}
	var r tspRowReport
	if !r.next(b, a) || r.next(tspSize{35, 4}, a) || r.next(a, a) {
		t.Fatal("overlapping size requests")
	}
	r.busy = false
	if !r.next(r.want, a) || r.sent != a {
		t.Fatal("lost return to the original size before the server echoed B")
	}
	r.busy = false
	if r.next(a, b) {
		t.Fatal("a delayed B echo triggered another request")
	}
}

func TestTSPViewportFollow(t *testing.T) {
	// Exercise real UI layout, including a burst followed by a fold.
	var v tspViewport
	var last, child ui.Element
	var top, natural float32
	height := float32(240)
	tt := ui.NewTester(func(c *ui.Context) {
		last = ui.Box(c.Key("tail")).Absolute().Left(0).Right(0).Bottom(0)
		last.Children(func() {
			child = ui.Column(c.Key("content")).FillWidth().Shrink(0).Height(height)
			child.Draw(func(_ *ui.Painter, r ui.Rect) { top, natural = r.Y, r.H })
		})
		v.follow(c, last, last.LayoutBounds().H, child.LayoutBounds().H, 160)
	}, 360, 160)
	tt.Frame()
	step := func() {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if natural != height {
			t.Fatalf("viewport changed natural height %g to %g", height, natural)
		}
	}
	step()
	prev := top
	height += 36
	partial := false
	for range 20 {
		step()
		if top > prev+0.01 || prev-top > 18 || top < -116.01 {
			t.Fatalf("tail jumped or reversed: %g -> %g", prev, top)
		}
		partial = partial || top < -80 && top > -116
		prev = top
	}
	if !partial || top != -116 {
		t.Fatalf("no intermediate position or didn't land at the end: %g", top)
	}
	height = 48
	step()
	if top != 112 {
		t.Fatalf("a fold left the viewport empty: y=%g", top)
	}
}

func TestTSPViewportInlineStream(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		a := &App{eff: builtin, reduceMotion: reduced}
		conn := &tspFieldConn{closed: make(chan struct{}), written: make(chan struct{}, 1)}
		term, err := terminal.New(terminal.Options{Conn: conn, ScrollbackLines: 1000})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		term.Resize(80, 24)
		term.Feed([]byte(strings.Repeat("\r\n", 100)))
		p := &Pane{term: term, hostBounds: ui.Rect{W: 650, H: 384}}
		code := tspCodeNode(t, strings.Repeat("int item;\n", 80)+"int reading;", `{"numbers":true,"wrap":true,"path":"physics.cpp"}`)
		main := &rex.TSPNode{ID: "main", Kind: "col", Children: []*rex.TSPNode{code}}
		dock := &rex.TSPNode{ID: "dock", Kind: "col", Children: []*rex.TSPNode{wkWords("input", "pinned", false)}}
		sf := &rex.Surface{ID: "s", Image: 8, Rows: 101, Root: &rex.TSPNode{ID: "s", Kind: "col", Children: []*rex.TSPNode{main, dock}}}
		p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
		pl := terminal.AppPlacement{Row: -80, Rows: 1, Rect: ui.Rect{Y: -1280, H: 16}}
		height := p.hostBounds.H
		tt := ui.NewTester(func(c *ui.Context) {
			a.services = c.Services()
			if !c.Now().Equal(a.drawnAt) {
				a.drawnAt, a.drawn = c.Now(), a.drawn+1
			}
			host := ui.Box(c).FillWidth().Height(height)
			p.hostBounds = host.Bounds()
			host.Children(func() {
				a.inlineSurface(c, colorsOf(c), nil, p, sf, pl, false)
			})
		}, 650, 384)
		dt := 16 * time.Millisecond
		step := func() float32 {
			tt.Advance(dt)
			tt.Frame()
			r, ok := tt.Find("81")
			if !ok {
				t.Fatal("lost reading line")
			}
			return r.Y
		}
		for range 5 {
			step()
		}
		start := step()
		initial, _ := tt.Find("pinned")
		appendLine := func() {
			code.Props["text"] = code.Props["text"].(string) + "\nint next;"
			code.Rev++
			main.Rev++
		}
		appendLine()
		pl.Rect.Y -= 16
		mid := step()
		if reduced && mid != start-18 || !reduced && !(mid < start && mid > start-18) {
			t.Fatalf("reduce=%v: expected one line of growth, start=%g intermediate=%g", reduced, start, mid)
		}
		// Interrupt following, then append while the terminal scrolls.
		term.ScrollRows(-3)
		pl.Rect.Y += 48
		y := step()
		if y != mid+48 {
			t.Fatalf("first scroll moved by %g, want 48", y-mid)
		}
		for range 5 {
			appendLine()
			if got := step(); got != y {
				t.Fatalf("stream moved the reading line: %g -> %g", y, got)
			}
		}
		if r, ok := tt.Find("pinned"); !ok || r != initial {
			t.Fatalf("dock moved from %v to %v", initial, r)
		}
		// A previously taller block left spare terminal rows. Three
		// rows down should no longer span all of the new output.
		sf.Spare = 4
		place := func() {
			pl.Row = 23 + term.LinesBelow() - sf.Rows - sf.Spare
			pl.Rect.Y = float32(pl.Row * 16)
		}
		// Keep the same origin while setting up the spare rows.
		sf.Rows = 23 + term.LinesBelow() - int(pl.Rect.Y/16) - sf.Spare
		place()
		if got := step(); got != y || term.LinesBelow() <= 3 {
			t.Fatalf("reading line %g -> %g, only %d rows below after append", y, got, term.LinesBelow())
		}
		place()
		if got := step(); got != y {
			t.Fatalf("accounting for the unused rows moved the text: %g -> %g", y, got)
		}
		p.tspNavigate()
		term.ScrollRows(3)
		place()
		if got := step(); got != y-48 {
			t.Fatalf("three rows down jumped from %g to %g", y, got)
		}
		// Gboard shrinks the pane; only later does the mirrored
		// terminal reset to the bottom. It can take several reads.
		for _, rows := range []int{16, 24} {
			height = float32(rows * 16)
			for range 6 {
				step()
			}
			p.tspGrid.frozen = true
			term.Resize(80, rows)
			term.ScrollToBottom()
			for range 3 {
				if got := step(); got != y-48 {
					t.Fatalf("partial resize moved the reading line: %g -> %g", y-48, got)
				}
			}
			p.tspGrid.frozen = false
			p.viewport(sf).reflow = true
			for range 4 {
				pl.Row = rows - 1 + term.LinesBelow() - sf.Rows - sf.Spare
				pl.Rect.Y = float32(pl.Row * 16)
				if got := step(); got != y-48 || term.LinesBelow() == 0 {
					t.Fatalf("%d-row restart: line %g -> %g, %d rows below", rows, y-48, got, term.LinesBelow())
				}
			}
		}
		// Folding away the reading line must not leave a blank view.
		code.Props["text"] = "int folded;"
		code.Rev++
		main.Rev++
		tt.Advance(dt)
		tt.Frame()
		if r, ok := tt.Find("1"); !ok || r.Y < 0 || r.Y+r.H > initial.Y {
			t.Fatalf("lost folded preview above the dock: %v (present=%v)", r, ok)
		}
	}
}

func TestTSPViewportHold(t *testing.T) {
	// Hold a line inside a growing block while earlier work folds above
	// it. The terminal placement moves only for a deliberate scroll.
	a := &App{}
	var y, scroll float32
	before, after := float32(300), float32(80)
	capture := func(_ *ui.Painter, r ui.Rect) { y = r.Y }
	tt := ui.NewTester(func(c *ui.Context) {
		box := ui.Box(c).Absolute().Left(0).Right(0).Top(scroll).Bottom(0)
		box.Children(func() {
			end := ui.Column(c).Absolute().Left(0).Right(0).Top(-280)
			a.tspHeld = tspHolding{on: true, line: 0, box: box.LayoutBounds().Y}
			end.Children(func() {
				ui.Box(c).Height(before)
				line := ui.Box(c).Height(18).FillWidth().Draw(capture)
				a.tspHold(line)
				ui.Box(c).Height(after)
			})
			if a.tspHeld.found {
				end.HoldTop(a.tspHeld.at)
			}
		})
	}, 360, 160)
	tt.Frame()
	for i := range 60 {
		after += 18
		if i == 10 {
			before = 75
		}
		if i >= 15 && i < 30 {
			scroll += 2
		}
		y = -1
		tt.Frame()
		if y != 20+scroll {
			t.Fatalf("frame %d: reading line at %g, want %g", i, y, 20+scroll)
		}
	}
}

// The first visible prompt below a band's placeholders must not move
// when a full row is exchanged for a spacer and back.
func TestTSPCullReadingPosition(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	main := &rex.TSPNode{ID: "main", Kind: "col"}
	for i := range 44 {
		id := string(rune('A' + i))
		n := wkPrompt(id)
		n.Children[0].Props["text"] = "prompt " + id
		main.Children = append(main.Children, n)
	}
	sf := &rex.Surface{ID: "s", Image: 77, Root: main}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	culling := false
	tt := ui.NewTester(func(c *ui.Context) {
		a.drawn++
		a.tspCull = tspCulling{on: culling, top: -200, bottom: 400, w: 560}
		ui.Column(c).Absolute().Left(0).Right(0).Top(-1200).Children(func() {
			a.tspNode(c, colorsOf(c), a.tab(), p, sf, main)
		})
	}, 560, 200)
	var label string
	var y float32
	for _, s := range tt.Texts() {
		if r, ok := tt.Find(s); ok && r.Y > 0 && r.Y+r.H < 200 && strings.HasPrefix(s, "prompt ") {
			label, y = s, r.Y
			break
		}
	}
	if label == "" {
		t.Fatal("no prompt in the middle of the transcript")
	}
	for i := range 8 {
		culling = i != 5
		tt.Frame()
		if r, ok := tt.Find(label); !ok || r.Y != y {
			t.Fatalf("frame %d: %q moved from %g to %g (visible=%v)", i, label, y, r.Y, ok)
		}
	}
}

const tspCPPLine = "    auto hit = terrain.cast(start, delta, box.radius, box.halfAxis);\n"

// A cold, wrapped file must show its last lines straight away. Scrolling
// back into the middle must give the same wraps as rendering the whole file.
func TestTSPCodeReflow(t *testing.T) {
	src := strings.Repeat(tspCPPLine, 320) + "return result;"
	n := tspCodeNode(t, src, `{"numbers":true,"wrap":true,"path":"motion.cpp"}`)
	sf := &rex.Surface{ID: "s", Image: 11, Root: n}
	a, p := &App{eff: builtin}, &Pane{}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	var height, scroll float32
	cull := true
	tt := ui.NewTester(func(c *ui.Context) {
		a.drawn++
		a.tspCull = tspCulling{on: cull, top: -240, bottom: 480, w: 320}
		ui.Column(c).Absolute().Bottom(-scroll).Left(0).Right(0).Children(func() {
			block := a.tspCodeBlock(c, c.Key(n.ID), colorsOf(c), p, sf, n, src)
			block.Draw(func(_ *ui.Painter, r ui.Rect) { height = r.H })
		})
	}, 320, 240)
	tt.Frame()
	first, ok := tt.Find("return result;")
	if !ok || first.Y < 0 || first.Y+first.H > 240 {
		t.Fatalf("missing cold tail: %v (%v)", first, ok)
	}
	for range 24 {
		tt.Frame()
		if r, ok := tt.Find("return result;"); !ok || r != first {
			t.Fatalf("tail moved during rewrap: %v -> %v", first, r)
		}
	}
	scroll = height/2 - 120
	tt.Frame()
	tt.Frame()
	mid, ok := tt.Find("161")
	if !ok || mid.Y < 0 || mid.Y >= 240 {
		t.Fatalf("missing middle after scrolling: %v (%v)", mid, ok)
	}
	measured := height
	cull = false
	tt.Frame()
	if full, ok := tt.Find("161"); !ok || mid != full || measured != height {
		t.Fatalf("wrapped row or height differed: %v / %g, full %v / %g", mid, measured, full, height)
	}
}

// Exercise the two native omp paths: Edit (plain code) and Write
// (numbered and wrapping). Measure a frame, not generating the input.
func BenchmarkTSPCodeStream(b *testing.B) {
	for _, numbered := range []bool{false, true} {
		name := "Edit"
		if numbered {
			name = "Write"
		}
		b.Run(name, func(b *testing.B) {
			text := strings.Repeat(tspCPPLine, 1024)
			n := &rex.TSPNode{ID: "src", Kind: "code", Props: map[string]any{"path": "motion.cpp", "numbers": numbered, "wrap": numbered}}
			sf := &rex.Surface{ID: "s", Image: 1, Root: n}
			a, p := &App{eff: builtin}, &Pane{}
			p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
			end := 768 * len(tspCPPLine)
			tt := ui.NewTester(func(c *ui.Context) {
				a.drawn++
				a.tspCull = tspCulling{on: true, top: -640, bottom: 1280, w: 780}
				ui.Column(c).Absolute().Bottom(0).Left(0).Right(0).Children(func() {
					a.tspCodeBlock(c, c.Key(n.ID), colorsOf(c), p, sf, n, text[:end])
				})
			}, 780, 640)
			// Measure appends, not the initial file's offscreen rewrap.
			for range 64 {
				tt.Frame()
				if a.tspCull.stale == 0 {
					break
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				end += 11
				if end > len(text) {
					end = 768 * len(tspCPPLine)
				}
				n.Rev++
				tt.Frame()
			}
		})
	}
}
