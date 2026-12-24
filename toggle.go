package editorleaf

import (
	"errors"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/killbuffer"
	"github.com/ge-editor/theme"
)

// The toggle mode ([F4]): a part of the text that is shown as selected and
// changed to its next state each time [F4] is pressed ([Shift+F4]: the
// state before).
//
//	[F4] [Shift+F4]  make the range: the part at the cursor that a language
//	                 mode knows (the TODO keyword of an Org headline, ...),
//	                 else the word around the cursor, whose case changes
//	[Alt+F4]         the text between the last mark and the cursor if it is
//	                 at most caseSelectMarkLimit bytes, for its case;
//	                 otherwise the same as [F4]
//
// What the part is and how it changes is a ToggleSession, made by a
// ToggleProvider. The editor side is here (the providers, the range shown,
// the undo step, the kill buffer); the key handling is in the ge package
// (ge/toggle_mode.go). The case of a word is toggle_case.go.
//
// Everything changed from entering the mode to leaving it is one undo step.

// ToggleSession is one part of the text that the mode changes.
type ToggleSession interface {
	// Range is the part as it is now, to be shown; end exclusive. It may
	// be empty.
	Range() (start, end editbuffer.RowsPos)

	// Step changes the part to its next state (dir +1) or the one before
	// (dir -1) and returns what to show in the echo area. It moves the
	// cursor where the part is. On an error nothing was changed.
	Step(dir int) (label string, err error)

	// Delete removes the part, or does what removing means for it (a TODO
	// keyword becomes none). ErrToggleNoDelete: the part cannot be removed.
	Delete() error

	// Usage is what the echo line shows while the mode is on: the name of
	// the mode, then the keys ("F4/S-F4:change case").
	Usage() []string

	// KillBuffer tells whether the text of the range is put into the kill
	// buffer (the case of a word: the text is to be pasted elsewhere).
	KillBuffer() bool
}

// ErrToggleNoDelete is the error of a ToggleSession that cannot be removed.
var ErrToggleNoDelete = errors.New("This cannot be deleted")

// ToggleProvider returns the session of the part at pos, if there is one
// it knows. It is asked in an editor of the tree that shows a buffer of the
// mode it was registered for.
type ToggleProvider func(e *Editorleaf, pos editbuffer.RowsPos) (ToggleSession, bool)

// toggleProviders are the providers by normalized mode name; "" is every
// mode. Registered at start up, read on the UI goroutine.
var toggleProviders = map[string][]ToggleProvider{}

// RegisterToggleProvider registers a provider for the language mode named
// modeName (lang.Mode.Name(), matched without case), or for every mode when
// modeName is "". The providers of the mode are asked first, then those of
// every mode, in the order they were registered; the case of the word at
// the cursor is the last one.
func RegisterToggleProvider(modeName string, p ToggleProvider) {
	name := normalizeModeName(modeName)
	toggleProviders[name] = append(toggleProviders[name], p)
}

// caseSelectionStyle is the style of the range: dark text on a light
// background, which reads as inverted video. It is a complete style, so no
// other background (cursor line, ...) is mixed in.
var caseSelectionStyle = theme.ColorDefault.
	Foreground(tcell.NewRGBColor(0, 0, 0)).
	Background(tcell.NewRGBColor(200, 200, 200))

// toggleState is the state of the mode in one Editorleaf. UI goroutine only
// (the draw goroutine reads the span in the highlight layer).
type toggleState struct {
	session ToggleSession

	// undo is the history of the buffer the mode began in, whose group is
	// open until the mode is left.
	undo *editbuffer.UndoStack

	// pushed is true when the kill buffer has an entry that this mode put
	// there; the next change replaces it instead of piling up entries.
	pushed bool
}

// BeginToggle starts the mode: it finds the part, shows it and, for the
// case of a word, puts it into the kill buffer. fromMark is [Alt+F4] (see
// the top of this file).
//
// It returns false, with a message, if there is no part; the mode must not
// be entered then.
func (e *Editorleaf) BeginToggle(fromMark bool) bool {
	e.EndToggle()
	if !e.editable() {
		return false
	}

	s, ok := e.findToggleSession(fromMark)
	if !ok {
		return false
	}

	e.toggle = toggleState{session: s, undo: e.editBuffer.UndoAction}
	e.toggle.undo.BeginGroup() // until EndToggle: the mode is one undo step
	e.pushToggleRange()
	e.paintToggleRange()

	return true
}

