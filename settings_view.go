package main

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/openssh"
)

// settingsUI is the state of the settings dialogue: a sidebar of pages in
// two scopes, the current host's and this PC's Defaults, and a search
// over every row of both.
type settingsUI struct {
	open  bool
	page  string // "host/Terminal", "defaults/General", "defaults/Hosts"
	query string
	// reveal is the key of a row to scroll into view in the next frame,
	// and flashed when each row was last revealed, to flash it.
	reveal  string
	flashed map[string]time.Time
	scroll  ui.ScrollState
	// lastHit is the search result chosen last, kept marked.
	lastHit string
	// paged is whether a narrow window shows a page, rather than the
	// list of pages, which takes the window's width there; pick is the
	// page tapped in that list, "" until one is.
	paged bool
	pick  string
	// copyFrom is the source chosen on the Hosts page, and copyMsg how
	// the last copy went.
	copyFrom, copyMsg string
	// agent says which ssh agent GoRex's ssh uses and what keys it holds,
	// on the Hosts page (refreshAgent): agentUsed its choice of the ssh
	// agent row, and agentOK whether it answered.
	agent     string
	agentUsed string
	agentOK   bool
	themes    themesUI
	// fonts are the font rows' choices: this PC's monospaced families;
	// uiFonts all its families, for the surfaces' text.
	fonts, uiFonts []string
	// lastTint is the custom tint seen last, which choosing Custom starts
	// from.
	lastTint string
}

// scope is where a page's values live.
const (
	scopeHost     = "host"
	scopeDefaults = "defaults"
)

var sections = []string{"Appearance", "Terminal", "OMP", "Browser", "Editor", "Shell", "General"}

// pageTitle is a page's name in the sidebar and its header.
func pageTitle(page string) string {
	if page == "OMP" {
		return "OMP Settings"
	}
	return page
}

// pagesOf lists the sidebar's pages of a scope: the sections with rows in
// that scope, and Hosts under the Defaults, with Keys where GoRex has keys
// of its own. A serial port's window has no Shell page of its own: its
// session runs no shell.
func (a *App) pagesOf(scope string) []string {
	var ps []string
	for _, sec := range sections {
		if sec == "Shell" && scope == scopeHost && a.bind.serial != "" {
			continue
		}
		for _, f := range fields {
			if f.section == sec && f.inScope(scope) {
				ps = append(ps, sec)
				break
			}
		}
	}
	if scope == scopeDefaults {
		ps = append(ps, "Hosts")
		if ownKeys {
			ps = append(ps, "Keys")
		}
	}
	return ps
}

// inScope reports whether a field is edited in a scope: look fields in
// both, host fields on the host, pc fields in the Defaults.
func (f field) inScope(scope string) bool {
	if f.os != "" && !slices.Contains(strings.Split(f.os, ","), runtime.GOOS) {
		return false
	}
	switch f.kind {
	case "host":
		return scope == scopeHost
	case "pc":
		return scope == scopeDefaults
	}
	return true
}

func (a *App) openSettings() {
	s := &a.settings
	s.open, s.query, s.paged = true, "", false
	if s.page == "" {
		s.page = scopeHost + "/Appearance"
	}
	s.copyMsg = ""
	a.refreshAgent()
	a.remotes = loadRemotes()
	a.refreshKeys()
	a.focusReq = nil
	// The monospaced families this PC has, but the icons, and the generic
	// name, which always resolves; for the surfaces' text, every family,
	// the system's UI font first.
	s.fonts, s.uiFonts = s.fonts[:0], append(s.uiFonts[:0], "system-ui")
	for _, f := range ui.FontFamilies() {
		if f.Name == symbolsFont {
			continue
		}
		if f.Monospaced {
			s.fonts = append(s.fonts, f.Name)
		}
		s.uiFonts = append(s.uiFonts, f.Name)
	}
	s.fonts = append(s.fonts, "monospace")
}

// showSetting opens the settings at a row, revealed and flashed.
func (a *App) showSetting(scope string, f field) {
	s := &a.settings
	s.page = scope + "/" + f.section
	s.reveal = scope + "/" + f.key
	s.paged = true
	if s.flashed == nil {
		s.flashed = map[string]time.Time{}
	}
	s.flashed[s.reveal] = time.Now()
}

// settingsDialog draws the settings over the window.
func (a *App) settingsDialog(c *ui.Context, k *colors) {
	s := &a.settings
	if !s.open {
		if s.themes.open {
			a.endThemePreview(false)
		}
		return
	}
	w, h := float32(760), float32(520)
	if r := c.Root().Bounds(); r.W > 0 {
		w, h = min(w, r.W-24), min(h, r.H-24)
	}
	dialog(c, k, &s.open, w, h, func(ui.Element) {
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if !narrow(c) || !s.paged {
				a.settingsSidebar(c, k)
			}
			if narrow(c) && !s.paged {
				return
			}
			if s.themes.open {
				a.themePicker(c, k)
			} else {
				a.settingsPage(c, k)
			}
		})
	})
}

// settingsSidebar is the search field and the pages, or the search's
// results.
func (a *App) settingsSidebar(c *ui.Context, k *colors) {
	s := &a.settings
	list := ui.Column(c).FillHeight().Padding(12, 10).Gap(8).Background(k.hover)
	if narrow(c) {
		list.Grow(1)
	} else {
		list.Width(210).Shrink(0)
	}
	list.Children(func() {
		if narrow(c) {
			// The sheet's title, and Close, which the dialog gives the
			// focus as it opens: in the search field, the keyboard
			// would come up over the list of pages.
			ui.Row(c).Padding(4, 4, 0, 6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Settings").FontSize(16).FontWeight(700).TextColor(k.text).Grow(1)
				if iconButton(c, k, "x", "Close", 26, 14).Focusable().Clicked() {
					s.open = false
				}
			})
		}
		sf := ui.SearchField(c, &s.query).Placeholder("Search settings")
		if !s.themes.open && !narrow(c) && !a.focusedOnce(c, "settings-search") {
			sf.Focus()
		}
		hostLabel := a.hostName()
		if q := strings.TrimSpace(strings.ToLower(s.query)); q != "" {
			a.searchResults(c, k, q, hostLabel)
			return
		}
		// On a narrow window a tap on any page shows it, the one chosen
		// last too.
		sel := &s.page
		if narrow(c) {
			s.pick = ""
			sel = &s.pick
		}
		sidebar := ui.Sidebar(c, sel, func() {
			ui.SidebarSection(c, "This window · "+hostLabel, nil, func() {
				for _, p := range a.pagesOf(scopeHost) {
					ui.SidebarItem(c, scopeHost+"/"+p, icon(pageGlyph(p)), pageTitle(p))
				}
			})
			ui.SidebarSection(c, "Defaults · "+thisMachine(), nil, func() {
				for _, p := range a.pagesOf(scopeDefaults) {
					ui.SidebarItem(c, scopeDefaults+"/"+p, icon(pageGlyph(p)), pageTitle(p))
				}
			})
		}).Grow(1).Label("Settings pages")
		if sidebar.Changed() {
			s.themes.open = false
			if narrow(c) {
				s.page, s.paged = *sel, true
			}
		}
	})
}

