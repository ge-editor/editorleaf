package editorleaf

import (
	"context"
	"fmt"
	"slices"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/utils"
)

// Boundary represents a single wrapped logical row segment
// within a physical line.
//
// A physical line (row) may be split into multiple logical rows
// due to wrapping. Each Boundary describes one such segment.
type Boundary struct {
	// StartLogicalRowByteIndex is the inclusive start byte index
	// within the virtual row.
	// The virtual row includes LF for non-final rows and EOF for
	// the final row.
	StartLogicalRowByteIndex int

	// StopLogicalRowByteIndex is the exclusive end byte index
	// within the virtual row.
	StopLogicalRowByteIndex int

	/* 	// StartLogicalRowByteIndex is the inclusive start byte index
	   	// within the original row.
	   	StartLogicalRowByteIndex int

	   	// StopLogicalRowByteIndex is the exclusive end byte index
	   	// within the original row.
	   	StopLogicalRowByteIndex int
	*/

	// LogicalRowWidth is the rendered width (in cells)
	// of this logical row.
	LogicalRowWidth int

	// TotalCellWidth includes tab expansion width.
	TotalCellWidth int

	// Reset is set on a boundary made at a breakpoint: the logical row
	// after it is laid out from a clean state (no previous characters, no
	// breakpoint), so the layout of the rest of the row depends only on its
	// bytes and on ResumeTotal. A partial layout of an edited row
	// (layout_reuse.go) starts and ends only at such boundaries.
	Reset bool

	// ResumeTotal is the width the tab stops are counted from at the start
	// of the logical row after a Reset boundary.
	ResumeTotal int
}

// Clear resets the Boundary to its zero state.
func (b *Boundary) Clear() {
	*b = Boundary{}
}

// IsEmpty reports whether the Boundary is uninitialized.
func (b *Boundary) IsEmpty() bool {
	return b.StopLogicalRowByteIndex == 0 &&
		b.LogicalRowWidth == 0
}

// --------------------

// highlightStamp records the state the spans of RuneWidthCache (layoutCell.span)
// were looked up for.
// The zero value (valid == false) never matches: a RowLayout built without
// looking the styles up (drawLineWithCompute with isDraw false) gets them in
// its first drawLine. version is HighlightsLayer.StyleVersion.
//
// row is the row the spans were looked up for. The layouts move with their
// text when rows are inserted or deleted above them (applyChange), but the
// spans are found by row index: a layout that moved has to look them up
// again, even when the spans did not change (yet).
type highlightStamp struct {
	version uint64
	row     int
	cursor  editbuffer.RowsPos // {-1,-1} except on the cursor row
	valid   bool
}

// RowLayout represents layout information for a single physical row.
//
// It contains all computed wrapping boundaries and additional
// layout metadata such as hanging indentation width.
type RowLayout struct {
	// Boundaries contains all wrapped logical row segments.
	Boundaries []Boundary

	// HangingIndentWidth is the indentation width applied to
	// wrapped logical rows after the first one.
	HangingIndentWidth int

	// RuneWidthCache is the layout of the characters, by byte position
	// (see layoutCell), with one more entry for the LF or the EOF.
	RuneWidthCache []layoutCell

	// Text is the row as it was laid out (without the LF): the characters
	// of RuneWidthCache are read from it (layoutCell.glyph).
	//
	// It is the buffer's row itself, not a copy. That is safe because the
	// bytes of a row are only changed in place by an edit that starts in
	// that row (Row_.Delete, and the truncate and append of a removal over
	// several rows; an insertion makes a new row), and the change listener
	// clears the layout of the start row (applyChange) under the lock the
	// draw holds too. A debug build checks it in drawLine
	// (checkLayoutText).
	Text []byte

	// TrailingStart is where the spaces and tabs at the end of the row
	// start (trailingWhitespaceStart), or -1.
	TrailingStart int

	// HighlightStamp is the state the spans of RuneWidthCache reflect.
	HighlightStamp highlightStamp

	// Concealed is set when parts of the row were concealed in this layout
	// (conceal.go): the layout is made again when that changes (the cursor
	// comes to the row or leaves it).
	Concealed bool

	// Embed is the block of an embedded content the row is shown as
	// (embed_layout.go), nil for a row of text.
	Embed *embedLayout

	// plainFor is set when the row's text was found to be no reference to
	// an embedded content, for the view state it was looked at in
	// (embedStale): the row is not looked at again while that state stays.
	// Set and clearRowLayout drop it with the rest of the layout, so it
	// never outlives the text it was found for.
	plainFor *embedKey
}

// --------------------

// BoundariesArray manages layout cache information per physical row.
//
// It lazily computes wrapping information when needed and
// stores per-row layout metadata.
type BoundariesArray struct {
	editor *Editorleaf
	rows   []RowLayout

	// reuse is the layout of the row last edited, kept for laying it out
	// again partially (layout_reuse.go); scratch is the array that a
	// partial layout keeps cells aside in, kept for the next one.
	reuse   *layoutReuse
	scratch []layoutCell
}

