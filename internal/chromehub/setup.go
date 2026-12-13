package chromehub

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The states of Check, in the order it finds them.
const (
	StateUnset     = "unset"      // no profile is chosen
	StateMissing   = "missing"    // Chrome has no profile of the name
	StateTwo       = "two"        // Chrome has two profiles of the name
	StateNotSetUp  = "notSetUp"   // no extension copy, or no native host
	StateOther     = "otherGoRex" // Chrome starts another GoRex as the hub
	StateNotLoaded = "notLoaded"  // the profile has not loaded the copy
	StateOff       = "off"        // the extension is loaded but switched off
	StateNotOpen   = "notOpen"    // no hub runs: the profile isn't open
	StateReady     = "ready"
)

// Setup is how far GoRex is set up in the Chrome profile named Name.
type Setup struct {
	State string
	Name  string
	// Dir is the profile's folder, Folder that of its extension copy,
	// and Registered the GoRex Chrome starts as the hub.
	Dir, Folder, Registered string
}

// Check tells how far GoRex, the program at exe, is set up in the Chrome
// profile named name.
func Check(name, exe string) Setup {
	s := Setup{Name: name}
	if name == "" {
		s.State = StateUnset
		return s
	}
	ps, _ := Profiles()
	dir, err := ProfileNamed(ps, name)
	switch {
	case errors.Is(err, ErrTwoProfiles):
		s.State = StateTwo
		return s
	case err != nil:
		s.State = StateMissing
		return s
	}
	s.Dir, s.Folder, s.Registered = dir, ExtensionDir(dir), Registered()
	if _, err := os.Stat(filepath.Join(s.Folder, "gorex.json")); err != nil || s.Registered == "" {
		s.State = StateNotSetUp
		return s
	}
	if !SameFolder(s.Registered, exe) {
		s.State = StateOther
		return s
	}
	loaded, enabled, folder := Loaded(dir)
	switch {
	case !loaded || !SameFolder(folder, s.Folder):
		s.State = StateNotLoaded
		return s
	case !enabled:
		s.State = StateOff
		return s
	}
	c, err := net.DialTimeout("unix", SocketPath(dir), 500*time.Millisecond)
	if err != nil {
		s.State = StateNotOpen
		return s
	}
	c.Close()
	s.State = StateReady
	return s
}

// SetUp writes the extension's copy for the profile in folder dir, and
// makes the GoRex at exe the native host Chrome starts for it.
func SetUp(dir, exe string) error {
	if _, err := WriteExtension(dir); err != nil {
		return err
	}
	return Register(exe)
}
