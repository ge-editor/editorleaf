// editorleaf/embed_layout.go
//
// The embedded contents (images) in the inline display: a row of the text
// that is a reference to an image and nothing else ("![alt](a.png)" in
// Markdown, see embed.Detector) is shown as a block of display lines with the
// image in it, instead of the text of the row.
//
// The block is the layout of the row: its RowLayout has as many Boundaries
// (display lines) as the block, D = max(S, I), S the rows of the reference
// (1) and I the rows of cells of the image. The rows of the buffer are never
// changed: the number of rows, the line numbers and the text stay as they
// are. Every boundary has all the bytes of the row (width 0).
// The cursor is at the start of the row, on the display line
// Meta.EmbedLine of the block (embed_cursor.go).
//
// In the source display (SetEmbedSource) the row is laid out as text. The
// display is a setting of the view (Editorleaf), not of the buffer.

package editorleaf

import (
	"fmt"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/graphics"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// EmbedMaxHeightRatio is the part of the height of the RootTree (the screen
// without the minibuffer and echo line) that an image takes at most when it
// is first shown: it is made smaller to fit, never larger.
var EmbedMaxHeightRatio = 0.84

// Cell size in pixels when the terminal does not give it.
const (
	fallbackCellWidth  = 10
	fallbackCellHeight = 20
)

// embedLayout is the layout of a row shown as the block of an embedded
// content (RowLayout.Embed).
type embedLayout struct {
	spec    embed.Spec
	path    string // the file of the content (absolute)
	content *embed.Content

	// The image: cols x rows cells, at scale (pixels of the image to
	// pixels of the screen), the columns from scrollX shown. Without an
	// image (it cannot be shown), label is shown instead in one line.
	cols, rows int
	scale      float64
	scrollX    int
	label      string

	lines int // display lines of the block (D)
}

// sameAs tells whether b is the layout a made again with the same inputs.
func (a *embedLayout) sameAs(b *embedLayout) bool {
	return a.path == b.path && a.content == b.content && a.spec == b.spec && a.cols == b.cols && a.rows == b.rows &&
		a.scrollX == b.scrollX && a.label == b.label && a.lines == b.lines
}

// SetEmbedSource sets the display of the embedded contents in this view:
// source (the references as text) or inline (the contents). The buffer is
// not changed.
func (e *Editorleaf) SetEmbedSource(source bool) {
	if e.embedSource == source {
		return
	}
	e.embedSource = source
	e.meta.EmbedLine = 0
	e.embedChanged()
	e.bsArray.ClearAll()
}

// EmbedSource reports whether the view shows the references as text.
func (e *Editorleaf) EmbedSource() bool { return e.embedSource }

// ToggleEmbedDisplay switches the display of the embedded contents between
// inline and source (ESC x embed-toggle).
func (e *Editorleaf) ToggleEmbedDisplay() {
	e.SetEmbedSource(!e.embedSource)
	if e.embedSource {
		gecore.Echo.AddText("Embedded contents: source")
	} else {
		gecore.Echo.AddText("Embedded contents: inline")
	}
}

// embedChanged makes the pane draw itself again (paneState).
func (e *Editorleaf) embedChanged() { e.embedGen++ }

// embedKey is what embedSpec depends on besides the row: a row that is no
// reference for one key may be one for another (embedStale).
type embedKey struct {
	source bool
	mode   Mode
	name   string
	usable bool
}

func (e *Editorleaf) embedKey() embedKey {
	k := embedKey{source: e.embedSource, mode: e.mode, usable: e.editBuffer != nil && e.meta != nil}
	if e.editBuffer != nil {
		k.name = e.modeName()
	}
	return k
}

// embedSpec returns the reference to a content that the row is, when the
// view shows the contents inline.
func (e *Editorleaf) embedSpec(row []byte) (embed.Spec, bool) {
	if e.embedSource || e.mode != ModeEditor || e.editBuffer == nil || e.meta == nil {
		return embed.Spec{}, false
	}
	d, ok := embed.LookupDetector(e.modeName())
	if !ok {
		return embed.Spec{}, false
	}
	return d(row)
}

// embedAttributes completes the size asked for spec with what the rows above
// the row rowIndex ask (Org's "#+ATTR_ORG: :width"), when the reference
// itself asks none.
func (e *Editorleaf) embedAttributes(rowIndex int, spec *embed.Spec) {
	if spec.Width.IsSet() || spec.Height.IsSet() {
		return
	}
	read, ok := embed.LookupAttributes(e.modeName())
	if !ok {
		return
	}
	rows := e.editBuffer.Rows()
	spec.Width, spec.Height = read(func(k int) ([]byte, bool) {
		i := rowIndex - k
		if i < 0 || i >= rows.Length() {
			return nil, false
		}
		return []byte(*rows.Row(i)), true
	})
}

// embedView returns the display state of the content of path in this view.
// A view that has none yet takes the one kept for the file (the last one set
// in a view of it, or saved with the file) as its own: what other views do
// later does not change it.
func (e *Editorleaf) embedView(path string) buffer.EmbedView {
	if v, ok := e.meta.EmbedViews[path]; ok {
		return v
	}
	v, _ := embedSavedView(e.editBuffer, path)
	if e.meta.EmbedViews == nil {
		e.meta.EmbedViews = map[string]buffer.EmbedView{}
	}
	e.meta.EmbedViews[path] = v
	return v
}

// cellPixelSize is the size of a cell in pixels. The terminal is asked at most
// every cellSizeInterval (it is needed for every row laid out).
func (e *Editorleaf) cellPixelSize() (w, h int) {
	cellSizeMu.Lock()
	defer cellSizeMu.Unlock()
	if t := time.Now(); t.Sub(cellSizeAt) >= cellSizeInterval || cellSizeW == 0 {
		cellSizeW, cellSizeH = fallbackCellWidth, fallbackCellHeight
		if e.screen != nil {
			if w, h, ok := e.screen.CellPixelSize(); ok && w > 0 && h > 0 {
				cellSizeW, cellSizeH = w, h
			}
		}
		cellSizeAt = t
	}
	return cellSizeW, cellSizeH
}

const cellSizeInterval = 500 * time.Millisecond

var (
	cellSizeMu           sync.Mutex
	cellSizeAt           time.Time
	cellSizeW, cellSizeH int
)

// rootHeight is the height of the RootTree: the screen without the
// minibuffer and echo line.
func (e *Editorleaf) rootHeight() int {
	if e.screen == nil {
		return e.editArea.Height
	}
	return e.screen.RootRect().Height
}

// embedInitialScale is the scale an image of pxW x pxH pixels is first shown
// at: its size, made smaller to fit in width (the text area) and in height
// (maxRows cells), never larger.
func embedInitialScale(pxW, pxH, cellW, cellH, width, maxRows int) float64 {
	s := 1.0
	if pxW <= 0 || pxH <= 0 {
		return s
	}
	if lim := float64(width*cellW) / float64(pxW); lim < s {
		s = lim
	}
	if lim := float64(maxRows*cellH) / float64(pxH); lim < s {
		s = lim
	}
	return s
}

// embedAskedScale is the scale of the size the text asks for (the width and
// height of an HTML <img>): a width of so many pixels, or percent of the text
// area (width cells); with both, the image keeps its proportions in both. It
// is not used to make an image larger than its size (embedInitialScale bounds
// it).
func embedAskedScale(spec embed.Spec, pxW, pxH, cellW, width int) (float64, bool) {
	if pxW <= 0 || pxH <= 0 {
		return 0, false
	}
	px := func(l embed.Length) float64 {
		if l.Percent {
			return l.Value / 100 * float64(width*cellW)
		}
		return l.Value
	}
	s, ok := math.Inf(1), false
	if spec.Width.IsSet() {
		s, ok = math.Min(s, px(spec.Width)/float64(pxW)), true
	}
	if spec.Height.IsSet() && !spec.Height.Percent { // a percent height has nothing to be a part of
		s, ok = math.Min(s, px(spec.Height)/float64(pxH)), true
	}
	return s, ok
}

// embedMaxScale is the largest scale an image can be shown at: its cells
// are numbered with at most graphics.MaxCells rows and columns.
func embedMaxScale(pxW, pxH, cellW, cellH int) float64 {
	m := float64(graphics.MaxCells)
	return math.Min(m*float64(cellW)/float64(pxW), m*float64(cellH)/float64(pxH))
}

// embedCells returns the cells an image of pxW x pxH pixels takes at scale.
func embedCells(pxW, pxH, cellW, cellH int, scale float64) (cols, rows int) {
	cols = int(math.Ceil(float64(pxW) * scale / float64(cellW)))
	rows = int(math.Ceil(float64(pxH) * scale / float64(cellH)))
	return min(max(cols, 1), graphics.MaxCells), min(max(rows, 1), graphics.MaxCells)
}

// embedBlock returns the layout of the row rowIndex (its text row) as the
// block of an embedded content, nil when it is not one (or the view shows the
// source).
func (e *Editorleaf) embedBlock(rowIndex int, row []byte) *embedLayout {
	spec, ok := e.embedSpec(row)
	if !ok {
		return nil
	}
	e.embedAttributes(rowIndex, &spec)
	path := embed.ResolvePath(e.editBuffer.GetPath(), spec.Target)
	b := &embedLayout{spec: spec, path: path, lines: 1}
	label := func(why string) *embedLayout {
		b.label = fmt.Sprintf("[%s: %s] (%s)", spec.Kind, spec.Target, why)
		return b
	}
	if graphics.Current() == nil {
		why := "unsupported terminal"
		if r := graphics.Unavailable(); r == "GE_GRAPHICS=off" {
			why = "images off"
		}
		return label(why)
	}
	c := embed.Load(path)
	b.content = c
	if c.Err != nil {
		return label(c.Err.Error())
	}

	cellW, cellH := e.cellPixelSize()
	width := max(e.editArea.Width-e.lineNumberWidth, 1)
	view := e.embedView(path)
	scale := view.Scale
	if scale <= 0 {
		maxRows := max(int(float64(e.rootHeight())*EmbedMaxHeightRatio), 1)
		scale = embedInitialScale(c.Width, c.Height, cellW, cellH, width, maxRows)
		if s, ok := embedAskedScale(spec, c.Width, c.Height, cellW, width); ok {
			scale = math.Min(scale, s)
		}
	}
	scale = math.Min(scale, embedMaxScale(c.Width, c.Height, cellW, cellH))
	b.scale = scale
	b.cols, b.rows = embedCells(c.Width, c.Height, cellW, cellH, scale)
	b.scrollX = min(max(view.ScrollX, 0), max(b.cols-width, 0))
	b.lines = max(1, b.rows) // D = max(S, I), S = 1
	return b
}

// layoutEmbedRow lays the row out as the block b (and draws it when isDraw),
// for drawLineWithCompute.
func (e *Editorleaf) layoutEmbedRow(startScreenY, rowIndex, cursorLogicalCY int, isDraw bool, row []byte, isFinal bool, b *embedLayout) (int, bool) {
	n := len(row) + 1 // + LF or EOF
	cells := make([]layoutCell, n)
	for p := 0; p < len(row); {
		_, size := utf8.DecodeRune(row[p:])
		cells[p] = layoutCell{size: uint8(size)}
		p += size
	}
	last := locale.NEWLINE
	if isFinal {
		last = locale.EOF
	}
	cells[len(row)] = layoutCell{size: 1, class: uint32(last)}

	// Every display line has all the bytes of the row: a movement of the
	// text that looks a display line up finds the start of the row (the
	// cursor is there on a block), never a byte beyond the row.
	bo := make([]Boundary, b.lines)
	for i := range bo {
		bo[i] = Boundary{StartLogicalRowByteIndex: 0, StopLogicalRowByteIndex: n}
	}
	e.bsArray.Set(rowIndex, bo, 0, cells, row)
	e.bsArray.rows[rowIndex].Embed = b
	if isDraw {
		return e.drawEmbedRow(startScreenY, rowIndex, cursorLogicalCY)
	}
	return b.lines, false
}

// drawEmbedRow draws the block of the row rowIndex with its first display
// line at startScreenY (above the edit area when negative), for drawLine.
func (e *Editorleaf) drawEmbedRow(startScreenY, rowIndex, cursorLogicalCY int) (int, bool) {
	b := e.bsArray.rows[rowIndex].Embed
	contentWidth := e.editArea.Width - e.lineNumberWidth
	cursorLineY := -1
	if rowIndex == e.meta.RowsPos.RowIndex {
		cursorLineY = cursorLogicalCY + startScreenY
	}

	var id graphics.ID
	var backend graphics.Backend
	if b.label == "" {
		backend = graphics.Current()
		if backend != nil {
			var err error
			id, err = backend.Acquire(graphics.Source{Key: b.content.Key, PNG: b.content.PNG}, b.cols, b.rows)
			if err != nil {
				backend = nil
				b.label = fmt.Sprintf("[%s: %s] (%v)", b.spec.Kind, b.spec.Target, err)
			} else {
				e.shownImages = append(e.shownImages, id)
			}
		}
	}

	from := max(0, -startScreenY)
	for k := from; k < b.lines; k++ {
		y := startScreenY + k
		if y >= e.editArea.Height {
			break
		}
		x := 0
		switch {
		case backend != nil && k < b.rows:
			w := min(b.cols-b.scrollX, contentWidth)
			backend.DrawRegion(e.setEmbedCell, 0, y, id, b.scrollX, k, w, 1, theme.ColorDefault)
			x = w
		case k == 0 && b.label != "":
			for _, r := range b.label {
				w := e.locale.RuneWidth(r)
				if x+w > contentWidth {
					break
				}
				e.setCellInEditArea(x, y, theme.ColorMarkContinue, r, w)
				x += w
			}
		}
		e.fillInEditArea(screen.Rect{X: x, Y: y, Width: contentWidth - x, Height: 1}, 0, theme.ColorDefault)
	}

	if e.mode != ModeMinibuffer {
		e.drawLineNumber(rowIndex, startScreenY, cursorLineY, b.lines)
	}
	return b.lines, false
}

// setEmbedCell puts a cell of an image in the text area (x, y relative to
// it, like setCellInEditArea).
func (e *Editorleaf) setEmbedCell(x, y int, primary rune, combining []rune, style tcell.Style) {
	if y < 0 || x < 0 || y >= e.editArea.Height || x >= e.editArea.Width-e.lineNumberWidth {
		return
	}
	e.screen.SetContent(x+e.editArea.X+e.lineNumberWidth, y+e.editArea.Y, primary, combining, style)
}

// embedStale tells whether the row laid out as row (its RowLayout) is not
// laid out as it should be now: it became a block, or stopped being one, or
// its block changed (the image file, the size of the view, the scale).
func (e *Editorleaf) embedStale(rowIndex int, row *RowLayout, text []byte) bool {
	// Whether a row is a reference depends on its text and on the view
	// state of embedKey only (embedSpec): a row found to be none is not
	// looked at again, which matters for a very long row, looked at for
	// each of its screen rows (a draw asks NeedsCompute for each).
	key := e.embedKey()
	if row.Embed == nil && row.plainFor != nil && *row.plainFor == key {
		return false
	}
	want := e.embedBlock(rowIndex, text)
	switch {
	case want == nil:
		if row.Embed == nil {
			row.plainFor = &key
		}
		return row.Embed != nil
	case row.Embed == nil:
		return true
	}
	return !row.Embed.sameAs(want)
}

// embedAt returns the block of the row rowIndex, nil when it is not one.
func (e *Editorleaf) embedAt(rowIndex int) *embedLayout {
	if rowIndex < 0 || rowIndex >= e.RowsLength() {
		return nil
	}
	e.bsArray.ensureLayoutComputed(rowIndex)
	if rowIndex >= len(e.bsArray.rows) {
		return nil
	}
	return e.bsArray.rows[rowIndex].Embed
}

// touchShownImages tells the backend that the images this pane drew are
// still on the screen (the pane did not draw itself again).
func (e *Editorleaf) touchShownImages() {
	if len(e.shownImages) == 0 {
		return
	}
	if b := graphics.Current(); b != nil {
		b.Touch(e.shownImages...)
	}
}
