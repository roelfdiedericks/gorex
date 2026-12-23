package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"gorex/internal/markdown"
)

// The Markdown preview of an editor pane: a web view showing the
// buffer rendered to HTML, the host's files served to it, and its links
// taken by the app.

//go:embed assets/preview
var previewAssets embed.FS

// assetOrigin is where the page finds gorex-asset:// from: the scheme
// itself, but on Windows and Android, where custom schemes are served at
// http(s)://<scheme>.localhost and a page can't name the scheme itself.
var assetOrigin = "gorex-asset://localhost"

const (
	modePreview = "preview"
	modeView    = "view"
	// previewDebounce is how long after an edit the preview renders.
	previewDebounce = 150 * time.Millisecond
	// previewFileCap is the most bytes the file protocol serves of one
	// file, as an image in a README, or a document shown by itself.
	previewFileCap = 128 << 20
	// previewCaretReach is how far below the editor's top line the caret
	// may stay as the editor follows the page; further, it comes along.
	previewCaretReach = 40
)

// hostFileCSP makes every document of the host's the engine shows
// script-free: its styles, images and fonts load, from the web too, but
// nothing in it runs, fetches or submits, and it gets a throwaway
// origin. Subresources of the Markdown page are unaffected.
const hostFileCSP = "sandbox; default-src * data: blob: 'unsafe-inline'; script-src 'none'; connect-src 'none'; form-action 'none'"

// backMarker is the URL a document shown by itself goes to on Escape,
// by the preload script: the pane takes it as Back.
const backMarker = "/?gorex-back"

// preloadScript runs in every document the pane's web view loads: Escape
// in one shown by itself asks for the document back, unless the page
// took the key (the lightbox closing).
const preloadScript = `document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && !e.defaultPrevented) {
    e.preventDefault(); // Don't also forward the same Escape to the native popup.
    location.href = new URL("` + backMarker + `", location.href).href;
  }
});`

