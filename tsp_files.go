package main

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Files a program names (a tool card's file, a file a message names) open
// as the OMP settings say: a click in a popup over the pane, a Ctrl+click
// (⌘ on macOS) in an editor tab, or as set. The popup shows the file as an
// editor pane does (fileViewUI), with the pane's buttons: split right or
// down, and the editor tab, keep the file there as it is; zoom fills the
// window; close, Escape or a click outside close it, asking first about
// unsaved changes.

// filePeek is the file popup: the file's view, kept in no tab of the
// window; the pane it is over, which has the focus back as it closes;
// and whether it fills the window.
type filePeek struct {
	view  *fileView
	over  *Pane
	big   bool
	panel *browserState // the file panel to step through, nil for other openers
}

// tspCodeLinker makes the code of a pane's messages that names a file of
// the session's folder a link to it (file://), while the settings say so:
// code that looks like a file's name is looked up on the host, in the
// background, and links once it is known to be a file. A name not found
// is asked about again a while after, as an agent names a file before it
// writes it: after 2 seconds, then twice as long each time, up to a
// minute.
func (a *App) tspCodeLinker(p *Pane) func(code string) (string, bool) {
	if !is(a.eff.OMP.FileLinks) {
		return nil
	}
	return func(code string) (string, bool) {
		if !looksLikeFile(code) || a.client == nil || a.bind.noFiles() {
			return "", false
		}
		file := mediaPath(p, code)
		if a.fileKnown == nil || len(a.fileKnown) > 4096 {
			a.fileKnown = map[string]*fileAnswer{}
		}
		ans := a.fileKnown[file]
		if ans == nil {
			ans = &fileAnswer{wait: fileAskFirst}
			a.fileKnown[file] = ans
		}
		if !ans.file && !ans.asking && time.Now().After(ans.next) {
			ans.asking = true
			client := a.client
			go func() {
				fi, err := client.Stat(file)
				found := err == nil && !fi.Dir
				a.laterService(func() {
					ans.asking, ans.file = false, found
					if !found {
						// A frame then, which asks again if the name
						// still shows.
						ans.next = time.Now().Add(ans.wait)
						time.AfterFunc(ans.wait, func() { a.laterService(func() {}) })
						ans.wait = min(2*ans.wait, fileAskMost)
					}
				})
			}()
		}
		if !ans.file {
			return "", false
		}
		slashed := strings.ReplaceAll(file, `\`, "/")
		if !strings.HasPrefix(slashed, "/") {
			slashed = "/" + slashed
		}
		return (&url.URL{Scheme: "file", Path: slashed}).String(), true
	}
}

// fileAnswer is what the host said of a name a message gives as code:
// whether it is a file; while not, whether it is being asked, when to ask
// again, and how long to wait after that.
type fileAnswer struct {
	file, asking bool
	next         time.Time
	wait         time.Duration
}

// fileAskFirst is how long a name not found waits to be asked about
// again, at first; fileAskMost at most.
const (
	fileAskFirst = 2 * time.Second
	fileAskMost  = time.Minute
)

// looksLikeFile reports whether code may name a file: one word with a
// folder in it, or a name with an extension of letters and digits, at
// least one a letter; no address, option or number.
func looksLikeFile(code string) bool {
	if code == "" || len(code) > 260 || strings.ContainsAny(code, " \t\n\"'`<>|*?") || strings.Contains(code, "://") || strings.HasPrefix(code, "-") {
		return false
	}
	name := code[strings.LastIndexAny(code, `/\`)+1:]
	dot := strings.LastIndex(name, ".")
	if dot <= 0 || dot == len(name)-1 {
		return strings.ContainsAny(strings.TrimRight(code, `/\`), `/\`) && name != ""
	}
	ext := name[dot+1:]
	letter := false
	for _, r := range ext {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		case r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return letter && len(ext) <= 10
}

// tspOpenLink opens a link of a message: a file of the host's as a click
// on it does (with Ctrl, or ⌘ on macOS, held now or not), at the line the
// link names; a web address in the browser.
func (a *App) tspOpenLink(c *ui.Context, p *Pane, dest string) {
	if file := tspFileHref(dest); file != "" {
		a.markLines(a.openFileBy(p, file, c.Modifiers()&(ui.Ctrl|ui.Cmd) != 0), hrefLineMarks(dest))
		return
	}
	if webURL(dest) {
		mygo.Shell.OpenExternal(dest)
	}
}

// tspLinkItems are the items of a message's link's menu: open a file
// either way or copy its path; open a web address or copy it.
func (a *App) tspLinkItems(m *ui.Menu, p *Pane, dest string) {
	if file := tspFileHref(dest); file != "" {
		if m.Item("Open in Popup").Chosen() {
			a.markLines(a.openPeek(p, file), hrefLineMarks(dest))
		}
		if m.Item("Open in Editor Tab").Chosen() {
			a.markLines(a.openPaneFile(p, file), hrefLineMarks(dest))
		}
		if m.Item("Copy Path").Chosen() {
			a.copyLink(file)
		}
		return
	}
	if webURL(dest) && m.Item("Open Link").Chosen() {
		mygo.Shell.OpenExternal(dest)
	}
	if webURL(dest) && m.Item("Open Link in GoRex").Chosen() {
		a.openWebBeside(p, dest)
	}
	if m.Item("Copy Link").Chosen() {
		a.copyLink(dest)
	}
}

// tspFileHref is the path on the host of a node's file link (an href of
// file://), "" for none.
func tspFileHref(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	return hostPathOf(u)
}

// hrefLineMarks goes to the line a file link names, as omp writes it
// (file:///x/main.go?line=12), from 1; nil for none.
func hrefLineMarks(href string) *lineMarks {
	u, err := url.Parse(href)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(u.Query().Get("line"))
	if err != nil || n < 1 {
		return nil
	}
	return &lineMarks{line: n - 1}
}

// openFileBy opens a file of the host's as a click on it does: with Ctrl
// (⌘ on macOS), or without. It returns the view showing it, nil for none.
func (a *App) openFileBy(p *Pane, path string, ctrl bool) *fileView {
	how := a.eff.OMP.FileClick
	if ctrl {
		how = a.eff.OMP.FileCtrlClick
	}
	switch how {
	case "popup":
		return a.openPeek(p, path)
	case "tab":
		return a.openPaneFile(p, path)
	}
	return nil
}

// fileLink makes el, a file's name, open the file on a click, as the
// settings say, with a menu to open it either way or copy its path; at
// the lines marks gives, when there are marks. A surrounding disclosure
// handles the click only after its children have had their turn.
func (a *App) fileLink(el ui.Element, p *Pane, path string, marks func() *lineMarks) {
	mark := func(e *fileView) {
		if marks != nil {
			a.markLines(e, marks())
		}
	}
	el.Cursor(ui.CursorPointer).Tooltip(path + "\nClick: " + fileHow(a.eff.OMP.FileClick) + " · Ctrl+click: " + fileHow(a.eff.OMP.FileCtrlClick))
	el.ContextMenu(func(m *ui.Menu) {
		if m.Item("Open in Popup").Chosen() {
			mark(a.openPeek(p, path))
		}
		if m.Item("Open in Editor Tab").Chosen() {
			mark(a.openPaneFile(p, path))
		}
		if m.Item("Copy Path").Chosen() {
			a.copyLink(path)
		}
	})
	if el.Clicked() {
		a.tspLinkClicked = true
		mark(a.openFileBy(p, path, el.ClickModifiers()&(ui.Ctrl|ui.Cmd) != 0))
	}
}

// fileHow names what a click setting does, for a tooltip.
func fileHow(how string) string {
	switch how {
	case "popup":
		return "show in a popup"
	case "tab":
		return "open in an editor tab"
	}
	return "nothing"
}

// openPeek shows a file of the host's in the popup over pane p, in place
// of the one it shows, and returns its view; nil when it can't.
func (a *App) openPeek(p *Pane, path string) *fileView {
	file := mediaPath(p, path)
	if a.bind.noFiles() {
		a.toast(ui.Toast{ID: "plain/editor", Title: "Can't show " + baseName(file), Description: a.noFilesReason() + ".", Timeout: 4 * time.Second})
		return nil
	}
	big := false
	if pk := a.peek; pk != nil {
		if pk.view.path == file {
			return pk.view
		}
		if !a.confirmFile(pk.view) {
			return nil
		}
		big = pk.big
		a.dropPeek()
	}
	// Opened as the file browser opens it: Markdown in Preview when the
	// setting says so.
	e := a.newFileView(file)
	if e.buf == nil && isMarkdown(file) && is(a.eff.Editor.PreviewOnOpen) {
		e.previewOnLoad = true
	}
	e.keys = true
	a.peek = &filePeek{view: e, over: p, big: big}
	a.changed()
	return e
}

// closePeek closes the popup, asking first about unsaved changes; the pane
// it was over has the focus back.
func (a *App) closePeek() {
	pk := a.peek
	if pk == nil || !a.confirmFile(pk.view) {
		return
	}
	a.dropPeek()
	a.focusReq = pk.over
	a.changed()
}

// dropPeek takes the popup away, its file with it.
func (a *App) dropPeek() {
	if pk := a.peek; pk != nil {
		a.dropPreview(pk.view)
		pk.view.gone = true
		a.peek = nil
	}
}

// keepPeek keeps the popup's file, as it is (its text, its scroll and
// mode, its unsaved changes), in an editor pane split beside the pane it
// was over, right of it or below it; in the editor tab when that pane is
// gone.
func (a *App) keepPeek(vertical bool) {
	pk := a.peek
	if pk == nil {
		return
	}
	over := pk.over
	at := -1
	for i, t := range a.tabs {
		if t == over.Tab {
			at = i
		}
	}
	if over.closed || over.Node == nil || at < 0 {
		a.keepPeekTab()
		return
	}
	a.peek = nil
	a.selectTab(at)
	a.splitWith(over, &Pane{ID: a.id(), Kind: paneEditor, edit: pk.view}, vertical)
}

// keepPeekTab keeps the popup's file, as it is, in the editor tab.
func (a *App) keepPeekTab() {
	pk := a.peek
	if pk == nil {
		return
	}
	t := a.editorTabFor(dirName(pk.view.path))
	if t == nil {
		return
	}
	a.peek = nil
	a.putInTab(t, &Pane{ID: a.id(), Kind: paneEditor, edit: pk.view})
}

// peekHost is the popup as the place of its file view: its buttons keep
// the file in a split or the editor tab, fill the window, or close it,
// as Escape does; links to other files show them in the popup.
func (a *App) peekHost(pk *filePeek) *fileHost {
	h := &fileHost{focused: true, zoomed: pk.big, escape: a.closePeek}
	h.splitRight = fileAction{"Keep in a Split on the Right", &cmdSplitRight, func() { a.keepPeek(false) }}
	h.splitDown = fileAction{"Keep in a Split Below", &cmdSplitDown, func() { a.keepPeek(true) }}
	h.toTab = fileAction{"Keep in the Editor Tab", nil, a.keepPeekTab}
	zoom := "Fill the Window"
	if pk.big {
		zoom = "Restore Size"
	}
	h.zoom = fileAction{zoom, &cmdZoom, a.toggleZoom}
	h.close = fileAction{"Close", &cmdClosePane, a.closePeek}
	h.open = func(path, _ string) { a.openPeek(pk.over, path) }
	return h
}

// drawPeek draws the popup over the window: the file as an editor pane
// shows it, in a card like a pane's, and a line saying how it closes.
func (a *App) drawPeek(c *ui.Context, k *colors) {
	pk := a.peek
	if pk == nil {
		return
	}
	win := c.Root().Bounds()
	w, h := win.W*0.8, (win.H-titleH)*0.85
	if pk.big {
		w, h = win.W-24, win.H-titleH-24
	}
	ui.Overlay(c, func() {
		back := ui.Box(c.Key("peek-back")).Absolute().Fill().Background(k.backdrop)
		if back.Clicked() {
			a.later(c, a.closePeek)
		}
		place := ui.Row(c.Key("peek-place")).Absolute().Left(0).Right(0).Top(titleH).Bottom(0).Justify(ui.Center).AlignItems(ui.Center).PassThrough()
		place.Children(func() {
			card := floatingPanel(c, k, ui.Column(c.Key("peek")), false).Width(w).Height(h).Clip()
			card.Children(func() {
				file := ui.Column(c.Key(pk.view.path)).Grow(1).MinHeight(0).FillWidth()
				hint := "Click outside or press Esc to close."
				if pk.panel != nil {
					// Start each file on the popup, not the tree behind it
					// or a text caret. A click in the editor takes the keys.
					file.Focusable().FocusRing(false).AutoFocus()
					hint = "←/→ Previous or next file · " + hint
				}
				file.Children(func() {
					a.fileViewUI(c, k, pk.view, a.peekHost(pk))
				})
				ui.Text(c.Key("peek-hint"), hint).FontSize(11.5).TextColor(k.textMuted).TextAlign(ui.Center).FillWidth().
					Padding(6, 12).BorderWidth(1, 0, 0, 0).BorderColor(k.cardBorder).Shrink(0)
			})
			if card.OverlayShortcut(0, ui.KeyEscape) {
				a.later(c, a.closePeek)
			}
			if pk.panel != nil {
				if card.OverlayShortcut(0, ui.KeyLeft) {
					a.later(c, func() { a.stepPeek(pk, -1) })
				}
				if card.OverlayShortcut(0, ui.KeyRight) {
					a.later(c, func() { a.stepPeek(pk, 1) })
				}
			}
		})
	})
}