func pageGlyph(page string) string {
	switch page {
	case "Appearance":
		return "sparkles"
	case "Terminal":
		return "square-terminal"
	case "OMP":
		return "bot"
	case "Browser":
		return "globe"
	case "Editor":
		return "file-pen"
	case "Shell":
		return "terminal"
	case "General":
		return "settings-2"
	case "Hosts":
		return "server"
	case "Keys":
		return "key-round"
	}
	return "circle-dot"
}

// focusedOnce reports whether something was focused for key already, and
// records that it is now: AutoFocus once per opening.
func (a *App) focusedOnce(c *ui.Context, key string) bool {
	s := &a.settings
	if s.flashed == nil {
		s.flashed = map[string]time.Time{}
	}
	if _, ok := s.flashed["focus/"+key]; ok {
		return true
	}
	s.flashed["focus/"+key] = time.Now()
	return false
}

// searchResults lists the rows matching q, page by page, in both scopes.
func (a *App) searchResults(c *ui.Context, k *colors, q, hostLabel string) {
	s := &a.settings
	n := 0
	ui.Scroll(c).Grow(1).Children(func() {
		for _, scope := range []string{scopeHost, scopeDefaults} {
			label := "This window · " + hostLabel
			if scope == scopeDefaults {
				label = "Defaults · " + thisMachine()
			}
			for _, page := range a.pagesOf(scope) {
				var hits []field
				for _, f := range fields {
					if f.section == page && f.inScope(scope) && fuzzy(strings.ToLower(f.label+" "+f.group+" "+pageTitle(page)), q) {
						hits = append(hits, f)
					}
				}
				if len(hits) == 0 {
					continue
				}
				if n == 0 {
					ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(700).TextColor(k.textFaint).Padding(6, 8, 2, 8)
				} else {
					ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(700).TextColor(k.textFaint).Padding(10, 8, 2, 8)
				}
				ui.Text(c, pageTitle(page)).FontSize(13).FontWeight(600).TextColor(k.text).Padding(4, 8)
				for _, f := range hits {
					n++
					key := scope + "/" + f.key
					row := ui.Row(c.Key(key)).Height(26).Padding(0, 8, 0, 20).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
						Role(ui.RoleButton).Label(f.label)
					if s.reveal == key || s.page == scope+"/"+page && s.lastHit == key {
						row.Background(k.panelSel)
					} else if row.Hovered() {
						row.Background(k.pressed)
					}
					if row.Clicked() {
						s.lastHit = key
						s.themes.open = false
						a.showSetting(scope, f)
					}
					row.Children(func() {
						ui.Text(c, f.label).FontSize(12.5).TextColor(k.text).SingleLine().Ellipsis("…")
					})
				}
			}
		}
		if n == 0 {
			ui.Text(c, "No settings match.").FontSize(12.5).TextColor(k.textFaint).Padding(8)
		}
	})
}

// settingsPage draws the page the sidebar chose: a header saying the
// scope, then the rows in cards by group.
func (a *App) settingsPage(c *ui.Context, k *colors) {
	s := &a.settings
	scope, page, _ := strings.Cut(s.page, "/")
	hostLabel := a.hostName()
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Column(c).Padding(18, 22, 12, 22).Gap(4).Shrink(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				if narrow(c) && iconButton(c, k, "arrow-left", "Settings", 26, 15).Clicked() {
					s.paged, s.themes.open = false, false
				}
				ui.Text(c, pageTitle(page)).FontSize(16).FontWeight(700).TextColor(k.text).Grow(1)
				if iconButton(c, k, "x", "Close", 26, 14).Clicked() {
					s.open = false
				}
			})
			where := "Defaults · " + thisMachine() + " · hosts that don't set a value use these"
			switch {
			case scope == scopeHost:
				where = "This window · " + hostLabel + " · set here, these apply to this host from any PC"
				if a.client == nil {
					where = "This window · " + hostLabel + " · not connected, so these settings can't be changed now"
				}
			case page == "Hosts" || page == "Keys":
				// Lists, not values a host can set over.
				where = "Defaults · " + thisMachine()
			}
			ui.Text(c, where).FontSize(12).TextColor(k.textFaint).SingleLine().Ellipsis("…")
			if a.settingsErr != "" {
				ui.Text(c, a.settingsErr).FontSize(12).TextColor(ui.Hex("#ef4444"))
			}
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(14, 22, 18, 22).TrackScroll(&s.scroll).Children(func() {
			switch page {
			case "Hosts":
				a.hostsPage(c, k)
				return
			case "Keys":
				a.keysPage(c, k)
				return
			}
			a.sectionRows(c, k, scope, page)
		})
	})
}

// sectionRows draws the rows of a section in a scope, grouped in cards.
func (a *App) sectionRows(c *ui.Context, k *colors, scope, section string) {
	var groups []string
	byGroup := map[string][]field{}
	for _, f := range fields {
		if f.section != section || !f.inScope(scope) {
			continue
		}
		if _, ok := byGroup[f.group]; !ok {
			groups = append(groups, f.group)
		}
		byGroup[f.group] = append(byGroup[f.group], f)
	}
	ui.Column(c).Gap(18).Children(func() {
		for _, g := range groups {
			ui.Column(c.Key(g)).Gap(8).Children(func() {
				ui.Text(c, g).FontSize(13).FontWeight(700).TextColor(k.text)
				ui.Column(c).Radius(10).Background(k.hover).Clip().Children(func() {
					for i, f := range byGroup[g] {
						if i > 0 {
							ui.Divider(c).Margin(0, 14)
						}
						a.settingRow(c, k, scope, f)
					}
				})
				if note := a.groupNote(scope, byGroup[g]); note != "" {
					ui.Text(c, note).FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
				}
			})
		}
	})
}

