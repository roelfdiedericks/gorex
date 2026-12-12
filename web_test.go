package main

import (
	"encoding/json"
	"testing"
)

func TestAllowedURL(t *testing.T) {
	hosts := []string{"example.com", "*.docs.dev"}
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"https://example.com/a", true},
		{"https://www.example.com/", true},
		{"https://notexample.com/", false},
		{"https://example.com.evil.net/", false},
		{"https://api.docs.dev/x", true},
		{"https://docs.dev/", true},
		{"about:blank", true},
		{"data:text/html,hi", true},
		{"http://other.org/", false},
	} {
		if got := allowedURL(hosts, c.url); got != c.want {
			t.Errorf("allowedURL(%q) = %v, want %v", c.url, got, c.want)
		}
	}
	if !allowedURL(nil, "http://anything.org/") {
		t.Error("no list refused a URL")
	}
	if allowedURL([]string{}, "https://example.com/") {
		t.Error("an empty list allowed a host")
	}
}

func TestWebAddress(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":            "https://example.com",
		"  example.com/a?b=1 ":   "https://example.com/a?b=1",
		"localhost:3000":         "http://localhost:3000",
		"192.168.0.1:8080/x":     "http://192.168.0.1:8080/x",
		"http://example.com":     "http://example.com",
		"about:blank":            "about:blank",
		"file:///C:/x/index.htm": "file:///C:/x/index.htm",
		"":                       "",
	} {
		if got := webAddress(in); got != want {
			t.Errorf("webAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

// events answers what came after the program's cursor, and how many it
// missed when the page dropped the oldest.
func TestWebEvents(t *testing.T) {
	w := &webPane{}
	for range maxWebEvents + 5 {
		w.push("title", map[string]any{"title": "x"})
	}
	answer := func(after int64) (n int, next, dropped int64) {
		raw, _ := json.Marshal(map[string]any{"after": after})
		r := w.opEvents(raw)
		return len(r["events"].([]webEvent)), r["next"].(int64), r["dropped"].(int64)
	}
	if n, next, dropped := answer(0); n != maxWebEvents || next != maxWebEvents+5 || dropped != 5 {
		t.Errorf("events after 0 = %d, next %d, dropped %d", n, next, dropped)
	}
	if n, _, dropped := answer(maxWebEvents + 3); n != 2 || dropped != 0 {
		t.Errorf("events after the cursor = %d, dropped %d", n, dropped)
	}
	if n, _, _ := answer(maxWebEvents + 5); n != 0 {
		t.Errorf("events after the last = %d", n)
	}
}

// A layout saved by a window with browser panes opens without them in
// one that has none, the other side of each split taking the place.
func TestWithoutWebs(t *testing.T) {
	tree := &savedNode{A: &savedNode{SID: "a"}, B: &savedNode{A: &savedNode{Web: "https://x"}, B: &savedNode{SID: "b"}}}
	got := withoutWebs(tree)
	if got.A.SID != "a" || got.B.SID != "b" || got.B.A != nil {
		t.Errorf("withoutWebs kept %+v", got)
	}
	if withoutWebs(&savedNode{Web: "https://x"}) != nil {
		t.Error("a tab of a browser pane alone was kept")
	}
}

func TestVirtualKey(t *testing.T) {
	for _, c := range []struct {
		key, code string
		want      int
	}{
		{"Enter", "Enter", 13}, {"Backspace", "", 8}, {"ArrowLeft", "ArrowLeft", 37},
		{"a", "KeyA", 65}, {"A", "", 65}, {"q", "", 81}, {"1", "Digit1", 49}, {"!", "Digit1", 49},
		{"F5", "F5", 116}, {".", "Period", 190}, {"Tab", "Tab", 9},
	} {
		if got := virtualKey(c.key, c.code); got != c.want {
			t.Errorf("virtualKey(%q, %q) = %d, want %d", c.key, c.code, got, c.want)
		}
	}
}
