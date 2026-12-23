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
	// A search hit scrolls into view once and flashes briefly. It stays
	// marked in the results as long as its page is open.
	reveal, lastHit string
	flashUntil      time.Time
	// paged is whether a narrow window shows a page, rather than the
	// list of pages, which takes the window's width there. pick lets
	// that list and the gallery open the last page again.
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
	s.lastHit, s.paged = s.reveal, true
}

// The settings window and a program's preferences share a measure. Keep
// the margin in window units, and let a tall window use more of its room.
const prefsNavWidth = 212

func prefsSize(w, h float32) (float32, float32) {
	margin := float32(24)
	if w < narrowWidth || h < 480 {
		margin = 8
	}
	return max(1, min(1024, w-2*margin)), max(1, min(max(720, h*0.8), h-2*margin))
}

func prefsSidebar(c *ui.Context, k *colors, compact bool) ui.Element {
	side := ui.Column(c).Padding(10).Gap(10).Background(k.text.Alpha(0.035))
	if compact {
		return side.FillWidth()
	}
	return side.Width(prefsNavWidth).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(k.panelBorder)
}

func prefsBrand(c *ui.Context, k *colors, title string, size float32, close func()) {
	t := c.Theme()
	ui.Row(c).MinHeight(36).Shrink(0).Padding(0, 6).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(26, 26).Shrink(0).Radius(8).Center().Gradient(t.Accent, t.Accent.Mix(k.live, 0.35), 145).Children(func() {
			if strings.HasPrefix(title, "omp ") {
				ui.Text(c, "π").FontSize(16).FontWeight(600).TextColor(t.AccentText)
			} else {
				ui.Icon(c, icon("settings-2")).Size(15, 15).TextColor(t.AccentText)
			}
		})
		ui.Text(c, title).FontSize(size).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if close != nil && iconButton(c, k, "x", "Close", 28, 15).Focusable().Shrink(0).Clicked() {
			close()
		}
	})
}

// Keep the heading and the scrollable document on the same text edge.
// Close is at the window's corner even when the document is narrower.
func prefsHeading(c *ui.Context, k *colors, title string, size float32, back, close func()) {
	ui.Row(c).MinHeight(54).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Row(c).FillWidth().MaxWidth(680).Padding(10, 46, 10, 20).Gap(8).AlignItems(ui.Center).Children(func() {
			if back != nil && iconButton(c, k, "arrow-left", "Back", 28, 16).Focusable().Shrink(0).Clicked() {
				back()
			}
			ui.Text(c, title).FontSize(size).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).Tooltip(title)
		})
		if close != nil && iconButton(c, k, "x", "Close", 28, 15).Absolute().Right(10).Top(13).Clicked() {
			close()
		}
	})
}

func prefsDoc(c *ui.Context) ui.Element {
	return ui.Column(c).FillWidth().MaxWidth(680).AlignSelf(ui.Center).Padding(4, 20, 64).Gap(26)
}

func prefsCard(c *ui.Context, k *colors) ui.Element {
	fill := k.card
	if c.Theme().Dark {
		fill = k.text.Alpha(0.04)
	}
	return ui.Column(c).FillWidth().Radius(12).Background(fill).Border(1, k.panelBorder).Clip()
}

func prefsRule(c *ui.Context, k *colors) {
	ui.Box(c).Height(1).Shrink(0).Margin(0, 14).Background(k.panelBorder)
}

func prefsSectionTitle(c *ui.Context, k *colors, title string, size float32) ui.Element {
	return ui.Text(c, title).FontSize(size).FontWeight(600).TextColor(k.text).Padding(0, 14)
}

// A label with a basis, not a minimum: a long control takes the next
// line before the label gets squeezed, and both fit even a phone's width.
func prefsRow(c *ui.Context, k *colors, focused, disabled bool) ui.Element {
	row := ui.Row(c).FillWidth().Wrap().GapX(16).GapY(9).AlignItems(ui.Center).MinHeight(52).
		Padding(9, 13).Radius(11).Border(1, ui.Color{})
	switch {
	case disabled:
		row.Opacity(0.55)
	case row.FocusWithin():
		row.Background(k.panelSel).BorderColor(c.Theme().Accent.Alpha(0.6))
	case focused:
		row.Background(k.text.Alpha(0.065))
	case row.Hovered():
		row.Background(k.hover)
	}
	return row
}

