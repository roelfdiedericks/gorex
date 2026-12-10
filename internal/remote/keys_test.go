package remote

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TestKeys makes, lists, renames, deletes and replaces keys, and checks
// that a key logs in as the same key until it is replaced.
func TestKeys(t *testing.T) {
	freshKeys(t)

	list, err := Keys()
	if err != nil || len(list) != 1 || list[0].Name != DefaultKey {
		t.Fatalf("Keys at first = %v, %v; want the default alone", list, err)
	}
	if list[0].Type != DefaultKeyType {
		t.Errorf("the default key is %s; want %s", list[0].Type, DefaultKeyType)
	}
	def := list[0].Public
	if _, pub, err := LoginKey(""); err != nil || pub != def {
		t.Fatalf(`LoginKey("") = %q, %v; want the default`, pub, err)
	}

	work, err := NewKey("work", KeyEd25519)
	if err != nil || work.Public == def || work.Type != KeyEd25519 {
		t.Fatalf("NewKey(work) = %v, %v; want an Ed25519 key of its own", work, err)
	}
	if _, err := NewKey("work", KeyEd25519); err == nil {
		t.Error("NewKey made a second key named work")
	}
	if _, err := NewKey("other", "DSA"); err == nil {
		t.Error("NewKey made a key of an unknown type")
	}
	for _, bad := range []string{"", DefaultKey, ".hidden", "a/b", "two words"} {
		if _, err := NewKey(bad, KeyEd25519); err == nil {
			t.Errorf("NewKey(%q) made a key", bad)
		}
	}
	if _, err := NewKey("Alpha", KeyECDSA521); err != nil {
		t.Fatal(err)
	}
	list, _ = Keys()
	if names := keyNames(list); names != "default Alpha work" {
		t.Errorf("Keys = %s; want default Alpha work", names)
	}

	if err := RenameKey("work", "Alpha"); err == nil {
		t.Error("RenameKey renamed work over Alpha")
	}
	if err := RenameKey("work", "office"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoginKey("work"); err == nil {
		t.Error("the renamed key still logs in as work")
	}
	if _, pub, err := LoginKey("office"); err != nil || pub == "" || strings.Fields(pub)[1] != strings.Fields(work.Public)[1] {
		t.Errorf("LoginKey(office) = %q, %v; want the key made as work", pub, err)
	}

	if err := DeleteKey(DefaultKey); err == nil {
		t.Error("DeleteKey deleted the default key")
	}
	if err := DeleteKey("Alpha"); err != nil {
		t.Fatal(err)
	}
	list, _ = Keys()
	if names := keyNames(list); names != "default office" {
		t.Errorf("Keys after deleting Alpha = %s; want default office", names)
	}

	next, err := ReplaceDefaultKey(KeyEd25519)
	if err != nil || next.Public == def || next.Type != KeyEd25519 {
		t.Fatalf("ReplaceDefaultKey = %v, %v; want a new Ed25519 key", next, err)
	}
	if _, pub, _ := LoginKey(""); pub != next.Public {
		t.Errorf("the default logs in as %q, not the new key", pub)
	}
	if _, err := os.Stat(keyFile(DefaultKey) + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("a temporary key file is left: %v", err)
	}
}

// TestOldDefaultKey checks that the default key made when it was kept as
// ssh/id_ed25519 stays the default.
func TestOldDefaultKey(t *testing.T) {
	freshKeys(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(keysDir(), 0o700)
	if err := os.WriteFile(oldDefaultKeyFile(), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, err := LoginKey("")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ssh.NewPublicKey(priv.Public())
	if !bytes.Equal(s.PublicKey().Marshal(), want.Marshal()) {
		t.Error("the default key is not the one in ssh/id_ed25519")
	}
	if _, err := os.Stat(oldDefaultKeyFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ssh/id_ed25519 is still there: %v", err)
	}
}

// TestKeyTypesLogIn logs in to an ssh server with a key of each type
// GoRex makes, as the server checks it against authorized_keys.
func TestKeyTypesLogIn(t *testing.T) {
	freshKeys(t)
	for i, typ := range KeyTypes {
		t.Run(typ, func(t *testing.T) {
			name := "k" + string(rune('0'+i))
			key, err := NewKey(name, typ)
			if err != nil {
				t.Fatal(err)
			}
			if key.Type != typ {
				t.Errorf("the key is %s; want %s", key.Type, typ)
			}
			authorized, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key.Public))
			if err != nil {
				t.Fatalf("its line of authorized_keys: %v", err)
			}
			signer, _, err := LoginKey(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := logIn(t, authorized, signer); err != nil {
				t.Errorf("logging in: %v", err)
			}
		})
	}
}

// logIn logs in with signer to a server that lets in authorized alone.
func logIn(t *testing.T, authorized ssh.PublicKey, signer ssh.Signer) error {
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(k.Marshal(), authorized.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("not authorized")
	}}
	cfg.AddHostKey(hostKey)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		if _, chans, reqs, err := ssh.NewServerConn(c, cfg); err == nil {
			go ssh.DiscardRequests(reqs)
			for ch := range chans {
				ch.Reject(ssh.Prohibited, "")
			}
		}
	}()
	client, err := ssh.Dial("tcp", l.Addr().String(), &ssh.ClientConfig{
		User:            "u",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		return err
	}
	return client.Close()
}

// freshKeys gives the test a GoRex folder of its own, with no keys read.
func freshKeys(t *testing.T) {
	t.Setenv("GOREX_DIR", t.TempDir())
	keys.Lock()
	clear(keys.byName)
	keys.Unlock()
}

func keyNames(list []Key) string {
	var names []string
	for _, k := range list {
		names = append(names, k.Name)
	}
	return strings.Join(names, " ")
}
