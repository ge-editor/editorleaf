// editorleaf/embed_cursor.go
//
// The cursor on the block of an embedded content (embed_layout.go): the
// cursor is at the start of the row of the reference, on the display line
// Meta.EmbedLine of the block. Up and Down go through the display lines of
// the block like through the logical rows of a wrapped row; Left and Right
// scroll the image horizontally. The text rows keep their own movements.

package editorleaf

import (
	"fmt"
	"math"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/gecore"
)

// EmbedScrollStep is the number of cells Left and Right scroll an image.
var EmbedScrollStep = 4

// EmbedZoomFactor is what one step of embed-zoom-in multiplies the scale by
// (embed-zoom-out divides by it).
var EmbedZoomFactor = 1.25

// embedMinCells: an image is not made smaller than this, in cells (its
// larger side).
const embedMinCells = 2

// embedLineOf is the display line of the cursor in the block of the row
// rowIndex (0 when the cursor is not on that row).
func (e *Editorleaf) embedLineOf(rowIndex int) int {
	if e.meta == nil || rowIndex != e.meta.RowsPos.RowIndex || rowIndex != e.embedLineRow ||
		rowIndex >= len(e.bsArray.rows) {
		return 0
	}
	b := e.bsArray.rows[rowIndex].Embed
	if b == nil {
		return 0
	}
	return min(max(e.meta.EmbedLine, 0), b.lines-1)
}

// setEmbedLine puts the cursor on the display line line of the block of the
// row rowIndex, at the start of the row.
func (e *Editorleaf) setEmbedLine(rowIndex, line int) {
	e.meta.RowsPos.RowIndex = rowIndex
	e.meta.RowsPos.ColIndex = 0
	e.meta.EmbedLine = line
	e.embedLineRow = rowIndex
}

// OnEmbed reports whether the cursor is on an embedded content (an image),
// for the keys that do something else on text.
func (e *Editorleaf) OnEmbed() bool { return e.cursorEmbed() != nil }

// cursorEmbed returns the block the cursor is on, nil when it is on text.
func (e *Editorleaf) cursorEmbed() *embedLayout {
	if e.meta == nil || e.editBuffer == nil {
		return nil
	}
	return e.embedAt(e.meta.RowsPos.RowIndex)
}

// embedMoveVertical moves the cursor one display line down (dir 1) or up
// (-1) when the move is on, into or out of a block. It returns false when the
// move is between text rows, for the movement of the text to do it.
func (e *Editorleaf) embedMoveVertical(dir int) bool {
	row := e.meta.RowsPos.RowIndex
	y := e.meta.ScreenPos.Row
	b := e.cursorEmbed()

	var next int
	switch {
	case b != nil:
		if line := e.embedLineOf(row) + dir; line >= 0 && line < b.lines {
			e.setEmbedLine(row, line)
			e.moveCursor(0, y+dir)
			return true
		}
	case dir > 0 && e.bsArray.OnEndOfLogicalRow(row, e.meta.RowsPos.ColIndex):
	case dir < 0 && e.bsArray.GetIndexOfLogicalRow(row, e.meta.RowsPos.ColIndex) == 0:
	default:
		return false // inside a wrapped text row
	}

	if dir > 0 {
		next = e.nextVisibleRow(row)
	} else {
		next = e.prevVisibleRow(row)
	}
	nb := e.embedAt(next)
	if b == nil && nb == nil {
		return false // from text to text
	}
	if next < 0 {
		if dir > 0 {
			gecore.Echo.AddText("End of buffer")
		} else {
			gecore.Echo.AddText("Beginning of buffer")
		}
		return true
	}

	if nb != nil { // into a block
		line := 0
		if dir < 0 {
			line = nb.lines - 1
		}
		e.setEmbedLine(next, line)
		e.moveCursor(0, y+dir)
		return true
	}

	// Out of a block, into a text row: at the column kept for the vertical
	// movements.
	col := e.verticalColumn()
	e.meta.RowsPos.RowIndex = next
	logical := 0
	if dir < 0 {
		logical = e.bsArray.GetIndexOfLastLogicalRow(next)
	}
	var x int
	e.meta.RowsPos.ColIndex, x = e.getColumnIndexClosestToCursorXPosition(next, logical, col)
	e.moveCursor(x, y+dir)
	return true
}

