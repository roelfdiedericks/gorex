package main

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"gorex/internal/askpass"
	"gorex/internal/remote"
	"gorex/internal/rex"
)

// binding is the server a window shows the sessions of: this machine's;
// one reached over ssh (remote); or one on this machine of a host's own:
// for a host reached over plain ssh, whose sessions run ssh to it
// (plain), or a serial host's, whose session opens its port (serial, its
// key; port the port's name, as "COM8", and line its speed and framing,
// as "115200 8N1").
type binding struct {
	remote bool
	plain  bool
	target remote.Target
	serial string
	port   string
	line   string
}

func (b binding) key() string {
	switch {
	case b.serial != "":
		return "serial/" + b.serial
	case b.plain:
		return "plain/" + b.target.Key()
	case b.remote:
		return "ssh/" + b.target.Key()
	}
	return "local"
}

func (b binding) label() string {
	switch {
	case b.serial != "":
		return labelOf(b)
	case b.host():
		return b.target.Spec
	}
	return thisMachine()
}

// host reports whether b is another machine's, reached over ssh.
func (b binding) host() bool { return b.remote || b.plain }

// away reports whether b is other than this machine's own sessions: a
// host's, or a serial port's.
func (b binding) away() bool { return b.host() || b.serial != "" }

// noFiles reports whether b's window can't reach the files of its
// sessions' machine, as for a plain host or a serial port.
func (b binding) noFiles() bool { return b.plain || b.serial != "" }

// dir is the directory of the local server of b: the app's, or a plain
// or serial host's own.
func (b binding) dir() string {
	switch {
	case b.serial != "":
		return hostDir(b.serial)
	case b.plain:
		return hostDir(b.target.Key())
	}
	return rex.Dir()
}

// hostDir is the directory of the server of the plain or serial host of
// key, its sessions, layout and settings, among the app's data.
func hostDir(key string) string {
	name := []rune(key)
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-@", c)) {
			name[i] = '_'
		}
	}
	return filepath.Join(rex.Dir(), "hosts", string(name))
}

var (
	payloadOnce sync.Once
	payload     remote.Payload
	payloadErr  error
)

// loadPayload finds the Linux server among the app's resources, once.
func loadPayload() (remote.Payload, error) {
	payloadOnce.Do(func() {
		dir, err := mygo.App.Path(mygo.PathResources)
		if err != nil {
			payloadErr = err
			return
		}
		payload, payloadErr = remote.LoadPayload(dir)
	})
	return payload, payloadErr
}

// upgradeLoop is how many times within upgradeWindow a window upgrades a
// server before it takes it for a loop: another GoRex, of another build,
// connected to the same server, upgrades it back to its own build, which
// drops this window's connection, which upgrades it again as it
// reconnects, and so on.
const (
	upgradeLoop   = 3
	upgradeWindow = 30 * time.Second
)

// upgradeGuard counts a window's upgrades of its server.
type upgradeGuard struct {
	mu    sync.Mutex
	times []time.Time
}

// allow notes an upgrade about to be made, and reports whether it may be:
// not when the window made upgradeLoop of them within upgradeWindow.
func (g *upgradeGuard) allow() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.times = slices.DeleteFunc(g.times, func(t time.Time) bool { return now.Sub(t) > upgradeWindow })
	if len(g.times) >= upgradeLoop {
		return false
	}
	g.times = append(g.times, now)
	return true
}

func (g *upgradeGuard) reset() {
	g.mu.Lock()
	g.times = nil
	g.mu.Unlock()
}

// upgradeLoopError is dialBinding's error when the window stops upgrading
// a server that another GoRex keeps upgrading back to its build.
type upgradeLoopError struct {
	host, other string
}

func (e *upgradeLoopError) Error() string {
	return fmt.Sprintf("Another GoRex keeps replacing the session server on %s with its own build (%s). This GoRex replaced it back %d times in %d seconds. The sessions are kept, but neither window can stay connected. Close the other GoRex, or update it to this build, then click Connect Again.",
		e.host, e.other, upgradeLoop, int(upgradeWindow.Seconds()))
}

