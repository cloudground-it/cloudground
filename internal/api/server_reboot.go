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

// heldView is the 409 of a reboot or a panel update that a running job holds
// off: which one, for the interface to name in the reader's language.
type heldView struct {
	Error    string `json:"error"`
	TaskID   int64  `json:"task_id"`
	TaskName string `json:"task_name"`
}

// respondHeld refuses what ("reboot", "update") while j runs.
func respondHeld(w http.ResponseWriter, lang string, j state.Job, what string) {
	respond(w, http.StatusConflict, heldView{
		Error:    fmt.Sprintf("task %d (%s) is running: %s once it has finished", j.ID, j.Kind, what),
		TaskID:   j.ID,
		TaskName: i18n.TaskName(lang, j.Kind),
	})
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
		respondHeld(w, readerLanguage(r, c), j, "reboot")
		return
	}
	res, err := agentrpc.Call(r.Context(), s.Agent, agentrpc.Reboot, agentrpc.None{})
	if e := agentrpc.AsError(err); e != nil && e.Code == agentrpc.CodeConflict {
		msg := e.Message
		if words, ok := localized(readerLanguage(r, c), e.Key, nil); ok {
			msg = words
		}
		respondErr(w, http.StatusConflict, msg)
		return
	}
	if rebootTaken(err) {
		// There is time for this: the shutdown waits for the requests in
		// flight, this one among them. This reboot takes the place of the
		// one planned for later (§7.7).
		s.audit(c.Actor(), "server.reboot", "server", "")
		_, cerr := s.Store.ClearPlannedReboot()
		s.logIfErr(cerr, "ClearPlannedReboot")
		s.Jobs.HoldBackground(false)
	}
	answer(w, http.StatusAccepted, res, err)
}

// rebootTaken reports whether the server may be on its way down after the
// agent was asked: it said so, or its answer was lost, perhaps to the reboot.
func rebootTaken(err error) bool {
	switch agentrpc.CodeOf(err) {
	case agentrpc.CodeUnavailable, agentrpc.CodeTimeout, agentrpc.CodeCanceled:
		return true
	}
	return err == nil
}
