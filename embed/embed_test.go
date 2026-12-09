package embed

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMarkdownImage(t *testing.T) {
	cases := []struct {
		row, target, alt string
		ok               bool
	}{
		{"![cat](img/cat.png)", "img/cat.png", "cat", true},
		{"  ![](a.jpg)  ", "a.jpg", "", true},
		{`![x](a.png "title")`, "a.png", "x", true},
		{"![x](<a b.png>)", "a b.png", "x", true},
		{"![x](file:a.png)", "a.png", "x", true},
		{"![x](https://example.com/a.png)", "", "", false},
		{"text ![x](a.png)", "", "", false},
		{"![x](a.png) text", "", "", false},
		{"[x](a.png)", "", "", false},
		{"![x](C:/img/a.png)", "C:/img/a.png", "x", true},
	}
	for _, c := range cases {
		s, ok := MarkdownImage([]byte(c.row))
		if ok != c.ok || s.Target != c.target || s.Alt != c.alt || (ok && s.Kind != KindImage) {
			t.Errorf("MarkdownImage(%q) = %+v %v", c.row, s, ok)
		}
	}
}

func TestOrgImage(t *testing.T) {
	cases := []struct {
		row, target string
		ok          bool
		alt         string
	}{
		{"[[file:a.png]]", "a.png", true, ""},
		{"  [[./img/b.JPG]] ", "./img/b.JPG", true, ""},
		{"[[/abs/c.webp]]", "/abs/c.webp", true, ""},
		{"[[~/d.gif]]", "~/d.gif", true, ""},
		{"[[file+sys:e.png]]", "e.png", true, ""},
		{"[[file+emacs:f.png]]", "f.png", true, ""},
		{"[[file:g.png::search]]", "g.png", true, ""},
		{`[[file:h\]i.png]]`, "h]i.png", true, ""},
		// A description that is an image: the description is shown.
		{"[[file:big.png][file:thumb.png]]", "thumb.png", true, ""},
		{"[[https://x.org][file:thumb.png]]", "thumb.png", true, ""},
		// A description of text: the image, with the description as its alt.
		{"[[file:a.png][foo]]", "a.png", true, "foo"},
		{"[[./b.png][a picture of b]]", "./b.png", true, "a picture of b"},
		{"[[https://x.org][desc]]", "", false, ""},
		{"[[file:notes.org]]", "", false, ""},
		{"[[a.png]]", "", false, ""}, // not a path in Org (a link to a heading)
		{"[[https://x/a.png]]", "", false, ""},
		{"see [[file:a.png]]", "", false, ""},
		{"[[file:a.png]] [[file:b.png]]", "", false, ""},
	}
	for _, c := range cases {
		s, ok := OrgImage([]byte(c.row))
		if ok != c.ok || s.Target != c.target || s.Alt != c.alt {
			t.Errorf("OrgImage(%q) = %+v %v", c.row, s, ok)
		}
	}
}

func TestOrgAttributes(t *testing.T) {
	cases := []struct {
		above []string // from the row just above, up
		width Length
	}{
		{[]string{"#+ATTR_ORG: :width 300"}, Length{300, false}},
		{[]string{"#+attr_org: :width 300px :align center"}, Length{300, false}},
		{[]string{"#+ATTR_ORG: :width 50%"}, Length{50, true}},
		{[]string{"#+ATTR_ORG: :width 0.5"}, Length{50, true}},
		{[]string{"#+ATTR_ORG: :width nil"}, Length{}},
		// Over the other keywords of the link.
		{[]string{"#+NAME: fig:a", "#+CAPTION: A picture", "#+ATTR_ORG: :width 120"}, Length{120, false}},
		{[]string{"#+CAPTION[short]: long", "#+ATTR_LATEX: :width 0.9\\textwidth", "#+ATTR_ORG: :width 80"}, Length{80, false}},
		// ATTR_HTML when there is no ATTR_ORG width, ATTR_ORG first.
		{[]string{"#+ATTR_HTML: :width 400"}, Length{400, false}},
		{[]string{"#+ATTR_HTML: :width 400", "#+ATTR_ORG: :width 90"}, Length{90, false}},
		// Not the keywords of the link.
		{[]string{"text", "#+ATTR_ORG: :width 300"}, Length{}},
		{[]string{"", "#+ATTR_ORG: :width 300"}, Length{}},
		{[]string{"#+TITLE: doc", "#+ATTR_ORG: :width 300"}, Length{}},
		{nil, Length{}},
	}
	for _, c := range cases {
		above := func(k int) ([]byte, bool) {
			if k-1 < len(c.above) {
				return []byte(c.above[k-1]), true
			}
			return nil, false
		}
		w, h := OrgAttributes(above)
		if w != c.width || h.IsSet() {
			t.Errorf("OrgAttributes(%q) = %+v %+v, want %+v", c.above, w, h, c.width)
		}
	}
}

