package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// modeHex shows a file view's bytes in hex: always for a file that is not
// text, and for a text file when the header's Hex asks for it. It shows
// the file as it was read or last saved, not the edits since.
const modeHex = "hex"

// hexRow is how many bytes a row of the hex view shows.
const hexRow = 16

// hexView is a file view's hex view: where it is (its list), the rows
// chosen to copy, and the field that goes to an offset.
type hexView struct {
	list   ui.ListState
	chosen ui.Selection[int]
	row    int
	going  bool
	goTo   string
	goBad  bool
}

// setFileBytes shows a file that is not text: its bytes, in hex.
func (a *App) setFileBytes(e *fileView, data []byte) {
	e.buf, e.base, e.state, e.diff = nil, nil, nil, nil
	e.data, e.mode = data, modeHex
	e.err, e.tooLarge, e.onDisk = "", false, ""
	if e.preview != nil {
		a.dropPreview(e)
	}
}

// toggleHex switches a text file's view between the editor and its bytes.
func (a *App) toggleHex(e *fileView) {
	if e == nil || e.buf == nil {
		return
	}
	if e.mode == modeHex {
		e.mode = modeEditor
	} else {
		e.mode = modeHex
	}
	e.keys = true
	a.changed()
}

// hexBody draws a file view's bytes: a row of 16 a line, its offset, the
// bytes in hex and as text, only the rows in view built. Rows chosen copy
// as they show (Ctrl+C), or as their bytes; Ctrl+G goes to an offset.
func (a *App) hexBody(c *ui.Context, k *colors, e *fileView, h *fileHost) {
	hv := e.hex
	if hv == nil {
		hv = &hexView{row: -1}
		e.hex = hv
	}
	data := e.data
	rows := (len(data) + hexRow - 1) / hexRow
	if rows == 0 {
		col := ui.Column(c).Grow(1).Focusable()
		col.Children(func() { a.editorNote(c, k, "Empty file", baseName(e.path)+" has no bytes.") })
		a.fileFocus(col, e, h)
		return
	}
	font := a.editorFont()
	digits := hexDigits(len(data))
	hv.list.Selected, hv.list.Selection, hv.list.DragSelect = &hv.row, &hv.chosen, true
	hv.list.SelectionColor = k.panelSel
	list := ui.List(c.Key("hex"), &hv.list, rows).Grow(1).FillWidth().MinHeight(0)
	list.Rows(func(r ui.ListRow) {
		// Ligatures off: "<=>" in the text column is three bytes.
		ui.RichText(r.Context, hexSpans(k, font, data, r.Index, digits)...).FontFeatures("calt=0", "liga=0").NoWrap().Padding(0, 8)
	})
	a.fileFocus(list, e, h)
	list.ContextMenu(func(m *ui.Menu) {
		if m.Item("Copy").Chosen() {
			a.services.WriteClipboard(hexCopy(data, hv.picked(), digits, false))
		}
		if m.Item("Copy Bytes as Hex").Chosen() {
			a.services.WriteClipboard(hexCopy(data, hv.picked(), digits, true))
		}
		if m.Item("Go to Offset…").Chosen() {
			hv.going, hv.goBad = true, false
		}
	})
	if list.FocusWithin() {
		switch {
		case c.Shortcut(ui.Cmd, ui.KeyC):
			if rows := hv.picked(); len(rows) > 0 {
				a.services.WriteClipboard(hexCopy(data, rows, digits, false))
			}
		case c.Shortcut(ui.Cmd, ui.KeyG):
			hv.going, hv.goBad = true, false
		}
	}
	ui.Row(c).Gap(12).Padding(3, 10, 2, 10).Shrink(0).AlignItems(ui.Center).Children(func() {
		if hv.going {
			in := ui.TextInput(c, &hv.goTo).Width(200).FontSize(11.5).Placeholder("Offset in hex, as 1F0").AutoFocus()
			if hv.goBad {
				in.Border(1, k.attention)
			}
			if in.Submitted() {
				if off, ok := parseOffset(hv.goTo); ok && off < int64(len(data)) {
					row := int(off / hexRow)
					hv.list.ScrollTo(row, ui.Center)
					hv.chosen.Clear()
					hv.chosen.Add(row)
					hv.list.Choose(row)
					hv.going, hv.goTo = false, ""
					e.keys = true
				} else {
					hv.goBad = true
				}
			}
			if in.Focused() && c.Shortcut(0, ui.KeyEscape) || iconButton(c, k, "x", "Cancel", 20, 12).Clicked() {
				hv.going, hv.goTo = false, ""
				e.keys = true
			}
		} else {
			status := "Hex"
			if hv.row >= 0 && hv.row < rows {
				status = fmt.Sprintf("Offset 0x%0*X", digits, hv.row*hexRow)
			}
			if n := hv.chosen.Len(); n > 1 {
				status += fmt.Sprintf(" · %d rows chosen", n)
			}
			if e.modified() {
				status += " · as saved, without your edits"
			}
			ui.Text(c, status).FontSize(11.5).TextColor(k.textFaint).SingleLine()
		}
		ui.Box(c).Grow(1)
		ui.Text(c, byteCount(len(data))).FontSize(11.5).TextColor(k.textFaint).SingleLine()
	})
}

