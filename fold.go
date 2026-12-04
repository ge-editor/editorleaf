// editorleaf/fold.go
//
// Folding: hiding the rows of a range (a function, a Markdown section, an
// Org subtree) behind its first row, which stays shown with "..." after it.
//
// What can be folded comes from the buffer (foldRanges: the Folder of the
// language, or the outline of its parser). What is folded belongs to the view
// (buffer.Meta.Folds): every pane folds on its own, and a view keeps its
// folds while another buffer is shown in the pane.
//
// A folded range is kept as its header row and kind. The rows it hides are
// worked out from the ranges of the buffer at every draw, so a range that
// grows or shrinks while folded hides what belongs to it now. The header rows
// follow the edits (shiftFolds).
//
// The cursor is never on a hidden row: the vertical movements go over hidden
// rows, and when the cursor gets onto one in any other way (a search, a jump,
// a character movement over the end of a folded row, an edit), the ranges
// that hide it are opened (revealCursor, before every draw).

package editorleaf

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/syntax"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/theme"
)

// rowSpan is rows First to Last (inclusive).
type rowSpan struct{ First, Last int }

// foldView is what the folds of the view hide, worked out for a state of the
// folds and of the ranges.
type foldView struct {
	valid     bool
	meta      *buffer.Meta
	gen       uint64 // foldGen
	rangesVer uint64 // foldRanges' version

	hidden  []rowSpan    // sorted, merged
	headers map[int]bool // rows shown with "..." after them
}

// foldsChanged notes a change of the folds of the view: the hidden rows are
// worked out again, and the pane is drawn again (paneState).
func (e *Editorleaf) foldsChanged() {
	e.foldGen++
}

// foldState is what the pane draws of the folds, for paneState: 0 when the
// view folds nothing.
func (e *Editorleaf) foldState() (gen, ranges uint64) {
	if e.meta == nil || len(e.meta.Folds) == 0 {
		return 0, 0
	}
	_, ver := e.foldRanges()
	return e.foldGen, ver
}

// foldViewNow returns what the folds hide now.
func (e *Editorleaf) foldViewNow() *foldView {
	v := &e.foldView
	if e.meta == nil || len(e.meta.Folds) == 0 {
		*v = foldView{valid: true, meta: e.meta, gen: e.foldGen}
		return v
	}
	folds, ver := e.foldRanges()
	if v.valid && v.meta == e.meta && v.gen == e.foldGen && v.rangesVer == ver {
		return v
	}

	folded := make(map[buffer.FoldMark]bool, len(e.meta.Folds))
	for _, m := range e.meta.Folds {
		folded[m] = true
	}
	var spans []rowSpan
	headers := map[int]bool{}
	matched := map[buffer.FoldMark]bool{}
	for _, f := range folds {
		m := buffer.FoldMark{Row: f.Start, Kind: f.Kind}
		if f.End <= f.Start || !folded[m] {
			continue
		}
		matched[m] = true
		spans = append(spans, rowSpan{f.Start + 1, f.End})
		headers[f.Start] = true
	}
	// The ranges of a Folder are those of the text as it is now: a fold
	// that is not one of them any more (its header row was edited into
	// something else) is forgotten, so that it does not come back when a
	// range starts on that row again. The ranges of an outline may still
	// be on their way (they come a moment after an edit): their folds are
	// kept.
	if ver&1 == 1 && len(matched) < len(e.meta.Folds) {
		e.removeFolds(func(m buffer.FoldMark) bool { return !matched[m] })
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].First < spans[j].First })
	merged := spans[:0]
	for _, s := range spans {
		if n := len(merged); n > 0 && s.First <= merged[n-1].Last+1 {
			merged[n-1].Last = max(merged[n-1].Last, s.Last)
			continue
		}
		merged = append(merged, s)
	}
	// A header inside a hidden span is not shown.
	for h := range headers {
		if hiddenIn(merged, h) {
			delete(headers, h)
		}
	}
	*v = foldView{valid: true, meta: e.meta, gen: e.foldGen, rangesVer: ver, hidden: merged, headers: headers}
	return v
}

