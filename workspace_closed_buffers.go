package editorleaf

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
	"github.com/ge-editor/gelog"
)

// The closed buffers of a workspace are the files that were open in it but
// not shown in any of its panes when it was left: ge quit, or the workspace
// was closed. The panes that are shown come back with the layout of the
// workspace; these would be lost. They are kept in closed-buffers.json
// (buffer/closed_store.go) and the buffer list (C-x C-b) shows them after the
// open buffers, to be opened again.
//
// The list of a workspace, the most recently used first, is what it had when
// it was left last, then the entries of the times before that were not used
// since. An entry goes away only when
//   - its file is opened again (it is an open buffer then; when the workspace
//     is left and it is not shown, it is a closed buffer again),
//   - the user removes it from the buffer list (Delete, or Enter on a file
//     that is gone), or
//   - the buffer of the file is closed in the workspace (C-x k).
//
// Which buffers are of a workspace: those shown in it (buffersOfWorkspace,
// noteBufferShown), and the files of the command line, which are made before
// any workspace exists and belong to the first one. A buffer that was only
// read (for an LSP rename, for example) and never shown is not kept.

var (
	// closedForgotten has the files (closedKey) that were opened in a
	// workspace, or removed from its list, since the list was written here
	// last. The list itself is not kept: it is what is in the file, which
	// the running ge share, less these (closedFilesOf).
	closedForgotten = map[*workspace.Workspace]map[string]bool{}

	// startupBuffers are the buffers made before any workspace existed (the
	// files of the command line); startupOwner is the first workspace, which
	// they belong to.
	startupBuffers = map[*editbuffer.EditBuffer]bool{}
	startupOwner   *workspace.Workspace
)

// The marks of the closed buffers in the buffer list, of the width of a
// StateMark. The second character is a blank: an open buffer always has "-"
// or "*" there (but "DD").
const (
	// StateMarkClosed: a closed buffer whose file is there.
	StateMarkClosed = editbuffer.StateMarkNone
	// StateMarkClosedReadonly: the permission of the file is read-only.
	StateMarkClosedReadonly = "% "
	// StateMarkClosedLocked: the file is locked in the workspace (C-x C-q).
	StateMarkClosedLocked = "R "
	// A file that no longer exists has editbuffer.StateMarkDeleted ("DD").
)

func init() {
	// Kept while the panes of the workspace are still there, so that what
	// they show (kept by the layout) is told apart.
	workspace.OnBeforeClose(func(w *workspace.Workspace) {
		if err := saveClosedBuffers(w); err != nil {
			gelog.Error("closed buffers: save", "workspace", w.Name, "err", err)
		}
	})
	workspace.OnClose(func(w *workspace.Workspace) {
		delete(closedForgotten, w)
		if startupOwner == w {
			startupOwner = nil
			clear(startupBuffers)
		}
	})
	workspace.OnAttach(noteBuffersOfRootTree)
	buffer.OnAppend(func(eb *editbuffer.EditBuffer) {
		if len(workspace.All()) == 0 {
			startupBuffers[eb] = true
		}
	})
	buffer.OnRemove(func(eb *editbuffer.EditBuffer) { delete(startupBuffers, eb) })
}

// noteBuffersOfRootTree records the buffers of the panes of rt in w: a
// restored layout makes its panes before the RootTree has its workspace, so
// noteBufferShown did not see them. The first workspace also takes the files
// of the command line.
//
// A new pane shows the most recently used buffer (newEditorLeaf), which is
// often one of another workspace (a new workspace or RootTree, a restored
// pane whose file is gone). Such a pane gets a new "unnamed" of w instead,
// as a pane does when its last buffer is closed (Kill): the buffers of the
// workspaces are not mixed.
func noteBuffersOfRootTree(w *workspace.Workspace, rt *tree.RootTreeStruct) {
	if w == nil || rt == nil || rt.Root == nil {
		return
	}
	if startupOwner == nil && len(startupBuffers) > 0 {
		startupOwner = w
	}
	var fresh *editbuffer.EditBuffer
	rt.Root.ForEachLeaf(func(l tree.Leaf) bool {
		le, ok := l.(*Editorleaf)
		if !ok {
			return true
		}
		if le.initialBuffer && BufferSets != nil && bufferOfOtherWorkspace(w, le.editBuffer) {
			if fresh == nil {
				var err error
				if fresh, err = BufferSets.NewUnnamed(); err != nil {
					gelog.Error("new unnamed buffer", "err", err)
					fresh = nil
				}
			}
			if fresh != nil {
				// The view taken from the other buffer goes back to it.
				if bs := BufferSets.BufferSet(le.editBuffer); bs != nil {
					bs.PushMeta(le.meta)
				}
				le.setBuffer(fresh, BufferSets.GetMeta(fresh))
			}
		}
		le.initialBuffer = false
		le.noteBufferIn(w)
		return true
	})
}

