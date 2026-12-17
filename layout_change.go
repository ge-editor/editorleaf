package editorleaf

import "github.com/ge-editor/editorleaf/editbuffer"

// The layout cache (bsArray) follows the buffer through its change
// notifications, and only through them.
//
// Every modification of an EditBuffer goes through InsertRegion,
// RemoveRegion, SetRows or SetBytesArray, which emit a Change on the UI
// goroutine (undo and redo included; see editbuffer/treesitter_change.go).
// Each Editorleaf listens to the buffer it shows, so:
//
//   - every edit command, the replace, the case change, the comment toggle,
//     the edits of the language server ... keep the cache right without
//     doing anything themselves;
//   - only the panes that show the edited buffer are touched (a pane that
//     shows another file keeps its layouts);
//   - a pane that shows the buffer but was not the one edited follows too.
//
// The draw runs on its own goroutine but holds the same lock (uiMu in
// ge/main.go) as the event handling and the closures of DispatchUI, so a
// listener never runs while a frame is being drawn.

// onBufferChangeForLayout is the change listener of the layout cache. It is
// registered by InitTreesitter, together with the other per-pane listeners.
func (e *Editorleaf) onBufferChangeForLayout(c editbuffer.Change) {
	e.bsArray.applyChange(c)
	e.shiftFolds(c) // the folds of the view follow the text too (fold.go)
}

// applyChange updates the cached layouts for c.
//
// The row where a change starts always changes (text was put into it or
// taken out of it), and so may the row that was the final row (the EOF mark
// is drawn there): that is the start row of any change that touches the end
// of the buffer. Rows after the change keep their layouts and move with
// their text.
//
//	Insert: rows Start.Row+1 .. NewEnd.Row are new
//	Delete: rows Start.Row+1 .. OldEnd.Row are gone (their text was joined
//	        into Start.Row)
//	Reset : everything is new
func (b *BoundariesArray) applyChange(c editbuffer.Change) {
	switch c.Kind {
	case editbuffer.ChangeReset:
		b.ClearAll()

	case editbuffer.ChangeInsert:
		start := c.Start.RowIndex
		if c.NewEnd.RowIndex == start {
			// Inside one row: its layout is kept for a partial layout
			// (layout_reuse.go).
			b.noteRowEdit(start, c.Start.ColIndex, c.Start.ColIndex, c.NewEnd.ColIndex)
			return
		}
		b.reuse = nil
		b.ClearRow(start)
		if added := c.NewEnd.RowIndex - start; added > 0 && start+1 < len(b.rows) {
			// Only rows that are cached have to move; beyond the cache
			// there is nothing to shift.
			b.Insert(start+1, added)
		}

	case editbuffer.ChangeDelete:
		start := c.Start.RowIndex
		if c.OldEnd.RowIndex == start {
			b.noteRowEdit(start, c.Start.ColIndex, c.OldEnd.ColIndex, c.Start.ColIndex)
			return
		}
		b.reuse = nil
		b.ClearRow(start)
		if removed := c.OldEnd.RowIndex - start; removed > 0 && start+1 < len(b.rows) {
			_ = b.Delete(start+1, removed) // clipped to the cache
		}
	}
}
