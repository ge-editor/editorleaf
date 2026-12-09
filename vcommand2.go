package editorleaf

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/define"
	"github.com/ge-editor/gecore/killbuffer"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
	"github.com/ge-editor/utils"
)

// --------------------
// File
// --------------------

// If the file has already been read, use that buffer
func (e *Editorleaf) OpenFile(path string) (editbuffer.Result, error) {
	// Save current Editorleaf Meta data before switching editing content.
	e.GetBuffers().BufferSet(e.editBuffer).PushMeta(e.meta)

	// Open new editing content in the editor buffer
	old := e.editBuffer
	ff, meta, result, err := BufferSets.GetFileAndMeta(path)
	e.setBuffer(ff, meta)
	if err == nil {
		// An empty "unnamed" that nobody shows any more is not kept.
		releaseUnusedUnnamed(old)
	}
	return result, err
}

func (e *Editorleaf) adjustFormattedCursorPosition() {
	rows := e.editBuffer.Rows()
	if e.meta.RowsPos.RowIndex >= rows.Length() {
		e.meta.RowsPos.RowIndex = rows.Length() - 1
	}

	row := rows.Row(e.meta.RowsPos.RowIndex)
	i := e.meta.RowsPos.ColIndex
	/* if i >= row.Length() {
		i = row.Length() - 1
	} */
	if i > row.Length() {
		i = row.Length()
	}
	for i > 0 {
		if _, _, ok := row.DecodeRune(i); ok {
			break
		}
		i--
	}
	e.meta.RowsPos.ColIndex = i
}

// SaveFile saves the buffer. When the file on disk was changed by another
// program since the buffer was read from it, it asks first (see SaveFileThen).
func (e *Editorleaf) SaveFile() {
	e.SaveFileThen(nil)
}

// SaveFileThen is SaveFile that calls done after the buffer was saved (also
// when the save failed, like the callers that went on after SaveFile). done is
// not called when the user answers n to "overwrite the changed file?": the
// caller's follow-up (closing the buffer, ...) must not run then.
//
// The question is asked in the minibuffer, so done runs after the answer.
// The old file is kept by the backup that every save makes.
//
// A new file whose name looks like a mistake ("****", see
// filename_check.go) is asked about first; done is not called when the
// answer is n.
func (e *Editorleaf) SaveFileThen(done func()) {
	path := e.editBuffer.GetPath()
	warning := newFileNameWarning(path)
	if warning == "" {
		e.saveFileCheckDisk(done)
		return
	}

	mb := MinibufferManager()
	if mb.IsActive() {
		mb.Close() // the prompt of the caller (for example "Save changes?")
	}
	base := filepath.Base(path)
	prompt := fmt.Sprintf("%q is a new file and its name %s. Save it? [y/n]: ", base, warning)
	session := NewSession(prompt, func(km *keychord.RootNode, miniEditor *Editorleaf) {
		km.BindKeyEvent(func(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
			switch ev.Str() {
			case "y", "Y":
				mb.Close()
				e.saveFileCheckDisk(done)
			case "n", "N":
				mb.Close()
				gecore.Echo.AddText(fmt.Sprintf("Not saved: %q (C-x C-w saves it under another name)", base)).
					WithStyle(theme.ColorEchoYellow)
			}
			return "", keychord.DispatchExecuted
		})
	})
	mb.Start(session, func(result keychord.KeyDispatchTransition) {})
}

// saveFileCheckDisk is SaveFileThen after the check of the name: it asks
// before overwriting a file that was changed on disk.
func (e *Editorleaf) saveFileCheckDisk(done func()) {
	eb := e.editBuffer
	if !eb.DiskDiffers() {
		e.saveFileNow()
		if done != nil {
			done()
		}
		return
	}

	mb := MinibufferManager()
	if mb.IsActive() {
		mb.Close() // the prompt of the caller (for example "Save changes?")
	}
	base := filepath.Base(eb.GetPath())
	prompt := fmt.Sprintf("%s was changed on disk after it was read. Overwrite it? [y/n]: ", base)
	session := NewSession(prompt, func(km *keychord.RootNode, miniEditor *Editorleaf) {
		km.BindKeyEvent(func(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
			switch ev.Str() {
			case "y", "Y":
				mb.Close()
				e.saveFileNow()
				if done != nil {
					done()
				}
			case "n", "N":
				mb.Close()
				gecore.Echo.AddText("Not saved: " + base + " was changed on disk (ESC x reload-file reads it)").
					WithStyle(theme.ColorEchoYellow)
			}
			return "", keychord.DispatchExecuted
		})
	})
	mb.Start(session, func(result keychord.KeyDispatchTransition) {})
}

// If the file does not exist, a backup error will occur
func (e *Editorleaf) saveFileNow() {
	backupMessage := ""
	if err := e.editBuffer.Backup(); err != nil {
		backupMessage = " (" + err.Error() + ")"
	}

	result, err := e.editBuffer.Save()
	if result&editbuffer.ResultSaved == 0 {
		gecore.Echo.AddText(err.Error() + backupMessage)
		return
	}

	if result&editbuffer.ResultFormatted != 0 {
		tree.ForEachLeafAll(func(l tree.Leaf) bool {
			ed, ok := l.(*Editorleaf)
			if !ok {
				return true
			}

			// The layouts were dropped by the change listener: the
			// formatted text came in with ChangeReset (layout_change.go).
			ed.adjustFormattedCursorPosition()

			// May need adjust cursor position if formatted content
			rowLength := ed.editBuffer.Rows().Length()
			if ed.meta.RowsPos.RowIndex >= rowLength {
				ed.meta.RowsPos.RowIndex = rowLength - 1
			}
			line := (*ed.editBuffer.Rows())[ed.meta.RowsPos.RowIndex]
			colLength := len(line)
			// if ed.meta.RowsPos.ColIndex >= colLength {
			if ed.meta.RowsPos.ColIndex > colLength {
				// cursor on newline or EOF
				ed.meta.RowsPos.ColIndex = colLength - 1
			}
			if ed.meta.RowsPos.ColIndex < 0 {
				ed.meta.RowsPos.ColIndex = 0
			}
			for ed.meta.RowsPos.ColIndex > 0 && !utf8.RuneStart(line[ed.meta.RowsPos.ColIndex]) {
				ed.meta.RowsPos.ColIndex--
			}

			return true
		})
	}

	gecore.Echo.AddText("Wrote " + e.editBuffer.GetPath() + backupMessage)

	e.editBuffer.UndoAction.SetSavePoint()
}

// If an existing file is specified, it will be overwritten
// Backup works so no data is lost, but...
func (e *Editorleaf) ChangeFilePath(path string) {
	e.editBuffer.SetPath(path)
}

func (e *Editorleaf) GetPath() string {
	return e.editBuffer.GetPath()
}

// --------------------
// Move cursor
// --------------------

