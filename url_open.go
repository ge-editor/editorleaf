package editorleaf

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/killbuffer"
)

// urlRe finds a URL in a row: a scheme that is safe to hand to the system,
// then everything up to a space or a character that does not belong to a URL.
// Characters outside ASCII end it too: in Japanese text a URL is often
// followed by the next word with no space ("https://example.com/aです"), and
// browsers copy a URL in its percent-encoded (ASCII) form. The punctuation
// that ends a sentence is taken off by trimURL.
//
// The case folding is for the scheme only, (?i:...): applied to the class it
// would fold the characters of \x{80}-\x{10FFFF} too, and U+017F and U+212A
// (the long s and the Kelvin sign) fold to 's' and 'k', which would be left out
// of the URL: "https://pkg.go.dev" would end at "https://p".
var urlRe = regexp.MustCompile("(?i:https?|ftp|file)://[^\\s<>\"'`\\x00-\\x1f\\x{80}-\\x{10FFFF}]+")

// trimURL takes off what a URL is followed by in text: the punctuation of a
// sentence, and a closing bracket that has no opening one in the URL
// ("(see https://example.com/a)" and "[x](https://example.com/a)").
func trimURL(u string) string {
	for u != "" {
		last := u[len(u)-1]

		switch {
		case strings.IndexByte(".,;:!?*", last) >= 0:
			u = u[:len(u)-1]

		case last == ')' && strings.Count(u, ")") > strings.Count(u, "("),
			last == ']' && strings.Count(u, "]") > strings.Count(u, "["),
			last == '}' && strings.Count(u, "}") > strings.Count(u, "{"):
			u = u[:len(u)-1]

		default:
			return u
		}
	}

	return u
}

// urlSchemeAtStart is true for a piece that begins with a URL scheme.
var urlSchemeAtStart = regexp.MustCompile("(?i)^(?:https?|ftp|file)://")

// urlSpan is a part [start, end) of a match of urlRe.
type urlSpan struct{ start, end int }

// splitMarkdownLinks cuts a match of urlRe where Markdown links meet. A link
// "[https://a.example](https://a.example)" has no space in it, so urlRe takes
// it for one URL; "](" ends the one and starts the other, and so does ")["
// ("[x](https://a.example)[y](https://b.example)"). The pieces that do not
// begin with a scheme (the text of a link, "[y") are not URLs.
func splitMarkdownLinks(m string) []urlSpan {
	var spans []urlSpan

	start := 0

	for i := 0; i < len(m); {
		switch {
		case strings.HasPrefix(m[i:], "]("):
			spans = append(spans, urlSpan{start, i})
			i += 2
			start = i

		case strings.HasPrefix(m[i:], ")["):
			spans = append(spans, urlSpan{start, i + 1}) // the ")" is the end of the URL
			i += 2
			start = i - 1 // "[": text of a link, dropped below

		default:
			i++
		}
	}

	spans = append(spans, urlSpan{start, len(m)})

	out := spans[:0]

	for _, sp := range spans {
		if urlSchemeAtStart.MatchString(m[sp.start:sp.end]) {
			out = append(out, sp)
		}
	}

	return out
}

// findURL returns the URL at byte column col of row: the one that covers the
// cursor (or ends right at it). Failing that, the only URL of the row, so that
// the command works from anywhere on a line that has one.
func findURL(row []byte, col int) (url string, ok bool) {
	var all []string

	for _, m := range urlRe.FindAllIndex(row, -1) {
		for _, sp := range splitMarkdownLinks(string(row[m[0]:m[1]])) {
			from := m[0] + sp.start

			u := trimURL(string(row[from : m[0]+sp.end]))
			if u == "" {
				continue
			}

			if end := from + len(u); col >= from && col <= end {
				return u, true
			}

			all = append(all, u)
		}
	}

	// Two links to one address ("[a.example](a.example)") are one URL.
	if len(all) > 1 {
		same := true

		for _, u := range all[1:] {
			if u != all[0] {
				same = false
			}
		}

		if same {
			all = all[:1]
		}
	}

	if len(all) == 1 {
		return all[0], true
	}

	return "", false
}

// openCommand returns the program that opens a URL on this system.
func openCommand(url string) *exec.Cmd {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url)
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return exec.Command("xdg-open", url)
	}
}

// openURL hands the URL to the system's opener and does not wait for it.
func openURL(url string) error {
	cmd := openCommand(url)

	if err := cmd.Start(); err != nil {
		return err
	}

	go func() { _ = cmd.Wait() }() // do not leave a zombie

	return nil
}

// OpenURL opens the URL at the cursor (see findURL) with the system's
// opener. When it cannot be opened (no opener, no desktop: ge over ssh) the
// URL is put in the kill buffer, which is the clipboard too.
func (e *Editorleaf) OpenURL() {
	// On an image: its file with its application (embed_open.go).
	if e.OpenEmbedExternally() {
		return
	}
	pos := e.meta.RowsPos

	row := e.editBuffer.Rows().Row(pos.RowIndex)
	if row == nil {
		return
	}

	url, ok := findURL(row.Bytes(), pos.ColIndex)
	if !ok {
		gecore.Echo.AddText("No URL at the cursor")
		return
	}

	e.openURLString(url)
}

// OpenURLString opens url with the system's opener, as OpenURL does (when it
// cannot, the URL goes to the kill buffer).
func (e *Editorleaf) OpenURLString(url string) { e.openURLString(url) }

func (e *Editorleaf) openURLString(url string) {
	if err := openURL(url); err != nil {
		gecore.Echo.AddText(fmt.Sprintf("Cannot open %s: %v (copied to the kill buffer)", url, err))

		_ = killbuffer.KillBuffer.PushKillBuffer([][]byte{[]byte(url)}, e.editBuffer.GetNewLine().Bytes())

		return
	}

	gecore.Echo.AddText("Opening " + url)
}
