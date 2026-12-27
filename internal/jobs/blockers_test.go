package jobs

import "testing"

func TestBlocksPanelChange(t *testing.T) {
	for kind, want := range map[string]bool{
		"backup.run": true, "backup.scheduled": true, "backup.restore": true, "backup.verify": true, "backup.prune": true,
		"site.create": true, "migration.import": true, "database.import": true,
		"cache.warm": false, "certificate.issue": false, "site.update": false, "": false,
	} {
		if got := BlocksPanelChange(kind); got != want {
			t.Errorf("BlocksPanelChange(%q) = %v, want %v", kind, got, want)
		}
	}
}

// A reboot that waits keeps the scheduler's jobs it would wait for in the
// queue, and nothing else; let go, they run.
func TestHoldBackground(t *testing.T) {
	st, _ := openStore(t)
	q := newQueue(t, st, Options{})
	g := newGate()
	for _, k := range []Kind{
		{Name: "backup.scheduled", Run: g.fn("backup"), Rerun: true},
		{Name: "metrics.sample", Quiet: true, Run: g.fn("metrics"), Rerun: true},
		{Name: "backup.run", Run: g.fn("person"), Rerun: true},
	} {
		q.Register(k)
	}
	if !q.HoldsReboot("backup.run") || q.HoldsReboot("metrics.sample") || !q.HoldsReboot("unknown") {
		t.Fatal("HoldsReboot")
	}
	if err := q.Start(); err != nil {
		t.Fatal(err)
	}
	q.HoldBackground(true)
	for _, sp := range []Spec{{Kind: "backup.scheduled", Background: true}, {Kind: "metrics.sample", Background: true}, {Kind: "backup.run"}} {
		if _, err := q.Enqueue(sp); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the others start", func() bool { return g.isStarted("metrics") && g.isStarted("person") })
	if g.isStarted("backup") {
		t.Fatal("a scheduled backup started while a reboot waits")
	}
	q.HoldBackground(false)
	eventually(t, "the scheduled backup starts", func() bool { return g.isStarted("backup") })
	for _, n := range []string{"backup", "metrics", "person"} {
		g.open(n)
	}
}