// Move cursor one character forward.
func (e *Editorleaf) MoveCursorForward() {
	// On an image: scroll it to the left (embed_cursor.go).
	if e.embedScrollHorizontal(1) {
		return
	}
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row

	lines := e.editBuffer.Rows()
	line := lines.Row(e.meta.RowsPos.RowIndex)
	if line.IsColIndexAtRowEnd(e.meta.RowsPos.ColIndex) {
		if lines.IsRowIndexLastRow(e.meta.RowsPos.RowIndex) {
			gecore.Echo.AddText("End of buffer")
			return
		}
		y++
		e.meta.RowsPos.RowIndex++
		x = 0
		e.meta.RowsPos.ColIndex = 0
	} else {
		ch, size, ok := lines.Row(e.meta.RowsPos.RowIndex).DecodeRune(e.meta.RowsPos.ColIndex)
		if !ok {
			gelog.Error("error")
			panic("err")
		}
		w := e.locale.RuneWidth(ch)
		if !ok {
			gelog.Error("error")
		}
		if e.bsArray.IsEndOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex) {
			y++
			x = 0
		} else {
			x += w
		}
		e.meta.RowsPos.ColIndex += size
	}

	e.rememberColumn()
	e.moveCursor(x, y)
}

// Move cursor one character backward.
func (e *Editorleaf) MoveCursorBackward() {
	// On an image: scroll it to the right (embed_cursor.go).
	if e.embedScrollHorizontal(-1) {
		return
	}
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row

	if e.meta.RowsPos.ColIndex == 0 {
		if e.meta.RowsPos.RowIndex == 0 {
			gecore.Echo.AddText("Beginning of buffer")
			return
		}
		// previous line
		y--
		e.meta.RowsPos.RowIndex--

		// Into a block: on its last display line (embed_cursor.go).
		if b := e.embedAt(e.meta.RowsPos.RowIndex); b != nil {
			e.setEmbedLine(e.meta.RowsPos.RowIndex, b.lines-1)
			e.moveCursor(0, y)
			return
		}

		prevBs := e.bsArray.LastBoundary(e.meta.RowsPos.RowIndex)

		// on newline
		x = prevBs.LogicalRowWidth - 1
		e.meta.RowsPos.ColIndex = prevBs.StopLogicalRowByteIndex - 1
	} else {
		before := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
		ch, _, colIndex, ok := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).DecodePrevRune(e.meta.RowsPos.ColIndex)
		if !ok {
			panic("2")
		}
		w := e.locale.RuneWidth(ch)
		e.meta.RowsPos.ColIndex = colIndex
		after := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
		if !ok {
			panic("3")
		}
		// gelog.Debug("logical row", "before", before, "after", after)
		if after < before {
			y--
			x = e.bsArray.Boundary(e.meta.RowsPos.RowIndex, after).LogicalRowWidth - w
		} else {
			x -= w
		}
	}

	e.rememberColumn()
	e.moveCursor(x, y)
}

// Move cursor to next word.
func (e *Editorleaf) MoveCursorNextWord() {
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row

	lines := e.editBuffer.Rows()
	line := lines.Row(e.meta.RowsPos.RowIndex)
	if line.IsColIndexAtRowEnd(e.meta.RowsPos.ColIndex) {
		if lines.IsRowIndexLastRow(e.meta.RowsPos.RowIndex) {
			gecore.Echo.AddText("End of buffer")
			return
		}
		y++
		e.meta.RowsPos.RowIndex++
		x = 0
		e.meta.RowsPos.ColIndex = 0
	} else {

		var prevCc, cc locale.CharClass
		notUppercaseBit := ^locale.UPPERCASE
		for {
			ch, size, ok := (*lines).Row(e.meta.RowsPos.RowIndex).DecodeRune(e.meta.RowsPos.ColIndex)
			if !ok {
				gelog.Error("MoveCursorNextWord: error", "RowsPos", e.meta.RowsPos)
				return
			}

			w := e.locale.RuneWidth(ch)
			prevCc = cc
			cc = e.locale.GetCharClass(ch)
			if prevCc != 0 {
				if prevCc&locale.UPPERCASE == 0 && cc&locale.UPPERCASE > 0 {
					break
				}
				prevCc &= notUppercaseBit
				cc &= notUppercaseBit
				if prevCc != cc && cc&locale.TAB == 0 && cc&locale.SPACE == 0 && cc&locale.SYMBOL == 0 {
					break
				}
			}
			if e.bsArray.IsEndOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex) {
				y++
				x = 0
			} else {
				x += w
			}
			e.meta.RowsPos.ColIndex += size
		}
	}

	e.rememberColumn()
	e.moveCursor(x, y)
}

// Move cursor to previous word.
func (e *Editorleaf) MoveCursorPreviousWord() {
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row

	if e.meta.RowsPos.ColIndex == 0 {
		if e.meta.RowsPos.RowIndex == 0 {
			gecore.Echo.AddText("Beginning of buffer")
			return
		}

		y--
		e.meta.RowsPos.RowIndex--

		lastBs := e.bsArray.LastBoundary(e.meta.RowsPos.RowIndex)
		ch, _, colIndex, _ := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).DecodeEndRune()
		w := e.locale.RuneWidth(ch)

		// Move to the last character of the previous logical row.
		x = lastBs.LogicalRowWidth - w
		e.meta.RowsPos.ColIndex = colIndex
	} else {
		var prevCc, cc locale.CharClass
		notUppercaseBit := ^locale.UPPERCASE

		for {
			before := e.bsArray.GetIndexOfLogicalRow(
				e.meta.RowsPos.RowIndex,
				e.meta.RowsPos.ColIndex,
			)

			ch, _, colIndex, ok := e.editBuffer.Rows().Row(
				e.meta.RowsPos.RowIndex,
			).DecodePrevRune(e.meta.RowsPos.ColIndex)
			if !ok {
				break
			}

			w := e.locale.RuneWidth(ch)

			// cc is the character we just moved onto.
			// prevCc is the character which was to its right.
			prevCc = cc
			cc = e.locale.GetCharClass(ch)

			if prevCc != 0 {
				// The forward direction stops at:
				//
				//     lowercase -> UPPERCASE
				//
				// Therefore, when moving backwards, stop at the
				// corresponding boundary:
				//
				//     UPPERCASE <- lowercase
				//
				if prevCc&locale.UPPERCASE > 0 &&
					cc&locale.UPPERCASE == 0 {
					break
				}

				savePrevCC, saveCC := prevCc, cc

				prevCc &= notUppercaseBit
				cc &= notUppercaseBit

				// Same class transition rule as MoveCursorNextWord,
				// evaluated in the reverse direction.
				if prevCc != cc &&
					prevCc&locale.TAB == 0 &&
					prevCc&locale.SPACE == 0 &&
					prevCc&locale.SYMBOL == 0 {
					break
				}

				prevCc, cc = savePrevCC, saveCC
			}

			e.meta.RowsPos.ColIndex = colIndex

			after := e.bsArray.GetIndexOfLogicalRow(
				e.meta.RowsPos.RowIndex,
				e.meta.RowsPos.ColIndex,
			)

			if after < before {
				// Crossed a logical-row boundary.
				y--
				x = e.bsArray.Boundary(
					e.meta.RowsPos.RowIndex,
					after,
				).LogicalRowWidth
			} else {
				x -= w
			}
		}
	}

	e.rememberColumn()
	e.moveCursor(x, y)
}

