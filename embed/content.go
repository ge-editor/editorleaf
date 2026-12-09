package embed

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	// The formats read by image.Decode.
	_ "image/gif"
	_ "image/jpeg"

	_ "golang.org/x/image/webp"
)

// imageExts are the file names that are images drawn as they are.
var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
}

// IsImageName tells whether name is the name of an image file (by its
// extension), or of a file that a Converter makes an image of.
func IsImageName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if imageExts[ext] {
		return true
	}
	_, ok := converterFor(name)
	return ok
}

// ResolvePath returns the file of target, written in the text of the file
// docPath: relative to the directory of docPath, "~" for the home directory,
// %XX escapes decoded.
func ResolvePath(docPath, target string) string {
	target = strings.TrimPrefix(target, "file:")
	if strings.Contains(target, "%") {
		if t, err := url.PathUnescape(target); err == nil {
			target = t
		}
	}
	if t, ok := strings.CutPrefix(target, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			target = filepath.Join(home, t)
		}
	}
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	dir := "."
	if docPath != "" {
		dir = filepath.Dir(docPath)
	}
	if abs, err := filepath.Abs(filepath.Join(dir, target)); err == nil {
		return abs
	}
	return filepath.Join(dir, target)
}

// MaxPixels bounds the images that are read (width x height).
const MaxPixels = 64 << 20

// Content is a content read for display.
type Content struct {
	Path    string
	Format  string // "png", "jpeg", ..., or the converter's name + the format
	Width   int    // pixels
	Height  int
	Size    int64 // bytes of the file
	ModTime time.Time
	Err     error // why it cannot be shown (the other fields may be zero)

	// Key names this content for the terminal (graphics.Source.Key): the
	// path and the modification time.
	Key string

	mu  sync.Mutex
	png []byte // the PNG data, made once (PNG)
}

// PNG returns the content as PNG data: the file itself for a PNG, the image
// decoded and encoded again otherwise.
func (c *Content) PNG() ([]byte, error) {
	if c.Err != nil {
		return nil, c.Err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.png != nil {
		return c.png, nil
	}
	var data []byte
	var err error
	if conv, ok := converterFor(c.Path); ok {
		data, err = conv.Convert(c.Path)
	} else {
		data, err = os.ReadFile(c.Path)
		if err == nil && c.Format != "png" {
			var img image.Image
			img, _, err = image.Decode(bytes.NewReader(data))
			if err == nil {
				var b bytes.Buffer
				err = png.Encode(&b, img)
				data = b.Bytes()
			}
		}
	}
	if err != nil {
		return nil, err
	}
	c.png = data
	return data, nil
}

// cache keeps the contents read, by path. A content is read again when its
// file changed; the file is looked at again at most every statInterval.
var (
	cacheMu sync.Mutex
	cache   = map[string]*cacheEntry{}
)

type cacheEntry struct {
	content *Content
	checked time.Time
}

const statInterval = time.Second

// now is time.Now (tests).
var now = time.Now

// Load returns the content of the file path (an absolute path), read with
// its size; the content is read once while the file does not change.
// Content.Err tells why it cannot be shown.
func Load(path string) *Content {
	t := now()
	cacheMu.Lock()
	e, ok := cache[path]
	if ok && t.Sub(e.checked) < statInterval {
		cacheMu.Unlock()
		return e.content
	}
	cacheMu.Unlock()

	fi, err := os.Stat(path)
	if ok && err == nil && e.content.Err == nil &&
		fi.ModTime().Equal(e.content.ModTime) && fi.Size() == e.content.Size {
		cacheMu.Lock()
		e.checked = t
		cacheMu.Unlock()
		return e.content
	}

	c := read(path, fi, err)
	cacheMu.Lock()
	cache[path] = &cacheEntry{content: c, checked: t}
	cacheMu.Unlock()
	return c
}

// Forget drops path from the cache (its file was closed, or is known to
// have changed).
func Forget(path string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	delete(cache, path)
}

func read(path string, fi os.FileInfo, statErr error) *Content {
	c := &Content{Path: path}
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			c.Err = fmt.Errorf("file not found")
		} else {
			c.Err = statErr
		}
		return c
	}
	if fi.IsDir() {
		c.Err = fmt.Errorf("is a directory")
		return c
	}
	c.Size, c.ModTime = fi.Size(), fi.ModTime()
	c.Key = fmt.Sprintf("%s@%d", path, fi.ModTime().UnixNano())

	if conv, ok := converterFor(path); ok {
		w, h, format, err := conv.Size(path)
		c.Width, c.Height, c.Format, c.Err = w, h, conv.Name()+"/"+format, err
		return c
	}
	if !imageExts[strings.ToLower(filepath.Ext(path))] {
		c.Err = fmt.Errorf("unsupported format")
		return c
	}
	f, err := os.Open(path)
	if err != nil {
		c.Err = err
		return c
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		c.Err = fmt.Errorf("cannot read the image: %w", err)
		return c
	}
	c.Width, c.Height, c.Format = cfg.Width, cfg.Height, format
	switch {
	case cfg.Width <= 0 || cfg.Height <= 0:
		c.Err = fmt.Errorf("empty image")
	case int64(cfg.Width)*int64(cfg.Height) > MaxPixels:
		c.Err = fmt.Errorf("image too large (%dx%d)", cfg.Width, cfg.Height)
	}
	return c
}
