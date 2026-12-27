package editorleaf

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/graphics"
	"github.com/ge-editor/gecore/screen"
)

const embedDoc = "first\n![pic](img.png)\nlast"

func TestEmbedLayoutAndDraw(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60) // 10 x 3 cells
	k, out := testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)

	if got := e.RowsLength(); got != 3 {
		t.Fatalf("rows: %d", got)
	}
	b := e.bsArray.rows[1].Embed
	if b == nil || b.cols != 10 || b.rows != 3 || b.lines != 3 || b.label != "" {
		t.Fatalf("block: %+v", b)
	}
	if n := e.bsArray.laidOutLen(1); n != 3 {
		t.Fatalf("display lines of the image row: %d", n)
	}
	s := e.screen
	lnw := e.lineNumberWidth
	// The rows: "first" on line 0, the image on lines 1..3, "last" on 4.
	if got := textAt(s, lnw, 0, 5); got != "first" {
		t.Fatalf("line 0: %q", got)
	}
	if got := textAt(s, lnw, 4, 4); got != "last" {
		t.Fatalf("line 4: %q", got)
	}
	for y := 1; y <= 3; y++ {
		for x := 0; x < 10; x++ {
			r, c, id, ok := placeholderAt(s, lnw+x, y)
			if !ok || r != y-1 || c != x {
				t.Fatalf("cell (%d,%d): row %d col %d ok %v", x, y, r, c, ok)
			}
			if k.Images() != 1 || id == 0 {
				t.Fatalf("image id %d, %d images", id, k.Images())
			}
		}
		if _, _, _, ok := placeholderAt(s, lnw+10, y); ok {
			t.Fatalf("image wider than 10 cells on line %d", y)
		}
	}
	// Line numbers: the rows of the source, not the display lines.
	nums := func(y int) string { return strings.TrimSpace(textAt(s, 0, y, lnw)) }
	if nums(0) != "1" || nums(1) != "2" || nums(2) != "" || nums(3) != "" || nums(4) != "3" {
		t.Fatalf("line numbers: %q %q %q %q %q", nums(0), nums(1), nums(2), nums(3), nums(4))
	}
	graphics.FlushFrame()
	if !strings.Contains(out.String(), "a=T,U=1,f=100") {
		t.Fatal("the image was not transmitted")
	}
	// The buffer is the text as it was.
	if got := bufferText(e); got != embedDoc {
		t.Fatalf("buffer changed: %q", got)
	}
}

func bufferText(e *Editorleaf) string {
	var rows []string
	for i := range e.RowsLength() {
		rows = append(rows, string(*e.editBuffer.Rows().Row(i)))
	}
	return strings.Join(rows, "\n")
}

func TestEmbedSourceDisplayPerView(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	a := newTestEditor(t, dir, embedDoc, 60, 20)
	b := newTestEditorOf(t, a.editBuffer, 60, 20) // the same buffer in another view
	b.SetEmbedSource(true)
	draw(t, a)
	draw(t, b)
	if a.bsArray.laidOutLen(1) != 3 || a.bsArray.rows[1].Embed == nil {
		t.Fatal("inline view: no block")
	}
	if b.bsArray.laidOutLen(1) != 1 || b.bsArray.rows[1].Embed != nil {
		t.Fatal("source view: the row should be text")
	}
	if got := textAt(b.screen, b.lineNumberWidth, 1, 15); got != "![pic](img.png)" {
		t.Fatalf("source view line 1: %q", got)
	}
	// Back to inline, and the buffer is untouched by the switches.
	version := a.editBuffer.Version()
	b.ToggleEmbedDisplay()
	draw(t, b)
	if b.bsArray.laidOutLen(1) != 3 {
		t.Fatal("inline again: no block")
	}
	if a.editBuffer.Version() != version || bufferText(a) != embedDoc || a.editBuffer.IsDirtyFlag() {
		t.Fatal("the switch changed the buffer")
	}
	if a.EmbedSource() || b.EmbedSource() {
		t.Fatal("display modes")
	}
}

