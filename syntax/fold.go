// editorleaf/syntax/fold.go
//
// The ranges of rows a buffer can fold (hide), for the editor's folding.
// They come from one of two places:
//
//   - a Folder registered for the language: a function that computes them
//     from the rows at once, on the UI goroutine. For languages whose
//     structure is found line by line cheaply (Org), so that the ranges are
//     right just after an edit;
//   - otherwise the outline of the buffer's Parser (OutlineProvider): every
//     scope is a fold. It is computed by the Worker and arrives a moment
//     after an edit (shifted meanwhile, see entry.shiftOutline).

package syntax

import "sync"

// Fold is a range of rows that can be hidden: Start is its header row, which
// stays shown, and the rows Start+1 to End (inclusive) are hidden when the
// range is folded. Rows are buffer row indexes.
type Fold struct {
	Start, End int

	// Kind tells what the range is, for the language's own commands
	// ("subtree", "body", "drawer" ... for Org; "scope" for a range made
	// from the outline).
	Kind string

	// Level is the depth of the range, 1 for an outermost one; a language
	// may use its own levels (an Org headline's number of stars).
	Level int
}

// Folder computes the folds of a text: rows are the rows of the buffer
// (without their newlines). It runs on the UI goroutine, so it must be
// quick. The folds are sorted by Start, enclosing ranges before the ranges
// they contain.
type Folder func(rows [][]byte) []Fold

var (
	folderMu sync.Mutex
	folders  = map[string]Folder{}
)

// RegisterFolder makes f the Folder of the language langName (a lang.Mode's
// Name(), matched without case, as Register).
func RegisterFolder(langName string, f Folder) {
	folderMu.Lock()
	defer folderMu.Unlock()
	folders[normalizeLangName(langName)] = f
}

// LookupFolder returns the Folder registered for langName, if any.
func LookupFolder(langName string) (Folder, bool) {
	folderMu.Lock()
	defer folderMu.Unlock()
	f, ok := folders[normalizeLangName(langName)]
	return f, ok
}

// StartupFolder chooses the ranges a view folds when it first shows a
// buffer of its language (Org's #+STARTUP): folds are the ranges of the
// Folder for rows. asked reports whether the text asks for a startup state
// of its own: then out is folded (nil folds nothing), and the folds saved
// for the file are not restored; otherwise out is folded only when nothing
// was saved.
type StartupFolder func(rows [][]byte, folds []Fold) (out []Fold, asked bool)

var startupFolders = map[string]StartupFolder{}

// RegisterStartupFolder makes f the StartupFolder of the language langName.
// It is used only with a Folder.
func RegisterStartupFolder(langName string, f StartupFolder) {
	folderMu.Lock()
	defer folderMu.Unlock()
	startupFolders[normalizeLangName(langName)] = f
}

// LookupStartupFolder returns the StartupFolder of langName, if any.
func LookupStartupFolder(langName string) (StartupFolder, bool) {
	folderMu.Lock()
	defer folderMu.Unlock()
	f, ok := startupFolders[normalizeLangName(langName)]
	return f, ok
}

// FoldsFromOutline makes the folds of an outline: one per scope that has
// rows after its header row, Kind "scope", Level its depth among the
// scopes.
func FoldsFromOutline(scopes []Scope) []Fold {
	var (
		folds []Fold
		open  []int // EndRow of the enclosing scopes
	)
	for _, s := range scopes {
		for len(open) > 0 && open[len(open)-1] < s.HeaderRow {
			open = open[:len(open)-1]
		}
		open = append(open, s.EndRow)
		if s.EndRow <= s.HeaderRow {
			continue
		}
		folds = append(folds, Fold{Start: s.HeaderRow, End: s.EndRow, Kind: "scope", Level: len(open)})
	}
	return folds
}
