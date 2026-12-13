//go:build !windows

package chromehub

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// UserDataDir is Chrome's user data folder.
func UserDataDir() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	}
	return filepath.Join(home, ".config", "google-chrome")
}

// chromeExe is Chrome's program.
func chromeExe() string {
	if runtime.GOOS == "darwin" {
		p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return ""
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// manifestFile is where Chrome finds the native host's manifest.
func manifestFile() string {
	return filepath.Join(UserDataDir(), "NativeMessagingHosts", HostName+".json")
}

// register writes the native host's manifest where Chrome finds it.
func register(exe string) error {
	file := manifestFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, manifest(exe), 0o644)
}

// Registered is the GoRex Chrome starts as the extension's native host,
// "" for none.
func Registered() string { return registeredExe(manifestFile()) }
