package editorleaf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The check of the name of a new file before it is saved.
//
// C-x C-f creates a buffer for whatever was typed: a stray "****" or
// "foo?.go" becomes a buffer that a save would write as a file of that name.
// When a buffer is saved to a file that does not exist yet and whose name
// looks like such a mistake, the save asks first (SaveFileThen, the
// "Save modified buffer?" of the quit guard). A file that exists is saved
// without asking: its name is not new.

// unusualFileNameChars are the characters that are a pattern or a quote for
// a shell or another OS, rarely a part of a real file name.
const unusualFileNameChars = `*?[]{}<>|"\`

// unusualFileName tells what is unusual in the base name of path, or "" when
// nothing is: the characters of unusualFileNameChars, control characters,
// and a space at the start or the end.
func unusualFileName(path string) string {
	base := filepath.Base(path)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}

	var reasons []string
	var chars []string
	seen := map[rune]bool{}
	for _, r := range base {
		if seen[r] {
			continue
		}
		if strings.ContainsRune(unusualFileNameChars, r) || r < 0x20 || r == 0x7f {
			seen[r] = true
			chars = append(chars, fmt.Sprintf("%q", r))
		}
	}
	if len(chars) > 0 {
		reasons = append(reasons, "contains "+strings.Join(chars, " "))
	}
	if t := strings.TrimLeft(base, " 　"); t != base {
		reasons = append(reasons, "starts with a space")
	}
	if t := strings.TrimRight(base, " 　"); t != base {
		reasons = append(reasons, "ends with a space")
	}
	return strings.Join(reasons, ", ")
}

// newFileNameWarning is the warning for saving eb's buffer to path: what is
// unusual in its name when the file does not exist yet, "" otherwise.
func newFileNameWarning(path string) string {
	if path == "" {
		return ""
	}
	if _, err := os.Lstat(path); err == nil {
		return "" // an existing file (or link): its name is not new
	}
	return unusualFileName(path)
}