// dialBinding connects to the server of b, telling prog how it goes, and
// asking the user through login what ssh asks; with none, ssh asks
// nothing. The link is nil for this machine's server. A server another
// build of GoRex started is replaced by this build's, keeping its
// sessions, when it is older (chooseServer), unless guard says this window
// does so in a loop; a nil guard leaves the server as it is. One of a
// newer protocol is not used. restart has it replaced even where that
// ends its sessions. old tells that the server is another build's, which
// was kept: where a release can't replace it without ending its
// sessions, the window asks first (attachBinding).
func dialBinding(b binding, prog remote.Progress, login *askpass.Session, restart bool, guard *upgradeGuard) (client *rex.Client, link *remote.Link, h rex.Hello, old bool, err error) {
	if !b.remote {
		client, err = rex.Connect(rex.LocalDialer(b.dir()))
	} else {
		var p remote.Payload
		if p, err = loadPayload(); err != nil {
			return nil, nil, rex.Hello{}, false, err
		}
		// gorex ssh -A or -a decides for the window; else the host's
		// switch forwards the agent, or ssh's configuration decides.
		t := b.target
		if t.Agent == "" && forwardsAgent(t.Key()) {
			t.Agent = "yes"
		}
		if link, err = remote.Open(t, filepath.Base(rex.Dir()), p, prog, login); err != nil {
			return nil, nil, rex.Hello{}, false, err
		}
		if client, err = rex.Connect(link.Dial); err != nil {
			link.Close()
			return nil, nil, rex.Hello{}, false, err
		}
	}
	if err != nil {
		return nil, nil, rex.Hello{}, false, err
	}
	fail := func(err error) (*rex.Client, *remote.Link, rex.Hello, bool, error) {
		client.Close()
		if link != nil {
			link.Close()
		}
		return nil, nil, rex.Hello{}, false, err
	}
	if h, err = client.Hello(); err != nil {
		return fail(err)
	}
	other := !b.remote && staleServer(h) || b.remote && h.Exe != link.Exe()
	choice := chooseServer(h, other, mygo.App.Version())
	if choice == newerServer && !restart {
		return fail(&remote.StopError{Reason: fmt.Sprintf("The session server on %s is from a newer GoRex (%s). Update GoRex to connect to it.", b.label(), h.GoRex)})
	}
	stale := choice == replaceServer
	if other && !stale && !restart {
		prog.Log(fmt.Sprintf("the server running on %s is from another build of GoRex (%s), not older than this one (%s); keeping it. Restart Session Server… in the palette replaces it with this build's.",
			b.label(), h.GoRex, mygo.App.Version()))
	}
	if stale && !b.remote && runtime.GOOS == "windows" {
		// This machine's server can't be replaced in place on Windows,
		// and a new one ends the sessions: a release keeps the one
		// running, and asks only for another protocol (attachBinding);
		// a development build keeps it too, and says so (old), with
		// Replace server to end them when the user chooses.
		stale = false
		if mygo.IsDev() && !restart {
			return client, link, h, true, nil
		}
	}
	if guard != nil && (restart || stale) {
		// A server another build started runs that build's code: it
		// becomes one of this build's in place, keeping its sessions,
		// or, where it can't, a new one starts, ending them, which a
		// release does only when asked.
		if !restart && !guard.allow() {
			return fail(&upgradeLoopError{host: b.label(), other: h.Exe})
		}
		exe, _ := rex.Executable()
		if b.remote {
			exe = link.Exe()
		}
		prog.Status("Upgrading the session server on " + b.label() + "…")
		prog.Log(fmt.Sprintf("the server running on %s (pid %d) is from another version of GoRex; replacing it with this version's server and keeping its sessions", b.label(), h.PID))
		prog.Log(fmt.Sprintf("from %s to %s", h.Exe, exe))
		nc, err := client.Upgrade(h, exe)
		if errors.Is(err, rex.ErrNoUpgrade) {
			if !restart && !mygo.IsDev() {
				prog.Log("the server cannot be replaced while it runs; keeping it, because replacing it ends its sessions")
				return client, link, h, true, nil
			}
			prog.Log("the server cannot be replaced while it runs, so it is restarting; this ends its sessions")
			nc, err = client.Restart(h.PID)
		}
		if err != nil {
			return fail(err)
		}
		client = nc
		if h, err = client.Hello(); err != nil {
			return fail(err)
		}
	}
	return client, link, h, false, nil
}

// serverChoice is what a window does with the server it connected to.
type serverChoice int

const (
	keepServer serverChoice = iota
	// replaceServer: this build's server takes its place (dialBinding).
	replaceServer
	// newerServer: its protocol is newer than this GoRex's, which can't
	// use it.
	newerServer
)

// chooseServer decides for a server that this build (of GoRex version
// mine) connected to, whose hello is h, and which another build started
// when other: it is replaced only when its protocol or its version of
// GoRex is older, so that two windows of different builds of the same
// version leave it be, rather than replace it back and forth, and an
// older GoRex never replaces a newer server.
func chooseServer(h rex.Hello, other bool, mine string) serverChoice {
	switch {
	case h.Version > rex.ProtocolVersion:
		return newerServer
	case !other:
		return keepServer
	case h.Version < rex.ProtocolVersion, rex.Older(h.GoRex, mine):
		return replaceServer
	}
	return keepServer
}

