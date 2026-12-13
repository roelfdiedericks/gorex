package chromehub

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// hostKey is the registry key Chrome finds the native host's manifest
// by, for the user.
const hostKey = `Software\Google\Chrome\NativeMessagingHosts\` + HostName

// UserDataDir is Chrome's user data folder.
func UserDataDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Google", "Chrome", "User Data")
}

// chromeExe is Chrome's program, as Windows' App Paths name it.
func chromeExe() string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\App Paths\chrome.exe`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		p, _, err := k.GetStringValue("")
		k.Close()
		if err == nil && p != "" {
			return p
		}
	}
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
		p := filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// register writes the native host's manifest into Dir and points
// Chrome's registry key at it.
func register(exe string) error {
	file := filepath.Join(Dir(), HostName+".json")
	if err := os.WriteFile(file, manifest(exe), 0o644); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, hostKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("", file)
}

// Registered is the GoRex Chrome starts as the extension's native host,
// "" for none.
func Registered() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, hostKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	file, _, err := k.GetStringValue("")
	if err != nil {
		return ""
	}
	return registeredExe(file)
}
