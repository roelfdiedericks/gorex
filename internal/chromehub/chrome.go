package chromehub

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Profile is a Chrome profile: its folder in Chrome's user data, and the
// name Chrome shows for it.
type Profile struct {
	Dir, Name string
}

// Profiles are the profiles Chrome lists in its Local State, by name.
func Profiles() ([]Profile, error) { return profilesIn(UserDataDir()) }

func profilesIn(userData string) ([]Profile, error) {
	b, err := os.ReadFile(filepath.Join(userData, "Local State"))
	if err != nil {
		return nil, err
	}
	var ls struct {
		Profile struct {
			InfoCache map[string]struct {
				Name string `json:"name"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(b, &ls); err != nil {
		return nil, err
	}
	var ps []Profile
	for dir, info := range ls.Profile.InfoCache {
		name := info.Name
		if name == "" {
			name = dir
		}
		ps = append(ps, Profile{Dir: dir, Name: name})
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Name != ps[j].Name {
			return ps[i].Name < ps[j].Name
		}
		return ps[i].Dir < ps[j].Dir
	})
	return ps, nil
}

// ErrNoProfile and ErrTwoProfiles are ProfileNamed's errors: Chrome has
// no profile of the name, or more than one, of which GoRex picks none.
var (
	ErrNoProfile   = errors.New("chromehub: no Chrome profile has the name")
	ErrTwoProfiles = errors.New("chromehub: two Chrome profiles have the name")
)

// ProfileNamed is the folder of the one profile named name.
func ProfileNamed(ps []Profile, name string) (string, error) {
	dir, n := "", 0
	for _, p := range ps {
		if p.Name == name {
			dir, n = p.Dir, n+1
		}
	}
	switch n {
	case 0:
		return "", ErrNoProfile
	case 1:
		return dir, nil
	}
	return "", ErrTwoProfiles
}

// Loaded tells whether the profile in folder profile has GoRex's
// extension loaded unpacked, from which folder, and whether it is on, by
// the profile's Preferences, which Chrome rewrites a few seconds after a
// change.
func Loaded(profile string) (loaded, enabled bool, folder string) {
	return loadedIn(filepath.Join(UserDataDir(), profile))
}

func loadedIn(dir string) (loaded, enabled bool, folder string) {
	for _, name := range []string{"Secure Preferences", "Preferences"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var prefs struct {
			Extensions struct {
				Settings map[string]struct {
					Location       int             `json:"location"`
					Path           string          `json:"path"`
					State          *int            `json:"state"`
					DisableReasons json.RawMessage `json:"disable_reasons"`
				} `json:"settings"`
			} `json:"extensions"`
		}
		if json.Unmarshal(b, &prefs) != nil {
			continue
		}
		s, ok := prefs.Extensions.Settings[ExtensionID]
		if !ok {
			continue
		}
		// Chrome's ManifestLocation::kUnpacked, what Load unpacked records.
		if s.Location != 4 {
			return false, false, ""
		}
		reasons := strings.TrimSpace(string(s.DisableReasons))
		off := s.State != nil && *s.State == 0 || reasons != "" && reasons != "[]" && reasons != "0"
		return true, !off, s.Path
	}
	return false, false, ""
}

// SameFolder tells whether two paths name the same folder, as Chrome
// records them: on Windows without regard to case.
func SameFolder(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// ProfileExists tells whether Chrome's user data has the folder dir.
func ProfileExists(dir string) bool {
	_, err := os.Stat(filepath.Join(UserDataDir(), dir))
	return err == nil
}

// Launch starts Chrome with the profile in folder profile, which Chrome
// creates if it has no such profile yet. A Chrome that runs opens a
// window of the profile.
func Launch(profile string) error {
	exe := chromeExe()
	if exe == "" {
		return errors.New("GoRex can't find Chrome on this PC")
	}
	cmd := exec.Command(exe, "--profile-directory="+profile)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// Register makes the GoRex at exe the native messaging host Chrome
// starts for the extension, in every profile.
func Register(exe string) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	return register(exe)
}