// groupNote says, under a card on a host page, which look rows the host
// sets and which it inherits.
func (a *App) groupNote(scope string, fs []field) string {
	if scope != scopeHost {
		return ""
	}
	var set, inherited, only []string
	for _, f := range fs {
		switch {
		case f.kind == "host":
			only = append(only, strings.ToLower(f.label))
		case f.isSet(&a.host):
			set = append(set, strings.ToLower(f.label))
		default:
			inherited = append(inherited, strings.ToLower(f.label))
		}
	}
	var parts []string
	if len(set) > 0 {
		parts = append(parts, "Set for this host: "+strings.Join(set, ", ")+".")
	}
	if len(inherited) > 0 {
		parts = append(parts, "Inherited from Defaults: "+strings.Join(inherited, ", ")+".")
	}
	if len(only) > 0 {
		parts = append(parts, "This host only: "+strings.Join(only, ", ")+".")
	}
	return strings.Join(parts, " ")
}

// settingRow draws one row: the label, the control, and on a host page
// the row's state with Reset when the host sets a look field.
func (a *App) settingRow(c *ui.Context, k *colors, scope string, f field) {
	s := &a.settings
	key := scope + "/" + f.key
	row := ui.Row(c.Key(f.key)).MinHeight(40).Padding(6, 14).Gap(12).AlignItems(ui.Center).
		Transition(ui.ElementTransition{Colors: true, Duration: 900 * time.Millisecond})
	if narrow(c) {
		// The control goes under its label when the two don't fit.
		row.Wrap()
	}
	if at, ok := s.flashed[key]; ok && time.Since(at) < 1500*time.Millisecond {
		if time.Since(at) < 120*time.Millisecond {
			row.Background(ui.Hex("#2e6fd0").Alpha(0.35))
		}
		c.Invalidate()
	}
	if s.reveal == key {
		row.ScrollIntoView()
		s.reveal = ""
	}
	disabled := scope == scopeHost && a.client == nil
	row.Children(func() {
		if f.note == "" {
			ui.Text(c, f.label).FontSize(13).TextColor(k.text).Grow(1).MinWidth(0)
		} else {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, f.label).FontSize(13).TextColor(k.text)
				ui.Text(c, f.note).FontSize(11.5).TextColor(k.textMuted)
			})
		}
		if disabled {
			ui.Text(c, a.rowValue(scope, f)).FontSize(12.5).TextColor(k.textFaint)
			return
		}
		a.settingControl(c, k, scope, f)
		if scope == scopeHost && f.kind == "look" {
			if f.isSet(&a.host) {
				if textButton(c, k, "Reset").Tooltip("Go back to the value in Defaults").Clicked() {
					f.clear(&a.host)
					a.settingsChanged(true)
				}
			} else {
				ui.Text(c, "inherited").FontSize(11.5).TextColor(k.textFaint).Shrink(0)
			}
		}
	})
}

// rowValue shows a field's effective value as text, for a page that can't
// be edited.
func (a *App) rowValue(scope string, f field) string {
	v := f.value(a.shown(scope))
	if v.Kind() == reflect.Pointer {
		switch {
		case v.IsNil():
			return "off"
		case v.Elem().Kind() == reflect.Int:
			return fmt.Sprint(v.Elem().Int())
		case v.Elem().Bool():
			return "on"
		}
		return "off"
	}
	return fmt.Sprint(v.Interface())
}

// shown returns the values a scope's pages show: on the host's, what the
// window has; on the Defaults', what the Defaults give on their own.
func (a *App) shown(scope string) *Settings {
	if scope == scopeDefaults {
		return &a.defEff
	}
	return &a.eff
}

