package editorleaf

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// Saving all the modified buffers at once (ESC x save-all, C-x s).
//
// The buffers of all the workspaces are saved (BufferSets is one list), as
// C-x C-s saves one of them (saveEditBuffer): backup, formatting, save point.
// Nothing is asked for an ordinary buffer. A question is asked, one buffer at
// a time, only where C-x C-s asks too:
//
//   - the file was changed on disk after it was read: overwrite it? (the
//     version on disk is kept by the backup)
//   - a new file whose name looks like a mistake (filename_check.go)
//
// These buffers are not saved and are listed at the end:
//
//   - read-only buffers (locked, read-only file, not readable without loss)
//   - buffers without a file name (unnamed, *stdin*): C-x C-w saves them
//
// C-g at a question stops there: the buffers after it are not saved.

// saveAllCommand is the ESC x "save-all" command.
func (e *Editorleaf) saveAllCommand() *Command {
	return &Command{
		CommandName:        "save-all",
		CommandDescription: "Save all modified buffers (asks only for files changed on disk and unusual new file names)",
		Run: func(ctx context.Context, args []string) (bool, error) {
			SaveAllBuffers()
			return true, nil
		},
	}
}

// saveAllRun is one run of SaveAllBuffers: the buffers to go through, taken
// when it starts (BufferSets changes its order whenever a buffer is used),
// and what became of them.
type saveAllRun struct {
	buffers []*editbuffer.EditBuffer
	index   int

	saved   []string
	skipped []string // "name (why)"
	failed  []string // "name: error"
}

// SaveAllBuffers saves every modified buffer that has a file (see above),
// and tells in the echo area what was saved and what was not.
func SaveAllBuffers() {
	if BufferSets == nil {
		return
	}
	run := &saveAllRun{}
	for _, bs := range *BufferSets {
		if bs.IsDirtyFlag() {
			run.buffers = append(run.buffers, bs.EditBuffer)
		}
	}
	if len(run.buffers) == 0 {
		gecore.Echo.AddText("(No modified buffers to save)")
		return
	}
	run.next()
}

// next saves the buffers from run.index on, until one needs a question or
// none is left.
func (run *saveAllRun) next() {
	for ; run.index < len(run.buffers); run.index++ {
		eb := run.buffers[run.index]
		if BufferSets.BufferSet(eb) == nil || !eb.IsDirtyFlag() {
			continue // closed or saved meanwhile (by the question of another one)
		}
		name := saveAllName(eb)

		switch {
		case eb.GetPath() == "":
			run.skipped = append(run.skipped, name+" (no file name)")
			continue
		case eb.IsReadonly():
			run.skipped = append(run.skipped, name+" (read-only)")
			continue
		}

		// The questions of C-x C-s (SaveFileThen, saveFileCheckDisk).
		var prompt string
		if eb.DiskDiffers() {
			prompt = fmt.Sprintf("%s was changed on disk after it was read. Overwrite it? ", name)
		} else if warning := newFileNameWarning(eb.GetPath()); warning != "" {
			prompt = fmt.Sprintf("%q is a new file and its name %s. Save it? ", name, warning)
		}
		if prompt == "" {
			run.save(eb)
			continue
		}

		AskAnswer(prompt, YesNo, func(a locale.Answer) {
			switch a {
			case locale.AnswerYes:
				run.save(eb)
			case locale.AnswerNo:
				run.skipped = append(run.skipped, name+" (answered n)")
			}
			run.index++
			run.next()
		})
		return // the answer goes on
	}
	run.report()
}

func (run *saveAllRun) save(eb *editbuffer.EditBuffer) {
	name := saveAllName(eb)
	if _, err := saveEditBuffer(eb); err != nil {
		run.failed = append(run.failed, name+": "+err.Error())
		return
	}
	run.saved = append(run.saved, name)
}

// report tells what the run did, in one line of the echo area.
func (run *saveAllRun) report() {
	var parts []string
	switch len(run.saved) {
	case 0:
		parts = append(parts, "No buffer saved")
	case 1:
		parts = append(parts, "Saved 1 buffer: "+run.saved[0])
	default:
		parts = append(parts, fmt.Sprintf("Saved %d buffers: %s", len(run.saved), strings.Join(run.saved, ", ")))
	}
	if len(run.skipped) > 0 {
		parts = append(parts, "not saved: "+strings.Join(run.skipped, ", "))
	}
	if len(run.failed) > 0 {
		parts = append(parts, "failed: "+strings.Join(run.failed, "; "))
	}

	style := theme.ColorEchoGreen
	switch {
	case len(run.failed) > 0:
		style = theme.ColorEchoRed
	case len(run.skipped) > 0:
		style = theme.ColorEchoYellow
	}
	gecore.Echo.AddText(strings.Join(parts, "; ")).WithStyle(style)
}

// saveAllName is the name of eb in the questions and the report: the base
// name, or the name shown for a buffer without a file. Two buffers of the
// same base name are told apart by their directory.
func saveAllName(eb *editbuffer.EditBuffer) string {
	path := eb.GetPath()
	if path == "" {
		if d := eb.GetDispPath(); d != "" {
			return d
		}
		return "unnamed"
	}
	base := filepath.Base(path)
	if BufferSets == nil {
		return base
	}
	// (The elements of BufferSets are of a type of package buffer that
	// cannot be named here.)
	for _, bs := range *BufferSets {
		if bs.EditBuffer != eb && bs.GetPath() != "" && filepath.Base(bs.GetPath()) == base {
			return filepath.Join(filepath.Base(filepath.Dir(path)), base)
		}
	}
	return base
}
