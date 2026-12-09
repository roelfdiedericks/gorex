//go:build !android

package remote

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"unicode"

	"gorex/internal/askpass"
	"gorex/internal/openssh"
)

// Resolve asks ssh what spec, a destination as ssh takes it, stands for,
// with the more options opts.
func Resolve(spec string, opts []string) (Target, error) {
	if spec == "" || strings.HasPrefix(spec, "-") || strings.ContainsFunc(spec, unicode.IsSpace) {
		return Target{}, fmt.Errorf("not an ssh destination: %q", spec)
	}
	ssh, err := openssh.Path()
	if err != nil {
		return Target{}, err
	}
	cmd := exec.Command(ssh, slices.Concat([]string{"-G"}, opts, []string{"--", spec})...)
	openssh.Detach(cmd)
	out, err := cmd.CombinedOutput()
	t := Target{Spec: spec, Opts: opts}
	for l := range strings.SplitSeq(string(out), "\n") {
		l = strings.TrimRight(l, "\r")
		if v, ok := strings.CutPrefix(l, "user "); ok {
			t.User = v
		} else if v, ok := strings.CutPrefix(l, "hostname "); ok {
			t.Host = v
		} else if v, ok := strings.CutPrefix(l, "port "); ok {
			t.Port = v
		}
	}
	if t.User == "" || t.Host == "" || t.Port == "" {
		msg := strings.TrimSpace(string(out))
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return Target{}, fmt.Errorf("ssh -G %s: %s", spec, msg)
	}
	return t, nil
}

// sshProc is an ssh running a script on a target, whose error output it
// keeps the end of.
type sshProc struct {
	*exec.Cmd
	t      Target
	stderr *tail
	login  *askpass.Session
}

// sshCmd makes an ssh that runs script with sh on t, with openssh.Options,
// t's options and opts, and the agent GoRex's ssh uses (openssh.Env).
// Each line ssh prints goes to logf. It asks the user through login, or,
// with none, nothing.
func sshCmd(t Target, script string, logf func(string), login *askpass.Session, opts ...string) (*sshProc, error) {
	ssh, err := openssh.Path()
	if err != nil {
		return nil, err
	}
	args := slices.Concat(openssh.Options, t.Opts, opts)
	env := openssh.Env()
	if login == nil {
		args = append(args, openssh.Batch...)
	} else {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		if env == nil {
			env = os.Environ()
		}
		env = append(env, login.Env(exe)...)
	}
	cmd := exec.Command(ssh, append(args, "--", t.Spec, "sh -c "+shQuote(script))...)
	cmd.Env = env
	openssh.Detach(cmd)
	p := &sshProc{Cmd: cmd, t: t, stderr: &tail{logf: logf}, login: login}
	cmd.Stderr = p.stderr
	return p, nil
}

// start starts ssh, which stops when the user cancels a prompt of its
// login.
func (p *sshProc) start() error {
	if err := p.Start(); err != nil {
		return err
	}
	if p.login != nil {
		go func() {
			select {
			case <-p.login.Done():
				p.kill()
			case <-p.login.Ended():
			}
		}()
	}
	return nil
}

// kill stops ssh, which ends the script on the host.
func (p *sshProc) kill() { p.Process.Kill() }