// settingControl draws the control editing f in the scope's layer; a
// change applies and saves. Look rows on a host page show the effective
// value until edited, which makes the value the host's.
func (a *App) settingControl(c *ui.Context, k *colors, scope string, f field) {
	layer := &a.defaults
	if scope == scopeHost {
		layer = &a.host
	}
	changed := func() { a.settingsChanged(scope == scopeHost) }
	effv := f.value(a.shown(scope))
	target := f.value(layer)
	switch f.key {
	case "appearance.mode":
		choices(c, &target, effv, []string{"", "light", "dark"}, []string{"System", "Light", "Dark"}, changed)
	case "appearance.theme", "appearance.themeLight":
		cur := effv.String()
		ui.Text(c, cur).FontSize(12.5).TextColor(k.textMuted).MaxWidth(200).SingleLine().Ellipsis("…")
		if textButton(c, k, "Choose…").Clicked() {
			a.startThemePreview(scope, f.key == "appearance.themeLight")
		}
	case "appearance.tint":
		a.tintControl(c, k, &target, effv, changed)
	case "terminal.cursor":
		choices(c, &target, effv, []string{"block", "bar", "underline"}, []string{"Block", "Bar", "Underline"}, changed)
	case "terminal.bell":
		choices(c, &target, effv, []string{"none", "mark", "sound"}, []string{"None", "Mark the pane", "Sound"}, changed)
	case "terminal.identity":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			choices(c, &target, effv, []string{"ghostty", "gorex"}, []string{"Ghostty", "GoRex"}, changed)
			ui.Text(c, "Sent as TERM_PROGRAM. Applies to sessions started after a change.").FontSize(11).TextColor(k.textFaint)
		})
	case "browser.omp":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			choices(c, &target, effv, []string{"gorex", "chrome"}, []string{"GoRex panes", "My Chrome"}, func() {
				changed()
				a.toast(ui.Toast{Title: "omp's browser changed", Description: "The pages omp opens from now on open there, in tabs that are already open too.", Type: "info"})
			})
			note := "omp opens its pages in GoRex's browser panes, beside its tab."
			if effv.String() == "chrome" {
				note = "omp opens its pages as tabs of the Chrome profile below, with its logins, through GoRex's extension. " +
					"GoRex shows each tab as a pane."
			}
			ui.Text(c, note).FontSize(11).TextColor(k.textFaint).MaxWidth(280)
		})
	case "browser.chromeProfile":
		a.chromeProfileControl(c, k, scope, &target, effv, changed)
	case "browser.livePictures":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			stepper(c, k, &target, effv, 1, 24, 1, changed)
			ui.Text(c, "How often the pane of a Chrome tab shows a new picture of it. More pictures use more of the processor.").
				FontSize(11).TextColor(k.textFaint).MaxWidth(280)
		})
	case "shell.startIn":
		choices(c, &target, effv, []string{"current", "home"}, []string{"The current pane's directory", "Home"}, changed)
	case "shell.resume":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			choices(c, &target, effv, []string{"ask", "always", "never"}, []string{"Ask", "Always", "Never"}, changed)
			ui.Text(c, "For programs that asked to be resumed, such as omp.").FontSize(11).TextColor(k.textFaint)
		})
	case "general.startWith":
		choices(c, &target, effv, []string{"local", "lastHost"}, []string{thisMachine(), "The last host"}, changed)
	case "general.serverFallback":
		choices(c, &target, effv, []string{"ask", "folders", "plain"}, []string{"Ask", "Try other folders, then plain ssh", "Plain ssh"}, changed)
	case "hosts.agent":
		a.agentChoice(c, k, &target, effv, func() {
			changed()
			a.refreshAgent()
		})
	case "appearance.windowTitle":
		choices(c, &target, effv, []string{"host", "hostAndTab", "tab"}, []string{"Host", "Host and tab", "Tab"}, changed)
	case "appearance.windowMaterial":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			if runtime.GOOS == "darwin" {
				choices(c, &target, effv, []string{"", "sidebar", "under-window", "hud"}, []string{"None", "Sidebar", "Under window", "HUD"}, changed)
			} else {
				choices(c, &target, effv, []string{"", "mica", "acrylic", "tabbed"}, []string{"None", "Mica", "Acrylic", "Tabbed"}, changed)
				ui.Text(c, "Takes effect when GoRex restarts (Windows 11 22H2 and later).").FontSize(11).TextColor(k.textFaint)
			}
		})
	case "terminal.font":
		v := effv.String()
		if ui.Combobox(c, &v, a.settings.fonts).Width(220).Changed() {
			target.SetString(v)
			changed()
		}
	case "terminal.weight":
		v := strconv.Itoa(int(effv.Int()))
		if ui.Select(c, &v, []string{"300", "400", "500", "600", "700"}).Width(90).Changed() {
			n, _ := strconv.Atoi(v)
			target.SetInt(int64(n))
			changed()
		}
	case "terminal.size":
		stepper(c, k, &target, effv, 8, 32, 0.5, changed)
	case "terminal.lineHeight":
		stepper(c, k, &target, effv, 0.8, 1.6, 0.05, changed)
	case "terminal.scrollback":
		stepper(c, k, &target, effv, 500, 50000, 500, changed)
	case "appearance.scrollbarWidth":
		stepper(c, k, &target, effv, 4, 16, 1, changed)
	case "appearance.scrollbarMinLength":
		stepper(c, k, &target, effv, 24, 160, 8, changed)
	case "terminal.images":
		v := "Off"
		if mb := effv.Int(); mb > 0 {
			v = fmt.Sprintf("%d MB", mb)
		}
		if ui.Select(c, &v, []string{"Off", "64 MB", "128 MB", "320 MB", "1024 MB"}).Width(110).Changed() {
			mb := int64(-1)
			fmt.Sscanf(v, "%d MB", &mb)
			target.SetInt(mb)
			changed()
		}
	case "general.notifyAfter":
		stepper(c, k, &target, effv, 1, 600, 1, changed)
	case "general.reconnectAttempts":
		stepper(c, k, &target, effv, 1, 10, 1, changed)
	case "appearance.scrollSpeed":
		stepper(c, k, &target, effv, 25, 400, 25, changed)
	case "appearance.backgroundOpacity":
		// A slider in steps of 5 per cent, which the panes follow as it
		// is dragged (SetBackgroundOpacity), with its value beside it.
		v := 100.0
		if p, _ := effv.Interface().(*int); p != nil {
			v = float64(*p)
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Slider(c, &v, 0, 100).Step(5).Width(180).Changed() {
				n := int(v/5+0.5) * 5
				target.Set(reflect.ValueOf(&n))
				changed()
			}
			ui.Text(c, fmt.Sprintf("%d%%", int(v+0.5))).FontSize(12.5).TextColor(k.textMuted).Width(40).TextAlign(ui.End)
		})
	case "editor.font":
		v := effv.String()
		if ui.Combobox(c, &v, a.settings.fonts).Width(220).Placeholder(a.placeholder(f)).Changed() {
			target.SetString(v)
			changed()
		}
	case "editor.size":
		v := target
		if effv.Float() == 0 {
			effv = reflect.ValueOf(a.shown(scope).Terminal.Size)
		}
		stepper(c, k, &v, effv, 8, 32, 0.5, changed)
	case "editor.lineHeight":
		stepper(c, k, &target, effv, 1, 2, 0.05, changed)
	case "editor.diffLayout":
		choices(c, &target, effv, []string{"split", "unified"}, []string{"Side by side", "Unified"}, changed)
	case "editor.diffInline":
		choices(c, &target, effv, []string{"words", "characters", "off"}, []string{"Words", "Characters", "Off"}, changed)
	case "editor.openOn":
		choices(c, &target, effv, []string{"click", "doubleClick"}, []string{"A click", "A double click"}, changed)
	case "editor.markdownPreview":
		choices(c, &target, effv, []string{"mygo", "web"}, []string{"MyGo", "Web view"}, changed)
	case "editor.maxFile":
		v := sizeText(effv.Int())
		sizes := []string{"1 MB", "2 MB", "4 MB", "8 MB", "16 MB", "32 MB", "No limit"}
		if effv.Int() == 0 {
			v = "No limit"
		}
		if ui.Select(c, &v, sizes).Width(110).Changed() {
			var mb int64
			fmt.Sscanf(v, "%d MB", &mb)
			target.SetInt(mb << 20)
			changed()
		}
	case "omp.tsp":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			val := is(effv.Interface().(*bool))
			if ui.Switch(c, &val).Changed() {
				target.Set(reflect.ValueOf(&val))
				changed()
			}
			ui.Text(c, "Applies to sessions started after a change.").FontSize(11).TextColor(k.textFaint)
		})
	case "general.backup":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			val := is(effv.Interface().(*bool))
			if ui.Switch(c, &val).Changed() {
				target.Set(reflect.ValueOf(&val))
				changed()
			}
			ui.Text(c, "Settings, hosts and keys. Off, they also stay behind when you move to a new phone.").FontSize(11).TextColor(k.textFaint)
		})
	case "general.keepConnections":
		ui.Column(c).Gap(4).AlignItems(ui.End).Children(func() {
			val := is(effv.Interface().(*bool))
			if ui.Switch(c, &val).Changed() {
				target.Set(reflect.ValueOf(&val))
				changed()
			}
			ui.Text(c, "Android shows a notification meanwhile. Off, Android ends the connection soon after you leave GoRex, and GoRex connects again when you come back.").FontSize(11).TextColor(k.textFaint)
		})
	case "omp.font":
		// The font in use: the system's UI font until set. A combobox
		// shows no placeholder.
		v := effv.String()
		if v == "" {
			v = "system-ui"
		}
		if ui.Combobox(c, &v, a.settings.uiFonts).Width(220).Changed() {
			target.SetString(v)
			changed()
		}
	case "omp.messageSize":
		// The interface size's, in its ratio, until set, said beside it.
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if effv.Float() == 0 {
				ui.Text(c, "Follows interface size").FontSize(11.5).TextColor(k.textFaint)
				effv = reflect.ValueOf(tspMessageSize(a.shown(scope).OMP.Size))
			}
			stepper(c, k, &target, effv, 9, 28, 0.5, changed)
		})
	case "omp.size":
		stepper(c, k, &target, effv, 9, 24, 0.5, changed)
	case "omp.lineHeight":
		stepper(c, k, &target, effv, 1, 2, 0.05, changed)
	case "omp.codeFont":
		// The terminal's until set, said beside it.
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			v := effv.String()
			if v == "" {
				ui.Text(c, "Follows terminal").FontSize(11.5).TextColor(k.textFaint)
				v = a.shown(scope).Terminal.Font
			}
			if ui.Combobox(c, &v, a.settings.fonts).Width(220).Changed() {
				target.SetString(v)
				changed()
			}
		})
	case "omp.codeSize":
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if effv.Float() == 0 {
				ui.Text(c, "Follows terminal").FontSize(11.5).TextColor(k.textFaint)
				effv = reflect.ValueOf(a.shown(scope).Terminal.Size)
			}
			stepper(c, k, &target, effv, 8, 32, 0.5, changed)
		})
	case "omp.codeLigatures":
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			lig := effv.Interface().(*bool)
			if lig == nil {
				ui.Text(c, "Follows terminal").FontSize(11.5).TextColor(k.textFaint)
				lig = a.shown(scope).Terminal.Ligatures
			}
			val := is(lig)
			if ui.Switch(c, &val).Changed() {
				target.Set(reflect.ValueOf(&val))
				changed()
			}
		})
	case "omp.dockWidth":
		stepper(c, k, &target, effv, 480, 1600, 40, changed)
	case "omp.messageWidth":
		v := "No limit"
		if w := effv.Float(); w > 0 {
			v = strconv.Itoa(int(w))
		}
		if ui.Select(c, &v, []string{"No limit", "720", "800", "960", "1120", "1280", "1600"}).Width(110).Changed() {
			w := -1
			if n, err := strconv.Atoi(v); err == nil {
				w = n
			}
			target.SetFloat(float64(w))
			changed()
		}
	case "omp.spacing":
		choices(c, &target, effv, []string{"compact", "normal", "roomy"}, []string{"Compact", "Normal", "Roomy"}, changed)
	case "omp.runningColor":
		choices(c, &target, effv, []string{"orange", "amber", "purple", "blue", "green", "pink"},
			[]string{"Orange", "Amber", "Purple", "Blue", "Green", "Pink"}, changed)
	case "omp.fileClick", "omp.fileCtrlClick":
		choices(c, &target, effv, []string{"popup", "tab", "none"}, []string{"Popup", "Editor tab", "Nothing"}, changed)
	case "shell.env":
		v := target.String()
		if ui.TextArea(c, &v).Width(300).Height(64).Placeholder("KEY=value, one per line").Changed() {
			target.SetString(v)
			changed()
		}
	default:
		switch target.Kind() {
		case reflect.Pointer: // *bool
			val := is(effv.Interface().(*bool))
			if ui.Switch(c, &val).Changed() {
				target.Set(reflect.ValueOf(&val))
				changed()
			}
		case reflect.String:
			v := target.String()
			in := ui.TextInput(c, &v).Width(260)
			if ph := a.placeholder(f); ph != "" {
				in.Placeholder(ph)
			}
			if in.Changed() {
				target.SetString(v)
				changed()
			}
		default:
			ui.Text(c, fmt.Sprint(effv.Interface())).FontSize(12.5).TextColor(k.textMuted)
		}
	}
}

