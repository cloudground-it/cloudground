package api

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/guard"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// An installed Contact Form 7 with known vulnerabilities, and one without.
var (
	vulnerableInventory = rpc.WPPluginsResult{Core: "6.8.3", Plugins: []rpc.WPPlugin{{Name: "contact-form-7", Status: "active", Version: "5.3.1"}}}
	fixedInventory      = rpc.WPPluginsResult{Core: "6.8.3", Plugins: []rpc.WPPlugin{{Name: "contact-form-7", Status: "active", Version: "6.1"}}}
)

func countVulnChecks(t *testing.T, s *Server) int {
	t.Helper()
	list, err := s.Store.ListJobs(1000, true)
	if err != nil {
		t.Fatal(err)
	}
	return countJobKind(list, "wp.vulncheck")
}

// SPEC §11.6, Reminders: a vulnerability alert is sent once, then once a
// week; the reminders of several sites go in one message, and only after
// each site was checked again.
func TestVulnerabilityReminders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, agent, _ := testServerAt(t, path)
	db := rawDB(t, path)
	fakeVulnDB(t, s, map[string]string{"/plugin/contact-form-7/": wpvPlugin})
	agent.setResult(agentrpc.WPPlugins.Name(), vulnerableInventory)
	box := useMailbox(s)
	setServerRelay(t, s, state.MailRelay{Host: "smtp.example.net", From: "panel@example.com"}, "ops@example.com")
	sites := map[string]state.Site{}
	for _, name := range []string{"one", "two", "three"} {
		sites[name] = seedActiveSite(t, s, name+".example.com", state.SiteWordPress, "8.3", 0)
	}
	// age makes the site's alert last sent, and its last check, that long ago.
	age := func(name string, sent, checked time.Duration) {
		t.Helper()
		at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339Nano) }
		if _, err := db.Exec(`UPDATE alerts SET notified_at = ? WHERE kind = 'vulnerability' AND site_id = ?`, at(sent), sites[name].ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE site_vulnerabilities SET attempted_at = ? WHERE site_id = ?`, at(checked), sites[name].ID); err != nil {
			t.Fatal(err)
		}
	}
	// notify is one run of alerts.notify and what it emailed: the sites
	// whose vulnerabilities each message is about.
	notify := func() []string {
		t.Helper()
		box.reset()
		if err := s.runAlertsNotify(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		waitForTasks(t, s)
		var out []string
		for _, m := range box.all() {
			var named []string
			for _, name := range []string{"one", "two", "three"} {
				if strings.Contains(string(m.msg), name+".example.com: 2 vulnerabilità note") {
					named = append(named, name)
				}
			}
			if named != nil { // a failed check is an alert of its own
				out = append(out, strings.Join(named, " "))
			}
		}
		return out
	}
	want := func(when string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, " | ") != strings.Join(want, " | ") {
			t.Fatalf("%s: emails about %q, want %q", when, got, want)
		}
	}
	const day = 24 * time.Hour

	for _, st := range sites {
		if j := runJobNow(t, s, vulnCheckSpec(st.ID, true)); j.Status != state.JobSucceeded {
			t.Fatalf("check = %s %s", j.Status, j.Error)
		}
	}
	want("raised", notify(), "one two three")
	want("just sent", notify())
	checks := countVulnChecks(t, s)
	for name := range sites {
		age(name, 6*day, day)
	}
	want("six days later", notify())
	if n := countVulnChecks(t, s); n != checks {
		t.Fatalf("%d checks queued with no reminder due", n-checks)
	}

	// One is due: the one sent four days ago goes with it, the one sent two
	// days ago does not, and both wait for a check of theirs.
	age("one", 7*day, day)
	age("two", 4*day, 0)
	age("three", 2*day, day)
	want("due, not checked again yet", notify())
	if n := countVulnChecks(t, s); n != checks+1 {
		t.Fatalf("%d checks queued, want one: only the first site's was old", n-checks)
	}
	want("due and checked", notify(), "one two")
	want("reminded", notify())
	age("three", 7*day, 0)
	want("the third's turn, too soon for the others", notify(), "three")

	// A check that fails still lets the reminder go: the finding stands.
	agent.setErr(agentrpc.WPPlugins.Name(), errors.New("wp plugin list: exit 255"))
	age("one", 8*day, day)
	want("due, the check will fail", notify())
	want("due, the check failed", notify(), "one")
	agent.setErr(agentrpc.WPPlugins.Name(), nil)

	// Updated from WordPress, where the panel does not see it: the check
	// before the reminder finds out, and nothing is sent.
	agent.setResult(agentrpc.WPPlugins.Name(), fixedInventory)
	for name := range sites {
		age(name, 7*day, day)
	}
	want("due, fixed meanwhile", notify())
	want("checked and fixed", notify())
	if a := alertsOfKind(t, s, "vulnerability"); len(a) != 0 {
		t.Fatalf("fixed but still alerted: %+v", a)
	}

	// With the check turned off nothing confirms the finding: no reminder,
	// no check.
	agent.setResult(agentrpc.WPPlugins.Name(), vulnerableInventory)
	runJobNow(t, s, vulnCheckSpec(sites["one"].ID, true))
	want("raised again", notify(), "one")
	if _, err := s.Store.UpdatePanelSettings(func(p *state.PanelSettings) error { p.VulnerabilityCheck = false; return nil }); err != nil {
		t.Fatal(err)
	}
	checks = countVulnChecks(t, s)
	age("one", 30*day, 30*day)
	want("switched off", notify())
	if n := countVulnChecks(t, s); n != checks {
		t.Fatal("a check was queued with the switch off")
	}
}

// The other alerts keep their six hours.
func TestOtherAlertsRepeatEverySixHours(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, _, _ := testServerAt(t, path)
	db := rawDB(t, path)
	box := useMailbox(s)
	setServerRelay(t, s, state.MailRelay{Host: "smtp.example.net", From: "panel@example.com"}, "ops@example.com")
	raiseN(t, s, 1)
	s.notifyAlerts(t.Context())
	s.notifyAlerts(t.Context())
	if n := len(box.all()); n != 1 {
		t.Fatalf("%d emails, want 1", n)
	}
	if _, err := db.Exec(`UPDATE alerts SET notified_at = ?`, time.Now().Add(-notifyEvery-time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	s.notifyAlerts(t.Context())
	if n := len(box.all()); n != 2 {
		t.Fatalf("%d emails after six hours, want 2", n)
	}
}

// SPEC §11.6: an update through the panel is followed by a check of its
// own, also with one already waiting, so what it fixed is no longer an
// alert; the next daily check counts from there.
func TestUpdateIsFollowedByAVulnCheck(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	fakeVulnDB(t, s, map[string]string{"/plugin/contact-form-7/": wpvPlugin})
	site := seedActiveSite(t, s, "upd.example.com", state.SiteWordPress, "8.4", 0)
	setBackupRepo(t, s, "/var/backups/repo", "pw")
	agent.setResult(agentrpc.RunBackup.Name(), rpc.BackupResult{SnapshotID: "1111222233334444", SizeBytes: 9})
	agent.setResult(agentrpc.VerifyBackup.Name(), rpc.VerifyResult{Passed: true, Detail: "ok"})
	useProber(t, &fakeProber{verify: guard.Report{Verdict: guard.VerdictPass}})
	agent.setResult(agentrpc.WPPlugins.Name(), vulnerableInventory)
	runJobNow(t, s, vulnCheckSpec(site.ID, true))
	if err := s.evaluateAlerts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := alertsOfKind(t, s, "vulnerability"); len(a) != 1 {
		t.Fatalf("alerts %+v, want one", a)
	}

	release := holdLocks(t, s, vulnLock)
	defer release()
	if _, err := s.Jobs.Enqueue(vulnCheckSpec(site.ID, true)); err != nil {
		t.Fatal(err)
	}
	before := countVulnChecks(t, s)
	agent.setResult(agentrpc.WPPlugins.Name(), fixedInventory)
	if j := wpUpdateNow(t, s, c, site, "plugins"); j.Status != state.JobSucceeded {
		t.Fatalf("update = %s %q", j.Status, j.Error)
	}
	if n := countVulnChecks(t, s); n != before+1 {
		t.Fatalf("%d checks queued by the update, want one of its own", n-before)
	}
	if last, _ := s.Store.LastScheduleRun(vulnScheduleKey(site.ID)); time.Since(last) > time.Minute {
		t.Errorf("the daily check does not count from the update: %v", last)
	}
	release()
	waitForTasks(t, s)
	if err := s.evaluateAlerts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := alertsOfKind(t, s, "vulnerability"); len(a) != 0 {
		t.Fatalf("updated but still alerted: %+v", a)
	}

	// Switched off, an update queues none.
	if _, err := s.Store.UpdatePanelSettings(func(p *state.PanelSettings) error { p.VulnerabilityCheck = false; return nil }); err != nil {
		t.Fatal(err)
	}
	before = countVulnChecks(t, s)
	wpUpdateNow(t, s, c, site, "plugins")
	waitForTasks(t, s)
	if n := countVulnChecks(t, s); n != before {
		t.Fatal("an update queued a check with the switch off")
	}
}