// bufferOwners gives, for each workspace, the buffers that are of it: shown
// in it (buffersOfWorkspace), shown in one of its panes, or the files of the
// command line for the first workspace.
func bufferOwners() map[*workspace.Workspace]map[*editbuffer.EditBuffer]bool {
	owners := map[*workspace.Workspace]map[*editbuffer.EditBuffer]bool{}
	for _, w := range workspace.All() {
		set := map[*editbuffer.EditBuffer]bool{}
		for _, eb := range buffersOfWorkspace[w] {
			set[eb] = true
		}
		forEachEditorOfWorkspace(w, func(le *Editorleaf) { set[le.editBuffer] = true })
		if w == startupOwner {
			for eb := range startupBuffers {
				set[eb] = true
			}
		}
		owners[w] = set
	}
	return owners
}

// bufferOfOtherWorkspace tells whether eb is of a workspace other than w.
func bufferOfOtherWorkspace(w *workspace.Workspace, eb *editbuffer.EditBuffer) bool {
	for other, set := range bufferOwners() {
		if other != w && set[eb] {
			return true
		}
	}
	return false
}

// ListedBuffer is an open buffer for the buffer list (C-x C-b), with the
// workspaces it is of (bufferOwners), in the order of workspace.All(). A
// buffer of no workspace (read for an LSP rename, for example) has none.
type ListedBuffer struct {
	EditBuffer *editbuffer.EditBuffer
	Workspaces []*workspace.Workspace
}

// ListBuffers returns all the open buffers, the most recently used first,
// with their workspaces. The buffer list picks those of its scope.
func ListBuffers() []ListedBuffer {
	if BufferSets == nil {
		return nil
	}
	owners := bufferOwners()
	all := workspace.All()
	out := make([]ListedBuffer, 0, len(*BufferSets))
	for _, bs := range *BufferSets {
		lb := ListedBuffer{EditBuffer: bs.EditBuffer}
		for _, w := range all {
			if owners[w][bs.EditBuffer] {
				lb.Workspaces = append(lb.Workspaces, w)
			}
		}
		out = append(out, lb)
	}
	return out
}

// PaneWorkspace returns the workspace of the pane of e (the current one when
// the pane has none, as for a minibuffer).
func PaneWorkspace(e *Editorleaf) *workspace.Workspace { return closedWorkspaceOf(e) }

// noteBufferIn records the buffer of e as one of w, after those that were
// shown in w more recently.
func (e *Editorleaf) noteBufferIn(w *workspace.Workspace) {
	eb := e.editBuffer
	if BufferSets == nil || BufferSets.BufferSet(eb) == nil {
		return
	}
	if !slices.Contains(buffersOfWorkspace[w], eb) {
		buffersOfWorkspace[w] = append(buffersOfWorkspace[w], eb)
	}
	forgetClosedPath(w, eb.GetPath())
}