// embedScrollHorizontal scrolls the image at the cursor by dir steps (Left,
// Right). It returns false when the cursor is not on a block.
func (e *Editorleaf) embedScrollHorizontal(dir int) bool {
	b := e.cursorEmbed()
	if b == nil {
		return false
	}
	if b.label != "" {
		return true // nothing to scroll
	}
	width := e.editArea.Width - e.lineNumberWidth
	maxX := max(b.cols-width, 0)
	if maxX == 0 {
		gecore.Echo.AddText("The image fits in the view")
		return true
	}
	x := min(max(b.scrollX+dir*EmbedScrollStep, 0), maxX)
	if x == b.scrollX {
		if dir < 0 {
			gecore.Echo.AddText("Left edge of the image")
		} else {
			gecore.Echo.AddText("Right edge of the image")
		}
		return true
	}
	v := e.embedView(b.path)
	v.ScrollX = x
	e.setEmbedView(b.path, v)
	return true
}

// setEmbedView sets the display state of the content of path in this view,
// and keeps it as the last one set for the file.
func (e *Editorleaf) setEmbedView(path string, v buffer.EmbedView) {
	if e.meta.EmbedViews == nil {
		e.meta.EmbedViews = map[string]buffer.EmbedView{}
	}
	e.meta.EmbedViews[path] = v
	setEmbedSavedView(e.editBuffer, path, v)
	e.embedChanged()
	e.bsArray.ClearRow(e.meta.RowsPos.RowIndex)
}

// imageAtCursor returns the block of an image the cursor is on (not a
// label), echoing why not.
func (e *Editorleaf) imageAtCursor() *embedLayout {
	b := e.cursorEmbed()
	if b == nil {
		gecore.Echo.AddText("No image at the cursor")
		return nil
	}
	if b.label != "" {
		gecore.Echo.AddText(b.label)
		return nil
	}
	return b
}

// EmbedZoomIn makes the image at the cursor larger (ESC x embed-zoom-in).
func (e *Editorleaf) EmbedZoomIn() { e.embedZoom(EmbedZoomFactor) }

// EmbedZoomOut makes the image at the cursor smaller (ESC x embed-zoom-out).
func (e *Editorleaf) EmbedZoomOut() { e.embedZoom(1 / EmbedZoomFactor) }

func (e *Editorleaf) embedZoom(factor float64) {
	b := e.imageAtCursor()
	if b == nil {
		return
	}
	c := b.content
	cellW, cellH := e.cellPixelSize()
	maxScale := embedMaxScale(c.Width, c.Height, cellW, cellH)
	minScale := math.Min(1, math.Max(
		float64(embedMinCells*cellW)/float64(c.Width),
		float64(embedMinCells*cellH)/float64(c.Height)))
	scale := math.Min(math.Max(b.scale*factor, minScale), maxScale)
	if math.Abs(scale-b.scale) < 1e-9 {
		if factor > 1 {
			gecore.Echo.AddText("The image cannot be made larger")
		} else {
			gecore.Echo.AddText("The image cannot be made smaller")
		}
		return
	}
	v := e.embedView(b.path)
	v.Scale = scale
	e.applyEmbedScale(b, v)
}

// EmbedZoomReset shows the image at the cursor at its initial scale again,
// not scrolled (ESC x embed-zoom-reset).
func (e *Editorleaf) EmbedZoomReset() {
	b := e.imageAtCursor()
	if b == nil {
		return
	}
	e.applyEmbedScale(b, buffer.EmbedView{})
}

// applyEmbedScale sets the view v of the image of the block b, keeping the
// cursor at the same place of the image.
func (e *Editorleaf) applyEmbedScale(b *embedLayout, v buffer.EmbedView) {
	row := e.meta.RowsPos.RowIndex
	oldLine, oldRows := e.embedLineOf(row), max(b.rows, 1)
	e.setEmbedView(b.path, v)
	nb := e.embedAt(row)
	if nb == nil {
		return
	}
	line := min(oldLine*nb.rows/oldRows, nb.lines-1)
	e.setEmbedLine(row, line)
	e.meta.ScreenPos.Col = 0
	e.meta.ScreenPos.Row += line - oldLine
}

// embedPercent writes a scale as a percentage.
func embedPercent(scale float64) string {
	return fmt.Sprintf("%d%%", int(math.Round(scale*100)))
}
