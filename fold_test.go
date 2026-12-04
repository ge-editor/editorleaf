package editorleaf

import (
	"reflect"
	"testing"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
)

func pos(r, c int) editbuffer.RowsPos { return editbuffer.RowsPos{RowIndex: r, ColIndex: c} }

// The header rows of the folds follow the edits.
func TestShiftFolds(t *testing.T) {
	marks := func(rows ...int) []buffer.FoldMark {
		var out []buffer.FoldMark
		for _, r := range rows {
			out = append(out, buffer.FoldMark{Row: r, Kind: "k"})
		}
		return out
	}
	for _, tc := range []struct {
		name string
		c    editbuffer.Change
		want []buffer.FoldMark
	}{
		{"insert in a row", editbuffer.Change{Kind: editbuffer.ChangeInsert, Start: pos(5, 2), NewEnd: pos(5, 4)}, marks(2, 5, 9)},
		{"rows inserted after a header", editbuffer.Change{Kind: editbuffer.ChangeInsert, Start: pos(5, 3), NewEnd: pos(7, 0)}, marks(2, 5, 11)},
		{"rows inserted before a header", editbuffer.Change{Kind: editbuffer.ChangeInsert, Start: pos(5, 0), NewEnd: pos(7, 0)}, marks(2, 7, 11)},
		{"rows deleted above", editbuffer.Change{Kind: editbuffer.ChangeDelete, Start: pos(3, 0), OldEnd: pos(5, 0)}, marks(2, 3, 7)},
		{"header joined to the row above", editbuffer.Change{Kind: editbuffer.ChangeDelete, Start: pos(4, 6), OldEnd: pos(5, 0)}, marks(2, 8)},
		{"header row deleted with its text", editbuffer.Change{Kind: editbuffer.ChangeDelete, Start: pos(4, 0), OldEnd: pos(5, 3)}, marks(2, 8)},
		{"rows deleted from a header", editbuffer.Change{Kind: editbuffer.ChangeDelete, Start: pos(5, 0), OldEnd: pos(7, 0)}, marks(2, 7)},
		{"reset", editbuffer.Change{Kind: editbuffer.ChangeReset}, nil},
	} {
		e := &Editorleaf{meta: &buffer.Meta{Folds: marks(2, 5, 9)}}
		e.shiftFolds(tc.c)
		if !reflect.DeepEqual(e.meta.Folds, tc.want) && !(len(tc.want) == 0 && len(e.meta.Folds) == 0) {
			t.Errorf("%s: %v, want %v", tc.name, e.meta.Folds, tc.want)
		}
	}
}

func TestHiddenIn(t *testing.T) {
	spans := []rowSpan{{2, 4}, {8, 8}, {10, 20}}
	for row, want := range map[int]bool{0: false, 2: true, 4: true, 5: false, 8: true, 9: false, 15: true, 21: false} {
		if got := hiddenIn(spans, row); got != want {
			t.Errorf("row %d: %v", row, got)
		}
	}
}