// hiddenIn reports whether row is in one of spans (sorted, merged).
func hiddenIn(spans []rowSpan, row int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].Last >= row })
	return i < len(spans) && spans[i].First <= row
}

// rowHidden reports whether row is hidden by a fold.
func (e *Editorleaf) rowHidden(row int) bool {
	if e.meta == nil || len(e.meta.Folds) == 0 {
		return false
	}
	return hiddenIn(e.foldViewNow().hidden, row)
}

// RowHidden reports whether row is hidden by a fold of this view.
func (e *Editorleaf) RowHidden(row int) bool { return e.rowHidden(row) }

// foldedHeader reports whether row is shown with "..." after it.
func (e *Editorleaf) foldedHeader(row int) bool {
	if e.meta == nil || len(e.meta.Folds) == 0 {
		return false
	}
	return e.foldViewNow().headers[row]
}

// nextVisibleRow returns the first row after row that is not hidden, -1 if
// there is none.
func (e *Editorleaf) nextVisibleRow(row int) int {
	n := e.RowsLength()
	for r := row + 1; r < n; r++ {
		if !e.rowHidden(r) {
			return r
		}
		// Go over the whole span at once.
		spans := e.foldViewNow().hidden
		i := sort.Search(len(spans), func(i int) bool { return spans[i].Last >= r })
		r = spans[i].Last
	}
	return -1
}

// prevVisibleRow returns the last row before row that is not hidden, -1 if
// there is none.
func (e *Editorleaf) prevVisibleRow(row int) int {
	for r := row - 1; r >= 0; r-- {
		if !e.rowHidden(r) {
			return r
		}
		spans := e.foldViewNow().hidden
		i := sort.Search(len(spans), func(i int) bool { return spans[i].Last >= r })
		r = spans[i].First
	}
	return -1
}

// hiddenRowsBefore returns the number of hidden rows before row.
func (e *Editorleaf) hiddenRowsBefore(row int) int {
	if e.meta == nil || len(e.meta.Folds) == 0 {
		return 0
	}
	n := 0
	for _, s := range e.foldViewNow().hidden {
		if s.First >= row {
			break
		}
		n += min(s.Last, row-1) - s.First + 1
	}
	return n
}

// revealCursor opens the folds that hide the cursor's row.
func (e *Editorleaf) revealCursor() {
	if e.meta == nil || len(e.meta.Folds) == 0 || !e.rowHidden(e.meta.RowsPos.RowIndex) {
		return
	}
	e.revealRow(e.meta.RowsPos.RowIndex)
}

// revealRow opens the folds that hide row.
func (e *Editorleaf) revealRow(row int) {
	folds, _ := e.foldRanges()
	open := map[buffer.FoldMark]bool{}
	for _, f := range folds {
		if f.Start < row && row <= f.End {
			open[buffer.FoldMark{Row: f.Start, Kind: f.Kind}] = true
		}
	}
	e.removeFolds(func(m buffer.FoldMark) bool { return open[m] })
}

// removeFolds removes the folds for which drop returns true.
func (e *Editorleaf) removeFolds(drop func(buffer.FoldMark) bool) {
	kept := e.meta.Folds[:0]
	for _, m := range e.meta.Folds {
		if !drop(m) {
			kept = append(kept, m)
		}
	}
	if len(kept) != len(e.meta.Folds) {
		e.meta.Folds = kept
		e.foldsChanged()
	}
}

// addFold folds f.
func (e *Editorleaf) addFold(f syntax.Fold) {
	m := buffer.FoldMark{Row: f.Start, Kind: f.Kind}
	if slices.Contains(e.meta.Folds, m) {
		return
	}
	e.meta.Folds = append(e.meta.Folds, m)
	e.meta.FoldsVersion = e.editBuffer.Version()
	e.foldsChanged()
}

// IsFolded reports whether the range f (one of Folds) is folded in this
// view.
func (e *Editorleaf) IsFolded(f syntax.Fold) bool {
	return slices.Contains(e.meta.Folds, buffer.FoldMark{Row: f.Start, Kind: f.Kind})
}

