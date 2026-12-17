package editorleaf

import (
	"sort"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/gecore/marks"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
)

// Backgrounds that do not belong to the syntax style of a character:
//
//   - the logical row of the cursor
//   - spaces and tabs at the end of a line
//   - the marks of the file
//
// The cached cell styles (RowLayout.RuneWidthCache) never contain them, so
// moving the cursor or setting a mark does not make a row recompute.

// ---------------------------------------------------------------------------
// The cursor row
// ---------------------------------------------------------------------------

// cursorLineStyle returns the style a cell at (x, y) of the edit area is
// drawn with. On the logical row of the cursor a cell whose background is
// the default one gets the cursor-line background, or, beyond the
// recommended column width, the cursor-line background for that area.
// Cells with another background (search results, ...) are kept.
//
// "has background c" is tested by setting c and comparing: tcell.Style is
// comparable, and setting the color it already has changes nothing.
func (e *Editorleaf) cursorLineStyle(x, y, chWidth int, style tcell.Style) tcell.Style {
	if y != e.cursorLineRow1-1 {
		return style
	}

	switch {
	case style.Background(theme.ColorColumnLimitOverflowBackground) == style:
		return style.Background(theme.ColorCursorLineColumnOverBackground)

	case style.Background(theme.ColorDefaultBackground) == style:
		if e.isColumnOver(x, y, chWidth) {
			return style.Background(theme.ColorCursorLineColumnOverBackground)
		}
		return style.Background(theme.ColorCursorLineBackground)
	}

	return style
}

// ---------------------------------------------------------------------------
// Marks
// ---------------------------------------------------------------------------

// markHighlightKey is the state the spans of highlight.LayerMark were built
// from.
type markHighlightKey struct {
	version uint64
	path    string // the file of the buffer
	valid   bool
}

// refreshMarkHighlights rebuilds the spans of highlight.LayerMark when the
// marks or the file of the buffer changed since the last call. There is one
// span for every mark of the file; the span of the newest mark has
// theme.ColorLastMark, the others theme.ColorMark. The layer is only read
// again (and the rows restyled) when the spans really differ.
func (e *Editorleaf) refreshMarkHighlights() {
	if e.mode != ModeEditor || e.meta == nil || e.meta.HighlightLayer == nil {
		return
	}
	hl := e.meta.HighlightLayer.Peek(highlight.LayerMark)
	if hl == nil {
		return
	}

	key := markHighlightKey{
		version: marks.Marks.Version(),
		path:    e.editBuffer.GetPath(),
		valid:   true,
	}
	if e.markKey == key {
		return
	}
	e.markKey = key

	// The marks are kept newest first (marks.Add puts the new one in front),
	// so the first mark of the file is the last one that was set.
	isLast := map[editbuffer.RowsPos]bool{}
	order := []editbuffer.RowsPos{}
	first := true
	for _, a := range marks.Marks.Items() {
		m := toEditorMark(a)
		if m == nil || m.ExtraData == nil || !sameMarkFile(m.FilePath, key.path) {
			continue
		}
		if _, ok := isLast[m.RowsPos]; !ok {
			order = append(order, m.RowsPos)
			isLast[m.RowsPos] = false
		}
		if first {
			isLast[m.RowsPos] = true
			first = false
		}
	}

	// Spans have to be in ascending order (see highlight.Cursor).
	sort.Slice(order, func(i, j int) bool { return cmpRowsPos(order[i], order[j]) < 0 })

	if sameMarkSpans(hl, order, isLast) {
		return
	}

	spans := make([]*highlight.SpanTemplate, 0, len(order))
	for _, p := range order {
		color := theme.ColorMark
		if isLast[p] {
			color = theme.ColorLastMark
		}
		var t highlight.SpanTemplate = &highlight.Span{
			Start:         p,
			End:           editbuffer.RowsPos{RowIndex: p.RowIndex, ColIndex: p.ColIndex + 1},
			Color:         color,
			ColorIfActive: color,
			Priority:      highlight.LayerMark,
		}
		spans = append(spans, &t)
	}
	hl.SetSpans(spans)
}

