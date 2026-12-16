package editorleaf

import (
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// layoutCell is what RowLayout.RuneWidthCache keeps of one character of a
// row, at the byte position the character starts at (the other bytes of the
// character have the zero layoutCell, Size 0).
//
// It used to be a locale.Cell: a tcell.Style and five ints, about 120 bytes for
// every byte of the row. This is 24 bytes, and the style is not a copy: it is
// the span it comes from (see style), and the styles of the special
// characters come from their class.
//
// The character itself is not kept either: it is read from the text the row
// was laid out from (RowLayout.Text), and the marks drawn for TAB, LF and EOF
// come from the class (see glyph).
type layoutCell struct {
	// span is the span the text style comes from (nil: none, or not looked
	// up yet; see highlightStamp), active is whether the cursor was in it.
	// Spans are not changed once published, so the pointer stays right
	// until the stamp says that the spans changed.
	span   *highlight.Span
	class  uint32 // locale.CharClass
	lri    int32  // LogicalRowIndex
	twl    int32  // TotalWidthLogicalRow
	width  uint16 // screen cell width
	size   uint8  // UTF-8 bytes of the character (LF/EOF: 1)
	active bool
}

// spanRef is the text style of a character as FindHighlightSpan gave it.
type spanRef struct {
	span   *highlight.Span
	active bool
}

func refOf(span *highlight.Span, active bool) spanRef {
	if span == nil {
		return spanRef{}
	}
	return spanRef{span: span, active: active}
}

// style is the style the character is drawn with, before the backgrounds of
// the cursor line, the area beyond the recommended column width and the
// overlays (paintRowOverlays).
func (c layoutCell) style() tcell.Style {
	cl := locale.CharClass(c.class)
	switch {
	case cl&locale.EOF != 0:
		return theme.ColorMarkEOF
	case cl&locale.TAB != 0:
		return theme.ColorTab
	case cl&locale.NEWLINE != 0:
		return theme.ColorMarkNewline
	case cl&locale.CONTROLCODE != 0:
		return theme.ColorControlCode
	case c.span == nil:
		return theme.ColorDefault
	case c.active:
		return c.span.ColorIfActive
	}
	return c.span.Color
}

// glyph is the character drawn for the cell at byte position p of text (the
// text the row was laid out from, without the LF): the mark of TAB, LF and
// EOF, else the character of text at p (a control code is drawn as ^ and
// glyph+64).
func (c layoutCell) glyph(text []byte, p int) rune {
	cl := locale.CharClass(c.class)
	switch {
	case cl&locale.EOF != 0:
		return theme.MarkEOF
	case cl&locale.TAB != 0:
		return theme.MarkTab
	case cl&locale.NEWLINE != 0:
		return theme.MarkNewline
	case p >= 0 && p < len(text):
		r, _ := utf8.DecodeRune(text[p:])
		return r
	}
	return ' '
}

// cell returns the character at byte position p of text (see glyph) as a
// locale.Cell, with its style.
func (c layoutCell) cell(text []byte, p int) locale.Cell {
	return locale.Cell{
		Ch:                   c.glyph(text, p),
		Style:                c.style(),
		Size:                 int(c.size),
		Width:                int(c.width),
		Class:                locale.CharClass(c.class),
		TotalWidthLogicalRow: int(c.twl),
		LogicalRowIndex:      int(c.lri),
	}
}

// isHighlightTarget reports whether the text style of the character comes from
// the highlights (EOF, TAB, NEWLINE and control codes have their own).
func (c layoutCell) isHighlightTarget() bool {
	return locale.CharClass(c.class)&(locale.EOF|locale.TAB|locale.NEWLINE|locale.CONTROLCODE) == 0
}
