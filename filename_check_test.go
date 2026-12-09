package editorleaf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnusualFileName(t *testing.T) {
	for path, want := range map[string]string{
		"main.go":           "",
		"/a/b/my file.txt":  "",
		"日本語.md":            "",
		".gitignore":        "",
		"****":              `contains '*'`,
		"/tmp/a?b[1].go":    `contains '?' '[' ']'`,
		"x|y":               `contains '|'`,
		"tab\there":         `contains '\t'`,
		" lead":             "starts with a space",
		"trail ":            "ends with a space",
		"/dir with *?/name": "", // only the base name is looked at
	} {
		if got := unusualFileName(path); got != want {
			t.Errorf("unusualFileName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestNewFileNameWarning(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "****")
	if err := os.WriteFile(existing, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if w := newFileNameWarning(existing); w != "" {
		t.Errorf("an existing file is warned about: %q", w)
	}
	if w := newFileNameWarning(filepath.Join(dir, "*?")); w == "" {
		t.Error("a new file named *? is not warned about")
	}
	if w := newFileNameWarning(filepath.Join(dir, "new.go")); w != "" {
		t.Errorf("a plain new file is warned about: %q", w)
	}
	if w := newFileNameWarning(""); w != "" {
		t.Errorf("no path: %q", w)
	}
}
