package main

import (
	"strings"
	"testing"
)

// TestHexRows: a row shows its offset, 16 bytes in two groups of 8 and
// the bytes that print; a short last row keeps the hex column's width, so
// its text lines up; copying gives the rows as shown, or their bytes.
func TestHexRows(t *testing.T) {
	data := []byte("ABCDEFGH\x00\x01<=>xyz!!end")
	off, hex, text := hexLine(data, 0, 8)
	if off != "00000000" || hex != "41 42 43 44 45 46 47 48  00 01 3C 3D 3E 78 79 7A " || text != "ABCDEFGH..<=>xyz" {
		t.Errorf("row 0: %q %q %q", off, hex, text)
	}
	off, last, text := hexLine(data, 1, 8)
	if off != "00000010" || len(last) != len(hex) || text != "!!end" {
		t.Errorf("short row: %q %q (%d, want %d) %q", off, last, len(last), len(hex), text)
	}
	if got, want := hexCopy(data, []int{1}, 8, false), "00000010  21 21 65 6E 64"+strings.Repeat(" ", 36)+"!!end\n"; got != want {
		t.Errorf("copy:\n%q\nwant\n%q", got, want)
	}
	if got := hexCopy(data, []int{0, 1}, 8, true); got != "41 42 43 44 45 46 47 48 00 01 3C 3D 3E 78 79 7A\n21 21 65 6E 64\n" {
		t.Errorf("copy bytes: %q", got)
	}
	if hexDigits(1<<32) != 8 || hexDigits(1<<32+1) != 9 {
		t.Error("hexDigits")
	}
	for in, want := range map[string]int64{"1F0": 0x1f0, "0x1f0": 0x1f0, " 10 ": 16} {
		if got, ok := parseOffset(in); !ok || got != want {
			t.Errorf("parseOffset(%q) = %d, %v", in, got, ok)
		}
	}
	if _, ok := parseOffset("zz"); ok {
		t.Error("parseOffset accepts zz")
	}
}
