// GoRex is a terminal of tabs and split panes, after Superlogical's Rex,
// in MyGo's native UI. Its shells run in a session server of their own,
// so that they outlive the app: quit it, open it again, and every tab and
// pane is back as it was, its programs still running.
//
//	go tool mygo dev                 the app, rebuilt as the code changes
//	go run . -server                 the session server alone, in the foreground
//	GoRex ssh user@host              a window on the sessions of a server on host
//	GoRex help                       its commands, which write to the terminal (internal/cli)
//	go run ./tools/remotepayload     builds the servers ssh copies there
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"

	"gorex/internal/askpass"
	"gorex/internal/chromehub"
	"gorex/internal/cli"
	"gorex/internal/rex"
)

func main() {
	// Chrome starts GoRex as the native messaging host of GoRex's
	// extension, with the extension's address first: the hub of that
	// Chrome profile (internal/chromehub), and nothing else.
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "chrome-extension://") {
		os.Exit(chromehub.Main(os.Args[1]))
	}
	// ssh runs GoRex as its askpass, to ask the window what it would ask
	// in a terminal (internal/askpass): before anything else.
	if askpass.Active() {
		os.Exit(askpass.Main(os.Args[1:]))
	}
	if rex.Version == "" {
		// The app's own server: GoRex's version is the app's.
		rex.Version = mygo.App.Version()
	}
	// -server runs the session server, and -server -resume <state> the one
	// a server upgrading in place becomes; other arguments are AppKit's,
	// as -NSWindowResizeTime, which it reads itself.
	if len(os.Args) > 1 && os.Args[1] == "-server" {
		log.SetPrefix("[server] ")
		var err error
		if len(os.Args) > 3 && os.Args[2] == "-resume" {
			err = rex.Resume(os.Args[3])
		} else {
			err = rex.Serve()
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	// -bridge, run by another GoRex over ssh, connects it to the session
	// server of the profile named.
	if len(os.Args) > 2 && os.Args[1] == "-bridge" {
		runBridge(os.Args[2])
		return
	}
	// The state of the sessions lives in the app's data directory, which
	// the server it starts takes from GOREX_DIR: "GoRex", or "GoRex Dev"
	// under mygo dev, which keeps the installed app's sessions apart.
	if os.Getenv("GOREX_DIR") == "" {
		if dir, err := mygo.App.Path(mygo.PathUserData); err == nil {
			os.Setenv("GOREX_DIR", dir)
		}
	}
	// A command (internal/cli) runs where it was typed, without a window.
	// On Windows the shell runs gorex.com for it (cmd/gorex): gorex.exe,
	// a GUI program, has no console to write to unless its output goes
	// through a pipe or to a file.
	if ran, code := cli.Run(os.Stdout, os.Args[1:], mygo.App.Version()); ran {
		os.Exit(code)
	}
	registerFonts()
	a := &App{stateKey: "main", k: &lightColors}
	a.loadSettings()
	a.registerProtocols()
	// ssh [-A | -a] [--plain | --server] <destination> opens a window on
	// the sessions of a host: of GoRex's server there, or with ssh alone,
	// as the host's settings say, or --plain or --server. -A forwards the
	// ssh agent to it and -a doesn't, as ssh's own -A and -a, over the
	// host's switch and ssh's configuration, for this window. Its window
	// keeps a place of its own, and the process is the window's: it quits
	// when the window closes, on macOS too, as ssh itself ends with its
	// session.
	oneOff := len(os.Args) > 2 && os.Args[1] == "ssh"
	if oneOff {
		agent, force, spec, err := sshArgs(os.Args[2:])
		var b binding
		if err == nil {
			b, err = hostBinding(spec, force)
		}
		if err != nil {
			a.err = "Can't connect to " + strings.Join(os.Args[2:], " ") + ": " + err.Error()
		} else {
			b.target.Agent = agent
			a.bind = b
			a.stateKey = b.key()
		}
	} else if len(os.Args) > 2 && os.Args[1] == "serial" {
		// serial <name> opens a window on a serial host, named as its
		// dialog does or by its key, a window of the port's own as ssh's.
		oneOff = true
		if r, ok := findSerial(strings.Join(os.Args[2:], " ")); ok {
			a.bind = serialBinding(r)
			a.stateKey = a.bind.key()
		} else {
			a.err = "No serial host is named " + strings.Join(os.Args[2:], " ") + ". Add it with Add Host… and choose Serial port."
		}
	} else if a.eff.General.StartWith == "lastHost" || runtime.GOOS == "android" {
		// The host used last, as the settings say, when none is named;
		// always on Android, which has no sessions of its own.
		if rs := loadRemotes(); len(rs) > 0 && rs[0].Kind == kindSerial {
			a.bind = serialBinding(rs[0])
		} else if len(rs) > 0 {
			if b, err := hostBinding(rs[0].Target, ""); err == nil {
				a.bind = b
			}
		}
	}
	// Updates from gorex.goclaw.org (mygo.json's updates): checked in the
	// background after launch and daily, and from the palette. Builds
	// that cannot update themselves, as dev builds, never check.
	mygo.Use(native.Plugin)
	mygo.App.SetMenu(a.menu())
	a.watchRebuild()
	mygo.App.WhenReady(a.open)
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && a.win == nil {
			a.open()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		if runtime.GOOS != "darwin" || oneOff {
			mygo.App.Quit()
		}
	})
	a.watchAway()
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.saveNow()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// runBridge carries the connections of a GoRex at the other end of ssh to
// the server of profile, whose state lives in ~/.config/<profile>. Its
// standard output carries nothing else.
func runBridge(profile string) {
	if profile == "" || profile == "." || profile == ".." || strings.ContainsAny(profile, `/\`) {
		log.Fatalf("invalid profile name %q", profile)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	os.Setenv("GOREX_DIR", filepath.Join(home, ".config", profile))
	log.SetOutput(os.Stderr)
	log.SetPrefix("[bridge] ")
	if err := rex.Bridge(os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// open opens the window, which connects to its server and shows the tabs
// it kept.
func (a *App) open() {
	a.reset()
	opts := mygo.WindowOptions{
		Title:                "GoRex",
		Width:                1000,
		Height:               620,
		MinWidth:             560,
		MinHeight:            340,
		StateKey:             a.stateKey,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 15},
		BackgroundColor:      "light-dark(#efe1e6, #231e27)",
		Content:              ui.View(a.view),
		// The material behind the window, where the view draws no
		// background; a Windows window is made with it, or never has one.
		Vibrancy: mygo.Vibrancy(a.eff.Appearance.WindowMaterial),
		// On a Mac, the click that brings the window to the front only
		// activates it, as in other Mac apps. Without this, that click
		// reached an open dialog's backdrop and closed the dialog.
		ConsumeActivationClick: runtime.GOOS == "darwin",
	}
	a.material = a.eff.Appearance.WindowMaterial
	if ownControls {
		// The title bar draws the window's controls (windowControls).
		opts.TitleBarStyle, opts.Frameless = mygo.TitleBarDefault, true
	}
	if roundsOwnCorners {
		// Outside its rounded corners, the window shows what is behind
		// it (view).
		opts.Transparent, opts.BackgroundColor = true, "rgba(0, 0, 0, 0)"
	}
	win := mygo.NewWindow(opts)
	a.win = win
	a.debugHook()
	win.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting && !a.confirmUnsaved(a.modifiedPanes()) {
			e.PreventDefault()
		}
	})
	win.OnClosed(func() {
		a.saveNow()
		a.quitting = true
		a.gen.Add(1) // stops connecting
		a.detachAll()
		if a.askSrv != nil {
			a.askSrv.Close()
		}
		a.win = nil
	})
	a.startConnecting(win, a.bind, "Connecting to "+a.bind.label()+"…")
}

// saveNow sends the layout, and the host's settings when they changed,
// to the server and waits for them to be kept.
func (a *App) saveNow() {
	if a.client == nil || len(a.tabs) == 0 && !a.quitting {
		return
	}
	b, err := json.Marshal(a.snapshot())
	if err != nil {
		return
	}
	settings := a.settingsDue
	a.settingsDue = false
	host := encodeHost(a.host)
	done := make(chan struct{})
	go func() {
		if settings {
			a.client.Set("settings", host)
		}
		a.client.Set("layout", b)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

// reset forgets the tabs of the window, as when it closed or connects
// to another server.
func (a *App) reset() {
	a.tabs, a.active, a.focusReq = nil, 0, nil
	a.paletteOpen, a.hostOpen, a.renaming = false, false, nil
	a.saveDue, a.quitting, a.lastSnapshot, a.title = false, false, "", ""
	a.err, a.errAction, a.errRun = "", "", nil
	a.resumeOffers = nil
}

// staleServer reports whether the server runs another build of the app
// than this one, as after mygo dev rebuilt it.
func staleServer(h rex.Hello) bool {
	exe, at := rex.Executable()
	return h.Exe != exe || !h.ExeTime.Equal(at)
}
