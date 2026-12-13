package chromehub

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeExtension plays the extension's side of the native port.
type fakeExtension struct {
	t       *testing.T
	toHub   *io.PipeWriter
	fromHub *io.PipeReader
}

func (e *fakeExtension) send(v any) {
	b, _ := json.Marshal(v)
	if err := writeFrame(e.toHub, b); err != nil {
		e.t.Fatal(err)
	}
}

// next is the hub's next request, its chunks joined.
func (e *fakeExtension) next() map[string]any {
	e.t.Helper()
	ch := make(chan map[string]any, 1)
	go func() {
		var parts []string
		for {
			b, err := readFrame(e.fromHub)
			if err != nil {
				close(ch)
				return
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			if _, ok := m["chunk"]; ok {
				parts = append(parts, m["data"].(string))
				if len(parts) < int(m["n"].(float64)) {
					continue
				}
				json.Unmarshal([]byte(strings.Join(parts, "")), &m)
			}
			ch <- m
			return
		}
	}()
	select {
	case m, ok := <-ch:
		if !ok {
			e.t.Fatal("the hub closed the port")
		}
		return m
	case <-time.After(5 * time.Second):
		e.t.Fatal("no request from the hub")
	}
	return nil
}

// startHub runs a hub with a fake extension, serving windows on a socket
// in a temporary folder, and returns the extension and a way to connect
// a window, whose events go to a channel.
func startHub(t *testing.T) (*fakeExtension, func() (*Conn, chan Event)) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	sock := filepath.Join(t.TempDir(), "p.sock")
	h := newHub(inR, outW)
	done := make(chan error, 1)
	go func() {
		done <- h.run(func(string) (net.Listener, error) { return net.Listen("unix", sock) })
	}()
	t.Cleanup(func() {
		outR.Close()
		inW.Close()
		<-done
	})
	ext := &fakeExtension{t: t, toHub: inW, fromHub: outR}
	ext.send(map[string]any{"hello": "gorex", "profile": "Profile 2", "build": Build()})
	dial := func() (*Conn, chan Event) {
		t.Helper()
		var c net.Conn
		var err error
		for i := 0; i < 100; i++ {
			if c, err = net.Dial("unix", sock); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		events := make(chan Event, 16)
		conn, err := newConn(c, func(e Event) { events <- e })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(conn.Close)
		return conn, events
	}
	return ext, dial
}

// A tab belongs to the window that opened it: the other window can't use
// it, gets none of its events but which tab Chrome shows, and the tab
// closes when its window goes.
func TestHubTabsBelongToTheirWindow(t *testing.T) {
	ext, dial := startHub(t)
	a, aEvents := dial()
	b, bEvents := dial()

	got := make(chan json.RawMessage, 1)
	go func() {
		r, err := a.Call("createTab", map[string]any{"url": "https://example.com", "group": "Mac mini"}, 5*time.Second)
		if err != nil {
			t.Error(err)
		}
		got <- r
	}()
	req := ext.next()
	if req["op"] != "createTab" || req["url"] != "https://example.com" || req["group"] != "Mac mini" {
		t.Fatalf("the extension got %v", req)
	}
	ext.send(map[string]any{"id": req["id"], "result": map[string]any{"tabId": 7, "windowId": 3}})
	if r := <-got; !strings.Contains(string(r), `"tabId":7`) {
		t.Fatalf("createTab answered %s", r)
	}

	if _, err := b.Call("send", map[string]any{"tabId": 7, "method": "Page.reload"}, 5*time.Second); err == nil || !strings.Contains(err.Error(), "not this window's") {
		t.Fatalf("another window's send on the tab: %v", err)
	}

	go func() {
		r, err := a.Call("send", map[string]any{"tabId": 7, "method": "Runtime.evaluate", "params": map[string]any{"expression": "1"}}, 5*time.Second)
		if err != nil || !strings.Contains(string(r), `"value":1`) {
			t.Errorf("send answered %s, %v", r, err)
		}
		got <- r
	}()
	req = ext.next()
	if req["op"] != "send" || req["method"] != "Runtime.evaluate" {
		t.Fatalf("the extension got %v", req)
	}
	ext.send(map[string]any{"id": req["id"], "result": map[string]any{"result": map[string]any{"value": 1}}})
	<-got

	ext.send(map[string]any{"event": "Page.loadEventFired", "tabId": 7, "params": map[string]any{"timestamp": 1}})
	ext.send(map[string]any{"event": "active", "tabId": 9, "windowId": 3})
	if e := <-aEvents; e.Event != "Page.loadEventFired" || e.TabID != 7 {
		t.Fatalf("the owner got %+v", e)
	}
	if e := <-aEvents; e.Event != "active" {
		t.Fatalf("the owner got %+v", e)
	}
	if e := <-bEvents; e.Event != "active" || e.WindowID != 3 {
		t.Fatalf("the other window got %+v, want only the active event", e)
	}

	a.Close()
	req = ext.next()
	if req["op"] != "closeTab" || req["tabId"] != float64(7) {
		t.Fatalf("after its window went, the extension got %v", req)
	}
}

// A request larger than Chrome takes from a host reaches the extension
// whole, in pieces it joins, even with characters across a cut.
func TestHubSplitsLargeRequests(t *testing.T) {
	ext, dial := startHub(t)
	a, _ := dial()
	script := strings.Repeat("é", 700<<10)
	go a.Call("createTab", map[string]any{"url": "about:blank", "group": script}, 5*time.Second)
	req := ext.next()
	if req["group"] != script {
		t.Fatalf("the extension got a group of %d characters, want %d", len(req["group"].(string)), len(script))
	}
}

// Profiles are read from Chrome's Local State, and a name picks one
// folder only when exactly one profile has it.
func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Local State"), []byte(`{"profile":{"info_cache":{
		"Default":{"name":"Roelf"},"Profile 2":{"name":"Work"},"Profile 3":{"name":"Work"},"GoRex":{"name":"GoRex"}}}}`), 0o644)
	ps, err := profilesIn(dir)
	if err != nil || len(ps) != 4 || ps[0].Name != "GoRex" {
		t.Fatalf("profiles %v, %v", ps, err)
	}
	if d, err := ProfileNamed(ps, "Roelf"); err != nil || d != "Default" {
		t.Fatalf("Roelf: %q, %v", d, err)
	}
	if _, err := ProfileNamed(ps, "Work"); err != ErrTwoProfiles {
		t.Fatalf("Work: %v, want two profiles", err)
	}
	if _, err := ProfileNamed(ps, "Home"); err != ErrNoProfile {
		t.Fatalf("Home: %v, want no profile", err)
	}
}

// The extension counts as loaded when the profile's preferences record
// it as unpacked, with its folder; switched off when Chrome disabled it.
func TestLoaded(t *testing.T) {
	dir := t.TempDir()
	write := func(name, settings string) {
		os.WriteFile(filepath.Join(dir, name), []byte(`{"extensions":{"settings":{"`+ExtensionID+`":`+settings+`}}}`), 0o644)
	}
	if loaded, _, _ := loadedIn(dir); loaded {
		t.Fatal("loaded without preferences")
	}
	write("Preferences", `{"location":4,"path":"C:\\x\\Profile 2"}`)
	if loaded, enabled, folder := loadedIn(dir); !loaded || !enabled || folder != `C:\x\Profile 2` {
		t.Fatalf("got %v %v %q", loaded, enabled, folder)
	}
	write("Secure Preferences", `{"location":4,"path":"C:\\x\\Profile 2","disable_reasons":[1]}`)
	if loaded, enabled, _ := loadedIn(dir); !loaded || enabled {
		t.Fatalf("switched off: got loaded %v enabled %v", loaded, enabled)
	}
	write("Secure Preferences", `{"location":1,"path":"x"}`)
	if loaded, _, _ := loadedIn(dir); loaded {
		t.Fatal("an extension not loaded unpacked counts as loaded")
	}
}
