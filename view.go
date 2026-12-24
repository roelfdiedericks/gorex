package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

const (
	gap       = 8  // between panes, and around them
	titleH    = 44 // the title bar
	cardR     = 12 // the panes' corners
	headerH   = 33 // the panes' headers
	activeFor = 1500 * time.Millisecond
	// windowR rounds the window's corners where GoRex draws them itself:
	// on Linux (roundsOwnCorners).
	windowR = 12
)

func (a *App) view(c *ui.Context) {
	if tspLayoutLog != nil && !c.Now().Equal(a.drawnAt) {
		a.tspFrameStart = time.Now()
	}
	a.services = c.Services()
	a.runPosted()
	// The scroll bars the settings ask for, in everything that scrolls:
	// their width, their thumbs' least length (MyGo's ScrollbarStyle),
	// and whether they always show.
	a.uiTheme = *c.Theme()
	ap := &a.eff.Appearance
	a.uiTheme.ScrollbarWidth, a.uiTheme.ScrollbarStyle.MinLength, a.uiTheme.ScrollbarsAlways = ap.ScrollbarWidth, ap.ScrollbarMinLength, is(ap.ScrollbarsAlways)
	c.SetTheme(&a.uiTheme)
	a.postMu.Lock()
	toasts, closes := a.toastQueue, a.toastCloses
	a.toastQueue, a.toastCloses = nil, nil
	a.postMu.Unlock()
	for _, t := range toasts {
		c.AddToast(t)
	}
	for _, id := range closes {
		c.CloseToast(id)
	}
	k := a.colors(c)
	focused := a.win == nil || a.win.IsFocused()
	a.gainedFocus = focused && !a.focusedWin
	a.focusedWin = focused
	a.dragGone(c)
	if v := a.tspZoom; v != nil && v.pane.closed {
		a.tspZoom = nil
	}
	a.frame++
	if now := c.Now(); !now.Equal(a.drawnAt) {
		a.drawn, a.drawnAt = a.drawn+1, now
	}
	a.k = k
	if dark := c.Theme().Dark; dark != a.dark {
		a.dark = dark
		a.previewThemeChanged()
	}
	// Programs are told whether the desktop asks for less motion, which
	// the windows' surfaces follow.
	if reduce := c.Preferences().ReduceMotion; reduce != a.reduceMotion {
		a.reduceMotion = reduce
		for _, t := range a.tabs {
			for _, p := range t.panes() {
				if stream := p.stream; stream != nil {
					go stream.UseMotion(reduce)
				}
			}
		}
	}
	// Over the window's material, the gradient goes translucent, so that
	// the material shows and a tint still tells the host.
	vibrant := c.Vibrancy()
	// On Linux GoRex rounds the window's corners itself, outside which it
	// is transparent, but while it fills the screen.
	round := float32(0)
	if roundsOwnCorners && a.win != nil && !a.win.IsMaximized() && !a.win.IsFullScreen() {
		round = windowR
	}
	if vibrant || roundsOwnCorners {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(k.bgBottom)
	}
	frame := ui.Column(c).Fill()
	if round > 0 {
		frame.Radius(round).Clip()
	}
	frame.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Clip(r, round, func() { paintBackground(p, r, k, vibrant) })
		if round > 0 {
			// An edge in place of the frame's shadow, which a window
			// with transparent corners goes without.
			p.Stroke(r, k.cardBorder, round, 1)
		}
	})
	if a.drag.dragged != nil {
		if x, y, in := frame.PointerPosition(); in {
			frame.DrawOver(func(p *ui.Painter, r ui.Rect) { a.drawHeld(p, r.X+x, r.Y+y) })
		}
	}
	frame.Children(func() {
		a.titleBar(c, k)
		ui.Column(c).Grow(1).MinHeight(0).Padding(0, gap, gap, gap).Children(func() {
			if t := a.tab(); t != nil {
				a.tabContent(c, k, t)
			}
		})
		a.keyBar(c, k)
		if a.status != "" {
			a.connectionBar(c, k)
		}
	})
	if a.err != "" {
		banner(c, k, a.err, ui.Hex("#ef4444"), func() { a.err, a.errAction, a.errRun = "", "", nil }, a.errAction, a.errRun)
	} else if a.rebuilt {
		banner(c, k, "GoRex was rebuilt. Reload the window to use the new build; its sessions keep running.", k.busy, func() { a.rebuilt = false }, "Reload", a.reloadWindow)
	}
	a.shortcuts(c)
	a.palette(c, k)
	a.connectionLog(c, k)
	a.drawPeek(c, k)
	a.syncWatches()
	a.settingsDialog(c, k)
	a.hostDialog(c, k)
	a.restartDialog(c, k)
	a.resumeDialog(c, k)
	a.importDialog(c, k)
	a.convertKeyDialog(c, k)
	a.keyDialog(c, k)
	a.syncKeep()
	// What connecting asks shows over every other dialog.
	a.loginDialog(c, k)
	a.cantRunDialog(c, k)
	a.toasts(c, k)
	if a.saveDue && time.Since(a.lastSave) > time.Second {
		a.save()
	}
	// The window's title, which the taskbar, the Window menu and Mission
	// Control show: the host, the active tab, or both, as this PC wants.
	if a.win != nil {
		var parts []string
		mode := a.eff.Appearance.WindowTitle
		if mode != "tab" {
			parts = append(parts, a.hostName())
		}
		if t := a.tab(); t != nil {
			if mode != "host" {
				name, detail := t.label()
				if f := t.treeFocus(); t.Kind == paneEditor && f != nil && f.Kind == paneEditor && f.edit.path != "" {
					name, detail = f.edit.label()
				}
				parts = append(parts, strings.TrimSpace(name+" "+detail))
			}
		} else if a.status != "" {
			parts = append(parts, "Connecting…")
		}
		if title := strings.Join(parts, " — "); title != a.title {
			a.title = title
			a.win.SetTitle(title)
		}
	}
}

