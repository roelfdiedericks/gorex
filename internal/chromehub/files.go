// Package chromehub connects GoRex windows to tabs of the user's Chrome,
// through GoRex's Chrome extension (CHROME.md). Chrome starts GoRex.exe
// as a native messaging host for the extension of each profile: that
// process is the hub (Main), which serves the windows of the user on a
// socket named after the profile. A window (Dial) asks the hub for tabs,
// sends their DevTools calls, and gets their events.
package chromehub

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// HostName is the native messaging host the extension connects to.
const HostName = "org.goclaw.gorex"

// ExtensionID is the extension's ID, fixed by the key in its manifest
// whichever folder it is loaded from.
const ExtensionID = "mbldmoceecolmhoggfhadkpdhdopinbm"

// Version is the version of the protocol between a window and the hub.
const Version = 1

//go:embed extension
var extensionFiles embed.FS

// Dir is the user's folder of GoRex's Chrome files: the hub's sockets,
// the extension's copies and the native host's manifest. It is the
// user's, not a GoRex profile's, as Chrome starts the hub without knowing
// which GoRex profile is in use.
func Dir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "GoRex", "chrome")
}

// safeName is a Chrome profile folder's name as a file name.
func safeName(profile string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == ' ', r == '-', r == '_':
			return r
		}
		return '_'
	}, profile)
}

// ExtensionDir is the folder of the extension's copy for the Chrome
// profile in folder profile, which the user loads unpacked there.
func ExtensionDir(profile string) string {
	return filepath.Join(Dir(), "extension", safeName(profile))
}

// SocketPath is the socket the hub of the Chrome profile in folder
// profile serves the windows on: in Dir, unless that is too long a path
// for a socket, then in the temporary folder.
func SocketPath(profile string) string {
	p := filepath.Join(Dir(), safeName(profile)+".sock")
	if len(p) < 100 {
		return p
	}
	sum := sha256.Sum256([]byte(p))
	return filepath.Join(os.TempDir(), "gorex-chrome-"+hex.EncodeToString(sum[:6])+".sock")
}

// Build identifies the extension's files of this GoRex: a copy of other
// files is rewritten, and the extension reloads into them.
func Build() string {
	h := sha256.New()
	fs.WalkDir(extensionFiles, "extension", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := extensionFiles.ReadFile(name)
			fmt.Fprintf(h, "%s %d\n", name, len(b))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// WriteExtension writes the extension's copy for the Chrome profile in
// folder profile into ExtensionDir, with the gorex.json naming the
// profile and the build.
func WriteExtension(profile string) (string, error) {
	dir := ExtensionDir(profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	entries, err := extensionFiles.ReadDir("extension")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		b, err := extensionFiles.ReadFile(path.Join("extension", e.Name()))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644); err != nil {
			return "", err
		}
	}
	info, _ := json.Marshal(map[string]string{"profile": profile, "build": Build()})
	return dir, os.WriteFile(filepath.Join(dir, "gorex.json"), info, 0o644)
}

// manifest is the native host's manifest for the GoRex at exe.
func manifest(exe string) []byte {
	b, _ := json.MarshalIndent(map[string]any{
		"name":            HostName,
		"description":     "GoRex: connects GoRex windows to tabs of this Chrome profile.",
		"path":            exe,
		"type":            "stdio",
		"allowed_origins": []string{"chrome-extension://" + ExtensionID + "/"},
	}, "", "  ")
	return b
}

// registeredExe is the GoRex a native host manifest starts.
func registeredExe(file string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var m struct {
		Path string `json:"path"`
	}
	json.Unmarshal(b, &m)
	return m.Path
}

// frameLimit is the largest message the hub writes to the extension:
// Chrome takes at most 1 MiB from a host.
const frameLimit = 900 << 10

// readFrame reads one native messaging message: its length, little
// endian, then its JSON.
func readFrame(r io.Reader) ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(n[:])
	if size > 64<<20 {
		return nil, errors.New("chromehub: a message from Chrome is too large")
	}
	b := make([]byte, size)
	_, err := io.ReadFull(r, b)
	return b, err
}

// writeFrames writes msg to the extension, in chunks the extension joins
// when it is larger than Chrome takes in one message.
func writeFrames(w io.Writer, msg []byte, chunk int64) error {
	if len(msg) <= frameLimit {
		return writeFrame(w, msg)
	}
	s := string(msg)
	const piece = 256 << 10
	var parts []string
	for len(s) > 0 {
		end := min(piece, len(s))
		for end < len(s) && !utf8.RuneStart(s[end]) {
			end--
		}
		parts = append(parts, s[:end])
		s = s[end:]
	}
	for i, part := range parts {
		b, _ := json.Marshal(map[string]any{"chunk": chunk, "i": i, "n": len(parts), "data": part})
		if err := writeFrame(w, b); err != nil {
			return err
		}
	}
	return nil
}

func writeFrame(w io.Writer, b []byte) error {
	buf := make([]byte, 4+len(b))
	binary.LittleEndian.PutUint32(buf, uint32(len(b)))
	copy(buf[4:], b)
	_, err := w.Write(buf)
	return err
}
