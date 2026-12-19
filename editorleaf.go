// Editor Struct implements the gecore.tree.Leaf interface

package editorleaf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/diagnostic"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/spell"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/define"
	"github.com/ge-editor/gecore/graphics"
	"github.com/ge-editor/gecore/marks"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/locale"
	"github.com/ge-editor/theme"
	"github.com/ge-editor/utils"
)

const (
	verticalThreshold = 5
)

var (
	// Initialization has been moved to the newEditor function
	// BufferSets, _ = buffer.NewBufferSets(gecore.Files)
	BufferSets *buffer.BufferSets
)

func newEditorLeaf() *Editorleaf {
	if BufferSets == nil {
		var err error
		// Standard input ("cat file | ge") becomes the first buffer.
		stdinName := ""
		if gecore.StdinRead {
			stdinName = "*stdin*"
		}
		BufferSets, err = buffer.NewBufferSetsFromStdin(gecore.Files, stdinName, gecore.Stdin)
		gecore.Stdin = nil // now held by the buffer

		// "ge +LINE[:COLUMN] file" / "cat f | ge +LINE"
		for i, pos := range gecore.FilePositions {
			if pos.Line > 0 && BufferSets != nil {
				BufferSets.SetStartPosition(gecore.Files[i], pos.Line, pos.Col)
			}
		}
		if pos := gecore.StdinPosition; pos.Line > 0 && stdinName != "" && BufferSets != nil {
			BufferSets.SetStartPositionByBase(stdinName, pos.Line, pos.Col)
		}
		if gecore.StdinErr != nil {
			err = errors.Join(err, fmt.Errorf("reading stdin: %w", gecore.StdinErr))
		}
		if err != nil {
			gelog.Error(err.Error())
			gecore.Echo.AddText(err.Error()).WithStyle(theme.ColorEchoRed)
		}

		gecore.QuitGuardManager.Register(NewQuitGuard(BufferSets), gecore.GuardWaitResolved)
	}
	e := &Editorleaf{
		screen:     screen.Get(),
		editBuffer: (*BufferSets)[0].EditBuffer,
		meta:       (*BufferSets)[0].PopMeta(),
		mode:       ModeEditor,
		locale:     locale.New(),

		initialBuffer: true,
	}
	e.bsArray = NewBoundariesArray(e)
	e.InitTreesitter()
	e.startupFolds()

	return e
}

// --------------------
// Editor implement gecore Leaf interface
// --------------------

// Editorleaf Struct implements the gecore.tree.Leaf interface
type Editorleaf struct {
	parentLeafType tree.LeafType
	screen         *screen.Screen
	active         bool

	viewArea screen.Rect // include mode line
	editArea screen.Rect

	verticalThreshold int // Changes depending on screen size

	editBuffer *editbuffer.EditBuffer
	meta       *buffer.Meta

	// initialBuffer is true while the pane shows the buffer newEditorLeaf
	// gave it (the most recently used one, which may be of another
	// workspace) and no buffer was chosen for it yet (setBuffer). See
	// noteBuffersOfRootTree.
	initialBuffer bool

	mode Mode
	// treesitter
	// syntaxUnsubscribe removes this editor's HighlightLayer from the
	// syntax.Worker of its buffer, if InitTreesitter() subscribed to one
	// because the buffer's lang.Mode has a registered syntax.Parser. nil
	// otherwise. The Worker itself belongs to the EditBuffer and is
	// stopped by syntax.Release when the buffer is removed from BufferSets.
	// Called and cleared in WillCloseTreesitter.
	syntaxUnsubscribe func()

	// diagnosticUnsubscribe removes this editor's HighlightLayer from the
	// diagnostics of its buffer (package diagnostic). Subscribed and
	// cleared together with syntaxUnsubscribe.
	diagnosticUnsubscribe func()

	// spellUnsubscribe removes this editor's HighlightLayer from the
	// misspelled words of its buffer (package spell). Subscribed and cleared
	// together with syntaxUnsubscribe.
	spellUnsubscribe func()

	// searchUnsubscribe removes the listener that makes the search results
	// follow the edits of the buffer. Subscribed and cleared together with
	// syntaxUnsubscribe.
	searchUnsubscribe func()

	// layoutUnsubscribe removes the listener that keeps bsArray in step with
	// the edits of the buffer (layout_change.go). Subscribed and cleared
	// together with syntaxUnsubscribe.
	layoutUnsubscribe func()

	bsArray BoundariesArray // boundaries array of logical row

	// Sticky Scroll (sticky.go). stickyDrawing is true while its rows are
	// painted: setCellInEditArea / fillInEditArea then use its background.
	sticky        stickyState
	stickyDrawing bool

	keyDispatcher *keychord.RootNode

	// modeKeymaps are the keymaps of the language modes (RegisterModeKeymap)
	// for this editor, by normalized mode name, made when first needed.
	modeKeymaps map[string]*keychord.RootNode

	// foldCache: see foldRanges. foldGen changes with the folds of the
	// view, foldView is what they hide (fold.go).
	foldCache foldCache
	foldGen   uint64
	foldView  foldView

	// concealOff turns the concealing off (conceal.go).
	concealOff bool

	// The embedded contents (embed_layout.go): embedSource shows the
	// references as text in this view; embedGen changes with what the view
	// shows of them (paneState); shownImages are the images the last draw
	// put on the screen.
	embedSource bool
	embedGen    uint64
	shownImages []graphics.ID
	// embedLineRow is the row Meta.EmbedLine was set for (embed_cursor.go):
	// on another row the cursor is on the first display line of a block.
	embedLineRow int

	lineNumberWidth int

	// cursorLineRow1 is the edit-area row (relative, 1-based; 0 = none) of
	// the logical row that has the cursor, in the draw in progress. Cells on
	// it get the cursor-line background (see cursorLineStyle). It is 1-based
	// so that the zero value of a new Editorleaf means "no cursor line".
	cursorLineRow1 int

	// markKey is the state the LayerMark spans were last built from.
	markKey markHighlightKey

	// multi is the multicursor mode of this editor (see multicursor.go).
	multi multiCursor
	// multiHideCursor is non-zero while the real cursor is hidden. It is
	// read by the draw goroutine, so it is accessed with sync/atomic.
	multiHideCursor int32

	// caseSel is the case-select mode of this editor (see case_select.go).
	caseSel caseSelection

	locale locale.Locale // Locale interface

	// What the pane drew last (see pane_redraw.go): the frame it is on the
	// screen since (0: not drawn completely), the state it drew, and where
	// it put the terminal's cursor.
	shownFrame  uint64
	drawnState  paneState
	shownCursor shownCursor

	// frame is what a draw reads for every cell but does not change during
	// the draw. It is set at the start of drawEditorleaf; only the drawing
	// (not the layout, which is also computed outside of a draw) reads it.
	frame drawFrame
}

// drawFrame holds the values of the language mode the cells of a draw are
// drawn with, read once for the draw instead of once for every cell.
type drawFrame struct {
	// columnLimit is the recommended column width, where the overflow
	// background starts; math.MaxInt (no such area) in a minibuffer.
	columnLimit            int
	pageLineCount          int
	showTrailingWhitespace bool
}

func (e *Editorleaf) newDrawFrame() drawFrame {
	m := *e.editBuffer.GetLangMode()
	f := drawFrame{
		columnLimit:            m.RecommendedColumnWidth(),
		pageLineCount:          m.PageLineCount(),
		showTrailingWhitespace: m.ShowTrailingWhitespace(),
	}
	if e.mode == ModeMinibuffer {
		f.columnLimit = math.MaxInt
	}
	if f.pageLineCount <= 0 {
		f.pageLineCount = math.MaxInt // (it was a division by zero)
	}
	return f
}

func (e *Editorleaf) SetKeyDispatcher(km *keychord.RootNode) {
	e.keyDispatcher = km
}

// lastEditedEditor is the editor (not a minibuffer) that got keys last. A
// request to open a file from another pane (the explorer) is handled by it.
var lastEditedEditor *Editorleaf

