package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPJSONDecoded(t *testing.T) {
	var n rex.TSPNode
	if err := json.Unmarshal([]byte(`{"id":"result","k":"json","p":{"open":2,"value":{
		"status":"complete","records":5,"changed":["main.go","view.go"],
		"checks":{"skipped":null,"build":true},"zero":0,"off":false
	}}}`), &n); err != nil {
		t.Fatal(err)
	}
	var v tspJSONView
	v.update(&n)
	var got []string
	for _, r := range v.rows {
		got = append(got, r.key+r.text)
	}
	want := []string{`changed: ["main.go", "view.go"]`, `checks: {build: true, skipped: null}`,
		"off: false", "records: 5", `status: "complete"`, "zero: 0"}
	if !slices.Equal(got, want) {
		t.Fatalf("decoded result: %q, want %q", got, want)
	}
	for _, tc := range []struct {
		value any
		want  string
	}{
		{nil, "null"}, {false, "false"}, {float64(0), "0"}, {`a"b`, `"a\"b"`},
		{[]any{}, "[]"}, {map[string]any{}, "{}"},
	} {
		rows := tspJSONRows(tc.value, 0, nil)
		if len(rows) != 1 || rows[0].text != tc.want || rows[0].fold {
			t.Errorf("root %#v: %+v, want %q", tc.value, rows, tc.want)
		}
	}
	delete(n.Props, "value")
	n.Rev++
	v.update(&n)
	if len(v.rows) != 1 || v.rows[0].text != "null" {
		t.Errorf("removed value: %+v", v.rows)
	}
}

func TestTSPJSONFoldIdentity(t *testing.T) {
	const outer, inner = "/a~1~0", "/a~1~0/~01~1"
	parent := map[string]any{"~1/": []any{strings.Repeat("z", 80)}}
	n := &rex.TSPNode{ID: "j", Props: map[string]any{"value": map[string]any{"a/~": parent}, "open": float64(1)}}
	var v tspJSONView
	v.update(n)
	if len(v.rows) != 2 || v.rows[0].path != outer || !v.rows[0].open || v.rows[1].path != inner || v.rows[1].open {
		t.Fatalf("initial disclosure or escaped pointers: %+v", v.rows)
	}
	// Collapse the parent after opening its child. Unrelated revisions and
	// changes to the program's default must not reset either choice.
	v.folds = map[string]bool{outer: false, inner: true}
	parent["other"] = true
	n.Props["open"] = float64(0)
	n.Rev++
	v.update(n)
	if len(v.rows) != 1 || v.rows[0].open {
		t.Fatalf("closed parent reopened: %+v", v.rows)
	}
	v.folds[outer], v.dirty = true, true
	v.update(n)
	if len(v.rows) != 4 || v.rows[3].path != inner+"/0" {
		t.Fatalf("lost child fold behind a closed parent: %+v", v.rows)
	}
	v.folds[outer] = false
	delete(parent, "~1/")
	n.Rev++
	v.update(n)
	parent["~1/"] = []any{strings.Repeat("b", 80)}
	n.Rev++
	v.folds[outer] = true
	v.update(n)
	if len(v.rows) != 3 || v.rows[2].open {
		t.Fatalf("a removed and reinserted child inherited a stale fold: %+v", v.rows)
	}
	replacement := *n
	v.update(&replacement)
	if len(v.rows) != 1 || v.rows[0].open {
		t.Fatalf("a new generation inherited the old view: %+v", v.rows)
	}
}

func TestTSPJSONLimits(t *testing.T) {
	fits := strings.Repeat("猫", 56)
	rows := tspJSONRows([]any{[]any{fits}, []any{fits + "x"}, []any{strings.Repeat("\x01", 10000)}}, 0, nil)
	if len(rows) != 3 || rows[0].fold || rows[0].text != `["`+fits+`"]` || !rows[1].fold || !rows[2].fold {
		t.Fatalf("60-character inline boundary: %+v", rows)
	}
	long := make([]any, 50)
	for i := range long {
		long[i] = fits
	}
	preview := tspJSONRows([]any{long}, 0, nil)[0].text
	if utf8.RuneCountInString(preview) > 100 || !utf8.ValidString(preview) || !strings.Contains(preview, "…") {
		t.Errorf("unbounded or invalid preview: %q", preview)
	}
	quoted := tspJSONRows(strings.Repeat("𐐀\x01", 5000), 0, nil)[0].text
	if utf8.RuneCountInString(quoted) > 2000 || !utf8.ValidString(quoted) || !json.Valid([]byte(quoted)) || !strings.HasSuffix(quoted, `…"`) {
		t.Errorf("escaped line truncated inside a character or escape: %q", quoted)
	}
	var deep any = false
	for range 1000 {
		deep = []any{deep}
	}
	rows = tspJSONRows(deep, 1000, nil)
	last := rows[len(rows)-1]
	if last.depth != 64 || last.text != "… 1 more" {
		t.Errorf("nesting not bounded with an omission: %+v", last)
	}
	rows = tspJSONRows(strings.Repeat("x\n", 20_004), 0, map[string]bool{"": true})
	if len(rows) != 20_000 || rows[len(rows)-1].text != "… 7 more" {
		t.Errorf("%d rows end with %q, want 19,998 lines and a count of 7 omitted", len(rows), rows[len(rows)-1].text)
	}
}

