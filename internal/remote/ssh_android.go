//go:build android

package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"gorex/internal/askpass"
	"gorex/internal/rex"
)

// Android has no ssh to run: GoRex is its own ssh client there. It logs
// in with the key it makes for the device (DeviceKey), the identity files
// a host's options name (-i), and passwords the user types; it keeps the
// keys of the hosts it trusts in a known_hosts of its own. One connection
// to a host carries all that GoRex runs there.

// Resolve reads spec, [ssh://][user@]host[:port], and the -l, -p and -i
// of opts: there is no ssh configuration to ask. A user must be named.
func Resolve(spec string, opts []string) (Target, error) {
	if spec == "" || strings.HasPrefix(spec, "-") || strings.ContainsFunc(spec, unicode.IsSpace) {
		return Target{}, fmt.Errorf("not an ssh destination: %q", spec)
	}
	t := Target{Spec: spec, Opts: opts, Port: "22"}
	rest := strings.TrimPrefix(spec, "ssh://")
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		t.User, rest = rest[:i], rest[i+1:]
	}
	if host, port, err := net.SplitHostPort(rest); err == nil {
		t.Host, t.Port = host, port
	} else {
		t.Host = strings.Trim(rest, "[]")
	}
	for i := 0; i+1 < len(opts); i++ {
		switch opts[i] {
		case "-l":
			t.User = opts[i+1]
		case "-p":
			t.Port = opts[i+1]
		}
	}
	if t.Host == "" {
		return Target{}, fmt.Errorf("not an ssh destination: %q", spec)
	}
	if t.User == "" {
		return Target{}, fmt.Errorf("name the user too, as user@%s", t.Host)
	}
	return t, nil
}

// keysDir holds the device's key and the hosts' keys.
func keysDir() string { return filepath.Join(rex.Dir(), "ssh") }

var deviceKeyMu sync.Mutex

// DeviceKey returns the device's key, made the first time: its signer,
// and its public half as a line of authorized_keys, for the hosts the
// user logs in to with it.
func DeviceKey() (ssh.Signer, string, error) {
	deviceKeyMu.Lock()
	defer deviceKeyMu.Unlock()
	path := filepath.Join(keysDir(), "id_ed25519")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, "", err
		}
		block, err := ssh.MarshalPrivateKey(priv, "gorex@android")
		if err != nil {
			return nil, "", err
		}
		data = pem.EncodeToMemory(block)
		if err := os.MkdirAll(keysDir(), 0o700); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, "", err
		}
	} else if err != nil {
		return nil, "", err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, "", err
	}
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " gorex@android"
	return signer, pub, nil
}

// knownHostsFile is where the keys of the hosts the user trusts are.
func knownHostsFile() string { return filepath.Join(keysDir(), "known_hosts") }

var knownMu sync.Mutex

// knownKeys returns the keys known for the host at addr, host:port.
func knownKeys(addr string) ([]ssh.PublicKey, error) {
	knownMu.Lock()
	defer knownMu.Unlock()
	data, err := os.ReadFile(knownHostsFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	name := knownhosts.Normalize(addr)
	var keys []ssh.PublicKey
	for len(data) > 0 {
		_, hosts, key, _, rest, err := ssh.ParseKnownHosts(data)
		if err != nil {
			break
		}
		for _, h := range hosts {
			if h == name {
				keys = append(keys, key)
			}
		}
		data = rest
	}
	return keys, nil
}

// addKnown adds key as the key of the host at addr.
func addKnown(addr string, key ssh.PublicKey) error {
	knownMu.Lock()
	defer knownMu.Unlock()
	if err := os.MkdirAll(keysDir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(knownHostsFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(addr)}, key))
	return err
}