// Folds returns the ranges of the buffer that can be folded, sorted by
// Start, enclosing ranges first (see syntax.Fold).
func (e *Editorleaf) Folds() []syntax.Fold {
	folds, _ := e.foldRanges()
	return folds
}

// ApplyFolds folds the ranges fold and opens the ranges unfold (ranges of
// Folds), at once: for a language's own folding commands (Org's cycling). A
// cursor that ends up hidden goes to the header of the range that hides it.
func (e *Editorleaf) ApplyFolds(fold, unfold []syntax.Fold) {
	e.applyFolds(fold, unfold, true)
}

// applyFolds is ApplyFolds; the cursor is moved off the hidden rows only
// with moveCursor (otherwise revealCursor opens what hides it).
func (e *Editorleaf) applyFolds(fold, unfold []syntax.Fold, moveCursor bool) {
	if e.meta == nil || len(fold)+len(unfold) == 0 {
		return
	}
	open := make(map[buffer.FoldMark]bool, len(unfold))
	for _, f := range unfold {
		open[buffer.FoldMark{Row: f.Start, Kind: f.Kind}] = true
	}
	have := make(map[buffer.FoldMark]bool, len(e.meta.Folds))
	kept := e.meta.Folds[:0]
	for _, m := range e.meta.Folds {
		if open[m] || have[m] {
			continue
		}
		have[m] = true
		kept = append(kept, m)
	}
	for _, f := range fold {
		m := buffer.FoldMark{Row: f.Start, Kind: f.Kind}
		if f.End <= f.Start || have[m] {
			continue
		}
		have[m] = true
		kept = append(kept, m)
	}
	e.meta.Folds = kept
	e.meta.FoldsVersion = e.editBuffer.Version()
	e.foldsChanged()
	if moveCursor {
		e.cursorToShownRow()
	}
}

// startupFolds folds what the view folds when it first shows a buffer
// (newEditorLeaf, setBuffer): the startup state the text asks for (Org's #+STARTUP, see
// syntax.StartupFolder), otherwise the folds saved for the file
// (Meta.RestoredFolds). The cursor is left where it is (a restored or a
// "+LINE" position): the ranges that hide it are opened before the next
// draw (revealCursor).
func (e *Editorleaf) startupFolds() {
	if e.meta == nil || e.meta.FoldsStarted || e.mode != ModeEditor {
		return
	}
	e.meta.FoldsStarted = true
	e.meta.FoldsVersion = e.editBuffer.Version() // nothing is folded yet
	saved := e.meta.RestoredFolds
	e.meta.RestoredFolds = nil

	var startup []syntax.Fold
	if start, ok := syntax.LookupStartupFolder(e.modeName()); ok {
		if folds, ver := e.foldRanges(); ver&1 == 1 { // only with a Folder
			rows := e.editBuffer.Rows()
			src := make([][]byte, rows.Length())
			for i := range src {
				src[i] = []byte((*rows)[i])
			}
			out, asked := start(src, folds)
			if asked {
				e.applyFolds(out, nil, false)
				return
			}
			startup = out
		}
	}
	if len(saved) > 0 {
		// Put as they are: with a language whose ranges come later (an
		// outline), they fold when the ranges arrive.
		e.meta.Folds = append(e.meta.Folds[:0], saved...)
		e.meta.FoldsVersion = e.editBuffer.Version()
		e.foldsChanged()
		return
	}
	e.applyFolds(startup, nil, false)
}

