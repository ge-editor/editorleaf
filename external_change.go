package editorleaf

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// ---------------------------------------------------------------------------
// A file that was changed by another program
// ---------------------------------------------------------------------------

// activeEditor returns the editor of the active leaf that edits a file, or
// nil (a minibuffer, an explorer, ...).
func activeEditor() *Editorleaf {
	t := tree.GetActiveTree()
	if t == nil {
		return nil
	}
	e, ok := t.GetLeaf().(*Editorleaf)
	if !ok || e == nil || e.mode != ModeEditor || e.editBuffer == nil {
		return nil
	}
	return e
}

// ActiveFileChangedOnDisk reports whether CheckExternalChange has something
// to ask: the file of the active editor was changed or deleted by another
// program and nothing else is being asked right now. It only looks at the
// file, so it can be called often. Call it with the UI locked.
func ActiveFileChangedOnDisk() bool {
	if MinibufferManager().IsActive() {
		return false
	}
	e := activeEditor()
	return e != nil && (e.editBuffer.DeletionUntold() || e.editBuffer.ChangedOnDisk())
}

// RefreshDeletedFiles looks whether the files of the buffers are still on
// disk (editbuffer.RefreshDeleted), and reports whether one of them was
// deleted or came back since the last look: the mode lines that show it must
// be drawn again. One stat per buffer read from a file. Call it with the UI
// locked; DeletionProbes does the same with the stats made without it.
func RefreshDeletedFiles() bool {
	probes := DeletionProbes()
	probes.Stat()
	return probes.Apply()
}

// DeletionProbe is the look RefreshDeletedFiles makes at the file of one
// buffer.
type DeletionProbe struct {
	eb   *editbuffer.EditBuffer
	path string
	gone bool
}

// DeletionProbeList is the looks to make at the files of the buffers, in three
// steps: DeletionProbes and Apply with the UI locked, Stat without (it may be
// slow, on a network file system, and touches no buffer).
type DeletionProbeList []DeletionProbe

// DeletionProbes lists the files to look at. Call it with the UI locked.
func DeletionProbes() DeletionProbeList {
	if BufferSets == nil {
		return nil
	}
	var ps DeletionProbeList
	for _, bs := range *BufferSets {
		if bs == nil || bs.EditBuffer == nil {
			continue
		}
		if p := bs.EditBuffer.DeletionProbePath(); p != "" {
			ps = append(ps, DeletionProbe{eb: bs.EditBuffer, path: p})
		}
	}
	return ps
}

// Stat looks at the files. It may be called without the UI locked.
func (ps DeletionProbeList) Stat() {
	for i := range ps {
		ps[i].gone = editbuffer.FileGone(ps[i].path)
	}
}

// Apply gives the buffers what Stat found, and reports whether a mode line
// must be drawn again, as RefreshDeletedFiles does. The buffers that were
// killed meanwhile are skipped. Call it with the UI locked.
func (ps DeletionProbeList) Apply() bool {
	changed := false
	for _, p := range ps {
		if BufferSets.BufferSet(p.eb) == nil {
			continue
		}
		if p.eb.ApplyDeletionProbe(p.path, p.gone) {
			changed = true
		}
	}
	return changed
}

// CheckExternalChange tells that the file of the active editor was deleted
// by another program, or asks whether to reload it when it was changed. Call
// it on the UI goroutine, and only when nothing else owns the keys (no mode is
// active).
//
// The question is asked once for a change: whatever the answer is (also C-g),
// the file is not asked about again until it changes once more. ESC x
// reload-file reloads it later. "i" stops watching the file for this buffer
// until it is closed (EditBuffer.SetDiskWatch; the mode line shows ~- or ~*,
// ESC x disk-watch turns it on again): only the question before a save is
// left. A deletion is told once too (until the file comes back and is deleted
// again); the mode line marks it meanwhile.
func CheckExternalChange() {
	if !ActiveFileChangedOnDisk() {
		return
	}
	e := activeEditor()
	eb := e.editBuffer
	if eb.DeletionUntold() {
		tellDeleted(eb)
		return
	}
	eb.IgnoreDiskChange()

	base := filepath.Base(eb.GetPath())
	ignore := AnswerLabel(locale.AnswerIgnore)
	prompt := fmt.Sprintf("%s was changed on disk. Reload it? (%s: stop watching) ", base, ignore)
	if eb.IsDirtyFlag() {
		prompt = fmt.Sprintf("%s was changed on disk and has unsaved changes. Discard them and reload? (%s: stop watching) ", base, ignore)
	}

	// A key sequence that was started (C-x ...) must not go on after the
	// question.
	keychord.ResetAllRootNodes()

	AskAnswer(prompt, YesNoIgnore, func(a locale.Answer) {
		switch a {
		case locale.AnswerYes:
			e.ReloadFile()
		case locale.AnswerNo:
			gecore.Echo.AddText("Not reloaded: " + base + " differs from the file on disk").
				WithStyle(theme.ColorEchoYellow)
		case locale.AnswerIgnore:
			eb.SetDiskWatch(false)
			gecore.Echo.AddText("Not watching " + base + " for changes on disk (saving still checks; ESC x disk-watch to resume)").
				WithStyle(theme.ColorEchoYellow)
		}
	})
}

