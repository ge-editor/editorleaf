package editorleaf

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
	"github.com/ge-editor/theme"
	"github.com/ge-editor/utils"
)

// modelineWorkspaceName is the first part of the mode line: the workspace and,
// in a wide pane, the RootTree.
func (e *Editorleaf) modelineWorkspaceName() string {
	wsName := ""
	ws := workspace.Current()
	if ws != nil {
		wsName = " [" + ws.Name
	}
	if e.viewArea.Width >= 80 {
		tr := tree.CurrentRootTree()
		if tr != nil {
			wsName += "." + tr.Name
		}
	}
	return wsName + "]"
}

// modelinePosition is the scroll position on the mode line: "All" when every
// row of the buffer is shown (as Emacs), else the position of the cursor row.
func (e *Editorleaf) modelinePosition(allShown bool) string {
	if allShown {
		return "All"
	}
	percent := 100
	if b := e.RowsLength() - 1; b > 0 {
		percent = e.meta.RowsPos.RowIndex * 100 / b
	}
	return fmt.Sprintf("L%d%%", percent)
}

// drawModeline draws the mode line. allShown is true when the draw showed all
// the rows of the buffer.
func (e *Editorleaf) drawModeline(allShown bool) {
	if e.mode != ModeEditor {
		return
	}

	y := e.editArea.Y + e.editArea.Height
	x := e.editArea.X
	w := e.editArea.Width

	draw := func(s string, style tcell.Style) {
		if w <= 0 {
			return
		}
		sw := utils.WidthOnScreen([]byte(s))
		if sw > w {
			// Truncate strings that exceed the drawing area.
			// DrawString itself also draws at most w cells.
			e.screen.DrawString(x, y, w, s, style)
			x += w
			w = 0
			return
		}
		e.screen.DrawString(x, y, w, s, style)
		x += sw
		w -= sw
	}

	// Workspace / RootTree
	wsName := e.modelineWorkspaceName()
	style := theme.ColorModelineInactive
	if e.active {
		style = theme.ColorModeLineActive
	}
	draw(wsName, style)

	// Read-only / Modified / File path
	// The file was deleted on disk (editbuffer.RefreshDeleted).
	draw(" ", style)
	if mark := e.editBuffer.StateMark(); mark == editbuffer.StateMarkDeleted {
		draw(mark, style.Foreground(theme.ColorModeLineDeleted))
	} else {
		draw(mark, style)
	}

	s := fmt.Sprintf(" %s", e.editBuffer.GetDispPath())
	draw(s, style)

	// Cursor position
	s = fmt.Sprintf(" %s (%d,%d)",
		e.modelinePosition(allShown),
		e.meta.RowsPos.RowIndex+1, e.meta.ModelineCx)
	draw(s, style)

	// Encoding / Newline / Language
	s = fmt.Sprintf(` %s %s "%s"`,
		e.editBuffer.GetEncoding(),
		e.editBuffer.GetNewLine().String(),
		(*e.editBuffer.GetLangMode()).Name())
	draw(s, style)

	// Character code
	ch, str := e.CharInfoOnCursor()
	s = fmt.Sprintf(" ('%s', %d, 0x%02X)", str, ch, ch)
	draw(s, style)

	// Fill the remaining area
	if w > 0 {
		e.screen.DrawString(x, y, w, strings.Repeat(" ", w), style)
	}
}
