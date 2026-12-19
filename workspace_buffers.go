package editorleaf

import (
	"os"
	"slices"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
)

// The buffers are shared by all the workspaces (BufferSets is one list), but
// what a workspace goes back to when a buffer is closed must not depend on
// what the other workspaces were doing. So each workspace remembers the
// buffers that were shown in it, the most recently shown first.

// buffersOfWorkspace: the buffers shown in a workspace, the most recent first.
// Only buffers that are still open are kept (see noteBufferShown).
var buffersOfWorkspace = map[*workspace.Workspace][]*editbuffer.EditBuffer{}

// The lists must not keep what is gone: a closed workspace is forgotten with
// its list, and a killed buffer is taken out of every list (the list of a
// workspace that is not used any more would otherwise keep it).
func init() {
	workspace.OnClose(func(w *workspace.Workspace) { delete(buffersOfWorkspace, w) })
	buffer.OnRemove(forgetBufferInAllWorkspaces)
}

// forgetBufferInAllWorkspaces takes eb out of the lists of every workspace:
// it is killed.
func forgetBufferInAllWorkspaces(eb *editbuffer.EditBuffer) {
	for w, list := range buffersOfWorkspace {
		list = slices.DeleteFunc(list, func(x *editbuffer.EditBuffer) bool { return x == eb })
		if len(list) == 0 {
			delete(buffersOfWorkspace, w)
			continue
		}
		buffersOfWorkspace[w] = list
	}
}

// workspaceOfLeaf returns the workspace that has a pane showing l, or nil (the
// minibuffer, a leaf that is closed).
func workspaceOfLeaf(l tree.Leaf) *workspace.Workspace {
	return workspace.Of(tree.RootTreeOfLeaf(l))
}

// forEachEditorOfWorkspace calls fn for the editors in the panes of all the
// RootTrees of w.
func forEachEditorOfWorkspace(w *workspace.Workspace, fn func(*Editorleaf)) {
	for _, rt := range tree.RootTrees {
		if rt.Root == nil || workspace.Of(rt) != w {
			continue
		}
		rt.Root.ForEachLeaf(func(l tree.Leaf) bool {
			if le, ok := l.(*Editorleaf); ok {
				fn(le)
			}
			return true
		})
	}
}

// noteBufferShown records that the buffer of e is shown in the workspace of
// e. It is called when a pane gets the focus and when it changes its buffer.
func (e *Editorleaf) noteBufferShown() {
	if BufferSets == nil || BufferSets.BufferSet(e.editBuffer) == nil {
		return // the buffer of a minibuffer, for example
	}
	w := workspaceOfLeaf(e)
	if w == nil {
		return // not in a pane (yet)
	}
	old := buffersOfWorkspace[w]
	list := make([]*editbuffer.EditBuffer, 0, len(old)+1)
	list = append(list, e.editBuffer)
	for _, eb := range old {
		// The buffers that were closed since are forgotten here.
		if eb != e.editBuffer && BufferSets.BufferSet(eb) != nil {
			list = append(list, eb)
		}
	}
	buffersOfWorkspace[w] = list

	// It is open in w now: not a closed buffer of w (workspace_closed_buffers.go).
	forgetClosedPath(w, e.editBuffer.GetPath(), false)

	// The buffers are shared by the workspaces: the panes of w show them with
	// the locks of w (readonly.go).
	syncLocksOfWorkspace(w, e)
}

// forgetBufferInWorkspace takes eb out of what w remembers: it was closed in w.
// The closed buffers of w do not keep it either (workspace_closed_buffers.go):
// the user closed it.
func forgetBufferInWorkspace(w *workspace.Workspace, eb *editbuffer.EditBuffer) {
	if w == nil {
		return
	}
	buffersOfWorkspace[w] = slices.DeleteFunc(buffersOfWorkspace[w], func(x *editbuffer.EditBuffer) bool {
		return x == eb
	})
	forgetClosedPath(w, eb.GetPath(), true)
	if w == startupOwner {
		delete(startupBuffers, eb)
	}
}

// firstOpenBuffer returns the first of list that is not closed and is open
// (isOpen), or nil.
func firstOpenBuffer(list []*editbuffer.EditBuffer, closed *editbuffer.EditBuffer, isOpen func(*editbuffer.EditBuffer) bool) *editbuffer.EditBuffer {
	for _, eb := range list {
		if eb != closed && isOpen(eb) {
			return eb
		}
	}
	return nil
}

// bufferToGoBackTo is the buffer a pane of workspace w shows after closed is
// closed in w: the one that was shown in w most recently, then one that is
// shown in another pane of w. It is nil when there is none: the workspace has
// no other buffer, and the caller makes an "unnamed" for it. The buffers that
// only the other workspaces used are never chosen.
//
// When the workspace is not known (w == nil) the buffer that was used most
// recently in all of them is taken, which is what was done before workspaces.
func bufferToGoBackTo(w *workspace.Workspace, closed *editbuffer.EditBuffer) *editbuffer.EditBuffer {
	isOpen := func(eb *editbuffer.EditBuffer) bool { return BufferSets.BufferSet(eb) != nil }

	if w == nil {
		all := make([]*editbuffer.EditBuffer, 0, len(*BufferSets))
		for _, bs := range *BufferSets {
			all = append(all, bs.EditBuffer)
		}
		return firstOpenBuffer(all, closed, isOpen)
	}

	if eb := firstOpenBuffer(buffersOfWorkspace[w], closed, isOpen); eb != nil {
		return eb
	}
	var shown []*editbuffer.EditBuffer
	forEachEditorOfWorkspace(w, func(le *Editorleaf) {
		shown = append(shown, le.editBuffer)
	})
	return firstOpenBuffer(shown, closed, isOpen)
}

// ----------------------------------------------------------------------
// The empty "unnamed" buffer
// ----------------------------------------------------------------------

// isPristineUnnamed tells whether eb is an "unnamed" buffer that nothing was
// typed in and that has no file.
func isPristineUnnamed(eb *editbuffer.EditBuffer) bool {
	if eb == nil || eb.GetBase() != "unnamed" || eb.IsDirtyFlag() {
		return false
	}
	if _, err := os.Stat(eb.GetPath()); err == nil {
		return false // a file that is really called unnamed
	}
	rows := eb.Rows()
	return rows == nil || rows.Length() == 0 ||
		(rows.Length() == 1 && len(rows.Row(0).Bytes()) == 0)
}

// shownByAnyPane tells whether a pane of any RootTree shows eb.
func shownByAnyPane(eb *editbuffer.EditBuffer) bool {
	shown := false
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		if le, ok := l.(*Editorleaf); ok && le.editBuffer == eb {
			shown = true
			return false
		}
		return true
	})
	return shown
}

// releaseUnusedUnnamed closes eb when it is an empty "unnamed" that no pane
// shows. The last buffer is never closed: there is always one.
func releaseUnusedUnnamed(eb *editbuffer.EditBuffer) {
	if BufferSets == nil || len(*BufferSets) < 2 || BufferSets.BufferSet(eb) == nil {
		return
	}
	if !isPristineUnnamed(eb) || shownByAnyPane(eb) {
		return
	}
	BufferSets.RemoveByBufferFile(eb)
}

// ReleaseUnusedUnnamed closes the empty "unnamed" buffers that no pane shows.
// ge makes one at start up when no file is given; with "--work" the layout
// of the workspace is restored and nobody shows it any more.
func ReleaseUnusedUnnamed() {
	if BufferSets == nil {
		return
	}
	for _, bs := range slices.Clone(*BufferSets) {
		releaseUnusedUnnamed(bs.EditBuffer)
	}
}