// placeholder is what a host row shows when empty: the host's own.
func (a *App) placeholder(f field) string {
	switch f.key {
	case "shell.command":
		if a.hello.Host.GOOS == "windows" {
			return "PowerShell, or $SHELL"
		}
		return "the login shell, $SHELL"
	case "appearance.name":
		return a.ownHostName()
	case "terminal.font":
		return "JetBrains Mono"
	case "editor.font":
		return "same as the terminal"
	case "editor.wrapGuides":
		return "100"
	}
	return ""
}

// choices is a segmented control over values, showing labels; the
// effective value shows until a choice sets the layer's.
func choices(c *ui.Context, target *reflect.Value, eff reflect.Value, values, labels []string, changed func()) {
	sel := 0
	for i, v := range values {
		if v == eff.String() {
			sel = i
		}
	}
	if ui.Segmented(c, &sel, labels...).Changed() {
		target.SetString(values[sel])
		changed()
	}
}

// stepper edits a number, as a stepper beside its value: the effective
// value, until a step sets the layer's.
func stepper(c *ui.Context, k *colors, target *reflect.Value, eff reflect.Value, lo, hi, step float64, changed func()) {
	v := numberOf(eff)
	decimals := 0
	for s := step; s < 1 && decimals < 4; s *= 10 {
		decimals++
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, strconv.FormatFloat(v, 'f', decimals, 64)).FontSize(13).TextColor(k.text).Width(56).SingleLine()
		if ui.Stepper(c, &v, lo, hi, step).Changed() {
			setNumber(target, roundTo(v, step))
			changed()
		}
	})
}

// numberOf reads an int or float field as float64.
func numberOf(v reflect.Value) float64 {
	switch v.Kind() {
	case reflect.Int, reflect.Int64:
		return float64(v.Int())
	case reflect.Float32, reflect.Float64:
		return v.Float()
	}
	return 0
}

func setNumber(v *reflect.Value, n float64) {
	switch v.Kind() {
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(n))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(n)
	}
}