// NewBoundariesArray creates a new BoundariesArray.
func NewBoundariesArray(editor *Editorleaf) BoundariesArray {
	return BoundariesArray{
		editor: editor,
		rows:   make([]RowLayout, 0, 64),
	}
}

// Len returns the number of rows currently stored.
func (b *BoundariesArray) Len() int {
	return len(b.rows)
}

// Set stores layout information for the specified row index.
//
// It overwrites any existing layout data for the row.
func (b *BoundariesArray) Set(
	rowIndex int,
	boundaries []Boundary, // index is logical row number
	hangingIndentWidth int,
	runeWidths []layoutCell, // index is rowIndex byte position
	text []byte, // the row laid out, without the LF (not copied)
) {
	utils.EnsureSize(&b.rows, rowIndex)

	b.rows[rowIndex] = RowLayout{
		Boundaries:         boundaries,
		HangingIndentWidth: hangingIndentWidth,
		RuneWidthCache:     runeWidths,
		Text:               text,
		TrailingStart:      trailingWhitespaceStart(runeWidths, text),
	}
}

// BoundariesLen returns the number of logical rows
// (wrapped segments) for the specified physical row.
func (b *BoundariesArray) BoundariesLen(rowIndex int) int {
	b.ensureLayoutComputed(rowIndex)

	// Out-of-range access
	if rowIndex >= len(b.rows) {
		// Report the caller, the requested index and the actual slice length together
		err := fmt.Errorf("[INVALID INDEX] Called from %s | rowIndex:%d, rowsLen:%d", gelog.CallerInfo(2), rowIndex, len(b.rows))
		gelog.Error(err.Error())
		gecore.Echo.AddText(err.Error())
		panic(err)
	}

	return len(b.rows[rowIndex].Boundaries)
}

// Boundary returns the Boundary for the specified row
// and logical row index.
func (b *BoundariesArray) Boundary(rowIndex, logicalRowIndex int) *Boundary {
	b.ensureLayoutComputed(rowIndex)
	return &b.rows[rowIndex].Boundaries[logicalRowIndex]
}

// LastBoundary returns the last logical row boundary
// for the specified physical row.
func (b *BoundariesArray) LastBoundary(rowIndex int) *Boundary {
	b.ensureLayoutComputed(rowIndex)
	row := b.rows[rowIndex]
	return &row.Boundaries[len(row.Boundaries)-1]
}

// GetHangingIndentWidth returns the hanging indentation width
// for the specified row. It returns 0 if the row is out of range.
func (b *BoundariesArray) GetHangingIndentWidth(rowIndex int) int {
	if rowIndex < 0 || rowIndex >= len(b.rows) {
		return 0
	}
	return b.rows[rowIndex].HangingIndentWidth
}

// Insert inserts count empty rows at rowIndex.
func (b *BoundariesArray) Insert(rowIndex, count int) {
	if rowIndex < 0 || count < 0 {
		gecore.Echo.AddText(fmt.Sprintf(
			"Error: rowIndex and count must be non-negative, rowIndex: %d, count: %d",
			rowIndex, count,
		))
		return
	}

	appendCount := rowIndex - (b.Len() - 1)
	if appendCount > 0 {
		b.rows = append(b.rows, make([]RowLayout, appendCount)...)
	}

	b.rows = slices.Insert(b.rows, rowIndex, make([]RowLayout, count)...)
	b.reuse = nil // the rows moved
}

// Delete removes count rows starting from rowIndex.
func (b *BoundariesArray) Delete(rowIndex, count int) error {
	if rowIndex < 0 || count < 0 {
		return fmt.Errorf("rowIndex and count must be non-negative")
	}
	if rowIndex >= len(b.rows) {
		return fmt.Errorf("rowIndex out of range")
	}
	if rowIndex+count > len(b.rows) {
		count = len(b.rows) - rowIndex
	}

	b.rows = slices.Delete(b.rows, rowIndex, rowIndex+count)
	b.reuse = nil // the rows moved
	return nil
}

// ClearAll clears all cached layout information.
func (b *BoundariesArray) ClearAll() {
	// Zero the entries, not only the length: utils.EnsureSize grows the
	// slice again by reslicing within its capacity, which would bring the
	// old (stale) layouts back to life.
	clear(b.rows)
	b.rows = b.rows[:0]
	b.reuse, b.scratch = nil, nil
}

// Clear clears the cached layout information for the specified row.
func (b *BoundariesArray) ClearRow(rowIndex int) {
	if r := b.reuse; r != nil && r.row == rowIndex {
		b.reuse = nil // the layout of the row changes for another reason
	}
	b.clearRowLayout(rowIndex)
}

func (b *BoundariesArray) clearRowLayout(rowIndex int) {
	if len(b.rows) <= rowIndex {
		return
	}
	b.rows[rowIndex] = RowLayout{}
}