func TestEmbedInitialSize(t *testing.T) {
	cases := []struct {
		name       string
		w, h       int // pixels
		width      int // pane width
		cols, rows int
		scaleIsOne bool
	}{
		// Small: its size, never larger.
		{"original size", 40, 40, 60, 4, 2, true},
		// Wider than the text area: fitted in width.
		{"fit width", 2000, 100, 60, 0, 0, false},
		// Taller than 0.84 of the RootTree (23 rows): fitted in height.
		{"fit height", 100, 4000, 60, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writePNG(t, filepath.Join(dir, "img.png"), c.w, c.h)
			testGraphics(t)
			e := newTestEditor(t, dir, embedDoc, c.width, 20)
			draw(t, e)
			b := e.bsArray.rows[1].Embed
			if b == nil {
				t.Fatal("no block")
			}
			textWidth := c.width - e.lineNumberWidth
			maxRows := int(float64(e.screen.RootRect().Height) * EmbedMaxHeightRatio)
			if b.cols > textWidth || b.rows > maxRows {
				t.Fatalf("not fitted: %dx%d in %dx%d", b.cols, b.rows, textWidth, maxRows)
			}
			if c.scaleIsOne {
				if b.scale != 1 || b.cols != c.cols || b.rows != c.rows {
					t.Fatalf("original size: scale %v, %dx%d", b.scale, b.cols, b.rows)
				}
			} else if b.scale >= 1 {
				t.Fatalf("not made smaller: scale %v", b.scale)
			}
		})
	}
}

func TestEmbedUnavailable(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	graphics.SetBackend(nil, nil) // no backend: the terminal cannot show images
	e := newTestEditor(t, dir, embedDoc+"\n![x](missing.png)", 60, 20)
	draw(t, e)
	b := e.bsArray.rows[1].Embed
	if b == nil || b.lines != 1 || b.label != "[image: img.png] (unsupported terminal)" {
		t.Fatalf("block: %+v", b)
	}
	if got := textAt(e.screen, e.lineNumberWidth, 1, len(b.label)); got != b.label {
		t.Fatalf("label drawn: %q", got)
	}
	for x := 0; x < 60; x++ {
		if _, _, _, ok := placeholderAt(e.screen, x, 1); ok {
			t.Fatal("a placeholder was drawn without a backend")
		}
	}

	testGraphics(t)
	e = newTestEditor(t, dir, embedDoc+"\n![x](missing.png)", 60, 20)
	draw(t, e)
	if b := e.bsArray.rows[3].Embed; b == nil || !strings.Contains(b.label, "missing.png") || !strings.Contains(b.label, "not found") {
		t.Fatalf("missing file: %+v", b)
	}
}

// An image that becomes text when its reference is edited, and back.
func TestEmbedFollowsEdits(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	if e.bsArray.rows[1].Embed == nil {
		t.Fatal("no block")
	}
	if err := e.ReplaceRows(1, 2, [][]byte{[]byte("x![pic](img.png)")}); err != nil {
		t.Fatal(err)
	}
	draw(t, e)
	if e.bsArray.rows[1].Embed != nil || e.bsArray.laidOutLen(1) != 1 {
		t.Fatal("an edited reference is text")
	}
	if err := e.ReplaceRows(1, 2, [][]byte{[]byte("![pic](img.png)")}); err != nil {
		t.Fatal(err)
	}
	draw(t, e)
	if e.bsArray.rows[1].Embed == nil || e.bsArray.laidOutLen(1) != 3 {
		t.Fatal("the reference is back: block")
	}
}

