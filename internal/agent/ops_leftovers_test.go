package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// What an operation cut short left goes; what another part of the agent
// keeps beside it stays, and so does a folder with a site's files in it.
func TestSweepLeftovers(t *testing.T) {
	base := t.TempDir()
	a := &Agent{Paths: Paths{WorkDir: filepath.Join(base, "work"), SitesRoot: filepath.Join(base, "sites")}}
	for _, f := range []string{
		"work/restore-123/files/a", "work/verify-1/database.sql", "work/archive-9/x", "work/migration-44/x", "work/staging-5/d.sql",
		"work/db-push-6/selected.sql", "work/db-import-7/in.sql", "work/.pg-8/pw", "sites/.cg-restore-11/new/index.php",
		"work/migration-maintenance/3.json", "work/update-backup/x", "work/rollback/site_3-1.sql", "work/databases.json", "work/restore-notes/x",
		"sites/.cg-restore-12/new/index.php", "sites/.cg-restore-12/swapped", "sites/shop.example.com/x",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(base, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.SweepLeftovers()
	var left []string
	for _, d := range []string{"work", "sites"} {
		ents, _ := os.ReadDir(filepath.Join(base, d))
		for _, e := range ents {
			left = append(left, d+"/"+e.Name())
		}
	}
	want := []string{"work/databases.json", "work/migration-maintenance", "work/restore-notes", "work/rollback", "work/update-backup", "sites/.cg-restore-12", "sites/shop.example.com"}
	if !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
}
