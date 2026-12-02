package rex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const testToken = "dummy-token-replace-me"

// signed ends body with the mac of token.
func signed(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return body + ":mac=" + hex.EncodeToString(sum[:])
}

// The reports of the protocol's examples, whose macs are the protocol's,
// and those the protocol ignores or rejects.
func TestParseResume(t *testing.T) {
	const now = 1795543200
	abs := "/home/user/src/project"
	if runtime.GOOS == "windows" {
		abs = `C:\Users\user\src\project`
	}
	for _, c := range []struct {
		name   string
		body   string
		ignore bool
		reject bool
		want   resumeReport
	}{
		{name: "the protocol's Neovim report",
			body: "pid=74877:time=1795543200:argv=bnZpbQ==,LVM=,L2hvbWUvdXNlci8ubG9jYWwvc3RhdGUvbnZpbS9zZXNzaW9ucy84ZjJjMWQudmlt:mac=9dbb99bfb856749a87563839d7ce9062818d78cf25909db93f309e0cd3b1909b",
			want: resumeReport{pid: 74877, time: now, argv: []string{"nvim", "-S", "/home/user/.local/state/nvim/sessions/8f2c1d.vim"}}},
		{name: "the protocol's clear",
			body: "pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93",
			want: resumeReport{pid: 74877, time: now, clear: true}},
		{name: "the protocol's wrapper",
			body: "pid=90412:time=1795543200:argv=cmVzdW1lLXdyYXA=,c3No,ZGV2Ym94:mac=e76149d0ba54a83570ffab0583867dacdfa23928ba9d18604f0badea88b62b65",
			want: resumeReport{pid: 90412, time: now, argv: []string{"resume-wrap", "ssh", "devbox"}}},
		{name: "a cwd, an empty argument and no padding",
			body: signed("pid=7:time=1795543200:argv=b21w,,LS1yZXN1bWU:cwd="+b64(abs), testToken),
			want: resumeReport{pid: 7, time: now, argv: []string{"omp", "", "--resume"}, cwd: abs}},
		{name: "a known key needed", body: signed("pid=7:time=1795543200:argv=b21w:need=cwd,argv", testToken),
			want: resumeReport{pid: 7, time: now, argv: []string{"omp"}}},
		{name: "an unknown key", body: signed("pid=7:time=1795543200:argv=b21w:later=x", testToken),
			want: resumeReport{pid: 7, time: now, argv: []string{"omp"}}},

		{name: "a wrong mac", body: "pid=74877:time=1795543200:argv=bnZpbQ==:mac=" + strings.Repeat("0", 64), ignore: true},
		{name: "no mac", body: "pid=74877:time=1795543200:argv=bnZpbQ==", ignore: true},
		{name: "the mac first", body: "mac=" + strings.Repeat("0", 64) + ":pid=74877:time=1795543200:argv=bnZpbQ==", ignore: true},
		{name: "another token", body: signed("pid=7:time=1795543200:argv=bnZpbQ==", "another-token-of-22-chars"), ignore: true},
		{name: "a time too early", body: signed("pid=7:time=1000000000:argv=bnZpbQ==", testToken), ignore: true},
		{name: "a time too late", body: signed("pid=7:time=1795543261:argv=bnZpbQ==", testToken), ignore: true},
		{name: "no time", body: signed("pid=7:argv=bnZpbQ==", testToken), ignore: true},
		{name: "a time of 0", body: signed("pid=7:time=0:argv=bnZpbQ==", testToken), ignore: true},

		{name: "a relative path", body: signed("pid=7:time=1795543200:argv=Li9ydW4uc2g=", testToken), reject: true},
		{name: "a name like an option", body: signed("pid=7:time=1795543200:argv="+b64("-rf"), testToken), reject: true},
		{name: "an empty program", body: signed("pid=7:time=1795543200:argv=", testToken), reject: true},
		{name: "argv and clear", body: signed("pid=7:time=1795543200:argv=bnZpbQ==:clear=1", testToken), reject: true},
		{name: "neither argv nor clear", body: signed("pid=7:time=1795543200", testToken), reject: true},
		{name: "a relative cwd", body: signed("pid=7:time=1795543200:argv=bnZpbQ==:cwd=cHJvamVjdA==", testToken), reject: true},
		{name: "a key it does not implement needed", body: signed("pid=7:time=1795543200:argv=bnZpbQ==:need=later", testToken), reject: true},
		{name: "a key twice", body: signed("pid=7:time=1795543200:argv=bnZpbQ==:argv=bnZpbQ==", testToken), reject: true},
		{name: "a control character", body: signed("pid=7:time=1795543200:argv=bnZpbQ==,"+b64("a\nb"), testToken), reject: true},
		{name: "bad padding", body: signed("pid=7:time=1795543200:argv=bnZpbQ=", testToken), reject: true},
		{name: "a value with a forbidden character", body: signed("pid=7:time=1795543200:argv=bnZpbQ==:x=a;b", testToken), reject: true},
		{name: "too many arguments", body: signed("pid=7:time=1795543200:argv=bnZpbQ=="+strings.Repeat(",YQ==", maxResumeArgs), testToken), reject: true},
	} {
		r, ignore, err := parseResume(c.body, testToken, now)
		switch {
		case c.ignore:
			if !ignore {
				t.Errorf("%s: not ignored (%+v, %v)", c.name, r, err)
			}
		case c.reject:
			if ignore || err == nil {
				t.Errorf("%s: not rejected (ignored %v, %+v)", c.name, ignore, r)
			}
			if r.pid != 7 {
				t.Errorf("%s: rejected without its owner, pid %d", c.name, r.pid)
			}
		default:
			if ignore || err != nil {
				t.Errorf("%s: ignored %v, error %v", c.name, ignore, err)
				continue
			}
			if r.pid != c.want.pid || r.time != c.want.time || r.clear != c.want.clear || r.cwd != c.want.cwd || !slices.Equal(r.argv, c.want.argv) {
				t.Errorf("%s: %+v, want %+v", c.name, r, c.want)
			}
		}
	}
	if _, ignore, _ := parseResume(signed("pid=7:time=1795543200:argv=bnZpbQ==", ""), "", now); !ignore {
		t.Error("a session without a token took a report")
	}
}

