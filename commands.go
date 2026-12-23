package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
)

// command is an action of the menus and the command palette.
type command struct {
	Title string
	// Accel is the menu item's shortcut, and Keys how the palette shows it.
	Accel, Keys string
	// Other is the shortcut elsewhere than on macOS, which gives Accel and
	// Keys there: Control and a letter are the terminal's, so Shift comes
	// with it, as when copying and pasting; Alt and Control-Alt make
	// characters (AltGr), and Alt and a letter open the menus on Windows.
	Other shortcut
	Run   func(a *App)
	// Hidden keeps it out of the palette.
	Hidden bool
	// Editor marks a command of files and editor tabs: its shortcut
	// applies only while an editor tab is active or a file view has the
	// keys, and the palette lists it only then.
	Editor bool
	// Serial marks a command of serial hosts' windows, which the palette
	// lists only there.
	Serial bool
	// Shown, when set, says whether the palette lists it now.
	Shown func(a *App) bool
}

var (
	cmdNewTab      = command{Title: "New Tab", Accel: "CmdOrCtrl+T", Keys: "⌘T", Other: ctrlShift(ui.KeyT), Run: func(a *App) { a.newTab(a.currentDir()) }}
	cmdSplitRight  = command{Title: "Split Right", Accel: "CmdOrCtrl+D", Keys: "⌘D", Other: ctrlShift(ui.KeyD), Run: func(a *App) { a.split(false) }}
	cmdSplitDown   = command{Title: "Split Down", Accel: "CmdOrCtrl+Shift+D", Keys: "⇧⌘D", Other: ctrlShift(ui.KeyMinus), Run: func(a *App) { a.split(true) }}
	cmdNewBrowser  = command{Title: "New Browser Pane", Run: func(a *App) { a.openBrowserPane() }}
	cmdToggleFiles = command{Title: "Show Files", Accel: "CmdOrCtrl+Shift+E", Keys: "⇧⌘E", Other: ctrlShift(ui.KeyE), Run: func(a *App) { a.toggleFiles() }, Shown: func(a *App) bool { return a.tab() != nil && a.tab().Kind == paneTerminal }}
	cmdClosePane   = command{Title: "Close Pane", Accel: "CmdOrCtrl+W", Keys: "⌘W", Other: ctrlShift(ui.KeyW), Run: func(a *App) { a.closeFocused() }}
	cmdCloseTab    = command{Title: "Close Tab", Accel: "CmdOrCtrl+Shift+W", Keys: "⇧⌘W", Run: func(a *App) { a.closeActiveTab() }}
	cmdZoom        = command{Title: "Zoom Pane", Accel: "CmdOrCtrl+Shift+Enter", Keys: "⇧⌘↩", Other: ctrlShift(ui.KeyEnter), Run: func(a *App) { a.toggleZoom() }}
	cmdEqualize    = command{Title: "Equalize Panes", Accel: "CmdOrCtrl+Ctrl+=", Keys: "⌃⌘=", Run: func(a *App) { a.equalize() }}
	cmdNextTab     = command{Title: "Next Tab", Accel: "CmdOrCtrl+Shift+]", Keys: "⇧⌘]", Other: shortcut{ui.Ctrl, ui.KeyPageDown}, Run: func(a *App) { a.cycleTab(1) }}
	cmdPrevTab     = command{Title: "Previous Tab", Accel: "CmdOrCtrl+Shift+[", Keys: "⇧⌘[", Other: shortcut{ui.Ctrl, ui.KeyPageUp}, Run: func(a *App) { a.cycleTab(-1) }}
	cmdRenameTab   = command{Title: "Rename Tab…", Accel: "CmdOrCtrl+Shift+R", Keys: "⇧⌘R", Other: ctrlShift(ui.KeyR), Run: func(a *App) { a.startRename() }}
	cmdPalette     = command{Title: "Command Palette…", Accel: "CmdOrCtrl+Shift+P", Keys: "⇧⌘P", Other: ctrlShift(ui.KeyP), Run: func(a *App) { a.openPalette() }, Hidden: true}
	cmdPalette2    = command{Title: "Go to Pane…", Accel: "CmdOrCtrl+P", Keys: "⌘P", Run: func(a *App) { a.openPalette() }, Hidden: true}
	cmdFocusLeft   = command{Title: "Focus Pane Left", Accel: "CmdOrCtrl+Alt+Left", Keys: "⌥⌘←", Other: shortcut{ui.Ctrl | ui.Alt, ui.KeyLeft}, Run: func(a *App) { a.moveFocus(-1, 0) }}
	cmdFocusRight  = command{Title: "Focus Pane Right", Accel: "CmdOrCtrl+Alt+Right", Keys: "⌥⌘→", Other: shortcut{ui.Ctrl | ui.Alt, ui.KeyRight}, Run: func(a *App) { a.moveFocus(1, 0) }}
	cmdFocusUp     = command{Title: "Focus Pane Above", Accel: "CmdOrCtrl+Alt+Up", Keys: "⌥⌘↑", Other: shortcut{ui.Alt, ui.KeyUp}, Run: func(a *App) { a.moveFocus(0, -1) }}
	cmdFocusDown   = command{Title: "Focus Pane Below", Accel: "CmdOrCtrl+Alt+Down", Keys: "⌥⌘↓", Other: shortcut{ui.Alt, ui.KeyDown}, Run: func(a *App) { a.moveFocus(0, 1) }}
	cmdGrowLeft    = command{Title: "Move Divider Left", Accel: "CmdOrCtrl+Ctrl+Left", Keys: "⌃⌘←", Other: shortcut{ui.Alt | ui.Shift, ui.KeyLeft}, Run: func(a *App) { a.resizeFocused(-1, 0) }}
	cmdGrowRight   = command{Title: "Move Divider Right", Accel: "CmdOrCtrl+Ctrl+Right", Keys: "⌃⌘→", Other: shortcut{ui.Alt | ui.Shift, ui.KeyRight}, Run: func(a *App) { a.resizeFocused(1, 0) }}
	cmdGrowUp      = command{Title: "Move Divider Up", Accel: "CmdOrCtrl+Ctrl+Up", Keys: "⌃⌘↑", Other: shortcut{ui.Alt | ui.Shift, ui.KeyUp}, Run: func(a *App) { a.resizeFocused(0, -1) }}
	cmdGrowDown    = command{Title: "Move Divider Down", Accel: "CmdOrCtrl+Ctrl+Down", Keys: "⌃⌘↓", Other: shortcut{ui.Alt | ui.Shift, ui.KeyDown}, Run: func(a *App) { a.resizeFocused(0, 1) }}
	cmdClear       = command{Title: "Clear Screen and Scrollback", Accel: "CmdOrCtrl+K", Keys: "⌘K", Other: ctrlShift(ui.KeyK), Run: func(a *App) { a.clearFocused() }, Hidden: true}
	cmdClearScroll = command{Title: "Clear Scrollback", Run: func(a *App) { a.clearFocused() }}
	cmdRestart     = command{Title: "Restart Shell in Pane", Run: func(a *App) { a.restartFocused() }}
	cmdReconnect   = command{Title: "Reconnect", Run: func(a *App) { a.switchTo(a.bind, true) }}
	cmdConnLog     = command{Title: "Connection Log…", Run: func(a *App) { a.logOpen = true }}
	cmdSettings    = command{Title: "Settings…", Accel: "CmdOrCtrl+,", Keys: "⌘,", Other: shortcut{ui.Ctrl, ui.KeyComma}, Run: func(a *App) { a.openSettings() }}
	cmdUpdates     = command{Title: "Check for Updates…", Run: func(*App) { updater.CheckForUpdates() }}
	cmdReloadWin   = command{Title: "Reload Window", Accel: "CmdOrCtrl+Shift+F5", Keys: "⇧⌘F5", Other: ctrlShift(ui.KeyF5), Run: func(a *App) { a.reloadWindow() }}
	cmdBigger      = command{Title: "Bigger Text", Accel: "CmdOrCtrl+=", Keys: "⌘+", Other: shortcut{ui.Ctrl, ui.KeyEqual}, Run: func(a *App) { a.stepFontSize(1) }}
	cmdSmaller     = command{Title: "Smaller Text", Accel: "CmdOrCtrl+-", Keys: "⌘−", Other: shortcut{ui.Ctrl, ui.KeyMinus}, Run: func(a *App) { a.stepFontSize(-1) }}
	cmdDefaultSize = command{Title: "Default Size", Accel: "CmdOrCtrl+0", Keys: "⌘0", Other: shortcut{ui.Ctrl, ui.Key0}, Run: func(a *App) { a.defaultFontSize() }}
	cmdLight       = command{Title: "Appearance: Light", Run: func(a *App) { a.setAppearance("light") }}
	cmdDark        = command{Title: "Appearance: Dark", Run: func(a *App) { a.setAppearance("dark") }}
	cmdSystem      = command{Title: "Appearance: System", Run: func(a *App) { a.setAppearance("") }}
	cmdEndAll      = command{Title: "Quit and End All Sessions", Accel: "CmdOrCtrl+Alt+Q", Keys: "⌥⌘Q", Run: func(a *App) { a.quitAndEnd() }}
	cmdNewEditorTab  = command{Title: "New Editor Tab", Accel: "CmdOrCtrl+Shift+O", Keys: "⇧⌘O", Other: ctrlShift(ui.KeyO), Run: func(a *App) { a.newEditorTab("") }}
	cmdSave          = command{Title: "Save", Accel: "CmdOrCtrl+S", Keys: "⌘S", Other: shortcut{ui.Ctrl, ui.KeyS}, Run: func(a *App) { a.saveFocused() }, Editor: true}
	cmdToggleChanges = command{Title: "Show Changes", Accel: "CmdOrCtrl+Shift+M", Keys: "⇧⌘M", Other: ctrlShift(ui.KeyM), Run: func(a *App) { a.toggleChanges(a.focusedFile()) }, Editor: true}
	cmdSoftWrap      = command{Title: "Soft Wrap", Run: func(a *App) { a.toggleWrap(a.focusedFile()) }, Editor: true}
	cmdTogglePreview = command{Title: "Show Preview", Accel: "CmdOrCtrl+Shift+V", Keys: "⇧⌘V", Other: ctrlShift(ui.KeyV), Run: func(a *App) { a.togglePreview(a.focusedFile()) }, Editor: true}
	cmdReloadFile    = command{Title: "Reload File", Run: func(a *App) { a.reloadFocused() }, Editor: true}
	cmdRefreshFiles  = command{Title: "Refresh Files", Run: func(a *App) { a.refreshFocusedBrowser() }, Editor: true}
	cmdChangeRoot    = command{Title: "Change Root…", Run: func(a *App) { a.changeRootFocused() }, Editor: true}
	// Send Break has Ctrl+Shift+B elsewhere than on macOS, for want of
	// Ctrl+Break, which MyGo has no key for yet.
	cmdSendBreak   = command{Title: "Send Break", Accel: "CmdOrCtrl+Shift+B", Keys: "⇧⌘B", Other: ctrlShift(ui.KeyB), Run: func(a *App) { a.sendBreak() }, Serial: true}
	cmdReleasePort = command{Title: "Release Port", Run: func(a *App) { a.releasePort() }, Serial: true}
	// The host's settings and its server's restart, as the host chip's
	// menu has them: settings for a host that has some saved, a restart
	// while a server answers.
	cmdHostSettings  = command{Title: "Host Settings…", Run: func(a *App) { a.hostSettings() }, Shown: func(a *App) bool { return !a.bind.away() || a.hostKey() != "" }}
	cmdRestartServer = command{Title: "Restart Session Server…", Run: func(a *App) { a.restartAsk = true }, Shown: func(a *App) bool { return a.client != nil }}
	// PuTTY and KiTTY keep their sessions on Windows.
	cmdImportHosts = command{Title: "Import Hosts from PuTTY / KiTTY…", Run: func(a *App) { a.openImport() }, Shown: func(*App) bool { return importSupported() }}
	cmdConvertKey  = command{Title: "Convert PuTTY Key…", Run: func(a *App) { a.chooseKeyToConvert() }, Shown: func(*App) bool { return importSupported() }}
	cmdNewKey      = command{Title: "New Key…", Run: func(a *App) { a.keyForm = &keyForm{kind: "new"} }, Shown: func(*App) bool { return ownKeys }}
	cmdImportKey   = command{Title: "Import Key…", Run: func(a *App) { a.keyForm = &keyForm{kind: "import"} }, Shown: func(*App) bool { return ownKeys }}
)