// ownControls tells that the title bar draws the window's controls: on
// Windows, whose own would look like none of the rest of it, and on Linux,
// where the window has no frame of the desktop's (roundsOwnCorners).
var ownControls = runtime.GOOS == "windows" || roundsOwnCorners

// roundsOwnCorners tells that GoRex rounds the window's corners itself: on
// Linux, where the corners are the frame's that the desktop draws around
// a window, which GoRex's own title bar does without. The window is
// transparent and frameless, and draws its rounded background and an
// edge for the frame's shadow; MyGo resizes it at its edges.
const roundsOwnCorners = runtime.GOOS == "linux"

// titleBar draws the title bar under the window's controls: the host,
// the tabs, and the buttons of the command palette and a new tab.
func (a *App) titleBar(c *ui.Context, k *colors) {
	bar := c.TitleBar()
	left := bar.Left
	if left == 0 {
		left = 12 // in full screen, or beside no controls
	} else {
		left += 14
	}
	row := ui.Row(c).Height(titleH).Padding(0, max(bar.Right, 10), 0, left).Gap(14).AlignItems(ui.Center).DragWindow()
	// A pane dragged onto the title bar past the tabs, as onto New Tab or
	// the room after the tabs, goes into a tab of its own (pane_drag.go).
	if p, ok := ui.Drop[*Pane](row); ok {
		a.later(c, func() { a.movePaneToNewTab(p) })
	}
	out, over := ui.DragOver[*Pane](row)
	if over {
		a.drag.seen = a.frame
		a.drag.hover = tabHover{}
	}
	row.Children(func() {
		a.windowControls(c, k, true)
		a.hostChip(c, k)
		palette := func() {
			if iconButton(c, k, "command", "Command Palette", 30, 17).Tooltip(tip("Command Palette", &cmdPalette)).Clicked() {
				a.openPalette()
			}
		}
		newTab := func() {
			if b := iconButton(c, k, "plus", "New Tab", 30, 19); a.bind.serial != "" {
				// A serial port opens once: its session is the one.
				b.Opacity(0.45).Tooltip(serialReason)
			} else if b.Tooltip(tip("New Tab", &cmdNewTab)).Clicked() {
				a.newTab(a.currentDir())
			} else if over && a.canMoveOut(out) {
				b.Background(k.busy.Alpha(0.35))
			}
		}
		if narrow(c) {
			// A phone's title bar: the tabs are in the palette, and the
			// other buttons in a menu.
			ui.Spacer(c)
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
				palette()
				newTab()
				a.moreButton(c, k)
			})
			a.windowControls(c, k, false)
			return
		}
		a.tabStrip(c, k)
		// The title bar between the tabs and the buttons, which drags the
		// window, and a double click on which zooms it.
		ui.Spacer(c).MinWidth(titleFree - 14)
		ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			palette()
			a.connectionButton(c, k)
			if iconButton(c, k, "settings-2", "Settings", 30, 17).Tooltip(tip("Settings", &cmdSettings)).Clicked() {
				a.openSettings()
			}
			if b := iconButton(c, k, "folder-tree", "New Editor Tab", 30, 17); a.bind.noFiles() {
				// The host's files are out of GoRex's reach.
				b.Opacity(0.45).Tooltip(a.noFilesReason())
			} else if b.Tooltip(tip("New Editor Tab", &cmdNewEditorTab)).Clicked() {
				a.newEditorTab("")
			}
			newTab()
		})
		a.windowControls(c, k, false)
	})
}

// windowControls draws the buttons that minimize, maximize and close the
// window, when it has none of its own: they are the title bar's other
// buttons, and close's face turns red, as Windows has it. On Linux they
// are those the desktop puts in title bars, at their start (start) or at
// their end, in its order; Windows has all three at the end.
func (a *App) windowControls(c *ui.Context, k *colors, start bool) {
	win := a.win
	if !ownControls || win == nil || win.IsFullScreen() {
		return
	}
	buttons := []string{"minimize", "maximize", "close"}
	if runtime.GOOS == "linux" {
		if wb := mygo.Theme.WindowButtons(); !wb.Empty() {
			buttons = wb.End
			if start {
				buttons = wb.Start
			}
		}
	}
	if start && runtime.GOOS != "linux" || len(buttons) == 0 {
		return
	}
	maximized := win.IsMaximized()
	ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
		if !start {
			ui.Box(c).Size(1, 16).Margin(0, 6).Background(k.tabSep)
		}
		for _, name := range buttons {
			switch name {
			case "minimize":
				if iconButton(c.Key(name), k, "minus", "Minimize", 30, 16).Tooltip("Minimize").Clicked() {
					win.Minimize()
				}
			case "maximize":
				glyph, label := "square", "Maximize"
				if maximized {
					glyph, label = "copy", "Restore"
				}
				if iconButton(c.Key(name), k, glyph, label, 30, 13).Tooltip(label).Clicked() {
					if maximized {
						win.Unmaximize()
					} else {
						win.Maximize()
					}
				}
			case "close":
				b := ui.Box(c.Key(name)).Size(30, 30).Center().Radius(30 / 2.6).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("Close").Tooltip("Close")
				col := k.iconMuted
				if b.Pressed() {
					b.Background(closeRed.Alpha(0.8))
					col = ui.Hex("#ffffff")
				} else if b.Hovered() {
					b.Background(closeRed)
					col = ui.Hex("#ffffff")
				}
				b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
				b.Children(func() {
					ui.Icon(c, icon("x")).Size(17, 17).TextColor(col)
				})
				if b.Clicked() {
					win.Close()
				}
			}
		}
		if start {
			ui.Box(c).Size(1, 16).Margin(0, 6).Background(k.tabSep)
		}
	})
}