// shiftFolds keeps the header rows of the folds on their rows after c (the
// change listener of the pane). A fold whose header row is taken away is
// dropped; a reset of the text drops them all.
func (e *Editorleaf) shiftFolds(c editbuffer.Change) {
	m := e.meta
	if m == nil {
		return
	}
	m.FoldsVersion = c.Version
	if len(m.Folds) == 0 {
		return
	}
	changed := false
	switch c.Kind {
	case editbuffer.ChangeReset:
		m.Folds = nil
		changed = true

	case editbuffer.ChangeInsert:
		added := c.NewEnd.RowIndex - c.Start.RowIndex
		if added == 0 {
			break
		}
		for i := range m.Folds {
			r := m.Folds[i].Row
			// Rows put before the header (at its first column) push it down.
			if r > c.Start.RowIndex || (r == c.Start.RowIndex && c.Start.ColIndex == 0) {
				m.Folds[i].Row += added
				changed = true
			}
		}

	case editbuffer.ChangeDelete:
		removed := c.OldEnd.RowIndex - c.Start.RowIndex
		if removed == 0 {
			break
		}
		kept := m.Folds[:0]
		for _, f := range m.Folds {
			switch {
			case f.Row > c.OldEnd.RowIndex:
				f.Row -= removed
			case f.Row > c.Start.RowIndex:
				// The header row was joined to the row where the deletion
				// starts. It is still a whole row only when the deletion
				// took whole rows before it.
				if f.Row != c.OldEnd.RowIndex || c.OldEnd.ColIndex != 0 || c.Start.ColIndex != 0 {
					changed = true
					continue
				}
				f.Row = c.Start.RowIndex
			case f.Row == c.Start.RowIndex && c.Start.ColIndex == 0:
				// The header row is deleted from its first column into
				// a row below: its text is gone.
				changed = true
				continue
			default:
				kept = append(kept, f)
				continue
			}
			kept = append(kept, f)
			changed = true
		}
		m.Folds = kept
	}
	if changed {
		e.foldsChanged()
	}
}

// checkFoldsVersion drops the folds of a view that was put aside while the
// buffer changed (setBuffer): the rows they were kept for may be gone.
func (e *Editorleaf) checkFoldsVersion() {
	if e.meta == nil {
		return
	}
	if len(e.meta.Folds) > 0 && e.meta.FoldsVersion != e.editBuffer.Version() {
		e.meta.Folds = nil
	}
	e.meta.FoldsVersion = e.editBuffer.Version()
	e.foldsChanged()
}

// drawFoldMark draws "..." after the last character of a folded header row
// drawn at screen row y (relative to the edit area).
func (e *Editorleaf) drawFoldMark(y, row int) {
	n := e.editBuffer.Rows().Row(row).Length()
	lx, ly, err := e.bsArray.CursorPositionOnScreenLogicalRow(row, n)
	if err != nil {
		return
	}
	x := lx + 1 // after the newline mark
	if ly > 0 {
		x += e.bsArray.GetHangingIndentWidth(row)
	}
	for i := 0; i < 3; i++ {
		e.setCellInEditArea(x+i, y+ly, theme.ColorMarkFold, '.', 1)
	}
}

// ---- Commands ----

// foldAtCursor returns the range the fold commands work on: the first range
// whose header is the cursor's row (the largest one), else the innermost
// range the cursor's row is in. ok is false when there is none.
func (e *Editorleaf) foldAtCursor() (syntax.Fold, bool) {
	folds, _ := e.foldRanges()
	row := e.meta.RowsPos.RowIndex
	var best syntax.Fold
	found := false
	for _, f := range folds {
		if f.End <= f.Start {
			continue
		}
		if f.Start == row {
			return f, true
		}
		if f.Start < row && row <= f.End {
			best, found = f, true // the later, the more inner
		}
	}
	return best, found
}

// noFolds says why nothing was done.
func (e *Editorleaf) noFolds() {
	if folds, _ := e.foldRanges(); len(folds) == 0 {
		gecore.Echo.AddText("No folds")
		return
	}
	gecore.Echo.AddText("No fold here")
}

// FoldToggle folds the range at the cursor, or opens it when it is folded
// (C-c @ C-c).
func (e *Editorleaf) FoldToggle() {
	f, ok := e.foldAtCursor()
	if !ok {
		e.noFolds()
		return
	}
	if e.IsFolded(f) {
		e.unfold(f, false)
		return
	}
	e.fold(f)
}

// FoldHide folds the range at the cursor (C-c @ C-h).
func (e *Editorleaf) FoldHide() {
	f, ok := e.foldAtCursor()
	if !ok {
		e.noFolds()
		return
	}
	e.fold(f)
}

