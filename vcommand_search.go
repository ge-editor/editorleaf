package editorleaf

import (
	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/search"
)

func NewFoundPosition(startRowIndex, startColIndex, stopRowIndex, stopColIndex int, color, ColorOnCursor tcell.Style) *search.SearchResult {
	return &search.SearchResult{
		Span: &highlight.Span{
			Start: editbuffer.RowsPos{
				RowIndex: startRowIndex,
				ColIndex: startColIndex,
			},
			End: editbuffer.RowsPos{
				RowIndex: stopRowIndex,
				ColIndex: stopColIndex,
			},
			Color:         color,
			ColorIfActive: ColorOnCursor,
			Priority:      highlight.LayerSearch,
		},
		// Matches: ,
	}
}