// retryDelays are the waits between attempts to connect, the last one
// repeating; the settings say how many attempts.
var retryDelays = []time.Duration{1, 2, 4, 8}

// startConnecting connects the window to the server of b, in the
// background. For a host over ssh it shows the Connection Log until the
// connection is made, which closes it unless the user opened it.
func (a *App) startConnecting(win *mygo.Window, b binding, status string) {
	if !localSessions && !b.host() {
		// Android runs no sessions of this machine's (localSessions):
		// its windows show a host's, of GoRex's server there or of
		// plain ssh.
		a.status, a.connDown = "", true
		a.err, a.errAction, a.errRun = "GoRex on Android connects to the sessions of a host. Add one to start.", "Add Host…", func() { a.editHost("", false) }
		return
	}
	a.status, a.connDown = status, false
	if b.remote && !a.logOpen && is(a.eff.General.LogWhileConnecting) {
		a.logOpen, a.logAuto = true, true
	}
	restart := a.restartNext
	a.restartNext = false
	go a.connectLoop(win, b, a.gen.Add(1), max(a.eff.General.ReconnectAttempts, 1), restart)
}

// localSessions is whether this machine runs sessions of its own: not
// Android, whose windows show those of hosts only.
const localSessions = runtime.GOOS != "android"

// restartServer connects again, restarting the host's server with this
// GoRex's copy of it, which ends its sessions: for a server of another
// protocol.
func (a *App) restartServer() {
	a.err, a.errAction, a.errRun = "", "", nil
	a.restartNext = true
	a.switchTo(a.bind, true)
}

// connectAgain connects again after the window stopped upgrading a
// server another GoRex kept upgrading back.
func (a *App) connectAgain() {
	a.err, a.errAction, a.errRun = "", "", nil
	a.upgrades.reset()
	a.switchTo(a.bind, true)
}

// connectLoop connects the window to the server of b, trying a few times,
// unless the window moves on to another attempt (gen) meanwhile.
func (a *App) connectLoop(win *mygo.Window, b binding, gen int64, attempts int, restart bool) {
	current := func() bool { return a.gen.Load() == gen }
	prog := remote.Progress{
		Status: func(s string) {
			win.Update(func() {
				if current() {
					a.status = s
				}
			})
		},
		Log: func(s string) {
			if current() {
				a.logConn(s)
			}
		},
	}
	for try := 1; ; try++ {
		prog.Log(fmt.Sprintf("connecting to %s, attempt %d of %d", b.label(), try, attempts))
		// What ssh asks shows in the window; its answers last this
		// attempt, and an attempt after asks again.
		var login *askpass.Session
		if b.remote {
			login = a.loginSession(win, b, gen)
		}
		client, link, h, old, err := dialBinding(b, prog, login, restart && try == 1, &a.upgrades)
		if login != nil {
			login.Close()
		}
		if !current() {
			if err == nil {
				client.Close()
				if link != nil {
					link.Close()
				}
			}
			return
		}
		if err == nil {
			// The host's settings, to apply before its tabs show.
			sb, serr := client.Get("settings")
			if serr != nil {
				prog.Log("reading the host's settings: " + serr.Error())
			}
			prog.Log("connected to " + b.label())
			win.Update(func() { a.attachBinding(win, b, gen, client, link, h, old, sb) })
			return
		}
		prog.Log("failed: " + err.Error())
		var loop *upgradeLoopError
		if errors.As(err, &loop) {
			// Retrying would only go on with the other GoRex.
			win.Update(func() {
				if current() {
					a.status = "Stopped: another GoRex keeps replacing the session server on " + b.label()
					a.connDown = true
					a.err = loop.Error()
					a.errAction, a.errRun = "Connect Again", a.connectAgain
				}
			})
			return
		}
		// A login the user cancelled or got wrong, a host key not trusted
		// or changed, GoRex's server that can't run there: retrying by
		// itself would only fail again, and ask the user again. Where the
		// server can't run, the host may do with another folder, or with
		// plain ssh (fallback.go).
		var failed *remote.StopError
		if errors.As(err, &failed) {
			win.Update(func() {
				if current() {
					a.status = failed.Reason
					a.connDown = true
					if failed.CantRun != "" && b.remote {
						a.serverCantRun(b, failed)
					}
				}
			})
			return
		}
		if try == attempts {
			win.Update(func() {
				if current() {
					a.status = fmt.Sprintf("Can't reach %s: %v", b.label(), err)
					a.connDown = true
				}
			})
			return
		}
		d := retryDelays[min(try-1, len(retryDelays)-1)] * time.Second
		win.Update(func() {
			if current() {
				a.status = fmt.Sprintf("Can't reach %s: %v — retrying in %ds", b.label(), err, int(d.Seconds()))
			}
		})
		time.Sleep(d)
		if !current() {
			return
		}
	}
}

