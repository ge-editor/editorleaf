package editorleaf

import (
	"errors"
	"strings"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
)

// The case of a word in the toggle mode (toggle.go): the provider asked
// last. [F4] takes the word around the cursor, [Alt+F4] the text between
// the last mark and the cursor; each [F4] changes it to the next case
// (snake_case -> SCREAMING_SNAKE_CASE -> ...), [Shift+F4] to the one before.
// The engine that converts the text is in case_engine.go.

// caseSelectMarkLimit is the longest range, in bytes, that [Alt+F4] takes
// from the last mark to the cursor.
const caseSelectMarkLimit = 256

// errCaseUnchangeable is the message when no case gives another text.
var errCaseUnchangeable = errors.New("The case of the selection cannot be changed")

// caseSession is the case of the text in [start, end).
type caseSession struct {
	e *Editorleaf

	// start and end are the selected range, end exclusive. After a change of
	// case they are the range of the new text, so the range follows the
	// change of length.
	start, end editbuffer.RowsPos

	// cur is the Case the text is in now (an index of CaseTypes, -1 when it
	// is not known). It is kept here and not guessed again each time, because
	// the guess is ambiguous ("foo" is four of the cases at once).
	cur int
}

// caseSessionAt makes the session of the word around pos; false, with a
// message, if there is none.
func (e *Editorleaf) caseSessionAt(pos editbuffer.RowsPos) (ToggleSession, bool) {
	s, en, _, found := e.GuessTargetWord(pos.RowIndex, pos.ColIndex)
	if !found {
		gecore.Echo.AddText("No word to change the case of at the cursor")
		return nil, false
	}

	return e.newCaseSession(
		editbuffer.RowsPos{RowIndex: pos.RowIndex, ColIndex: s},
		editbuffer.RowsPos{RowIndex: pos.RowIndex, ColIndex: en},
	)
}

// newCaseSession makes the session of [start, end); false, with a message,
// if the range has no text.
func (e *Editorleaf) newCaseSession(start, end editbuffer.RowsPos) (ToggleSession, bool) {
	text := e.rangeText(start, end)
	if text == "" {
		gecore.Echo.AddText("Nothing is selected")
		return nil, false
	}

	return &caseSession{e: e, start: start, end: end, cur: guessCurrentCase(text)}, true
}

func (s *caseSession) Range() (start, end editbuffer.RowsPos) { return s.start, s.end }

// Step changes the case of the text (see stepCaseText). The range follows
// the new text.
func (s *caseSession) Step(dir int) (string, error) {
	e := s.e
	text := e.rangeText(s.start, s.end)

	out, next, ok := stepCaseText(text, s.cur, dir)
	if !ok {
		return "", errCaseUnchangeable
	}

	// A deletion and an insertion: one step in the step of the mode.
	undo := e.editBuffer.UndoAction
	undo.BeginGroup()
	e.replaceRange(s.start, s.end, out)
	undo.EndGroup()

	// The text has no line break, so the new end is on the same row.
	s.end = editbuffer.RowsPos{RowIndex: s.start.RowIndex, ColIndex: s.start.ColIndex + len(out)}
	s.cur = next
	e.SetRowsPos(s.end)

	return CaseTypes[next], nil
}

// Delete deletes the text. It is already in the kill buffer (it was put
// there when the range was made or last changed), so it is not put there
// again.
func (s *caseSession) Delete() error {
	if s.e.deleteRegion(s.start, s.end) == nil {
		return nil
	}

	s.e.SetRowsPos(s.start)

	return nil
}

func (s *caseSession) Usage() []string {
	return []string{"CaseSelect", "F4/S-F4:change case", "Del/C-d:delete", "other key:quit"}
}

func (s *caseSession) KillBuffer() bool { return true }

// rangeText returns the text of [start, end), with line breaks joined as the
// buffer has them; "" if the range is not in the text.
func (e *Editorleaf) rangeText(start, end editbuffer.RowsPos) string {
	region := e.editBuffer.Rows().GetRegion(start, end)
	if region == nil {
		return ""
	}

	rows := region.BytesArray()
	parts := make([]string, len(rows))

	for i, r := range rows {
		parts[i] = string(r)
	}

	return strings.Join(parts, string(e.editBuffer.GetNewLine().Bytes()))
}

// markRange returns the range between the last mark of the file and the
// cursor, in ascending order, if there is a mark, it is not at the cursor and
// the range is at most limit bytes.
func (e *Editorleaf) markRange(limit int) (start, end editbuffer.RowsPos, ok bool) {
	mk := e.findLastByEditBuffer()
	if mk == nil {
		return start, end, false
	}

	a, b := mk.RowsPos, e.meta.RowsPos
	if a == b {
		return start, end, false
	}

	if cmpRowsPos(a, b) > 0 {
		a, b = b, a
	}

	n, within := e.bytesBetween(a, b, limit)
	if !within || n == 0 {
		return start, end, false
	}

	return a, b, true
}

// bytesBetween returns the number of bytes of [a, b) (a before b; line breaks
// are counted) and whether it is at most limit. It stops counting when the
// limit is passed, so that a mark far away costs nothing. A position that is
// not in the text gives false (a mark whose file was shortened).
func (e *Editorleaf) bytesBetween(a, b editbuffer.RowsPos, limit int) (int, bool) {
	rows := e.editBuffer.Rows()

	ra, rb := rows.Row(a.RowIndex), rows.Row(b.RowIndex)
	if ra == nil || rb == nil ||
		a.ColIndex < 0 || a.ColIndex > ra.Length() ||
		b.ColIndex < 0 || b.ColIndex > rb.Length() {
		return 0, false
	}

	if a.RowIndex == b.RowIndex {
		n := b.ColIndex - a.ColIndex
		return n, n <= limit
	}

	newline := len(e.editBuffer.GetNewLine().Bytes())

	n := ra.Length() - a.ColIndex + newline
	for i := a.RowIndex + 1; i < b.RowIndex; i++ {
		if n > limit {
			return n, false
		}

		n += rows.Row(i).Length() + newline
	}

	n += b.ColIndex

	return n, n <= limit
}