// paletteCommands are those the command palette lists, before the tabs.
var paletteCommands = []*command{
	&cmdNewTab, &cmdNewEditorTab, &cmdToggleFiles, &cmdSplitRight, &cmdSplitDown, &cmdNewBrowser, &cmdZoom, &cmdEqualize, &cmdClosePane, &cmdCloseTab,
	&cmdNextTab, &cmdPrevTab, &cmdRenameTab,
	&cmdSave, &cmdToggleChanges, &cmdTogglePreview, &cmdSoftWrap, &cmdReloadFile, &cmdRefreshFiles, &cmdChangeRoot,
	&cmdFocusLeft, &cmdFocusRight, &cmdFocusUp, &cmdFocusDown,
	&cmdGrowLeft, &cmdGrowRight, &cmdGrowUp, &cmdGrowDown,
	&cmdBigger, &cmdSmaller, &cmdDefaultSize, &cmdLight, &cmdDark, &cmdSystem,
	&cmdClearScroll, &cmdRestart, &cmdReconnect, &cmdReloadWin, &cmdConnLog, &cmdSettings, &cmdUpdates, &cmdEndAll,
	&cmdSendBreak, &cmdReleasePort, &cmdHostSettings, &cmdRestartServer, &cmdImportHosts, &cmdConvertKey, &cmdNewKey, &cmdImportKey,
}

