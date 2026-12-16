//go:build !debug

package editorleaf

// checkLayoutText: see layout_check_debug.go. Nothing in a release build.
func (e *Editorleaf) checkLayoutText(rowIndex int, text []byte) {}