func (e *Editorleaf) DispatchKey(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
	if e.mode == ModeEditor {
		lastEditedEditor = e
	}
	if e.keyDispatcher == nil {
		return "", keychord.DispatchNotFound
	}

	before := e.meta.RowsPos
	// The undo history of the buffer the key starts in (the command may
	// switch to another one), and whether the command edits it.
	var undo *editbuffer.UndoStack
	var undoGen uint64
	if e.editBuffer != nil && e.editBuffer.UndoAction != nil {
		undo = e.editBuffer.UndoAction
		undoGen = undo.Gen()
	}

	// The keys of the language mode of the buffer come first.
	s, res := e.dispatchKeymaps(ev)
	switch res {
	case keychord.DispatchNotFound:
		// An unbound Ctrl/Alt/Meta combination is not text: do not insert
		// its character (Alt+Enter must not type "m"). A key that has no
		// text (Insert, the function keys, ...) types nothing either.
		if s := ev.Str(); s != "" && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt|tcell.ModMeta) == 0 {
			e.TypeString(s) // typed text: consecutive typing is one undo step
			// A trigger character of the language server ("." ...)
			// opens the completion list.
			e.triggerCompletion(s)
		}
	case keychord.DispatchPrefix:
	case keychord.DispatchExecuted:
	case keychord.DispatchInvalidAfterPrefix:
	}

	// The end of a command that did not edit (a cursor movement, setting
	// the mark, switching the buffer ...) ends the undo step being typed:
	// what is typed after it is a new step, even at the same place.
	if undo != nil && res != keychord.DispatchPrefix && undo.Gen() == undoGen {
		undo.Seal()
	}

	// The cursor arrived somewhere: show the diagnostic that is there.
	if e.meta.RowsPos != before { // e.meta is never nil (see setBuffer)
		e.echoDiagnosticAtCursor()
	}
	// On an embedded content: its state (embed_info.go).
	e.echoEmbedAtCursor()

	return s, res
}

// --------------------
// Methods of gecore Leaf interface
// --------------------

func (e *Editorleaf) LeafType() tree.LeafType {
	return e.parentLeafType
}

func (e *Editorleaf) Resize(viewArea screen.Rect) {
	needRestBoundary := false
	if e.viewArea.Width != viewArea.Width {
		needRestBoundary = true
	}

	e.viewArea = viewArea
	e.editArea = viewArea
	if e.mode != ModeEditor {
		e.verticalThreshold = 0
	} else {
		if !e.rightmost() {
			e.editArea.Width -= 1 // right bar
		}
		e.editArea.Height -= 1 // status
		e.verticalThreshold = utils.Threshold(verticalThreshold, e.editArea.Height)
	}

	if needRestBoundary {
		e.bsArray.ClearAll()
		// e.Draw() // Need call self drawing
	}
}

func (e *Editorleaf) Draw(ctx context.Context) bool {
	// The spell and diagnostic layers follow the edits once per command,
	// here (before anything is read from them).
	spell.Flush()
	diagnostic.Flush()

	// A pane of the tree whose cells are still on the screen and that would
	// draw the same thing again is left as it is (see pane_redraw.go).
	inTree := e.mode == ModeEditor
	var gen uint64
	if inTree {
		gen = screen.RedrawGeneration() // before anything is read
		e.refreshMarkHighlights()       // marks set elsewhere (another pane)
		e.revealCursor()                // the cursor got into a folded range
		if screen.PaneCellsIntact(e.shownFrame) && e.paneState(gen) == e.drawnState {
			e.shownFrame = screen.Frame()
			e.replayCursor()
			e.touchShownImages() // its images are still on the screen
			return false
		}
	}

	e.shownFrame = 0 // until it is drawn completely
	e.shownImages = e.shownImages[:0]
	if e.drawEditorleaf(ctx) {
		return true
	}
	e.drawRightBar()
	if inTree {
		// What was drawn: the state after the draw (it may scroll).
		e.drawnState = e.paneState(gen)
		e.shownFrame = screen.Frame()
	}
	return false
}

// Kill closes the buffer of this leaf: C-x k.
//
// The buffers are shared by all the workspaces, but closing one is not: it is
// closed in the workspace of this leaf, in all the RootTrees of it, and the
// workspaces that show the buffer in a pane of theirs keep it. The buffer is
// really closed (removed from BufferSets) only when no other workspace shows it.
//
// A pane that showed the closed buffer goes back to the buffer that was shown
// in its own workspace before (bufferToGoBackTo), never to one that only
// another workspace used; a workspace that has none gets a new "unnamed" of
// its own.
func (e *Editorleaf) Kill(leaf tree.Leaf, isActive bool) tree.Leaf {
	killTargetBuf := e.editBuffer
	w := workspaceOfLeaf(e)

	// The panes that show the buffer: those of this workspace are replaced,
	// those of the other workspaces keep it.
	var toReplace []*Editorleaf
	shownElsewhere := false
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		le, ok := l.(*Editorleaf)
		if !ok || le.editBuffer != killTargetBuf {
			return true
		}
		if w == nil || workspaceOfLeaf(le) == w {
			toReplace = append(toReplace, le)
		} else {
			shownElsewhere = true
		}
		return true
	})

	// The "unnamed" buffer the panes go to when there is no other one is
	// made before anything is closed: if it cannot be made, nothing is (a
	// pane must not be left showing a buffer that was released).
	var fresh *editbuffer.EditBuffer
	if len(toReplace) > 0 && bufferToGoBackTo(w, killTargetBuf) == nil {
		var err error
		if fresh, err = BufferSets.NewUnnamed(); err != nil {
			gecore.Echo.AddText(err.Error())
			return leaf
		}
	}

	// Save the view state (cursor position, folds) of the file being closed.
	if BufferSets.BufferSet(killTargetBuf) != nil {
		saveStateIfFile(killTargetBuf, e.meta)
	}

	if shownElsewhere {
		// Closed here only. The views that are left go to the buffer set, so
		// that the cursor is where it was when the buffer is opened again.
		if bs := BufferSets.BufferSet(killTargetBuf); bs != nil {
			for _, le := range toReplace {
				bs.PushMeta(le.meta)
			}
		}
	} else {
		BufferSets.RemoveByBufferFile(killTargetBuf)
	}
	forgetBufferInWorkspace(w, killTargetBuf)

	for _, le := range toReplace {
		next := bufferToGoBackTo(w, killTargetBuf)
		if next == nil {
			next = fresh // made above when there was no buffer to go back to
		}
		if next == nil { // not expected: the buffer found above is still open
			var err error
			if fresh, err = BufferSets.NewUnnamed(); err != nil {
				gecore.Echo.AddText(err.Error())
				return leaf
			}
			next = fresh
		}
		le.setBuffer(next, BufferSets.GetMeta(next))
	}

	return leaf
}

func (e *Editorleaf) Active(a bool) {
	e.active = a
	if a {
		// The buffer of the leaf that gets the focus is the most recently
		// used one (this does nothing for a buffer that is not in BufferSets,
		// such as the minibuffer's).
		BufferSets.Touch(e.editBuffer)
		e.noteBufferShown()
	}
}

func (e *Editorleaf) IsActive() bool {
	return e.active
}

func (e *Editorleaf) Resume() {
}

func (e *Editorleaf) Init() {
}

func (e *Editorleaf) WillClose() {
	e.WillCloseTreesitter()
}

func (e *Editorleaf) MinibufferMode(mode Mode) {
	e.mode = mode
}

// --------------------
// SyncEditor
// undo/redo also needs to be synchronized
// --------------------

/*
The diff between before and after the formatter needs to be expressed
in the following form:

[]EditOp{
 Insert{},
 Delete{},
 Replace{},
}
*/

type syncType int

const (
	INSERT syncType = iota
	DELETE
)