// closeRed is the face of the close button under the pointer: Windows 11's.
var closeRed = ui.Hex("#c42b1c")

// tip is the tooltip of a button that runs a command: its label and its
// keys.
func tip(label string, cmd *command) string {
	if cmd.Keys == "" {
		return label
	}
	return label + "  " + cmd.Keys
}

// iconButton is a borderless button of an icon, with a face on hover;
// label names it for screen readers and its tooltip.
func iconButton(c *ui.Context, k *colors, name, label string, size, iconSize float32) ui.Element {
	b := ui.Box(c).Size(size, size).Center().Radius(size / 2.6).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(label)
	if b.Pressed() {
		b.Background(k.pressed)
	} else if b.Hovered() {
		b.Background(k.hover)
	}
	b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
	col := k.iconMuted
	if b.Hovered() {
		col = k.text
	}
	b.Children(func() {
		ui.Icon(c, icon(name)).Size(iconSize, iconSize).TextColor(col)
	})
	return b
}

// tabContent lays out the panes of a tab, or the one zoomed; the file
// browser on the left, an editor tab's or a terminal tab's file panel,
// with a divider, and the tree.
func (a *App) tabContent(c *ui.Context, k *colors, t *Tab) {
	if t.Zoom != nil {
		a.paneCard(c, k, t, t.Zoom).Grow(1)
		return
	}
	// The tree has the same parent with the files shown or not, for a
	// pane dragged from one tab to another to keep its elements.
	box := ui.Row(c.Key("editor-tab")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(ui.Stretch)
	// On a narrow window an editor tab's browser is a drawer: hidden until
	// opened, it then covers the tab, and a file chosen in it closes it.
	drawer := narrow(c) && t.Kind == paneEditor
	if !t.showsFiles() || drawer && !t.FilesOpen {
		box.Children(func() { a.tree(c, k, t).Grow(1).Basis(0) })
		return
	}
	if drawer {
		// The tree stays, with no width, for its panes to keep their
		// elements.
		box.Children(func() {
			a.paneCard(c, k, t, t.Browser).Grow(1).Basis(0).MinHeight(0)
			a.tree(c, k, t).Grow(0).Basis(0).MaxWidth(0)
		})
		return
	}
	bounds := box.Bounds()
	ratio := t.BrowserRatio
	box.Children(func() {
		a.paneCard(c, k, t, t.Browser).Grow(ratio).Basis(0).MinWidth(browserMin).MinHeight(0)
		div := ui.Box(c.Key("divider")).Role(ui.RoleSplitter).Label("Divider").Width(gap).Cursor(ui.CursorResizeColumn)
		if dx, _, ok := div.Dragged(); ok && bounds.W > gap {
			t.BrowserRatio = min(max(t.BrowserRatio+dx/(bounds.W-gap), 0.1), 0.6)
			a.changed()
		}
		if div.DoubleClicked() {
			t.BrowserRatio = browserWidth
			a.changed()
		}
		if div.Hovered() || div.Dragging() || div.Pressed() {
			div.Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
			})
		}
		a.tree(c, k, t).Grow(1 - ratio).Basis(0)
	})
}

// tree lays out the tab's tree of splits: its panes and dividers, placed
// in one box, as the splits' ratios share it, so that a pane keeps its
// elements wherever in the tree it goes. While a pane drags over it, it
// shows the tree as the drop would make it (pane_drag.go).
//
// The splits are laid out in the box of the frame before, and placed in
// percent of it: as the box changes, as the window resizes or the file
// panel opens, the panes fill it in the same frame, and only the gaps
// between them are a frame late, until the next lays them out anew.
func (a *App) tree(c *ui.Context, k *colors, t *Tab) ui.Element {
	tree := ui.Box(c.Key("tree")).MinWidth(0).MinHeight(0)
	r := tree.Bounds()
	if r != a.treeBox {
		a.treeBox = r
		c.After(time.Millisecond)
	}
	shown, box := copyLayout(t.Root), r
	if r.W <= 0 || r.H <= 0 {
		// Not laid out yet, as in the first frame: the panes take their
		// shares of a box of any size, which fill the tree all the same.
		box = ui.Rect{W: 1000, H: 1000}
	} else {
		shown = a.treeDrop(c, tree, t, r)
	}
	var panes []placed
	var divs []divider
	shown.place(box, &panes, &divs)
	tree.Children(func() {
		for _, pl := range panes {
			var e ui.Element
			if pl.pane == nil {
				e = a.newPaneSlot(c, k, t)
			} else {
				e = a.paneCard(c, k, t, pl.pane)
			}
			placeIn(e, pl.rect, box)
		}
		for _, d := range divs {
			a.divider(c, k, d, box)
		}
	})
	return tree
}

