// Package embed is what the editor shows in place of a reference to an
// external content (an image for now): finding the references in the text
// (Detector), reading the contents (Load) and converting the ones that cannot
// be drawn as they are (Converter). It knows nothing of the layout, the
// cursor or the terminal: the editor lays the contents out, and the drawing
// backend (gecore/graphics) shows them.
package embed

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Kind is the kind of an embedded content.
type Kind int

const (
	KindImage Kind = iota + 1
)

func (k Kind) String() string {
	switch k {
	case KindImage:
		return "image"
	}
	return "content"
}

// Spec is a reference to a content: a row of the text that is nothing else.
type Spec struct {
	Kind Kind
	// Target is the file as written ("img/a.png", "file:a.png" without
	// "file:").
	Target string
	// Alt is the description (Markdown's alt text), if any.
	Alt string
	// Width and Height are the size asked for in the text (the attributes
	// of an HTML <img>), if any: the initial size of the image.
	Width, Height Length
}

// Length is a size asked for: Value pixels, or Value percent of the width of
// the view when Percent. The zero Length is no size.
type Length struct {
	Value   float64
	Percent bool
}

// IsSet tells whether a size is asked for.
func (l Length) IsSet() bool { return l.Value > 0 }

// Detector tells whether row (the bytes of one row, without the newline) is
// a reference to a content and nothing else. It runs for every row laid out:
// it must be quick.
type Detector func(row []byte) (Spec, bool)

var (
	detectorsMu sync.Mutex
	detectors   = map[string]Detector{}
)

func normalize(lang string) string { return strings.ToLower(strings.TrimSpace(lang)) }

// RegisterDetector makes d the Detector of the language lang.
func RegisterDetector(lang string, d Detector) {
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	detectors[normalize(lang)] = d
}

// LookupDetector returns the Detector of lang, if any.
func LookupDetector(lang string) (Detector, bool) {
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	d, ok := detectors[normalize(lang)]
	return d, ok
}

// isRemote tells whether target is not a local file (an URL): those are not
// shown (they stay text).
func isRemote(target string) bool {
	i := strings.Index(target, ":")
	if i <= 1 { // no scheme, or a Windows drive letter ("C:")
		return false
	}
	scheme := strings.ToLower(target[:i])
	return scheme != "file"
}

// Markdown: ![alt](target) or ![alt](target "title") or ![alt](<target>),
// alone on its row.
var reMarkdownImage = regexp.MustCompile(`^[ \t]*!\[([^\]]*)\]\([ \t]*(?:<([^>]+)>|([^ \t()]+))(?:[ \t]+(?:"[^"]*"|'[^']*'))?[ \t]*\)[ \t]*$`)

// MarkdownImage is the Detector of Markdown images: "![alt](path)", and the
// HTML "<img src=...>" (see htmlImage).
func MarkdownImage(row []byte) (Spec, bool) {
	if s, ok := htmlImage(row); ok {
		return s, true
	}
	if !bytes.Contains(row, []byte("![")) {
		return Spec{}, false
	}
	m := reMarkdownImage.FindSubmatch(row)
	if m == nil {
		return Spec{}, false
	}
	target := string(m[2])
	if target == "" {
		target = string(m[3])
	}
	target = strings.TrimPrefix(target, "file:")
	if target == "" || isRemote(target) {
		return Spec{}, false
	}
	return Spec{Kind: KindImage, Target: target, Alt: string(m[1])}, true
}

// Org: an inline image is a link alone on its row ("[[file:a.png]]",
// "[[./a.png]]"), to a file whose name is an image's. With a description
// ("[[file:a.png][foo]]") it is shown too, the description being its alt
// text; a description that is itself a link to an image ("[[file:big.png]
// [file:thumb.png]]") is shown instead, as Org does. "file+sys:" and
// "file+emacs:" are files too; a search option ("::...") is not part of the
// file.
var reOrgImage = regexp.MustCompile(`^[ \t]*\[\[((?:[^\[\]\\]|\\.)+)\](?:\[((?:[^\[\]\\]|\\.)+)\])?\][ \t]*$`)

// OrgImage is the Detector of Org inline images.
func OrgImage(row []byte) (Spec, bool) {
	if !bytes.Contains(row, []byte("[[")) {
		return Spec{}, false
	}
	m := reOrgImage.FindSubmatch(row)
	if m == nil {
		return Spec{}, false
	}
	desc := string(m[2])
	if target, ok := orgImageFile(desc); ok { // the description is an image
		return Spec{Kind: KindImage, Target: target}, true
	}
	target, ok := orgImageFile(string(m[1]))
	if !ok {
		return Spec{}, false
	}
	return Spec{Kind: KindImage, Target: target, Alt: desc}, true
}

