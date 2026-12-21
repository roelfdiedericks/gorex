package rex

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The browser pipe lets this user in, and no one else: its access list
// has the user's account alone, not Windows' default one, which lets
// everyone and anonymous logons read.
func TestBrowserPipeUserOnly(t *testing.T) {
	ln, path, err := listenBrowser(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Close()
		}
		accepted <- err
	}()
	var f *os.File
	for range 100 {
		if f, err = os.OpenFile(path, os.O_RDWR, 0); err == nil {
			break
		}
		windows.SleepEx(10, false)
	}
	if err != nil {
		t.Fatalf("this user cannot open the pipe: %v", err)
	}
	defer f.Close()
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := sd.String()
	if !strings.HasPrefix(sddl, "D:P") || strings.Count(sddl, "(") != 1 || !strings.Contains(sddl, u.User.Sid.String()) {
		t.Fatalf("the pipe's access list is %s, want the user's account alone", sddl)
	}
}
