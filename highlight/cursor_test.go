package highlight

import (
	"math/rand"
	"testing"

	"github.com/ge-editor/editorleaf/editbuffer"
)

// linearFind is what Cursor.Find must agree with: the span of the lowest
// index that contains pos.
func linearFind(spans []*SpanTemplate, pos editbuffer.RowsPos) *Span {
	for _, t := range spans {
		if s := spanOf(t); s != nil && PosInSpan(pos, s) {
			return s
		}
	}
	return nil
}

func spanRows(r1, c1, r2, c2 int) *SpanTemplate {
	var st SpanTemplate = &Span{
		Start: editbuffer.RowsPos{RowIndex: r1, ColIndex: c1},
		End:   editbuffer.RowsPos{RowIndex: r2, ColIndex: c2},
	}
	return &st
}

func TestCursorFindsLikeALinearSearch(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 200; round++ {
		// Sorted by Start; the ends are not sorted (nested and multi-row
		// spans), and there are placeholders.
		var spans []*SpanTemplate
		r, c := 0, 0
		for i := rng.Intn(30); i > 0; i-- {
			if rng.Intn(2) == 0 {
				r++
				c = rng.Intn(10)
			} else {
				c += rng.Intn(3) // same row: not before the previous start
			}
			if rng.Intn(10) == 0 {
				spans = append(spans, nil)
				continue
			}
			er, ec := r+rng.Intn(2)*rng.Intn(3), rng.Intn(12)
			if er == r && ec <= c {
				ec = c + 1 + rng.Intn(4)
			}
			spans = append(spans, spanRows(r, c, er, ec))
		}

		h := NewHighlights()
		h.SetSpans(spans)
		for row := 0; row <= r+2; row++ {
			cur := h.NewCursor()
			for col := 0; col < 15; col++ {
				pos := editbuffer.RowsPos{RowIndex: row, ColIndex: col}
				if got, want := cur.Find(pos), linearFind(spans, pos); got != want {
					t.Fatalf("round %d pos %v: got %v, want %v", round, pos, got, want)
				}
			}
			// Going back starts again.
			pos := editbuffer.RowsPos{RowIndex: row, ColIndex: 0}
			if got, want := cur.Find(pos), linearFind(spans, pos); got != want {
				t.Fatalf("round %d back to %v: got %v, want %v", round, pos, got, want)
			}
		}
	}
}

func TestCursorFollowsAppendAndSetSpan(t *testing.T) {
	h := NewHighlights()
	h.AppendSpan(spanRows(0, 0, 5, 0)) // a long one first
	h.AppendSpan(spanRows(1, 2, 1, 4))
	h.SetSpan(3, spanRows(6, 0, 6, 2)) // index 2 is a placeholder

	cur := h.NewCursor()
	for _, tc := range []struct {
		pos  editbuffer.RowsPos
		want int // index in Spans, -1: none
	}{
		{editbuffer.RowsPos{RowIndex: 1, ColIndex: 3}, 0},
		{editbuffer.RowsPos{RowIndex: 5, ColIndex: 0}, -1},
		{editbuffer.RowsPos{RowIndex: 6, ColIndex: 1}, 3},
	} {
		got := cur.Find(tc.pos)
		var want *Span
		if tc.want >= 0 {
			want = spanOf(h.Spans[tc.want])
		}
		if got != want {
			t.Fatalf("%v: got %v, want %v", tc.pos, got, want)
		}
	}
}

func TestSpansStartingOnRow(t *testing.T) {
	h := NewHighlights()
	h.SetSpans([]*SpanTemplate{spanRows(0, 1, 0, 2), spanRows(2, 0, 3, 1), spanRows(2, 5, 2, 6), spanRows(4, 0, 4, 1)})
	for row, want := range []int{1, 0, 2, 0, 1, 0} {
		got := h.SpansStartingOnRow(row)
		if len(got) != want {
			t.Fatalf("row %d: %d spans, want %d", row, len(got), want)
		}
		for _, s := range got {
			if s.Start.RowIndex != row {
				t.Fatalf("row %d: got a span of row %d", row, s.Start.RowIndex)
			}
		}
	}
	if got := NewHighlights().SpansStartingOnRow(0); len(got) != 0 {
		t.Fatal("empty layer")
	}
}