// Move cursor to the next line.
func (e *Editorleaf) MoveCursorNextLine() {
	// On, into or out of the block of an embedded content (embed_cursor.go).
	if e.embedMoveVertical(1) {
		return
	}
	col := e.verticalColumn()
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row
	// gelog.Debug("x", x, "y", y)

	indexOfLogicalRow := 0

	if e.bsArray.OnEndOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex) { // last logical line
		next := e.nextVisibleRow(e.meta.RowsPos.RowIndex) // over folded rows
		if next < 0 {
			gecore.Echo.AddText("End of buffer")
			return
		}
		// move to next line
		e.meta.RowsPos.RowIndex = next
	} else {
		// What index number in logic line?
		// and move to next logical line
		indexOfLogicalRow = e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex) + 1
	}

	e.meta.RowsPos.ColIndex, x = e.getColumnIndexClosestToCursorXPosition(e.meta.RowsPos.RowIndex, indexOfLogicalRow, col)
	// e.meta.RowsPos.ColIndex, x = 0, 0
	// e.meta.RowsPos.ColIndex = 0

	e.moveCursor(x, y+1)
	// gelog.Debug("x", x, "y", y)
}

// Move cursor to the previous row.
func (e *Editorleaf) MoveCursorPrevLine() {
	// On, into or out of the block of an embedded content (embed_cursor.go).
	if e.embedMoveVertical(-1) {
		return
	}
	col := e.verticalColumn()
	x, y := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row

	// What index number in logical row?
	indexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)

	if indexOfLogicalRow == 0 { // first logical row
		prev := e.prevVisibleRow(e.meta.RowsPos.RowIndex) // over folded rows
		if prev < 0 {
			gecore.Echo.AddText("Beginning of buffer")
			return
		}
		// move to prev row
		e.meta.RowsPos.RowIndex = prev
		// last logical row
		indexOfLogicalRow = e.bsArray.GetIndexOfLastLogicalRow(e.meta.RowsPos.RowIndex)
	} else {
		indexOfLogicalRow--
	}

	e.meta.RowsPos.ColIndex, x = e.getColumnIndexClosestToCursorXPosition(e.meta.RowsPos.RowIndex, indexOfLogicalRow, col)

	e.moveCursor(x, y-1)
}

// Move cursor to the end of the line.
func (e *Editorleaf) MoveCursorEndOfLine() {
	if e.cursorEmbed() != nil {
		return // on a block the cursor stays at the start of the row
	}
	// The content may have been replaced (SetString) by something shorter than
	// the old cursor position; the layout cache has no entry for such a column.
	e.meta.ClampRowsPos(e.editBuffer)

	// What index number in logic row?
	indexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)

	colLength := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).Length()
	e.meta.RowsPos.ColIndex = colLength

	// cursor display position y
	lastIndexOfLogicalRow := e.bsArray.GetIndexOfLastLogicalRow(e.meta.RowsPos.RowIndex)
	e.meta.ScreenPos.Row += lastIndexOfLogicalRow - indexOfLogicalRow

	// cursor display position x
	e.meta.ScreenPos.Col = e.bsArray.Boundary(e.meta.RowsPos.RowIndex, lastIndexOfLogicalRow).LogicalRowWidth
	e.rememberColumn() // (LogicalRowWidth counts the LF and the hanging indent)
}

// Move cursor to the beginning of the line.
// Consider indentation
func (e *Editorleaf) MoveCursorBeginningOfLine() {
	if e.cursorEmbed() != nil {
		return // on a block the cursor stays at the start of the row
	}
	if e.meta.RowsPos.RowIndex == 0 && e.meta.RowsPos.ColIndex == 0 {
		gecore.Echo.AddText("Beginning of buffer")
		return
	}

	nowIndexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	rows := e.editBuffer.Rows()
	indentedIndex := 0
	indentedWidth := 0
	for indentedIndex < rows.Row(e.meta.RowsPos.RowIndex).Length() {
		ch, size, _ := rows.Row(e.meta.RowsPos.RowIndex).DecodeRune(indentedIndex)
		if ch != ' ' && ch != '\t' {
			break
		}
		w := e.locale.RuneWidth(ch)
		indentedWidth += w
		indentedIndex += size
	}
	newIndexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, indentedIndex)

	if e.meta.RowsPos.ColIndex == 0 || indentedIndex < e.meta.RowsPos.ColIndex {
		e.meta.RowsPos.ColIndex = indentedIndex
		e.meta.ScreenPos.Col = indentedWidth
	} else {
		e.meta.RowsPos.ColIndex = 0
		e.meta.ScreenPos.Col = 0
	}

	if newIndexOfLogicalRow < nowIndexOfLogicalRow {
		e.meta.ScreenPos.Row -= nowIndexOfLogicalRow - newIndexOfLogicalRow
	}

	e.rememberColumn() // (indentedWidth counts a tab as one cell)
}

// Move cursor to the end of logical the line.
// At the end of a logical line, the cursor should at the beginning of the next logical line. so I see...
func (e *Editorleaf) MoveCursorEndOfLogicalLine() {
	if e.cursorEmbed() != nil {
		return // on a block the cursor stays at the start of the row
	}
	rows := e.editBuffer.Rows()
	if e.meta.RowsPos.RowIndex < 0 || e.meta.RowsPos.RowIndex >= rows.Length() {
		return
	}
	row := rows.Row(e.meta.RowsPos.RowIndex)
	e.meta.RowsPos.ColIndex = clampColumnIndexToRow(
		*row,
		e.meta.RowsPos.ColIndex,
	)

	// What index number in logic row?
	indexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	bo := e.bsArray.Boundary(e.meta.RowsPos.RowIndex, indexOfLogicalRow)

	if indexOfLogicalRow == e.bsArray.BoundariesLen(e.meta.RowsPos.RowIndex)-1 {
		e.meta.RowsPos.ColIndex = bo.StopLogicalRowByteIndex - 1
		e.meta.ScreenPos.Col = bo.LogicalRowWidth - 1
	} else {
		// Move to the first character of the next logical row
		e.meta.RowsPos.ColIndex = bo.StopLogicalRowByteIndex
		e.meta.ScreenPos.Row++
		e.meta.ScreenPos.Col = 0
	}

	e.rememberColumn()
}

// clampColumnIndexToRow keeps a byte column within the row and moves it back
// to the start of a UTF-8 rune if it points into that rune.
func clampColumnIndexToRow(row []byte, colIndex int) int {
	if colIndex < 0 {
		return 0
	}
	if colIndex > len(row) {
		colIndex = len(row)
	}
	for colIndex > 0 &&
		colIndex < len(row) &&
		!utf8.RuneStart(row[colIndex]) {
		colIndex--
	}
	return colIndex
}