// algorithms are the host key algorithms of keys: a host offers the one
// known for it, not another it has too.
func algorithms(keys []ssh.PublicKey) []string {
	var algs []string
	for _, k := range keys {
		if k.Type() == ssh.KeyAlgoRSA {
			algs = append(algs, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
		} else {
			algs = append(algs, k.Type())
		}
	}
	return algs
}

// keyName is the name ssh gives a key's type, as "ED25519".
func keyName(k ssh.PublicKey) string {
	switch k.Type() {
	case ssh.KeyAlgoED25519:
		return "ED25519"
	case ssh.KeyAlgoRSA:
		return "RSA"
	case ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return "ECDSA"
	}
	return strings.ToUpper(k.Type())
}

// clients are the connections to hosts, by Target.Key, which the ssh's of
// a connect and the windows on a host share while they last.
var clients = struct {
	sync.Mutex
	m map[string]*ssh.Client
}{m: map[string]*ssh.Client{}}

// askers numbers the attempts to log in, which ask the user as an ssh
// does its askpass.
var askers atomic.Int64

// errCancelled is a prompt the user cancelled.
var errCancelled = errors.New("cancelled")

// asker asks the user what logging in to a host asks, as ssh asks its
// askpass or in its terminal: text as ssh words it, prompt as
// SSH_ASKPASS_PROMPT ("" for a secret). It returns errCancelled when the
// user cancelled.
type asker func(text, prompt string) (string, error)

// client returns the connection to t, logging in first when there is
// none: what it says goes to out, as ssh's error output would. It asks
// the user through ask, or with none, nothing; done, when it closes,
// ends the login.
func client(t Target, out io.Writer, ask asker, done <-chan struct{}) (*ssh.Client, error) {
	clients.Lock()
	defer clients.Unlock()
	if c := clients.m[t.Key()]; c != nil {
		return c, nil
	}
	c, err := dial(t, out, ask, done)
	if err != nil {
		return nil, err
	}
	clients.m[t.Key()] = c
	go func() {
		c.Wait()
		clients.Lock()
		if clients.m[t.Key()] == c {
			delete(clients.m, t.Key())
		}
		clients.Unlock()
	}()
	go keepAlive(c)
	return c, nil
}

// keepAlive asks the host every 15 seconds whether it is there, as
// ServerAliveInterval=15 does, and closes the connection when it does not
// answer within 3 of them.
func keepAlive(c *ssh.Client) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for range tick.C {
		answered := make(chan error, 1)
		go func() {
			_, _, err := c.SendRequest("keepalive@openssh.com", true, nil)
			answered <- err
		}()
		select {
		case err := <-answered:
			if err != nil {
				return
			}
		case <-time.After(45 * time.Second):
			c.Close()
			return
		}
	}
}

