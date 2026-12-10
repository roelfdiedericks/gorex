package remote

import (
	"os"
	"strings"
	"testing"
)

// TestKeys makes, lists, renames, deletes and replaces keys, and checks
// that a key logs in as the same key until it is replaced.
func TestKeys(t *testing.T) {
	t.Setenv("GOREX_DIR", t.TempDir())

	list, err := Keys()
	if err != nil || len(list) != 1 || list[0].Name != DefaultKey {
		t.Fatalf("Keys at first = %v, %v; want the default alone", list, err)
	}
	def := list[0].Public
	if !strings.HasPrefix(def, "ssh-ed25519 ") {
		t.Fatalf("default key %q is not an ed25519 line", def)
	}
	if _, pub, err := LoginKey(""); err != nil || pub != def {
		t.Fatalf(`LoginKey("") = %q, %v; want the default`, pub, err)
	}

	work, err := NewKey("work")
	if err != nil || work.Public == def {
		t.Fatalf("NewKey(work) = %v, %v; want a key of its own", work, err)
	}
	if _, err := NewKey("work"); err == nil {
		t.Error("NewKey made a second key named work")
	}
	for _, bad := range []string{"", DefaultKey, ".hidden", "a/b", "two words"} {
		if _, err := NewKey(bad); err == nil {
			t.Errorf("NewKey(%q) made a key", bad)
		}
	}
	if _, err := NewKey("Alpha"); err != nil {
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

	next, err := ReplaceDefaultKey()
	if err != nil || next.Public == def {
		t.Fatalf("ReplaceDefaultKey = %v, %v; want a new key", next, err)
	}
	if _, pub, _ := LoginKey(""); pub != next.Public {
		t.Errorf("the default logs in as %q, not the new key", pub)
	}
	if _, err := os.Stat(keyFile(DefaultKey) + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("a temporary key file is left: %v", err)
	}
}

func keyNames(list []Key) string {
	var names []string
	for _, k := range list {
		names = append(names, k.Name)
	}
	return strings.Join(names, " ")
}