// commands are all of them.
var commands = append(slices.Clone(paletteCommands), &cmdPalette, &cmdPalette2, &cmdClear)

func init() {
	if runtime.GOOS == "darwin" {
		return
	}
	for _, cmd := range commands {
		cmd.Accel, cmd.Keys = "", ""
		if cmd.Other != (shortcut{}) {
			cmd.Accel = cmd.Other.String()
			cmd.Keys = cmd.Accel
		}
	}
}

// shortcut is a key with modifiers, elsewhere than on macOS.
type shortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func ctrlShift(k ui.Key) shortcut { return shortcut{ui.Ctrl | ui.Shift, k} }

// showTabKey is the shortcut of the nth tab, from 1 to 9.
func showTabKey(n int) shortcut { return ctrlShift(ui.Key0 + ui.Key(n)) }

// String writes the shortcut as menus take it, and as Windows shows it:
// "Ctrl+Shift+T".
func (s shortcut) String() string {
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if s.Mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	var key string
	switch k := s.Key; {
	case k >= ui.KeyA && k <= ui.KeyZ:
		key = string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		key = string(rune('0' + k - ui.Key0))
	default:
		key = map[ui.Key]string{
			ui.KeyEnter: "Enter", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
			ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
			ui.KeyEqual: "=", ui.KeyMinus: "-", ui.KeyComma: ",", ui.KeyF5: "F5",
		}[k]
	}
	return strings.Join(append(parts, key), "+")
}

