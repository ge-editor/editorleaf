// editorleaf/conceal.go
//
// Concealing: parts of a row that are not shown (syntax.Concealer), as Org
// shows only the description of a link. The row of the cursor is shown as
// it is, so that what is edited is always seen: a row is laid out again
// when the cursor comes to it or leaves it (RowLayout.Concealed, checked by
// NeedsCompute). The concealed characters take no cell.

package editorleaf

import "github.com/ge-editor/editorleaf/syntax"

// concealRanges returns the ranges of row (the bytes of the row rowIndex)
// that are concealed: none on the cursor's row, with the concealing off,
// in the multiple cursors, outside of the editor of a pane.
func (e *Editorleaf) concealRanges(rowIndex int, row []byte) [][2]int {
	if e.concealOff || e.mode != ModeEditor || e.multi.active || e.meta == nil || e.editBuffer == nil ||
		rowIndex == e.meta.RowsPos.RowIndex {
		return nil
	}
	c, ok := syntax.LookupConcealer(e.modeName())
	if !ok {
		return nil
	}
	return c(row)
}

// concealed reports whether the byte at is in one of ranges.
func concealed(ranges [][2]int, at int) bool {
	for _, r := range ranges {
		if r[0] <= at && at < r[1] {
			return true
		}
	}
	return false
}

// SetConceal turns the concealing on or off in this editor.
func (e *Editorleaf) SetConceal(on bool) {
	if e.concealOff == !on {
		return
	}
	e.concealOff = !on
	e.bsArray.ClearAll()
}

// Concealing reports whether the concealing is on in this editor.
func (e *Editorleaf) Concealing() bool { return !e.concealOff }