// tellDeleted tells in the minibuffer that the file of eb was deleted on
// disk, and waits for Enter (or C-g), so that it is not missed: the buffer
// is all that is left of the file, and closing it unmodified would lose it.
func tellDeleted(eb *editbuffer.EditBuffer) {
	eb.MarkDeletionTold()

	base := filepath.Base(eb.GetPath())
	prompt := fmt.Sprintf("%s was deleted on disk. The buffer still has its text; saving writes the file again. Press Enter: ", base)
	if eb.IsDirtyFlag() {
		prompt = fmt.Sprintf("%s was deleted on disk. The buffer still has its text and unsaved changes; saving writes the file again. Press Enter: ", base)
	}

	keychord.ResetAllRootNodes()

	mb := MinibufferManager()
	session := NewSession(prompt, func(km *keychord.RootNode, miniEditor *Editorleaf) {
		km.BindKeyEvent(func(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
			if ev.Key() == tcell.KeyEnter {
				mb.Close()
				gecore.Echo.AddText("Deleted on disk: " + eb.GetPath()).WithStyle(theme.ColorEchoYellow)
			}
			return "", keychord.DispatchExecuted // other keys wait
		})
	})
	mb.Start(session, func(result keychord.KeyDispatchTransition) {})
}

// ReloadFile replaces the content of the buffer with the file on disk. The
// unsaved changes and the undo history of the buffer are discarded. Every
// leaf that shows the buffer keeps its cursor as near as it can.
func (e *Editorleaf) ReloadFile() {
	eb := e.editBuffer
	path := eb.GetPath()
	if err := eb.Reload(); err != nil {
		gecore.Echo.AddText("Cannot reload " + path + ": " + err.Error()).WithStyle(theme.ColorEchoRed)
		return
	}

	refreshLeaves(eb)

	gecore.Echo.AddText("Reloaded " + path).WithStyle(theme.ColorEchoGreen)
	echoLoadWarnings(eb)
}

// diskWatchCommand is the ESC x "disk-watch" command: turn the watch of the
// file on disk for this buffer off or on (EditBuffer.SetDiskWatch). "on" or
// "off" sets it; without an argument it is switched.
func (e *Editorleaf) diskWatchCommand() *Command {
	cmd := &Command{
		CommandName:        "disk-watch",
		CommandDescription: "Watch the file for changes on disk (on/off; without an argument, switch)",
	}
	cmd.Run = func(ctx context.Context, args []string) (bool, error) {
		eb := e.editBuffer
		if eb.GetPath() == "" {
			gecore.Echo.AddText("The buffer has no file").WithStyle(theme.ColorEchoYellow)
			return true, nil
		}
		watch := !eb.DiskWatched()
		switch strings.ToLower(commandText(args, cmd.CommandName)) {
		case "":
		case "on":
			watch = true
		case "off":
			watch = false
		default:
			return true, fmt.Errorf("disk-watch: on or off")
		}
		eb.SetDiskWatch(watch)
		base := filepath.Base(eb.GetPath())
		if watch {
			gecore.Echo.AddText("Watching " + base + " for changes on disk")
		} else {
			gecore.Echo.AddText("Not watching " + base + " for changes on disk (saving still checks)").
				WithStyle(theme.ColorEchoYellow)
		}
		return true, nil
	}
	return cmd
}

// reloadFileCommand is the ESC x "reload-file" command: reload the file of
// the buffer from the disk, also when ge was not told that it changed.
func (e *Editorleaf) reloadFileCommand() *Command {
	cmd := &Command{
		CommandName:        "reload-file",
		CommandDescription: "Reload the file from the disk (discards unsaved changes)",
	}
	cmd.Run = func(ctx context.Context, args []string) (bool, error) {
		if e.editBuffer.GetPath() == "" {
			gecore.Echo.AddText("The buffer has no file").WithStyle(theme.ColorEchoYellow)
			return true, nil
		}
		e.ReloadFile()
		return true, nil
	}
	return cmd
}