// syncCursorAndBufferForEdit adjusts cursor positions and buffer boundaries based on the type of edit (insert or delete).
func (e *Editorleaf) syncCursorAndBufferForEdit(sync syncType, start, end editbuffer.RowsPos) {
	// Ensure start is before end; swap if necessary.
	if start.RowIndex > end.RowIndex || (start.RowIndex == end.RowIndex && start.ColIndex > end.ColIndex) {
		start, end = end, start
	}

	// Synchronize cursor positions in the buffer sets associated with the edited file.
	for _, buffSet := range *BufferSets {
		for _, meta := range buffSet.GetMetas() {
			// Adjust cursor based on the type of edit.
			switch sync {
			case INSERT:

				// Skip if this buffer set is not linked to the file being edited.
				if buffSet.EditBuffer != e.editBuffer {
					continue
				}
				meta.RowsPos.AdjustForInsertion(start, end)
			case DELETE:

				// Skip if this buffer set is not linked to the file being edited.
				if buffSet.EditBuffer != e.editBuffer {
					continue
				}
				meta.RowsPos.AdjustForDeletion(start, end)
			}
		}
		break
	}

	// Synchronize cursor positions and buffer boundaries in other editors linked to the same file.
	tree.ForEachLeafAll(func(leaf tree.Leaf) bool {
		editor, ok := leaf.(*Editorleaf)
		if !ok {
			return true
		}

		// Skip if the editor is linked to a different file or is the current editor.
		if editor.editBuffer != e.editBuffer {
			return true
		}

		// The cursors of the multicursor mode stay at the same text.
		editor.adjustMultiCursors(sync, start, end)

		switch sync {
		case INSERT:

			if editor != e {
				editor.meta.RowsPos.AdjustForInsertion(start, end)
				// The boundaries (editor.bsArray) are not touched here: every
				// caller has done them for all the editors (ForEachLeafAll),
				// and doing it here too counted the rows twice for the
				// other editors of the same file.
			}
		case DELETE:

			if editor != e {
				editor.meta.RowsPos.AdjustForDeletion(start, end)
				// The boundaries are not touched here; see INSERT.
			}
		}

		return true
	})

	// Keep the marks of the edited file at the same text.
	// (The condition used to be inverted: it adjusted the marks of the other
	// files and skipped the marks of this one.) Marks that were loaded from
	// marks.json are StoredMarks: they are replaced by the editor's Mark
	// when they are adjusted, because a StoredMark has no position to move.
	path := e.editBuffer.GetPath()
	marks.Marks.Update(func(list []marks.Mark) ([]marks.Mark, bool) {
		changed := false
		out := make([]marks.Mark, 0, len(list))
		for _, a := range list {
			m := toEditorMark(a)
			if m == nil || m.ExtraData == nil || !sameMarkFile(m.FilePath, path) {
				out = append(out, a)
				continue
			}

			switch sync {
			case INSERT:
				m.AdjustForInsertion(start, end)
			case DELETE:
				if m.IsInDeletionRange(start, end) {
					changed = true
					continue // the marked text was deleted: drop the mark
				}
				m.AdjustForDeletion(start, end)
			}
			changed = true
			out = append(out, m)
		}
		return out, changed
	})
}

// --------------------
//
// --------------------

func (e *Editorleaf) GetBuffers() *buffer.BufferSets {
	return BufferSets
}

// Convert rune to displaying string on mode line
// Conversion target:
//   - control code: ^X
//   - newline code
//
// Line feed code is depending the editing buffer newline
func (e *Editorleaf) RuneStatus(ch rune) string {
	switch {
	case ch == define.DEL:
		return "^?"

	case ch == '\t':
		return `\t`

	case ch == '\n':
		switch e.editBuffer.GetNewLine() {
		case editbuffer.NewlineTypeLF:
			return `\n`
		case editbuffer.NewlineTypeCRLF:
			return `\r\n`
		case editbuffer.NewlineTypeCR:
			return `\r`
		default:
			return "UNKNOWN"
		}

	case ch < 32:
		// ^A to ^Z
		var b [2]byte
		b[0] = '^'
		b[1] = byte(ch + 64)
		return string(b[:])

	default:
		return string(ch)
	}
}

func (e *Editorleaf) moveCursor(x, y int) {
	e.meta.ScreenPos.Col = x
	e.meta.ScreenPos.Row = y
	gecore.Echo.AddText("")
	e.drawCursorAt(x, y)
}

// Use Editor.editArea as relative coordinates
func (e *Editorleaf) drawCursorAt(x, y int) {
	_, iy, err := e.bsArray.CursorPositionOnScreenLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	if err != nil {
		gecore.Echo.AddText(err.Error())
		e.meta.ClampRowsPos(e.editBuffer)
	}

	e.showCursorAt(x, y, iy)
}

// showCursorAt is drawCursorAt for a caller that knows the logical row of the
// cursor in its row (lcy): the wrapped logical rows start after the hanging
// indent.
func (e *Editorleaf) showCursorAt(x, y, lcy int) {
	hangingIndentWidth := 0
	if lcy > 0 {
		hangingIndentWidth = e.bsArray.GetHangingIndentWidth(e.meta.RowsPos.RowIndex)
	}
	if e.active {
		if atomic.LoadInt32(&e.multiHideCursor) != 0 {
			// Only the cursors of the multicursor mode are shown.
			e.screen.Screen.ShowCursor(-1, -1)
			e.shownCursor = shownCursor{hidden: true, valid: true}
		} else {
			cx, cy := e.editArea.X+x+e.lineNumberWidth+hangingIndentWidth, e.editArea.Y+y
			e.screen.ShowCursor(cx, cy)
			e.shownCursor = shownCursor{x: cx, y: cy, valid: true}
		}
	}
}

// Editor.editArea as relative coordinates
func (e *Editorleaf) setCellInEditArea(x, y int, style tcell.Style, ch rune, chWidth int) {
	// x is relative to the text area (the edit area without the line
	// numbers), see fillInEditArea.
	if y < 0 || x < 0 || y >= e.editArea.Height || x >= e.editArea.Width-e.lineNumberWidth {
		return
	}
	if chWidth == 0 {
		return // takes no cell: a concealed character (conceal.go)
	}

	px := x + e.editArea.X + e.lineNumberWidth

	style = e.cursorLineStyle(x, y, chWidth, style)
	if e.stickyDrawing {
		style = style.Background(stickyBackground)
	}

	e.screen.SetContent(px, y+e.editArea.Y, ch, nil, style)
	// Wide char and Tab
	for i := 1; i < chWidth; i++ {
		e.screen.SetContent(px+i, y+e.editArea.Y, 0, nil, style)
	}
}

func (e *Editorleaf) editAreaYPosition(y int) int {
	if y < 0 {
		return -1
	}
	if y >= e.editArea.Height {
		return 1
	}
	return 0
}

// Editor.editArea as relative coordinates
func (e *Editorleaf) fillInEditArea(
	rect screen.Rect,
	r rune,
	style tcell.Style,
) {
	// The text area is the edit area without the line numbers: x is
	// relative to its left edge, and nothing is written beyond its right
	// edge. (The fill below the last row was given the width of the whole
	// edit area and went on into the pane on the right by the width of the
	// line numbers; that pane drew itself again after it every time.)
	contentWidth := e.editArea.Width - e.lineNumberWidth
	if rect.Y < 0 || rect.Y >= e.editArea.Height ||
		rect.X < 0 || rect.X >= contentWidth ||
		rect.Width <= 0 {
		return
	}
	rect.Width = min(rect.Width, contentWidth-rect.X)
	rect.Height = min(rect.Height, e.editArea.Height-rect.Y)

	columnLimit := e.frame.columnLimit // math.MaxInt in a minibuffer

	if e.stickyDrawing {
		style = style.Background(stickyBackground)
	}

	// screen absolute position
	screenX := rect.X + e.editArea.X + e.lineNumberWidth
	screenY := rect.Y + e.editArea.Y

	overflowStyle := style.Background(theme.ColorColumnLimitOverflowBackground)

	// The cursor row: the background is the cursor-line color, and the
	// area beyond the recommended column width has its own.
	if rect.Height == 1 && rect.Y == e.cursorLineRow1-1 &&
		style.Background(theme.ColorDefaultBackground) == style {
		style = style.Background(theme.ColorCursorLineBackground)
		overflowStyle = style.Background(theme.ColorCursorLineColumnOverBackground)
	}

	// Fits within the recommended column width
	if rect.X+rect.Width <= columnLimit {
		rect.X = screenX
		rect.Y = screenY
		e.screen.FillRect(rect, r, style)
		return
	}

	// Over Recommended Column Width
	if rect.X >= columnLimit {
		rect.X = screenX
		rect.Y = screenY
		e.screen.FillRect(rect, r, overflowStyle)
		return
	}

	// Straddles the recommended column width
	leftWidth := columnLimit - rect.X
	rightWidth := rect.Width - leftWidth

	left := rect
	left.X = screenX
	left.Y = screenY
	left.Width = leftWidth
	e.screen.FillRect(left, r, style)

	right := rect
	right.X = screenX + leftWidth
	right.Y = screenY
	right.Width = rightWidth
	e.screen.FillRect(right, r, overflowStyle)
}

// Returns bool whether it is the rightmost view
func (e *Editorleaf) rightmost() bool {
	// No right border is needed because line numbers are displayed
	return true
}

