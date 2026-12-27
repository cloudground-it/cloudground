package api

import (
	"fmt"
	"net/http"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/i18n"
	"github.com/cloudground-it/cloudground/internal/state"
)

// The server's reboot (SPEC.md §7.6, issue #252): a person asks for it, and
// nothing that a restart would cut may be running.

// rebootHeldView is the 409 of a reboot a running job holds off: which one,
// for the interface to name in the reader's language.
type rebootHeldView struct {
	Error    string `json:"error"`
	TaskID   int64  `json:"task_id"`
	TaskName string `json:"task_name"`
}

// rebootHold is the oldest running job a reboot would cut, if there is one.
func (s *Server) rebootHold() (job state.Job, held bool, err error) {
	active, err := s.Store.ActiveJobs()
	if err != nil {
		return state.Job{}, false, err
	}
	for _, j := range active {
		if j.Status == state.JobRunning && s.Jobs.HoldsReboot(j.Kind) {
			return j, true, nil
		}
	}
	return state.Job{}, false, nil
}

// handleReboot reboots the server. A job that starts between the check and
// the shutdown is settled as any restart settles it (internal/jobs SPEC §6).
func (s *Server) handleReboot(w http.ResponseWriter, r *http.Request, c *call) {
	j, held, err := s.rebootHold()
	if err != nil {
		internalError(w, "ActiveJobs", err, "could not read the job queue")
		return
	}
	if held {
		respond(w, http.StatusConflict, rebootHeldView{
			Error:    fmt.Sprintf("task %d (%s) is running: reboot once it has finished", j.ID, j.Kind),
			TaskID:   j.ID,
			TaskName: i18n.TaskName(readerLanguage(r, c), j.Kind),
		})
		return
	}
	res, err := agentrpc.Call(r.Context(), s.Agent, agentrpc.Reboot, agentrpc.None{})
	// There is time for the audit row: the shutdown waits for the requests
	// in flight, this one among them. An answer lost on the way is recorded
	// too, since the server may be on its way down.
	if e := agentrpc.AsError(err); e != nil && e.Code == agentrpc.CodeConflict {
		msg := e.Message
		if words, ok := localized(readerLanguage(r, c), e.Key, nil); ok {
			msg = words
		}
		respondErr(w, http.StatusConflict, msg)
		return
	}
	s.audit(c.Actor(), "server.reboot", "server", "")
	answer(w, http.StatusAccepted, res, err)
}