// Up and Down go through the display lines of the block; the source rows
// are not changed.
func TestEmbedCursorUpDown(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60) // 3 display lines
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)

	type at struct{ row, line, y int }
	where := func() at {
		return at{e.meta.RowsPos.RowIndex, e.embedLineOf(e.meta.RowsPos.RowIndex), e.meta.ScreenPos.Row}
	}
	steps := []at{{1, 0, 1}, {1, 1, 2}, {1, 2, 3}, {2, 0, 4}}
	for i, want := range steps {
		e.MoveCursorNextLine()
		draw(t, e)
		if got := where(); got != want {
			t.Fatalf("down %d: %+v, want %+v", i+1, got, want)
		}
		if want.row == 1 && e.meta.RowsPos.ColIndex != 0 {
			t.Fatalf("down %d: the cursor is not at the start of the row", i+1)
		}
	}
	back := []at{{1, 2, 3}, {1, 1, 2}, {1, 0, 1}, {0, 0, 0}}
	for i, want := range back {
		e.MoveCursorPrevLine()
		draw(t, e)
		if got := where(); got != want {
			t.Fatalf("up %d: %+v, want %+v", i+1, got, want)
		}
	}
	// The terminal's cursor is on the display line of the block.
	e.MoveCursorNextLine()
	e.MoveCursorNextLine()
	draw(t, e)
	if e.shownCursor.y != 2 || e.shownCursor.x != e.lineNumberWidth {
		t.Fatalf("cursor shown at %d,%d", e.shownCursor.x, e.shownCursor.y)
	}
	if e.RowsLength() != 3 || bufferText(e) != embedDoc {
		t.Fatal("the buffer changed")
	}
}

// The text column is kept through a block.
func TestEmbedCursorKeepsColumn(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 20) // 1 display line
	testGraphics(t)
	e := newTestEditor(t, dir, "abcdef\n![pic](img.png)\nuvwxyz", 60, 20)
	draw(t, e)
	e.MoveCursorForward()
	e.MoveCursorForward()
	e.MoveCursorForward()
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 2 || e.meta.RowsPos.ColIndex != 3 {
		t.Fatalf("after the block: %+v", e.meta.RowsPos)
	}
}

func TestEmbedHorizontalScroll(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 500, 60) // 50 x 3 cells
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	e.MoveCursorNextLine() // onto the image
	draw(t, e)

	// It fits: Left and Right do not move the cursor out of the block.
	e.MoveCursorForward()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 1 || e.bsArray.rows[1].Embed.scrollX != 0 {
		t.Fatal("Right on an image that fits")
	}

	e.EmbedZoomIn()
	e.EmbedZoomIn()
	draw(t, e)
	b := e.bsArray.rows[1].Embed
	width := e.editArea.Width - e.lineNumberWidth
	if b.cols <= width {
		t.Fatalf("zoomed image fits: %d cols in %d", b.cols, width)
	}
	// The part beyond the view is clipped.
	if _, c, _, ok := placeholderAt(e.screen, e.lineNumberWidth+width-1, 1); !ok || c != width-1 {
		t.Fatalf("last cell of the view: col %d ok %v", c, ok)
	}
	e.MoveCursorForward()
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.scrollX != EmbedScrollStep {
		t.Fatalf("scrollX %d", b.scrollX)
	}
	if _, c, _, ok := placeholderAt(e.screen, e.lineNumberWidth, 1); !ok || c != EmbedScrollStep {
		t.Fatalf("first cell after the scroll: col %d", c)
	}
	for range 100 {
		e.MoveCursorForward()
	}
	draw(t, e)
	b = e.bsArray.rows[1].Embed
	if b.scrollX != b.cols-width {
		t.Fatalf("scrolled beyond the right edge: %d of %d", b.scrollX, b.cols-width)
	}
	for range 100 {
		e.MoveCursorBackward()
	}
	draw(t, e)
	if e.bsArray.rows[1].Embed.scrollX != 0 || e.meta.RowsPos.RowIndex != 1 {
		t.Fatal("Left back to the left edge")
	}
}