func TestDetectorRegistry(t *testing.T) {
	RegisterDetector(" MarkDown ", MarkdownImage)
	if _, ok := LookupDetector("markdown"); !ok {
		t.Fatal("detector not found")
	}
	if _, ok := LookupDetector("go"); ok {
		t.Fatal("unexpected detector")
	}
}

func TestResolvePath(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := map[[2]string]string{
		{"/doc/notes.md", "img/a.png"}:      "/doc/img/a.png",
		{"/doc/notes.md", "../a.png"}:       "/a.png",
		{"/doc/notes.md", "/abs/a.png"}:     "/abs/a.png",
		{"/doc/notes.md", "file:a%20b.png"}: "/doc/a b.png",
		{"/doc/notes.md", "~/a.png"}:        filepath.Join(home, "a.png"),
	}
	for in, want := range cases {
		if got := ResolvePath(in[0], in[1]); got != want {
			t.Errorf("ResolvePath(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func writeImage(t *testing.T, path string, w, h int, enc func(*os.File, image.Image) error) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := enc(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "a.png")
	jpgPath := filepath.Join(dir, "b.jpg")
	writeImage(t, pngPath, 30, 20, func(f *os.File, i image.Image) error { return png.Encode(f, i) })
	writeImage(t, jpgPath, 12, 7, func(f *os.File, i image.Image) error { return jpeg.Encode(f, i, nil) })

	c := Load(pngPath)
	if c.Err != nil || c.Width != 30 || c.Height != 20 || c.Format != "png" || c.Key == "" {
		t.Fatalf("png: %+v", c)
	}
	data, err := c.PNG()
	raw, _ := os.ReadFile(pngPath)
	if err != nil || !bytes.Equal(data, raw) {
		t.Fatal("a PNG is given as it is")
	}
	if Load(pngPath) != c {
		t.Fatal("not cached")
	}

	j := Load(jpgPath)
	if j.Err != nil || j.Width != 12 || j.Height != 7 || j.Format != "jpeg" {
		t.Fatalf("jpeg: %+v", j)
	}
	data, err = j.PNG()
	if err != nil {
		t.Fatal(err)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" || cfg.Width != 12 {
		t.Fatalf("jpeg not converted to png: %v %v %+v", err, format, cfg)
	}

	if m := Load(filepath.Join(dir, "missing.png")); m.Err == nil {
		t.Fatal("missing file has no error")
	}
	txt := filepath.Join(dir, "x.txt")
	os.WriteFile(txt, []byte("x"), 0o644)
	if m := Load(txt); m.Err == nil {
		t.Fatal("unsupported format has no error")
	}
	bad := filepath.Join(dir, "bad.png")
	os.WriteFile(bad, []byte("not a png"), 0o644)
	if m := Load(bad); m.Err == nil {
		t.Fatal("broken image has no error")
	}
}

func TestLoadSeesChanges(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.png")
	writeImage(t, p, 4, 4, func(f *os.File, i image.Image) error { return png.Encode(f, i) })
	clock := time.Unix(100, 0)
	now = func() time.Time { return clock }
	defer func() { now = time.Now }()

	c := Load(p)
	writeImage(t, p, 8, 2, func(f *os.File, i image.Image) error { return png.Encode(f, i) })
	os.Chtimes(p, time.Unix(200, 0), time.Unix(200, 0))
	if Load(p) != c {
		t.Fatal("looked at the file again before statInterval")
	}
	clock = clock.Add(statInterval + time.Millisecond)
	c2 := Load(p)
	if c2 == c || c2.Width != 8 || c2.Key == c.Key {
		t.Fatalf("change not seen: %+v", c2)
	}
	Forget(p)
	if Load(p) == c2 {
		t.Fatal("Forget did not drop the content")
	}
}

type fakeConv struct{}

func (fakeConv) Name() string   { return "fake" }
func (fakeConv) Exts() []string { return []string{".fake"} }
func (fakeConv) Size(string) (int, int, string, error) {
	return 3, 2, "png", nil
}
func (fakeConv) Convert(string) ([]byte, error) { return []byte("converted"), nil }

func TestConverter(t *testing.T) {
	RegisterConverter(fakeConv{})
	defer func() { convMu.Lock(); delete(converters, ".fake"); convMu.Unlock() }()
	dir := t.TempDir()
	p := filepath.Join(dir, "doc.fake")
	os.WriteFile(p, []byte("source"), 0o644)
	if !IsImageName(p) {
		t.Fatal("converted files are images")
	}
	c := Load(p)
	if c.Err != nil || c.Width != 3 || c.Format != "fake/png" {
		t.Fatalf("converted: %+v", c)
	}
	if data, _ := c.PNG(); string(data) != "converted" {
		t.Fatal("not converted")
	}
	if b, _ := os.ReadFile(p); string(b) != "source" {
		t.Fatal("the file was changed")
	}
}

func TestHTMLImage(t *testing.T) {
	cases := []struct {
		row, target, alt string
		w, h             Length
		ok               bool
	}{
		{`<img src="a.png">`, "a.png", "", Length{}, Length{}, true},
		{`  <IMG SRC='img/b.jpg' ALT="a b" />  `, "img/b.jpg", "a b", Length{}, Length{}, true},
		{`<img src=c.png width=300>`, "c.png", "", Length{300, false}, Length{}, true},
		{`<img width="50%" src="d.png" height="120px">`, "d.png", "", Length{50, true}, Length{120, false}, true},
		{`<img src="e.png" width="auto">`, "e.png", "", Length{}, Length{}, true},
		{`<p align="center"><img src="f.png" width="200"></p>`, "f.png", "", Length{200, false}, Length{}, true},
		{`<div><img src="g.png"/></div>`, "g.png", "", Length{}, Length{}, true},
		{`<a href="x"><img src="h.png"></a>`, "h.png", "", Length{}, Length{}, true},
		{`<p><img src="i.png"></div>`, "", "", Length{}, Length{}, false}, // not the same element
		{`<img src="https://x/a.png">`, "", "", Length{}, Length{}, false},
		{`<img src="data:image/png;base64,AAAA">`, "", "", Length{}, Length{}, false},
		{`<img alt="no src">`, "", "", Length{}, Length{}, false},
		{`text <img src="a.png">`, "", "", Length{}, Length{}, false},
		{`<img src="a.png"> text`, "", "", Length{}, Length{}, false},
		{`<img src="a.png"`, "", "", Length{}, Length{}, false}, // the tag goes on to the next row
		{`<img src="a.png"><img src="b.png">`, "", "", Length{}, Length{}, false},
	}
	for _, c := range cases {
		s, ok := MarkdownImage([]byte(c.row))
		if ok != c.ok || s.Target != c.target || s.Alt != c.alt || s.Width != c.w || s.Height != c.h {
			t.Errorf("MarkdownImage(%q) = %+v %v", c.row, s, ok)
		}
	}
}
