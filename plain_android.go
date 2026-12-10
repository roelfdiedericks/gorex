//go:build android

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"gorex/internal/remote"
	"gorex/internal/rex"
)

// Android runs no programs of an app's: a plain host's server runs in the
// app (rex.InProcess), and each of its sessions is a shell of GoRex's own
// ssh client (plainTTY), which logs in in the session's terminal, asking
// there what ssh would ask there.
func init() {
	rex.InProcess = true
	rex.Spawner = spawnPlain
}

// spawnPlain runs a plain host's session, of argv as plainCommand makes
// it: ssh, its options, --, the destination and the host's command.
func spawnPlain(argv []string, cols, rows int) (rex.TTY, error) {
	opts, spec, command, ok := splitSSH(argv)
	if !ok {
		return nil, fmt.Errorf("not an ssh command: %q", argv)
	}
	t, err := remote.Resolve(spec, opts)
	if err != nil {
		return nil, err
	}
	p := &plainTTY{cols: cols, rows: rows, done: make(chan struct{})}
	p.inR, p.inW = io.Pipe()
	p.outR, p.outW = io.Pipe()
	go p.run(t, command)
	return p, nil
}

// splitSSH reads ssh's command line: its options, the destination after
// --, and the command after that, as one.
func splitSSH(argv []string) (opts []string, spec, command string, ok bool) {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "--" {
			if i+1 >= len(argv) {
				return nil, "", "", false
			}
			return argv[1:i], argv[i+1], strings.Join(argv[i+2:], " "), true
		}
	}
	return nil, "", "", false
}

// plainTTY is a plain host's session on Android: it logs in to the host
// in the session's terminal, then carries a shell there.
type plainTTY struct {
	inR  *io.PipeReader // what is typed
	inW  *io.PipeWriter
	outR *io.PipeReader // what the terminal shows
	outW *io.PipeWriter

	mu         sync.Mutex
	shell      *remote.Shell
	cols, rows int
	rest       []byte // typed after the answer to the last prompt
	killed     bool

	done chan struct{}
	code int
}

func (p *plainTTY) Read(b []byte) (int, error)  { return p.outR.Read(b) }
func (p *plainTTY) Write(b []byte) (int, error) { return p.inW.Write(b) }

func (p *plainTTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cols, p.rows = cols, rows
	if p.shell != nil {
		return p.shell.Resize(cols, rows)
	}
	return nil
}

func (p *plainTTY) Wait() int {
	<-p.done
	return p.code
}

func (p *plainTTY) Kill() {
	p.mu.Lock()
	p.killed = true
	sh := p.shell
	p.mu.Unlock()
	if sh != nil {
		sh.Close()
	}
	p.inR.CloseWithError(io.ErrClosedPipe)
}

func (p *plainTTY) Close() error {
	p.Kill()
	return nil
}

// run logs in to t and runs the shell, or command, there, until it ends,
// with ssh's exit code: 255 when it couldn't, as ssh's.
func (p *plainTTY) run(t remote.Target, command string) {
	defer close(p.done)
	defer p.outW.Close()
	out := crlf{p.outW}
	ask := func(text, prompt string) (string, error) {
		io.WriteString(out, text)
		// What it asks of a host's key is seen as typed; a password
		// or a code is not.
		return p.readLine(strings.Contains(text, "(yes/no"))
	}
	p.mu.Lock()
	cols, rows := p.cols, p.rows
	p.mu.Unlock()
	sh, err := remote.OpenShell(t, command, cols, rows, out, ask)
	if err != nil {
		if !errors.Is(err, io.ErrClosedPipe) {
			fmt.Fprintf(out, "ssh: %v\n", err)
		}
		p.code = 255
		return
	}
	p.mu.Lock()
	p.shell = sh
	killed, rest := p.killed, p.rest
	if p.cols != cols || p.rows != rows {
		sh.Resize(p.cols, p.rows)
	}
	p.mu.Unlock()
	if killed {
		sh.Close()
	}
	go func() {
		if len(rest) > 0 {
			sh.Write(rest)
		}
		io.Copy(sh, p.inR)
	}()
	io.Copy(p.outW, sh)
	p.code = sh.Wait()
}

// readLine reads a line typed in the terminal, shown as typed when echo,
// as a terminal in its line mode: Backspace takes the last character
// back, Ctrl+U the line, and Ctrl+C or Ctrl+D cancels.
func (p *plainTTY) readLine(echo bool) (string, error) {
	var line []byte
	buf := make([]byte, 256)
	for {
		n, err := p.inR.Read(buf)
		if err != nil {
			return "", err
		}
		for i := 0; i < n; i++ {
			b := buf[i]
			switch b {
			case '\r', '\n':
				p.mu.Lock()
				p.rest = append(p.rest[:0], bytes.TrimLeft(buf[i+1:n], "\n")...)
				p.mu.Unlock()
				p.outW.Write([]byte("\r\n"))
				return string(line), nil
			case 0x7f, 0x08:
				if len(line) > 0 {
					_, size := utf8.DecodeLastRune(line)
					line = line[:len(line)-size]
					if echo {
						p.outW.Write([]byte("\b \b"))
					}
				}
			case 0x15:
				if echo {
					p.outW.Write(bytes.Repeat([]byte("\b \b"), utf8.RuneCount(line)))
				}
				line = line[:0]
			case 0x03, 0x04:
				p.outW.Write([]byte("\r\n"))
				return "", errors.New("cancelled")
			case 0x1b:
				// An escape sequence, as of an arrow key: no part of
				// what is typed.
				i = skipEscape(buf[:n], i)
			default:
				if b >= 0x20 {
					line = append(line, b)
					if echo {
						p.outW.Write([]byte{b})
					}
				}
			}
		}
	}
}

// skipEscape returns the index of the last byte of the escape sequence
// that begins at i in b, as far as b has it.
func skipEscape(b []byte, i int) int {
	if i+1 >= len(b) || b[i+1] != '[' && b[i+1] != 'O' {
		return i
	}
	j := i + 2
	for j < len(b) && (b[j] < 0x40 || b[j] > 0x7e) {
		j++
	}
	return min(j, len(b)-1)
}

// crlf writes text with its line ends as a terminal takes them.
type crlf struct{ w io.Writer }

func (c crlf) Write(b []byte) (int, error) {
	if _, err := c.w.Write(bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))); err != nil {
		return 0, err
	}
	return len(b), nil
}