func (e *Editorleaf) drawRightBar() {
	if e.rightmost() || e.mode != ModeEditor {
		return
	}

	x := e.viewArea.X + e.viewArea.Width - 1
	for y := e.viewArea.Y; y < e.viewArea.Y+e.viewArea.Height-1; y++ {
		e.screen.SetContent(x, y, ' ', nil, theme.ColorRightbar)
	}
}

// Draw the screen based on Editor.currentRowIndex, logical row position logicalCY, and cursor position Editor.Cy
func (e *Editorleaf) drawEditorleaf(ctx context.Context) bool {
	e.frame = e.newDrawFrame()

	if e.mode == ModeEditor {
		// A space on each side of the number: the cells of the gutter marks
		// (see gutter.go).
		lineNumberWidth := digitsScreenWidth(e.RowsLength()) + 2
		// The display width for the number of rows has been changed.
		if lineNumberWidth != e.lineNumberWidth {
			e.lineNumberWidth = lineNumberWidth
			e.bsArray.ClearAll()
		}
	} else {
		e.lineNumberWidth = 0
	}

	Width, Height := e.editArea.Width, e.editArea.Height

	// Keep the spans of the marks (highlight.LayerMark) up to date.
	e.refreshMarkHighlights()

	// Cursor position in draw view
	_, Cy := e.meta.ScreenPos.Col, e.meta.ScreenPos.Row // ...

	// Cursor position in logical row
	if e.bsArray.NeedsCompute(e.meta.RowsPos.RowIndex) {
		_, canceled := e.drawLineWithCompute(ctx, 0, e.meta.RowsPos.RowIndex, -1, false)

		if canceled {
			return true
		}
	}
	Lcx, Lcy, err := e.bsArray.CursorPositionOnScreenLogicalRow(e.meta.RowsPos.RowIndex, e.meta.RowsPos.ColIndex)
	if err != nil {
		gecore.Echo.AddText(err.Error())
		e.meta.ClampRowsPos(e.editBuffer)
		_, Cy = e.meta.ScreenPos.Col, e.meta.ScreenPos.Row // ...
	}
	// The previous meta.Cursor needs to be saved before advancing.

	totalLogicalRowIfInHeight := 0
	totalRowAboveCursor := -1
	isAll := false
	// Folded rows are not drawn: what counts is the rows that are shown.
	hiddenAbove := e.hiddenRowsBefore(e.meta.RowsPos.RowIndex)
	shownRows := e.editBuffer.Rows().Length() - e.hiddenRowsBefore(e.editBuffer.Rows().Length())
	if e.meta.RowsPos.RowIndex-hiddenAbove <= Height || shownRows <= Height {
		isAll = true
		for rowIndex := 0; rowIndex < e.editBuffer.Rows().Length(); rowIndex++ {
			if e.rowHidden(rowIndex) {
				continue
			}
			if rowIndex == e.meta.RowsPos.RowIndex {
				totalRowAboveCursor = totalLogicalRowIfInHeight + Lcy
			}

			if e.bsArray.NeedsCompute(rowIndex) {
				_, canceled := e.drawLineWithCompute(ctx, 0, rowIndex, -1, false)
				if canceled {
					return true
				}
			}
			totalLogicalRowIfInHeight += e.bsArray.laidOutLen(rowIndex)

			if totalLogicalRowIfInHeight > Height {
				totalLogicalRowIfInHeight = -1
				isAll = false
				break
			}
		}
	}

	if isAll {
		// Adjust so that no gap appears above the first row
		Cy = totalRowAboveCursor
		e.meta.StartDrawRowIndex = 0
		e.meta.StartDrawLogicalIndex = 0
	} else {
		// cursor is below verticalThreshold
		if Cy >= Height-e.verticalThreshold {
			Cy = Height - e.verticalThreshold - 1
		}

		// cursor is above verticalThreshold
		if Cy < e.verticalThreshold {
			Cy = e.verticalThreshold
		}

		if totalRowAboveCursor >= 0 && Cy > totalRowAboveCursor {
			Cy = totalRowAboveCursor
		}

	}

	// The logical row of the cursor is drawn with a background color.
	if e.mode == ModeEditor {
		e.cursorLineRow1 = Cy + 1
	} else {
		e.cursorLineRow1 = 0
	}

	// Cursor row
	rowIndex := e.meta.RowsPos.RowIndex
	y := Cy - Lcy
	if e.bsArray.NeedsCompute(rowIndex) {
		_, canceled := e.drawLineWithCompute(ctx, y, rowIndex, Lcy, true)
		if canceled {
			return true
		}
	} else {
		_, canceled := e.drawLine(ctx, y, rowIndex, Lcy)
		if canceled {
			return true
		}
	}
	if e.foldedHeader(rowIndex) {
		e.drawFoldMark(y, rowIndex)
	}

	// From the cursor position to up
	rowIndex--
	for ; rowIndex >= 0 && y >= 0; rowIndex-- {
		if e.rowHidden(rowIndex) {
			continue
		}
		if e.bsArray.NeedsCompute(rowIndex) {
			_, canceled := e.drawLineWithCompute(ctx, y, rowIndex, -1, false)
			if canceled {
				return true
			}
		}
		y -= e.bsArray.laidOutLen(rowIndex)
		_, canceled := e.drawLine(ctx, y, rowIndex, -1)
		if canceled {
			return true
		}
		if e.foldedHeader(rowIndex) {
			e.drawFoldMark(y, rowIndex)
		}
	}

	// From the cursor position to down
	rowIndex = e.meta.RowsPos.RowIndex
	y = Cy + (e.bsArray.laidOutLen(rowIndex) - Lcy)
	rowIndex++
	for ; rowIndex < e.RowsLength() && y < Height; rowIndex++ {
		if e.rowHidden(rowIndex) {
			continue
		}
		if e.bsArray.NeedsCompute(rowIndex) {
			_, canceled := e.drawLineWithCompute(ctx, y, rowIndex, -1, true)
			if canceled {
				return true
			}
		} else {
			_, canceled := e.drawLine(ctx, y, rowIndex, -1)
			if canceled {
				return true
			}
		}
		if e.foldedHeader(rowIndex) {
			e.drawFoldMark(y, rowIndex)
		}
		y += e.bsArray.laidOutLen(rowIndex)
	}

	///////////////////////////////////////

	// clear remaining area
	h := Height - y
	if h > 0 {
		e.fillInEditArea(screen.Rect{
			X:      0,
			Y:      y,
			Width:  Width,
			Height: h,
		}, 0, theme.ColorDefault)

		// line number area
		e.screen.FillRect(screen.Rect{
			X:      e.editArea.X,
			Y:      e.editArea.Y + y,
			Width:  e.lineNumberWidth,
			Height: h,
		}, 0, theme.ColorLineNumber)
	}

	///////////////////////////////////////

	e.meta.ScreenPos.Col, e.meta.ScreenPos.Row = Lcx, Cy
	if err == nil {
		// Lcy is the logical row of the cursor: no need to look it up again.
		e.showCursorAt(Lcx, Cy, Lcy)
	} else {
		e.drawCursorAt(Lcx, Cy) // the cursor was clamped: look it up
	}

	e.drawSticky(ctx) // Sticky Scroll rows over the top (sticky.go)

	// Calculate the number of cursor digits to display on the mode line
	e.meta.ModelineCx = Lcx + 1
	for i := 0; i < Lcy; i++ {
		e.meta.ModelineCx += e.bsArray.Boundary(e.meta.RowsPos.RowIndex, i).LogicalRowWidth
	}
	e.drawModeline()

	return false
}

// digitsScreenWidth returns the number of decimal digits in n, with a minimum of minLineNumberCount for non-zero n.
func digitsScreenWidth(n int) int {
	const minLineNumberCount = 4

	if n == 0 {
		return 1
	}
	if n < 0 {
		n = -n
	}
	count := 0
	for n > 0 {
		n /= 10
		count++
	}

	if count < minLineNumberCount {
		count = minLineNumberCount
	}
	return count
}