// closedKey is the name of path in the lists: absolute, with the symbolic
// links resolved, so that a file opened through a link is the same file.
func closedKey(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// isRegularFile tells whether path is a file on disk ("unnamed", "*stdin*"
// and a new file that was never saved are not).
func isRegularFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// closedFilesOf returns the closed buffers of w: those of the file, less the
// ones forgotten here.
func closedFilesOf(w *workspace.Workspace) []string {
	if w == nil {
		return nil
	}
	files, err := buffer.LoadClosedBuffers(w.ID)
	if err != nil {
		gelog.Warn("closed buffers: load", "workspace", w.Name, "err", err)
	}
	return withoutForgotten(w, files)
}

func withoutForgotten(w *workspace.Workspace, files []string) []string {
	forgotten := closedForgotten[w]
	if len(forgotten) == 0 {
		return files
	}
	return slices.DeleteFunc(files, func(p string) bool { return forgotten[closedKey(p)] })
}

// forgetClosedPath takes path out of the list of w. It is written when w is
// left (or by RemoveClosedBuffer).
func forgetClosedPath(w *workspace.Workspace, path string) {
	if w == nil || path == "" {
		return
	}
	if closedForgotten[w] == nil {
		closedForgotten[w] = map[string]bool{}
	}
	closedForgotten[w][closedKey(path)] = true
}

// closedListOnLeave is the list of w as it is written: the buffers of w that
// are open and not shown in a pane of w (the most recently shown first), then
// inFile, the list that is in the file now, less the ones forgotten here. The
// files that are gone stay (see the top of this file).
func closedListOnLeave(w *workspace.Workspace, inFile []string) []string {
	shown := map[*editbuffer.EditBuffer]bool{}
	shownKeys := map[string]bool{}
	forEachEditorOfWorkspace(w, func(le *Editorleaf) {
		shown[le.editBuffer] = true
		if p := le.editBuffer.GetPath(); p != "" {
			shownKeys[closedKey(p)] = true
		}
	})

	var out []string
	seen := map[string]bool{}
	add := func(path string) {
		key := closedKey(path)
		if seen[key] || shownKeys[key] {
			return
		}
		seen[key] = true
		out = append(out, path)
	}
	addOpen := func(eb *editbuffer.EditBuffer) {
		if shown[eb] || BufferSets == nil || BufferSets.BufferSet(eb) == nil {
			return
		}
		if p := eb.GetPath(); isRegularFile(p) {
			add(p)
		}
	}

	for _, eb := range buffersOfWorkspace[w] {
		addOpen(eb)
	}
	if w == startupOwner && BufferSets != nil {
		for _, bs := range *BufferSets { // the most recently used first
			if startupBuffers[bs.EditBuffer] {
				addOpen(bs.EditBuffer)
			}
		}
	}
	for _, p := range withoutForgotten(w, inFile) {
		add(p)
	}
	return out
}

// saveClosedBuffers writes the lists of ws (closedListOnLeave).
func saveClosedBuffers(ws ...*workspace.Workspace) error {
	byID := make(map[string]*workspace.Workspace, len(ws))
	var stored []buffer.LockWorkspace
	for _, w := range ws {
		if w == nil || w.ID == "" {
			continue
		}
		byID[w.ID] = w
		stored = append(stored, lockWorkspaceFrom(w))
	}
	if len(stored) == 0 {
		return nil
	}
	err := buffer.EditClosedBuffers(stored, func(id string, inFile []string) []string {
		return closedListOnLeave(byID[id], inFile)
	}, openLockWorkspace)
	if err == nil {
		for _, w := range byID {
			delete(closedForgotten, w)
		}
	}
	return err
}

// SaveClosedBuffers writes the closed buffers of all the workspaces. ge calls
// it when it quits, while the panes are still there and after the files of
// the workspaces were decided.
func SaveClosedBuffers() error {
	return saveClosedBuffers(workspace.All()...)
}

// closedWorkspaceOf is the workspace whose closed buffers e lists: the
// workspace of its pane, or the current one.
func closedWorkspaceOf(e *Editorleaf) *workspace.Workspace {
	if w := workspaceOfLeaf(e); w != nil {
		return w
	}
	return workspace.Current()
}

// ListedClosed is a closed buffer for the buffer list: the file, and the
// workspace whose list it is in.
type ListedClosed struct {
	Path      string
	Workspace *workspace.Workspace
}

// ListClosedBuffers returns the closed buffers of ws, the lists one after the
// other in the order of ws (each the most recently used first), without the
// files of open (the open buffers the buffer list shows: a file open only in
// a workspace out of the scope stays, and Enter shows its buffer). A file in
// the lists of several of ws is listed once, with the first.
func ListClosedBuffers(ws []*workspace.Workspace, open []*editbuffer.EditBuffer) []ListedClosed {
	seen := map[string]bool{}
	for _, eb := range open {
		if p := eb.GetPath(); p != "" {
			seen[closedKey(p)] = true
		}
	}
	var out []ListedClosed
	for _, w := range ws {
		if w == nil {
			continue
		}
		for _, p := range closedFilesOf(w) {
			key := closedKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ListedClosed{Path: p, Workspace: w})
		}
	}
	return out
}

// RemoveClosedBuffer takes path out of the closed buffers of w, and writes
// the list at once so that it is not listed again even if ge does not quit
// normally.
func RemoveClosedBuffer(w *workspace.Workspace, path string) error {
	if w == nil {
		return nil
	}
	forgetClosedPath(w, path)
	return saveClosedBuffers(w)
}

// ClosedBufferStateMark is the mark of a closed buffer of w in the buffer
// list: StateMarkClosed, StateMarkClosedReadonly, StateMarkClosedLocked (in
// w) or editbuffer.StateMarkDeleted (the file is gone).
func ClosedBufferStateMark(w *workspace.Workspace, path string) string {
	info, err := os.Stat(path)
	switch {
	case err != nil || !info.Mode().IsRegular():
		return editbuffer.StateMarkDeleted
	case info.Mode().Perm()&0200 == 0:
		return StateMarkClosedReadonly
	}
	if w != nil && buffer.IsLockedInStore(w.ID, path) {
		return StateMarkClosedLocked
	}
	return StateMarkClosed
}

// SwitchToBuffer shows eb, an open buffer, in e (as OpenFile does for a
// path). It does nothing when e shows it already or when it is not open.
func (e *Editorleaf) SwitchToBuffer(eb *editbuffer.EditBuffer) {
	if eb == nil || eb == e.editBuffer || BufferSets == nil || BufferSets.BufferSet(eb) == nil {
		return
	}
	if bs := BufferSets.BufferSet(e.editBuffer); bs != nil {
		bs.PushMeta(e.meta)
	}
	old := e.editBuffer
	e.setBuffer(eb, BufferSets.GetMeta(eb))
	releaseUnusedUnnamed(old)
}