// menu builds the menu bar, whose items run commands in the window.
func (a *App) menu() *mygo.Menu {
	item := func(cmd *command) *mygo.MenuItem {
		return &mygo.MenuItem{Label: cmd.Title, Accelerator: cmd.Accel, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.run(cmd)
		}}
	}
	tabItems := []*mygo.MenuItem{item(&cmdNextTab), item(&cmdPrevTab), mygo.Separator()}
	for i := 1; i <= 9; i++ {
		i := i
		accel := fmt.Sprintf("CmdOrCtrl+%d", i)
		if runtime.GOOS != "darwin" {
			accel = showTabKey(i).String()
		}
		tabItems = append(tabItems, &mygo.MenuItem{
			Label: fmt.Sprintf("Show Tab %d", i), Accelerator: accel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.do(func() { a.showTab(i) })
			},
		})
	}
	appearance := func(label, v string) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Type: mygo.MenuItemRadio, Checked: a.eff.Appearance.Mode == v, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.setAppearance(v)
		}}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: "Shell", Submenu: []*mygo.MenuItem{
			item(&cmdNewTab),
			item(&cmdNewEditorTab),
			mygo.Separator(),
			item(&cmdSplitRight),
			item(&cmdSplitDown),
			mygo.Separator(),
			item(&cmdClosePane),
			item(&cmdCloseTab),
			mygo.Separator(),
			item(&cmdRestart),
			item(&cmdSendBreak),
			item(&cmdReleasePort),
			item(&cmdEndAll),
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			mygo.Separator(),
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
			mygo.Separator(),
			item(&cmdClear),
		}},
		{Label: "Editor", Submenu: []*mygo.MenuItem{
			item(&cmdSave),
			item(&cmdReloadFile),
			mygo.Separator(),
			item(&cmdToggleChanges),
			item(&cmdTogglePreview),
			item(&cmdSoftWrap),
			mygo.Separator(),
			item(&cmdRefreshFiles),
			item(&cmdChangeRoot),
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			item(&cmdPalette),
			item(&cmdPalette2),
			mygo.Separator(),
			item(&cmdToggleFiles),
			item(&cmdZoom),
			item(&cmdEqualize),
			item(&cmdReloadWin),
			mygo.Separator(),
			{Label: "Focus", Submenu: []*mygo.MenuItem{item(&cmdFocusLeft), item(&cmdFocusRight), item(&cmdFocusUp), item(&cmdFocusDown)}},
			{Label: "Resize", Submenu: []*mygo.MenuItem{item(&cmdGrowLeft), item(&cmdGrowRight), item(&cmdGrowUp), item(&cmdGrowDown)}},
			mygo.Separator(),
			item(&cmdBigger),
			item(&cmdSmaller),
			item(&cmdDefaultSize),
			{Label: "Appearance", Submenu: []*mygo.MenuItem{
				appearance("System", ""),
				appearance("Light", "light"),
				appearance("Dark", "dark"),
			}},
			mygo.Separator(),
			item(&cmdSettings),
			mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen},
			{Role: mygo.RoleToggleDevTools, Label: "Inspector", Hidden: !mygo.IsDev()},
		}},
		{Label: "Tabs", Submenu: append(tabItems, mygo.Separator(), item(&cmdRenameTab))},
		{Role: mygo.RoleWindowMenu},
	})
}

