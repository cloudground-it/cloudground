package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/i18n"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// §7.6: the reboot is the agent's and is audited; a refusal of the agent's
// is the answer, and no reboot in the audit log.
func TestReboot(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	agent.setResult(agentrpc.Reboot.Name(), rpc.RebootResult{BootID: "boot-1"})
	resp, body := c.do("POST", "/api/system/reboot", nil)
	var res rpc.RebootResult
	if resp.StatusCode != http.StatusAccepted || json.Unmarshal(body, &res) != nil || res.BootID != "boot-1" {
		t.Fatalf("reboot = %d %s", resp.StatusCode, body)
	}
	events, _ := s.Store.ListAuditEvents(5)
	if len(events) == 0 || events[0].Action != "server.reboot" {
		t.Fatalf("audit %+v", events)
	}
	agent.setErr(agentrpc.Reboot.Name(), &agentrpc.Error{Code: agentrpc.CodeConflict, Message: "in English", Key: "reboot.packages"})
	if resp, body := c.do("POST", "/api/system/reboot", nil); resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), i18n.T(i18n.Default, "reboot.packages")) {
		t.Fatalf("refused by the agent = %d %s", resp.StatusCode, body)
	}
	if after, _ := s.Store.ListAuditEvents(5); len(after) != len(events) {
		t.Fatalf("a refused reboot was audited: %+v", after)
	}
}

// A running job a restart would cut holds the reboot off, and the answer
// names it; one that runs again by itself does not, nor does a queued one.
func TestRebootHeldByAJob(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		status state.JobStatus
		held   bool
	}{
		{"apt.upgrade", state.JobRunning, true},
		{"backup.run", state.JobRunning, true},
		{"deploy.git", state.JobRunning, true},
		{"apt.upgrade", state.JobQueued, false},
		{"site.update", state.JobRunning, false},
		{"metrics.sample", state.JobRunning, false},
	} {
		t.Run(tc.kind+" "+string(tc.status), func(t *testing.T) {
			s, agent, ts := testServer(t)
			c := setupAdmin(t, s, ts)
			agent.setResult(agentrpc.Reboot.Name(), rpc.RebootResult{BootID: "boot-1"})
			id := storeJob(t, s, tc.kind, tc.status)
			resp, body := c.do("POST", "/api/system/reboot", nil)
			var v rebootHeldView
			_ = json.Unmarshal(body, &v)
			if !tc.held {
				if resp.StatusCode != http.StatusAccepted {
					t.Fatalf("reboot = %d %s", resp.StatusCode, body)
				}
				return
			}
			if resp.StatusCode != http.StatusConflict || v.TaskID != id || v.TaskName == "" || v.TaskName == tc.kind {
				t.Fatalf("reboot = %d %s", resp.StatusCode, body)
			}
			if n := countCalls(agent, agentrpc.Reboot.Name()); n != 0 {
				t.Fatal("the agent was asked")
			}
		})
	}
}

// storeJob puts a job of that kind and status in the store, past the queue.
func storeJob(t *testing.T, s *Server, kind string, status state.JobStatus) int64 {
	t.Helper()
	j, _, err := s.Store.CreateJob(state.Job{Kind: kind, Status: state.JobQueued})
	if err != nil {
		t.Fatal(err)
	}
	if status == state.JobRunning {
		if _, err := s.Store.StartJob(j.ID); err != nil {
			t.Fatal(err)
		}
	}
	return j.ID
}