func TestEmbedZoom(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	e.EmbedZoomIn() // not on an image: nothing
	if e.bsArray.rows[1].Embed.scale != 1 {
		t.Fatal("zoomed without the cursor on the image")
	}
	e.MoveCursorNextLine()
	draw(t, e)
	e.EmbedZoomIn()
	draw(t, e)
	b := e.bsArray.rows[1].Embed
	if b.scale != EmbedZoomFactor || b.cols != 13 || b.rows != 4 || e.bsArray.laidOutLen(1) != 4 {
		t.Fatalf("zoom in: %+v", b)
	}
	// The rows below follow the new number of display lines.
	if got := textAt(e.screen, e.lineNumberWidth, 5, 4); got != "last" {
		t.Fatalf("row below the image: %q", got)
	}
	e.EmbedZoomOut()
	e.EmbedZoomOut()
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.scale >= 1 || b.lines != b.rows {
		t.Fatalf("zoom out: %+v", b)
	}
	// Not made larger by itself once the scale was set (the view is narrowed).
	e.Resize(screen.Rect{Width: 30, Height: 20})
	draw(t, e)
	scale := e.bsArray.rows[1].Embed.scale
	e.EmbedZoomReset()
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.scale != 1 || scale == 1 {
		t.Fatalf("reset: %v (before %v)", b.scale, scale)
	}
}

// A user scale is kept when the view is made smaller.
func TestEmbedUserScaleIsKept(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 400, 60) // 40 cols
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	e.EmbedZoomIn()
	draw(t, e)
	cols := e.bsArray.rows[1].Embed.cols
	e.Resize(screen.Rect{Width: 30, Height: 20})
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.cols != cols {
		t.Fatalf("the user scale was changed: %d cols, was %d", b.cols, cols)
	}
}

// An image taller than the view is shown from the display line of the
// cursor: the top of the view is in the middle of the image.
func TestEmbedTallImage(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 40, 2000)
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 12) // 11 rows of text area
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	for range 4 {
		e.EmbedZoomIn()
	}
	draw(t, e)
	b := e.bsArray.rows[1].Embed
	if b.lines <= e.editArea.Height {
		t.Fatalf("image not taller than the view: %d lines", b.lines)
	}
	for range b.lines - 1 {
		e.MoveCursorNextLine()
		draw(t, e)
	}
	if e.embedLineOf(1) != b.lines-1 {
		t.Fatalf("cursor line %d of %d", e.embedLineOf(1), b.lines)
	}
	r, _, _, ok := placeholderAt(e.screen, e.lineNumberWidth, 0)
	if !ok || r == 0 {
		t.Fatalf("top of the view: image row %d ok %v", r, ok)
	}
	cy := e.shownCursor.y
	if r2, _, _, ok := placeholderAt(e.screen, e.lineNumberWidth, cy); !ok || r2 != b.lines-1 {
		t.Fatalf("cursor line shows image row %d", r2)
	}
	e.MoveCursorNextLine()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 2 {
		t.Fatal("not out of the block")
	}
}

// The scale and the scroll of an image belong to the view; a new view takes
// the last ones set.
func TestEmbedViewsAreIndependent(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	a := newTestEditor(t, dir, embedDoc, 60, 20)
	b := newTestEditorOf(t, a.editBuffer, 60, 20)
	draw(t, a)
	draw(t, b)
	a.MoveCursorNextLine()
	draw(t, a)
	a.EmbedZoomIn()
	draw(t, a)
	draw(t, b)
	if a.bsArray.rows[1].Embed.scale == b.bsArray.rows[1].Embed.scale {
		t.Fatal("the scale of a view changed another view")
	}
	c := newTestEditorOf(t, a.editBuffer, 60, 20)
	draw(t, c)
	if c.bsArray.rows[1].Embed.scale != a.bsArray.rows[1].Embed.scale {
		t.Fatal("a new view does not take the last scale set")
	}
}

func TestEmbedStatusAndInfo(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	if e.EmbedInfo() {
		t.Fatal("info on a text row")
	}
	e.MoveCursorNextLine()
	draw(t, e)
	b := e.cursorEmbed()
	if b == nil {
		t.Fatal("not on the image")
	}
	st := e.embedStatus(b)
	for _, want := range []string{`img.png "pic"`, "100x60 png", "100%", "line 1/3", "shown"} {
		if !strings.Contains(st, want) {
			t.Errorf("status %q has no %q", st, want)
		}
	}
	var shown string
	old := hoverViewer
	hoverViewer = func(text string) { shown = text }
	defer func() { hoverViewer = old }()
	if !e.EmbedInfo() {
		t.Fatal("no info on the image")
	}
	for _, want := range []string{"File:", "img.png", "Path:", dir, "Format:", "png", "100 x 60 px", "Scale:", "100%", "Shown:", "10 x 3 cells", "Scroll:", "Status:", "shown (kitty)"} {
		if !strings.Contains(shown, want) {
			t.Errorf("info has no %q:\n%s", want, shown)
		}
	}
}