// detectHangingIndent returns the display width of the indent of rowIndex,
// and the width of the bullet that follows it (true when there is one).
func (e *Editorleaf) detectHangingIndent(rowIndex int) (int, int, bool) {
	indentWidth := 0

	lines := e.editBuffer.Rows()
	rowBytes := lines.Row(rowIndex).Length()

	colIndex := 0
	totalCellWidthForTab := 0
	bytePosOfRow := 0
	for bytePosOfRow < rowBytes {
		r, size, ok := lines.Row(rowIndex).DecodeRune(bytePosOfRow)
		if !ok {
			return 0, 0, false
		}

		// Do not convert this into a switch statement
		width := 0
		if r == '\t' {
			width = utils.TabWidth(totalCellWidthForTab, e.editBuffer.GetTabWidth())
		} else if r == ' ' {
			width = utils.RuneWidth(r)
		} else {
			break
		}

		totalCellWidthForTab += width
		bytePosOfRow += size
		colIndex++
		indentWidth += width
	}

	for _, b := range e.locale.Bullets() {
		if bytes.HasPrefix(lines.Row(rowIndex).Bytes()[bytePosOfRow:], b.Marker) {
			return indentWidth, b.Width, true
		}
	}

	return indentWidth, 0, false
}

type vLines struct {
	r *editbuffer.Row_

	// RowLength returns the virtual byte length of a row.
	//
	// One byte is added for the virtual line terminator:
	//   - LF for a non-final row
	//   - EOF for the final row
	rowLength int

	// RowsLength returns the number of physical rows.
	rowsLength int

	isFinalRow bool
}

// DecodeRune decodes a rune at the specified virtual byte position.
//
// At the physical row end, a virtual line terminator is returned:
//   - LF for a non-final row
//   - EOF for the final row
func (vl vLines) DecodeRune(bytePos int) (rune, int, bool) {
	// The physical row end is represented virtually by
	// LF or EOF.
	if bytePos == vl.rowLength-1 {
		if vl.isFinalRow {
			return define.EOF, 1, true
		}
		return '\n', 1, true
	}

	return vl.r.DecodeRune(bytePos)
}

// String returns the contents of the physical row
// without the virtual line terminator.
func (vl vLines) String() string {
	return string(vl.r.Bytes())
}

// Editor.editArea as relative coordinates
func (e *Editorleaf) isColumnOver(x, y int, chWidth int) bool {
	if y < 0 || x < 0 || y >= e.editArea.Height || x >= e.editArea.Width {
		return false
	}

	// math.MaxInt in a minibuffer: never over
	columnLimit := e.frame.columnLimit
	return x >= columnLimit || (chWidth > 1 && x == columnLimit-1)
}

// columnOverStyle returns the style of the cell at (x, y) of the edit area
// (relative coordinates, like isColumnOver): beyond the recommended column
// width a cell whose background is the default one gets
// theme.ColorColumnLimitOverflowBackground. A cell with a background of its
// own (search results, marks, ...) is kept, or it would not be seen there.
//
// "has background c" is tested by setting c and comparing: tcell.Style is
// comparable, and setting the color it already has changes nothing (see
// cursorLineStyle).
func (e *Editorleaf) columnOverStyle(x, y, chWidth int, style tcell.Style) tcell.Style {
	if !e.isColumnOver(x, y, chWidth) {
		return style
	}
	return overflowBackground(style)
}

// overflowBackground gives a style with the default background the one of the
// area beyond the recommended column width; any other style is returned as it
// is.
func overflowBackground(style tcell.Style) tcell.Style {
	if style.Background(theme.ColorDefaultBackground) == style {
		return style.Background(theme.ColorColumnLimitOverflowBackground)
	}
	return style
}

// drawCancelCheckInterval is how many characters are drawn between two looks
// at the ctx of the draw: the first character of a row, and then every so
// many. The draw holds uiMu (ge/main.go) and its ctx is replaced only when the
// state changes, under uiMu too, so it is canceled when ge quits; looking at
// it for every character was a cost for nothing.
const drawCancelCheckInterval = 1024

