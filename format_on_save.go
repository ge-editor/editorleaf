package editorleaf

import (
	"errors"
	"fmt"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/lang"
)

// Formatting by the language server before a save.
//
// The buffer of a mode that implements lang.LanguageServerFormatter and says
// yes (CSS, SCSS) is formatted by the language server, as ESC x lsp-format
// does, before C-x C-s writes it. The request is answered later, so the save
// waits for the answer, at most formatOnSaveTimeout. The buffer is saved as
// it is, with a note in the echo line, when:
//
//   - the server does not answer in time, or fails
//   - the buffer was edited, or the pane shows another buffer, by the time
//     the answer comes
//   - the edits of the server do not fit the text
//
// and without a note when no language server has the buffer open (not
// installed, not started yet).
//
// C-x C-s and what saves through SaveFileThen (closing a buffer with a save,
// C-x C-w) format so. save-all and the saves at quit write the buffer as it
// is: they save buffers that no pane may show, one after the other.

// formatOnSaveTimeout is how long a save waits for the language server.
var formatOnSaveTimeout = 3 * time.Second

// formatOnSavePending holds the buffers whose save waits for the language
// server. A save of one of them meanwhile does nothing. UI goroutine only.
var formatOnSavePending = map[*editbuffer.EditBuffer]bool{}

// errFormatStale: the buffer changed after the formatting was asked for, or
// the pane shows another buffer now.
var errFormatStale = errors.New("the buffer changed")

// wantsLanguageServerFormat reports whether eb is to be formatted by the
// language server before it is saved: its mode asks for it, and a language
// server has it open.
func wantsLanguageServerFormat(eb *editbuffer.EditBuffer) bool {
	m := eb.GetLangMode()
	if m == nil || *m == nil {
		return false
	}
	f, ok := (*m).(lang.LanguageServerFormatter)
	if !ok || !f.FormatOnSaveWithLanguageServer() {
		return false
	}
	if languageService == nil {
		return false
	}
	if c, ok := languageService.(LanguageServerChecker); ok && !c.HasLanguageServer(eb) {
		return false
	}
	return true
}

// formatBeforeSave formats the buffer of the pane with the language server
// when its mode asks for it (see above), then calls save with a note for the
// echo line ("" or " (not formatted: ...)" / " (formatted: N edits)"). save
// runs on the UI goroutine, once, unless a save of the buffer is waiting
// for the server already: then save is not called at all.
func (e *Editorleaf) formatBeforeSave(save func(note string)) {
	eb := e.editBuffer
	if formatOnSavePending[eb] {
		gecore.Echo.AddText("Formatting before saving: waiting for the language server")
		return
	}
	if eb.ReadonlyReason() != "" || !wantsLanguageServerFormat(eb) {
		save("") // a read-only buffer: the save says why it cannot
		return
	}

	formatOnSavePending[eb] = true
	finished := false
	finish := func(note string) {
		if finished {
			return
		}
		finished = true
		delete(formatOnSavePending, eb)
		save(note)
	}

	timer := time.AfterFunc(formatOnSaveTimeout, func() {
		dispatchUI(func() {
			finish(" (not formatted: the language server did not answer)")
		})
	})

	languageService.Format(eb, func(res FormatResult, err error) {
		if finished {
			return // saved already, after the timeout
		}
		timer.Stop()
		if err != nil {
			finish(" (not formatted: " + err.Error() + ")")
			return
		}
		if eb.ReadonlyReason() != "" {
			finish("") // made read-only meanwhile: the save says why it cannot
			return
		}
		n, err := e.applyFormat(eb, res)
		switch {
		case err != nil:
			finish(" (not formatted: " + err.Error() + ")")
		case n > 0:
			finish(fmt.Sprintf(" (formatted: %d edits)", n))
		default:
			finish("")
		}
	})
}

// applyFormat applies the edits of res to eb, which the pane must show, as
// one undo step, and puts the cursor back where it was in the formatted text.
// It returns the number of edits, and errFormatStale when the buffer is no
// longer the one the edits were made for. Everything is checked against the
// very rows the edits will be applied to before the first one is made. The
// caller checks that the buffer is editable.
func (e *Editorleaf) applyFormat(eb *editbuffer.EditBuffer, res FormatResult) (int, error) {
	if e.editBuffer != eb || eb.Version() != res.Version {
		return 0, errFormatStale
	}
	if len(res.Edits) == 0 {
		return 0, nil
	}
	edits, err := validateEdits(rowsOf(eb), res.Edits)
	if err != nil {
		return 0, err
	}

	pos := e.meta.RowsPos
	undo := eb.UndoAction
	undo.BeginGroup() // one undo step, not joined with what was typed before

	for j := len(edits) - 1; j >= 0; j-- { // bottom to top
		ed := edits[j]
		e.replaceRange(ed.Start, ed.End, ed.NewText)
	}
	undo.EndGroup() // one undo step for the whole formatting

	e.SetRowsPos(cursorAfterFormat(pos, edits))
	return len(edits), nil
}