// viewable is how the engine shows a file by its name: "image" in
// GoRex's viewer page, "document" by the engine itself (PDF, HTML,
// video, audio), "capture" in webshark (capture.go), or "" for the
// editor's text check.
func viewable(name string) string {
	if isCapture(name) {
		return "capture"
	}
	switch strings.ToLower(path.Ext(strings.ReplaceAll(name, `\`, "/"))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".avif", ".ico", ".svg":
		return "image"
	case ".pdf", ".html", ".htm", ".xhtml", ".mp4", ".webm", ".mov", ".mp3", ".wav", ".ogg", ".oga", ".m4a", ".flac":
		return "document"
	}
	return ""
}

// previewState is a file view's preview: its web view and page, made as
// the view first enters Preview and kept, hidden while the view shows the
// editor and across the Markdown files its pane shows, until the view
// closes or moves on to another kind of file; and the render in flight.
type previewState struct {
	// owner is the view the page is of: the pane's next one takes it.
	owner   *fileView
	web     *mygo.WebView
	loaded  bool   // the page is loaded
	version uint64 // the buffer version rendered last
	path    string // the file rendered last
	base    string // the directory the page resolves relative URLs in
	due     bool   // a render is scheduled
	busy    bool   // a render is in flight
	again   bool   // the buffer changed during it
	dark    bool
	navOff  func()
	// showing is a file the page shows instead of the document: the
	// pane's own in View, or one a link opened, which Back leaves.
	showing string
	// title is what the page shown says of itself, for the status line:
	// the viewer page reports the image's kind and size.
	title string
	// caretLine is where the caret was as the pane last left Preview, or
	// -1: coming back scrolls the page only when the caret moved.
	caretLine int
	// phase says what the preview waits on until the page shows the
	// text, or what went wrong, in the pane's status line.
	phase string
}

// isMarkdown reports whether a file's name is a Markdown file's.
func isMarkdown(name string) bool {
	switch strings.ToLower(path.Ext(strings.ReplaceAll(name, `\`, "/"))) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx":
		return true
	}
	return false
}

// registerProtocols serves the preview's page and the host's files to
// web views: gorex-asset://localhost/<file> from the embedded assets,
// gorex-file://localhost/<path> through the window's server. (MyGo serves
// custom schemes at localhost only: on Windows they become
// http://<scheme>.localhost/.)
func (a *App) registerProtocols() {
	assets, err := fs.Sub(previewAssets, "assets/preview")
	if err != nil {
		log.Fatal(err)
	}
	mygo.Protocol.HandleFunc("gorex-asset", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "chroma.css" {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Write([]byte(markdown.CSS("github", "github-dark")))
			return
		}
		http.ServeFileFS(w, r, assets, name)
	})
	mygo.Protocol.HandleFunc("gorex-file", a.serveHostFile)
	mygo.Protocol.HandleFunc("gorex-shark", a.serveShark)
}

// serveHostFile answers a gorex-file request with the host's file, read
// through the window's server, script-free for the engine.
func (a *App) serveHostFile(w http.ResponseWriter, r *http.Request) {
	p := hostPathOf(r.URL)
	if r.URL.Path == "/favicon.ico" { // the engine's, on a file shown by itself
		http.NotFound(w, r)
		return
	}
	client := a.client
	if client == nil || p == "" {
		log.Printf("preview: file %s: not connected", r.URL)
		http.Error(w, "not connected", http.StatusServiceUnavailable)
		return
	}
	fd, err := client.ReadFile(p, previewFileCap)
	if err != nil {
		log.Printf("preview: file %s: %v", p, err)
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(path.Ext(p))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Content-Security-Policy", hostFileCSP)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(fd.Data)
}

// fileURL is the preview's URL of a path of the host's.
func fileURL(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/… becomes /C:/…
	}
	return "gorex-file://localhost" + (&url.URL{Path: p}).EscapedPath()
}

// previewBase is a directory of the host's as a path of the page's
// origin: "/C:/docs/" or "/home/me/docs/".
func previewBase(dir string) string {
	return strings.TrimPrefix(fileURL(dir), "gorex-file://localhost") + "/"
}

// hostPathOf is the host's path a gorex-file URL names, in the host's
// separators.
func hostPathOf(u *url.URL) string {
	p := u.Path
	if hostGOOS == "windows" {
		p = strings.TrimPrefix(p, "/")
		p = strings.ReplaceAll(p, "/", `\`)
	}
	return p
}

// showPreview switches a file view into Preview, or out of it, each
// view taking up where the other was: the page scrolls to the caret's
// line, unless it is as it was left and the caret has not moved; the
// editor scrolls to the line at the top of the page.
func (a *App) showPreview(e *fileView, on bool) {
	if e == nil || e.buf == nil {
		return
	}
	if on == (e.mode == modePreview) {
		return
	}
	if on {
		e.mode = modePreview
		kept := e.preview != nil && e.preview.loaded && e.preview.showing == "" && e.preview.path == e.path
		a.ensurePreview(e)
		if e.state != nil && !(kept && e.state.CursorPos().Line == e.preview.caretLine) {
			a.previewScrollToLine(e, e.state.CursorPos().Line)
		}
	} else {
		e.mode = modeEditor
		if pv := e.preview; pv != nil {
			pv.caretLine = -1
			if e.state != nil {
				pv.caretLine = e.state.CursorPos().Line
			}
			a.editorFollowsPreview(e)
		}
	}
	e.keys = true
	a.changed()
}

// editorFollowsPreview scrolls the editor to the line at the top of the
// page, as the view leaves Preview, and brings the caret along when it
// would be far out of view, so that typing goes where the eye is.
func (a *App) editorFollowsPreview(e *fileView) {
	pv := e.preview
	if pv == nil || pv.web == nil || !pv.loaded || pv.showing != "" || e.state == nil {
		return
	}
	web := pv.web
	go func() {
		v, err := web.Page().Eval("return gorexTopLine()")
		f, ok := v.(float64)
		if err != nil || !ok {
			return
		}
		a.update(func() {
			if e.gone || e.state == nil || e.buf == nil || e.mode != modeEditor {
				return
			}
			n := e.buf.LineCount()
			line := min(int(f), n-1)
			e.state.ScrollTo(line)
			if c := e.state.CursorPos().Line; c < line || c > line+previewCaretReach {
				e.state.GoTo(editor.Pos{Line: line})
			}
			pv.caretLine = e.state.CursorPos().Line
			a.changed()
		})
	}()
}

// previewMode is the mode a Markdown file's preview opens in, by the
// setting: MyGo's, or the web view's.
func (a *App) previewMode() string {
	if a.eff.Editor.MarkdownPreview == "web" {
		return modePreview
	}
	return modeNative
}

// togglePreview takes a file view of a Markdown file from the editor to
// the setting's preview, and from either preview back to the editor.
func (a *App) togglePreview(e *fileView) {
	if e == nil || !isMarkdown(e.path) {
		return
	}
	switch {
	case e.mode == modePreview:
		a.showPreview(e, false)
	case e.mode == modeNative:
		e.mode = modeEditor
		e.keys = true
		a.changed()
	case a.previewMode() == modeNative:
		if e.buf != nil {
			e.mode = modeNative
			e.keys = true
			a.changed()
		}
	default:
		a.showPreview(e, true)
	}
}

// ensurePreview makes the view's web view and loads the page, once; a
// page showing something else loads the document again.
func (a *App) ensurePreview(e *fileView) {
	if pv := e.preview; pv != nil && pv.web != nil && !pv.web.IsDestroyed() {
		if pv.showing != "" {
			pv.showing = ""
			a.loadPreviewPage(pv)
			return
		}
		a.renderPreview(e)
		return
	}
	pv := a.makeWebView(e)
	if pv == nil {
		return
	}
	a.loadPreviewPage(pv)
}

// makeWebView makes the view's web view and page, with its handlers; nil
// when it can't, with the view back in the editor.
func (a *App) makeWebView(e *fileView) *previewState {
	if a.win == nil {
		return nil
	}
	log.Printf("preview: making the web view of %s", e.path)
	web, err := a.win.NewWebView(mygo.WebViewOptions{BackgroundColor: hexOf(a.k.bgBottom), Page: mygo.PageOptions{PreloadScript: preloadScript}})
	if err != nil {
		log.Printf("preview: %v", err)
		a.toast(ui.Toast{Title: "Can't show the file", Description: err.Error(), Type: "error"})
		e.mode = modeEditor
		return nil
	}
	pv := &previewState{owner: e, web: web, caretLine: -1}
	e.preview = pv
	// The page's view, now: the state moves to the pane's next view.
	current := func() bool { return pv.owner.preview == pv && !pv.owner.gone }
	page := web.Page()
	pv.navOff = page.OnWillNavigate(func(ev *mygo.NavigateEvent) {
		log.Printf("preview: navigating to %s (user %v)", ev.URL, ev.UserInitiated)
		if strings.HasSuffix(ev.URL, backMarker) {
			ev.PreventDefault()
			a.update(func() {
				if current() {
					a.previewBack(pv.owner)
				}
			})
			return
		}
		if !ev.UserInitiated || strings.HasPrefix(ev.URL, sharkOrigin+"/") {
			// The page's own, or webshark's moving within itself.
			return
		}
		ev.PreventDefault()
		target := ev.URL
		a.update(func() {
			if current() {
				a.followLink(pv.owner, target)
			}
		})
	})
	page.OnDidFinishLoad(func() {
		a.update(func() {
			if !current() || pv.showing != "" {
				return
			}
			log.Printf("preview: page loaded")
			pv.loaded = true
			pv.phase = "rendering…"
			a.applyPreviewTheme(pv.owner)
			pv.version, pv.path, pv.base = 0, "", ""
			a.renderPreview(pv.owner)
			a.changed()
		})
	})
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		a.update(func() {
			// A link's navigation, prevented, reports as one too.
			if !current() || pv.loaded {
				return
			}
			log.Printf("preview: page failed: %v", err)
			pv.phase = "the page failed to load: " + err.Error()
			a.changed()
		})
	})
	page.OnPageTitleUpdated(func(ev *mygo.TitleEvent) {
		title := ev.Title
		a.update(func() {
			if current() && pv.showing != "" {
				pv.title = title
				a.changed()
			}
		})
	})
	return pv
}

// loadPreviewPage loads the preview's page, at the origin of the host's
// files: the file's directory is set as its base per render.
func (a *App) loadPreviewPage(pv *previewState) {
	pv.loaded, pv.phase = false, "loading the page…"
	html, _ := previewAssets.ReadFile("assets/preview/index.html")
	log.Printf("preview: loading the page")
	pv.web.Page().LoadHTML(strings.ReplaceAll(string(html), "gorex-asset://localhost", assetOrigin), "gorex-file://localhost/")
}

// showFile puts a view in View on a file the engine shows: an image in
// GoRex's viewer page, a document by the engine itself.
func (a *App) showFile(e *fileView, path string) {
	pv := e.preview
	if pv == nil || pv.web == nil || pv.web.IsDestroyed() {
		pv = a.makeWebView(e)
		if pv == nil {
			return
		}
	}
	a.showInPage(pv, path)
}

// showInPage makes the pane's page show a file instead of its document.
func (a *App) showInPage(pv *previewState, path string) {
	pv.showing, pv.title, pv.phase = path, "", ""
	page := pv.web.Page()
	switch viewable(path) {
	case "image":
		html, _ := previewAssets.ReadFile("assets/preview/view.html")
		src, _ := json.Marshal(strings.TrimPrefix(fileURL(path), "gorex-file://localhost"))
		name, _ := json.Marshal(baseName(path))
		doc := strings.ReplaceAll(string(html), "gorex-asset://localhost", assetOrigin)
		doc = strings.Replace(doc, "/*gorex-file*/", "gorexShow("+string(src)+", "+string(name)+", "+hexOfJSON(a.k.bgBottom)+", "+hexOfJSON(a.k.text)+");", 1)
		page.LoadHTML(doc, "gorex-file://localhost/")
	case "capture":
		page.LoadURL(sharkURL(path))
	default:
		page.LoadURL(fileURL(path))
	}
}

func hexOfJSON(c ui.Color) string {
	js, _ := json.Marshal(hexOf(c))
	return string(js)
}

// previewBack takes a view's page from a file a link opened back to its
// document; with nothing to go back to (the document, or a file in
// View), Escape there is the place's: the popup closes.
func (a *App) previewBack(e *fileView) {
	pv := e.preview
	if pv == nil || pv.showing == "" || e.mode == modeView {
		if h := e.host; h != nil && h.escape != nil {
			h.escape()
		}
		return
	}
	pv.showing = ""
	a.loadPreviewPage(pv)
	a.changed()
}

// dropPreview destroys the view's web view.
func (a *App) dropPreview(e *fileView) {
	if e.preview == nil {
		return
	}
	pv := e.preview
	e.preview = nil
	if pv.navOff != nil {
		pv.navOff()
	}
	if pv.web != nil && !pv.web.IsDestroyed() {
		pv.web.Destroy()
	}
}

// renderPreview renders the buffer to the page when it changed, a moment
// after the last edit, one render at a time.
func (a *App) renderPreview(e *fileView) {
	pv := e.preview
	if pv == nil || !pv.loaded || pv.showing != "" || e.buf == nil {
		return
	}
	if pv.busy {
		pv.again = true
		return
	}
	if pv.due {
		return
	}
	pv.due = true
	time.AfterFunc(previewDebounce, func() {
		a.update(func() {
			if e.preview != pv {
				return
			}
			pv.due = false
			if e.buf == nil || pv.busy {
				return
			}
			v := e.buf.Version()
			if v == pv.version && pv.version != 0 {
				return
			}
			text := e.buf.String()
			pv.busy = true
			web := pv.web
			// Another file: its directory as the base, from the top.
			path, base := e.path, previewBase(dirName(e.path))
			code := ""
			if base != pv.base {
				bjs, _ := json.Marshal(base)
				code = "gorexSetBase(" + string(bjs) + "); "
			}
			keep := path == pv.path
			post := ""
			if m := e.marks; m != nil && m.inWeb {
				// The page read again, of the same text: the marks again.
				post = ".then(r => { " + strings.TrimPrefix(a.markLinesJS(m, a.k, false), "return ") + "; return r })"
			}
			go func() {
				html := markdown.Render(text)
				js, _ := json.Marshal(html)
				_, err := web.Page().Eval(code + fmt.Sprintf("return gorexSetContent(%s, %v)%s", js, keep, post))
				a.update(func() {
					if e.preview != pv {
						return
					}
					pv.busy = false
					if err != nil {
						log.Printf("preview: %v", err)
						pv.phase = "the page reported an error: " + err.Error()
					} else {
						pv.version, pv.path, pv.base = v, path, base
						pv.phase = ""
					}
					if pv.again {
						pv.again = false
						a.renderPreview(e)
					}
				})
			}()
		})
	})
}

// previewChanged tells a view's preview that its buffer changed, which
// renders again after a moment.
func (a *App) previewChanged(e *fileView) {
	if e != nil && e.mode == modePreview && e.preview != nil {
		a.renderPreview(e)
	}
}

// applyPreviewTheme gives the page the window's colors and fonts.
func (a *App) applyPreviewTheme(e *fileView) {
	pv := e.preview
	if pv == nil || !pv.loaded || a.win == nil {
		return
	}
	dark := a.dark
	pv.dark = dark
	k := a.k
	font := a.editorFont()
	vars := map[string]string{
		"bg":        hexOf(k.bgBottom),
		"text":      hexOf(k.text),
		"muted":     hexOf(k.textMuted),
		"accent":    hexOf(k.busy),
		"danger":    hexOf(k.attention),
		"code-font": fmt.Sprintf("%q, ui-monospace, Consolas, Menlo, monospace", font.Family),
	}
	js, _ := json.Marshal(vars)
	mermaid := is(a.eff.Editor.Mermaid)
	web := pv.web
	// The window's own background follows the system's appearance, not
	// the app's: the web view paints the theme's.
	web.SetBackgroundColor(hexOf(k.bgBottom))
	go func() {
		if _, err := web.Page().Eval(fmt.Sprintf("gorexSetTheme(%v, %s); gorexSetMermaid(%v); return true", dark, js, mermaid)); err != nil {
			log.Printf("preview: theme: %v", err)
		}
	}()
}

// previewThemeChanged re-themes every preview, as the appearance or the
// settings change.
func (a *App) previewThemeChanged() {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.Kind == paneEditor && p.edit.preview != nil {
				a.applyPreviewTheme(p.edit)
			}
		}
	}
	if pk := a.peek; pk != nil && pk.view.preview != nil {
		a.applyPreviewTheme(pk.view)
	}
}

// followLink takes a link the preview's page navigated to: the web's
// open with the system, the host's files open as the place showing the
// view opens them.
func (a *App) followLink(e *fileView, raw string) {
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	switch u.Scheme {
	case "http", "https", "mailto":
		mygo.Shell.OpenExternal(raw)
		return
	case "gorex-file", "file":
	case "gorex-asset", "about", "":
		return
	default:
		mygo.Shell.OpenExternal(raw)
		return
	}
	target := hostPathOf(u)
	if target == "" {
		return
	}
	a.openHostPath(e, target, u.Fragment)
}

// openHostPath opens a path of the host's from a preview: a folder in the
// browser of the place showing the view, a file the engine shows in the
// page itself when it shows the page, and any other file as the place
// opens it (an editor tab: Markdown in Preview, text in the editor,
// anything else in hex).
func (a *App) openHostPath(e *fileView, target, fragment string) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		fi, err := client.Stat(target)
		a.update(func() {
			h := e.host
			switch {
			case e.gone || h == nil:
			case err != nil:
				a.toast(ui.Toast{Title: "Not found on " + a.hostName(), Description: target, Type: "error"})
			case fi.Dir:
				if h.reveal != nil {
					h.reveal(target)
				}
			case viewable(target) != "" && e.preview != nil && e.preview.web != nil && e.mode == modePreview:
				// The engine shows it in the page; Back or Escape returns.
				a.showInPage(e.preview, target)
				a.changed()
			default:
				if h.open != nil {
					h.open(target, fragment)
				}
			}
		})
	}()
}

// previewWhenLoaded puts a view into the setting's preview once its file
// is read, and scrolls to a fragment.
func (a *App) previewWhenLoaded(e *fileView, fragment string) {
	if e.buf == nil {
		e.previewOnLoad, e.previewFragment = true, fragment
		return
	}
	if a.previewMode() == modeNative {
		e.mode, e.keys, e.previewFragment = modeNative, true, fragment
		a.changed()
		return
	}
	a.showPreview(e, true)
	if fragment != "" {
		a.previewScrollTo(e, fragment)
	}
}

// previewScrollTo scrolls a preview to a heading's id, previewScrollToLine
// to a source line: at once when the page shows the buffer as it is,
// else once the render due has run.
func (a *App) previewScrollTo(e *fileView, id string) {
	js, _ := json.Marshal(id)
	a.previewEval(e, "return gorexScrollTo("+string(js)+")")
}

func (a *App) previewScrollToLine(e *fileView, line int) {
	a.previewEval(e, fmt.Sprintf("return gorexScrollToLine(%d)", line))
}

func (a *App) previewEval(e *fileView, code string) {
	pv := e.preview
	if pv == nil || pv.web == nil {
		return
	}
	web := pv.web
	settled := previewSettled(e)
	go func() {
		if !settled {
			time.Sleep(previewDebounce + 250*time.Millisecond)
		}
		web.Page().Eval(code)
	}()
}

// previewSettled reports whether a view's page shows its buffer as it is,
// with no render due or running.
func previewSettled(e *fileView) bool {
	pv := e.preview
	return pv != nil && pv.web != nil && pv.loaded && !pv.due && !pv.busy && e.buf != nil && pv.version == e.buf.Version() && pv.path == e.path
}