// compute boundary of rowIndex
// draw one row
//   - n: y position within the Leaf to draw the row
//   - cursorLogicalCY: Logical row number where the cursor is located,
//     If the row to draw is not the cursor row, set -1 and call
func (e *Editorleaf) drawLineWithCompute(
	ctx context.Context,
	startScreenY, rowIndex, cursorLogicalCY int,
	isDraw bool,
) (int, bool) {
	// Every caller asks NeedsCompute first (it is not asked again here).
	// The debug log with gelog.CallerInfo(2) is gone: runtime.Caller ran for
	// every row laid out in a debug build.

	var finder spanFinder

	const rightEdgeWrapMargin = 8 // Search margin from the right edge for wrap candidates.

	contentWidth := e.editArea.Width - e.lineNumberWidth

	sy, sx := startScreenY, 0
	var prevPrevCell, prevCell, currentCell locale.Cell // ★★
	// The text style of prevCell and currentCell as it is cached (their
	// Style may get the overflow background for the draw).
	var prevRef, currentRef spanRef

	// The row is read through one copy of its slice header, so that its
	// length and its bytes are those of one moment. The bytes are not copied:
	// the draw holds uiMu (ge/main.go) like the event handling, so the
	// buffer is not edited while a row is laid out.
	rows := e.editBuffer.Rows()
	rowsLen := rows.Length()
	rowPtr := rows.Row(rowIndex)
	if rowPtr == nil {
		// The buffer shrank after the caller chose rowIndex. The edit that
		// caused this also requests a redraw.
		e.bsArray.ClearRow(rowIndex)
		return -1, true // canceled
	}
	rowSnapshot := *rowPtr

	// A row shown as the block of an embedded content (embed_layout.go).
	if b := e.embedBlock(rowIndex, []byte(rowSnapshot)); b != nil {
		return e.layoutEmbedRow(startScreenY, rowIndex, cursorLogicalCY, isDraw, []byte(rowSnapshot), rowIndex == rowsLen-1, b)
	}

	// An edit inside this row kept its old layout (layout_reuse.go): the
	// row is laid out partially, without drawing, and then drawn from the
	// cache like a row that needed no layout.
	if isDraw && e.bsArray.hasReuse(rowIndex) {
		if _, canceled := e.drawLineWithCompute(ctx, 0, rowIndex, -1, false); canceled {
			return -1, true
		}
		return e.drawLine(ctx, startScreenY, rowIndex, cursorLogicalCY)
	}

	var breakpoint Boundary
	lines := vLines{
		r:          &rowSnapshot,
		rowLength:  len(rowSnapshot) + 1, // + LF or EOF
		rowsLength: rowsLen,
		isFinalRow: rowIndex == rowsLen-1,
	}
	rowBytes := lines.rowLength
	totalCellWidthForTab := 0 // for compute tab stop

	bo := []Boundary{}
	startLogicalRowByteIndex := 0 // Byte index where the logical row starts

	// The concealed parts of the row take no cell (conceal.go).
	concealRanges := e.concealRanges(rowIndex, []byte(rowSnapshot))

	// Hanging indentation
	indentWidth, bulletWidth, _ := e.detectHangingIndent(rowIndex)
	hangingIndentWidth := indentWidth + bulletWidth

	// A partial layout (layout_reuse.go) starts at a Reset boundary of the
	// old layout, with its logical rows and cells before it.
	startPos := 0
	var runeWidth []layoutCell
	rs := e.bsArray.takeResume(rowIndex, rowBytes, contentWidth, hangingIndentWidth, len(concealRanges) > 0)
	if rs != nil {
		runeWidth, bo = rs.cells, rs.prefix
		startPos, startLogicalRowByteIndex = rs.startByte, rs.startByte
		totalCellWidthForTab = rs.total
		sy = startScreenY + len(bo)
		if len(bo) > 0 {
			sx = hangingIndentWidth
		}
	} else {
		runeWidth = make([]layoutCell, rowBytes)
	}

	//
	cursorLineY := -1
	if rowIndex == e.meta.RowsPos.RowIndex {
		cursorLineY = cursorLogicalCY + startScreenY
	}

	// The styles are looked up only when the row is drawn: the layout does
	// not need them, and a row that is only laid out gets them in drawLine
	// (its RowLayout has no stamp). When they are looked up, the stamp is
	// kept, so that drawLine does not look them up again. It is taken before
	// the lookups: spans that change meanwhile give the next draw another
	// version.
	var stamp highlightStamp
	if isDraw {
		stamp = e.highlightStampOf(rowIndex)
	}

	checked := 0
layout:
	for bytePosOfRow := startPos; bytePosOfRow < rowBytes; {
		if checked++; checked%drawCancelCheckInterval == 1 && ctx.Err() != nil {
			e.bsArray.ClearRow(rowIndex)
			return -1, true // canceled
		}

		wrapped := false
		currentCell.Style = theme.ColorDefault
		currentRef = spanRef{}

		isLastCh := bytePosOfRow == rowBytes-1
		var ok bool
		currentCell.Ch, currentCell.Size, ok = lines.DecodeRune(bytePosOfRow)
		if !ok {
			// Defensive: the row changed under the draw goroutine. Do not
			// cache a bogus boundary; the edit also requests a redraw.
			e.bsArray.ClearRow(rowIndex)
			return -1, true // canceled
		}
		currentCell.Width = utils.RuneWidth(currentCell.Ch)
		currentCell.Class = e.locale.GetCharClass(currentCell.Ch)
		if rs != nil {
			// The array holds the old cells: its continuation bytes must be
			// empty, as in a new array.
			clear(runeWidth[bytePosOfRow:min(bytePosOfRow+currentCell.Size, rowBytes)])
		}

		// Highlight Style
		// Special char width
		if /* currentCell.Ch == define.EOF && */ isLastCh && lines.isFinalRow {
			currentCell.Class = locale.EOF
			currentCell.Ch = theme.MarkEOF
			currentCell.Width = 1 // End of file
			currentCell.Style = theme.ColorMarkEOF
		} else if currentCell.Ch == '\t' {
			currentCell.Class = locale.TAB
			currentCell.Ch = theme.MarkTab
			currentCell.Width = utils.TabWidth(totalCellWidthForTab, e.editBuffer.GetTabWidth())
			currentCell.Style = theme.ColorTab
		} else if currentCell.Ch == '\n' {
			currentCell.Class = locale.NEWLINE
			currentCell.Ch = theme.MarkNewline
			currentCell.Style = theme.ColorMarkNewline
		} else if locale.Is(currentCell, locale.CONTROLCODE) {
			currentCell.Width = 2 // ^X
			currentCell.Style = theme.ColorControlCode
		} else if isDraw {
			// Highlight Style
			span, isOnCursor := e.FindHighlightSpan(editbuffer.RowsPos{RowIndex: rowIndex, ColIndex: bytePosOfRow}, &finder)
			if span != nil {
				if isOnCursor {
					currentCell.Style = span.ColorIfActive
				} else {
					currentCell.Style = span.Color
				}
				currentRef = refOf(span, isOnCursor)
			}
		}
		if concealRanges != nil && currentCell.Class&(locale.EOF|locale.TAB|locale.NEWLINE) == 0 &&
			concealed(concealRanges, bytePosOfRow) {
			currentCell.Width = 0
		}

		if sx+currentCell.Width >= contentWidth-rightEdgeWrapMargin && locale.IsBreakpoint(prevPrevCell, prevCell, currentCell) { // ★★
			breakpoint = Boundary{
				StartLogicalRowByteIndex: startLogicalRowByteIndex,
				StopLogicalRowByteIndex:  bytePosOfRow,
				LogicalRowWidth:          sx,
				TotalCellWidth:           totalCellWidthForTab,
			}
		}

		// A marker is always appended at the end of a logical row: -, LF, EOF
		if sx+currentCell.Width >= contentWidth {
			if isLastCh {
				// rune is LF or EOF
				bo = append(bo, Boundary{
					StartLogicalRowByteIndex: startLogicalRowByteIndex,
					StopLogicalRowByteIndex:  bytePosOfRow + currentCell.Size,
					LogicalRowWidth:          sx + currentCell.Width,
					TotalCellWidth:           totalCellWidthForTab + currentCell.Width,
				})
				cacheCellInfo(&runeWidth, bytePosOfRow,
					currentRef, currentCell.Size, currentCell.Width, currentCell.Class,
					sy-startScreenY, sx, hangingIndentWidth)
				if isDraw {
					st := e.columnOverStyle(sx, sy, currentCell.Width, currentCell.Style)
					e.setCellInEditArea(sx, sy, st, currentCell.Ch, currentCell.Width)
				}
			} else if breakpoint.IsEmpty() {
				if locale.Is(currentCell, locale.PROHIBITED) {
					// Handle the case where the character right after the wrap is a prohibited (kinsoku) character:
					// currentCell would start the next logical row, but it is a prohibited character
					bo = append(bo, Boundary{
						StartLogicalRowByteIndex: startLogicalRowByteIndex,
						StopLogicalRowByteIndex:  bytePosOfRow - prevCell.Size, // before the previous character
						LogicalRowWidth:          sx - prevCell.Width,
						TotalCellWidth:           totalCellWidthForTab - prevCell.Width,
					})
					startLogicalRowByteIndex = bytePosOfRow - prevCell.Size // byte index where the next logical row starts
					if isDraw {
						s := theme.ColorMarkContinue
						s = e.columnOverStyle(sx-prevCell.Width, sy, currentCell.Width, s)
						e.setCellInEditArea(sx-prevCell.Width, sy, s, theme.MarkContinue, 1)
						e.fillInEditArea(screen.Rect{
							X:      sx - prevCell.Width + 1,
							Y:      sy,
							Width:  contentWidth - (sx - prevCell.Width - 1),
							Height: 1,
						}, 0, theme.ColorDefault)
					}
					// Next logical row
					sy++
					sx = 0 + hangingIndentWidth
					wrapped = true
					s := prevCell.Style
					if locale.Is(prevCell, locale.CONTROLCODE) {
						cacheCellInfo(&runeWidth, bytePosOfRow-prevCell.Size,
							prevRef, 1, 1, prevCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							s = e.columnOverStyle(sx, sy, prevCell.Width, s)
							e.setCellInEditArea(sx, sy, s, '^', 1)              // ★
							e.setCellInEditArea(sx+1, sy, s, prevCell.Ch+64, 1) // ★
						}
					} else {
						// Reset using the information after wrapping
						// prevCell.Style is the text style: the overflow background
						// of where it was drawn before is not in it.
						s := prevCell.Style
						cacheCellInfo(&runeWidth, bytePosOfRow-prevCell.Size,
							prevRef, prevCell.Size, prevCell.Width, prevCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							e.setCellInEditArea(sx, sy, s, prevCell.Ch, prevCell.Width) // ★
						}
					}
					sx += prevCell.Width
					s = currentCell.Style                           // ★★
					if locale.Is(currentCell, locale.CONTROLCODE) { // ★★
						// Does this need to be checked?
						cacheCellInfo(&runeWidth, bytePosOfRow,
							currentRef, 1, 1, currentCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							s = e.columnOverStyle(sx, sy, currentCell.Width, s)
							e.setCellInEditArea(sx, sy, s, '^', 1)
							e.setCellInEditArea(sx+1, sy, s, currentCell.Ch+64, 1)
						}
					} else {
						// Does this need to be checked?
						cacheCellInfo(&runeWidth, bytePosOfRow,
							currentRef, currentCell.Size, currentCell.Width, currentCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							e.setCellInEditArea(sx, sy, s, currentCell.Ch, currentCell.Width) // ★★
						}
					}
					// End of handling a prohibited character right after the wrap
				} else {
					bo = append(bo, Boundary{
						StartLogicalRowByteIndex: startLogicalRowByteIndex,
						StopLogicalRowByteIndex:  bytePosOfRow,
						LogicalRowWidth:          sx,
						TotalCellWidth:           totalCellWidthForTab,
					})
					startLogicalRowByteIndex = bytePosOfRow
					if isDraw {
						s := theme.ColorMarkContinue
						s = e.columnOverStyle(sx, sy, currentCell.Width, s)
						e.setCellInEditArea(sx, sy, s, theme.MarkContinue, 1)
					}
					sy++
					sx = 0 + hangingIndentWidth
					wrapped = true
					s := currentCell.Style                          // ★★
					if locale.Is(currentCell, locale.CONTROLCODE) { // ★★
						cacheCellInfo(&runeWidth, bytePosOfRow,
							currentRef, 1, 1, currentCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							s = e.columnOverStyle(sx, sy, currentCell.Width, s)
							e.setCellInEditArea(sx, sy, s, '^', 1)                 // ★★
							e.setCellInEditArea(sx+1, sy, s, currentCell.Ch+64, 1) // ★★
						}
					} else {
						cacheCellInfo(&runeWidth, bytePosOfRow,
							currentRef, currentCell.Size, currentCell.Width, currentCell.Class,
							sy-startScreenY, sx, hangingIndentWidth)
						if isDraw {
							s = e.columnOverStyle(sx, sy, currentCell.Width, s)
							e.setCellInEditArea(sx, sy, s, currentCell.Ch, currentCell.Width) // ★★
						}
					}
				}
			} else { // breakpoint is exists
				bo = append(bo, breakpoint)
				startLogicalRowByteIndex = breakpoint.StopLogicalRowByteIndex

				bytePosOfRow = breakpoint.StopLogicalRowByteIndex
				sx = breakpoint.LogicalRowWidth
				if isDraw {
					s := theme.ColorMarkContinue
					s = e.columnOverStyle(sx, sy, currentCell.Width, s)
					e.setCellInEditArea(sx, sy, s, theme.MarkContinue, 1)
					e.fillInEditArea(screen.Rect{X: sx + 1, Y: sy, // required
						Width: contentWidth - (sx + 1), Height: 1},
						0, theme.ColorDefault)
				}
				sy++
				sx = 0 + hangingIndentWidth
				wrapped = true
				//
				breakpoint.Clear()
				prevPrevCell.Clear() // ★★
				prevCell.Clear()     // ★★
				currentCell.Clear()  // ★★
				prevRef, currentRef = spanRef{}, spanRef{}
				// The characters from the breakpoint on are looked at again;
				// finder starts its search again by itself (a position before
				// the previous one).

				// The next logical row starts from a clean state.
				bo[len(bo)-1].Reset = true
				bo[len(bo)-1].ResumeTotal = totalCellWidthForTab
				// A partial layout ends where the old layout wrapped too.
				if rs != nil && rs.splice(&bo, bytePosOfRow, totalCellWidthForTab, e.editBuffer.GetTabWidth(), rowSnapshot) {
					sy = startScreenY + len(bo)
					break layout
				}

				// Fill Hanging Indent Width
				if isDraw && wrapped && hangingIndentWidth > 0 {
					e.fillInEditArea(screen.Rect{X: 0, Y: sy, // required
						Width:  hangingIndentWidth,
						Height: 1},
						0, theme.ColorDefault)
					wrapped = false
				}

				continue // ! --------------------
			}
		} else { // if sx+currentCell.Width < contentWidth
			cacheCellInfo(&runeWidth, bytePosOfRow,
				currentRef, currentCell.Size, currentCell.Width, currentCell.Class,
				sy-startScreenY, sx, hangingIndentWidth)

			if isDraw {
				// Into a variable of its own: currentCell becomes prevCell,
				// whose Style is drawn again at the start of the next
				// logical row when it is wrapped there (the prohibited
				// characters), so it has to stay the text style.
				st := e.columnOverStyle(sx, sy, currentCell.Width, currentCell.Style)
				e.setCellInEditArea(sx, sy, st, currentCell.Ch, currentCell.Width) // ★★
			}
			if isLastCh {
				bo = append(bo, Boundary{
					StartLogicalRowByteIndex: startLogicalRowByteIndex,
					StopLogicalRowByteIndex:  bytePosOfRow + currentCell.Size,          // ★★
					LogicalRowWidth:          sx + currentCell.Width,                   // ★★
					TotalCellWidth:           totalCellWidthForTab + currentCell.Width, // ★★
				})
				if isDraw {
					e.fillInEditArea(screen.Rect{ // ★★ This fills the area after the content of almost every row
						X:      sx + currentCell.Width,
						Y:      sy,
						Width:  contentWidth - (sx + currentCell.Width),
						Height: 1,
					}, 0, theme.ColorDefault)
				}
				sy++
			}
		}

		// -- tail of loop --

		// Fill Hanging Indent Width
		if isDraw && wrapped && hangingIndentWidth > 0 {
			e.fillInEditArea(screen.Rect{X: 0, Y: sy,
				Width:  hangingIndentWidth,
				Height: 1},
				0, theme.ColorDefault)
			wrapped = false
		}

		prevPrevCell = prevCell // ★★
		prevCell = currentCell  // ★★
		prevRef = currentRef

		sx += currentCell.Width
		totalCellWidthForTab += currentCell.Width
		bytePosOfRow += currentCell.Size

	} // for

	e.bsArray.finish(rs)

	// Line number
	if isDraw && e.mode != ModeMinibuffer {
		e.drawLineNumber(rowIndex, startScreenY, cursorLineY, len(bo))
	}

	//
	e.bsArray.Set(rowIndex, bo, hangingIndentWidth, runeWidth, rowSnapshot)
	e.bsArray.rows[rowIndex].Concealed = len(concealRanges) > 0

	if isDraw {
		// Trailing whitespace and marks
		row := &e.bsArray.rows[rowIndex]
		e.paintRowOverlays(rowIndex, startScreenY, runeWidth, row.Text, row.TrailingStart, hangingIndentWidth)
		e.bsArray.rows[rowIndex].HighlightStamp = stamp
	}
	return sy - startScreenY, false
}