// connLogLines is how many lines of the connection's log the window keeps.
const connLogLines = 500

// logConn adds a line to the connection's log, which the Connection Log
// shows, and to the app's.
func (a *App) logConn(s string) {
	log.Print(s)
	a.connLogMu.Lock()
	a.connLog = append(a.connLog, time.Now().Format("15:04:05 ")+s)
	if len(a.connLog) > connLogLines {
		a.connLog = a.connLog[len(a.connLog)-connLogLines:]
	}
	a.connLogMu.Unlock()
}

// connLogText returns the connection's log, one line per element.
func (a *App) connLogText() []string {
	a.connLogMu.Lock()
	defer a.connLogMu.Unlock()
	return slices.Clone(a.connLog)
}

// attachBinding shows the sessions of the server the window connected to;
// old tells that it is another build's, which could not be replaced
// without ending its sessions.
func (a *App) attachBinding(win *mygo.Window, b binding, gen int64, client *rex.Client, link *remote.Link, h rex.Hello, old bool, settings []byte) {
	if a.gen.Load() != gen || a.win != win {
		client.Close()
		if link != nil {
			link.Close()
		}
		return
	}
	a.detachAll()
	a.reset()
	a.client, a.link, a.hello = client, link, h
	setHost(h, b)
	a.setHostSettings(settings)
	a.status, a.connDown = "", false
	if a.logAuto {
		a.logOpen, a.logAuto = false, false
	}
	if old {
		a.err = fmt.Sprintf("The session server on %s is from another version of GoRex. It cannot be replaced while it runs, and replacing it ends its sessions.", b.label())
		a.errAction, a.errRun = "Replace server", a.restartServer
	}
	if h.Version != rex.ProtocolVersion {
		a.err = fmt.Sprintf("The session server on %s uses protocol %d, but this GoRex uses protocol %d. Replacing it with this GoRex's server keeps its sessions on Linux and macOS, but ends them on Windows.",
			b.label(), h.Version, rex.ProtocolVersion)
		a.errAction, a.errRun = "Replace server", a.restartServer
	}
	if !a.restore() {
		a.newTab(hostHome)
		a.adoptKeptEdits()
	}
	a.changed()
	go a.poll(win, client)
	if browserPanes || localSessions {
		// The window takes the browser ops of the sessions' programs,
		// as Tern's does, for its browser panes or tabs of Chrome; an
		// older server does not know them.
		go client.BrowserWindow()
	}
	if !b.host() || b.plain {
		// The server is this machine's: of its own sessions, a serial
		// port's, or a plain host's.
		a.pcHost = h.Host
	}
	if b.host() {
		r := savedRemote{Key: b.target.Key(), Target: b.target.Spec, Kind: kindServer, LastUsed: time.Now()}
		if b.plain {
			// Its server is this machine's, whose name is not the host's.
			r.Kind = kindPlain
		} else {
			r.Name, r.Model, r.GOOS, r.Portable = h.Host.Name, h.Host.Model, h.Host.GOOS, h.Host.Portable
		}
		touchRemote(r)
	}
	if b.serial != "" {
		editRemote(b.serial, "", func(r *savedRemote) { r.LastUsed = time.Now() })
		if r, ok := findRemote(b.serial); ok {
			// A session the server kept since has the settings of then.
			a.applySerial(r)
		}
	}
	// The host's lists show it as it is now, a host the window fell back
	// to plain ssh for too.
	a.remotes, a.hostLabel = loadRemotes(), labelOf(b)
}

// detachAll detaches the window from its sessions, which go on, and from
// the server.
func (a *App) detachAll() {
	a.keepEdits()
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			p.closed = true
			if p.term != nil {
				p.term.Close() // detaches: the session goes on
			}
			if p.Kind == paneWeb {
				a.dropWeb(p)
			}
		}
	}
	if a.client != nil {
		a.client.Close()
		a.client = nil
	}
	if a.link != nil {
		a.link.Close()
		a.link = nil
	}
}