// findToggleSession asks the providers, then makes the session of the case
// (which gives the message when there is nothing).
func (e *Editorleaf) findToggleSession(fromMark bool) (ToggleSession, bool) {
	if fromMark {
		if start, end, ok := e.markRange(caseSelectMarkLimit); ok {
			return e.newCaseSession(start, end)
		}
	}

	pos := e.meta.RowsPos
	if e.mode == ModeEditor {
		names := []string{""}
		if m := e.modeName(); m != "" {
			names = []string{m, ""}
		}

		for _, name := range names {
			for _, p := range toggleProviders[name] {
				if s, ok := p(e, pos); ok {
					return s, true
				}
			}
		}
	}

	return e.caseSessionAt(pos)
}

// StepToggle changes the part to its next state (dir +1) or the one before
// (dir -1). When it cannot be changed, nothing happens and the range stays.
func (e *Editorleaf) StepToggle(dir int) {
	s := e.toggle.session
	if s == nil {
		return
	}

	label, err := s.Step(dir)
	if err != nil {
		gecore.Echo.AddText(err.Error())
		return
	}

	e.pushToggleRange()
	e.paintToggleRange()

	if label != "" {
		gecore.Echo.AddText(label)
	}
}

// DeleteToggle removes the part (ToggleSession.Delete). It returns false
// when the part cannot be removed; the mode stays then.
func (e *Editorleaf) DeleteToggle() bool {
	s := e.toggle.session
	if s == nil {
		return false
	}

	if err := s.Delete(); err != nil {
		gecore.Echo.AddText(err.Error())
		return false
	}

	return true
}

// ToggleUsage is what the echo line shows while the mode is on.
func (e *Editorleaf) ToggleUsage() []string {
	if e.toggle.session == nil {
		return nil
	}

	return e.toggle.session.Usage()
}

// EndToggle leaves the mode: the range is not shown any more and what was
// changed in the mode is closed as one undo step. The text and the kill
// buffer stay as they are. It does nothing if the mode is off.
func (e *Editorleaf) EndToggle() {
	if e.toggle.session == nil {
		return
	}

	if e.toggle.undo != nil {
		e.toggle.undo.EndGroup()
	}

	e.toggle = toggleState{}

	if e.meta != nil && e.meta.HighlightLayer != nil {
		e.meta.HighlightLayer.Highlights(highlight.LayerSelection).SetSpans([]*highlight.SpanTemplate{})
	}
}

// paintToggleRange shows the range in highlight.LayerSelection.
func (e *Editorleaf) paintToggleRange() {
	if e.meta == nil || e.meta.HighlightLayer == nil {
		return
	}

	start, end := e.toggle.session.Range()
	if start == end {
		e.meta.HighlightLayer.Highlights(highlight.LayerSelection).SetSpans([]*highlight.SpanTemplate{})
		return
	}

	var span highlight.SpanTemplate = &highlight.Span{
		Start:         start,
		End:           end,
		Color:         caseSelectionStyle,
		ColorIfActive: caseSelectionStyle,
		Priority:      highlight.LayerSelection,
	}

	e.meta.HighlightLayer.Highlights(highlight.LayerSelection).SetSpans([]*highlight.SpanTemplate{&span})
}

// pushToggleRange puts the text of the range into the kill buffer (and so
// into the clipboard), when the session wants it. The entry that the mode
// put there before is replaced, so that the changes of one session leave
// one entry, the last text.
func (e *Editorleaf) pushToggleRange() {
	t := &e.toggle
	if !t.session.KillBuffer() {
		return
	}

	start, end := t.session.Range()

	region := e.editBuffer.Rows().GetRegion(start, end)
	if region == nil {
		return
	}

	if t.pushed {
		killbuffer.KillBuffer.PopKillBuffer()
	}

	if err := killbuffer.KillBuffer.PushKillBuffer(region.BytesArray(), e.editBuffer.GetNewLine().Bytes()); err != nil {
		gecore.Echo.AddText(err.Error())
	}

	t.pushed = true
}