// dial connects to t and logs in, asking the user through ask, or with
// none, nothing, until done closes.
func dial(t Target, out io.Writer, ask asker, done <-chan struct{}) (*ssh.Client, error) {
	addr := net.JoinHostPort(t.Host, t.Port)
	known, err := knownKeys(addr)
	if err != nil {
		return nil, err
	}
	canAsk := ask != nil
	if !canAsk {
		ask = func(string, string) (string, error) { return "", errors.New("nothing can ask the user") }
	}
	signers, err := identities(t, out, ask)
	if err != nil {
		return nil, err
	}
	auth := []ssh.AuthMethod{ssh.PublicKeys(signers...)}
	if canAsk {
		auth = append(auth,
			ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i, q := range questions {
					a, err := ask(q, "")
					if err != nil {
						return nil, err
					}
					answers[i] = a
				}
				return answers, nil
			}),
			ssh.RetryableAuthMethod(ssh.PasswordCallback(func() (string, error) {
				return ask(t.User+"@"+t.Host+"'s password: ", "")
			}), 3))
	}
	cfg := &ssh.ClientConfig{
		User:              t.User,
		Auth:              auth,
		HostKeyAlgorithms: algorithms(known),
		Timeout:           10 * time.Second,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			for _, k := range known {
				if bytes.Equal(k.Marshal(), key.Marshal()) {
					return nil
				}
			}
			if len(known) > 0 {
				fmt.Fprintln(out, "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@")
				fmt.Fprintln(out, "@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @")
				fmt.Fprintln(out, "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@")
				fmt.Fprintf(out, "The %s key sent by the remote host is %s.\n", keyName(key), ssh.FingerprintSHA256(key))
				fmt.Fprintln(out, "Host key verification failed.")
				return errors.New("host key verification failed")
			}
			fp := ssh.FingerprintSHA256(key)
			ip := remote.String()
			if h, _, err := net.SplitHostPort(ip); err == nil {
				ip = h
			}
			text := fmt.Sprintf("The authenticity of host '%s (%s)' can't be established.\n%s key fingerprint is %s.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ",
				knownhosts.Normalize(addr), ip, keyName(key), fp)
			a, err := ask(text, "")
			if err != nil || a != "yes" && a != fp {
				fmt.Fprintln(out, "Host key verification failed.")
				return errors.New("host key verification failed")
			}
			if err := addKnown(addr, key); err != nil {
				return err
			}
			fmt.Fprintf(out, "Warning: Permanently added '%s' (%s) to the list of known hosts.\n", knownhosts.Normalize(addr), keyName(key))
			return nil
		},
	}
	conn, err := net.DialTimeout("tcp", addr, cfg.Timeout)
	if err != nil {
		fmt.Fprintf(out, "connect to host %s port %s: %v\n", t.Host, t.Port, err)
		return nil, err
	}
	if done != nil {
		// A prompt the user cancels ends the connect.
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-done:
				conn.Close()
			case <-stop:
			}
		}()
	}
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		if strings.Contains(err.Error(), "unable to authenticate") {
			fmt.Fprintf(out, "%s@%s: Permission denied (publickey,password).\n", t.User, t.Host)
			if _, pub, err := DeviceKey(); err == nil {
				fmt.Fprintln(out, "This device logs in with its own key; to log in without a password, add it to ~/.ssh/authorized_keys on the host: "+pub)
			}
		} else if !strings.Contains(err.Error(), "host key verification failed") {
			fmt.Fprintln(out, err)
		}
		return nil, err
	}
	return ssh.NewClient(cc, chans, reqs), nil
}

// identities are the keys to log in to t with: the identity files of its
// options (-i), and the device's own.
func identities(t Target, out io.Writer, ask func(text, prompt string) (string, error)) ([]ssh.Signer, error) {
	var signers []ssh.Signer
	for i := 0; i+1 < len(t.Opts); i++ {
		if t.Opts[i] != "-i" {
			continue
		}
		path := t.Opts[i+1]
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(out, "no such identity: %s: %v\n", path, err)
			continue
		}
		s, err := ssh.ParsePrivateKey(data)
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			pass, aerr := ask("Enter passphrase for key '"+path+"': ", "")
			if aerr != nil {
				return nil, aerr
			}
			s, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(pass))
		}
		if err != nil {
			fmt.Fprintf(out, "Load key %q: %v\n", path, err)
			continue
		}
		signers = append(signers, s)
	}
	// The device's key is told only when logging in fails (dial): a
	// plain host's terminal shows what this says.
	s, _, err := DeviceKey()
	if err != nil {
		fmt.Fprintf(out, "the device's key: %v\n", err)
	} else {
		signers = append(signers, s)
	}
	return signers, nil
}

// sshProc is a script running on a target over GoRex's connection to it,
// with what exec.Cmd has of a process that the connect uses.
type sshProc struct {
	Stdin  io.Reader
	Stdout io.Writer
	t      Target
	stderr *tail
	login  *askpass.Session
	script string

	sess  *ssh.Session
	inR   *io.PipeReader // StdinPipe's
	outW  *io.PipeWriter // StdoutPipe's
	ended sync.Once
}

// sshCmd makes the run of script with sh on t. What GoRex's ssh says goes
// to logf. It asks the user through login, or, with none, nothing. opts,
// ssh's options, have no use here.
func sshCmd(t Target, script string, logf func(string), login *askpass.Session, opts ...string) (*sshProc, error) {
	return &sshProc{t: t, stderr: &tail{logf: logf}, login: login, script: script}, nil
}

