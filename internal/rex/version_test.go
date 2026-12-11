package rex

import "testing"

// TestOlder checks how versions of GoRex compare when a client decides
// whether to replace a server: by number, not as text, with a server that
// tells none older than any, and a development build as new as its
// version.
func TestOlder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.1.26", "0.1.27", true},
		{"0.1.27", "0.1.26", false},
		{"0.1.26", "0.1.26", false},
		{"0.1.9", "0.1.10", true}, // not as text
		{"0.2.0", "0.1.30", false},
		{"0.9.9", "1.0.0", true},
		{"", "0.1.26", true}, // a server from before servers told theirs
		{"0.1.26", "", false},
		{"", "", false},
		{"0.1.26-dev", "0.1.26", false},
		{"0.1.26", "0.1.26-dev", false},
		{"junk", "0.1.26", true},
	} {
		if got := Older(c.a, c.b); got != c.want {
			t.Errorf("Older(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