// Move cursor to the beginning of the logical row.
// Consider logical row
// Consider indentation....
func (e *Editorleaf) MoveCursorBeginningOfLogicalLine() {
	if e.cursorEmbed() != nil {
		return // on a block the cursor stays at the start of the row
	}
	if e.meta.RowsPos.RowIndex == 0 && e.meta.RowsPos.ColIndex == 0 {
		gecore.Echo.AddText("Beginning of buffer")
		return
	}

	nowIndexOfLogicalRow := e.bsArray.GetIndexOfLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	if nowIndexOfLogicalRow == 0 {
		e.MoveCursorBeginningOfLine()
		return
	}

	bo := e.bsArray.Boundary(e.meta.RowsPos.RowIndex, nowIndexOfLogicalRow)
	if e.meta.RowsPos.ColIndex == bo.StartLogicalRowByteIndex {
		if nowIndexOfLogicalRow == 1 {
			e.MoveCursorBeginningOfLine()
			return
		}

		bo := e.bsArray.Boundary(e.meta.RowsPos.RowIndex, nowIndexOfLogicalRow-1)
		e.meta.RowsPos.ColIndex = bo.StartLogicalRowByteIndex
		e.meta.ScreenPos.Row--
		e.meta.ScreenPos.Col = 0
		e.meta.PrevScreenPos.Col = 0 // (was not saved here)
		return
	}
	e.meta.RowsPos.ColIndex = bo.StartLogicalRowByteIndex
	e.meta.ScreenPos.Col = 0
	e.meta.PrevScreenPos.Col = 0
}

func (e *Editorleaf) MoveCursorBeginningOfFile() {
	e.meta.RowsPos.RowIndex = 0
	e.meta.RowsPos.ColIndex = 0
	e.meta.ScreenPos.Row = 0
	e.meta.ScreenPos.Col = 0
	e.meta.PrevScreenPos.Col = 0 // (was not saved here)
}

// moveCursorToEndOfContent puts the cursor at the end of the last row without
// looking at where the cursor was. Use it after SetRows replaced the content:
// the old cursor position can lie beyond the new text, and the boundary lookups
// of the ordinary movement commands (MoveCursorEndOfLine, ...Logical...) index
// the new layout with it and panic.
func (e *Editorleaf) moveCursorToEndOfContent() {
	last := e.editBuffer.Rows().Length() - 1
	if last < 0 {
		return
	}

	// Start at the beginning of the last row ...
	screenRow := 0
	for r := 0; r < last; r++ {
		screenRow += e.bsArray.GetIndexOfLastLogicalRow(r) + 1
	}
	e.meta.RowsPos = editbuffer.RowsPos{RowIndex: last, ColIndex: 0}
	e.meta.ScreenPos.Row = screenRow
	e.meta.ScreenPos.Col = 0
	e.meta.PrevScreenPos.Col = 0

	// ... and use the ordinary end-of-line movement from there.
	e.MoveCursorEndOfLine()
}

func (e *Editorleaf) MoveCursorEndOfFile() {
	e.meta.RowsPos.RowIndex = e.editBuffer.Rows().Length() - 1
	lastBs := e.bsArray.LastBoundary(e.meta.RowsPos.RowIndex)
	e.meta.RowsPos.ColIndex = lastBs.StopLogicalRowByteIndex - 1 // left of the LF or EOF
	e.meta.ScreenPos.Col = lastBs.LogicalRowWidth - 1            // left of the LF or EOF
	e.meta.ScreenPos.Row = e.editArea.Height - e.verticalThreshold

	e.rememberColumn() // (LogicalRowWidth counts the hanging indent)
}

// Move view 'n' lines forward only if it's possible.
func (e *Editorleaf) MoveViewHalfForward() {
	col := e.verticalColumn()
	n := e.screen.Height / 2

	logicalRowIndex := e.bsArray.GetIndexOfLogicalRow(
		e.meta.RowsPos.RowIndex,
		e.meta.RowsPos.ColIndex,
	)

	rowIndex := e.meta.RowsPos.RowIndex
	rowLength := e.bsArray.BoundariesLen(rowIndex)

	// Current position itself is not a distance to move.
	remaining := rowLength - logicalRowIndex - 1

	// The target is still in the current physical row.
	if n <= remaining {
		logicalRowIndex += n
	} else {
		// Move to the next physical row.
		n -= remaining + 1

		// The rows hidden by folds are gone over.
		if next := e.nextVisibleRow(rowIndex); next < 0 {
			logicalRowIndex = rowLength - 1
		} else {
			rowIndex = next

			for {
				rowLength = e.bsArray.BoundariesLen(rowIndex)

				if n < rowLength {
					logicalRowIndex = n
					break
				}

				n -= rowLength

				next := e.nextVisibleRow(rowIndex)
				if next < 0 {
					logicalRowIndex = rowLength - 1
					break
				}

				rowIndex = next
			}
		}
	}

	e.meta.RowsPos.RowIndex = rowIndex
	if e.embedAt(rowIndex) != nil { // on a display line of a block
		e.setEmbedLine(rowIndex, logicalRowIndex)
		return
	}

	e.meta.RowsPos.ColIndex, _ =
		e.getColumnIndexClosestToCursorXPosition(
			e.meta.RowsPos.RowIndex,
			logicalRowIndex,
			col,
		)
}

// Move view 'n' lines backward only if it's possible.
func (e *Editorleaf) MoveViewHalfBackward() {
	col := e.verticalColumn()
	n := e.screen.Height / 2

	logicalRowIndex := e.bsArray.GetIndexOfLogicalRow(
		e.meta.RowsPos.RowIndex,
		e.meta.RowsPos.ColIndex,
	)

	rowIndex := e.meta.RowsPos.RowIndex

	// The target is still in the current physical row.
	if n <= logicalRowIndex {
		logicalRowIndex -= n
	} else {
		// Move to the previous physical row.
		n -= logicalRowIndex + 1

		// The rows hidden by folds are gone over.
		if prev := e.prevVisibleRow(rowIndex); prev < 0 {
			logicalRowIndex = 0
		} else {
			rowIndex = prev

			for {
				rowLength := e.bsArray.BoundariesLen(rowIndex)

				if n < rowLength {
					logicalRowIndex = rowLength - n - 1
					break
				}

				n -= rowLength

				prev := e.prevVisibleRow(rowIndex)
				if prev < 0 {
					logicalRowIndex = 0
					break
				}

				rowIndex = prev
			}
		}
	}

	e.meta.RowsPos.RowIndex = rowIndex
	if e.embedAt(rowIndex) != nil { // on a display line of a block
		e.setEmbedLine(rowIndex, logicalRowIndex)
		return
	}

	e.meta.RowsPos.ColIndex, _ =
		e.getColumnIndexClosestToCursorXPosition(
			e.meta.RowsPos.RowIndex,
			logicalRowIndex,
			col,
		)
}

func (e *Editorleaf) MoveCursorGoToLine(lineNumber int) {
	if lineNumber < 1 || lineNumber > e.editBuffer.Rows().Length() {
		return
	}
	e.meta.RowsPos.RowIndex = lineNumber - 1
	e.meta.ScreenPos.Row = (e.screen.Height - 1) / 2
	e.meta.RowsPos.ColIndex = 0
	e.meta.PrevScreenPos.Col = 0
}

// --------------------
// Edit
// --------------------

