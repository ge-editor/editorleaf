package editorleaf

import (
	"slices"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/keychord"
	"github.com/ge-editor/locale"
)

// YesNo and YesNoIgnore are the choices of the usual one-key questions.
var (
	YesNo       = []locale.Answer{locale.AnswerYes, locale.AnswerNo}
	YesNoIgnore = []locale.Answer{locale.AnswerYes, locale.AnswerNo, locale.AnswerIgnore}
)

// AnswerPrompt returns prompt followed by the choices: "Delete x? [y/n]: ".
// prompt ends with a space.
func AnswerPrompt(prompt string, choices []locale.Answer) string {
	return prompt + locale.AnswerChoices(locale.Current(), choices...) + ": "
}

// AnswerLabel returns the letter of a in the current locale ("i"), for a
// question that tells what a letter does.
func AnswerLabel(a locale.Answer) string {
	return locale.Current().AnswerLabel(a)
}

// NewAnswerSession makes a minibuffer session that asks prompt followed by
// the choices (AnswerPrompt) and calls on with the answer. A key that is
// not one of the choices is ignored; C-g cancels as everywhere. The key is
// read by the locale (locale.Locale.Answer), so a key typed with the input
// method on answers too. The minibuffer is left open: on closes it or
// starts the next question.
func NewAnswerSession(prompt string, choices []locale.Answer, on func(locale.Answer)) *Session {
	loc := locale.Current()
	return NewSession(AnswerPrompt(prompt, choices), func(km *keychord.RootNode, _ *Editorleaf) {
		km.BindKeyEvent(func(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
			if a := loc.Answer(ev.Str()); slices.Contains(choices, a) {
				on(a)
			}
			return "", keychord.DispatchExecuted
		})
	})
}

// AskAnswer asks prompt in the minibuffer (NewAnswerSession), and closes the
// minibuffer before on is called with the answer.
func AskAnswer(prompt string, choices []locale.Answer, on func(locale.Answer)) {
	mb := MinibufferManager()
	mb.Start(NewAnswerSession(prompt, choices, func(a locale.Answer) {
		mb.Close()
		on(a)
	}), nil)
}
