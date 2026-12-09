// editorleaf/quitguard.go
//
// ge/key.go
//   ge/mode/mode.go
//     ge/modes/quitting_mode.go
//       gecore/quitguard_manager.go (manage quitguard list)
//         editorleaf/editorleaf.go  (register to quitguard manager)
//           editorleaf/quitguard.go

package editorleaf

import (
	"fmt"
	"slices"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/buffer"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/theme"
)

// implements QuitGuardResolver interface
// in gecore/quitguard_manager.go
type quitGuard struct {
	bufferSets *buffer.BufferSets
	// snapshot is the list of buffer sets taken when the questions start.
	// BufferSets changes its order whenever a buffer is used, so the
	// questions go through a copy, by index.
	snapshot     buffer.BufferSets
	currentIndex int

	MinibufferManager *MinibufferManagerStruct
	RootNode          *keychord.RootNode
}

func NewQuitGuard(bufferSets *buffer.BufferSets) gecore.QuitGuardResolver {
	return &quitGuard{
		bufferSets:        bufferSets,
		MinibufferManager: MinibufferManager(),
		RootNode:          keychord.NewRootNode(),
	}
}

func (qg *quitGuard) Priority() int {
	return 50
}

func (qg *quitGuard) Name() string {
	return "quitGuard"
}

func (qg *quitGuard) Keys() *keychord.RootNode {
	return qg.RootNode
}

func (qg *quitGuard) WillEnter() {
	qg.ConfirmFunc()
}

func (qg *quitGuard) WillExit() {
}

func (qg *quitGuard) Draw() bool {
	// これは不要、呼び出すと echo line が消える
	// qg.MinibufferManager.Draw(screen.Get().Screen)
	return false
}

func (qg *quitGuard) ConfirmFunc() {
	qg.currentIndex = 0
	qg.snapshot = slices.Clone(*qg.bufferSets)
	qg.askNext()
}

func findMetaInTree(killTargetBuf *editbuffer.EditBuffer) *buffer.Meta {
	var meta *buffer.Meta // nil

	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		e, ok := l.(*Editorleaf)
		if ok {
			// Use the meta the leaf is actually using. BufferSets.GetMeta
			// pops the buffer's stack, which is empty while a leaf shows
			// the buffer, and would give a new meta (position 0:0).
			if meta == nil && e.editBuffer == killTargetBuf {
				meta = e.meta
			}
		}
		return true
	})

	return meta
}

func (qg *quitGuard) askNext() {
	if qg.currentIndex >= len(qg.snapshot) {
		qg.MinibufferManager.Close()
		gecore.QuitGuardManager.HandleNextResolver()
		return
	}

	buffSet := qg.snapshot[qg.currentIndex]

	// Saves the state of the first editorleaf found in the tree.
	meta := findMetaInTree(buffSet.EditBuffer)
	if meta == nil {
		// Not shown in the tree: use the last stacked meta without
		// popping it. With no meta there is no position to save; do not
		// overwrite the saved one with 0:0.
		if ms := buffSet.GetMetas(); len(ms) > 0 {
			meta = ms[len(ms)-1]
		}
	}
	if meta != nil {
		saveStateIfFile(buffSet.EditBuffer, meta)
	}

	if !buffSet.IsDirtyFlag() {
		qg.currentIndex++
		qg.askNext()
		return // Not modified
	}

	base := buffSet.GetBase()
	// Looked at now, not from an earlier check: the file may have been
	// changed by another program while ge was open.
	changedOnDisk := buffSet.DiskDiffers()
	prompt := fmt.Sprintf("Save modified buffer %s? [y/n]: ", base)
	if changedOnDisk {
		prompt = fmt.Sprintf("Save modified buffer %s? It was changed on disk after it was read; saving overwrites it. [y/n]: ", base)
	} else if warning := newFileNameWarning(buffSet.GetPath()); warning != "" {
		// A new file whose name looks like a mistake (filename_check.go):
		// the answer to this question is the confirmation.
		prompt = fmt.Sprintf("Save modified buffer %s? It is a new file and its name %s. [y/n]: ", base, warning)
	}

	mbSession := NewSession(prompt, func(km *keychord.RootNode, miniEditor *Editorleaf) {
		km.BindKeyEvent(func(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
			// gelog.Info("bindkey")
			switch ev.Str() {
			case "y", "Y":
				// The file may have been changed while the question was
				// open: ask again, now with the warning.
				if !changedOnDisk && buffSet.DiskDiffers() {
					qg.MinibufferManager.Close()
					qg.askNext()
					return "", keychord.DispatchExecuted
				}
				// The version on disk is kept by the backup.
				if changedOnDisk {
					if err := buffSet.Backup(); err != nil {
						gecore.Echo.AddText("⚠ backup: " + err.Error() + " " + base).WithStyle(theme.ColorEchoYellow)
					}
				}
				// save
				_, err := buffSet.Save()
				if err != nil {
					gecore.Echo.AddText("⚠" + err.Error() + " " + base).WithStyle(theme.ColorEchoRed)
				} else {
					qg.currentIndex++
					qg.askNext()
				}
			case "n", "N":
				qg.currentIndex++
				qg.askNext()
			default:
			}
			return "", keychord.DispatchExecuted
		})
	})

	qg.MinibufferManager.Start(mbSession, nil)
}