func (e *Editorleaf) InsertTab() {
	before := e.bsArray.GetIndexOfLastLogicalRow(e.meta.RowsPos.RowIndex)

	w := utils.TabWidth(e.meta.ScreenPos.Col, e.editBuffer.GetTabWidth())
	// A tab is typed like a character: it is in the undo step of the
	// text typed around it.
	if (*e.editBuffer.GetLangMode()).GetSoftTab() {
		e.insertBytes(bytes.Repeat([]byte{' '}, w), editbuffer.KindTypeChar)
	} else {
		e.insertBytes([]byte{'\t'}, editbuffer.KindTypeChar)
	}

	after := e.bsArray.GetIndexOfLastLogicalRow(e.meta.RowsPos.RowIndex)

	increaseY := after - before
	e.meta.ScreenPos.Row += increaseY

	// e.meta.PrevCx を更新できていない
}

func (e *Editorleaf) DeleteRuneBackward() {
	start := e.meta.RowsPos
	stop := e.meta.RowsPos

	if e.meta.RowsPos.ColIndex == 0 {
		if e.meta.RowsPos.RowIndex == 0 {
			gecore.Echo.AddText("Beginning of buffer")
			return
		}
		// join to prev row
		_, size, colIndex, _ := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex - 1).DecodeEndRune()
		start.RowIndex--
		start.ColIndex = colIndex + size
	} else {
		_, _, prevRuneColIndex, _ := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).DecodePrevRune(e.meta.RowsPos.ColIndex)
		start.ColIndex = prevRuneColIndex
	}

	removed := e.editBuffer.RemoveRegion(start, stop)
	if removed == nil {
		return
	}

	e.meta.RowsPos = start

	e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{
		Class:  editbuffer.DELETE_BACKWARD,
		Kind:   editbuffer.KindBackspace, // consecutive ones are one undo step
		Before: stop,
		After:  start,
		Data:   removed,
	}, true)
	e.syncCursorAndBufferForEdit(DELETE, start, stop)
	e.rememberColumn() // (it was the byte index)
}

// If at the EOL, move contents of the next line to the end of the current line,
// erasing the next line after that. Otherwise, delete one character under the
// cursor.
//
// Consecutive ones are one undo step.
func (e *Editorleaf) DeleteRune() {
	e.deleteRune(editbuffer.KindDeleteChar)
}

// deleteRune is DeleteRune; kind is the kind of the edit for undo (C-k at the
// end of a line deletes the line end as a command of its own).
func (e *Editorleaf) deleteRune(kind editbuffer.EditKind) {
	start := e.meta.RowsPos
	stop := e.meta.RowsPos

	if e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).IsColIndexAtRowEnd(e.meta.RowsPos.ColIndex) {
		stop.RowIndex++
		stop.ColIndex = 0
	} else {
		_, size, _ := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).DecodeRune(e.meta.RowsPos.ColIndex)
		stop.ColIndex += size
	}

	removed := e.editBuffer.RemoveRegion(start, stop)
	if removed == nil {
		return
	}

	e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{Class: editbuffer.DELETE, Kind: kind, Before: start, After: start, Data: removed}, true)
	e.syncCursorAndBufferForEdit(DELETE, stop, start)
	e.rememberColumn() // (it was the byte index)
}

func (e *Editorleaf) Autoindent() {
	line := e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex)
	indent := make([]byte, 0, line.Length())
	indent = append(indent, '\n')
	for i := 0; i < line.Length(); {
		ch, size, ok := line.DecodeRune(i)
		if !ok {
			panic("Autoindent")
		}
		if ch == ' ' || ch == '\t' {
			indent = append(indent, utils.RuneToBytes(ch)...)
			i += size
			continue
		}
		break
	}
	e.meta.ScreenPos.Row++

	// A line break is an undo step of its own (KindCommand): it is not
	// joined with the text typed before or after it.
	e.insertBytes(indent, editbuffer.KindCommand)
}

// unix-line-discard
// backward-kill-line
func (e *Editorleaf) BackwardKillLine() {
	if e.meta.RowsPos.ColIndex == 0 {
		e.DeleteRuneBackward()
		return
	}

	start := editbuffer.RowsPos{
		RowIndex: e.meta.RowsPos.RowIndex,
		ColIndex: 0,
	}

	before := e.meta.RowsPos

	removed := e.editBuffer.RemoveRegion(start, e.meta.RowsPos)
	if removed == nil {
		gelog.Debug("BackwardKillLine: RemoveRegion returned nil")
		return
	}

	e.syncCursorAndBufferForEdit(DELETE, start, e.meta.RowsPos)

	e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{
		Class:  editbuffer.DELETE_BACKWARD,
		Before: before,
		After:  start,
		Data:   removed,
	}, true)

	e.meta.RowsPos = start
	e.meta.PrevScreenPos.Col = 0
}

// Kill line:
// If not at the EOL, remove contents of the current line from the cursor to the end.
// Otherwise behave like 'delete'.
// 行を削除します:
// EOL でない場合は、カーソルから末尾までの現在の行の内容を削除します。
// それ以外の場合は、「delete」のように動作します。
func (e *Editorleaf) KillLine() {
	lines := e.editBuffer.Rows()
	line := lines.Row(e.meta.RowsPos.RowIndex)
	if line.IsColIndexAtRowEnd(e.meta.RowsPos.ColIndex) {
		if lines.IsRowIndexLastRow(e.meta.RowsPos.RowIndex) {
			gecore.Echo.AddText("End of buffer")
			return
		}
		// delete newline; a step of its own, as every C-k (as Emacs)
		e.deleteRune(editbuffer.KindCommand)
		return
	}

	stop := e.meta.RowsPos
	stop.ColIndex = lines.Row(e.meta.RowsPos.RowIndex).Length()
	removed := e.editBuffer.RemoveRegion(e.meta.RowsPos, stop)
	if removed == nil {
		return
	}

	e.syncCursorAndBufferForEdit(DELETE, e.meta.RowsPos, stop)
	e.rememberColumn() // (it was the byte index)
	e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{
		Class:  editbuffer.DELETE,
		Before: e.meta.RowsPos,
		After:  e.meta.RowsPos,
		Data:   removed,
	}, true)
}

// --------------------
// Yank
// --------------------

func (e *Editorleaf) YankFromClipboard() {
	s, err := clipboard.ReadAll()
	if err != nil {
		gecore.Echo.AddText(err.Error())
		return
	}
	e.insertBytes([]byte(s), editbuffer.KindCommand)
}

func (e *Editorleaf) Yank() {
	b := killbuffer.KillBuffer.GetLast()
	if b == nil {
		return
	}
	e.insertBytesArray(b, editbuffer.KindCommand)
}

// --------------------
// Region
// --------------------

// Copy region to kill buffer
func (e *Editorleaf) copyRegion(a, b editbuffer.RowsPos) error {
	s := e.editBuffer.Rows().GetRegion(a, b)
	if s == nil {
		return nil
	}

	err := killbuffer.KillBuffer.PushKillBuffer(s.BytesArray(), e.editBuffer.GetNewLine().Bytes())
	return err
}

