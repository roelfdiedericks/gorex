package remote

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"gorex/internal/rex"
)

// GoRex's own keys, which it logs in to hosts with where it is its own
// ssh client (Android): the default key, which a host uses unless its
// settings name another, and keys made by name, as for one host or a few.
// They live in the app's data, which only the app reads, as
// ssh/keys/<name>.

// DefaultKey is the name of the default key.
const DefaultKey = "default"

// The types of key GoRex makes, as the dialogs name them.
const (
	KeyECDSA384       = "ECDSA P-384"
	KeyECDSA521       = "ECDSA P-521"
	KeyEd25519        = "Ed25519"
	KeyRSA4096        = "RSA 4096"
	KeyMLDSA44Ed25519 = "ML-DSA-44 + Ed25519"
)

// KeyTypes are the types of key GoRex makes, DefaultKeyType first: the
// one OpenSSH's ssh-keygen makes by default from December 2026.
var KeyTypes = []string{KeyECDSA384, KeyECDSA521, KeyEd25519, KeyRSA4096, KeyMLDSA44Ed25519}

// DefaultKeyType is the type of key GoRex makes unless told another.
const DefaultKeyType = KeyECDSA384

// Key is one of GoRex's keys: its name, its type, and its public half as a
// line of authorized_keys.
type Key struct {
	Name, Type, Public string
}

// loaded is a key read, or made: its signer and what it is.
type loaded struct {
	signer ssh.Signer
	key    Key
}

// keys are the keys read, or made, by name.
var keys = struct {
	sync.Mutex
	byName map[string]loaded
}{byName: map[string]loaded{}}

// keysDir holds GoRex's keys and the hosts' keys it trusts.
func keysDir() string { return filepath.Join(rex.Dir(), "ssh") }

// keyFile is the file of the key name.
func keyFile(name string) string { return filepath.Join(keysDir(), "keys", name) }

// oldDefaultKeyFile is where the default key was until it could be of
// another type than Ed25519; loadKey moves it.
func oldDefaultKeyFile() string { return filepath.Join(keysDir(), "id_ed25519") }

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
// public half. The default key is made the first time, of the default
// type; another must have been made. Each is read once.
func LoginKey(name string) (ssh.Signer, string, error) {
	l, err := loadKey(name)
	return l.signer, l.key.Public, err
}

// loadKey returns the key name, the default for "", read once.
func loadKey(name string) (loaded, error) {
	if name == "" {
		name = DefaultKey
	}
	keys.Lock()
	defer keys.Unlock()
	if l, ok := keys.byName[name]; ok {
		return l, nil
	}
	data, err := os.ReadFile(keyFile(name))
	if errors.Is(err, os.ErrNotExist) && name == DefaultKey {
		if data, err = os.ReadFile(oldDefaultKeyFile()); err == nil {
			if err := writeKey(name, data); err != nil {
				return loaded{}, err
			}
			os.Remove(oldDefaultKeyFile())
		}
	}
	switch {
	case errors.Is(err, os.ErrNotExist) && name == DefaultKey:
		keys.Unlock()
		data, err = generateKey(name, DefaultKeyType)
		keys.Lock()
		if err != nil {
			return loaded{}, err
		}
		if l, ok := keys.byName[name]; ok {
			// Made meanwhile, by another caller.
			return l, nil
		}
		if err := writeKey(name, data); err != nil {
			return loaded{}, err
		}
	case errors.Is(err, os.ErrNotExist):
		return loaded{}, fmt.Errorf("there is no key named %s", name)
	case err != nil:
		return loaded{}, err
	}
	return useKey(name, data)
}