// A report is kept for a process of the session's, replaced by its next
// and removed by its clear; one of a process not under the session's
// first, or an earlier one, is not kept.
func TestResumeAccept(t *testing.T) {
	rs := newResumeStore(t.TempDir())
	self := os.Getpid()
	now := time.Now().Unix()
	report := func(pid int, at int64, argv ...string) resumeReport {
		return resumeReport{pid: pid, time: at, argv: argv}
	}
	rs.accept("s1", self, report(self, now, "omp", "--resume", "a"), nil)
	if got := rs.records["s1"]; len(got) != 1 || !slices.Equal(got[0].Argv, []string{"omp", "--resume", "a"}) || got[0].Depth != 0 {
		t.Fatalf("records %+v", got)
	}
	rs.accept("s1", self, report(self, now, "omp", "--resume", "b"), nil)
	rs.accept("s1", self, report(self, now-1, "omp", "--resume", "old"), nil)
	if got := rs.records["s1"]; len(got) != 1 || got[0].Argv[2] != "b" {
		t.Fatalf("after a second report and an earlier one: %+v", got)
	}
	// The test's parent is not under it.
	rs.accept("s1", self, report(os.Getppid(), now, "evil"), nil)
	if got := rs.records["s1"]; len(got) != 1 || got[0].PID != self {
		t.Fatalf("a process outside the session reported: %+v", got)
	}
	rs.accept("s1", self, resumeReport{pid: self, time: now, clear: true}, nil)
	if got := rs.records["s1"]; len(got) != 0 {
		t.Fatalf("after clear: %+v", got)
	}
	// Saved, for the server after this one.
	rs.accept("s1", self, report(self, now, "omp"), nil)
	again := newResumeStore(filepath.Dir(rs.path))
	if got := again.records["s1"]; len(got) != 1 || got[0].Argv[0] != "omp" {
		t.Fatalf("read back %+v", got)
	}
}

// take gives a session's shallowest record, the latest of equals, once;
// not one whose said folder is gone, or of another user; and forgets the
// records of the server before's other sessions.
func TestResumeTake(t *testing.T) {
	dir := t.TempDir()
	rs := newResumeStore(dir)
	rec := func(depth int, at int64, d string, said bool, user string, argv ...string) *resumeRecord {
		return &resumeRecord{ResumeCommand: ResumeCommand{Argv: argv, Dir: d}, DirSaid: said, Depth: depth, Time: at, User: user}
	}
	gone := filepath.Join(dir, "gone")
	rs.records = map[string][]*resumeRecord{
		"a":    {rec(2, 5, dir, true, rs.self, "child"), rec(1, 3, dir, true, rs.self, "parent"), rec(1, 4, dir, true, rs.self, "parent-later")},
		"b":    {rec(0, 1, gone, true, rs.self, "said")},
		"c":    {rec(0, 1, gone, false, rs.self, "unsaid")},
		"d":    {rec(0, 1, dir, true, "someone-else", "theirs")},
		"live": {rec(0, 1, dir, true, rs.self, "running")},
		"old":  {rec(0, 1, dir, true, rs.self, "unasked")},
	}
	session := func(sid string) (bool, bool) { return sid == "live", sid == "live" }
	got := rs.take([]string{"a", "b", "c", "d", "live"}, session)
	want := map[string]ResumeCommand{"a": {Argv: []string{"parent-later"}, Dir: dir}, "c": {Argv: []string{"unsaid"}}}
	if len(got) != len(want) {
		t.Fatalf("took %+v, want %+v", got, want)
	}
	for sid, w := range want {
		if g := got[sid]; !slices.Equal(g.Argv, w.Argv) || g.Dir != w.Dir {
			t.Errorf("%s: took %+v, want %+v", sid, g, w)
		}
	}
	if len(rs.records) != 1 || rs.records["live"] == nil {
		t.Errorf("kept %v, want the running session's alone", rs.records)
	}
	if again := rs.take([]string{"a"}, session); len(again) != 0 {
		t.Errorf("took a again: %+v", again)
	}
}

