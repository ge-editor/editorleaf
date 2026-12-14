package editorleaf

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/workspace"
	"github.com/ge-editor/theme"
)

// A buffer can be made read-only by the user (EditBuffer.SetLocked), apart
// from a buffer whose file is read-only (EditBuffer.IsFileReadonly). Neither
// changes the file or its permission. The mode line shows R- / R* for a
// locked buffer and %% / %* for a read-only file (EditBuffer.StateMark).
//
//	ESC x read-only [on|off]   lock or unlock the buffer (without an argument, switch)
//	C-x C-q                    the same, without an argument
//
// The lock of a file is kept between sessions for the workspace of the pane
// (buffer/readonly_store.go): a file locked in a workspace opens locked in
// that workspace until it is unlocked there, and is editable in the others.
// The buffers are shared by the workspaces, so the lock of a buffer is set
// again from the list whenever a pane of a workspace gets the focus or
// changes its buffer (syncLocksOfWorkspace). A buffer without a file on disk
// is locked for this session only, in every workspace.
//
// Every command that changes the text asks editable first: it says in the
// echo area why the buffer cannot be edited and does nothing.

// editable reports whether the text of the buffer may be changed. When it may
// not, the reason is put in the echo area.
func (e *Editorleaf) editable() bool {
	if e.editBuffer == nil {
		return false
	}
	reason := e.editBuffer.ReadonlyReason()
	if reason == "" {
		return true
	}
	gecore.Echo.AddText(reason).WithStyle(theme.ColorEchoYellow)
	return false
}

// readOnlyCommand is the ESC x "read-only" command: it makes the buffer
// read-only (locks it) or editable again, and keeps that for the workspace of
// the pane. "on" or "off" sets it; without an argument it is switched. A
// buffer whose file is read-only cannot be made editable: the permission of
// the file is not changed.
func (e *Editorleaf) readOnlyCommand() *Command {
	cmd := &Command{
		CommandName:        "read-only",
		CommandDescription: "Make the buffer read-only or editable in this workspace (on/off; without an argument, switch). The file is not changed",
		Complete: func(input string) []string {
			return filterNames([]string{"on", "off"}, input)
		},
	}
	cmd.Run = func(ctx context.Context, args []string) (bool, error) {
		eb := e.editBuffer
		lock := !eb.IsReadonly()
		switch strings.ToLower(commandText(args, cmd.CommandName)) {
		case "":
		case "on":
			lock = true
		case "off":
			lock = false
		default:
			return true, fmt.Errorf("read-only: on or off")
		}

		name := filepath.Base(eb.GetPath())
		if name == "." || name == "" {
			name = eb.GetDispPath()
		}

		eb.SetLocked(lock)
		ws := e.lockWorkspace()
		kept, err := storeLock(ws, eb.GetPath(), lock)
		if err != nil {
			gecore.Echo.AddText("Read-only state not saved: " + err.Error()).WithStyle(theme.ColorEchoRed)
			return true, nil
		}

		where := lockWorkspaceLabel(ws)
		if lock {
			if kept {
				gecore.Echo.AddText("Read-only" + where + ": " + name)
			} else {
				gecore.Echo.AddText("Read-only: " + name + " (this session only: the buffer has no file)")
			}
			return true, nil
		}
		if eb.IsFileReadonly() {
			// The lock is off, but the file keeps the buffer read-only.
			gecore.Echo.AddText(eb.ReadonlyReason()).WithStyle(theme.ColorEchoYellow)
			return true, nil
		}
		gecore.Echo.AddText("Editable" + where + ": " + name)
		return true, nil
	}
	return cmd
}

// lockWorkspace is the workspace the locks of the pane are kept for: the
// workspace of the pane, or the current one for a pane that is not in a tree
// (yet). The zero value is the editor without a workspace.
func (e *Editorleaf) lockWorkspace() buffer.LockWorkspace {
	w := workspaceOfLeaf(e)
	if w == nil {
		w = workspace.Current()
	}
	return lockWorkspaceFrom(w)
}

func lockWorkspaceFrom(w *workspace.Workspace) buffer.LockWorkspace {
	if w == nil {
		return buffer.LockWorkspace{}
	}
	return buffer.LockWorkspace{ID: w.ID, Name: w.Name, Path: w.FilePath}
}

// openLockWorkspace gives the name and the path of the open workspace id, to
// bring the list up to date.
func openLockWorkspace(id string) (buffer.LockWorkspace, bool) {
	w := workspace.FindByID(id)
	if w == nil {
		return buffer.LockWorkspace{}, false
	}
	return lockWorkspaceFrom(w), true
}

// lockWorkspaceLabel is " in [name]" for the messages, or "".
func lockWorkspaceLabel(ws buffer.LockWorkspace) string {
	if ws.Name == "" {
		return ""
	}
	return " in [" + ws.Name + "]"
}

// storeLock keeps the lock of the file of path for the workspace ws, or
// forgets it. kept is false when it cannot be kept (no file on disk).
func storeLock(ws buffer.LockWorkspace, path string, lock bool) (kept bool, err error) {
	if !buffer.CanStoreLock(path) {
		return false, nil
	}
	if lock == buffer.IsLockedInStore(ws.ID, path) {
		return true, nil // already so: the list is not written
	}
	return true, buffer.SetLockedInStore(ws, path, lock, openLockWorkspace)
}

// syncLocksOfWorkspace gives the buffers in the panes of w the locks that w
// keeps for their files. focused is the pane that just got the focus or a
// new buffer: when its buffer becomes locked, the user is told, or the
// refusal of the first key would be the first sign of it.
func syncLocksOfWorkspace(w *workspace.Workspace, focused *Editorleaf) {
	ws := lockWorkspaceFrom(w)
	forEachEditorOfWorkspace(w, func(le *Editorleaf) {
		le.syncLock(ws, le == focused)
	})
}

// syncLock sets the lock of the buffer of e as the workspace ws keeps it. A
// buffer without a file on disk keeps the lock it has (this session only).
func (e *Editorleaf) syncLock(ws buffer.LockWorkspace, tell bool) {
	eb := e.editBuffer
	if eb == nil || !buffer.CanStoreLock(eb.GetPath()) {
		return
	}
	want := buffer.IsLockedInStore(ws.ID, eb.GetPath())
	if want == eb.IsLocked() {
		return
	}
	eb.SetLocked(want)
	if want && tell {
		gecore.Echo.AddText("Read-only" + lockWorkspaceLabel(ws) + ": " +
			filepath.Base(eb.GetPath()) + " (C-x C-q makes it editable)").WithStyle(theme.ColorEchoYellow)
	}
}
