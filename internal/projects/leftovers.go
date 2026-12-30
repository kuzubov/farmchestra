package projects

import (
	"os"
	"path/filepath"
)

// workDirs are the folders in .farm that hold files only while something is
// being worked on.
var workDirs = []string{"slice", "send", "layout", "fix", "upload"}

// CleanWork removes what an earlier run of the server left there when it was
// ended in the middle of the work (a crash, a power cut). Call it before
// anything is sliced, sent or uploaded.
func (m *Manager) CleanWork() {
	for _, kind := range workDirs {
		left, _ := filepath.Glob(filepath.Join(m.root, "*", farmDir, kind, "*"))
		for _, path := range left {
			if err := os.RemoveAll(path); err != nil {
				m.log.Warn("leftover not removed", "path", path, "err", err)
				continue
			}
			m.log.Info("leftover of an interrupted job removed", "path", path)
		}
	}
}