// do changes the state on the main thread, from a menu, and draws.
func (a *App) do(fn func()) {
	if a.win == nil {
		return
	}
	a.win.Update(fn)
}

// run runs a command of the menus, on the main thread. New Tab opens the
// window again when it was closed.
func (a *App) run(cmd *command) {
	if a.win == nil {
		if cmd == &cmdNewTab {
			mygo.RunOnMain(a.open)
		}
		return
	}
	a.do(func() {
		if a.win != nil {
			cmd.Run(a)
		}
	})
}

func (a *App) closeFocused() {
	// The file popup, while it shows, as the pane in front.
	if a.peek != nil {
		a.closePeek()
		return
	}
	if t := a.tab(); t != nil && t.Focus != nil && a.confirmClose([]*Pane{t.Focus}) {
		a.closePane(t.Focus)
	}
}

func (a *App) closeActiveTab() {
	if t := a.tab(); t != nil && a.confirmClose(t.panes()) {
		a.closeTab(t)
	}
}

// showTab shows the nth tab, from 1; 9 is the last.
func (a *App) showTab(n int) {
	if n == 9 {
		a.selectTab(len(a.tabs) - 1)
	} else {
		a.selectTab(n - 1)
	}
}

func (a *App) cycleTab(d int) {
	if n := len(a.tabs); n > 1 {
		a.selectTab(((a.active+d)%n + n) % n)
	}
}

