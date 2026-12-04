package syntax

// Concealer returns the byte ranges [from, to) of a row that are not shown
// (Org's "[[target][" and "]]" around the description of a link). The
// editor shows the row of the cursor as it is. It runs on the UI and draw
// goroutines, for every row drawn: it must be quick.
type Concealer func(row []byte) [][2]int

var concealers = map[string]Concealer{}

// RegisterConcealer makes c the Concealer of the language langName.
func RegisterConcealer(langName string, c Concealer) {
	folderMu.Lock()
	defer folderMu.Unlock()
	concealers[normalizeLangName(langName)] = c
}

// LookupConcealer returns the Concealer of langName, if any.
func LookupConcealer(langName string) (Concealer, bool) {
	folderMu.Lock()
	defer folderMu.Unlock()
	c, ok := concealers[normalizeLangName(langName)]
	return c, ok
}