// highlightStampOf returns the stamp (see highlightStamp) for the styles of
// the row rowIndex looked up now. The cursor is part of it only on the cursor
// row (ColorIfActive).
func (e *Editorleaf) highlightStampOf(rowIndex int) highlightStamp {
	cursorKey := editbuffer.RowsPos{RowIndex: -1, ColIndex: -1}
	if rowIndex == e.meta.RowsPos.RowIndex {
		cursorKey = e.meta.RowsPos
	}
	return highlightStamp{
		version: e.meta.HighlightLayer.StyleVersion(),
		row:     rowIndex,
		cursor:  cursorKey,
		valid:   true,
	}
}

// without compute boundary
//
// The styles of the characters are looked up again (FindHighlightSpan) when the
// stamp of the row (highlightStamp) is not the current one; otherwise the
// cached spans are drawn.
func (e *Editorleaf) drawLine(
	ctx context.Context,
	startScreenY, rowIndex, cursorLogicalCY int,
) (int, bool) {
	if e.bsArray.rows[rowIndex].Embed != nil {
		return e.drawEmbedRow(startScreenY, rowIndex, cursorLogicalCY)
	}

	contentWidth := e.editArea.Width - e.lineNumberWidth

	sy, sx := startScreenY, 0

	logicalRowLen := len(e.bsArray.rows[rowIndex].Boundaries)

	startLogicalRowIndex := 0

	if startScreenY < 0 {
		startLogicalRowIndex = -startScreenY
		sy = 0
	}

	if startLogicalRowIndex >= logicalRowLen {
		return 0, false
	}

	hangingIndentWidth := e.bsArray.rows[rowIndex].HangingIndentWidth
	if startLogicalRowIndex > 0 {
		sx = hangingIndentWidth
	}

	//
	cursorLineY := -1
	if rowIndex == e.meta.RowsPos.RowIndex {
		cursorLineY = cursorLogicalCY + startScreenY
	}

	runeWidthCache := e.bsArray.rows[rowIndex].RuneWidthCache
	rowText := e.bsArray.rows[rowIndex].Text
	e.checkLayoutText(rowIndex, rowText)

	// Skip FindHighlightSpan when neither highlights nor the cursor changed.
	// Cursor position only affects the row that contains the cursor.
	wantStamp := e.highlightStampOf(rowIndex)
	useLatestHighlight := e.bsArray.rows[rowIndex].HighlightStamp != wantStamp
	// The bytes [drawnFrom, drawnTo) are the ones drawn (and looked up).
	drawnFrom := e.bsArray.rows[rowIndex].Boundaries[startLogicalRowIndex].StartLogicalRowByteIndex
	drawnTo := drawnFrom

	// Store the latest FindHighlightSpan information in runeWidthCache.
	// (The cursor line / mark / trailing whitespace backgrounds are applied when drawing.)
	// EOF / TAB / NEWLINE / CONTROLCODE are special characters and are not highlighted
	// (layoutCell.isHighlightTarget).
	// The finder binary-searches from the position where drawing starts, so there is
	// no need to step through logical rows that have been scrolled off screen.
	var finder spanFinder
	updateHighlight := func(bytePos int) {
		span, isOnCursor := e.FindHighlightSpan(
			editbuffer.RowsPos{RowIndex: rowIndex, ColIndex: bytePos}, &finder)
		ref := refOf(span, isOnCursor)
		runeWidthCache[bytePos].span, runeWidthCache[bytePos].active = ref.span, ref.active
	}

	checked := 0
	for logicalRowIndex := startLogicalRowIndex; logicalRowIndex < logicalRowLen; logicalRowIndex++ {

		// Fill Hanging Indent Width
		if logicalRowIndex > 0 && hangingIndentWidth > 0 {
			e.fillInEditArea(screen.Rect{
				X:      0,
				Y:      sy,
				Width:  hangingIndentWidth,
				Height: 1,
			}, 0, theme.ColorDefault)
		}

		bo := &e.bsArray.rows[rowIndex].Boundaries[logicalRowIndex]

		for bytePosOfRow := bo.StartLogicalRowByteIndex; bytePosOfRow < bo.StopLogicalRowByteIndex; {

			if checked++; checked%drawCancelCheckInterval == 1 && ctx.Err() != nil {
				return -1, true
			}

			// Highlight Style
			if useLatestHighlight && runeWidthCache[bytePosOfRow].isHighlightTarget() {
				updateHighlight(bytePosOfRow)
			}

			cell := runeWidthCache[bytePosOfRow].cell(rowText, bytePosOfRow) // Read the updated value
			style := cell.Style

			// Beyond the recommended column width a default background
			// becomes the overflow one; a background of its own (search
			// results, ...) is kept. The special characters (TAB, LF, EOF,
			// ^X) have the default background, so they get it too.
			style = e.columnOverStyle(sx, sy, cell.Width, style)
			if locale.Is(cell, locale.CONTROLCODE) {
				// ^X: two cells of width 1
				e.setCellInEditArea(sx, sy, style, '^', 1)
				e.setCellInEditArea(sx+1, sy, style, cell.Ch+64, 1)
			} else {
				e.setCellInEditArea(sx, sy, style, cell.Ch, cell.Width)
			}
			sx += cell.Width
			bytePosOfRow += cell.Size
		}

		if logicalRowIndex < logicalRowLen-1 {
			style := theme.ColorMarkContinue

			if e.isColumnOver(sx, sy, 1) {
				style = style.Background(theme.ColorColumnLimitOverflowBackground)
			}
			e.setCellInEditArea(sx, sy, style, theme.MarkContinue, 1)
			sx += 1
		}

		e.fillInEditArea(screen.Rect{
			X:      sx,
			Y:      sy,
			Width:  contentWidth - sx,
			Height: 1,
		}, 0, theme.ColorDefault)

		sy++
		sx = 0 + hangingIndentWidth

		drawnTo = bo.StopLogicalRowByteIndex
		if e.editAreaYPosition(sy) == 1 {
			break
		}
	} // for

	// The characters that were not drawn (logical rows above the top or
	// below the bottom of the edit area, and those of Sticky Scroll, whose
	// area is one row high) are looked up too, so that the whole row is
	// stamped: its styles are not looked up again in the next draws, which
	// used to do it for every draw of such a row.
	if useLatestHighlight {
		lookUp := func(from, to int) {
			for p := from; p < to; {
				c := runeWidthCache[p]
				if c.size == 0 {
					p++ // a continuation byte
					continue
				}
				if c.isHighlightTarget() {
					updateHighlight(p)
				}
				p += int(c.size)
			}
		}
		lookUp(0, drawnFrom)
		lookUp(drawnTo, len(runeWidthCache))
		e.bsArray.rows[rowIndex].HighlightStamp = wantStamp
	}

	// Trailing whitespace and marks
	e.paintRowOverlays(rowIndex, startScreenY, runeWidthCache, rowText, e.bsArray.rows[rowIndex].TrailingStart, hangingIndentWidth)

	// Line number
	if e.mode != ModeMinibuffer {
		e.drawLineNumber(rowIndex, startScreenY, cursorLineY, logicalRowLen)
	}

	return sy - startScreenY, false
}