func (a *App) startRename() {
	if t := a.tab(); t != nil {
		a.renaming, a.renameText, a.renameFocus = t, t.Name, false
		a.focusReq = nil // the field takes the focus
	}
}

func (a *App) clearFocused() {
	t := a.tab()
	if t == nil {
		return
	}
	if p := t.treeFocus(); p != nil && p.term != nil {
		// Clear the scrollback and the screen, and have the shell draw
		// its prompt again, as Command-K does in Terminal.
		p.term.Feed([]byte("\x1b[H\x1b[2J\x1b[3J"))
		if p.info.Idle {
			// Ctrl+L, as the shell's keyboard mode has it.
			p.term.SendKey(ui.Ctrl, ui.KeyL, "")
		}
	}
}

// restartFocused ends the focused terminal's session and starts a shell
// in its place, in the same directory.
func (a *App) restartFocused() {
	if t := a.tab(); t != nil {
		if p := t.treeFocus(); p != nil && p.Kind == paneTerminal {
			a.restartPane(p)
		}
	}
}

// restartPane ends old's session and starts a new one in its place, in
// the directory new panes open in.
func (a *App) restartPane(old *Pane) {
	t := old.Tab
	if t == nil || old.closed || a.client == nil {
		return
	}
	cols, rows := 80, 24
	if old.term != nil {
		cols, rows = old.term.Size()
	}
	p := a.newPane(a.currentDir(), cols, rows)
	p.Tab, p.Node = t, old.Node
	old.Node.Pane = p
	old.closed = true
	if old.term != nil {
		old.term.Close()
	}
	go a.client.Kill(old.SID)
	if t.Zoom == old {
		t.Zoom = p
	}
	t.Focus = nil
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

func (a *App) quitAndEnd() {
	if !a.confirmUnsaved(a.modifiedPanes()) {
		return
	}
	if a.client == nil {
		mygo.App.Quit()
		return
	}
	a.quitting = true
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			p.closed = true
		}
	}
	c := a.client
	go func() {
		c.Shutdown()
		mygo.App.Quit()
	}()
}

func (a *App) openPalette() {
	a.paletteOpen, a.paletteQuery, a.paletteSel = true, "", 0
	a.focusReq = nil // the palette takes the focus
	a.remotes = loadRemotes()
}

// shortcuts handles the keys the menus do not: Control-Tab between tabs,
// and on Windows, where windows of native UI run no menu shortcuts, those
// of the commands. The window's shortcuts come before the terminal's keys.
func (a *App) shortcuts(c *ui.Context) {
	if c.Shortcut(ui.Ctrl, ui.KeyTab) {
		a.cycleTab(1)
	}
	if c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab) {
		a.cycleTab(-1)
	}
	// Back and Forward in an editor pane's history, before the menus.
	a.historyKeys(c)
	if runtime.GOOS != "windows" {
		return
	}
	editorTab := a.tab() != nil && a.tab().Kind == paneEditor || a.focusedFile() != nil
	for _, cmd := range commands {
		if cmd.Editor && !editorTab || cmd.Serial && a.bind.serial == "" {
			continue
		}
		if cmd.Other != (shortcut{}) && c.Shortcut(cmd.Other.Mods, cmd.Other.Key) {
			a.later(c, func() { cmd.Run(a) })
		}
	}
	for i := 1; i <= 9; i++ {
		if k := showTabKey(i); c.Shortcut(k.Mods, k.Key) {
			a.later(c, func() { a.showTab(i) })
		}
	}
}