// A pane that does not draw itself again keeps its images in the terminal.
func TestEmbedImagesKeptWhilePaneUnchanged(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	k, _ := testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	if len(e.shownImages) != 1 {
		t.Fatalf("shown images: %v", e.shownImages)
	}
	// Frames in which the pane keeps its cells.
	for range 3 {
		screen.BeginFrame()
		if e.Draw(context.Background()) {
			t.Fatal("canceled")
		}
		graphics.FlushFrame()
	}
	if k.Images() != 1 {
		t.Fatal("the image was dropped")
	}
}

// Closing the file deletes its images from the terminal.
func TestEmbedReleasedWithTheFile(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	k, out := testGraphics(t)
	e := newTestEditor(t, dir, embedDoc, 60, 20)
	draw(t, e)
	graphics.FlushFrame()
	if k.Images() != 1 {
		t.Fatal("no image")
	}
	out.Reset()
	releaseEmbeds(e.editBuffer)
	graphics.FlushFrame()
	if k.Images() != 0 || !strings.Contains(out.String(), "a=d,d=I") {
		t.Fatalf("not released: %d images, %q", k.Images(), out.String())
	}
}

// PageDown onto the middle of a block (it panicked: the display lines after
// the first had no byte of the row).
func TestEmbedPageMoves(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "tall.png"), 40, 2000)
	testGraphics(t)
	text := "a\nb\n![t](tall.png)\nc\nd"
	e := newTestEditor(t, dir, text, 60, 12)
	draw(t, e)
	e.MoveViewHalfForward()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 2 || e.meta.RowsPos.ColIndex != 0 {
		t.Fatalf("page down: %+v", e.meta.RowsPos)
	}
	line := e.embedLineOf(2)
	if line == 0 {
		t.Fatal("page down did not go into the block")
	}
	// Back up: over the lines of the block above the cursor, to the top.
	e.MoveViewHalfBackward()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 0 {
		t.Fatalf("page up: %+v", e.meta.RowsPos)
	}
	// Down twice: through the block to the end of the text.
	e.MoveViewHalfForward()
	draw(t, e)
	e.MoveViewHalfForward()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 4 {
		t.Fatalf("page down to the end: %+v", e.meta.RowsPos)
	}
	// Up from the end into the block: on one of its display lines.
	e.MoveViewHalfBackward()
	draw(t, e)
	if e.meta.RowsPos.RowIndex != 2 || e.embedLineOf(2) == 0 {
		t.Fatalf("page up into the block: row %d line %d", e.meta.RowsPos.RowIndex, e.embedLineOf(2))
	}
}

