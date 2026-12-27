package api

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/i18n"
	"github.com/cloudground-it/cloudground/internal/jobs"
	"github.com/cloudground-it/cloudground/internal/state"
)

// A reboot of the server planned for later (SPEC.md §7.7, issue #253): one
// at a time, chosen by a person, run by the reboot.sweep job.

const (
	// rebootHorizon is how far ahead a reboot can be planned.
	rebootHorizon = 30 * 24 * time.Hour
	// rebootMissed is how late the sweep may first see a planned time: past
	// it the panel was not running then, and the reboot is not made up for.
	rebootMissed = 10 * time.Minute
	// rebootPatience is how long a planned reboot waits for what holds it off.
	rebootPatience = time.Hour
	// rebootConfirm is how long after the agent took the reboot the same
	// boot may still be running.
	rebootConfirm = 10 * time.Minute
	// rebootAlertFor is how long a reboot that did not happen is an alert.
	rebootAlertFor = 7 * 24 * time.Hour
)

// Why a planned reboot waits or was skipped (state.PlannedReboot.Reason).
const (
	rebootByTask    = "task"    // Detail: the kind of the running job
	rebootByAgent   = "agent"   // Detail: the agent's refusal, its key in the catalogue when it has one
	rebootWasMissed = "missed"  // the panel was not running
	rebootFailed    = "failed"  // Detail: the error
	rebootNoRestart = "running" // taken, but the server did not restart
)

// rebootPlanView is GET /api/system/reboot.
type rebootPlanView struct {
	Planned *plannedRebootView `json:"planned"`
}

type plannedRebootView struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
	// WaitingFor is what holds it off once its time has come: a task's name
	// or the agent's reason, in words.
	WaitingFor string `json:"waiting_for,omitempty"`
}

func (s *Server) rebootPlan(lang string) (rebootPlanView, error) {
	p, ok, err := s.Store.PlannedReboot()
	if err != nil || !ok || p.State == state.RebootAsked || p.State == state.RebootSkipped {
		return rebootPlanView{}, err
	}
	v := &plannedRebootView{At: p.At, By: p.By}
	if p.State == state.RebootWaiting {
		v.WaitingFor = rebootReason(p.Reason, p.Detail, lang)
	}
	return rebootPlanView{Planned: v}, nil
}

// rebootReason is the detail of a waiting or skipped reboot in lang: the
// name of a job's kind, the agent's refusal in words.
func rebootReason(why, detail, lang string) string {
	if why == rebootByTask {
		return i18n.TaskName(lang, detail)
	}
	if words, ok := localized(lang, detail, nil); ok {
		return words
	}
	return detail
}

func (s *Server) handleRebootPlan(w http.ResponseWriter, r *http.Request, c *call) {
	v, err := s.rebootPlan(readerLanguage(r, c))
	if err != nil {
		internalError(w, "PlannedReboot", err, "")
		return
	}
	respond(w, http.StatusOK, v)
}

// handlePlanReboot plans the reboot, in place of the one there was.
func (s *Server) handlePlanReboot(w http.ResponseWriter, r *http.Request, c *call) {
	var req struct {
		At time.Time `json:"at"`
	}
	if !decodeOr400(w, r, &req) {
		return
	}
	now := time.Now()
	if !req.At.After(now) || req.At.After(now.Add(rebootHorizon)) {
		respondErr(w, http.StatusBadRequest, "at must be a time within the next 30 days")
		return
	}
	if err := s.Store.PlanReboot(req.At, c.Actor()); err != nil {
		internalError(w, "PlanReboot", err, "")
		return
	}
	s.audit(c.Actor(), "server.reboot.plan", "server", req.At.UTC().Format(time.RFC3339))
	s.kickAlerts()
	s.handleRebootPlan(w, r, c)
}

func (s *Server) handleCancelPlannedReboot(w http.ResponseWriter, r *http.Request, c *call) {
	had, err := s.Store.ClearPlannedReboot()
	if err != nil {
		internalError(w, "ClearPlannedReboot", err, "")
		return
	}
	s.Jobs.HoldBackground(false)
	if had {
		s.audit(c.Actor(), "server.reboot.cancel", "server", "")
		s.kickAlerts()
	}
	w.WriteHeader(http.StatusNoContent)
}