func roundTo(v, step float64) float64 {
	n := v / step
	return float64(int64(n+0.5*sign(n))) * step
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// tintControl chooses the window's background: neutral, the app's own,
// or custom colors, a top and a bottom one, mixed into the gradient.
func (a *App) tintControl(c *ui.Context, k *colors, target *reflect.Value, eff reflect.Value, changed func()) {
	top, bottom, kind := parseTint(eff.String())
	if kind == "custom" {
		a.settings.lastTint = eff.String()
	}
	ui.Column(c).Gap(8).AlignItems(ui.End).Children(func() {
		kinds := []string{"none", "gorex", "custom"}
		sel := slices.Index(kinds, kind)
		if ui.Segmented(c, &sel, "None", "GoRex", "Custom").Changed() {
			v := kinds[sel]
			if v == "custom" {
				v = a.settings.lastTint
				if v == "" {
					v = "#2e6fd0"
				}
			}
			target.SetString(v)
			changed()
		}
		if kind != "custom" {
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			edited := ui.ColorWell(c.Key("top"), &top).Changed()
			ui.Text(c, "→").FontSize(13).TextColor(k.textFaint)
			edited = ui.ColorWell(c.Key("bottom"), &bottom).Changed() || edited
			if edited {
				v := hexOf(top)
				if b := hexOf(bottom); b != v {
					v += "," + b
				}
				target.SetString(v)
				changed()
			}
		})
	})
}

// hexOf formats a color as #rrggbb.
func hexOf(col ui.Color) string {
	s := col.SRGB()
	return fmt.Sprintf("#%02x%02x%02x", s.R, s.G, s.B)
}

// refreshAgent finds, in the background, which ssh agent GoRex's ssh
// uses, whether it answers and how many keys it holds, for the Hosts page.
func (a *App) refreshAgent() {
	win := a.win
	go func() {
		msg, used, ok := agentStatus()
		set := func() {
			s := &a.settings
			s.agent, s.agentUsed, s.agentOK = msg, used, ok
			a.changed()
		}
		if win == nil {
			set()
			return
		}
		win.Update(set)
	}()
}

// agentStatus says which agent GoRex's ssh uses and how many keys it
// holds, as a sentence, with the choice of the ssh agent row that agent
// is (openssh.AgentPageant or AgentWindows; "" for SSH_AUTH_SOCK's) and
// whether it answered; nothing outside Windows, which has no choice of
// agent.
func agentStatus() (msg, used string, ok bool) {
	if runtime.GOOS != "windows" {
		return "", "", false
	}
	name, sock := openssh.AgentInUse()
	switch name {
	case "Pageant":
		used = openssh.AgentPageant
	case "Windows ssh-agent":
		used = openssh.AgentWindows
	}
	if _, running := openssh.PageantPipe(); !running && name != "Pageant" {
		msg = "Pageant isn't running. "
	}
	type listed struct {
		n   int
		err error
	}
	done := make(chan listed, 1)
	go func() {
		keys, err := openssh.AgentKeys(sock)
		done <- listed{len(keys), err}
	}()
	select {
	case l := <-done:
		switch {
		case l.err != nil:
			msg += name + " isn't running, so ssh asks for your key's passphrase each time it connects. "
		case l.n == 1:
			msg += "Using " + name + ". It holds 1 key. "
			ok = true
		default:
			msg += "Using " + name + ". It holds " + strconv.Itoa(l.n) + " keys. "
			ok = true
		}
	case <-time.After(5 * time.Second):
		msg += "Using " + name + ", but it doesn't answer. "
	}
	return msg, used, ok
}

// agentChoice is the ssh agent row's control: the theme's segmented
// control, whose segment of the agent ssh uses now has a dot, green when
// it answers, else red, as Automatic picks one of the other two.
func (a *App) agentChoice(c *ui.Context, k *colors, target *reflect.Value, eff reflect.Value, changed func()) {
	s := &a.settings
	t := c.Theme()
	values := []string{openssh.AgentAuto, openssh.AgentPageant, openssh.AgentWindows}
	labels := []string{"Automatic", "Pageant", "Windows ssh-agent"}
	sel := max(slices.Index(values, eff.String()), 0)
	parts := ui.SegmentedBase(c, &sel, len(values))
	parts.Track.AlignItems(ui.Stretch).Padding(t.Space(0.5)).Gap(t.Space(0.5)).Radius(t.Radius).
		Background(t.Surface).Border(1, t.Border)
	parts.Track.Children(func() {
		for i, label := range labels {
			seg := parts.Segment(i).Padding(t.Space(1), t.Space(3)).Radius(max(t.Radius-t.Space(0.5), 0)).
				Gap(t.Space(1.5)).AlignItems(ui.Center)
			switch {
			case i == sel:
				// Raised from the track, as Segmented's chosen one.
				bg := t.Background
				if t.Dark {
					bg = t.SurfacePressed
				}
				seg.Background(bg).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.12))
			case seg.Pressed():
				seg.Background(t.SurfacePressed)
			case seg.Hovered():
				seg.Background(t.SurfaceHover)
			}
			seg.Children(func() {
				ui.Text(c, label).TextColor(t.Text).SingleLine()
				if values[i] == s.agentUsed {
					dot := k.busy
					if !s.agentOK {
						dot = ui.Hex("#ef4444")
					}
					ui.Box(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
				}
			})
		}
	})
	if parts.Track.Changed() {
		target.SetString(values[sel])
		changed()
	}
}