// FoldShow opens the range at the cursor and every range in it (C-c @ C-s).
func (e *Editorleaf) FoldShow() {
	f, ok := e.foldAtCursor()
	if !ok {
		e.noFolds()
		return
	}
	e.unfold(f, true)
}

// FoldHideAll folds every outermost range (C-c @ C-t).
func (e *Editorleaf) FoldHideAll() {
	folds, _ := e.foldRanges()
	if len(folds) == 0 {
		e.noFolds()
		return
	}
	end := -1
	for _, f := range folds {
		if f.End <= f.Start || f.Start <= end {
			continue // in the one before
		}
		e.addFold(f)
		end = f.End
	}
	e.cursorToShownRow()
}

// FoldShowAll opens every range (C-c @ C-a).
func (e *Editorleaf) FoldShowAll() {
	if len(e.meta.Folds) == 0 {
		return
	}
	e.meta.Folds = nil
	e.foldsChanged()
}

// FoldLevel shows the ranges of the levels 1 to n and folds the ranges of
// level n (C-c @ 1 ... 9): their contents are hidden.
func (e *Editorleaf) FoldLevel(n int) {
	folds, _ := e.foldRanges()
	if len(folds) == 0 {
		e.noFolds()
		return
	}
	e.meta.Folds = nil
	for _, f := range folds {
		if f.Level == n && f.End > f.Start {
			e.meta.Folds = append(e.meta.Folds, buffer.FoldMark{Row: f.Start, Kind: f.Kind})
		}
	}
	e.meta.FoldsVersion = e.editBuffer.Version()
	e.foldsChanged()
	e.cursorToShownRow()
}

// fold folds f; a cursor it hides goes to its header row.
func (e *Editorleaf) fold(f syntax.Fold) {
	e.addFold(f)
	e.cursorToShownRow()
}

// unfold opens f, and with inner every range in it.
func (e *Editorleaf) unfold(f syntax.Fold, inner bool) {
	e.removeFolds(func(m buffer.FoldMark) bool {
		if m.Row == f.Start && m.Kind == f.Kind {
			return true
		}
		return inner && f.Start <= m.Row && m.Row <= f.End
	})
}

// cursorToShownRow moves a cursor that folding hid to the nearest row above
// it that is shown: the header of the range that hides it.
func (e *Editorleaf) cursorToShownRow() {
	row := e.meta.RowsPos.RowIndex
	if !e.rowHidden(row) {
		return
	}
	r := e.prevVisibleRow(row)
	if r < 0 {
		r = max(e.nextVisibleRow(row), 0)
	}
	e.meta.RowsPos = editbuffer.RowsPos{RowIndex: r}
	e.meta.PrevScreenPos.Col = 0
	e.rememberColumn()
}

// foldCommands are the ESC x commands of folding.
func (e *Editorleaf) foldCommands() []*Command {
	simple := func(name, desc string, run func()) *Command {
		return &Command{
			CommandName:        name,
			CommandDescription: desc,
			Run: func(context.Context, []string) (bool, error) {
				run()
				return true, nil
			},
		}
	}
	level := &Command{
		CommandName:        "fold-level",
		CommandDescription: "Show the ranges down to level N and fold the deeper ones",
	}
	level.Run = func(ctx context.Context, args []string) (bool, error) {
		n, err := strconv.Atoi(strings.TrimSpace(commandText(args, level.CommandName)))
		if err != nil || n < 1 {
			gecore.Echo.AddText("Usage: fold-level N")
			return true, nil
		}
		e.FoldLevel(n)
		return true, nil
	}
	return []*Command{
		simple("fold-toggle", "Fold the range at the cursor, or open it", e.FoldToggle),
		simple("fold-hide", "Fold the range at the cursor", e.FoldHide),
		simple("fold-show", "Open the range at the cursor and the ranges in it", e.FoldShow),
		simple("fold-hide-all", "Fold every outermost range", e.FoldHideAll),
		simple("fold-show-all", "Open every folded range", e.FoldShowAll),
		level,
	}
}
