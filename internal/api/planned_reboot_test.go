package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/jobs"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// §7.7: one reboot, planned, read, replaced and cancelled.
func TestPlanReboot(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	planned := func(body []byte) *plannedRebootView {
		t.Helper()
		var v rebootPlanView
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatal(err)
		}
		return v.Planned
	}
	if resp, body := c.do("GET", "/api/system/reboot", nil); resp.StatusCode != http.StatusOK || planned(body) != nil {
		t.Fatalf("none planned = %d %s", resp.StatusCode, body)
	}
	for _, at := range []time.Time{{}, time.Now().Add(-time.Minute), time.Now().Add(31 * 24 * time.Hour)} {
		if resp, body := c.do("PUT", "/api/system/reboot/plan", map[string]any{"at": at}); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("at %s = %d %s", at, resp.StatusCode, body)
		}
	}
	at := time.Now().Add(5 * time.Hour).Truncate(time.Second)
	for range 2 {
		at = at.Add(time.Hour)
		resp, body := c.do("PUT", "/api/system/reboot/plan", map[string]any{"at": at})
		if p := planned(body); resp.StatusCode != http.StatusOK || p == nil || !p.At.Equal(at) || p.By != adminEmail {
			t.Fatalf("plan = %d %s", resp.StatusCode, body)
		}
	}
	// Its time has not come.
	runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
	if agent.called(agentrpc.Reboot.Name()) {
		t.Fatal("rebooted before its time")
	}
	if resp, _ := c.do("DELETE", "/api/system/reboot/plan", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("cancel = %d", resp.StatusCode)
	}
	if _, body := c.do("GET", "/api/system/reboot", nil); planned(body) != nil {
		t.Fatalf("after the cancel: %s", body)
	}
	// A reboot now takes the place of the planned one.
	if err := s.Store.PlanReboot(at, adminEmail); err != nil {
		t.Fatal(err)
	}
	c.do("POST", "/api/system/reboot", nil)
	if _, ok, _ := s.Store.PlannedReboot(); ok {
		t.Fatal("rebooted now, and still planned for later")
	}
}

func boot(agent *fakeAgent, id string) {
	agent.setResult(agentrpc.SystemStatus.Name(), rpc.SystemStatusResult{BootID: id})
}

func planAgo(t *testing.T, s *Server, ago time.Duration) {
	t.Helper()
	if err := s.Store.PlanReboot(time.Now().Add(-ago), adminEmail); err != nil {
		t.Fatal(err)
	}
}

// At its time the reboot is asked for once: the plan is marked before the
// agent is asked, and ends when another boot runs.
func TestPlannedRebootRunsOnce(t *testing.T) {
	s, agent, ts := testServer(t)
	setupAdmin(t, s, ts)
	boot(agent, "boot-1")
	planAgo(t, s, time.Minute)
	for range 2 { // the server is still going down at the second
		runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
	}
	if n := countCalls(agent, agentrpc.Reboot.Name()); n != 1 {
		t.Fatalf("asked %d times, want once", n)
	}
	events, _ := s.Store.ListAuditEvents(5)
	if len(events) == 0 || events[0].Action != "server.reboot" || events[0].Actor != adminEmail || !strings.HasPrefix(events[0].Detail, "planned for ") {
		t.Fatalf("audit %+v", events)
	}
	boot(agent, "boot-2")
	runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
	if p, ok, _ := s.Store.PlannedReboot(); ok {
		t.Fatalf("still there after the restart: %+v", p)
	}
	if n := countCalls(agent, agentrpc.Reboot.Name()); n != 1 {
		t.Fatalf("asked %d times after the restart", n)
	}
}

func rebootAlert(t *testing.T, s *Server) string {
	t.Helper()
	if err := s.evaluateAlerts(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err := s.Store.ListAlerts()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Kind == "reboot" {
			return alertMessage(a, "en")
		}
	}
	return ""
}