// Copy cursor region to Kill Buffer and Clipboard
func (e *Editorleaf) CopyRegion() {
	mark := e.findLastByEditBuffer()
	if mark == nil {
		gecore.Echo.AddText("The mark is not set now, so there is no region")
		return
	}
	if mark.RowIndex == e.meta.RowsPos.RowIndex && mark.ColIndex == e.meta.RowsPos.ColIndex {
		gecore.Echo.AddText("Mark and cursor position are the same, so there is no region")
		return
	}

	var err error
	if mark.RowIndex == e.meta.RowsPos.RowIndex {
		if mark.ColIndex > e.meta.RowsPos.ColIndex {
			err = e.copyRegion(e.meta.RowsPos, mark.RowsPos)
		} else {
			err = e.copyRegion(mark.RowsPos, e.meta.RowsPos)
		}
	} else if mark.RowIndex > e.meta.RowsPos.RowIndex {
		err = e.copyRegion(e.meta.RowsPos, mark.RowsPos)
	} else {
		err = e.copyRegion(mark.RowsPos, e.meta.RowsPos)
	}
	if err != nil {
		gecore.Echo.AddText("Copied, " + err.Error())
	} else {
		gecore.Echo.AddText("Copied")
	}
}

// Delete start to stop bytes and push the bytes to undo-stack and kill-buffer
// 開始から終了までのバイトを削除し、そのバイトを undo スタックと kill バッファにプッシュする
func (e *Editorleaf) killRegion(start, stop editbuffer.RowsPos) {
	removed := e.deleteRegion(start, stop)
	if removed == nil {
		return
	}

	if err := killbuffer.KillBuffer.PushKillBuffer(removed.BytesArray(), e.editBuffer.GetNewLine().Bytes()); err != nil {
		gecore.Echo.AddText(err.Error())
	}
}

// deleteRegion removes [start, stop) like killRegion, with undo and boundary bookkeeping,
// but without putting the text into the kill buffer.
func (e *Editorleaf) deleteRegion(start, stop editbuffer.RowsPos) editbuffer.Rows_ {
	removed := e.editBuffer.RemoveRegion(start, stop)
	if removed == nil {
		return nil
	}

	e.syncCursorAndBufferForEdit(DELETE, start, stop)
	e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{
		// 2026-10-03 Crash 修正
		Class: editbuffer.DELETE_BACKWARD, // Redo も直す
		// Before: start,
		// After:  stop,
		Before: stop,
		After:  start,
		Data:   removed,
	}, true)

	e.meta.RowsPos = start
	e.rememberColumn()
	return removed
}

// Kill region between last mark to cursor
// and push undo and kill buffers
func (e *Editorleaf) KillRegion() {
	mark := e.findLastByEditBuffer()
	if mark == nil {
		gecore.Echo.AddText("The mark is not set now, so there is no region")
		return
	}
	if mark.RowIndex == e.meta.RowsPos.RowIndex && mark.ColIndex == e.meta.RowsPos.ColIndex {
		gecore.Echo.AddText("Mark and cursor position are the same, so there is no region")
		return
	}

	gelog.Debug("KillRegion", "mark", fmt.Sprintf("%d:%d", mark.RowsPos.RowIndex, mark.RowsPos.ColIndex), "current", fmt.Sprintf("%d:%d", e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex))

	if mark.RowIndex == e.meta.RowsPos.RowIndex {
		if mark.ColIndex > e.meta.RowsPos.ColIndex {
			e.killRegion(e.meta.RowsPos, mark.RowsPos)
		} else {
			e.killRegion(mark.RowsPos, e.meta.RowsPos)
		}
	} else if mark.RowIndex > e.meta.RowsPos.RowIndex {
		e.killRegion(e.meta.RowsPos, mark.RowsPos)
	} else {
		e.killRegion(mark.RowsPos, e.meta.RowsPos)
	}
	gecore.Echo.AddText("Copied")
}

// --------------------
// Undo / Redo
// --------------------

func (e *Editorleaf) IsRedoEmpty() bool {
	return e.editBuffer.UndoAction.IsRedoEmpty()
}

// Undo takes the last undo step back (C-/). The step of an edit of several
// files (a rename, a code action) is taken back in all of them
// (undoWorkspaceEdit).
func (e *Editorleaf) Undo() {
	if e.undoWorkspaceEdit() {
		return
	}
	warn := e.workspaceEditPartWarning(lastRename)
	e.undoStep()
	if warn != "" {
		gecore.Echo.AddText(warn).WithStyle(theme.ColorEchoRed)
	}
}

// undoStep takes the last undo step of this buffer back.
func (e *Editorleaf) undoStep() {
	if e.editBuffer.UndoAction.IsUndoEmpty() {
		gecore.Echo.AddText("No further undo information")
		return
	}

	ag := e.editBuffer.UndoAction.Undo()
	defer e.rememberColumn() // the cursor goes to where the change was
	if ag == nil {
		return
	}

	// Undo must be applied in reverse order.
	actions := ag.Actions()
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]

		switch a.Class {
		case editbuffer.INSERT:
			gelog.Debug("Undo INSERT", "after", fmt.Sprintf("%d:%d", a.After.RowIndex, a.After.ColIndex), "before", fmt.Sprintf("%d:%d", a.Before.RowIndex, a.Before.ColIndex), "data", a.Data.JoinString([]byte{'\n'}))

			e.editBuffer.RemoveRegion(a.Before, a.After)
			e.syncCursorAndBufferForEdit(
				DELETE,
				a.Before,
				a.After,
			)
			e.meta.RowsPos = a.Before

		case editbuffer.DELETE:
			gelog.Debug("Undo DELETE", "after", fmt.Sprintf("%d:%d", a.After.RowIndex, a.After.ColIndex), "before", fmt.Sprintf("%d:%d", a.Before.RowIndex, a.Before.ColIndex), "data", a.Data.JoinString([]byte{'\n'}))

			// treesitter
			e.editBuffer.InsertRegion(
				a.Before.RowIndex,
				a.Before.ColIndex,
				a.Data,
			)

			// DELETE is recorded with After == Before (DeleteRune, KillLine): the
			// extent of what is put back is in Data, so the cursors are moved by
			// that. Redo takes the extent from Data too.
			end := e.cursorAfterDelete(a)

			e.syncCursorAndBufferForEdit(
				INSERT,
				a.Before,
				end,
			)

			e.meta.RowsPos = a.Before

		case editbuffer.DELETE_BACKWARD:
			gelog.Debug("Undo DELETE_BACKWARD", "after", fmt.Sprintf("%d:%d", a.After.RowIndex, a.After.ColIndex), "before", fmt.Sprintf("%d:%d", a.Before.RowIndex, a.Before.ColIndex), "data", a.Data.JoinString([]byte{'\n'}))
			// insertRows は内部でカーソル移動・sync を行うので使わない
			e.editBuffer.InsertRegion(
				a.After.RowIndex,
				a.After.ColIndex,
				a.Data,
			)

			e.syncCursorAndBufferForEdit(INSERT, a.After, a.Before)

			// バックスペース前のカーソル位置(= 削除範囲の末尾)に戻す。
			// sync で調整された後に明示的に設定する。
			e.meta.RowsPos = a.Before

		default:
			return
		}

	}

	gecore.Echo.AddText("Undo!")
}

