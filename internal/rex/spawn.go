//go:build darwin || linux || windows

package rex

import (
	"io"
	"log"
)

// An app that can't start programs of its own, as one on Android, runs
// its servers in its process (InProcess), and its sessions' commands in
// what a Spawner gives in place of a pseudo-terminal, as GoRex's own ssh
// client for a plain host.

// TTY is what a Spawner runs a session's command in: what it prints and
// what is typed to it, its size, and its end.
type TTY interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	// Wait waits for the command to end, and returns its exit code.
	Wait() int
	// Kill ends the command.
	Kill()
}

// Spawner, when set, runs each session's command, argv, in a terminal
// of cols×rows that it gives, instead of a pseudo-terminal.
var Spawner func(argv []string, cols, rows int) (TTY, error)

// InProcess has EnsureServer start a server that none runs in this
// process, rather than as a process of its own.
var InProcess bool

// spawned is a session's TTY of a Spawner, as a session's tty. It has no
// process of this machine's: no pid, and nothing in the foreground.
type spawned struct{ TTY }

func (s spawned) read(b []byte) (int, error)        { return s.Read(b) }
func (s spawned) write(b []byte) (int, error)       { return s.Write(b) }
func (s spawned) close() error                      { return s.Close() }
func (s spawned) resize(cols, rows, _, _ int) error { return s.Resize(cols, rows) }
func (s spawned) pid() int                          { return 0 }
func (s spawned) kill()                             { s.Kill() }
func (s spawned) foreground() int                   { return 0 }
func (s spawned) wait() int                         { return s.Wait() }
func (s spawned) hangup()                           { s.Kill() }

// serveInProcess starts the server of directory dir in this process.
func serveInProcess(dir string) {
	go func() {
		if err := serve(dir, ""); err != nil {
			log.Printf("rex: the server of %s: %v", dir, err)
		}
	}()
}