func (e *Editorleaf) drawLineNumber(rowIndex, startScreenY, cursorLineY int, h int) {
	rows := h // h is changed below
	defer e.drawGutterMarks(rowIndex, startScreenY, cursorLineY, rows)

	if e.lineNumberWidth > 0 {
		y := e.editArea.Y + startScreenY
		if startScreenY < 0 {
			y = e.editArea.Y
			h += startScreenY
		}
		// Not below the edit area (a wrapped row at its bottom edge; the
		// one row area of Sticky Scroll).
		if over := y + h - (e.editArea.Y + e.editArea.Height); over > 0 {
			h -= over
		}
		fill := func(y, h int, style tcell.Style) {
			e.screen.FillRect(screen.Rect{X: e.editArea.X, Y: y,
				Width:  e.lineNumberWidth,
				Height: h},
				0, style)
		}
		cursorStyle := theme.ColorLineNumber.Background(theme.ColorCursorLineNumberBackground)

		// The cursor row of the band has its own background: it is filled
		// once with it, not filled and then filled again.
		cy := e.editArea.Y + cursorLineY
		if cursorLineY != -1 && cy >= y && cy < y+h {
			fill(y, cy-y, theme.ColorLineNumber)
			fill(cy, 1, cursorStyle)
			fill(cy+1, y+h-cy-1, theme.ColorLineNumber)
		} else {
			fill(y, h, theme.ColorLineNumber)
			if cursorLineY != -1 {
				fill(cy, 1, cursorStyle)
			}
		}
	}

	// Number
	if startScreenY >= 0 && startScreenY < e.editArea.Height {
		style := theme.ColorLineNumber

		// Alternate the color every n rows
		pageIndex := rowIndex / e.frame.pageLineCount
		if pageIndex%2 != 0 {
			style = theme.ColorLineNumberOnEvenPage
		}

		if startScreenY == cursorLineY {
			style = style.Background(theme.ColorCursorLineNumberBackground)
		}

		e.drawLineNumberNumber(
			rowIndex+1,
			e.lineNumberWidth-2+e.editArea.X,
			startScreenY,
			style,
		)
	}
}

func (e *Editorleaf) drawLineNumberNumber(n int, x, y int, style tcell.Style) {
	for n > 0 {
		d := n % 10
		e.screen.SetContent(x, y+e.editArea.Y, rune('0'+d), nil, style)
		n /= 10
		x--
	}
}

// FindHighlightSpan returns the span that gives the character at pos its
// text style (the highest layer that covers it; the layers painted over the
// cells are not looked at, see highlight.LayerMark), and whether the cursor is
// in that span (ColorIfActive).
//
// f is the state of the lookups of one row: the positions have to be given in
// ascending order, as the characters of a row are drawn. A position before
// the previous one is right too, only slower (the search starts again).
func (e *Editorleaf) FindHighlightSpan(
	pos editbuffer.RowsPos,
	f *spanFinder,
) (*highlight.Span, bool) {
	layer := e.meta.HighlightLayer
	top := min(layer.MaxPriority(), highlight.LayerSelection)
	for priority := top; priority >= 0; priority-- {
		if span := f.find(layer, priority, pos); span != nil {
			return span, highlight.PosInSpan(e.meta.RowsPos, span)
		}
	}
	return nil, false
}

// spanFinder is the state of FindHighlightSpan for one row: a
// highlight.Cursor for each layer that gives a text style, made on its first
// use (one lock of the layer for the row, not one for each character).
type spanFinder struct {
	cursors [highlight.LayerSelection + 1]highlight.Cursor
	made    [highlight.LayerSelection + 1]bool
}

func (f *spanFinder) find(layer *highlight.HighlightsLayer, priority int, pos editbuffer.RowsPos) *highlight.Span {
	if !f.made[priority] {
		f.made[priority] = true
		if hl := layer.Peek(priority); hl != nil {
			f.cursors[priority] = hl.NewCursor()
		} // else: the zero Cursor, which finds nothing
	}
	return f.cursors[priority].Find(pos)
}

func cacheCellInfo(
	cache *[]layoutCell,
	bytePosOfRow int,
	ref spanRef, // the text style; see layoutCell.style
	size int,
	width int, // screen cell width
	class locale.CharClass,
	logicalRowIndex int,
	totalWidthLogicalRow int, // screen cell total width of logical row
	hangingIndentWidth int,
) {
	// Exclude hanging indent width
	if logicalRowIndex > 0 {
		totalWidthLogicalRow -= hangingIndentWidth
	}

	(*cache)[bytePosOfRow] = layoutCell{
		span:   ref.span,
		active: ref.active,
		class:  uint32(class),
		size:   uint8(size),
		width:  uint16(width),
		lri:    int32(logicalRowIndex),
		twl:    int32(totalWidthLogicalRow),
	}
}