// hostsPage lists the known hosts, with Forget, and copies a look between
// hosts and the Defaults.
func (a *App) hostsPage(c *ui.Context, k *colors) {
	s := &a.settings
	ui.Column(c).Gap(18).Children(func() {
		// This PC's ssh agent (Windows): its row, and which agent ssh
		// uses now, with how many keys.
		for _, f := range fields {
			if f.key != "hosts.agent" || !f.inScope(scopeDefaults) {
				continue
			}
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, f.group).FontSize(13).FontWeight(700).TextColor(k.text)
				ui.Column(c).Radius(10).Background(k.hover).Clip().Children(func() {
					a.settingRow(c, k, scopeDefaults, f)
				})
				ui.Text(c, s.agent+"Automatic uses Pageant (or Kageant from KiTTY) when it is running. Then the keys loaded in it log you in to hosts, and Forward ssh agent passes them on. Otherwise, Automatic uses the ssh-agent built into Windows. A change applies from the next connection.").
					FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
			})
		}
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Known hosts").FontSize(13).FontWeight(700).TextColor(k.text).Grow(1)
				if textButton(c, k, "Add Host…").Clicked() {
					a.later(c, func() { a.editHost("", true) })
				}
			})
			ui.Column(c).Radius(10).Background(k.hover).Clip().Children(func() {
				if len(a.remotes) == 0 {
					ui.Text(c, "No hosts yet. Add one with Add Host…, or connect to one: type ssh user@host in the palette, or run gorex ssh user@host.").
						FontSize(12.5).TextColor(k.textFaint).Padding(12, 14)
				}
				for i, r := range a.remotes {
					if i > 0 {
						ui.Divider(c).Margin(0, 14)
					}
					ui.Row(c.Key(r.Key)).MinHeight(40).Padding(6, 14).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, r.title()).FontSize(13).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…")
							detail := r.Target + " · " + roundDur(time.Since(r.LastUsed)) + " ago"
							switch r.Kind {
							case kindPlain:
								detail = "plain ssh · " + detail
							case kindSerial:
								detail = "serial · " + r.Port + " · " + roundDur(time.Since(r.LastUsed)) + " ago"
							}
							ui.Text(c, detail).FontSize(11.5).TextColor(k.textFaint).SingleLine().Ellipsis("…")
						})
						// This PC's setting for the host, which ssh's
						// own configuration may add to (ForwardAgent):
						// none for a serial port.
						if r.Kind != kindSerial {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
								ui.Text(c, "Forward ssh agent").FontSize(11.5).TextColor(k.textMuted)
								on := r.ForwardAgent
								if ui.Switch(c, &on).Changed() {
									setForwardAgent(r.Key, on)
									a.remotes = loadRemotes()
								}
							})
						}
						if textButton(c, k, "Edit…").Clicked() {
							a.later(c, func() { a.editHost(r.Key, true) })
						}
						if r.bindKey() == a.bind.key() {
							ui.Text(c, "this window").FontSize(11.5).TextColor(k.textFaint)
						} else if textButton(c, k, "Forget").Clicked() {
							forgetRemote(r.Key)
							a.remotes = loadRemotes()
						}
					})
				}
			})
			ui.Text(c, "Forward ssh agent lets sessions on the host use the keys in this PC's ssh agent while a window on this PC is connected. During that time, root on the host can also use them. It applies from the host's next connection (Reconnect in the palette). It also applies when ~/.ssh/config sets ForwardAgent yes.").
				FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
		})
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "Copy appearance settings").FontSize(13).FontWeight(700).TextColor(k.text)
			ui.Column(c).Radius(10).Background(k.hover).Clip().Padding(10, 14).Gap(8).Children(func() {
				sources := []string{"Defaults · " + thisMachine()}
				for _, r := range a.remotes {
					if r.bindKey() != a.bind.key() && r.Kind != kindSerial {
						sources = append(sources, r.title()+" ("+r.Target+")")
					}
				}
				if s.copyFrom == "" {
					s.copyFrom = sources[0]
				}
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "From").FontSize(13).TextColor(k.text)
					ui.Select(c, &s.copyFrom, sources).Width(260)
					ui.Text(c, "to this window's host").FontSize(13).TextColor(k.text).Grow(1)
					if textButton(c, k, "Copy").Clicked() {
						a.copyLookFrom(s.copyFrom)
					}
				})
				if s.copyMsg != "" {
					ui.Text(c, s.copyMsg).FontSize(11.5).TextColor(k.textFaint)
				}
			})
			ui.Text(c, "Copies the appearance and terminal settings into this window's host, as values set for that host. The source host must be reachable.").
				FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
		})
	})
}

// copyLookFrom copies the look of the source named, as the Hosts page
// lists it, into the current host's settings.
func (a *App) copyLookFrom(source string) {
	s := &a.settings
	if a.client == nil {
		s.copyMsg = "Not connected to the host of this window."
		return
	}
	if strings.HasPrefix(source, "Defaults") {
		copyLook(a.defaults, &a.host)
		a.settingsChanged(true)
		s.copyMsg = "Copied the look from Defaults."
		return
	}
	var from *savedRemote
	for i := range a.remotes {
		if source == a.remotes[i].title()+" ("+a.remotes[i].Target+")" {
			from = &a.remotes[i]
		}
	}
	if from == nil {
		return
	}
	s.copyMsg = "Reading the settings of " + from.title() + "…"
	win, target := a.win, from.Target
	go func() {
		src, err := readHostSettings(target)
		if win == nil {
			return
		}
		win.Update(func() {
			if err != nil {
				s.copyMsg = "Couldn't read " + target + ": " + err.Error()
				return
			}
			copyLook(src, &a.host)
			a.settingsChanged(true)
			s.copyMsg = "Copied the look from " + target + "."
		})
	}()
}

// themesUI is the theme picker's state: a grid of every theme, filtered
// by a search, previewing in the window as a card is chosen.
type themesUI struct {
	open    bool
	scope   string
	light   bool // which slot is being chosen: light or dark windows
	all     bool // every theme, not only those that suit the slot
	query   string
	grid    ui.GridState
	sel     int
	orig    string // the layer's own value before previewing, for Esc
	origSet bool
	names   []string
	cache   map[string]*terminal.Theme
	picked  string
}

func (a *App) startThemePreview(scope string, light bool) {
	t := &a.settings.themes
	layer := &a.host
	if scope == scopeDefaults {
		layer = &a.defaults
	}
	t.open, t.scope, t.light, t.query = true, scope, light, ""
	shown := a.shown(scope)
	t.orig, t.picked = layer.Appearance.Theme, shown.Appearance.Theme
	if light {
		t.orig, t.picked = layer.Appearance.ThemeLight, shown.Appearance.ThemeLight
	}
	t.origSet = t.orig != ""
	t.names = append([]string{"GoRex"}, terminal.GhosttyThemes()...)
	if t.cache == nil {
		t.cache = map[string]*terminal.Theme{}
	}
	t.selectPicked()
	t.grid.Selected = &t.sel
	a.applySettings()
}

// selectPicked selects the theme chosen in the list as it is shown.
func (t *themesUI) selectPicked() {
	t.sel = 0
	for i, n := range t.filtered() {
		if strings.EqualFold(n, t.picked) {
			t.sel = i
		}
	}
}

// previewTheme shows a theme in the window without saving it.
func (a *App) previewTheme(name string) {
	t := &a.settings.themes
	t.picked = name
	layer := &a.host
	if t.scope == scopeDefaults {
		layer = &a.defaults
	}
	if t.light {
		layer.Appearance.ThemeLight = name
	} else {
		layer.Appearance.Theme = name
	}
	a.applySettings()
}

// endThemePreview keeps the theme previewed, or puts the one before back.
func (a *App) endThemePreview(keep bool) {
	t := &a.settings.themes
	if !t.open {
		return
	}
	t.open = false
	if keep {
		a.settingsChanged(t.scope == scopeHost)
		return
	}
	layer := &a.host
	if t.scope == scopeDefaults {
		layer = &a.defaults
	}
	if t.light {
		layer.Appearance.ThemeLight = t.orig
	} else {
		layer.Appearance.Theme = t.orig
	}
	a.applySettings()
}

