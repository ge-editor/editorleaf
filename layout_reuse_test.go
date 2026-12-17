package editorleaf

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/ge-editor/editorleaf/editbuffer"
)

// layoutOf returns the layout of row (laying it out if needed), without the
// styles of the characters, which a layout does not decide.
func layoutOf(e *Editorleaf, row int) RowLayout {
	e.bsArray.ensureLayoutComputed(row)
	l := e.bsArray.rows[row]
	l.Boundaries = append([]Boundary(nil), l.Boundaries...)
	cells := make([]layoutCell, len(l.RuneWidthCache))
	for i, c := range l.RuneWidthCache {
		c.span, c.active = nil, false
		cells[i] = c
	}
	l.RuneWidthCache = cells
	l.Text, l.HighlightStamp = nil, highlightStamp{}
	return l
}

// fullLayoutOf lays row out again from scratch.
func fullLayoutOf(e *Editorleaf, row int) RowLayout {
	e.bsArray.ClearRow(row) // also drops a kept layout
	return layoutOf(e, row)
}

func diffLayouts(got, want RowLayout) string {
	if got.HangingIndentWidth != want.HangingIndentWidth {
		return fmt.Sprintf("hanging indent %d, want %d", got.HangingIndentWidth, want.HangingIndentWidth)
	}
	if got.TrailingStart != want.TrailingStart {
		return fmt.Sprintf("trailing start %d, want %d", got.TrailingStart, want.TrailingStart)
	}
	if len(got.Boundaries) != len(want.Boundaries) {
		return fmt.Sprintf("%d logical rows, want %d", len(got.Boundaries), len(want.Boundaries))
	}
	for i := range got.Boundaries {
		if got.Boundaries[i] != want.Boundaries[i] {
			return fmt.Sprintf("logical row %d: %+v, want %+v", i, got.Boundaries[i], want.Boundaries[i])
		}
	}
	if len(got.RuneWidthCache) != len(want.RuneWidthCache) {
		return fmt.Sprintf("%d cells, want %d", len(got.RuneWidthCache), len(want.RuneWidthCache))
	}
	for i := range got.RuneWidthCache {
		if got.RuneWidthCache[i] != want.RuneWidthCache[i] {
			return fmt.Sprintf("cell %d: %+v, want %+v", i, got.RuneWidthCache[i], want.RuneWidthCache[i])
		}
	}
	return ""
}

// pieces of text: words, spaces, tabs, wide characters, characters that
// may not start or end a logical row, a control code, long words without a
// breakpoint.
var layoutPieces = []string{
	"word ", "a ", "longerword ", "\t", " ", "  ", "日本語", "の", "、", "。", "「", "」",
	"（かっこ）", "ー", "abcdefghijklmnopqrstuvwxyzabcdefghij", "x", "\x01", "ｶﾅ", "😀", "-", "/",
}

func randomPiece(r *rand.Rand) string { return layoutPieces[r.Intn(len(layoutPieces))] }

func randomRow(r *rand.Rand, n int) string {
	var sb strings.Builder
	for sb.Len() < n {
		sb.WriteString(randomPiece(r))
	}
	return sb.String()
}

// runeStart moves col back to the start of a character of row.
func runeStart(row []byte, col int) int {
	for col > 0 && col < len(row) && row[col]&0xC0 == 0x80 {
		col--
	}
	return col
}

// A partial layout after edits inside a row gives exactly the layout of the
// whole row laid out again.
func TestPartialLayoutMatchesFullLayout(t *testing.T) {
	for _, width := range []int{24, 47, 80} {
		for _, prefix := range []string{"", "  - ", "\t"} {
			t.Run(fmt.Sprintf("width%d/%q", width, prefix), func(t *testing.T) {
				r := rand.New(rand.NewSource(int64(width*7 + len(prefix))))
				text := "first row\n" + prefix + randomRow(r, 3000) + "\nlast row\n"
				e := newTestEditor(t, t.TempDir(), text, width, 20)
				const row = 1
				_ = layoutOf(e, row)

				for step := 0; step < 300; step++ {
					// one to three edits before the row is laid out again
					for k := 0; k < 1+r.Intn(3); k++ {
						cur := e.editBuffer.Rows().Row(row).Bytes()
						col := runeStart(cur, r.Intn(len(cur)+1))
						if r.Intn(3) == 0 && col < len(cur) {
							end := col + 1 + r.Intn(min(12, len(cur)-col))
							end = min(end, len(cur))
							for end < len(cur) && cur[end]&0xC0 == 0x80 {
								end++
							}
							e.editBuffer.RemoveRegion(editbuffer.RowsPos{RowIndex: row, ColIndex: col}, editbuffer.RowsPos{RowIndex: row, ColIndex: end})
						} else {
							e.editBuffer.InsertRegion(row, col, editbuffer.Rows_{[]byte(randomPiece(r))})
						}
					}
					got := layoutOf(e, row)
					want := fullLayoutOf(e, row)
					if d := diffLayouts(got, want); d != "" {
						t.Fatalf("step %d: %s", step, d)
					}
				}
			})
		}
	}
}

// The same through a draw (the row is laid out partially, then drawn from
// the cache), and the screen is what a full layout draws.
func TestPartialLayoutDraw(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	text := randomRow(r, 2000) + "\n"
	e := newTestEditor(t, t.TempDir(), text, 40, 30)
	draw(t, e)
	for step := 0; step < 100; step++ {
		cur := e.editBuffer.Rows().Row(0).Bytes()
		col := runeStart(cur, r.Intn(len(cur)+1))
		e.editBuffer.InsertRegion(0, col, editbuffer.Rows_{[]byte(randomPiece(r))})
		draw(t, e)
		gotScreen := screenText(e)
		got := layoutOf(e, 0)
		want := fullLayoutOf(e, 0)
		if d := diffLayouts(got, want); d != "" {
			t.Fatalf("step %d: %s", step, d)
		}
		draw(t, e)
		if wantScreen := screenText(e); gotScreen != wantScreen {
			t.Fatalf("step %d: the screen differs from a full layout:\n%s\n---\n%s", step, gotScreen, wantScreen)
		}
	}
}

// screenText is the text of the edit area of e, with the style of each cell.
func screenText(e *Editorleaf) string {
	var b strings.Builder
	for y := e.editArea.Y; y < e.editArea.Y+e.editArea.Height; y++ {
		for x := e.editArea.X; x < e.editArea.X+e.editArea.Width; x++ {
			str, st, _ := e.screen.Get(x, y)
			fmt.Fprintf(&b, "%s%v|", str, st)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