// Redo does again the step Undo took back. An edit of several files that
// Undo took back in all of them is done again in all of them.
func (e *Editorleaf) Redo() {
	if e.redoWorkspaceEdit() {
		return
	}
	e.redoStep()
}

// redoStep does again the step of this buffer that Undo took back.
func (e *Editorleaf) redoStep() {
	if e.editBuffer.UndoAction.IsRedoEmpty() {
		gecore.Echo.AddText("No further redo information")
		return
	}

	ag := e.editBuffer.UndoAction.Redo()
	defer e.rememberColumn() // the cursor goes to where the change was
	if ag == nil {
		return
	}

	// Redo is applied in the original order.
	actions := ag.Actions()
	for _, a := range actions {
		switch a.Class {
		case editbuffer.INSERT:
			gelog.Debug("Redo INSERT", "a", a.Data.JoinString([]byte{'\n'}))
			e.meta.RowsPos = a.Before

			// insertRows does all of it: the text and
			// syncCursorAndBufferForEdit (the layouts follow the change
			// listener, layout_change.go).
			e.insertRows(a.Data, noUndo)

			e.meta.RowsPos = a.After

		case editbuffer.DELETE_BACKWARD:
			gelog.Debug("Redo DELETE_BACKWARD", "after", fmt.Sprintf("%d:%d", a.After.RowIndex, a.After.ColIndex), "before", fmt.Sprintf("%d:%d", a.Before.RowIndex, a.Before.ColIndex), "data", a.Data.JoinString([]byte{'\n'}))
			e.meta.RowsPos = a.Before
			e.editBuffer.RemoveRegion(a.After, a.Before)
			e.syncCursorAndBufferForEdit(DELETE, a.After, a.Before)

			e.meta.RowsPos = a.After // a.Before ではない

		case editbuffer.DELETE:
			gelog.Debug("Redo DELETE", "after", fmt.Sprintf("%d:%d", a.After.RowIndex, a.After.ColIndex), "before", fmt.Sprintf("%d:%d", a.Before.RowIndex, a.Before.ColIndex), "data", a.Data.JoinString([]byte{'\n'}))

			cursor := e.cursorAfterDelete(a)

			e.editBuffer.RemoveRegion(
				a.Before,
				cursor,
			)
			e.syncCursorAndBufferForEdit(
				DELETE,
				a.Before,
				cursor,
			)

			e.meta.RowsPos = a.After

		default:
			return
		}

	}
}

// 2026-10-03 Crash 修正
func (e *Editorleaf) cursorAfterDelete(a *editbuffer.EditAction) editbuffer.RowsPos {
	cursor := a.Before

	if len(a.Data) == 0 {
		return cursor
	}

	last := a.Data[len(a.Data)-1]

	if len(a.Data) == 1 {
		cursor.ColIndex += len(last)
	} else {
		cursor.RowIndex += len(a.Data) - 1
		cursor.ColIndex = len(last) // ← 複数行のときは Before.ColIndex を足してはいけない
	}
	return cursor
}

// --------------------
// Other
// --------------------

// SetRowsPos moves the cursor to c. c may come from outside the text (a mark
// whose file was shortened, a saved state): it is clamped into the rows.
// An out-of-range RowIndex made Rows().Row() return nil, and a command like
// Autoindent then dereferenced it.
func (e *Editorleaf) SetRowsPos(c editbuffer.RowsPos) {
	e.meta.RowsPos = c
	e.meta.ClampRowsPos(e.editBuffer)
	e.rememberColumn() // a jump: the column is where it lands
}

func (e *Editorleaf) SetRows(r editbuffer.Rows_) {
	gelog.Debug("SetRows", "r", r)
	e.editBuffer.SetRows(r)
	e.bsArray.editor = e
	// SetRows emits ChangeReset: every pane of the buffer drops its
	// layouts in its change listener (layout_change.go).
}

func (e *Editorleaf) RowsLength() int {
	return e.editBuffer.Rows().Length()
}

// 編集中のテキストの []byte を返す
// editorleaf.editbuffer.Bytes() のラッパー
func (e *Editorleaf) GetBytes() ([]byte, []int, error) {
	return e.editBuffer.Bytes()
}

func (e Editorleaf) IsEndOfLine() bool {
	line := (*e.editBuffer.Rows())[e.meta.RowsPos.RowIndex]
	return len(line)-1 == e.meta.RowsPos.ColIndex
}