// paletteItem is a row of the command palette: a command, or a pane to
// go to.
type paletteItem struct {
	title, detail, keys string
	glyph               string
	destructive         bool
	run                 func()
}

func (a *App) paletteItems() []paletteItem {
	var items []paletteItem
	q := strings.ToLower(strings.TrimSpace(a.paletteQuery))
	match := func(s string) bool { return q == "" || fuzzy(strings.ToLower(s), q) }
	for ti, t := range a.tabs {
		for _, p := range t.panes() {
			name, detail := p.label()
			if !match(fmt.Sprintf("%s %s tab %d", name, detail, ti+1)) {
				continue
			}
			ti, t, p := ti, t, p
			items = append(items, paletteItem{
				title: name, detail: detail, glyph: paneProgram(p).Glyph,
				keys: fmt.Sprintf("Tab %d", ti+1),
				run: func() {
					a.selectTab(ti)
					t.setFocus(p)
					a.focusReq = p
				},
			})
		}
	}
	// The servers to switch to: one typed as "ssh <destination>", this
	// machine's, and those connected to before.
	if rest, ok := strings.CutPrefix(strings.TrimSpace(a.paletteQuery), "ssh "); ok {
		if rest = strings.TrimSpace(rest); rest != "" && !strings.ContainsAny(rest, " \t") {
			items = append(items, paletteItem{title: "Connect to " + rest, glyph: "server", run: func() { a.openHost(rest) }})
		}
	}
	if localSessions && a.bind.away() && match(thisMachine()+" local sessions") {
		items = append(items, paletteItem{title: thisMachine(), detail: "local sessions", glyph: "monitor",
			run: func() { a.switchTo(binding{}, false) }})
	}
	for _, r := range a.remotes {
		if r.bindKey() == a.bind.key() || !match(r.title()+" "+r.Target+" "+r.Port) {
			continue
		}
		detail, glyph := r.Target, "server"
		switch r.Kind {
		case kindPlain:
			detail, glyph = "plain ssh · "+r.Target, "globe"
		case kindSerial:
			detail, glyph = "serial · "+r.Port, "cable"
		}
		items = append(items, paletteItem{title: r.title(), detail: detail, glyph: glyph, keys: "Host",
			run: func() { a.openSaved(r) }})
	}
	if match("Add Host…") {
		items = append(items, paletteItem{title: "Add Host…", glyph: "plus", run: func() { a.editHost("", false) }})
	}
	for _, r := range a.remotes {
		if !match("Forget " + r.title() + " " + r.Target) {
			continue
		}
		items = append(items, paletteItem{title: "Forget " + r.title(), detail: r.Target + r.Port, glyph: "trash-2", destructive: true,
			run: func() { forgetRemote(r.Key); a.remotes = loadRemotes() }})
	}
	editorTab := a.tab() != nil && a.tab().Kind == paneEditor || a.focusedFile() != nil
	for _, cmd := range paletteCommands {
		if cmd.Hidden || !match(cmd.Title) || cmd.Editor && !editorTab || cmd.Serial && a.bind.serial == "" || cmd.Shown != nil && !cmd.Shown(a) {
			continue
		}
		cmd := cmd
		item := paletteItem{title: cmd.Title, keys: cmd.Keys, glyph: "command", run: func() { cmd.Run(a) }}
		switch cmd {
		case &cmdSettings, &cmdHostSettings:
			item.glyph = "settings-2"
		case &cmdConnLog:
			item.glyph = "activity"
		case &cmdNewKey, &cmdImportKey, &cmdConvertKey:
			item.glyph = "key-round"
		case &cmdImportHosts:
			item.glyph = "folder-open"
		case &cmdRestartServer, &cmdReconnect:
			item.glyph = "refresh-cw"
		case &cmdEndAll, &cmdClearScroll, &cmdRestart:
			item.glyph, item.destructive = "circle-x", true
		}
		items = append(items, item)
	}
	return items
}

