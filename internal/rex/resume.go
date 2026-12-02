package rex

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Program resume: a program tells the terminal how to start it again
// after the terminal restarts, by the Program Resume Protocol (OSC 7577,
// https://www.superlogical.com/rex/docs/build/program-resume). The
// server gives each session's first process a token, accepts the reports
// made with it from processes under that process, keeps one record per
// process and saves them; after a restart the app takes the records of
// the sessions its layout had and, when the user agrees, starts each
// session anew with its program (CreateOptions.Resume).

const (
	resumeTokenEnv = "OSC7577_TOKEN"
	// resumeWindow is how far a report's time may be from the server's
	// clock, in seconds.
	resumeWindow = 60
	// resumeGrace is how long a record's process, or its session, is gone
	// while the server runs before the record goes: at logout or shutdown
	// a program may end a moment before the server does.
	resumeGrace = 2 * time.Second
	// maxResumeArgs is the most elements a command has.
	maxResumeArgs = 64
	// maxResumeDepth is the most processes between a session's first one
	// and a report's owner.
	maxResumeDepth = 64
)

// ResumeCommand is a program's resume command: Argv, started in Dir.
type ResumeCommand struct {
	Argv []string `json:"argv"`
	Dir  string   `json:"dir,omitempty"`
}

// resumeRecord is an accepted report: the command, and the process it
// brings back.
type resumeRecord struct {
	ResumeCommand
	// DirSaid tells that Dir came from the report: a program that said
	// it is not resumed when the folder is gone.
	DirSaid bool `json:"dirSaid,omitempty"`
	PID     int  `json:"pid"`
	// Start is when the process started, by procIdentity's clock: a
	// process with its id and another start is another.
	Start int64 `json:"start"`
	Time  int64 `json:"time"`
	// Depth is how many processes are between the session's first one
	// and this one: of a session's records, the shallowest is resumed.
	Depth int    `json:"depth"`
	User  string `json:"user"`
	// gone is when the process, or its session, was first seen gone.
	gone time.Time
}

// newResumeToken returns a session's token: 32 characters of
// [A-Za-z0-9_-], 192 random bits.
func newResumeToken() string {
	var b [24]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// resumeReport is a report read: of its owner pid, at time, Argv and Cwd,
// or Clear.
type resumeReport struct {
	pid   int
	time  int64
	argv  []string
	cwd   string
	clear bool
}

// resumeKeys are the keys the server implements, which need may name.
var resumeKeys = map[string]bool{"pid": true, "time": true, "argv": true, "cwd": true, "clear": true, "need": true}

// parseResume reads a report's body (after "7577;"), made with token, at
// the server's time now. ignore tells that it has no effect at all: its
// mac or time fails, or there is no token. err tells that it is rejected,
// which removes the records of its pid when it has one (r.pid).
func parseResume(body, token string, now int64) (r resumeReport, ignore bool, err error) {
	if token == "" {
		return r, true, nil
	}
	i := strings.LastIndex(body, ":mac=")
	if i < 0 || !isMAC(body[i+len(":mac="):]) {
		return r, true, nil
	}
	sum := sha256.Sum256([]byte(body[:i] + ":" + token))
	want := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(want), []byte(body[i+len(":mac="):])) != 1 {
		return r, true, nil
	}
	type pair struct{ k, v string }
	var pairs []pair
	for p := range strings.SplitSeq(body[:i], ":") {
		k, v, _ := strings.Cut(p, "=")
		pairs = append(pairs, pair{k, v})
	}
	// The time first: a report out of the window is ignored whole.
	var timeOK bool
	for _, p := range pairs {
		if p.k == "time" {
			r.time, timeOK = positive(p.v)
			break
		}
	}
	if !timeOK || r.time < now-resumeWindow || r.time > now+resumeWindow {
		return r, true, nil
	}
	kv := map[string]string{}
	for _, p := range pairs {
		if p.k == "pid" {
			if pid, ok := positive(p.v); ok && pid <= 1<<31-1 {
				r.pid = int(pid)
			}
			break
		}
	}
	for _, p := range pairs {
		if !isResumeKey(p.k) || !isResumeValue(p.v) {
			return r, false, fmt.Errorf("malformed pair %q", p.k+"="+p.v)
		}
		if _, dup := kv[p.k]; dup {
			return r, false, fmt.Errorf("key %s repeats", p.k)
		}
		kv[p.k] = p.v
	}
	if r.pid == 0 {
		return r, false, errors.New("no pid")
	}
	if need, ok := kv["need"]; ok {
		for k := range strings.SplitSeq(need, ",") {
			if !resumeKeys[k] {
				return r, false, fmt.Errorf("needs %q", k)
			}
		}
	}
	argv, hasArgv := kv["argv"]
	clearV, hasClear := kv["clear"]
	switch {
	case hasArgv == hasClear:
		return r, false, errors.New("not one of argv and clear")
	case hasClear:
		if clearV != "1" {
			return r, false, errors.New("clear is not 1")
		}
		r.clear = true
		return r, false, nil
	}
	elems := strings.Split(argv, ",")
	if len(elems) > maxResumeArgs {
		return r, false, errors.New("too many arguments")
	}
	for i, e := range elems {
		s, err := resumeText(e)
		if err != nil {
			return r, false, err
		}
		if i == 0 && !resumeProgram(s) {
			return r, false, fmt.Errorf("program %q is neither a bare name nor an absolute path", s)
		}
		r.argv = append(r.argv, s)
	}
	if cwd, ok := kv["cwd"]; ok {
		s, err := resumeText(cwd)
		if err != nil {
			return r, false, err
		}
		if !filepath.IsAbs(s) {
			return r, false, fmt.Errorf("cwd %q is not absolute", s)
		}
		r.cwd = s
	}
	return r, false, nil
}