// placeIn places e at r, in percent of box, which its parent fills.
func placeIn(e ui.Element, r, box ui.Rect) {
	e.Absolute().LeftPercent((r.X - box.X) / box.W * 100).TopPercent((r.Y - box.Y) / box.H * 100).
		WidthPercent(r.W / box.W * 100).HeightPercent(r.H / box.H * 100)
}

// divider is the bar between the two sides of a split, which drags to
// share the split anew.
func (a *App) divider(c *ui.Context, k *colors, d divider, box ui.Rect) {
	n := d.node
	if n == nil {
		return
	}
	div := ui.Box(c.Key(n.ID)).Role(ui.RoleSplitter).Label("Divider")
	placeIn(div, d.rect, box)
	if n.Vertical {
		div.Cursor(ui.CursorResizeRow)
	} else {
		div.Cursor(ui.CursorResizeColumn)
	}
	if dx, dy, ok := div.Dragged(); ok {
		total, by := d.box.W-gap, dx
		if n.Vertical {
			total, by = d.box.H-gap, dy
		}
		if total > 0 {
			n.Ratio = min(max(n.Ratio+by/total, 0.08), 0.92)
			a.changed()
		}
	}
	if div.DoubleClicked() {
		n.Ratio = 0.5
		a.changed()
	}
	if div.Hovered() || div.Dragging() || div.Pressed() {
		div.Draw(func(p *ui.Painter, r ui.Rect) {
			if n.Vertical {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + r.H/2 - 1.5, W: 36, H: 3}, k.iconMuted.Alpha(0.6), 1.5)
			} else {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, k.iconMuted.Alpha(0.6), 1.5)
			}
		})
	}
}

// paneCard draws a pane: a card with a header over its terminal.
func (a *App) paneCard(c *ui.Context, k *colors, t *Tab, p *Pane) ui.Element {
	focused := t.Focus == p
	card := ui.Column(c.Key(p.ID)).Radius(cardR).Clip().MinWidth(0).MinHeight(0)
	bg, border, shadow := k.card, k.cardBorder, k.shadow
	if focused {
		bg, border, shadow = k.cardFocused, k.cardBorderFocused, k.shadowFocused
	}
	card.Background(bg).Border(1, border).
		Shadow(0, 1, 2, 0, shadow).
		Shadow(0, 6, 22, -2, shadow)
	card.Transition(ui.ElementTransition{Colors: true, Duration: 160 * time.Millisecond})
	a.paneDragLook(card, p)
	hovered := card.Hovered()
	card.Children(func() {
		if p.Kind == paneEditor {
			// The tab asks the pane for the keys: its view takes them.
			if a.focusReq == p && a.tab() == t {
				p.edit.keys = true
				a.focusReq = nil
			}
			a.fileViewUI(c, k, p.edit, a.paneHost(t, p, focused, hovered))
			return
		}
		if p.Kind == paneWeb {
			a.webHeader(c, k, t, p, focused, hovered)
			ui.Column(c).Grow(1).MinHeight(0).Padding(0, 5, 6, 5).Children(func() {
				a.webBody(c, t, p)
			})
			return
		}
		if p.Kind == paneBrowser {
			a.browserHeader(c, k, t, p, focused, hovered)
		} else {
			a.paneHeader(c, k, t, p, focused, hovered)
		}
		body := ui.Box(c).Grow(1).MinHeight(0).Padding(0, 5, 6, 5)
		body.Children(func() {
			if p.Kind == paneBrowser {
				a.browserBody(c, k, t, p)
				return
			}
			if p.term == nil {
				return
			}
			// The terminal's view and the surfaces its programs draw
			// over it (tsp_view.go) share a box, so that a surface's
			// place is relative to the view, and cut to it.
			host := ui.Box(c).Grow(1).MinHeight(0).Clip()
			p.hostBounds = host.Bounds()
			// Files dropped over the surfaces a program draws on the
			// terminal, past the terminal's own view, go where a drop on
			// the terminal goes.
			if files := host.DroppedFiles(); len(files) > 0 {
				if a.bind.host() {
					a.dropOnTerminal(p, files)
				} else {
					pasteLocalPaths(p, files)
				}
			}
			host.Children(func() {
				tv := terminal.View(c, p.term).Fill()
				a.terminalFocus(t, p, host, tv, touchKeys)
				if tv.Focused() && t.Focus != p {
					t.setFocus(p)
					a.changed()
				}
				if tv.Focused() {
					p.attention = false
					if a.focusedWin {
						p.statusSeen = statusKey(p.info.Status)
					}
				}
				// A pane that starts showing in the window in use, or as
				// the window gets the focus, gives its session its size
				// again.
				if a.focusedWin && (a.gainedFocus || p.drawn+1 != a.frame) {
					a.claimSize(p)
				}
				p.drawn = a.frame
				if len(p.surfaces) == 0 {
					p.tspGrid = tspGrid{}
					return
				}
				a.surfaces(c, k, t, p, host)
			})
			if p.tspTapeModal == nil && p.tspDockLive() {
				// The page keys scroll the transcript wherever the focus
				// is in the pane; Home and End too but in a field, whose
				// caret they move.
				for _, s := range []struct {
					mods ui.Modifiers
					key  ui.Key
					by   string
					all  bool
				}{
					{0, ui.KeyPageUp, "page-up", true}, {0, ui.KeyPageDown, "page-down", true},
					{ui.Ctrl, ui.KeyHome, "start", true}, {ui.Ctrl, ui.KeyEnd, "end", true},
					{0, ui.KeyHome, "start", false}, {0, ui.KeyEnd, "end", false},
				} {
					if (s.all || !p.composerFocused) && host.Shortcut(s.mods, s.key) {
						a.scrollTerm(p, s.by)
					}
				}
			}
		})
	})
	p.bounds = card.Bounds()
	if card.Pressed() {
		a.claimSize(p)
		if t.Focus != p {
			t.setFocus(p)
			a.focusReq = p
		}
	}
	// The page of a browser pane keeps the keyboard until a pane takes
	// it, which a press inside a terminal's surfaces does not do.
	if f := t.Focus; f != nil && f != p && f.Kind == paneWeb && card.PressedInside() {
		t.setFocus(p)
		a.focusReq = p
	}
	return card
}