// Keys lists the keys: the default first, made the first time, then the
// others by name.
func Keys() ([]Key, error) {
	def, err := loadKey(DefaultKey)
	if err != nil {
		return nil, err
	}
	list := []Key{def.key}
	des, err := os.ReadDir(filepath.Join(keysDir(), "keys"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return list, err
	}
	for _, de := range des {
		if de.IsDir() || CheckKeyName(de.Name()) != nil {
			continue
		}
		if l, err := loadKey(de.Name()); err == nil {
			list = append(list, l.key)
		}
	}
	slices.SortFunc(list[1:], func(a, b Key) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list, nil
}

// NewKey makes a key of type typ, one of KeyTypes, named name, which no
// key has. An RSA key takes seconds to make.
func NewKey(name, typ string) (Key, error) {
	if err := CheckKeyName(name); err != nil {
		return Key{}, err
	}
	if _, err := os.Stat(keyFile(name)); err == nil {
		return Key{}, fmt.Errorf("a key named %s already exists", name)
	}
	data, err := generateKey(name, typ)
	if err != nil {
		return Key{}, err
	}
	keys.Lock()
	defer keys.Unlock()
	if _, err := os.Stat(keyFile(name)); err == nil {
		return Key{}, fmt.Errorf("a key named %s already exists", name)
	}
	if err := writeKey(name, data); err != nil {
		return Key{}, err
	}
	l, err := useKey(name, data)
	return l.key, err
}

// ReplaceDefaultKey replaces the default key with a new one of type typ.
// Hosts that have only the old one in authorized_keys ask for a password
// again; connections made with it go on.
func ReplaceDefaultKey(typ string) (Key, error) {
	data, err := generateKey(DefaultKey, typ)
	if err != nil {
		return Key{}, err
	}
	keys.Lock()
	defer keys.Unlock()
	if err := writeKey(DefaultKey, data); err != nil {
		return Key{}, err
	}
	l, err := useKey(DefaultKey, data)
	return l.key, err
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
	delete(keys.byName, old)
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
	delete(keys.byName, name)
	return nil
}

// generateKey makes a private key of type typ for the key name, in
// OpenSSH's format.
func generateKey(name, typ string) ([]byte, error) {
	var (
		priv crypto.PrivateKey
		err  error
	)
	switch typ {
	case KeyECDSA384:
		priv, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	case KeyECDSA521:
		priv, err = ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	case KeyEd25519:
		_, priv, err = ed25519.GenerateKey(rand.Reader)
	case KeyRSA4096:
		priv, err = rsa.GenerateKey(rand.Reader, 4096)
	case KeyMLDSA44Ed25519:
		priv, err = ssh.GenerateCompositeKey(ssh.KeyAlgoMLDSA44Ed25519)
	default:
		return nil, fmt.Errorf("GoRex doesn't make keys of type %q", typ)
	}
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, keyComment(name))
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(block), nil
}

// writeKey keeps the key name in its file, whole or not at all.
func writeKey(name string, data []byte) error {
	path := keyFile(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// useKey parses the key name and keeps it, with keys held.
func useKey(name string, data []byte) (loaded, error) {
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return loaded{}, fmt.Errorf("the key %s: %w", name, err)
	}
	pub := signer.PublicKey()
	l := loaded{signer, Key{
		Name:   name,
		Type:   keyType(pub),
		Public: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " " + keyComment(name),
	}}
	keys.byName[name] = l
	return l, nil
}

// keyType names the type of the key pub as KeyTypes do.
func keyType(pub ssh.PublicKey) string {
	switch pub.Type() {
	case ssh.KeyAlgoECDSA256:
		return "ECDSA P-256"
	case ssh.KeyAlgoECDSA384:
		return KeyECDSA384
	case ssh.KeyAlgoECDSA521:
		return KeyECDSA521
	case ssh.KeyAlgoED25519:
		return KeyEd25519
	case ssh.KeyAlgoMLDSA44Ed25519:
		return KeyMLDSA44Ed25519
	case ssh.KeyAlgoRSA:
		if k, ok := pub.(ssh.CryptoPublicKey); ok {
			if rk, ok := k.CryptoPublicKey().(*rsa.PublicKey); ok {
				return "RSA " + strconv.Itoa(rk.N.BitLen())
			}
		}
	}
	return pub.Type()
}

// keyComment is what a key's line of authorized_keys ends with, which
// tells where it came from: gorex@android, or gorex-<name>@android.
func keyComment(name string) string {
	if name == DefaultKey {
		return "gorex@" + runtime.GOOS
	}
	return "gorex-" + name + "@" + runtime.GOOS
}
