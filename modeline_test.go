package editorleaf

import (
	"strings"
	"testing"
)

// The mode line shows "All" only when every row of the buffer is shown,
// counting the wrapped rows.
func TestModelinePosition(t *testing.T) {
	const width, height = 60, 10
	probe := newTestEditor(t, t.TempDir(), "a", width, height)
	rows := probe.editArea.Height

	lines := func(n int) string { return strings.TrimSuffix(strings.Repeat("a\n", n), "\n") }
	for _, c := range []struct {
		name, text string
		row        int
		want       string
	}{
		{"empty", "", 0, " All (1,1)"},
		{"just fits", lines(rows), 0, " All (1,1)"},
		{"just fits, last row", lines(rows), rows - 1, " All ("},
		{"one row more", lines(rows + 1), 0, " L0% (1,1)"},
		{"one row more, last row", lines(rows + 1), rows, " L100% ("},
		{"wrapped", strings.Repeat("a", width*(rows+1)), 0, " L100% (1,1)"},
	} {
		e := newTestEditor(t, t.TempDir(), c.text, width, height)
		e.meta.RowsPos.RowIndex = c.row
		draw(t, e)
		got := textAt(e.screen, e.editArea.X, e.editArea.Y+e.editArea.Height, e.editArea.Width)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: mode line %q does not contain %q", c.name, got, c.want)
		}
	}
}