// StdinPipe returns the script's input, as exec.Cmd's does.
func (p *sshProc) StdinPipe() (io.WriteCloser, error) {
	pr, pw := io.Pipe()
	p.Stdin, p.inR = pr, pr
	return pw, nil
}

// StdoutPipe returns the script's output, as exec.Cmd's does.
func (p *sshProc) StdoutPipe() (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	p.Stdout, p.outW = pw, pw
	return pr, nil
}

// start connects, unless GoRex is connected to the host already, and
// starts the script.
func (p *sshProc) start() error {
	var (
		ask  asker
		done <-chan struct{}
	)
	if p.login != nil {
		id := int(askers.Add(1))
		ask = func(text, prompt string) (string, error) {
			a, ok := p.login.Ask(context.Background(), id, text, prompt)
			if !ok {
				return "", errCancelled
			}
			return a, nil
		}
		done = p.login.Done()
	}
	c, err := client(p.t, p.stderr, ask, done)
	if err != nil {
		return p.err()
	}
	s, err := c.NewSession()
	if err != nil {
		return fmt.Errorf("ssh %s: %v", p.t.Spec, err)
	}
	s.Stdin, s.Stdout, s.Stderr = p.Stdin, p.Stdout, p.stderr
	if err := s.Start("sh -c " + shQuote(p.script)); err != nil {
		s.Close()
		return fmt.Errorf("ssh %s: %v", p.t.Spec, err)
	}
	p.sess = s
	return nil
}

// Wait waits for the script to end.
func (p *sshProc) Wait() error {
	if p.sess == nil {
		return errors.New("not started")
	}
	err := p.sess.Wait()
	p.end()
	return err
}

// kill ends the script's session, and its input and output.
func (p *sshProc) kill() {
	if p.sess != nil {
		p.sess.Close()
	}
	p.end()
}

func (p *sshProc) end() {
	p.ended.Do(func() {
		if p.inR != nil {
			p.inR.CloseWithError(io.ErrClosedPipe)
		}
		if p.outW != nil {
			p.outW.Close()
		}
	})
}

// Shell is a shell, or a command, in a terminal on a host, over GoRex's
// connection to it: a session of a plain host on Android.
type Shell struct {
	sess *ssh.Session
	in   io.WriteCloser
	out  io.Reader
}

// OpenShell runs command, or the user's login shell for "", on t in a
// terminal of cols×rows. Logging in first when GoRex has no connection
// to t, it says to out what ssh would say in its terminal, and asks
// through ask; failing, it says why there too.
func OpenShell(t Target, command string, cols, rows int, out io.Writer, ask func(text, prompt string) (string, error)) (*Shell, error) {
	c, err := client(t, out, ask, nil)
	if err != nil {
		return nil, err // dial said why
	}
	sh, err := startShell(c, command, cols, rows)
	if err != nil {
		fmt.Fprintf(out, "ssh: %v\n", err)
	}
	return sh, err
}

// startShell runs command, or the login shell for "", over c in a
// terminal of cols×rows.
func startShell(c *ssh.Client, command string, cols, rows int) (*Shell, error) {
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	in, err := s.StdinPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	o, err := s.StdoutPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}
	if err := s.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		s.Close()
		return nil, err
	}
	if command == "" {
		err = s.Shell()
	} else {
		err = s.Start(command)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return &Shell{sess: s, in: in, out: o}, nil
}

func (s *Shell) Read(b []byte) (int, error)  { return s.out.Read(b) }
func (s *Shell) Write(b []byte) (int, error) { return s.in.Write(b) }
func (s *Shell) Close() error                { return s.sess.Close() }

// Resize tells the host the terminal's new size.
func (s *Shell) Resize(cols, rows int) error { return s.sess.WindowChange(rows, cols) }

// Wait waits for the shell to end and returns its exit code: 255 when the
// connection ended first, as ssh's.
func (s *Shell) Wait() int {
	err := s.sess.Wait()
	var exit *ssh.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitStatus()
	}
	return 255
}
