package agent

import (
	"os"
	"path/filepath"
	"regexp"

	"github.com/cloudground-it/cloudground/internal/agent/ops/backup"
)

// workLeft are the folders of WorkDir an operation makes for itself (os.MkdirTemp
// ends them in digits) and removes when it ends: dumps, restored snapshots,
// staged imports, PostgreSQL credentials.
var workLeft = regexp.MustCompile(`^(restore|verify|archive|migration|staging|db-push|db-import|\.pg)-[0-9]+$`)

// SweepLeftovers removes the folders an agent that died half way left in the
// work directory and beside the sites: each can be as large as a site, and
// nothing else would. Run it at start, before serving and after SweepHelpers.
// A folder that may hold the only copy of a site's files stays, named for
// the operator.
func (a *Agent) SweepLeftovers() {
	remove := func(path string) {
		if err := os.RemoveAll(path); err != nil {
			a.log().Warn("a folder left by an operation cut short was not removed", "path", path, "err", err)
			return
		}
		a.log().Info("removed a folder left by an operation cut short", "path", path)
	}
	ents, _ := os.ReadDir(a.Paths.WorkDir)
	for _, e := range ents {
		if e.IsDir() && workLeft.MatchString(e.Name()) {
			remove(filepath.Join(a.Paths.WorkDir, e.Name()))
		}
	}
	stages, _ := filepath.Glob(filepath.Join(a.Paths.SitesRoot, backup.StagePrefix+"*"))
	for _, dir := range stages {
		if _, err := os.Lstat(filepath.Join(dir, backup.SwappedMark)); err == nil {
			a.log().Warn("a restore was cut short: the site's files from before it may be in this folder; check the site, then delete the folder", "path", filepath.Join(dir, "new"))
			continue
		}
		remove(dir)
	}
}
