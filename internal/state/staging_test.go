package state

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func stagingStore(t *testing.T) (*Store, Site, []Site) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	prod, err := s.CreateSite(Site{Domain: "shop.example.com", Type: SiteWordPress, Status: SiteActive})
	if err != nil {
		t.Fatal(err)
	}
	var copies []Site
	for _, d := range []string{"staging-design.shop.example.com", "staging.shop.example.com"} {
		c, err := s.CreateSite(Site{Domain: d, Type: SiteWordPress, Status: SiteActive, StagingOf: prod.ID})
		if err != nil {
			t.Fatal(err)
		}
		copies = append(copies, c)
	}
	return s, prod, copies
}

// The routes from when a site had one copy act on staging.<domain>, else on
// the oldest.
func TestStagingSiteForAmongSeveral(t *testing.T) {
	s, prod, copies := stagingStore(t)
	if got, err := s.StagingSiteFor(prod.ID); err != nil || got.ID != copies[1].ID {
		t.Fatalf("the copy = %s %v", got.Domain, err)
	}
	if err := s.DeleteSite(copies[1].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.StagingSiteFor(prod.ID); err != nil || got.ID != copies[0].ID {
		t.Fatalf("the copy left = %s %v", got.Domain, err)
	}
	if err := s.DeleteSite(copies[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StagingSiteFor(prod.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no copy = %v", err)
	}
	if all, err := s.StagingSitesFor(prod.ID); err != nil || len(all) != 0 {
		t.Fatalf("%v %v", all, err)
	}
}

func TestStagingCopyRecord(t *testing.T) {
	s, prod, copies := stagingStore(t)
	c, err := s.StagingCopyOf(copies[0])
	if err != nil || c.Name != DefaultCopyName || !c.SyncedAt.Equal(copies[0].CreatedAt) || c.Changes != nil {
		t.Fatalf("a copy with no record: %+v %v", c, err)
	}
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	c.Name, c.SyncedAt, c.Changes = "New design", at, &StagingChanges{At: at, Copy: 3, Both: 1}
	if err := s.SaveStagingCopy(prod.ID, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.StagingCopyOf(copies[0])
	if err != nil || got.Name != "New design" || !got.SyncedAt.Equal(at) || got.Changes == nil || *got.Changes != *c.Changes {
		t.Fatalf("read back %+v %v", got, err)
	}
}

func TestStagingMerges(t *testing.T) {
	s, prod, copies := stagingStore(t)
	plan := MergePlan{Items: []MergeItem{{ID: "theme:shop", Name: "Shop", Digest: "d", Leave: []string{"a"}}}, Stages: []MergeStage{StageMeasure, StageSave}}
	add := func(c Site) StagingMerge {
		t.Helper()
		m, err := s.CreateStagingMerge(StagingMerge{SiteID: prod.ID, CopyID: c.ID, CopyName: "x", Actor: "a", Stage: StageMeasure, Plan: plan})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first, second := add(copies[0]), add(copies[1])
	if first.Status != MergeRunning || !first.Restored || first.Kept || len(first.Plan.Items) != 1 || first.Plan.Items[0].Leave[0] != "a" {
		t.Fatalf("created %+v", first)
	}
	keep := func(m *StagingMerge) error { m.Status, m.Kept, m.DeploymentID = MergeDone, true, 7; return nil }
	if _, err := s.MutateStagingMerge(first.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MutateStagingMerge(second.ID, keep); err != nil {
		t.Fatal(err)
	}
	// Production's newest merge alone can be undone, whichever copy it is of.
	kept, err := s.KeptStagingMerges()
	if err != nil || len(kept) != 1 || kept[0].ID != second.ID {
		t.Fatalf("kept %+v %v", kept, err)
	}
	boom := errors.New("boom")
	if _, err := s.MutateStagingMerge(first.ID, func(m *StagingMerge) error { m.Status = MergeFailed; return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if m, _ := s.StagingMerge(first.ID); m.Status != MergeDone {
		t.Fatalf("a refused change went in: %s", m.Status)
	}
	if owns, err := s.MergeOwnsDeployment(7); err != nil || owns {
		t.Fatalf("a finished merge owns its deployment: %v %v", owns, err)
	}
	if list, err := s.StagingMerges(copies[0].ID, 10); err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	// They go with either site.
	if err := s.DeleteSite(copies[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StagingMerge(second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted copy's merge = %v", err)
	}
}