// fuzzy reports whether the letters of q appear in s, in order.
func fuzzy(s, q string) bool {
	if strings.Contains(s, q) {
		return true
	}
	i := 0
	for _, r := range s {
		if i < len(q) && byte(r) == q[i] {
			i++
		}
	}
	return i == len(q)
}

// palette draws the command palette, over the window.
func (a *App) palette(c *ui.Context, k *colors) {
	if !a.paletteOpen {
		return
	}
	items := a.paletteItems()
	a.paletteSel = min(max(a.paletteSel, 0), max(len(items)-1, 0))
	was := a.paletteOpen
	// reveal scrolls the selection into view in the frame the keys or the
	// query move it, and only then, so that the wheel scrolls the list.
	reveal := false
	ui.DialogBase(c, &a.paletteOpen, func(backdrop, panel ui.Element) {
		top := float32(78)
		if narrow(c) {
			// Under the system's bar, near the top of a phone's screen.
			t, _, _, _ := c.SafeArea()
			top = t + 8
		}
		backdrop.Background(k.backdrop).Justify(ui.Start).Padding(top, 0, 0, 0)
		_, height := c.Size()
		_, _, bottom, _ := c.SafeArea()
		room := max(96, height-top-bottom-12)
		floatingPanel(c, k, panel, false).Label("Command Palette").Width(fitWidth(c, 640)).MaxHeight(room).Clip()
		ui.Row(c).Padding(12, 16).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder).Shrink(0).Children(func() {
			ui.Icon(c, icon("search")).Size(18, 18).TextColor(c.Theme().Accent)
			in := ui.TextInputBase(c, &a.paletteQuery).Grow(1).MinWidth(0).Label("Search commands, hosts and panes").FontSize(15).Placeholder("Search commands, hosts and panes…").AutoFocus()
			if in.Changed() {
				a.paletteSel, reveal = 0, true
			}
			if in.Shortcut(0, ui.KeyDown) {
				a.paletteSel, reveal = min(a.paletteSel+1, len(items)-1), true
			}
			if in.Shortcut(0, ui.KeyUp) {
				a.paletteSel, reveal = max(a.paletteSel-1, 0), true
			}
			if in.Submitted() && len(items) > 0 {
				a.paletteOpen = false
				items[a.paletteSel].run()
			}
		})
		listH := float32(min(max(len(items), 1)*34+12, 384))
		ui.Scroll(c).Height(listH).MinHeight(0).Shrink(1).Padding(6).Children(func() {
			if len(items) == 0 {
				ui.Text(c, "No matches").FontSize(13).TextColor(k.textFaint).Padding(14)
			}
			for i, it := range items {
				row := ui.Row(c.Key(i)).Height(34).Padding(0, 10).Gap(10).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				choiceHighlight(c, k, row, i == a.paletteSel)
				if i == a.paletteSel && reveal {
					row.ScrollIntoView()
				}
				if row.Clicked() {
					a.paletteOpen = false
					it.run()
				}
				row.Children(func() {
					ink, glyph := k.text, k.textMuted
					if it.destructive {
						glyph = c.Theme().Danger
						if i == a.paletteSel || row.Hovered() {
							ink = glyph.Mix(k.text, 0.2)
						}
					}
					ui.Icon(c, icon(it.glyph)).Size(15, 15).TextColor(glyph)
					ui.Text(c, it.title).FontSize(13.5).FontWeight(500).TextColor(ink).SingleLine().Ellipsis("…").Shrink(0.3).MinWidth(0)
					if it.detail != "" {
						ui.Text(c, it.detail).FontSize(13).TextColor(k.textFaint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					}
					ui.Spacer(c)
					if it.keys != "" {
						ui.Text(c, it.keys).FontSize(12).TextColor(k.textFaint).Padding(2, 7).Radius(6).Background(k.hover).Shrink(0)
					}
				})
			}
		})
	})
	if was && !a.paletteOpen {
		if t := a.tab(); t != nil && a.focusReq == nil {
			a.focusReq = t.Focus
		}
	}
}
