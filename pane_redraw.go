package editorleaf

import (
	"sync/atomic"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/syntax"
	"github.com/ge-editor/gecore/screen"
)

// A pane of the tree (ModeEditor) draws itself only when something it shows
// changed. Every frame used to draw every pane completely, although a key
// usually changes one pane (and often only its cursor line).
//
// paneState is everything the draw of a pane reads, as values that change
// whenever what it reads changes. A pane leaves its cells as they are when
//   - its cells are still on the screen as it drew them
//     (screen.PaneCellsIntact: it was shown in the frame before, and nothing
//     was drawn over it), and
//   - its paneState is the one it drew (drawnState, taken after the draw: a
//     draw may scroll, which changes ScreenPos).
//
// What a pane does not see in its own state makes all the panes draw again
// (screen.ForceRedraw, in the state as gen): the gutter marks of git, the
// terminal given back after a suspension, a new size of the screen.
//
// When something is added to what the draw shows, it has to be added here
// too; otherwise the pane keeps showing the old one until something else
// changes.
type paneState struct {
	gen uint64 // screen.RedrawGeneration

	// Where and how
	viewArea, editArea screen.Rect
	active             bool
	frame              drawFrame // the values of the language mode
	tabWidth           int
	stickyMax          int
	hideCursor         int32 // multicursor mode: the real cursor is not shown

	// What: the text (and its layout: every change of the rows comes with a
	// new version), the cursor and the scroll, the highlights of every
	// layer (syntax, search, diagnostics, selection, the cursors of the
	// multicursor mode, marks, spelling), the outline (Sticky Scroll).
	eb         *editbuffer.EditBuffer
	meta       *buffer.Meta
	version    uint64
	rowsLen    int
	rowsPos    editbuffer.RowsPos
	screenPos  screen.Cursor
	highlights uint64
	outline    uint64
	foldGen    uint64 // the folds of the view, and the ranges they hide
	foldRanges uint64
	embedGen   uint64 // the display of the embedded contents (embed_layout.go)
	embedLine  int

	// The mode line
	workspace string
	dispPath  string
	encoding  string
	newline   string
	langName  string
	readonly  bool
	dirty     bool
	deleted   bool
}

// paneState returns the state of the pane now, with gen the redraw generation
// taken before the draw read anything.
func (e *Editorleaf) paneState(gen uint64) paneState {
	eb := e.editBuffer
	_, outlineVer := syntax.OutlineOf(eb)
	foldGen, foldRanges := e.foldState()
	return paneState{
		gen: gen,

		viewArea:   e.viewArea,
		editArea:   e.editArea,
		active:     e.active,
		frame:      e.newDrawFrame(),
		tabWidth:   eb.GetTabWidth(),
		stickyMax:  StickyScrollMax,
		hideCursor: atomic.LoadInt32(&e.multiHideCursor),

		eb:         eb,
		meta:       e.meta,
		version:    eb.Version(),
		rowsLen:    e.RowsLength(),
		rowsPos:    e.meta.RowsPos,
		screenPos:  e.meta.ScreenPos,
		highlights: e.meta.HighlightLayer.Version(),
		outline:    outlineVer,
		foldGen:    foldGen,
		foldRanges: foldRanges,
		embedGen:   e.embedGen,
		embedLine:  e.meta.EmbedLine,

		workspace: e.modelineWorkspaceName(),
		dispPath:  eb.GetDispPath(),
		encoding:  eb.GetEncoding(),
		newline:   eb.GetNewLine().String(),
		langName:  (*eb.GetLangMode()).Name(),
		readonly:  eb.IsReadonly(),
		dirty:     eb.IsDirtyFlag(),
		deleted:   eb.DeletedOnDisk(),
	}
}

// shownCursor is where the pane put the terminal's cursor in its last draw.
type shownCursor struct {
	x, y   int
	hidden bool // multicursor mode: no real cursor
	valid  bool
}

// CursorScreenPos returns the screen cell where the last draw of the pane
// showed its cursor. ok is false when it showed none (the pane is not the
// active one, has not been drawn yet, or shows only the cursors of the
// multicursor mode). Draw goroutine, as the drawing.
func (e *Editorleaf) CursorScreenPos() (x, y int, ok bool) {
	c := e.shownCursor
	if !c.valid || c.hidden {
		return 0, 0, false
	}
	return c.x, c.y, true
}

// replayCursor puts the terminal's cursor where the last draw of the active
// pane put it: the pane was not drawn, but something else (the echo line's
// prompts, the minibuffer) may have moved the cursor since.
func (e *Editorleaf) replayCursor() {
	if !e.active || !e.shownCursor.valid {
		return
	}
	if e.shownCursor.hidden {
		e.screen.Screen.ShowCursor(-1, -1)
		return
	}
	e.screen.ShowCursor(e.shownCursor.x, e.shownCursor.y)
}