// positive parses [1-9][0-9]*.
func positive(v string) (int64, bool) {
	if v == "" || v[0] < '1' || v[0] > '9' {
		return 0, false
	}
	for i := 1; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

func isMAC(v string) bool {
	if len(v) != 64 {
		return false
	}
	for i := range len(v) {
		if c := v[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isResumeKey(k string) bool {
	if k == "" {
		return false
	}
	for i := range len(k) {
		if k[i] < 'a' || k[i] > 'z' {
			return false
		}
	}
	return true
}

func isResumeValue(v string) bool {
	for i := range len(v) {
		c := v[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && !strings.ContainsRune("_.,+/=-", rune(c)) {
			return false
		}
	}
	return true
}

// resumeText decodes one base64 element: padded correctly or not at
// all, UTF-8 without control characters.
func resumeText(e string) (string, error) {
	enc := base64.RawStdEncoding
	if strings.HasSuffix(e, "=") {
		enc = base64.StdEncoding
	}
	b, err := enc.Strict().DecodeString(e)
	if err != nil {
		return "", fmt.Errorf("bad base64 %q", e)
	}
	s := string(b)
	if !utf8.ValidString(s) {
		return "", errors.New("not UTF-8")
	}
	for _, r := range s {
		if r < 0x20 || r >= 0x7f && r <= 0x9f {
			return "", errors.New("a control character")
		}
	}
	return s, nil
}

// resumeProgram tells that a command's first element is an absolute path
// or a bare name looked up on PATH.
func resumeProgram(s string) bool {
	if filepath.IsAbs(s) {
		return true
	}
	seps := "/"
	if runtime.GOOS == "windows" {
		seps = `/\:`
	}
	return s != "" && s != "." && s != ".." && !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, seps)
}

// resumeStore keeps the server's records, by session, in Dir's
// resume.json, which only the user can read: those of the sessions
// running, and those the server before this one left.
type resumeStore struct {
	mu      sync.Mutex
	path    string
	records map[string][]*resumeRecord
	// last is the time of the last report accepted of each session's
	// process, by "sid/pid": an earlier one is ignored.
	last map[string]int64
	// self is the user the server runs as.
	self string
}

func newResumeStore(dir string) *resumeStore {
	rs := &resumeStore{path: filepath.Join(dir, "resume.json"), records: map[string][]*resumeRecord{}, last: map[string]int64{}}
	_, _, rs.self, _ = procIdentity(os.Getpid())
	if b, err := os.ReadFile(rs.path); err == nil {
		json.Unmarshal(b, &rs.records)
	}
	return rs
}

// saveLocked writes the records, whole or not at all.
func (rs *resumeStore) saveLocked() {
	b, err := json.Marshal(rs.records)
	if err != nil {
		return
	}
	tmp := rs.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("rex: saving resume records: %v", err)
		return
	}
	if err := os.Rename(tmp, rs.path); err != nil {
		log.Printf("rex: saving resume records: %v", err)
	}
}

// accept takes a report of session sid's program, whose first process is
// root: r may be ignored, rejected or kept, by the protocol.
func (rs *resumeStore) accept(sid string, root int, r resumeReport, rejected error) {
	key := sid + "/" + strconv.Itoa(r.pid)
	rs.mu.Lock()
	last := rs.last[key]
	rs.mu.Unlock()
	if r.time < last {
		return
	}
	if rejected != nil {
		log.Printf("rex: session %s: rejected a resume report of pid %d: %v", sid, r.pid, rejected)
		rs.drop(sid, r.pid)
		return
	}
	depth, start, ok := rs.owner(r.pid, root)
	if !ok {
		log.Printf("rex: session %s: rejected a resume report of pid %d, not a process of the session's", sid, r.pid)
		rs.drop(sid, r.pid)
		return
	}
	rs.mu.Lock()
	rs.last[key] = r.time
	rs.mu.Unlock()
	if r.clear {
		rs.drop(sid, r.pid)
		return
	}
	rec := &resumeRecord{ResumeCommand: ResumeCommand{Argv: r.argv, Dir: r.cwd}, DirSaid: r.cwd != "", PID: r.pid, Start: start, Time: r.time, Depth: depth, User: rs.self}
	if rec.Dir == "" {
		rec.Dir = inspect(r.pid).dir
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	list := rs.records[sid]
	for i, old := range list {
		if old.PID == r.pid {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	rs.records[sid] = append(list, rec)
	rs.saveLocked()
}

// owner tells whether pid is a running process of the server's user that
// is root or under it, how deep, and when it started.
func (rs *resumeStore) owner(pid, root int) (depth int, start int64, ok bool) {
	ppid, start, user, ok := procIdentity(pid)
	if !ok || user != rs.self || root <= 0 {
		return 0, 0, false
	}
	p, born := pid, start
	for depth = 0; depth < maxResumeDepth; depth++ {
		if p == root {
			return depth, start, true
		}
		pp, pstart, _, alive := procIdentity(ppid)
		// A parent that started after its child is another process
		// with the id the parent had.
		if !alive || ppid <= 1 || ppid == p || pstart > born {
			return 0, 0, false
		}
		p, born, ppid = ppid, pstart, pp
	}
	return 0, 0, false
}

// drop removes the records of session sid's process pid.
func (rs *resumeStore) drop(sid string, pid int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	list := rs.records[sid]
	n := len(list)
	for i := 0; i < len(list); i++ {
		if list[i].PID == pid {
			list = append(list[:i:i], list[i+1:]...)
			i--
		}
	}
	if len(list) == n {
		return
	}
	if len(list) == 0 {
		delete(rs.records, sid)
	} else {
		rs.records[sid] = list
	}
	rs.saveLocked()
}

// dropSession removes the records of a session the user closed.
func (rs *resumeStore) dropSession(sid string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if _, ok := rs.records[sid]; ok {
		delete(rs.records, sid)
		rs.saveLocked()
	}
}

// sweep removes the records whose process, or session, has been gone for
// resumeGrace. session tells whether a session is this server's, and
// whether it runs.
func (rs *resumeStore) sweep(session func(sid string) (ours, running bool)) {
	rs.mu.Lock()
	type check struct {
		sid string
		rec *resumeRecord
	}
	var checks []check
	for sid, list := range rs.records {
		for _, rec := range list {
			checks = append(checks, check{sid, rec})
		}
	}
	rs.mu.Unlock()
	now := time.Now()
	changed := false
	for _, ch := range checks {
		ours, running := session(ch.sid)
		if !ours {
			// The sessions of the server before this one: theirs wait
			// for the app to take them.
			continue
		}
		alive := false
		if running {
			_, start, _, ok := procIdentity(ch.rec.PID)
			alive = ok && start == ch.rec.Start
		}
		rs.mu.Lock()
		switch {
		case alive:
			ch.rec.gone = time.Time{}
		case ch.rec.gone.IsZero():
			ch.rec.gone = now
		case now.Sub(ch.rec.gone) >= resumeGrace:
			list := rs.records[ch.sid]
			for i, r := range list {
				if r == ch.rec {
					list = append(list[:i:i], list[i+1:]...)
					changed = true
					break
				}
			}
			if len(list) == 0 {
				delete(rs.records, ch.sid)
			} else {
				rs.records[ch.sid] = list
			}
		}
		rs.mu.Unlock()
	}
	if changed {
		rs.mu.Lock()
		rs.saveLocked()
		rs.mu.Unlock()
	}
}

// take returns the command to resume of each of sids that has one, and
// forgets them: a resume is tried once. It forgets too the records of the
// server before this one's other sessions, which nothing will resume.
func (rs *resumeStore) take(sids []string, session func(sid string) (ours, running bool)) map[string]ResumeCommand {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := map[string]ResumeCommand{}
	for _, sid := range sids {
		if ours, _ := session(sid); ours {
			continue
		}
		var best *resumeRecord
		for _, rec := range rs.records[sid] {
			if rec.User != rs.self || len(rec.Argv) == 0 {
				continue
			}
			if best == nil || rec.Depth < best.Depth || rec.Depth == best.Depth && rec.Time > best.Time {
				best = rec
			}
		}
		if best == nil {
			continue
		}
		if st, err := os.Stat(best.Dir); err != nil || !st.IsDir() {
			if best.DirSaid {
				continue
			}
			best.Dir = ""
		}
		out[sid] = best.ResumeCommand
	}
	changed := false
	for sid := range rs.records {
		if ours, _ := session(sid); !ours {
			delete(rs.records, sid)
			changed = true
		}
	}
	if changed {
		rs.saveLocked()
	}
	return out
}

// resumeStart returns how a session starts that resumes cmd in the shell
// path (argv, env): inside the user's shell, after its startup files,
// for PowerShell, zsh and bash, which read the command from a file
// (resumeArgs) and run it at the first prompt without parsing it; as the
// session's first process for the others.
func resumeStart(path string, argv, env []string, cmd ResumeCommand) (string, []string, []string, error) {
	if len(cmd.Argv) == 0 {
		return "", nil, nil, errors.New("rex: no command to resume")
	}
	name := strings.ToLower(filepath.Base(path))
	name = strings.TrimSuffix(name, ".exe")
	dir := filepath.Join(Dir(), "shell")
	switch name {
	case "pwsh", "powershell", "zsh", "bash":
	default:
		exe := cmd.Argv[0]
		if !filepath.IsAbs(exe) {
			var err error
			if exe, err = exec.LookPath(exe); err != nil {
				return "", nil, nil, err
			}
		}
		return exe, cmd.Argv, env, nil
	}
	file, err := resumeArgs(cmd)
	if err != nil {
		return "", nil, nil, err
	}
	env = append(env, "GOREX_RESUME_FILE="+shellPath(file))
	switch name {
	case "zsh":
		zdot := filepath.Join(dir, "zsh")
		if err := writeShellFiles(zdot, zshFiles); err != nil {
			return "", nil, nil, err
		}
		if v, ok := envValue(env, "ZDOTDIR"); ok {
			env = append(env, "GOREX_ZDOTDIR="+v)
		}
		return path, argv, append(env, "ZDOTDIR="+shellPath(zdot)), nil
	case "bash":
		bdir := filepath.Join(dir, "bash")
		if err := writeShellFiles(bdir, bashFiles); err != nil {
			return "", nil, nil, err
		}
		if strings.HasPrefix(argv[0], "-") || len(argv) > 1 && (argv[1] == "-l" || argv[1] == "--login") {
			env = append(env, "GOREX_BASH_LOGIN=1")
		}
		// An interactive bash of any version reads --rcfile, which runs
		// the user's startup files as a login shell's (or an interactive
		// one's) would; macOS's bash 3.2 reads no ENV in POSIX mode.
		return path, []string{"bash", "--rcfile", shellPath(filepath.Join(bdir, "resume.bash"))}, env, nil
	}
	script := powershellResume
	if powershellPrompt != "" {
		script = powershellPrompt + "\n" + script
	}
	return path, []string{argv[0], "-NoExit", "-Command", script}, env, nil
}

// envValue returns the value of key in env, the last that sets it.
func envValue(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, _ := strings.Cut(env[i], "="); k == key {
			return v, true
		}
	}
	return "", false
}

// shellPath is a path as a POSIX shell on Windows (MSYS's bash, Cygwin's
// zsh) reads it.
func shellPath(p string) string {
	if runtime.GOOS == "windows" {
		return filepath.ToSlash(p)
	}
	return p
}

// resumeArgs writes a command to a file of Dir's that the shell reads
// once and removes: the directory, then each element, each ended by a
// NUL. Files a shell never read are removed after a day.
func resumeArgs(cmd ResumeCommand) (string, error) {
	dir := filepath.Join(Dir(), "resume")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if des, err := os.ReadDir(dir); err == nil {
		for _, de := range des {
			if fi, err := de.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
				os.Remove(filepath.Join(dir, de.Name()))
			}
		}
	}
	var b strings.Builder
	for _, s := range append([]string{cmd.Dir}, cmd.Argv...) {
		b.WriteString(s)
		b.WriteByte(0)
	}
	var name [8]byte
	rand.Read(name[:])
	path := filepath.Join(dir, hex.EncodeToString(name[:])+".args")
	return path, os.WriteFile(path, []byte(b.String()), 0o600)
}

// writeShellFiles writes the startup files of a shell into dir.
func writeShellFiles(dir string, files map[string]string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && string(old) == text {
			continue
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// powershellResume runs, after the profile, the command GOREX_RESUME_FILE
// names: the program found by name among applications (not a function or
// an alias), with each argument as it is.
const powershellResume = `$__gorexFile = $env:GOREX_RESUME_FILE
Remove-Item Env:GOREX_RESUME_FILE -ErrorAction Ignore
if ($__gorexFile -and [IO.File]::Exists($__gorexFile)) {
  $__gorexArgs = [IO.File]::ReadAllText($__gorexFile, [Text.UTF8Encoding]::new($false)).Split([char]0)
  Remove-Item -LiteralPath $__gorexFile -ErrorAction Ignore
  if ($__gorexArgs.Length -ge 3) {
    Set-Location -LiteralPath $__gorexArgs[0]
    [Environment]::CurrentDirectory = $__gorexArgs[0]
    $__gorexExe = $__gorexArgs[1]
    if (-not [IO.Path]::IsPathRooted($__gorexExe)) {
      $__gorexExe = (Get-Command -Name ([Management.Automation.WildcardPattern]::Escape($__gorexExe)) -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    }
    $__gorexRest = @(if ($__gorexArgs.Length -gt 3) { $__gorexArgs[2..($__gorexArgs.Length - 2)] })
    & $__gorexExe @__gorexRest
  }
  Remove-Variable __gorexArgs, __gorexExe, __gorexRest -ErrorAction Ignore
}
Remove-Variable __gorexFile -ErrorAction Ignore`

// zshFiles are zsh's startup files in the ZDOTDIR GoRex starts it with:
// each reads the user's own, as zsh would have, and the last one zsh
// reads hands ZDOTDIR back and runs the command at the first prompt.
var zshFiles = map[string]string{
	".zshenv": `# GoRex starts zsh with ZDOTDIR here to bring back a program after its
# session server restarted (OSC 7577). Each of these files reads the
# user's own, as zsh would have, and the last one zsh reads hands ZDOTDIR
# back and runs the program at the first prompt.
typeset -g __gorex_zdot=$ZDOTDIR __gorex_user=${GOREX_ZDOTDIR-} __gorex_had=${GOREX_ZDOTDIR+1}
typeset -g __gorex_resume=${GOREX_RESUME_FILE-}
unset GOREX_ZDOTDIR GOREX_RESUME_FILE
__gorex_user_dir() {
  if [[ -n $__gorex_had ]]; then export ZDOTDIR=$__gorex_user; else unset ZDOTDIR; fi
}
__gorex_load() {
  __gorex_user_dir
  [[ -r ${ZDOTDIR:-$HOME}/$1 ]] && builtin source ${ZDOTDIR:-$HOME}/$1
  # A user's file may move ZDOTDIR: zsh reads the next ones from there.
  __gorex_had=${ZDOTDIR+1} __gorex_user=${ZDOTDIR-}
  export ZDOTDIR=$__gorex_zdot
}
__gorex_done() {
  __gorex_user_dir
  unset __gorex_zdot __gorex_user __gorex_had
  unfunction __gorex_user_dir __gorex_load __gorex_done
  [[ -n $__gorex_resume ]] && precmd_functions+=(__gorex_run)
}
__gorex_run() {
  emulate -L zsh
  precmd_functions=(${precmd_functions:#__gorex_run})
  unfunction __gorex_run
  local f=$__gorex_resume
  unset __gorex_resume
  [[ -r $f ]] || return
  local -a a
  a=("${(@0)"$(<$f)"}")
  command rm -f -- $f
  (( $#a >= 3 )) || return
  builtin cd -q $a[1] || return
  command "${(@)a[2,-2]}"
}
__gorex_load .zshenv
[[ -o login || -o interactive ]] || __gorex_done
`,
	".zprofile": "__gorex_load .zprofile\n",
	".zshrc":    "__gorex_load .zshrc\n[[ -o login ]] || __gorex_done\n",
	".zlogin":   "__gorex_load .zlogin\n__gorex_done\n",
}

// bashFiles is the file bash reads by --rcfile: it reads the user's
// startup files as bash does for a login shell (or an interactive one),
// and runs the command at the first prompt, the program found on PATH
// (not a function or a builtin).
var bashFiles = map[string]string{
	"resume.bash": `# GoRex starts bash with --rcfile naming this file to bring back a
# program after its session server restarted (OSC 7577).
__gorex_resume=${GOREX_RESUME_FILE-}
__gorex_login=${GOREX_BASH_LOGIN-}
builtin unset GOREX_RESUME_FILE GOREX_BASH_LOGIN
if [ -n "$__gorex_login" ]; then
  [ -r /etc/profile ] && builtin source /etc/profile
  for __gorex_f in ~/.bash_profile ~/.bash_login ~/.profile; do
    if [ -r "$__gorex_f" ]; then builtin source "$__gorex_f"; break; fi
  done
  builtin unset __gorex_f
else
  [ -r ~/.bashrc ] && builtin source ~/.bashrc
fi
builtin unset __gorex_login
__gorex_run() {
  PROMPT_COMMAND=${PROMPT_COMMAND#__gorex_run;}
  PROMPT_COMMAND=${PROMPT_COMMAND#__gorex_run}
  builtin unset -f __gorex_run
  local f=$__gorex_resume x exe
  builtin unset __gorex_resume
  [ -r "$f" ] || return
  local -a a
  a=()
  while IFS= builtin read -r -d '' x; do a+=("$x"); done < "$f"
  command rm -f -- "$f"
  (( ${#a[@]} >= 2 )) || return
  builtin cd -- "${a[0]}" || return
  case ${a[1]} in
  /*) exe=${a[1]} ;;
  *) exe=$(builtin type -P -- "${a[1]}") || return ;;
  esac
  (builtin exec -a "${a[1]}" "$exe" "${a[@]:2}")
}
if [ -n "$__gorex_resume" ]; then PROMPT_COMMAND="__gorex_run${PROMPT_COMMAND:+;$PROMPT_COMMAND}"; fi
`,
}
