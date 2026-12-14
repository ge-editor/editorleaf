package editorleaf

import (
	"errors"

	"github.com/ge-editor/editorleaf/editbuffer"
)

// ReplaceAllBytes replaces the whole text of the buffer with data, as
// undoable edits (a delete of everything and an insert), and puts the cursor
// at the start. It is used by "ge-remote --replace-buffer-stdin".
func (e *Editorleaf) ReplaceAllBytes(data []byte) error {
	if reason := e.editBuffer.ReadonlyReason(); reason != "" {
		return errors.New(reason)
	}
	rs, err := SplitRows(data)
	if err != nil {
		return err
	}
	// The delete and the insert are one undo step.
	undo := e.editBuffer.UndoAction
	undo.BeginGroup()
	defer undo.EndGroup()

	rows := e.editBuffer.Rows()
	if n := rows.Length(); n > 0 {
		last := rows.Row(n - 1)
		end := editbuffer.RowsPos{RowIndex: n - 1, ColIndex: last.Length()}
		e.deleteRegion(editbuffer.RowsPos{}, end)
	}
	e.meta.RowsPos = editbuffer.RowsPos{}
	e.insertRows(rs, editbuffer.KindCommand)
	e.SetRowsPos(editbuffer.RowsPos{})
	return nil
}