// runRebootSweep is the reboot.sweep job (every minute): it reboots the
// server once a planned reboot's time has come and nothing holds it off.
func (s *Server) runRebootSweep(ctx context.Context, r *jobs.Run) error {
	p, ok, err := s.Store.PlannedReboot()
	if err != nil {
		return err
	}
	now := time.Now()
	if !ok || p.State == state.RebootSkipped || p.State == state.RebootPlanned && p.At.After(now) {
		s.Jobs.HoldBackground(false)
		return nil
	}
	if p.State == state.RebootAsked {
		s.confirmReboot(ctx, p, now)
		return nil
	}
	late := now.Sub(p.At)
	if p.State == state.RebootPlanned && late > rebootMissed {
		s.skipReboot(p, rebootWasMissed, "")
		return nil
	}
	job, held, err := s.rebootHold()
	if err != nil {
		return err
	}
	if held {
		s.holdReboot(p, late, rebootByTask, job.Kind)
		return nil
	}
	// The boot that ends is recorded before the agent is asked, so that the
	// panel this reboot starts again finds it done and not due.
	st, err := agentrpc.Call(ctx, s.Agent, agentrpc.SystemStatus, agentrpc.None{})
	if err != nil {
		s.holdReboot(p, late, rebootByAgent, err.Error())
		return nil
	}
	asked, ok, err := s.Store.SetPlannedReboot(p, state.RebootAsked, "", st.BootID)
	if err != nil || !ok {
		return err // cancelled or replanned since it was read: the next sweep looks again
	}
	_, err = agentrpc.Call(ctx, s.Agent, agentrpc.Reboot, agentrpc.None{})
	if e := agentrpc.AsError(err); e != nil && e.Code == agentrpc.CodeConflict {
		s.holdReboot(asked, late, rebootByAgent, cmp.Or(e.Key, e.Message))
		return nil
	}
	// After an answer lost on the way, the boot ID tells (confirmReboot).
	if !rebootTaken(err) {
		s.skipReboot(asked, rebootFailed, err.Error())
		return nil
	}
	s.audit(p.By, "server.reboot", "server", "planned for "+p.At.UTC().Format(time.RFC3339))
	r.Progress(100, "Rebooting the server")
	return nil
}

// holdReboot leaves p waiting for what holds it off, or gives it up once it
// has waited long enough.
func (s *Server) holdReboot(p state.PlannedReboot, late time.Duration, why, detail string) {
	if late > rebootPatience {
		s.skipReboot(p, why, detail)
		return
	}
	s.Jobs.HoldBackground(true)
	if p.State == state.RebootWaiting && p.Reason == why && p.Detail == detail {
		return
	}
	_, _, err := s.Store.SetPlannedReboot(p, state.RebootWaiting, why, detail)
	s.logIfErr(err, "SetPlannedReboot")
}

// skipReboot gives p up and has the alert raised.
func (s *Server) skipReboot(p state.PlannedReboot, why, detail string) {
	s.Jobs.HoldBackground(false)
	_, skipped, err := s.Store.SetPlannedReboot(p, state.RebootSkipped, why, detail)
	s.logIfErr(err, "SetPlannedReboot")
	if skipped {
		s.audit("system", "server.reboot.skip", "server", why)
		s.kickAlerts()
	}
}

// confirmReboot settles a reboot the agent took: another boot is running and
// it is done, or the same one still is and it did not happen.
func (s *Server) confirmReboot(ctx context.Context, p state.PlannedReboot, now time.Time) {
	st, err := agentrpc.Call(ctx, s.Agent, agentrpc.SystemStatus, agentrpc.None{})
	if err != nil {
		return // still starting: the next sweep asks again
	}
	if st.BootID != p.Detail {
		s.logIfErr(s.Store.EndPlannedReboot(p), "EndPlannedReboot")
		s.Jobs.HoldBackground(false)
	} else if now.Sub(p.ChangedAt) > rebootConfirm {
		s.skipReboot(p, rebootNoRestart, "")
	}
}

// rebootConditions is the alert of a planned reboot that did not happen,
// until another is planned or the server is rebooted from the panel.
func rebootConditions(p state.PlannedReboot, ok bool, now time.Time) []state.Alert {
	if !ok || p.State != state.RebootSkipped || now.Sub(p.ChangedAt) > rebootAlertFor {
		return nil
	}
	// The server's own zone, as a backup policy's hour is.
	when := p.At.Local().Format("2006-01-02 15:04 MST")
	a := state.Alert{Key: "reboot", Level: "warning", Fingerprint: p.At.UTC().Format(time.RFC3339), At: p.At.UTC().Format(time.RFC3339)}
	a.Text.Args = []string{when}
	switch p.Reason {
	case rebootWasMissed:
		a.Text.Key = "alert.rebootMissed"
	case rebootNoRestart:
		a.Level, a.Text.Key = "error", "alert.rebootNoRestart"
	case rebootFailed:
		a.Level, a.Text.Key = "error", "alert.rebootFailed"
		a.Text.Args = append(a.Text.Args, p.Detail)
	case rebootByTask:
		a.Text.Key = "alert.rebootTask"
		a.Text.Args = append(a.Text.Args, p.Detail)
	default:
		a.Text.Key = "alert.rebootHeld"
		a.Text.Args = append(a.Text.Args, p.Detail)
	}
	a.Message = alertMessage(a, "en")
	return []state.Alert{a}
}
