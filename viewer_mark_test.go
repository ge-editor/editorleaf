package editorleaf

import (
	"testing"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/theme"

	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/gecore/killbuffer"
	"github.com/ge-editor/gecore/marks"
)

// The mark of a viewer: the region goes to the kill buffer; the editor's marks
// are not touched.
func TestViewerMark(t *testing.T) {
	testGraphics(t)
	e := newTestEditor(t, t.TempDir(), "hello world\nsecond row\nthird", 60, 20)
	draw(t, e)
	before := len(marks.Marks.Items())
	m := NewViewerMark(e)
	sel := e.meta.HighlightLayer.Highlights(highlight.LayerSelection)
	markLayer := e.meta.HighlightLayer.Highlights(highlight.LayerMark)

	kbLen := func() int { return len(*killbuffer.KillBuffer) }
	n0 := kbLen()
	m.Copy() // no mark: nothing
	if kbLen() != n0 {
		t.Fatal("copied without a mark")
	}

	for range 6 {
		e.MoveCursorForward() // "hello |world"
	}
	m.Toggle()
	if len(marks.Marks.Items()) != before {
		t.Fatal("the viewer's mark went into the editor's marks")
	}
	e.MoveCursorNextLine() // "second|" .. row 1, col 6
	m.Refresh()
	// The mark is shown on its character, as the editor's last mark; the
	// region is not.
	if sel.SpansLength() != 0 {
		t.Fatalf("the region is shown: %d spans", sel.SpansLength())
	}
	if markLayer.SpansLength() != 1 {
		t.Fatalf("mark not shown: %d spans", markLayer.SpansLength())
	}
	if sp := markLayer.GetSpan(0); sp.Start != (editbuffer.RowsPos{RowIndex: 0, ColIndex: 6}) || sp.Color != theme.ColorLastMark {
		t.Fatalf("mark span %+v", sp)
	}

	m.Copy()
	got := killbuffer.KillBuffer.GetLast()
	if len(got) != 2 || string(got[0]) != "world" || string(got[1]) != "second" {
		t.Fatalf("kill buffer: %q", got)
	}
	if markLayer.SpansLength() != 1 {
		t.Fatal("the mark is gone after the copy (it stays, as in the editor)")
	}

	// The cursor before the mark: the same text, in order.
	m.Toggle() // at row 1 col 6 (moves the mark there)
	e.MoveCursorPrevLine()
	m.Refresh()
	m.Copy()
	if got := killbuffer.KillBuffer.GetLast(); len(got) != 2 || string(got[0]) != "world" || string(got[1]) != "second" {
		t.Fatalf("backwards: %q", got)
	}

	// C-SPC at the mark unsets it.
	m.Toggle() // at the cursor: moves the mark here
	m.Toggle() // at the mark: unsets it
	if markLayer.SpansLength() != 0 {
		t.Fatal("an unset mark is shown")
	}
	n := kbLen()
	e.MoveCursorForward()
	m.Copy()
	if kbLen() != n {
		t.Fatal("copied after the mark was unset")
	}
	if len(marks.Marks.Items()) != before || bufferText(e) != "hello world\nsecond row\nthird" {
		t.Fatal("marks or text changed")
	}
}

// In the minibuffer the mark is painted on its character in the color of the
// last mark, as in the editor; the text up to the cursor is not.
func TestViewerMarkDrawn(t *testing.T) {
	testGraphics(t)
	e := newTestEditor(t, t.TempDir(), "hello world\nsecond", 60, 20)
	e.mode = ModeMinibuffer
	draw(t, e)
	m := NewViewerMark(e)
	e.MoveCursorForward()
	m.Toggle() // on "e"
	for range 5 {
		e.MoveCursorForward()
		m.Refresh()
	}
	draw(t, e)
	bgAt := func(x int) (string, int32, int32, int32) {
		str, st, _ := e.screen.Get(e.editArea.X+e.lineNumberWidth+x, e.editArea.Y)
		r, g, b := st.GetBackground().RGB()
		return str, r, g, b
	}
	wr, wg, wb := theme.ColorLastMarkBackground.RGB()
	if s, r, g, b := bgAt(1); s != "e" || r != wr || g != wg || b != wb {
		t.Fatalf("mark cell %q bg %d,%d,%d", s, r, g, b)
	}
	for _, x := range []int{0, 2, 3, 4, 5} {
		if s, r, g, b := bgAt(x); r == wr && g == wg && b == wb || r == 200 && g == 200 && b == 200 {
			t.Fatalf("cell %d %q is painted (%d,%d,%d)", x, s, r, g, b)
		}
	}
	m.Toggle() // moves the mark to the cursor
	m.Toggle() // unsets it
	draw(t, e)
	if s, r, g, b := bgAt(1); r == wr && g == wg && b == wb {
		t.Fatalf("unset mark still painted on %q", s)
	}
}