// picked returns the rows to copy, in order: those chosen, else the one
// the keys are on.
func (hv *hexView) picked() []int {
	rows := slices.Sorted(hv.chosen.All())
	if len(rows) == 0 && hv.row >= 0 {
		rows = []int{hv.row}
	}
	return rows
}

// hexDigits is how many hex digits the offsets of n bytes take: 8, or
// more for a file of 4 GB or more.
func hexDigits(n int) int {
	return max(8, len(strconv.FormatInt(int64(max(n-1, 0)), 16)))
}

// hexLine returns row's offset, its bytes in hex, in two groups of 8, and
// its bytes as text, a dot for one that does not print. The hex is as
// wide for a short last row as for the others.
func hexLine(data []byte, row, digits int) (off, hex, text string) {
	start := row * hexRow
	end := min(start+hexRow, len(data))
	var hb, tb strings.Builder
	for i := range hexRow {
		if i == hexRow/2 {
			hb.WriteByte(' ')
		}
		if start+i >= end {
			hb.WriteString("   ")
			continue
		}
		b := data[start+i]
		fmt.Fprintf(&hb, "%02X ", b)
		if b >= 0x20 && b < 0x7f {
			tb.WriteByte(b)
		} else {
			tb.WriteByte('.')
		}
	}
	return fmt.Sprintf("%0*X", digits, start), hb.String(), tb.String()
}

// hexSpans draws a row: the offset faint, the bytes in the text's color,
// the text muted.
func hexSpans(k *colors, font ui.Font, data []byte, row, digits int) []ui.Span {
	off, hex, text := hexLine(data, row, digits)
	span := func(s string, col ui.Color) ui.Span {
		return ui.Span{Text: s, Font: font.Family, Size: font.Size, Color: col}
	}
	return []ui.Span{span(off, k.textFaint), span("  "+hex+" ", k.text), span(text, k.textMuted)}
}

// hexCopy is the text of rows to copy: as they show, or their bytes alone
// in hex, a line a row.
func hexCopy(data []byte, rows []int, digits int, bytesOnly bool) string {
	var b strings.Builder
	for _, row := range rows {
		if row < 0 || row*hexRow >= len(data) {
			continue
		}
		off, hex, text := hexLine(data, row, digits)
		if bytesOnly {
			b.WriteString(strings.Join(strings.Fields(hex), " "))
		} else {
			b.WriteString(strings.TrimRight(off+"  "+hex+" "+text, " "))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// parseOffset reads an offset typed in hex, with or without 0x.
func parseOffset(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	n, err := strconv.ParseInt(s, 16, 64)
	return n, err == nil && n >= 0
}

// byteCount says how many bytes, with thousands separated.
func byteCount(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n == 1 {
		return s + " byte"
	}
	return s + " bytes"
}