// terminalFocus routes pane activation, not an explicit tap on a field.
// Android shows its keyboard for both a terminal and a text area. Give a
// transcript's page keys to the non-editable host there; the user opens
// the keyboard by touching the field, including after dismissing it.
func (a *App) terminalFocus(t *Tab, p *Pane, host, tv ui.Element, touch bool) {
	var front *rex.TSPNode
	for i := len(p.surfaces) - 1; i >= 0; i-- {
		if !p.surfaces[i].Closed {
			front = p.surfaces[i].Root
			break
		}
	}
	// Restoring a tab requests focus before the host has even told us
	// whether it contains a shell or a transcript. The initial surface
	// snapshot precedes the first complete terminal frame.
	if touch && front == nil && a.focusReq == p && p.stream != nil {
		if generation, _ := p.stream.ResizeFrame(); generation == 0 {
			return
		}
	}
	active := t.Focus == p && a.tab() == t
	sheet := p.tspSheetOpen()
	live := p.tspDockLive()
	target := tv
	if touch && !sheet && front != nil && (live || len(front.Children) == 0) {
		target = host.TabStop(false).FocusRing(false)
		tv.KeepFocus()
		if tv.Focused() {
			target.Focus()
		}
	}
	if p.termHeld && !tv.Focused() && a.focusReq != p {
		p.termHeld = false
	}
	// On desktop the dock inherits terminal focus except after a press
	// between blocks. Sheets take their own keys through the terminal.
	dock := !touch && live && p.composerAt+1 >= a.frame && !p.termHeld && !sheet
	if sheet && p.composerFocused && active {
		p.composerFocused = false
		tv.Focus()
	}
	if a.focusReq == p && a.tab() == t {
		if dock {
			p.composerFocus = true
		} else {
			target.Focus()
		}
		a.focusReq = nil
	}
	if dock && tv.Focused() {
		p.composerFocus = true
	}
	// When the composer goes away, return the keys to the shell.
	if p.composerFocused && p.composerAt+1 < a.frame && !live {
		p.composerFocused = false
		if active && !touch {
			tv.Focus()
		}
	}
	// A close and open can arrive together with the same wire ID.
	if front != p.frontSurface {
		p.frontSurface, p.termHeld = front, false
		if front != nil && active {
			target.Focus()
		}
	}
}