// Every movement, in any order, over rows of text and blocks: no panic, and
// the cursor of a block stays on one of its display lines.
func TestEmbedMovementsDoNotPanic(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	writePNG(t, filepath.Join(dir, "tall.png"), 40, 2000)
	writePNG(t, filepath.Join(dir, "wide.png"), 3000, 40)
	text := strings.Join([]string{
		"![a](img.png)", "text with some words", "![t](tall.png)", "",
		"\tindented line that is rather long and wraps around the edge of the narrow view",
		"![w](wide.png)", "![m](missing.png)", "end ![not](img.png)", "![a](img.png)",
	}, "\n")
	testGraphics(t)
	e := newTestEditor(t, dir, text, 40, 14)
	draw(t, e)
	moves := []struct {
		name string
		f    func()
	}{
		{"down", e.MoveCursorNextLine}, {"up", e.MoveCursorPrevLine},
		{"right", e.MoveCursorForward}, {"left", e.MoveCursorBackward},
		{"word right", e.MoveCursorNextWord}, {"word left", e.MoveCursorPreviousWord},
		{"end", e.MoveCursorEndOfLine}, {"home", e.MoveCursorBeginningOfLine},
		{"C-e", e.MoveCursorEndOfLogicalLine}, {"C-a", e.MoveCursorBeginningOfLogicalLine},
		{"page down", e.MoveViewHalfForward}, {"page up", e.MoveViewHalfBackward},
		{"bof", e.MoveCursorBeginningOfFile}, {"eof", e.MoveCursorEndOfFile},
		{"zoom in", e.EmbedZoomIn}, {"zoom out", e.EmbedZoomOut}, {"reset", e.EmbedZoomReset},
		{"goto 3", func() { e.MoveCursorGoToLine(3) }},
	}
	seed := uint32(12345)
	rnd := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	var trail []string
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic %v after %v", r, trail[max(0, len(trail)-15):])
		}
	}()
	for i := 0; i < 3000; i++ {
		m := moves[rnd(len(moves))]
		trail = append(trail, m.name)
		m.f()
		draw(t, e)
		if b := e.cursorEmbed(); b != nil {
			if l := e.embedLineOf(e.meta.RowsPos.RowIndex); l < 0 || l >= b.lines {
				t.Fatalf("line %d of %d after %v", l, b.lines, trail[max(0, len(trail)-15):])
			}
		}
	}
	if bufferText(e) != text {
		t.Fatal("the movements changed the buffer")
	}
}

// The width and height of an HTML <img> are the initial size: never larger
// than the image, never beyond the view; a scale set by the user wins.
func TestEmbedHTMLImageSize(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 400, 200) // 40 x 10 cells at its size
	cases := []struct {
		tag        string
		cols, rows int
	}{
		{`<img src="img.png">`, 40, 10},
		{`<img src="img.png" width="200">`, 20, 5},
		{`<img src="img.png" height="100px">`, 20, 5},
		{`<img src="img.png" width="200" height="40">`, 8, 2}, // both: the smaller scale
		{`<img src="img.png" width="800">`, 40, 10},           // not larger than its size
		{`<p align="center"><img src="img.png" width="100"></p>`, 10, 3},
	}
	for _, c := range cases {
		testGraphics(t)
		e := newTestEditor(t, dir, "x\n"+c.tag+"\ny", 60, 20)
		draw(t, e)
		b := e.bsArray.rows[1].Embed
		if b == nil || b.label != "" || b.cols != c.cols || b.rows != c.rows {
			t.Errorf("%s: %+v", c.tag, b)
		}
	}

	// A percent of the text area.
	testGraphics(t)
	e := newTestEditor(t, dir, "x\n<img src=\"img.png\" width=\"50%\">\ny", 60, 20)
	draw(t, e)
	textWidth := e.editArea.Width - e.lineNumberWidth
	if b := e.bsArray.rows[1].Embed; b == nil || b.cols != (textWidth+1)/2 && b.cols != textWidth/2 {
		t.Fatalf("50%% of %d columns: %+v", textWidth, b)
	}

	// The user's scale wins over the attributes; reset goes back to them.
	e = newTestEditor(t, dir, "x\n<img src=\"img.png\" width=\"200\">\ny", 60, 20)
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	e.EmbedZoomIn()
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.cols <= 20 {
		t.Fatalf("zoom in: %d cols", b.cols)
	}
	e.EmbedZoomReset()
	draw(t, e)
	if b := e.bsArray.rows[1].Embed; b.cols != 20 {
		t.Fatalf("reset: %d cols", b.cols)
	}
	var shown string
	old := hoverViewer
	hoverViewer = func(s string) { shown = s }
	defer func() { hoverViewer = old }()
	e.EmbedInfo()
	if !strings.Contains(shown, "width 200px, height -") {
		t.Fatalf("info:\n%s", shown)
	}
}

