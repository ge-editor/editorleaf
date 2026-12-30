package editorleaf

import (
	"fmt"
	"os"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/marks"
	"github.com/ge-editor/gecore/state"
	"github.com/ge-editor/gelog"
)

// RenameFile renames the file or directory from to to on disk, and makes what
// ge keeps by the path follow: the open buffers (with their unsaved changes
// and undo history), the marks, the cursor positions, the locks, the closed
// buffers and the recent files. Without it a buffer would be saved under the
// old name again. buffers is the number of buffers that follow.
//
// The caller has checked that to does not exist. A to that an open buffer has
// (a new file that was not saved yet) is refused: two buffers would have one
// path. When the rename fails nothing is changed. Call it on the UI goroutine.
func RenameFile(from, to string) (buffers int, err error) {
	info, err := os.Lstat(from)
	if err != nil {
		return 0, err
	}
	mv := buffer.NewPathMove(from, to)
	back := buffer.NewPathMove(to, from)

	// Before the rename: the paths are resolved while they exist.
	type follow struct {
		eb *editbuffer.EditBuffer
		to string
	}
	var follows []follow
	if BufferSets != nil {
		for _, bs := range *BufferSets {
			path := bs.GetPath()
			if p, ok := mv.Map(path); ok {
				follows = append(follows, follow{bs.EditBuffer, p})
			} else if _, ok := back.Map(path); ok {
				return 0, fmt.Errorf("%s is open in a buffer", path)
			}
		}
	}
	for _, a := range marks.Marks.Items() {
		if m := toEditorMark(a); m != nil && m.ExtraData != nil {
			mv.Map(m.FilePath)
		}
	}

	if err := os.Rename(from, to); err != nil {
		return 0, err
	}

	// The stores first: the listeners of the buffers may look at them.
	if err := buffer.MoveStores(mv, info.IsDir()); err != nil {
		gelog.Error("rename file: saved states", "from", from, "to", to, "err", err)
	}
	state.MovePaths(mv.Map)
	moveClosedLists(mv)
	moveMarks(mv)
	for _, f := range follows {
		f.eb.SetRenamedPath(f.to)
	}
	return len(follows), nil
}

// moveMarks gives the marks of the renamed files their new path.
func moveMarks(mv *buffer.PathMove) {
	marks.Marks.Update(func(list []marks.Mark) ([]marks.Mark, bool) {
		changed := false
		for i, a := range list {
			m := toEditorMark(a)
			if m == nil || m.ExtraData == nil {
				continue
			}
			if to, ok := mv.Map(m.FilePath); ok {
				m.FilePath = to
				list[i] = m
				changed = true
			}
		}
		return list, changed
	})
}

// moveClosedLists is moveMarks for the closed buffers that were forgotten and
// not written yet (workspace_closed_buffers.go). The lists themselves are in
// the file, which buffer.MoveStores changes.
func moveClosedLists(mv *buffer.PathMove) {
	for w, forgotten := range closedForgotten {
		moved := make(map[string]bool, len(forgotten))
		for key := range forgotten {
			if to, ok := mv.Map(key); ok {
				key = to
			}
			moved[key] = true
		}
		closedForgotten[w] = moved
	}
}