func sameMarkSpans(hl *highlight.Highlights, order []editbuffer.RowsPos, isLast map[editbuffer.RowsPos]bool) bool {
	if hl.SpansLength() != len(order) {
		return false
	}
	for i, p := range order {
		sp := hl.GetSpan(i)
		if sp.Start != p || (sp.Color == theme.ColorLastMark) != isLast[p] {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Trailing whitespace and marks, painted over a drawn row
// ---------------------------------------------------------------------------

// paintRowOverlays draws the background of trailing whitespace and of marks
// on the cells of a row that was just drawn. cache is the row's cell cache
// (rune positions → cell, see cacheCellInfo), startScreenY the edit-area row
// of its first logical row (negative when the row is scrolled off at the
// top) and hangingIndentWidth the indent of its wrapped logical rows.
//
// Painting afterwards, from the cache, keeps this independent of the many
// places that draw a cell (wrapping, control codes, ...). The order of the
// paints is the priority (the last one wins): trailing whitespace, misspelled
// words, marks, multicursor cursors. It is not the order of the highlight
// layers: see the comment of highlight.LayerMark.
//
// trailingStart is where the trailing whitespace of the row starts, or -1
// (trailingWhitespaceStart, kept in RowLayout when the row is laid out: it is
// not looked for again in every draw).
func (e *Editorleaf) paintRowOverlays(rowIndex, startScreenY int, cache []layoutCell, text []byte, trailingStart, hangingIndentWidth int) {
	if len(cache) == 0 {
		return
	}
	if e.mode != ModeEditor {
		// A viewer in the minibuffer (F1, ESC x info) shows its own mark
		// (ViewerMark), as the editor shows its marks; nothing else.
		if e.mode == ModeMinibuffer && e.meta != nil && e.meta.HighlightLayer != nil {
			e.paintMarks(rowIndex, startScreenY, cache, text, hangingIndentWidth)
		}
		return
	}

	// Trailing whitespace. The last cell is the LF or the EOF.
	if e.frame.showTrailingWhitespace {
		if start := trailingStart; start >= 0 {
			style := theme.ColorTrailingWhitespaceBackground
			for p := start; p < len(cache)-1; {
				cell := cache[p].cell(text, p)
				if cell.Size == 0 {
					p++
					continue
				}
				e.paintCell(startScreenY, hangingIndentWidth, cell, cell.Style.Background(style))
				p += cell.Size
			}
		}
	}

	// Misspelled words, then the marks on top of them, then the cursors of the
	// multicursor mode on top of those.
	//
	// Every paint here starts from the cached style of the cell, not from what
	// is on the screen, so the last one that paints a cell is the one that
	// shows: a mark on a misspelled word hides its underline, and not the
	// other way round.
	if e.meta == nil || e.meta.HighlightLayer == nil {
		return
	}
	e.paintMisspelled(rowIndex, startScreenY, cache, text, hangingIndentWidth)
	e.paintMarks(rowIndex, startScreenY, cache, text, hangingIndentWidth)
	if hl := e.meta.HighlightLayer.Peek(highlight.LayerCursor); hl != nil {
		for _, sp := range hl.SpansStartingOnRow(rowIndex) {
			cell, ok := cellAt(cache, text, sp, rowIndex)
			if !ok {
				continue
			}
			style := cell.Style.
				Foreground(theme.ColorMultiCursorForeground).
				Background(theme.ColorMultiCursorBackground)
			e.paintCell(startScreenY, hangingIndentWidth, cell, style)
		}
	}
}

// paintMarks paints the marks of the row (highlight.LayerMark) over its
// cells: the last one set in theme.ColorLastMark, the others in
// theme.ColorMark. Only the spans of this row are looked at (they are sorted,
// see refreshMarkHighlights).
func (e *Editorleaf) paintMarks(rowIndex, startScreenY int, cache []layoutCell, text []byte, hangingIndentWidth int) {
	hl := e.meta.HighlightLayer.Peek(highlight.LayerMark)
	if hl == nil {
		return
	}
	for _, sp := range hl.SpansStartingOnRow(rowIndex) {
		cell, ok := cellAt(cache, text, sp, rowIndex)
		if !ok {
			continue
		}

		bg := theme.ColorMarkBackground
		if sp.Color == theme.ColorLastMark {
			bg = theme.ColorLastMarkBackground
		}
		e.paintMarkCell(startScreenY, hangingIndentWidth, cell, cell.Style.Background(bg))
	}
}

// cellAt returns the cell the span starts at, if the span is on the row and
// the position is the start of a character of the row as it is now. text is
// the row the cache was laid out from (RowLayout.Text).
func cellAt(cache []layoutCell, text []byte, sp *highlight.Span, rowIndex int) (locale.Cell, bool) {
	if sp.Start.RowIndex != rowIndex {
		return locale.Cell{}, false
	}
	p := sp.Start.ColIndex
	if p < 0 || p >= len(cache) || cache[p].size == 0 {
		return locale.Cell{}, false // the row is shorter now, or p is not the start of a character
	}
	return cache[p].cell(text, p), true
}

// trailingWhitespaceStart returns the byte position where the spaces and
// tabs at the end of the row begin, or -1. text is the row the cache was laid
// out from. The LF/EOF cell at the end of the cache is not looked at.
// Positions without a cell (the continuation bytes of a multi-byte character)
// have Size 0 and are skipped.
func trailingWhitespaceStart(cache []layoutCell, text []byte) int {
	// From the end back, so that a long row costs no more than its spaces
	// and tabs at the end: the bytes after the first one of a character
	// have a size of 0.
	start := -1
	for p := len(cache) - 2; p >= 0; p-- {
		cell := cache[p]
		if cell.size == 0 {
			continue
		}
		if (p < len(text) && text[p] == ' ') || locale.CharClass(cell.class)&locale.TAB != 0 {
			start = p
			continue
		}
		break
	}
	return start
}

// markCellWidth is how many columns of the cell a mark colors. A tab is drawn
// as wide as it is to the next tab stop, but the mark is on the first column
// of it, as on any other character; the rest stays as it was drawn.
func markCellWidth(cell locale.Cell) int {
	if locale.Is(cell, locale.TAB) && cell.Width > 1 {
		return 1
	}

	return cell.Width
}

// paintMarkCell is paintCell for a mark: a tab gets the color of the mark on
// its first column only (see markCellWidth).
func (e *Editorleaf) paintMarkCell(startScreenY, hangingIndentWidth int, cell locale.Cell, style tcell.Style) {
	width := markCellWidth(cell)
	if width == cell.Width {
		e.paintCell(startScreenY, hangingIndentWidth, cell, style)
		return
	}

	y := startScreenY + cell.LogicalRowIndex
	x := cell.TotalWidthLogicalRow
	if cell.LogicalRowIndex > 0 {
		x += hangingIndentWidth // cacheCellInfo leaves it out
	}

	e.setCellInEditArea(x, y, style, cell.Ch, width)
}

// paintCell draws cell again with style, at the position it was cached for.
func (e *Editorleaf) paintCell(startScreenY, hangingIndentWidth int, cell locale.Cell, style tcell.Style) {
	y := startScreenY + cell.LogicalRowIndex
	x := cell.TotalWidthLogicalRow
	if cell.LogicalRowIndex > 0 {
		x += hangingIndentWidth // cacheCellInfo leaves it out
	}

	if locale.Is(cell, locale.CONTROLCODE) {
		// ^X is drawn as two cells
		e.setCellInEditArea(x, y, style, '^', 1)
		e.setCellInEditArea(x+1, y, style, cell.Ch+64, 1)
		return
	}
	e.setCellInEditArea(x, y, style, cell.Ch, cell.Width)
}

// ---------------------------------------------------------------------------
// Misspelled words
// ---------------------------------------------------------------------------

// spellUnderlineColor is the color of the underline of a misspelled word.
var spellUnderlineColor = tcell.NewRGBColor(255, 90, 90)

// underlined returns style with an underline. The colors stay, so the syntax
// color of a comment is still there, and a search result keeps its background.
func underlined(style tcell.Style) tcell.Style {
	return style.Underline(true, spellUnderlineColor)
}

// paintMisspelled underlines the misspelled words (highlight.LayerSpell) on
// the row. Their ranges are dropped as soon as the row is edited (see
// spell.entry.onChange), so a range is only seen on the text it was found in.
func (e *Editorleaf) paintMisspelled(rowIndex, startScreenY int, cache []layoutCell, text []byte, hangingIndentWidth int) {
	hl := e.meta.HighlightLayer.Peek(highlight.LayerSpell)
	if hl == nil {
		return
	}
	// The spans are in ascending order: only those of the row are taken.
	for _, sp := range hl.SpansStartingOnRow(rowIndex) {
		for p := max(sp.Start.ColIndex, 0); p < sp.End.ColIndex && p < len(cache)-1; {
			cell := cache[p].cell(text, p)
			if cell.Size == 0 {
				p++ // a continuation byte
				continue
			}
			e.paintCell(startScreenY, hangingIndentWidth, cell, underlined(cell.Style))
			p += cell.Size
		}
	}
}
