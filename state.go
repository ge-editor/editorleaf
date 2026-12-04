package editorleaf

import (
	"os"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gelog"
)

// saveStateIfFile stores the view state of m (the cursor position and the
// folds) for the file of eb, for buffers backed by an existing regular file
// only (not "unnamed", "*stdin*" or a file never saved).
//
// Restoring is done by buffer.BufferSets when it creates a buffer
// (buffer/view_state.go), because package buffer cannot import editorleaf.
func saveStateIfFile(eb *editbuffer.EditBuffer, m *buffer.Meta) {
	if eb == nil || m == nil {
		return
	}
	if info, err := os.Stat(eb.GetPath()); err == nil && info.Mode().IsRegular() {
		if err := buffer.SaveState(eb, m); err != nil {
			gelog.Error("view state", "path", eb.GetPath(), "err", err)
		}
	}
}
