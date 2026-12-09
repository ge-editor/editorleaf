// editorleaf/embed_info.go
//
// What the user is told about the embedded content at the cursor: its state
// in the echo area when the cursor arrives on it or does something with it,
// the details with F1 (ESC x embed-info) in the viewer of lsp-hover, and the
// commands of the embedded contents.

package editorleaf

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/graphics"
)

// embedStatus is the state of the block b in one line (the echo area).
func (e *Editorleaf) embedStatus(b *embedLayout) string {
	name := filepath.Base(b.path)
	// The description (the alt text, as F1 shows it), if any.
	if b.spec.Alt != "" {
		name += fmt.Sprintf(" %q", b.spec.Alt)
	}
	if b.label != "" {
		if b.spec.Alt != "" {
			return fmt.Sprintf("%s  %q", b.label, b.spec.Alt)
		}
		return b.label
	}
	c := b.content
	width := max(e.editArea.Width-e.lineNumberWidth, 1)
	parts := []string{
		fmt.Sprintf("[%s] %s", b.spec.Kind, name),
		fmt.Sprintf("%dx%d %s", c.Width, c.Height, c.Format),
		embedPercent(b.scale),
		fmt.Sprintf("line %d/%d", e.embedLineOf(e.meta.RowsPos.RowIndex)+1, b.lines),
	}
	if b.cols > width {
		parts = append(parts, fmt.Sprintf("x %d/%d", b.scrollX, b.cols-width))
	}
	parts = append(parts, e.embedDrawState(b))
	return strings.Join(parts, "  ")
}

// embedDrawState tells whether the content of b is shown.
func (e *Editorleaf) embedDrawState(b *embedLayout) string {
	if b.label != "" {
		return "not shown"
	}
	if graphics.Current() == nil {
		return "not shown: " + graphics.Unavailable()
	}
	return "shown"
}

// echoEmbedAtCursor shows, in the echo area, the state of the content the
// cursor is on (the echo line is cleared after every draw: it is shown again
// after every key on the content, and the echo is the usual one on text).
func (e *Editorleaf) echoEmbedAtCursor() {
	if e.mode != ModeEditor || e.editBuffer == nil || e.meta == nil {
		return
	}
	if b := e.cursorEmbed(); b != nil {
		gecore.Echo.AddText(e.embedStatus(b))
	}
}

// embedInfo is the description of the block b (F1).
func (e *Editorleaf) embedInfo(b *embedLayout) string {
	var s strings.Builder
	line := func(k, v string) { fmt.Fprintf(&s, "%-10s %s\n", k+":", v) }
	fmt.Fprintf(&s, "%s\n\n", strings.ToUpper(b.spec.Kind.String()[:1])+b.spec.Kind.String()[1:])
	line("File", filepath.Base(b.path))
	line("Path", b.path)
	line("Reference", b.spec.Target)
	if b.spec.Alt != "" {
		line("Alt", b.spec.Alt)
	}
	if b.spec.Width.IsSet() || b.spec.Height.IsSet() {
		length := func(l embed.Length) string {
			switch {
			case !l.IsSet():
				return "-"
			case l.Percent:
				return fmt.Sprintf("%g%%", l.Value)
			}
			return fmt.Sprintf("%gpx", l.Value)
		}
		line("Asked", fmt.Sprintf("width %s, height %s", length(b.spec.Width), length(b.spec.Height)))
	}
	c := b.content
	if c != nil && c.Err == nil {
		line("Format", c.Format)
		line("Size", fmt.Sprintf("%d x %d px, %s", c.Width, c.Height, byteSize(c.Size)))
	}
	if b.label == "" {
		cellW, cellH := e.cellPixelSize()
		line("Scale", embedPercent(b.scale))
		line("Shown", fmt.Sprintf("%d x %d cells (%d x %d px)", b.cols, b.rows, b.cols*cellW, b.rows*cellH))
		width := max(e.editArea.Width-e.lineNumberWidth, 1)
		if b.cols > width {
			line("Scroll", fmt.Sprintf("column %d of %d (%d columns shown)", b.scrollX, b.cols-width, width))
		} else {
			line("Scroll", "none (the image fits in the view)")
		}
	}
	status := e.embedDrawState(b)
	if b.label != "" {
		status = strings.TrimSpace(b.label)
	} else if bk := graphics.Current(); bk != nil {
		status += " (" + bk.Name() + ")"
	}
	line("Status", status)
	return strings.TrimRight(s.String(), "\n")
}

func byteSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// EmbedInfo shows the details of the content at the cursor (ESC x
// embed-info) in the viewer of lsp-hover. It returns false when the cursor
// is not on a content.
func (e *Editorleaf) EmbedInfo() bool {
	b := e.cursorEmbed()
	if b == nil {
		return false
	}
	text := e.embedInfo(b)
	if hoverViewer == nil || MinibufferManager().IsActive() {
		gecore.Echo.AddText(firstLines(text, 3))
		return true
	}
	hoverViewer(text)
	return true
}

// InfoAtCursor is F1: the details of the embedded content at the cursor, or
// else the documentation of the symbol at the cursor (lsp-hover).
func (e *Editorleaf) InfoAtCursor() {
	if e.EmbedInfo() {
		return
	}
	e.LspHover()
}

func (e *Editorleaf) embedCommands() []*Command {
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
	return []*Command{
		simple("embed-toggle", "Show the images inline, or their references as text, in this view", e.ToggleEmbedDisplay),
		simple("embed-zoom-in", "Make the image at the cursor larger", e.EmbedZoomIn),
		simple("embed-zoom-out", "Make the image at the cursor smaller", e.EmbedZoomOut),
		simple("embed-zoom-reset", "Show the image at the cursor at its initial scale", e.EmbedZoomReset),
		simple("embed-info", "Show the details of the image at the cursor", func() {
			if !e.EmbedInfo() {
				gecore.Echo.AddText("No image at the cursor")
			}
		}),
	}
}
