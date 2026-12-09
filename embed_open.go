// editorleaf/embed_open.go
//
// Opening an embedded content (an image) with the application the system
// associates with its file, instead of as text in a buffer: an image is not
// text, and its bytes are no use in the editor.

package editorleaf

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/killbuffer"
)

// openExternal opens a file or a URL with the system's opener (tests replace
// it).
var openExternal = openURL

// OpenEmbedExternally opens the content the cursor is on (an image block)
// with the application associated with its file. It returns false when the
// cursor is not on a content.
func (e *Editorleaf) OpenEmbedExternally() bool {
	b := e.cursorEmbed()
	if b == nil {
		return false
	}
	e.OpenFileExternally(b.path)
	return true
}

// IsImageFile tells whether path is the file of an image (by its name): a
// file to open with OpenFileExternally rather than in a buffer.
func IsImageFile(path string) bool { return embed.IsImageName(path) }

// OpenFileExternally opens the file path with the application associated with
// it. When it cannot (no opener, no desktop: ge over ssh) the path is put in
// the kill buffer, which is the clipboard too.
func (e *Editorleaf) OpenFileExternally(path string) {
	if _, err := os.Stat(path); err != nil {
		gecore.Echo.AddText(fmt.Sprintf("Cannot open %s: file not found", path))
		return
	}
	if err := openExternal(path); err != nil {
		gecore.Echo.AddText(fmt.Sprintf("Cannot open %s: %v (copied to the kill buffer)", path, err))
		_ = killbuffer.KillBuffer.PushKillBuffer([][]byte{[]byte(path)}, e.editBuffer.GetNewLine().Bytes())
		return
	}
	gecore.Echo.AddText("Opening " + filepath.Base(path) + " with its application")
}
