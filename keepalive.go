package main

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/foreground"
)

// GoRex on Android keeps its connections while the user is in other apps
// with a foreground service and its notification (plugins/foreground):
// Android 15 and later block an app's network a few seconds after it leaves
// the screen otherwise, which ends a plain host's shells and the link to
// GoRex's server. With the setting off (General.KeepConnections), GoRex
// connects again when the user comes back.

// keepResync makes syncKeep start the service anew, as it may have been
// refused while GoRex was out of sight.
const keepResync = "\x00"

// keepWanted is the host the foreground service keeps the connection to,
// "" for none.
func (a *App) keepWanted() string {
	if !ownKeys || !is(a.eff.General.KeepConnections) || a.client == nil || !a.bind.host() {
		return ""
	}
	return a.hostName()
}

// syncKeep starts, changes or stops the foreground service as the window
// is connected to a host or not, once a frame.
func (a *App) syncKeep() {
	want := a.keepWanted()
	if want == a.keeping {
		return
	}
	a.keeping = want
	go func() {
		var err error
		if want == "" {
			err = foreground.Stop(context.Background())
		} else {
			err = foreground.Start(context.Background(), foreground.Options{
				Title:  "Connected to " + want,
				Text:   "GoRex keeps the connection open while you use other apps.",
				Action: "Disconnect",
			})
		}
		if err != nil {
			log.Print("keeping the connection: ", err)
		}
	}()
}

// watchAway hears GoRex leave the screen and come back: on Android, a
// connection lost meanwhile connects again, and the shells of a plain
// host that ended meanwhile start again.
func (a *App) watchAway() {
	if !ownKeys {
		return
	}
	foreground.OnAction(func() {
		if a.win != nil {
			a.win.Update(a.disconnect)
		}
	})
	mygo.Power.OnSuspend(func() {
		if a.win != nil {
			a.win.Update(func() { a.awaySince = time.Now() })
		}
	})
	mygo.Power.OnResume(func() {
		if a.win != nil {
			a.win.Update(a.comeBack)
		}
	})
}

// comeBack connects again what went while GoRex was out of sight.
func (a *App) comeBack() {
	away := a.awaySince
	a.awaySince = time.Time{}
	a.keeping = keepResync
	if away.IsZero() || !a.bind.host() {
		return
	}
	if a.connDown && a.lostAt.After(away) {
		a.connectAgain()
		return
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.ended && p.endedAt.After(away) {
				a.restartPane(p)
			}
		}
	}
}

// disconnect ends the window's connection to its host, as the
// notification's Disconnect asks: a plain host's shells end, and GoRex's
// server keeps its sessions. Retry connects again.
func (a *App) disconnect() {
	if a.client == nil || !a.bind.host() {
		return
	}
	if a.bind.plain {
		for _, t := range a.tabs {
			for _, p := range t.panes() {
				if p.SID != "" {
					a.client.Kill(p.SID)
				}
			}
		}
	}
	a.gen.Add(1) // stops connecting again
	a.detachAll()
	a.status, a.connDown = "Disconnected from "+a.bind.label(), true
	a.changed()
}
