package highlight

import (
	"testing"

	"github.com/ge-editor/editorleaf/editbuffer"
)

func TestTemplates(t *testing.T) {
	if Templates(nil, 1) != nil {
		t.Fatal("no spans: want nil")
	}
	in := []Span{
		{Start: editbuffer.RowsPos{RowIndex: 0, ColIndex: 1}, End: editbuffer.RowsPos{RowIndex: 0, ColIndex: 3}, Priority: 9},
		{Start: editbuffer.RowsPos{RowIndex: 2, ColIndex: 0}, End: editbuffer.RowsPos{RowIndex: 4, ColIndex: 5}},
	}
	got := Templates(in, LayerSyntax)
	if len(got) != len(in) {
		t.Fatalf("len = %d, want %d", len(got), len(in))
	}
	for i, tp := range got {
		sp := (*tp).GetSpan()
		if sp.Start != in[i].Start || sp.End != in[i].End || sp.Priority != LayerSyntax {
			t.Errorf("span %d = %+v", i, *sp)
		}
	}
	// A copy: the caller's slice may be used again.
	in[0].Start.ColIndex = 7
	if (*got[0]).GetSpan().Start.ColIndex != 1 {
		t.Error("the templates share the caller's spans")
	}
	h := NewHighlights()
	h.SetSpans(got)
	if h.SpansLength() != 2 || h.GetSpan(1).End.RowIndex != 4 {
		t.Error("SetSpans did not take the templates")
	}
}