// The test binary as the program resumed: it writes its directory and
// arguments, after "--", to GOREX_TEST_RESUME_OUT.
func TestResumeHelperProcess(t *testing.T) {
	out := os.Getenv("GOREX_TEST_RESUME_OUT")
	if out == "" {
		t.Skip("run by TestResumeShells")
	}
	wd, _ := os.Getwd()
	i := slices.Index(os.Args, "--")
	b, _ := json.Marshal(append([]string{wd}, os.Args[i+1:]...))
	os.WriteFile(out, b, 0o600)
}

// Each shell GoRex resumes in runs the command in its directory, its
// arguments as they were: none parsed by the shell.
func TestResumeShells(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"a b", "", `"quoted"`, "$(echo hi)", "it's", "`x`", "semi;colon", "ünï"}
	if runtime.GOOS != "windows" {
		args = append(args, `back\slash\`)
	}
	for _, sh := range []struct {
		name string
		// argv adapts the session's arguments to a run that ends.
		argv func(argv []string) []string
	}{
		{"pwsh", func(argv []string) []string {
			return append([]string{argv[0], "-NoProfile", "-NonInteractive"}, argv[2:]...)
		}},
		{"bash", func(argv []string) []string { return append(argv, "-i") }},
		{"zsh", func(argv []string) []string { return append(argv, "-i") }},
	} {
		t.Run(sh.name, func(t *testing.T) {
			path, err := exec.LookPath(sh.name)
			if err != nil || runtime.GOOS == "windows" && sh.name != "pwsh" {
				// bash on Windows is often WSL's launcher.
				t.Skip(sh.name + " is not here")
			}
			tmp := t.TempDir()
			t.Setenv("GOREX_DIR", tmp)
			work := filepath.Join(tmp, "work dir")
			os.Mkdir(work, 0o700)
			out := filepath.Join(tmp, "out.json")
			var env []string
			for _, kv := range os.Environ() {
				if k, _, _ := strings.Cut(kv, "="); k != "HOME" && k != "ZDOTDIR" && k != "ENV" {
					env = append(env, kv)
				}
			}
			env = append(env, "HOME="+tmp, "GOREX_TEST_RESUME_OUT="+out)
			argv := []string{"-" + sh.name}
			if sh.name == "pwsh" {
				argv = []string{"pwsh", "-NoExit", "-Command", "x"}
			}
			cmd := ResumeCommand{Argv: append([]string{exe, "-test.run=^TestResumeHelperProcess$", "--"}, args...), Dir: work}
			p, argv, env, err := resumeStart(path, argv, env, cmd)
			if err != nil {
				t.Fatal(err)
			}
			c := exec.Command(p, sh.argv(argv)[1:]...)
			c.Env, c.Dir, c.Stdin = env, tmp, strings.NewReader("exit\n")
			done := make(chan []byte, 1)
			go func() {
				b, _ := c.CombinedOutput()
				done <- b
			}()
			select {
			case b := <-done:
				got, err := os.ReadFile(out)
				if err != nil {
					t.Fatalf("the program did not run: %v\n%s", err, b)
				}
				var gotArgs []string
				json.Unmarshal(got, &gotArgs)
				if len(gotArgs) == 0 || !sameDir(gotArgs[0], work) || !slices.Equal(gotArgs[1:], args) {
					t.Errorf("ran in %q with %q, want %q with %q\n%s", gotArgs[0], gotArgs[1:], work, args, b)
				}
			case <-time.After(30 * time.Second):
				c.Process.Kill()
				t.Fatal("the shell did not end")
			}
			if left, _ := os.ReadDir(filepath.Join(tmp, "resume")); len(left) != 0 {
				t.Errorf("the command's file was left: %v", left)
			}
		})
	}
}

func sameDir(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
