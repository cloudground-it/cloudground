package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPlannedReboot(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.PlannedReboot(); ok || err != nil {
		t.Fatalf("an empty store has one: %v %v", ok, err)
	}
	at := time.Date(2026, 12, 28, 3, 0, 0, 0, time.FixedZone("CET", 3600))
	if err := s.PlanReboot(at, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	p, ok, err := s.PlannedReboot()
	if err != nil || !ok || !p.At.Equal(at) || p.By != "ada@example.com" || p.State != RebootPlanned {
		t.Fatalf("planned %+v %v %v", p, ok, err)
	}
	waiting, moved, err := s.SetPlannedReboot(p, RebootWaiting, "task", "backup.run")
	if err != nil || !moved || waiting.State != RebootWaiting || waiting.Detail != "backup.run" {
		t.Fatalf("to waiting: %+v %v %v", waiting, moved, err)
	}
	// p is the row as it was: a change made on what it said is refused.
	if _, moved, err := s.SetPlannedReboot(p, RebootAsked, "", ""); err != nil || moved {
		t.Fatalf("a stale change went through: %v %v", moved, err)
	}
	if err := s.EndPlannedReboot(p); err != nil {
		t.Fatal(err)
	}
	if now, ok, _ := s.PlannedReboot(); !ok || now != waiting {
		t.Fatalf("after two stale changes %+v (%v), want %+v", now, ok, waiting)
	}
	// Planning again replaces it, with nothing left of the old one.
	if err := s.PlanReboot(at.Add(time.Hour), "bob@example.com"); err != nil {
		t.Fatal(err)
	}
	if p, _, _ = s.PlannedReboot(); p.State != RebootPlanned || p.Reason != "" || p.Detail != "" || p.By != "bob@example.com" || !p.At.Equal(at.Add(time.Hour)) {
		t.Fatalf("replanned %+v", p)
	}
	if err := s.EndPlannedReboot(waiting); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if had, err := s.ClearPlannedReboot(); err != nil || had != want {
			t.Fatalf("clear = %v %v, want %v", had, err, want)
		}
	}
}