// paneHeader draws a pane's program, title and directory, its activity,
// and its buttons.
func (a *App) paneHeader(c *ui.Context, k *colors, t *Tab, p *Pane, focused, hovered bool) {
	name, detail := p.label()
	prog := programOf(p.info.Program)
	if p.info.Idle || p.info.Program == "" {
		prog = programOf(p.info.Shell)
	}
	h := ui.Row(c).Height(headerH).Padding(0, 8, 0, 12).Gap(7).AlignItems(ui.Center).MinWidth(0)
	a.dragHandle(c, h, p)
	if h.DoubleClicked() && !a.justDragged(c) {
		t.setFocus(p)
		a.toggleZoom()
	}
	if h.Clicked() {
		t.setFocus(p)
		a.focusReq = p
	}
	h.Children(func() {
		ui.Icon(c, icon(prog.Glyph)).Size(14.5, 14.5).TextColor(k.text)
		ui.Row(c).Grow(1).MinWidth(0).Gap(5).AlignItems(ui.Center).ClipX().Children(func() {
			ui.Text(c, name).FontSize(12.5).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").Shrink(0).MaxWidthPercent(80)
			if detail != "" {
				ui.Text(c, detail).FontSize(12.5).FontWeight(500).TextColor(k.text.Alpha(0.86)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			a.activityBadge(c, k, p)
		})
		show := focused || hovered
		ui.Row(c).Gap(1).AlignItems(ui.Center).Opacity(map[bool]float32{true: 1, false: 0}[show]).Children(func() {
			if !show {
				return
			}
			if t.Kind == paneTerminal && !a.bind.noFiles() {
				// The tab's file panel, open or closed, as ⇧⌘E does.
				label := "Show Files"
				if t.FilesOpen {
					label = "Hide Files"
				}
				files := iconButton(c, k, "folder-tree", label, 26, 15).Tooltip(tip(label, &cmdToggleFiles))
				if t.FilesOpen {
					files.Background(k.pressed)
				}
				if files.Clicked() {
					t.setFocus(p)
					a.toggleFiles()
				}
			}
			if a.bind.serial == "" {
				// A serial port's one session takes no splits.
				if iconButton(c, k, "columns-2", "Split Right", 26, 16).Tooltip(tip("Split Right", &cmdSplitRight)).Clicked() {
					t.setFocus(p)
					a.split(false)
				}
				if iconButton(c, k, "rows-2", "Split Down", 26, 16).Tooltip(tip("Split Down", &cmdSplitDown)).Clicked() {
					t.setFocus(p)
					a.split(true)
				}
			}
			zoom, label := "maximize-2", "Zoom"
			if t.Zoom == p {
				zoom, label = "minimize-2", "Unzoom"
			}
			if iconButton(c, k, zoom, "Zoom", 26, 16).Tooltip(tip(label, &cmdZoom)).Clicked() {
				t.setFocus(p)
				a.toggleZoom()
			}
			if iconButton(c, k, "x", "Close Pane", 26, 17).Tooltip(tip("Close Pane", &cmdClosePane)).Clicked() {
				a.later(c, func() {
					if a.confirmClose([]*Pane{p}) {
						a.closePane(p)
					}
				})
			}
		})
	})
}

// status is what a pane is doing.
type status int

const (
	statusIdle      status = iota // a shell at its prompt, or a program that says it is idle
	statusRunning                 // a program printing
	statusQuiet                   // a program running quietly
	statusAttention               // done or ringing out of sight
	// What a program says (OSC 7501): it works, has finished or failed
	// unseen, or waits on the user.
	statusWorking
	statusDone
	statusError
	statusBlocked
)

// statusRank orders what a tab shows of its panes: the one that most
// needs the user.
var statusRank = map[status]int{
	statusIdle: 0, statusQuiet: 1, statusRunning: 2, statusWorking: 3,
	statusDone: 4, statusAttention: 5, statusError: 6, statusBlocked: 7,
}

func (a *App) statusOf(c *ui.Context, p *Pane) status {
	st := p.info.Status
	if st != nil && !p.info.Exited {
		unseen := statusKey(st) != p.statusSeen
		switch {
		case st.State == "blocked":
			return statusBlocked
		case st.State == "error" && unseen:
			return statusError
		case st.State == "done" && unseen:
			return statusDone
		case p.attention:
			return statusAttention
		case st.State == "working":
			return statusWorking
		}
		// A program that says it is at rest is, whatever it prints.
		return statusIdle
	}
	if p.attention {
		return statusAttention
	}
	if p.info.Idle || p.info.Program == "" || programOf(p.info.Program).Shell {
		return statusIdle
	}
	last := time.Unix(0, p.lastData.Load())
	if since := c.Now().Sub(last); since < activeFor {
		c.After(activeFor - since)
		return statusRunning
	}
	return statusQuiet
}

// activityBadge shows what a pane does: a pulse while its program
// prints or says it works, a dot when it asks for attention, waits on
// the user or failed, a check when it finished.
func (a *App) activityBadge(c *ui.Context, k *colors, p *Pane) {
	if e, ok := statusMark(c, k, a.statusOf(c, p), p.info.Status, 6); ok {
		e.Margin(0, 0, 0, 2)
	}
}

// statusMark draws the mark of a status, of a size, and reports whether
// there is one; st is what the program said, for the tooltip.
func statusMark(c *ui.Context, k *colors, s status, st *rex.ProgramStatus, size float32) (ui.Element, bool) {
	tip := "Needs attention"
	if st != nil && s != statusAttention && s != statusRunning {
		tip = statusTip(st)
	}
	switch s {
	case statusRunning:
		return activityDot(c, k.busy, size), true
	case statusWorking:
		return activityDot(c, k.busy, size).Tooltip(tip), true
	case statusAttention, statusBlocked:
		return ui.Box(c).Size(size+1, size+1).Radius(4).Background(k.attention).Tooltip(tip), true
	case statusError:
		return ui.Box(c).Size(size+1, size+1).Radius(4).Background(ui.Hex("#ef4444")).Tooltip(tip), true
	case statusDone:
		return ui.Icon(c, icon("check")).Size(size+6, size+6).TextColor(k.busy).Tooltip(tip), true
	}
	return ui.Element{}, false
}

// activityDot is the dot of a program printing: a solid dot in a soft
// halo. It does not animate, as drawing frames all along would cost more
// than it tells.
func activityDot(c *ui.Context, col ui.Color, size float32) ui.Element {
	e := ui.Box(c).Size(size+6, size+6).Margin(0, 0, 0, 1).Tooltip("Printing")
	e.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		halo := size/2 + 2.5
		p.Fill(ui.Rect{X: cx - halo, Y: cy - halo, W: 2 * halo, H: 2 * halo}, col.Alpha(0.22), halo)
		p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, col, size/2)
	})
	return e
}