func TestTSPJSONArrayRanges(t *testing.T) {
	items := make([]any, 345)
	for i := range items {
		items[i] = map[string]any{"id": float64(i), "tag": strings.Repeat("x", 60)}
	}
	rows := tspJSONRows(items, 2, nil)
	if len(rows) != 4 || rows[0].open || rows[0].path != "~4100.0" || !strings.HasPrefix(rows[3].key, "300‥344") {
		t.Fatalf("expected four initially closed decimal ranges: %+v", rows)
	}
	rows = tspJSONRows(items, 2, map[string]bool{"~4100.0": true, "~410.90": true})
	if len(rows) != 44 || rows[10].path != "~410.90" || rows[20].path != "/93" || !rows[20].open || rows[21].text != "93" {
		t.Fatalf("opening ranges changed real pointers or program depth: %+v", rows)
	}
	// Repacking the same indices can remove both range levels. They
	// should start closed if objects later replace the packed scalars.
	n := &rex.TSPNode{Props: map[string]any{"value": items}}
	var v tspJSONView
	v.update(n)
	v.folds = map[string]bool{"~4100.0": true, "~410.90": true}
	n.Props["value"] = make([]any, len(items))
	n.Rev++
	v.update(n)
	n.Props["value"] = items
	n.Rev++
	v.update(n)
	if len(v.rows) != 4 || v.rows[0].open {
		t.Fatalf("ranges reopened after disappearing: %+v", v.rows)
	}
	flags := make([]any, 69)
	for i := range flags {
		flags[i] = i >= 10 && i <= 12 || i == 55
	}
	rows = tspJSONRows([]any{flags}, 1, nil)
	if len(rows) != 3 || rows[0].text != "(69) 4 true, 65 false · true at 10‥12 55" ||
		!strings.HasPrefix(rows[1].text, "□□□□□□□□□□ ■■■") || !strings.HasPrefix(rows[2].text, "□□□□□■") {
		t.Errorf("boolean runs and strips: %+v", rows)
	}
	numbers := make([]any, 23)
	for i := range numbers {
		numbers[i] = float64(i * 7)
	}
	rows = tspJSONRows(numbers, 0, nil)
	if len(rows) != 3 || rows[1].key+rows[1].text != "10   70  77  84  91  98 105 112 119 126 133" || rows[2].text != "140 147 154" {
		t.Errorf("packed numeric order and alignment: %+v", rows)
	}
	numbers[0] = 100000.25
	rows = tspJSONRows(numbers, 0, nil)
	if len(rows) != 5 || rows[1].key != " 5  " || strings.TrimSpace(rows[4].text) != "140       147       154" {
		t.Errorf("wide scalar packing: %+v", rows)
	}
}

func TestTSPJSONLocalDisclosure(t *testing.T) {
	a := &App{eff: builtin}
	p := &Pane{}
	sf := &rex.Surface{ID: "s", Image: 1}
	n := &rex.TSPNode{ID: "j", Kind: "json", Props: map[string]any{"value": "one\r\ntwo\nthree", "open": float64(2)}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Children(func() {
			ui.Text(c, "Structured result")
			a.tspJSON(c, c.Key(n.ID), colorsOf(c), p, sf, n)
			ui.Text(c, "End of result")
		})
	}, 700, 600)
	tt.Frame()
	footer, ok := tt.Find("End of result")
	if !ok || tt.HasText("two") {
		t.Fatalf("expected a closed multiline string above the footer: %q", tt.Texts())
	}
	if err := tt.Click(`"one…" 3 lines`); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	expanded, ok := tt.Find("End of result")
	if !ok || expanded.Y <= footer.Y || !tt.HasText("two") || !tt.HasText("three") {
		t.Fatalf("fold did not reveal the lines at content height: %q", tt.Texts())
	}
	// A different image can reuse both surface ID and node ID.
	sf.Image++
	tt.Frame()
	if tt.HasText("two") {
		t.Errorf("other image inherited the expansion: %q", tt.Texts())
	}
	sf.Image--
	var lines strings.Builder
	for i := range 120 {
		fmt.Fprintf(&lines, "line-%03d\n", i)
	}
	n.Props["value"] = lines.String()
	n.Rev++
	tt.Frame()
	tt.Frame()
	bottom, ok := tt.Find("End of result")
	if !ok || bottom.Y >= 600 || !tt.HasText("line-001") || tt.HasText("line-119") {
		t.Fatalf("long output is not virtualized above the footer: %q", tt.Texts())
	}
	tt.Scroll(300, 150, 0, 5000)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("line-119") {
		t.Errorf("last line not reachable: %q", tt.Texts())
	}
}
