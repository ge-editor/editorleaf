// editorleaf/mode_keymap.go
//
// The keys of a language mode: a keymap that is only in effect while the
// editor shows a buffer of that mode (the Org commands in an Org buffer),
// tried before the editor's own keymap.

package editorleaf

import (
	"strings"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/keychord"
)

// ModeKeymapBinder binds the keys of a language mode for editor e. It is
// called once per editor, when the editor first shows a buffer of the mode.
type ModeKeymapBinder func(root *keychord.RootNode, e *Editorleaf)

// modeKeymapBinders are the binders by normalized mode name. Registered at
// start up, read on the UI goroutine.
var modeKeymapBinders = map[string]ModeKeymapBinder{}

// RegisterModeKeymap registers the keys of the language mode named modeName
// (lang.Mode.Name(), matched without case).
//
// In an editor that shows a buffer of the mode, a key goes to that keymap
// first and, unless it ran something there, to the editor's own keymap as
// well: the two follow a key sequence side by side, as the key layers do, so
// that a prefix both use (Esc, C-c) still leads to the bindings of each
// (ESC x stays ESC x). A key that depends on where the cursor is (Tab on a
// headline) is bound with BindKeyEvent and returns DispatchNotFound where it
// means nothing, so that the editor's key does its usual work there.
func RegisterModeKeymap(modeName string, bind ModeKeymapBinder) {
	modeKeymapBinders[normalizeModeName(modeName)] = bind
}

func normalizeModeName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// modeName is the normalized name of the mode of the buffer, "" if none.
func (e *Editorleaf) modeName() string {
	if e.editBuffer == nil {
		return ""
	}
	m := e.editBuffer.GetLangMode()
	if m == nil || *m == nil {
		return ""
	}
	return normalizeModeName((*m).Name())
}

// modeKeymap returns the keymap of the mode of the buffer, nil if the mode
// has none. Only an editor of the tree has one (not the minibuffer).
func (e *Editorleaf) modeKeymap() *keychord.RootNode {
	if e.mode != ModeEditor || len(modeKeymapBinders) == 0 {
		return nil
	}
	name := e.modeName()
	bind, ok := modeKeymapBinders[name]
	if !ok {
		return nil
	}
	if km, ok := e.modeKeymaps[name]; ok {
		return km
	}
	km := keychord.NewRootNode()
	bind(km, e)
	if e.modeKeymaps == nil {
		e.modeKeymaps = map[string]*keychord.RootNode{}
	}
	e.modeKeymaps[name] = km
	return km
}

// dispatchKeymaps gives ev to the keymap of the mode, when there is one,
// and to the editor's own keymap, side by side (see RegisterModeKeymap):
//
//   - a keymap in the middle of a sequence that the other has not begun has
//     the key to itself;
//   - otherwise the mode's keymap is asked first; what it runs is done, and
//     the editor's keymap starts again. Then the editor's keymap; what it
//     runs is done too, and the mode's keymap starts again. A key that is
//     the prefix of a binding of either is a prefix.
func (e *Editorleaf) dispatchKeymaps(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
	ed := e.keyDispatcher
	km := e.modeKeymap()
	if km == nil {
		return ed.Dispatch(ev)
	}
	modeIn, edIn := km.InPrefix(), ed.InPrefix()
	switch {
	case edIn && !modeIn:
		return ed.Dispatch(ev)
	case modeIn && !edIn:
		return km.Dispatch(ev)
	}

	ms, mres := km.Dispatch(ev)
	if mres == keychord.DispatchExecuted {
		ed.Reset()
		return ms, mres
	}
	es, eres := ed.Dispatch(ev)
	switch {
	case eres == keychord.DispatchExecuted:
		km.Reset()
		return es, eres
	case mres == keychord.DispatchPrefix:
		return ms, mres
	}
	return es, eres
}

// ModeCommandsFunc returns the ESC x commands of a language mode for
// editor e.
type ModeCommandsFunc func(e *Editorleaf) []*Command

// modeCommandFuncs are the functions by normalized mode name.
var modeCommandFuncs = map[string]ModeCommandsFunc{}

// RegisterModeCommands registers the ESC x commands of the language mode
// named modeName (matched without case): they are offered in an editor that
// shows a buffer of the mode (org-export-markdown in an Org buffer).
func RegisterModeCommands(modeName string, f ModeCommandsFunc) {
	modeCommandFuncs[normalizeModeName(modeName)] = f
}

// registeredModeCommands returns the commands registered for the mode of
// the buffer.
func (e *Editorleaf) registeredModeCommands() []*Command {
	f, ok := modeCommandFuncs[e.modeName()]
	if !ok {
		return nil
	}
	return f(e)
}