// banner shows a message at the bottom of the window, as what went wrong
// with the server, beside a dot of its color; dismiss, when set, makes it
// closable.
func banner(c *ui.Context, k *colors, text string, dot ui.Color, dismiss func(), action string, run func()) {
	ui.Overlay(c, func() {
		ui.Row(c).Absolute().Bottom(18).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
			floatingPanel(c, k, ui.Row(c), true).Gap(10).Padding(8, 10, 8, 14).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(dot)
				ui.Text(c, text).FontSize(12.5).TextColor(k.text).MaxWidth(520)
				if action != "" && textButton(c, k, action).Clicked() {
					a := run
					dismiss()
					a()
				}
				if dismiss != nil && iconButton(c, k, "x", "Dismiss", 22, 14).Clicked() {
					dismiss()
				}
			})
		})
	})
}

// toasts draws the window's toasts, as what GoRex does with a paste, in
// the banner's style: at the bottom, a dot of the kind's color, the title
// and what more there is to say.
func (a *App) toasts(c *ui.Context, k *colors) {
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(0, 0, 18, 0).AlignItems(ui.Center).Justify(ui.End).Gap(8)
		for _, t := range toasts {
			toast := ui.ToastBase(c, t)
			floatingPanel(c, k, toast.Root, true).Row().Gap(10).Padding(8, 14).AlignItems(ui.Center)
			if !c.Preferences().ReduceMotion {
				toast.Root.Transition(ui.ElementTransition{Enter: &ui.Motion{Y: 8}, Exit: &ui.Motion{}})
			}
			toast.Root.Children(func() {
				dot := k.busy
				switch t.Type {
				case "error":
					dot = ui.Hex("#ef4444")
				case "working":
					dot = k.attention
				}
				ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
				ui.Text(c, t.Title).FontSize(12.5).TextColor(k.text).MaxWidth(420)
				if t.Description != "" {
					ui.Text(c, t.Description).FontSize(12.5).TextColor(k.textFaint).MaxWidth(300)
				}
				if t.Type == "working" {
					if frac, ok := t.Data.(toastProgress); ok {
						// How far it is, as a bar.
						bar := ui.Box(c).Size(90, 4).Radius(2).Background(k.text.Alpha(0.12)).Shrink(0).Clip()
						bar.Children(func() {
							ui.Box(c).Size(90*float32(min(max(frac, 0), 1)), 4).Background(k.busy)
						})
					} else {
						ui.Spinner(c).Size(14, 14)
					}
				}
				if t.Action != "" && textButton(c, k, t.Action).Clicked() {
					if t.OnAction != nil {
						t.OnAction()
					}
					c.CloseToast(t.ID)
				}
			})
		}
	})
}

// pasteStatus tells how a paste to a program that reads it itself goes,
// in one toast per pane, which changes as it goes and leaves once it is
// sent. An image says so; text (a composer paste or an uploaded path)
// is a paste.
func (a *App) pasteStatus(p *Pane, status terminal.PasteStatus, sent, total int) {
	a.tspPasteStatus(p, status)
	id := fmt.Sprintf("paste/%d", p.ID)
	host := a.hostName()
	size := func(n int) string {
		switch {
		case n >= 1<<20:
			return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
		case n >= 1<<10:
			return fmt.Sprintf("%d KB", n>>10)
		}
		return fmt.Sprintf("%d bytes", n)
	}
	if status == terminal.PasteOffered {
		// What is offered: text GoRex pasted itself, else what the
		// clipboard holds.
		p.pasteImage = !p.pasteText && a.clipboardHasImage()
		p.pasteText = false
	}
	what, done := "paste", "Pasted"
	if p.pasteImage {
		what, done = "image", "Image pasted"
	}
	switch status {
	case terminal.PasteOffered:
		a.toast(ui.Toast{ID: id, Title: "Pasting " + what + "…", Description: "to " + host, Type: "working", Timeout: -1})
	case terminal.PasteSending:
		a.toast(ui.Toast{ID: id, Title: "Sending " + what, Description: size(sent) + " of " + size(total) + " to " + host, Type: "working", Timeout: -1})
	case terminal.PasteSent:
		a.toast(ui.Toast{ID: id, Title: done, Description: size(total) + " to " + host, Timeout: 2 * time.Second})
	case terminal.PasteNotTaken:
		a.toast(ui.Toast{ID: id, Title: "The program didn't accept the " + what, Type: "error"})
	case terminal.PasteNoText:
		a.toast(ui.Toast{ID: id, Title: "This program doesn't accept images", Type: "error"})
	}
}

// clipboardHasImage reports whether the clipboard holds an image.
func (a *App) clipboardHasImage() bool {
	for _, f := range a.services.ReadClipboardData().Formats() {
		if strings.HasPrefix(string(f), "image/") {
			return true
		}
	}
	return false
}

// connectionBar shows how connecting to the server goes, under the panes,
// while the window is not connected: with a way to try again once it gave
// up, and to the Connection Log.
func (a *App) connectionBar(c *ui.Context, k *colors) {
	dot := k.attention
	if a.connDown {
		dot = ui.Hex("#ef4444")
	}
	ui.Row(c).Height(30).Padding(0, 10, 0, 14).Gap(10).AlignItems(ui.Center).Background(k.panel).
		BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
		ui.Text(c, a.status).FontSize(12.5).TextColor(k.text).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		if a.connDown {
			if textButton(c, k, "Retry").Clicked() {
				a.later(c, func() { a.switchTo(a.bind, true) })
			}
		}
		if textButton(c, k, "Log").Clicked() {
			a.logOpen = true
		}
	})
}

