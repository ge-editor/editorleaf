package buffer

import (
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/search"
	"github.com/ge-editor/gecore/screen"
)

func newMeta() *Meta {
	return &Meta{
		RowsPos: editbuffer.RowsPos{
			RowIndex: 0,
			ColIndex: 0,
		},

		ScreenPos: screen.Cursor{
			Row: 0,
			Col: 0,
		},
		PrevScreenPos: screen.Cursor{
			Row: 0,
			Col: 0,
		},

		LogicalPos: screen.Cursor{
			Row: 0,
			Col: 0,
		},
		PrevLogicalPos: screen.Cursor{
			Row: 0,
			Col: 0,
		},

		// PrevCx:              0, // Horizontal position of the cursor when vertically moving the cursor
		// PrevDrawnY:          0, // Up to which line number was drawn
		// PrevRowIndex:        0, // When the logical number of lines increases
		// PrevNumberOfLogical: 0, // When the logical number of lines increases
		// PrevLogicalCY:       0, // When the logical number of lines increases

		ModelineCx: 0, // Number of columns to display
		// Mark:       nil,

		Search:         &search.SearchResults{},
		HighlightLayer: highlight.NewHighlightsLayer(),
	}
}

// ColumnUnknown is PrevScreenPos.Col when the column was not known when the
// cursor was put (a position restored before anything was laid out).
const ColumnUnknown = -1

type Meta struct {
	RowsPos editbuffer.RowsPos

	ScreenPos screen.Cursor

	// PrevScreenPos.Col is the column the vertical movements keep: the screen
	// column of the cursor in its logical row (as the layout gives it, without
	// the hanging indent), saved when the cursor moves horizontally or the text
	// is edited. ColumnUnknown: take it from where the cursor is when it is
	// needed (the layout was not there when the cursor was put).
	PrevScreenPos screen.Cursor

	LogicalPos     screen.Cursor
	PrevLogicalPos screen.Cursor

	// PrevCx              int                  // Horizontal position of the cursor when vertically moving the cursor
	// PrevDrawnY          int // Up to which line number was drawn
	// PrevRowIndex        int // When the logical number of lines increases
	// PrevNumberOfLogical int // When the logical number of lines increases
	//PrevLogicalCY       int                  // When the logical number of lines increases

	ModelineCx int // Number of columns to display in the modeline
	// Mark       *mark.Mark // ※ 参照型

	StartDrawRowIndex     int
	StartDrawLogicalIndex int
	EndDrawRowIndex       int

	Search         *search.SearchResults
	HighlightLayer *highlight.HighlightsLayer

	// Folds are the folded ranges of this view (see editorleaf/fold.go),
	// each by its header row and kind. They follow the edits while the view
	// is shown; FoldsVersion is the version of the buffer they are right
	// for, so that a view that was put aside while the buffer changed drops
	// them.
	Folds        []FoldMark
	FoldsVersion uint64
	FoldsStarted bool // the language's startup folds were applied (see syntax.StartupFolder)

	// RestoredFolds are the folds saved for the file (view_state.go), put
	// in the first view of a buffer that is opened; the view applies them
	// when it first shows the buffer (startupFolds), unless the text asks
	// for its own startup state (Org's #+STARTUP).
	RestoredFolds []FoldMark
}

// FoldMark is a folded range of a view: the header row of the range and its
// kind (syntax.Fold.Kind).
type FoldMark struct {
	Row  int
	Kind string
}

func (m *Meta) DeepCopy() *Meta {
	if m == nil {
		return nil
	}

	nm := *m // 構造体の値コピー（ここが重要）
	nm.Folds = append([]FoldMark(nil), m.Folds...)
	nm.RestoredFolds = append([]FoldMark(nil), m.RestoredFolds...)

	// --- ポインタフィールドだけ個別処理 ---
	/* if m.Mark != nil {
		markCopy := *m.Mark
		nm.Mark = &markCopy
	} else {
		nm.Mark = nil
	} */

	/*
		if m.Search != nil {
			searchCopy := *m.Search
			nm.Search = &searchCopy
		} else {
			nm.Search = nil
		}
	*/

	return &nm
}
