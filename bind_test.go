package main

import (
	"testing"

	"gorex/internal/rex"
)

// TestChooseServer checks when a window replaces the server it connected
// to: only one that another build started and that is older, by protocol
// or version, so that two builds of the same version don't replace it
// back and forth, and an older GoRex leaves a newer server be.
func TestChooseServer(t *testing.T) {
	p := rex.ProtocolVersion
	for _, c := range []struct {
		name  string
		h     rex.Hello
		other bool
		want  serverChoice
	}{
		{"its own build", rex.Hello{Version: p, GoRex: "0.1.26"}, false, keepServer},
		{"another build of the same version", rex.Hello{Version: p, GoRex: "0.1.26"}, true, keepServer},
		{"an older version", rex.Hello{Version: p, GoRex: "0.1.25"}, true, replaceServer},
		{"a newer version", rex.Hello{Version: p, GoRex: "0.1.27"}, true, keepServer},
		{"one that tells no version", rex.Hello{Version: p}, true, replaceServer},
		{"an older protocol", rex.Hello{Version: p - 1, GoRex: "0.1.27"}, true, replaceServer},
		{"a newer protocol", rex.Hello{Version: p + 1, GoRex: "0.1.30"}, true, newerServer},
	} {
		if got := chooseServer(c.h, c.other, "0.1.26"); got != c.want {
			t.Errorf("%s: chooseServer = %d, want %d", c.name, got, c.want)
		}
	}
}