// textButton is a small button of a word, as in the connection bar.
func textButton(c *ui.Context, k *colors, label string) ui.Element {
	b := ui.Box(c).Height(22).Padding(0, 9).Radius(6).Center().Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(label).Shrink(0)
	if b.Pressed() {
		b.Background(k.pressed)
	} else if b.Hovered() {
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(k.text)
	})
	return b
}

// connectionLog shows what connecting printed: the attempts, what ssh
// said, and when the connection was lost. It follows the end of the log
// unless scrolled up to read.
func (a *App) connectionLog(c *ui.Context, k *colors) {
	if !a.logOpen {
		a.logShown = 0
		return
	}
	lines := a.connLogText()
	if len(lines) != a.logShown {
		// Opening it, or new lines while at the end: show the end.
		atEnd := a.logShown == 0 || a.logScroll.Y >= a.logScroll.MaxY-1
		if atEnd {
			a.logScroll.Y = math.MaxFloat32
		}
		a.logShown = len(lines)
	}
	dialog(c, k, &a.logOpen, 720, 440, func(panel ui.Element) {
		panel.Label("Connection Log")
		ui.Row(c).Padding(14, 16).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder).Shrink(0).Children(func() {
			dialogMark(c, "activity", c.Theme().Accent)
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, "Connection Log").FontSize(18).FontWeight(650).TextColor(k.text)
				dot, state := k.busy, "Connected"
				switch {
				case a.connDown:
					dot, state = c.Theme().Danger, "Not connected"
				case a.client == nil, a.status != "":
					dot, state = k.attention, "Connecting…"
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
					dialogText(c, k, state+" ·").FontSize(12).Shrink(0)
					dialogText(c, k, a.bind.label()).FontSize(12).SingleLine().Ellipsis("…").MinWidth(0)
				})
			})
			if iconButton(c, k, "x", "Close", 28, 15).Focusable().Clicked() {
				a.logOpen = false
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(14, 18).Background(k.text.Alpha(0.025)).TrackScroll(&a.logScroll).Children(func() {
			if len(lines) == 0 {
				dialogText(c, k, "Connection messages will appear here.")
			}
			// One selection over all the lines, which Copy joins with
			// newlines.
			ui.Column(c).FillWidth().Selectable().Children(func() {
				for i, l := range lines {
					ui.Text(c.Key(i), l).Font(termFont.Family).FontSize(12.5).TextColor(k.text).LineHeight(1.5)
				}
			})
		})
		ui.Row(c).Gap(8).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder).Shrink(0).Children(func() {
			if destructiveButton(c, "Clear").Disabled(len(lines) == 0).Clicked() {
				a.connLogMu.Lock()
				a.connLog = nil
				a.connLogMu.Unlock()
			}
			ui.Spacer(c)
			if ui.Button(c, "Copy").Disabled(len(lines) == 0).Clicked() {
				a.copyLink(strings.Join(lines, "\n"))
			}
			if ui.PrimaryButton(c, "Done").Clicked() {
				a.logOpen = false
			}
		})
	})
}

// linkState is the connection's state: the color of its dot, what it
// says, and whether it is up.
func (a *App) linkState(k *colors) (ui.Color, string, bool) {
	host := a.hostName()
	switch {
	case a.connDown:
		return ui.Hex("#ef4444"), "Can't reach " + host, false
	case a.client == nil || a.status != "":
		return k.attention, "Connecting to " + host + "…", false
	}
	return k.busy, "Connected to " + host, true
}

// connectionButton shows the connection's state as a dot on a link glyph,
// and opens the Connection Log.
func (a *App) connectionButton(c *ui.Context, k *colors) {
	dot, label, _ := a.linkState(k)
	b := iconButton(c, k, "cable", "Connection Log", 30, 17).Tooltip(label + " · Connection Log")
	b.Children(func() {
		ui.Box(c).Absolute().Right(5).Top(5).Size(7, 7).Radius(4).Background(dot).Border(1, k.panel)
	})
	if b.Clicked() {
		a.logOpen = true
	}
}

// moreButton is a narrow window's menu of the title bar's other buttons:
// a new editor tab, the Connection Log and Settings. A dot on it shows
// the connection's state while it isn't up, as connectionButton's.
func (a *App) moreButton(c *ui.Context, k *colors) {
	dot, _, up := a.linkState(k)
	b := iconButton(c, k, "ellipsis", "More", 30, 19)
	if !up {
		b.Children(func() {
			ui.Box(c).Absolute().Right(5).Top(5).Size(7, 7).Radius(4).Background(dot).Border(1, k.panel)
		})
	}
	b.Menu(func(m *ui.Menu) {
		if m.Item("New Editor Tab").Disabled(a.bind.noFiles()).Chosen() {
			a.newEditorTab("")
		}
		if m.Item("Connection Log").Chosen() {
			a.logOpen = true
		}
		if m.Item("Settings").Chosen() {
			a.openSettings()
		}
	})
}

// toast shows a toast with the next frame, from any goroutine.
func (a *App) toast(t ui.Toast) {
	a.postMu.Lock()
	a.toastQueue = append(a.toastQueue, t)
	a.postMu.Unlock()
	a.services.Invalidate()
}