func (e *Editorleaf) CharInfo() {
	ch, str := e.CharInfoOnCursor()

	s := fmt.Sprintf("Char: '%s' (dec: %d, oct: %s, hex: %02X, %s), Cursor index: %d,%d", str, ch, strconv.FormatInt(int64(ch), 8), ch, utils.WidthKindString(ch), e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	gecore.Echo.AddText(s)
}

func (e *Editorleaf) IsDirtyFlag() bool {
	return e.editBuffer.IsDirtyFlag()
}

func (e *Editorleaf) Recenter() {
	e.meta.ScreenPos.Row = int(e.editArea.Height / 2)
}

// --------------------
// Utilities
// --------------------

func SplitRows(data []byte) (editbuffer.Rows_, error) {
	reader := bufio.NewReader(bytes.NewReader(data))

	rows := make([]editbuffer.Row_, 0)

	for {
		line, _, err := editbuffer.ReadLine(reader)

		// If only a newline, the size is zero.
		// if len(line) > 0 {
		b := make([]byte, len(line), len(line)+16)
		copy(b, line)
		rows = append(rows, b)
		// }

		if err == io.EOF {
			break
		}

		if err != nil {
			return nil, err
		}
	}

	if len(rows) == 0 {
		rows = append(rows, []byte{})
	}

	return rows, nil
}

// noUndo, as the kind of an insertion, records nothing in the undo history
// (Redo, which is replaying it).
const noUndo editbuffer.EditKind = -1

// insertRows inserts data at the cursor and moves the cursor after it. kind
// is the kind of the edit for undo (editbuffer.EditKind), or noUndo.
func (e *Editorleaf) insertRows(data editbuffer.Rows_, kind editbuffer.EditKind) {
	// Nothing to insert (an empty string): the buffer, the cursor, the marks
	// and the undo history stay as they are. An empty INSERT in the history
	// made the buffer "modified" although nothing changed.
	if len(data) == 0 || (len(data) == 1 && len(data[0]) == 0) {
		return
	}

	beforeCursor := e.meta.RowsPos

	// treesitter
	e.editBuffer.InsertRegion(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex, data)

	// Current cursor
	e.meta.RowsPos.RowIndex += data.Length() - 1
	increase := data.Row(data.Length() - 1).Length()
	if data.Length() == 1 {
		e.meta.RowsPos.ColIndex = beforeCursor.ColIndex + increase
	} else {
		e.meta.RowsPos.ColIndex = increase
	}
	// 正確に更新するには論理行の計算が必要
	// e.meta.Cy += data.Length() - 1

	if kind != noUndo {
		e.editBuffer.UndoAction.PushAction(&editbuffer.EditAction{
			Class:  editbuffer.INSERT,
			Kind:   kind,
			Before: beforeCursor,
			After:  e.meta.RowsPos,
			Data:   data,
		}, true)
	}
	e.syncCursorAndBufferForEdit(INSERT, beforeCursor, e.meta.RowsPos)
	e.rememberColumn() // typing moves the cursor horizontally too

	// コメントアウトされた部分は、将来的に必要な場合に対応
	// -1 insert
	// とか定義する必要があるかもしれない
	// e.meta.PrevCx = -1
	// e.dirtyFlag = true
}

func (e *Editorleaf) insertBytesArray(data [][]byte, kind editbuffer.EditKind) {
	r := make(editbuffer.Rows_, len(data))
	for i := 0; i < len(data); i++ {
		r[i] = data[i]
	}
	e.insertRows(r, kind)
}

// insertBytes は、バイトスライスを現在のカーソル位置に挿入し、カーソルを前進させます。
func (e *Editorleaf) insertBytes(data []byte, kind editbuffer.EditKind) {
	rs, err := SplitRows(data)
	if err != nil {
		gelog.Error(err.Error())
		gecore.Echo.AddText(err.Error())
		return
	}

	e.insertRows(rs, kind)
}

// InsertString inserts s as an edit of a command: an undo step of its own.
// Wrapper is insertBytes
func (e *Editorleaf) InsertString(s string) {
	e.insertBytes([]byte(s), editbuffer.KindCommand)
}

// InsertRune inserts ch as an edit of a command: an undo step of its own.
// Wrapper is insertBytes
func (e *Editorleaf) InsertRune(ch rune) {
	e.insertBytes(utils.RuneToBytes(ch), editbuffer.KindCommand)
}

// TypeString inserts s as typed text: consecutive typing is one undo step.
// It is what a key that is not bound to a command types.
func (e *Editorleaf) TypeString(s string) {
	e.insertBytes([]byte(s), editbuffer.KindTypeChar)
}

func (e *Editorleaf) CharInfoOnCursor() (rune, string) {
	isEOF := false
	var ch rune
	var str string
	if e.editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).IsColIndexAtRowEnd(e.meta.RowsPos.ColIndex) {
		if e.editBuffer.Rows().IsRowIndexLastRow(e.meta.RowsPos.RowIndex) {
			isEOF = true
			ch = define.EOF
		} else {
			ch = '\n'
		}
	} else {
		ch, _, _ = (*e).editBuffer.Rows().Row(e.meta.RowsPos.RowIndex).DecodeRune(e.meta.RowsPos.ColIndex)
	}
	if isEOF {
		str = "EOF"
	} else {
		str = e.RuneStatus(ch)
	}
	return ch, str
}

// rememberColumn saves the column the cursor is in now as the one the
// vertical movements keep (PrevScreenPos.Col). Call it when the cursor was
// moved horizontally, jumped, or the text at the cursor was edited (typing
// moves the cursor too).
//
// The column is the one the layout gives (layoutCell.twl: tabs, wide
// characters and control codes have their widths, and the hanging indent of
// a wrapped logical row is not counted), the same one drawEditorleaf shows
// the cursor at and getColumnIndexClosestToCursorXPosition goes back from.
// When there is no layout yet (no edit area), the column is left to be taken
// at the next vertical movement (buffer.ColumnUnknown).
func (e *Editorleaf) rememberColumn() {
	if e.meta == nil || e.editBuffer == nil {
		return
	}
	e.meta.PrevScreenPos.Col = buffer.ColumnUnknown
	p := e.meta.RowsPos
	if p.RowIndex < 0 || p.RowIndex >= e.RowsLength() || e.editArea.Width-e.lineNumberWidth <= 0 {
		return
	}
	if x, _, err := e.bsArray.CursorPositionOnScreenLogicalRow(p.RowIndex, p.ColIndex); err == nil {
		e.meta.PrevScreenPos.Col = x
	}
}

// verticalColumn is the column a vertical movement keeps. Call it before the
// cursor is moved: an unknown column is taken from where the cursor is.
func (e *Editorleaf) verticalColumn() int {
	if e.meta.PrevScreenPos.Col < 0 {
		e.rememberColumn()
	}
	return max(e.meta.PrevScreenPos.Col, 0)
}

// getColumnIndexClosestToCursorXPosition returns the character of the logical
// row indexOfLogicalRow of the row rowIndex that is at the column cursorXPos
// (in the units of rememberColumn), or the last one of the logical row when
// the column is beyond it, and the column where that character starts.
//
// The widths are those of the layout. They used to be counted here with
// locale.RuneWidth, which does not know the width of a tab (it depends on
// where the tab is) nor that of a control code (^X): on such rows the cursor
// did not come back to the column it was in.
func (e *Editorleaf) getColumnIndexClosestToCursorXPosition(rowIndex, indexOfLogicalRow, cursorXPos int) (colIndex, cx int) {
	// A block of an embedded content: the cursor is at the start of the row
	// (embed_cursor.go).
	if e.embedAt(rowIndex) != nil {
		return 0, 0
	}
	// Get the boundaries of the logical row within the physical row (and
	// the layout of the row with them).
	bo := e.bsArray.Boundary(rowIndex, indexOfLogicalRow)
	cache := e.bsArray.rows[rowIndex].RuneWidthCache

	colIndex = bo.StartLogicalRowByteIndex
	cx = int(cache[colIndex].twl)
	for p := colIndex; p < bo.StopLogicalRowByteIndex && p < len(cache); {
		c := cache[p]
		if c.size == 0 {
			p++ // a continuation byte
			continue
		}
		if int(c.twl) > cursorXPos {
			break // the previous character covers the column
		}
		colIndex, cx = p, int(c.twl)
		p += int(c.size)
	}
	return colIndex, cx
}

// Return content widthout special charactor
func (e *Editorleaf) getContentWidthoutSpecialCharactor(current editbuffer.RowsPos, maxContentWidth int) (content string) {
	isSpecialChar := func(ch rune) bool {
		return ch < 32 || ch == define.DEL || ch == '　' || ch == define.NO_BREAK_SPACE
	}

	width := 0
	skip := false
	startCol := current.ColIndex
	for y := current.RowIndex; y < e.editBuffer.Rows().Length(); y++ {
		row := e.editBuffer.Rows().Row(y)
		for x := startCol; x < len(*row); {
			ch, size := utf8.DecodeRune((*row)[x:])
			w := e.locale.RuneWidth(ch)
			x += size // Don't use x below
			s := string(ch)
			if isSpecialChar(ch) {
				if skip {
					continue
				}
				skip = true
				switch ch {
				case '\n':
					s = string(theme.MarkNewline)
				case '\t':
					s = string(' ')
				default:
					s = string(theme.MarkContinue)
				}
				w = 1
			} else {
				skip = false
			}
			if width+w > maxContentWidth {
				return content
			}
			content += s
			width += w
		}
		startCol = 0
	}
	return content
}