// themePicker draws the theme grid over the page.
func (a *App) themePicker(c *ui.Context, k *colors) {
	t := &a.settings.themes
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Column(c).Padding(18, 22, 12, 22).Gap(8).Shrink(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "Terminal colors").FontSize(16).FontWeight(700).TextColor(k.text).Grow(1)
				// Every theme, or those that suit the slot alone.
				ui.Text(c, "Show all themes").FontSize(12.5).TextColor(k.textMuted)
				if ui.Switch(c, &t.all).Changed() {
					t.selectPicked()
				}
				slot := 0
				if t.light {
					slot = 1
				}
				if ui.Segmented(c, &slot, "Dark windows", "Light windows").Changed() {
					a.endThemePreview(true)
					a.startThemePreview(t.scope, slot == 1)
				}
			})
			sf := ui.SearchField(c, &t.query).Placeholder("Search themes")
			if !a.focusedOnce(c, "themes-search") {
				sf.Focus()
			}
			if sf.Shortcut(0, ui.KeyDown) {
				t.sel = min(t.sel+1, len(t.filtered())-1)
				a.previewTheme(t.filtered()[t.sel])
			}
			if sf.Shortcut(0, ui.KeyUp) {
				t.sel = max(t.sel-1, 0)
				a.previewTheme(t.filtered()[t.sel])
			}
			if sf.Submitted() {
				a.endThemePreview(true)
			}
		})
		ui.Divider(c)
		names := t.filtered()
		if t.sel >= len(names) {
			t.sel = max(len(names)-1, 0)
		}
		grid := ui.GridView(c, &t.grid, len(names), 150, 96, func(i int) {
			a.themeCard(c, k, names[i], names[i] == t.picked)
		}).Grow(1).MinHeight(0).Padding(12, 16)
		if grid.Changed() && t.sel >= 0 && t.sel < len(names) {
			a.previewTheme(names[t.sel])
		}
		if grid.Submitted() {
			a.endThemePreview(true)
		}
		ui.Divider(c)
		ui.Row(c).Padding(10, 22).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			note := "previewing in this window"
			if own := a.host.Appearance.Theme; t.scope == scopeDefaults {
				if t.light {
					own = a.host.Appearance.ThemeLight
				}
				if own != "" {
					note = "previewing the colors in Defaults; this host keeps its own setting, " + own
				}
			}
			ui.Text(c, fmt.Sprintf("%d of %d · %s · Use ↑↓ or click to preview, Enter to keep, Esc to go back", len(names), len(t.names), note)).
				FontSize(11.5).TextColor(k.textFaint).Grow(1).SingleLine().Ellipsis("…")
			if textButton(c, k, "Back").Clicked() {
				a.endThemePreview(false)
			}
			if textButton(c, k, "Apply").Clicked() {
				a.endThemePreview(true)
			}
		})
	})
}

// filtered returns the themes to show: those containing the search, those
// starting with it first; of them, those that suit the slot (fits), and
// the one chosen whatever it is, first; or with all, every one, those that
// suit it first, each part by brightness, lightest first for light windows
// and darkest first for dark ones, when there is no search.
func (t *themesUI) filtered() []string {
	q := strings.ToLower(strings.TrimSpace(t.query))
	names := t.names
	if q != "" {
		var first, rest []string
		for _, n := range t.names {
			l := strings.ToLower(n)
			if strings.HasPrefix(l, q) {
				first = append(first, n)
			} else if strings.Contains(l, q) {
				rest = append(rest, n)
			}
		}
		names = append(first, rest...)
	}
	var fit, other []string
	for _, n := range names {
		switch {
		case t.fits(n):
			fit = append(fit, n)
		case t.all || strings.EqualFold(n, t.picked):
			other = append(other, n)
		}
	}
	if !t.all {
		// The one chosen, which does not suit the slot, leads.
		return append(other, fit...)
	}
	if q == "" {
		brighter := func(a, b string) int {
			la, lb := luminance(t.theme(a).Background), luminance(t.theme(b).Background)
			if !t.light {
				la, lb = lb, la
			}
			switch {
			case la > lb:
				return -1
			case la < lb:
				return 1
			}
			return 0
		}
		slices.SortStableFunc(fit, brighter)
		slices.SortStableFunc(other, brighter)
	}
	return append(fit, other...)
}

// theme returns a theme by name, the app's own for "GoRex", in the
// slot's version, which is not cached: the slot changes.
func (t *themesUI) theme(name string) *terminal.Theme {
	if strings.EqualFold(name, "GoRex") {
		if t.light {
			return lightTerm
		}
		return darkTerm
	}
	if th, ok := t.cache[name]; ok {
		return th
	}
	th := darkTerm
	if g, err := terminal.GhosttyTheme(name); err == nil {
		th = g
	}
	t.cache[name] = th
	return th
}

// fits reports whether a theme suits the slot: a light background for
// light windows, a dark one for dark windows. The GoRex theme suits both.
func (t *themesUI) fits(name string) bool {
	return strings.EqualFold(name, "GoRex") || (luminance(t.theme(name).Background) > 0.5) == t.light
}

// themeCard draws a theme: a prompt line in its colors, its palette, and
// its name, and says so when it does not suit the slot.
func (a *App) themeCard(c *ui.Context, k *colors, name string, current bool) {
	t := &a.settings.themes
	th := t.theme(name)
	card := ui.Column(c).Grow(1).Padding(8).Gap(4).Radius(8).Background(th.Background).Border(1, k.panelBorder).Clip()
	if current {
		card.Border(2, ui.Hex("#2e6fd0"))
	}
	card.Children(func() {
		ui.Text(c, "user@host:~$ ls").Font(termFont.Family).FontSize(10).TextColor(th.Foreground).SingleLine()
		ui.Row(c).Gap(2).Children(func() {
			for i := 1; i < 8; i++ {
				ui.Box(c).Size(10, 10).Radius(2).Background(th.Palette[i])
			}
		})
		ui.Text(c, name).FontSize(11).TextColor(th.Foreground).SingleLine().Ellipsis("…")
		if !t.fits(name) {
			kind := "Dark theme"
			if !t.light {
				kind = "Light theme"
			}
			ui.Text(c, kind).FontSize(9.5).TextColor(th.Foreground.Alpha(0.6))
		}
	})
}

func luminance(col ui.Color) float32 {
	s := col.SRGB()
	return (0.2126*float32(s.R) + 0.7152*float32(s.G) + 0.0722*float32(s.B)) / 255
}
