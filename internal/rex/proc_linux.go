package rex

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// inspect returns the name, arguments and working directory of a process.
func inspect(pid int) (p procInfo) {
	if pid <= 0 {
		return
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
		p.name = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
		p.args = strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	}
	p.dir, _ = os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	return p
}

// procIdentity returns a running process's parent, when it started (in
// clock ticks since boot) and the user it runs as; ok is false when it
// is gone or a zombie.
func procIdentity(pid int) (ppid int, start int64, user string, ok bool) {
	if pid <= 0 {
		return
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return
	}
	// The name may hold spaces and parentheses: the fields after it
	// follow the last ')', from the state on.
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 || f[0] == "Z" || f[0] == "X" {
		return
	}
	ppid, _ = strconv.Atoi(f[1])
	start, _ = strconv.ParseInt(f[19], 10, 64)
	fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	if err != nil {
		return
	}
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return
	}
	return ppid, start, strconv.FormatUint(uint64(st.Uid), 10), true
}

func sysctlString(string) string { return "" }

func sysctlUint64(string) uint64 { return 0 }