// A running job holds it off; when the job ends the reboot goes ahead.
func TestPlannedRebootWaitsForAJob(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	boot(agent, "boot-1")
	id := storeJob(t, s, "backup.restore", state.JobRunning)
	planAgo(t, s, time.Minute)
	runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
	_, body := c.do("GET", "/api/system/reboot", nil)
	var v rebootPlanView
	if err := json.Unmarshal(body, &v); err != nil || v.Planned == nil || v.Planned.WaitingFor == "" || v.Planned.WaitingFor == "backup.restore" {
		t.Fatalf("waiting = %s", body)
	}
	if agent.called(agentrpc.Reboot.Name()) || rebootAlert(t, s) != "" {
		t.Fatal("rebooted, or gave up, under a running job")
	}
	if _, err := s.Store.FinishJob(id, state.JobSucceeded, "", "", nil, 100, "", "", 0); err != nil {
		t.Fatal(err)
	}
	runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
	if !agent.called(agentrpc.Reboot.Name()) {
		t.Fatal("not rebooted once the job had ended")
	}
}

// waitingSince makes the plan of ago one that has waited since, for why.
func waitingSince(t *testing.T, s *Server, ago time.Duration, why, detail string) {
	t.Helper()
	planAgo(t, s, ago)
	p, _, _ := s.Store.PlannedReboot()
	if _, ok, err := s.Store.SetPlannedReboot(p, state.RebootWaiting, why, detail); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

// What makes a planned reboot not happen, and the alert that says so.
func TestPlannedRebootSkipped(t *testing.T) {
	const installing = "reboot.packages" // the key: the alert has the words
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, s *Server, agent *fakeAgent)
		want  string
	}{
		{"missed", func(t *testing.T, s *Server, _ *fakeAgent) { planAgo(t, s, 20*time.Minute) }, "the panel was not running then"},
		{"task", func(t *testing.T, s *Server, _ *fakeAgent) {
			storeJob(t, s, "backup.restore", state.JobRunning)
			waitingSince(t, s, 61*time.Minute, rebootByTask, "backup.restore")
		}, "was still running an hour later"},
		{"refused", func(t *testing.T, s *Server, agent *fakeAgent) {
			agent.setErr(agentrpc.Reboot.Name(), &agentrpc.Error{Code: agentrpc.CodeConflict, Message: "refused", Key: installing})
			waitingSince(t, s, 61*time.Minute, rebootByAgent, installing)
		}, "after waiting an hour: packages are being installed"},
		{"failed", func(t *testing.T, s *Server, agent *fakeAgent) {
			agent.setErr(agentrpc.Reboot.Name(), &agentrpc.Error{Code: agentrpc.CodeInternal, Message: "Could not reboot the server"})
			planAgo(t, s, time.Minute)
		}, "failed: Could not reboot the server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, agent, ts := testServer(t)
			c := setupAdmin(t, s, ts)
			boot(agent, "boot-1")
			tc.setup(t, s, agent)
			for range 2 {
				runJobNowQueued(t, s, jobs.Spec{Kind: "reboot.sweep"})
			}
			if got := rebootAlert(t, s); !strings.Contains(got, tc.want) {
				t.Fatalf("alert %q, want %q", got, tc.want)
			}
			if _, body := c.do("GET", "/api/system/reboot", nil); !strings.Contains(string(body), `"planned":null`) {
				t.Fatalf("a skipped reboot is still planned: %s", body)
			}
			// Planning another clears the alert.
			c.do("PUT", "/api/system/reboot/plan", map[string]any{"at": time.Now().Add(time.Hour)})
			if got := rebootAlert(t, s); got != "" {
				t.Fatalf("alert after another plan: %q", got)
			}
		})
	}
}

// The agent took it and the same boot goes on: the alert says so, for a
// week.
func TestPlannedRebootThatDidNotRestart(t *testing.T) {
	now := time.Now()
	p := state.PlannedReboot{At: now.Add(-time.Hour), State: state.RebootSkipped, Reason: rebootNoRestart, ChangedAt: now}
	if got := rebootConditions(p, true, now); len(got) != 1 || got[0].Level != "error" || !strings.Contains(got[0].Message, "did not restart") {
		t.Fatalf("%+v", got)
	}
	if got := rebootConditions(p, true, now.Add(rebootAlertFor+time.Hour)); got != nil {
		t.Fatalf("still an alert a week later: %+v", got)
	}
}
