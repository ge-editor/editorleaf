// editorleaf/viewer_mark.go
//
// The mark of a read-only viewer (the minibuffer viewers of F1 / lsp-hover and
// ESC x info): C-SPC sets it, M-w copies the text between it and the cursor
// to the kill buffer. It is shown as the editor shows its marks (the color of
// the last mark on the character of the mark), not the region. It is not one
// of the marks of the editor (marks.Marks, saved in marks.json): it lives in
// the viewer, and ends with it.

package editorleaf

import (
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/theme"
)

// ViewerMark is the temporary mark of a viewer on the editor e.
type ViewerMark struct {
	e   *Editorleaf
	pos editbuffer.RowsPos
	set bool
}

// NewViewerMark returns the mark of a viewer showing its text in e (no mark
// set yet).
func NewViewerMark(e *Editorleaf) *ViewerMark { return &ViewerMark{e: e} }

// Toggle sets the mark at the cursor, or unsets it when it is there (C-SPC),
// as SetMarkAtCursor does in the editor.
func (m *ViewerMark) Toggle() {
	pos := m.e.meta.RowsPos
	if m.set && m.pos == pos {
		m.set = false
		gecore.Echo.AddText("Unset mark").WithStyle(theme.ColorEchoRed)
	} else {
		m.pos, m.set = pos, true
		gecore.Echo.AddText("Set mark").WithStyle(theme.ColorEchoGreen)
	}
	m.Refresh()
}

// region returns the text between the mark and the cursor, in order.
func (m *ViewerMark) region() (start, end editbuffer.RowsPos, ok bool) {
	cur := m.e.meta.RowsPos
	if !m.set || cur == m.pos {
		return cur, cur, false
	}
	if cmpRowsPos(m.pos, cur) < 0 {
		return m.pos, cur, true
	}
	return cur, m.pos, true
}

// Copy puts the text between the mark and the cursor in the kill buffer (and
// so the clipboard) (M-w). The mark stays, as in the editor.
func (m *ViewerMark) Copy() {
	if !m.set {
		gecore.Echo.AddText("The mark is not set now, so there is no region")
		return
	}
	start, end, ok := m.region()
	if !ok {
		gecore.Echo.AddText("Mark and cursor position are the same, so there is no region")
		return
	}
	if err := m.e.copyRegion(start, end); err != nil {
		gecore.Echo.AddText("Copied, " + err.Error())
	} else {
		gecore.Echo.AddText("Copied")
	}
}

// Refresh shows the mark (or nothing when it is not set), as the editor shows
// its last mark: highlight.LayerMark, painted over the character of the mark.
func (m *ViewerMark) Refresh() {
	if m.e.meta == nil || m.e.meta.HighlightLayer == nil {
		return
	}
	hl := m.e.meta.HighlightLayer.Highlights(highlight.LayerMark)
	if !m.set {
		hl.SetSpans([]*highlight.SpanTemplate{})
		return
	}
	var span highlight.SpanTemplate = &highlight.Span{
		Start:         m.pos,
		End:           editbuffer.RowsPos{RowIndex: m.pos.RowIndex, ColIndex: m.pos.ColIndex + 1},
		Color:         theme.ColorLastMark,
		ColorIfActive: theme.ColorLastMark,
		Priority:      highlight.LayerMark,
	}
	hl.SetSpans([]*highlight.SpanTemplate{&span})
}
