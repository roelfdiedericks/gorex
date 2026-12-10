package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"gorex/internal/rex"
)

// GoRex's own keys, which it logs in to hosts with where it is its own
// ssh client (Android): the default key, which a host uses unless its
// settings name another, and keys made by name, as for one host or a few.
// They live in the app's data, which only the app reads: the default as
// ssh/id_ed25519, the others as ssh/keys/<name>.

// DefaultKey is the name of the default key.
const DefaultKey = "default"

// Key is one of GoRex's keys: its name, and its public half as a line of
// authorized_keys.
type Key struct {
	Name, Public string
}

// keys are the keys read, or made, by name.
var keys = struct {
	sync.Mutex
	signers map[string]ssh.Signer
	pubs    map[string]string
}{signers: map[string]ssh.Signer{}, pubs: map[string]string{}}

// keysDir holds GoRex's keys and the hosts' keys it trusts.
func keysDir() string { return filepath.Join(rex.Dir(), "ssh") }

// keyFile is the file of the key name.
func keyFile(name string) string {
	if name == DefaultKey {
		return filepath.Join(keysDir(), "id_ed25519")
	}
	return filepath.Join(keysDir(), "keys", name)
}

// CheckKeyName says why name can't name a key, nil when it can: letters,
// digits, dots, dashes and underscores, not first a dot, and not the
// default's name.
func CheckKeyName(name string) error {
	switch {
	case name == "":
		return errors.New("name the key")
	case name == DefaultKey:
		return fmt.Errorf("%q is the default key's name", name)
	case len(name) > 64:
		return errors.New("the name is longer than 64 characters")
	case strings.HasPrefix(name, "."):
		return errors.New("the name can't start with a dot")
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)) {
			return errors.New("use letters, digits, dots, dashes and underscores")
		}
	}
	return nil
}

// LoginKey returns the key name, the default for "": its signer, and its
// public half. The default key is made the first time; another must
// have been made. Each is read once.
func LoginKey(name string) (ssh.Signer, string, error) {
	if name == "" {
		name = DefaultKey
	}
	keys.Lock()
	defer keys.Unlock()
	if s := keys.signers[name]; s != nil {
		return s, keys.pubs[name], nil
	}
	data, err := os.ReadFile(keyFile(name))
	switch {
	case errors.Is(err, os.ErrNotExist) && name == DefaultKey:
		return makeKey(name, true)
	case errors.Is(err, os.ErrNotExist):
		return nil, "", fmt.Errorf("there is no key named %s", name)
	case err != nil:
		return nil, "", err
	}
	return useKey(name, data)
}

// Keys lists the keys: the default first, made the first time, then the
// others by name.
func Keys() ([]Key, error) {
	_, pub, err := LoginKey(DefaultKey)
	if err != nil {
		return nil, err
	}
	list := []Key{{DefaultKey, pub}}
	des, err := os.ReadDir(filepath.Join(keysDir(), "keys"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return list, err
	}
	for _, de := range des {
		if de.IsDir() || CheckKeyName(de.Name()) != nil {
			continue
		}
		if _, pub, err := LoginKey(de.Name()); err == nil {
			list = append(list, Key{de.Name(), pub})
		}
	}
	slices.SortFunc(list[1:], func(a, b Key) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list, nil
}

// NewKey makes a key named name, which no key has.
func NewKey(name string) (Key, error) {
	if err := CheckKeyName(name); err != nil {
		return Key{}, err
	}
	keys.Lock()
	defer keys.Unlock()
	_, pub, err := makeKey(name, false)
	return Key{name, pub}, err
}

// ReplaceDefaultKey replaces the default key with a new one. Hosts that
// have only the old one in authorized_keys ask for a password again;
// connections made with it go on.
func ReplaceDefaultKey() (Key, error) {
	keys.Lock()
	defer keys.Unlock()
	_, pub, err := makeKey(DefaultKey, true)
	return Key{DefaultKey, pub}, err
}

// RenameKey renames the key old, which is not the default, to name.
func RenameKey(old, name string) error {
	if old == DefaultKey {
		return errors.New("the default key keeps its name")
	}
	if err := CheckKeyName(name); err != nil {
		return err
	}
	keys.Lock()
	defer keys.Unlock()
	if _, err := os.Stat(keyFile(name)); err == nil {
		return fmt.Errorf("a key named %s already exists", name)
	}
	if err := os.Rename(keyFile(old), keyFile(name)); err != nil {
		return err
	}
	delete(keys.signers, old)
	delete(keys.pubs, old)
	return nil
}

// DeleteKey deletes the key name, which is not the default.
func DeleteKey(name string) error {
	if name == DefaultKey {
		return errors.New("the default key can be replaced, not deleted")
	}
	keys.Lock()
	defer keys.Unlock()
	if err := os.Remove(keyFile(name)); err != nil {
		return err
	}
	delete(keys.signers, name)
	delete(keys.pubs, name)
	return nil
}

// makeKey makes the key name, replacing one of that name when replace,
// else failing, keeps it in its file, whole or not at all, and uses it,
// with keys held.
func makeKey(name string, replace bool) (ssh.Signer, string, error) {
	path := keyFile(name)
	if _, err := os.Stat(path); err == nil && !replace {
		return nil, "", fmt.Errorf("a key named %s already exists", name)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, keyComment(name))
	if err != nil {
		return nil, "", err
	}
	data := pem.EncodeToMemory(block)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return nil, "", err
	}
	return useKey(name, data)
}

// useKey parses the key name and keeps it, with keys held.
func useKey(name string, data []byte) (ssh.Signer, string, error) {
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, "", fmt.Errorf("the key %s: %w", name, err)
	}
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " " + keyComment(name)
	keys.signers[name], keys.pubs[name] = signer, pub
	return signer, pub, nil
}

// keyComment is what a key's line of authorized_keys ends with, which
// tells where it came from: gorex@android, or gorex-<name>@android.
func keyComment(name string) string {
	if name == DefaultKey {
		return "gorex@" + runtime.GOOS
	}
	return "gorex-" + name + "@" + runtime.GOOS
}