// --------------------
// Lazy evaluation support

// NeedsCompute reports whether layout information for rowIndex
// needs to be recomputed.
func (b *BoundariesArray) NeedsCompute(rowIndex int) bool {
	if b == nil || rowIndex < 0 || rowIndex >= len(b.rows) {
		return true
	}
	if b.editor == nil || b.editor.editBuffer == nil || b.editor.editBuffer.Rows() == nil {
		s := "NeedsCompute: no editor, buffer or rows (buffer not loaded?)"
		gelog.Error(s)
		panic(s)
	}
	rows := b.editor.editBuffer.Rows()
	r := rows.Row(rowIndex)
	if r == nil {
		s := fmt.Sprintf("NeedsCompute: row nil: rowIndex=%d rows=%d cache=%d",
			rowIndex, rows.Length(), len(b.rows))
		gelog.Error(s)
		panic(s)
	}

	// This check is useful for validating the initial state of the Rows buffer.
	// It does not compare the actual row contents.
	// RuneWidthCache always includes one extra entry for LF or EOF.
	// (A nil RuneWidthCache has length 0: it never matches.)
	row := &b.rows[rowIndex] // not a copy of the RowLayout
	if row.Boundaries == nil || len(row.RuneWidthCache) != r.Length()+1 {
		return true
	}
	// A block of an embedded content that came, went or changed.
	if b.editor.embedStale(rowIndex, row, []byte(*r)) {
		return true
	}
	// Concealed parts that come or go (conceal.go).
	return row.Concealed != (len(b.editor.concealRanges(rowIndex, []byte(*r))) > 0)
}

// laidOutLen is BoundariesLen for a row that the caller has just made sure
// is laid out (NeedsCompute, then drawLineWithCompute when it was needed):
// the check is not made again.
func (b *BoundariesArray) laidOutLen(rowIndex int) int {
	return len(b.rows[rowIndex].Boundaries)
}

// ensureLayoutComputed ensures layout data for rowIndex is computed.
func (b *BoundariesArray) ensureLayoutComputed(rowIndex int) {
	if b.NeedsCompute(rowIndex) {
		b.editor.drawLineWithCompute(
			// Context is not needed for cancellation or timeout control here,
			// but drawLineWithCompute requires it, so pass the root context.
			context.Background(),
			0, rowIndex, -1, false,
		)
	}
}

func (b *BoundariesArray) GetIndexOfLastLogicalRow(rowIndex int) int {
	b.ensureLayoutComputed(rowIndex)
	return len(b.rows[rowIndex].Boundaries) - 1
}

// Returns the screen position of the cursor corresponding from cached array to the specified column index in logical rows.
func (b *BoundariesArray) CursorPositionOnScreenLogicalRow(rowIndex, colIndex int) (lx, ly int, err error) {
	b.ensureLayoutComputed(rowIndex)

	// Out-of-range access
	if b == nil ||
		rowIndex < 0 ||
		rowIndex >= len(b.rows) ||
		colIndex < 0 ||
		colIndex >= len(b.rows[rowIndex].RuneWidthCache) {

		// Requested index + actual slice lengths
		err = fmt.Errorf("[INVALID INDEX] Target: [rowIndex:%d, colIndex:%d] | Actual limits: [rowsLen:%d, cacheLen:%d]", rowIndex, colIndex, len(b.rows), len(b.rows[rowIndex].RuneWidthCache))
		return
	}

	if b.rows[rowIndex].Embed != nil {
		return 0, b.editor.embedLineOf(rowIndex), nil
	}
	cell := b.rows[rowIndex].RuneWidthCache[colIndex]
	return int(cell.twl), int(cell.lri), nil
}

func (b *BoundariesArray) GetIndexOfLogicalRow(rowIndex, colIndex int) int {
	b.ensureLayoutComputed(rowIndex)
	if b.rows[rowIndex].Embed != nil {
		return b.editor.embedLineOf(rowIndex)
	}
	cell := b.rows[rowIndex].RuneWidthCache[colIndex]
	return int(cell.lri)
}

// Check if the column index is within the last boundary of the specified row
// Return false: out of index or not initialized.
func (b *BoundariesArray) OnEndOfLogicalRow(rowIndex, colIndex int) bool {
	b.ensureLayoutComputed(rowIndex)
	lastBoundary := b.LastBoundary(rowIndex)
	return colIndex >= lastBoundary.StartLogicalRowByteIndex && colIndex < lastBoundary.StopLogicalRowByteIndex
}

func (b *BoundariesArray) IsEndOfLogicalRow(rowIndex, colIndex int) bool {
	b.ensureLayoutComputed(rowIndex)

	logicalRowIndex := b.GetIndexOfLogicalRow(rowIndex, colIndex)

	bo := b.Boundary(rowIndex, logicalRowIndex)
	cell := b.rows[rowIndex].RuneWidthCache[colIndex]

	return colIndex+int(cell.size) == bo.StopLogicalRowByteIndex
}