// Org: the inline images, and the width of "#+ATTR_ORG:" above them.
func TestEmbedOrg(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 400, 200) // 40 x 10 cells at its size
	testGraphics(t)
	text := strings.Join([]string{
		"* Pictures",
		"[[file:img.png]]",
		"#+CAPTION: smaller",
		"#+ATTR_ORG: :width 200",
		"[[./img.png]]",
		"#+ATTR_ORG: :width 0.5",
		"[[file:img.png]]",
		"[[file:img.png][with a description]]",
		"[[file:notes.org][a link to a file]]",
	}, "\n")
	e := newTestEditorNamed(t, dir, "doc.torg", text, 60, 40)
	draw(t, e)
	block := func(row int) *embedLayout { return e.bsArray.rows[row].Embed }
	if b := block(1); b == nil || b.cols != 40 || b.rows != 10 {
		t.Fatalf("[[file:img.png]]: %+v", b)
	}
	if b := block(4); b == nil || b.cols != 20 || b.rows != 5 {
		t.Fatalf("#+ATTR_ORG: :width 200: %+v", b)
	}
	textWidth := e.editArea.Width - e.lineNumberWidth
	if b := block(6); b == nil || (b.cols != textWidth/2 && b.cols != (textWidth+1)/2) {
		t.Fatalf("#+ATTR_ORG: :width 0.5 of %d: %+v", textWidth, b)
	}
	if b := block(7); b == nil || b.spec.Alt != "with a description" || b.cols != 40 {
		t.Fatalf("[[file:img.png][with a description]]: %+v", b)
	}
	if block(8) != nil || block(3) != nil || block(0) != nil {
		t.Fatal("a link to a text file, a keyword or a heading is not an image")
	}

	// The keyword is edited: the image below follows.
	if err := e.ReplaceRows(3, 4, [][]byte{[]byte("#+ATTR_ORG: :width 100")}); err != nil {
		t.Fatal(err)
	}
	draw(t, e)
	if b := block(4); b == nil || b.cols != 10 {
		t.Fatalf("after the edit of the width: %+v", b)
	}
	if err := e.ReplaceRows(3, 4, [][]byte{[]byte("not a keyword")}); err != nil {
		t.Fatal(err)
	}
	draw(t, e)
	if b := block(4); b == nil || b.cols != 40 {
		t.Fatalf("without the keyword: %+v", b)
	}
}

// The status without an alt text, and of an image that is not shown.
func TestEmbedStatusAlt(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	e := newTestEditor(t, dir, "x\n![](img.png)\n![gone](missing.png)", 60, 20)
	draw(t, e)
	e.MoveCursorNextLine()
	draw(t, e)
	if st := e.embedStatus(e.cursorEmbed()); !strings.HasPrefix(st, "[image] img.png  ") {
		t.Fatalf("no alt: %q", st)
	}
	for range 3 {
		e.MoveCursorNextLine()
		draw(t, e)
	}
	b := e.cursorEmbed()
	if b == nil || b.label == "" {
		t.Fatalf("not on the missing image: %+v", b)
	}
	if st := e.embedStatus(b); !strings.Contains(st, "not found") || !strings.HasSuffix(st, `"gone"`) {
		t.Fatalf("missing image: %q", st)
	}
}

// C-c C-o on an image opens its file with its application, not in a buffer.
func TestEmbedOpenExternally(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "img.png"), 100, 60)
	testGraphics(t)
	var opened []string
	old := openExternal
	openExternal = func(p string) error { opened = append(opened, p); return nil }
	defer func() { openExternal = old }()

	e := newTestEditor(t, dir, "x\n![pic](img.png)\n![gone](missing.png)", 60, 20)
	draw(t, e)
	e.OpenURL() // on text: no image, no URL
	if len(opened) != 0 {
		t.Fatalf("opened from text: %v", opened)
	}
	e.MoveCursorNextLine()
	draw(t, e)
	e.OpenURL()
	if len(opened) != 1 || opened[0] != filepath.Join(dir, "img.png") {
		t.Fatalf("opened: %v", opened)
	}
	for range 3 {
		e.MoveCursorNextLine()
		draw(t, e)
	}
	if !e.OpenEmbedExternally() || len(opened) != 1 {
		t.Fatalf("a missing file was opened: %v", opened)
	}
	if !IsImageFile("/a/b.JPG") || IsImageFile("/a/b.org") {
		t.Fatal("IsImageFile")
	}
}
