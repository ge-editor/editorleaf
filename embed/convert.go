package embed

import (
	"path/filepath"
	"strings"
	"sync"
)

// Converter makes an image of a content that cannot be drawn as it is (the
// pages of a PDF, with an external tool, say). It never changes the file:
// the image is kept in memory (Content.PNG).
//
// None is registered yet: the images are drawn as they are.
type Converter interface {
	// Name names the converter ("pdf").
	Name() string
	// Exts are the extensions of the files it converts (".pdf").
	Exts() []string
	// Size returns the size in pixels of the image it makes of path, and
	// the format of that image.
	Size(path string) (w, h int, format string, err error)
	// Convert returns the image of path as PNG data.
	Convert(path string) ([]byte, error)
}

var (
	convMu     sync.Mutex
	converters = map[string]Converter{} // by extension
)

// RegisterConverter makes c the converter of the files of its extensions.
func RegisterConverter(c Converter) {
	convMu.Lock()
	defer convMu.Unlock()
	for _, ext := range c.Exts() {
		converters[strings.ToLower(ext)] = c
	}
}

func converterFor(path string) (Converter, bool) {
	convMu.Lock()
	defer convMu.Unlock()
	c, ok := converters[strings.ToLower(filepath.Ext(path))]
	return c, ok
}