func prefsDot(c *ui.Context, k *colors, tip string) {
	ui.Box(c.Key("changed")).Absolute().Top(19).Left(4).Size(5, 5).Radius(3).Background(k.textFaint).Tooltip(tip)
}

func prefsControls(c *ui.Context) ui.Element {
	return ui.Row(c.Key("controls")).AlignItems(ui.Center).Gap(8).Wrap().MinWidth(0).MaxWidthPercent(100)
}

func (a *App) prefsArrival(page ui.Element) {
	if !a.reduceMotion {
		page.Transition(ui.ElementTransition{Colors: true, Enter: &ui.Motion{}, Duration: 100 * time.Millisecond})
	}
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
	w, h := prefsSize(c.Size())
	dialog(c, k, &s.open, w, h, func(ui.Element) {
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).FontSize(13).Children(func() {
			if !narrow(c) || !s.paged && !s.themes.open {
				a.settingsSidebar(c, k)
				if narrow(c) {
					return
				}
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
	compact := narrow(c)
	prefsSidebar(c, k, compact).FillHeight().Children(func() {
		// On a phone focus Close, not a field which raises the keyboard.
		var close func()
		if compact {
			close = func() { s.open = false }
		}
		prefsBrand(c, k, "Settings", 14, close)
		sf := ui.SearchField(c, &s.query).Placeholder("Search settings").Label("Search settings").MinHeight(30).Radius(7).Shrink(0)
		if !s.themes.open && !compact {
			sf.AutoFocus()
		}
		hostLabel := a.hostName()
		if q := strings.TrimSpace(strings.ToLower(s.query)); q != "" {
			a.searchResults(c, k, q, hostLabel)
			return
		}
		// A tap on the page chosen last also opens it from the phone's
		// page list and from the theme gallery.
		sel := &s.page
		if compact || s.themes.open {
			s.pick = ""
			sel = &s.pick
		}
		sidebar := ui.Sidebar(c, sel, func() {
			for _, scope := range []string{scopeHost, scopeDefaults} {
				title := "This window · " + hostLabel
				if scope == scopeDefaults {
					title = "Defaults · " + thisMachine()
				}
				ui.SidebarSection(c, title, nil, func() {
					for _, p := range a.pagesOf(scope) {
						item := ui.SidebarItem(c, scope+"/"+p, icon(pageGlyph(p)), pageTitle(p)).MinHeight(30).Padding(5, 8).Radius(8).Gap(9)
						if compact {
							item.MinHeight(44)
						}
						count := 0
						for _, f := range fields {
							if f.section == p && f.inScope(scope) && a.settingChanged(scope, f) {
								count++
							}
						}
						if count > 0 {
							item.Tooltip(fmt.Sprintf("%s · %d changed", pageTitle(p), count)).Children(func() {
								ui.Text(c, strconv.Itoa(count)).FontSize(12).Opacity(0.7).Shrink(0)
							})
						}
					}
				})
			}
		}).Grow(1).Shrink(1).MinHeight(0).Padding(0).Gap(1).Background(ui.Color{}).Label("Settings pages")
		if sidebar.Changed() {
			a.endThemePreview(false)
			s.page, s.paged = *sel, true
		}
	})
}

// A host's own look is an override even when it currently matches
// Defaults. For other rows count only changes from the built-in value.
func (a *App) settingChanged(scope string, f field) bool {
	if scope == scopeHost && f.kind == "look" {
		return f.isSet(&a.host)
	}
	value, base := f.value(a.shown(scope)), f.value(&builtin)
	if value.Kind() == reflect.Pointer {
		value, base = value.Elem(), base.Elem()
	}
	return !value.Equal(base)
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

// searchResults lists the rows matching q, page by page, in both scopes.
func (a *App) searchResults(c *ui.Context, k *colors, q, hostLabel string) {
	s := &a.settings
	n := 0
	ui.Scroll(c.Key("results")).Grow(1).MinHeight(0).Children(func() {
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
					row := ui.Row(c.Key(key)).MinHeight(30).Padding(5, 8, 5, 16).Radius(7).AlignItems(ui.Center).Cursor(ui.CursorPointer).
						Role(ui.RoleButton).Focusable().Label(f.label).Tooltip(f.label)
					if narrow(c) {
						row.MinHeight(44)
					}
					if row.FocusVisible() || s.page == scope+"/"+page && s.lastHit == key {
						row.Background(k.panelSel)
					} else if row.Hovered() {
						row.Background(k.hover)
					}
					if row.Clicked() {
						a.endThemePreview(false)
						a.showSetting(scope, f)
					}
					row.Children(func() {
						ui.Text(c, f.label).FontSize(13).TextColor(k.text).MinWidth(0)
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
	body := ui.Column(c.Key(s.page)).Grow(1).MinWidth(0)
	a.prefsArrival(body)
	body.Children(func() {
		var back func()
		if narrow(c) {
			back = func() { s.paged = false }
		}
		prefsHeading(c, k, pageTitle(page), 21, back, func() { s.open = false })
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			prefsDoc(c).Children(func() {
				where := "Defaults · " + thisMachine()
				if scope == scopeHost {
					where = "This window · " + a.hostName()
					if a.client == nil {
						where += " · Connect to edit this host’s settings."
					} else {
						where += " · These settings apply to this host from any PC."
					}
				} else if page != "Hosts" && page != "Keys" {
					where += " · Hosts use these values unless they set their own."
				}
				ui.Text(c, where).FontSize(13).TextColor(k.textMuted).LineHeight(1.45)
				if a.settingsErr != "" {
					ui.Text(c, a.settingsErr).FontSize(12).TextColor(ui.Hex("#ef4444"))
				}
				switch page {
				case "Hosts":
					a.hostsPage(c, k)
				case "Keys":
					a.keysPage(c, k)
				default:
					a.sectionRows(c, k, scope, page)
				}
			})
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
	for _, g := range groups {
		ui.Column(c.Key(g)).Gap(9).Children(func() {
			prefsSectionTitle(c, k, g, 13)
			prefsCard(c, k).Children(func() {
				for i, f := range byGroup[g] {
					if i > 0 {
						prefsRule(c, k)
					}
					a.settingRow(c, k, scope, f)
				}
			})
			if note := a.groupNote(scope, byGroup[g]); note != "" {
				ui.Text(c, note).FontSize(12).TextColor(k.textMuted).LineHeight(1.4).Padding(0, 14)
			}
		})
	}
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
	disabled := scope == scopeHost && a.client == nil
	changed := a.settingChanged(scope, f)
	row := prefsRow(c.Key(f.key), k, false, disabled)
	if s.reveal == key {
		row.ScrollIntoView()
		s.reveal = ""
		s.flashUntil = c.Now().Add(500 * time.Millisecond)
		c.After(500 * time.Millisecond)
	}
	if s.lastHit == key {
		if !a.reduceMotion {
			row.Transition(ui.ElementTransition{Colors: true, Duration: 250 * time.Millisecond})
		}
		if c.Now().Before(s.flashUntil) {
			row.Background(c.Theme().Accent.Alpha(0.2))
		}
	}
	row.Children(func() {
		override := scope == scopeHost && f.kind == "look"
		if changed {
			tip := "Changed from default"
			if override {
				tip = "Set for this host"
			}
			prefsDot(c, k, tip)
		}
		ui.Column(c.Key("label")).Gap(2).Basis(180).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, f.label).FontSize(13).FontWeight(500).TextColor(k.text)
			if note := a.settingNote(scope, f); note != "" {
				ui.Text(c, note).FontSize(12).TextColor(k.textMuted).LineHeight(1.35)
			}
		})
		if disabled {
			ui.Text(c, a.rowValue(scope, f)).FontSize(13).TextColor(k.textMuted).MinWidth(0)
			return
		}
		prefsControls(c).Children(func() {
			if override {
				if changed {
					if textButton(c, k, "Reset").Focusable().Tooltip("Go back to the value in Defaults").Clicked() {
						f.clear(&a.host)
						a.settingsChanged(true)
					}
				} else {
					ui.Text(c, "inherited").FontSize(12).TextColor(k.textFaint).Shrink(0)
				}
			}
			a.settingControl(c, k, scope, f)
		})
	})
}

// Keep explanatory text on the label side. It wraps there without
// widening the control or pushing it away from the other controls.
func (a *App) settingNote(scope string, f field) string {
	s := a.shown(scope)
	switch f.key {
	case "terminal.identity":
		return "Sent as TERM_PROGRAM. Applies to sessions started after a change."
	case "browser.omp":
		if s.Browser.Omp == "chrome" {
			return "omp opens tabs in the Chrome profile below, with its logins, through GoRex's extension. GoRex shows each tab as a pane."
		}
		return "omp opens its pages in GoRex's browser panes, beside its tab."
	case "browser.livePictures":
		return "How often a Chrome tab shows a new picture. More pictures use more of the processor."
	case "shell.resume":
		return "For programs that asked to be resumed, such as omp."
	case "appearance.windowMaterial":
		if runtime.GOOS == "windows" {
			return "Takes effect when GoRex restarts (Windows 11 22H2 and later)."
		}
	case "omp.tsp":
		return "Applies to sessions started after a change."
	case "general.backup":
		return "Settings, hosts and keys. Off, they also stay behind when you move to a new phone."
	case "general.keepConnections":
		return "Android shows a notification meanwhile. Off, Android ends the connection soon after you leave GoRex, and GoRex connects again when you come back."
	case "omp.messageSize":
		if s.OMP.MessageSize == 0 {
			return f.note + " · Follows interface size"
		}
	case "omp.codeFont", "omp.codeSize", "omp.codeLigatures":
		if !f.isSet(s) {
			return "Follows terminal"
		}
	}
	return f.note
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
		if textButton(c, k, "Choose…").Height(28).Border(1, k.panelBorder).Focusable().Clicked() {
			a.startThemePreview(scope, f.key == "appearance.themeLight")
		}
	case "appearance.tint":
		a.tintControl(c, k, &target, effv, changed)
	case "terminal.cursor":
		choices(c, &target, effv, []string{"block", "bar", "underline"}, []string{"Block", "Bar", "Underline"}, changed)
	case "terminal.bell":
		choices(c, &target, effv, []string{"none", "mark", "sound"}, []string{"None", "Mark the pane", "Sound"}, changed)
	case "terminal.identity":
		choices(c, &target, effv, []string{"ghostty", "gorex"}, []string{"Ghostty", "GoRex"}, changed)
	case "browser.omp":
		choices(c, &target, effv, []string{"gorex", "chrome"}, []string{"GoRex panes", "My Chrome"}, func() {
			changed()
			a.toast(ui.Toast{Title: "omp's browser changed", Description: "The pages omp opens from now on open there, in tabs that are already open too.", Type: "info"})
		})
	case "browser.chromeProfile":
		a.chromeProfileControl(c, k, scope, &target, effv, changed)
	case "browser.livePictures":
		stepper(c, k, &target, effv, 1, 24, 1, changed)
	case "shell.startIn":
		choices(c, &target, effv, []string{"current", "home"}, []string{"The current pane's directory", "Home"}, changed)
	case "shell.resume":
		choices(c, &target, effv, []string{"ask", "always", "never"}, []string{"Ask", "Always", "Never"}, changed)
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
		if runtime.GOOS == "darwin" {
			choices(c, &target, effv, []string{"", "sidebar", "under-window", "hud"}, []string{"None", "Sidebar", "Under window", "HUD"}, changed)
		} else {
			choices(c, &target, effv, []string{"", "mica", "acrylic", "tabbed"}, []string{"None", "Mica", "Acrylic", "Tabbed"}, changed)
		}
	case "terminal.font":
		v := effv.String()
		if ui.Combobox(c, &v, a.settings.fonts).Width(220).MaxWidthPercent(100).Changed() {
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
		if ui.Combobox(c, &v, a.settings.fonts).Width(220).MaxWidthPercent(100).Placeholder(a.placeholder(f)).Changed() {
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
	case "omp.font":
		// The font in use: the system's UI font until set. A combobox
		// shows no placeholder.
		v := effv.String()
		if v == "" {
			v = "system-ui"
		}
		if ui.Combobox(c, &v, a.settings.uiFonts).Width(220).MaxWidthPercent(100).Changed() {
			target.SetString(v)
			changed()
		}
	case "omp.messageSize":
		if effv.Float() == 0 {
			effv = reflect.ValueOf(tspMessageSize(a.shown(scope).OMP.Size))
		}
		stepper(c, k, &target, effv, 9, 28, 0.5, changed)
	case "omp.size":
		stepper(c, k, &target, effv, 9, 24, 0.5, changed)
	case "omp.lineHeight":
		stepper(c, k, &target, effv, 1, 2, 0.05, changed)
	case "omp.codeFont":
		v := effv.String()
		if v == "" {
			v = a.shown(scope).Terminal.Font
		}
		if ui.Combobox(c, &v, a.settings.fonts).Width(220).MaxWidthPercent(100).Changed() {
			target.SetString(v)
			changed()
		}
	case "omp.codeSize":
		if effv.Float() == 0 {
			effv = reflect.ValueOf(a.shown(scope).Terminal.Size)
		}
		stepper(c, k, &target, effv, 8, 32, 0.5, changed)
	case "omp.codeLigatures":
		lig := effv.Interface().(*bool)
		if lig == nil {
			lig = a.shown(scope).Terminal.Ligatures
		}
		val := is(lig)
		if ui.Switch(c, &val).Changed() {
			target.Set(reflect.ValueOf(&val))
			changed()
		}
	case "omp.thoughtLines":
		stepper(c, k, &target, effv, 1, 5, 1, changed)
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
		if ui.TextArea(c, &v).Width(300).MaxWidthPercent(100).Height(64).Placeholder("KEY=value, one per line").Changed() {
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
			in := ui.TextInput(c, &v).Width(260).MaxWidthPercent(100)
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
	if ui.Segmented(c, &sel, labels...).Wrap().MaxWidthPercent(100).Changed() {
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
		if ui.Segmented(c, &sel, "None", "GoRex", "Custom").Wrap().MaxWidthPercent(100).Changed() {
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
	parts.Track.Wrap().MaxWidthPercent(100).AlignItems(ui.Stretch).Padding(t.Space(0.5)).Gap(t.Space(0.5)).Radius(t.Radius).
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
	ui.Column(c).Gap(26).Children(func() {
		// This PC's ssh agent (Windows): its row, and which agent ssh
		// uses now, with how many keys.
		for _, f := range fields {
			if f.key != "hosts.agent" || !f.inScope(scopeDefaults) {
				continue
			}
			ui.Column(c).Gap(8).Children(func() {
				prefsSectionTitle(c, k, f.group, 13)
				prefsCard(c, k).Children(func() {
					a.settingRow(c, k, scopeDefaults, f)
				})
				ui.Text(c, s.agent+"Automatic uses Pageant (or Kageant from KiTTY) when it is running. Then the keys loaded in it log you in to hosts, and Forward ssh agent passes them on. Otherwise, Automatic uses the ssh-agent built into Windows. A change applies from the next connection.").
					FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
			})
		}
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				prefsSectionTitle(c, k, "Known hosts", 13).Grow(1)
				if ui.PrimaryButton(c, "Add Host…").Clicked() {
					a.later(c, func() { a.editHost("", true) })
				}
			})
			prefsCard(c, k).Children(func() {
				if len(a.remotes) == 0 {
					ui.Text(c, "No hosts yet. Add one with Add Host…, or connect to one: type ssh user@host in the palette, or run gorex ssh user@host.").
						FontSize(12.5).TextColor(k.textFaint).Padding(12, 14)
				}
				for i, r := range a.remotes {
					if i > 0 {
						prefsRule(c, k)
					}
					prefsRow(c.Key(r.Key), k, false, false).Children(func() {
						ui.Column(c).Basis(180).Grow(1).MinWidth(0).Children(func() {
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
						if ui.Button(c, "Edit…").Clicked() {
							a.later(c, func() { a.editHost(r.Key, true) })
						}
						if r.bindKey() == a.bind.key() {
							ui.Text(c, "this window").FontSize(11.5).TextColor(k.textFaint)
						} else if destructiveButton(c, "Forget").Clicked() {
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
			prefsSectionTitle(c, k, "Copy appearance settings", 13)
			prefsCard(c, k).Padding(12, 14).Gap(8).Children(func() {
				sources := []string{"Defaults · " + thisMachine()}
				for _, r := range a.remotes {
					if r.bindKey() != a.bind.key() && r.Kind != kindSerial {
						sources = append(sources, r.title()+" ("+r.Target+")")
					}
				}
				if s.copyFrom == "" {
					s.copyFrom = sources[0]
				}
				ui.Row(c).Gap(10).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "From").FontSize(13).TextColor(k.text)
					ui.Select(c, &s.copyFrom, sources).Width(260).MaxWidthPercent(100)
					ui.Text(c, "to this window's host").FontSize(13).TextColor(k.text).Grow(1)
					if ui.Button(c, "Copy").Clicked() {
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
	names   []string
	// Refilter only when the query, slot or filter changes.
	visible []string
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
	if t.cache == nil {
		t.names = append([]string{"GoRex"}, terminal.GhosttyThemes()...)
		t.cache = map[string]*terminal.Theme{}
		t.grid.Selected = &t.sel
		t.grid.Label = func(i int) string { return t.visible[i] }
	}
	t.selectPicked()
	a.settings.paged = true
	a.applySettings()
}

// selectPicked selects the theme chosen in the list as it is shown.
func (t *themesUI) selectPicked() {
	t.visible = t.filtered()
	t.sel = slices.IndexFunc(t.visible, func(name string) bool { return strings.EqualFold(name, t.picked) })
	t.grid.ScrollIntoView(max(0, t.sel))
}

// previewTheme shows a theme in the window without saving it.
func (a *App) previewTheme(name string) {
	t := &a.settings.themes
	removeOther := !t.all && !t.fits(t.picked)
	t.picked = name
	if removeOther {
		t.selectPicked()
	}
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
	picker := ui.Column(c.Key("theme-gallery")).Grow(1).MinWidth(0)
	a.prefsArrival(picker)
	picker.Children(func() {
		prefsHeading(c, k, "Terminal colors", 21, func() { a.endThemePreview(false) }, func() { a.settings.open = false })
		ui.Column(c).FillWidth().MaxWidth(680).AlignSelf(ui.Center).Padding(0, 20, 10).Gap(10).Shrink(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				slot := 0
				if t.light {
					slot = 1
				}
				if ui.Segmented(c, &slot, "Dark windows", "Light windows").Wrap().MaxWidthPercent(100).Changed() {
					a.endThemePreview(true)
					a.startThemePreview(t.scope, slot == 1)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Show all themes").FontSize(13).TextColor(k.textMuted)
					if ui.Switch(c, &t.all).Label("Show all themes").Changed() {
						t.selectPicked()
					}
				})
			})
			sf := ui.SearchField(c.Key("theme-search"), &t.query).Placeholder("Search themes").MinHeight(30).Radius(7)
			if !narrow(c) {
				sf.AutoFocus()
			}
			if sf.Changed() {
				t.selectPicked()
			}
			if len(t.visible) == 0 {
				return
			}
			if sf.Shortcut(0, ui.KeyDown) {
				t.sel = min(t.sel+1, len(t.visible)-1)
				a.previewTheme(t.visible[t.sel])
				t.grid.ScrollIntoView(t.sel)
			} else if sf.Shortcut(0, ui.KeyUp) {
				t.sel = max(t.sel-1, 0)
				a.previewTheme(t.visible[t.sel])
				t.grid.ScrollIntoView(t.sel)
			}
			if sf.Submitted() {
				if t.sel < 0 {
					a.previewTheme(t.visible[0])
				}
				a.endThemePreview(true)
			}
		})
		names := t.visible
		prefsCard(c, k).MaxWidth(640).AlignSelf(ui.Center).Grow(1).MinHeight(0).WidthPercent(94).Children(func() {
			if len(names) == 0 {
				ui.Text(c, "No themes match.").FontSize(13).TextColor(k.textMuted).Padding(20).TextAlign(ui.Center)
				return
			}
			grid := ui.GridView(c, &t.grid, len(names), 132, 98, func(i int) {
				a.themeCard(c, k, names[i], strings.EqualFold(names[i], t.picked))
			}).Grow(1).MinHeight(0).Padding(8, 12)
			if grid.Changed() && t.sel >= 0 && t.sel < len(names) {
				a.previewTheme(names[t.sel])
			}
			if grid.Submitted() {
				a.endThemePreview(true)
			}
		})
		ui.Row(c).FillWidth().MaxWidth(680).AlignSelf(ui.Center).Padding(12, 20).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			note := "previewing in this window"
			if own := a.host.Appearance.Theme; t.scope == scopeDefaults {
				if t.light {
					own = a.host.Appearance.ThemeLight
				}
				if own != "" {
					note = "previewing the colors in Defaults; this host keeps its own setting, " + own
				}
			}
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, fmt.Sprintf("%d of %d · %s", len(names), len(t.names), note)).FontSize(12).TextColor(k.textMuted).SingleLine().Ellipsis("…").Tooltip(note)
				if !narrow(c) {
					ui.Text(c, "Use ↑↓ or click to preview, Enter to keep, Esc to go back").FontSize(12).TextColor(k.textMuted)
				}
			})
			if ui.Button(c, "Cancel").Clicked() {
				a.endThemePreview(false)
			}
			if ui.PrimaryButton(c, "Apply").Clicked() {
				a.endThemePreview(true)
			}
		})
	})
	if picker.OverlayShortcut(0, ui.KeyEscape) {
		a.endThemePreview(false)
	}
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
	card := ui.Column(c).Grow(1).Padding(4).Gap(6).Radius(9).Border(1, k.panelBorder).Cursor(ui.CursorPointer).Tooltip(name)
	if current {
		card.BorderColor(c.Theme().Accent).Background(k.panelSel)
	} else if card.Hovered() {
		card.BorderColor(k.textFaint)
	}
	fits := t.fits(name)
	swatchH := float32(54)
	if !fits {
		swatchH = 42
	}
	card.Children(func() {
		ui.Column(c).Height(swatchH).Padding(6, 9).Justify(ui.SpaceBetween).Radius(7).Background(th.Background).Clip().Children(func() {
			ui.Text(c, "user@host:~$ ls").Font(termFont.Family).FontSize(11).TextColor(th.Foreground).SingleLine()
			ui.Row(c).Gap(4).Children(func() {
				for i := 1; i < 8; i++ {
					ui.Box(c).Size(8, 8).Radius(4).Background(th.Palette[i])
				}
			})
		})
		ui.Row(c).Padding(0, 4).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Text(c, name).FontSize(12).FontWeight(500).TextColor(k.text).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if current {
				ui.Icon(c, icon("check")).Size(12, 12).TextColor(c.Theme().Accent).Shrink(0)
			}
		})
		if !fits {
			kind := "Dark theme"
			if !t.light {
				kind = "Light theme"
			}
			ui.Text(c, kind).Padding(0, 4).FontSize(10).TextColor(k.textMuted)
		}
	})
}

func luminance(col ui.Color) float32 {
	s := col.SRGB()
	return (0.2126*float32(s.R) + 0.7152*float32(s.G) + 0.0722*float32(s.B)) / 255
}
