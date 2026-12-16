//go:build debug

package editorleaf

import (
	"bytes"
	"sync/atomic"

	"github.com/ge-editor/gelog"
)

// layoutTextReports counts the reports of checkLayoutText, which stops after
// a few: a row that is wrong stays wrong in every draw until it is laid out
// again.
var layoutTextReports atomic.Int32

// checkLayoutText reports a cached layout whose row is no longer the row of
// the buffer (RowLayout.Text is shared with the buffer): an edit changed the
// bytes of the row without the change notification that clears its layout.
// Debug builds only.
func (e *Editorleaf) checkLayoutText(rowIndex int, text []byte) {
	r := e.editBuffer.Rows().Row(rowIndex)
	if r != nil && bytes.Equal(*r, text) {
		return
	}
	if layoutTextReports.Add(1) > 10 {
		return
	}
	cur := "<no row>"
	if r != nil {
		cur = string(*r)
	}
	gelog.Error("layout: the cached row differs from the buffer (edited without a change notification?)",
		"row", rowIndex, "cached", string(text), "buffer", cur)
}