// orgImageFile returns the file of an Org link to an image.
func orgImageFile(link string) (string, bool) {
	link = strings.NewReplacer(`\\`, `\`, `\[`, `[`, `\]`, `]`).Replace(link)
	target := link
	explicit := false
	for _, prefix := range []string{"file:", "file+sys:", "file+emacs:"} {
		if t, ok := strings.CutPrefix(link, prefix); ok {
			target, explicit = t, true
			break
		}
	}
	if !explicit && (isRemote(target) ||
		!(strings.HasPrefix(target, "/") || strings.HasPrefix(target, ".") || strings.HasPrefix(target, "~"))) {
		// Without "file:", only an explicit path is a file in Org.
		return "", false
	}
	if i := strings.Index(target, "::"); i >= 0 {
		target = target[:i]
	}
	if target == "" || !IsImageName(target) {
		return "", false
	}
	return target, true
}

// AttrReader reads the size asked for a reference in the rows above it
// (Org's "#+ATTR_ORG: :width 300"). above(k) is the k-th row above (1: the
// one just above); false when there is none.
type AttrReader func(above func(k int) ([]byte, bool)) (width, height Length)

var attrReaders = map[string]AttrReader{} // by language (detectorsMu)

// RegisterAttributes makes r the AttrReader of the language lang.
func RegisterAttributes(lang string, r AttrReader) {
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	attrReaders[normalize(lang)] = r
}

// LookupAttributes returns the AttrReader of lang, if any.
func LookupAttributes(lang string) (AttrReader, bool) {
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	r, ok := attrReaders[normalize(lang)]
	return r, ok
}

var (
	// An affiliated keyword of Org: "#+NAME:", "#+CAPTION[short]:", ...
	reOrgKeyword = regexp.MustCompile(`(?i)^[ \t]*#\+([A-Z_]+)(?:\[[^\]]*\])?:(.*)$`)
	reOrgWidth   = regexp.MustCompile(`(?:^|[ \t]):width[ \t]+([^ \t]+)`)
)

// orgAffiliated are the keywords Org puts above an element (an image link):
// they are gone over to find its attributes.
var orgAffiliated = map[string]bool{
	"NAME": true, "CAPTION": true, "HEADER": true, "PLOT": true, "RESULTS": true,
}

// OrgAttributes is the AttrReader of Org: the width of "#+ATTR_ORG:" in the
// keywords just above the link, or else that of "#+ATTR_HTML:" (as Org does
// for its inline images). A width is a number of pixels ("300", "300px"), a
// percent of the text area ("50%"), or a fraction of it ("0.5"). Org gives
// no height to an inline image.
func OrgAttributes(above func(k int) ([]byte, bool)) (width, height Length) {
	var org, html Length
	for k := 1; k <= 32; k++ {
		row, ok := above(k)
		if !ok {
			break
		}
		m := reOrgKeyword.FindSubmatch(row)
		if m == nil {
			break // the keywords of the link end here
		}
		name := strings.ToUpper(string(m[1]))
		switch {
		case name == "ATTR_ORG":
			if l := orgWidth(string(m[2])); l.IsSet() && !org.IsSet() {
				org = l
			}
		case name == "ATTR_HTML":
			if l := orgWidth(string(m[2])); l.IsSet() && !html.IsSet() {
				html = l
			}
		case strings.HasPrefix(name, "ATTR_") || orgAffiliated[name]:
		default:
			return org.orElse(html), Length{} // not a keyword of the link
		}
	}
	return org.orElse(html), Length{}
}

func (l Length) orElse(o Length) Length {
	if l.IsSet() {
		return l
	}
	return o
}

// orgWidth reads the :width of the attributes of Org.
func orgWidth(attrs string) Length {
	m := reOrgWidth.FindStringSubmatch(attrs)
	if m == nil {
		return Length{}
	}
	v := m[1]
	// A fraction of the text area ("0.5"; Org takes a number with a
	// point below 2 so).
	if strings.Contains(v, ".") && !strings.HasSuffix(v, "%") && !strings.HasSuffix(v, "px") {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 2 {
			return Length{Value: f * 100, Percent: true}
		}
	}
	return parseLength(v)
}

// HTML: <img ...> alone on its row, or in one element that has nothing else
// ("<p align="center"><img src="a.png"></p>", as in READMEs; the alignment
// is not followed). The tag ends on its row.
var (
	reHTMLImage = regexp.MustCompile(`(?i)^[ \t]*(?:<(p|div|center|a|span|figure|picture)\b[^<>]*>[ \t]*)?<img\b([^<>]*?)/?>[ \t]*(?:</(p|div|center|a|span|figure|picture)[ \t]*>[ \t]*)?$`)
	reHTMLAttr  = regexp.MustCompile(`([A-Za-z_:][-A-Za-z0-9_:.]*)(?:[ \t]*=[ \t]*("[^"]*"|'[^']*'|[^ \t"'=<>` + "`" + `]+))?`)
	reHTMLSize  = regexp.MustCompile(`^[ \t]*([0-9]+(?:\.[0-9]+)?)[ \t]*(px|%)?[ \t]*$`)
)

// htmlImage is the detector of an HTML <img> alone on its row.
func htmlImage(row []byte) (Spec, bool) {
	if !bytes.Contains(row, []byte("<")) {
		return Spec{}, false
	}
	m := reHTMLImage.FindSubmatch(row)
	if m == nil {
		return Spec{}, false
	}
	// An element around the image is closed by the same element.
	if open, close := strings.ToLower(string(m[1])), strings.ToLower(string(m[3])); open != close {
		return Spec{}, false
	}
	attrs := htmlAttrs(string(m[2]))
	target := strings.TrimPrefix(attrs["src"], "file:")
	if target == "" || isRemote(target) {
		return Spec{}, false
	}
	return Spec{
		Kind:   KindImage,
		Target: target,
		Alt:    attrs["alt"],
		Width:  parseLength(attrs["width"]),
		Height: parseLength(attrs["height"]),
	}, true
}

// htmlAttrs reads the attributes of a tag (names in lower case, the first of
// a name kept, the quotes taken off the values).
func htmlAttrs(s string) map[string]string {
	attrs := map[string]string{}
	for _, m := range reHTMLAttr.FindAllStringSubmatch(s, -1) {
		name := strings.ToLower(m[1])
		if _, ok := attrs[name]; ok {
			continue
		}
		v := m[2]
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		attrs[name] = strings.TrimSpace(v)
	}
	return attrs
}

// parseLength reads a size of HTML: "300", "300px" or "50%".
func parseLength(s string) Length {
	m := reHTMLSize.FindStringSubmatch(s)
	if m == nil {
		return Length{}
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v <= 0 {
		return Length{}
	}
	return Length{Value: v, Percent: m[2] == "%"}
}
