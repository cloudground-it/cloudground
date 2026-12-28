package api

// Merging a staging copy into production, and undoing it (SPEC.md §3.7). A
// merge is one job in steps, recorded as it goes: measured first, then what
// production will lose is set aside, then the code (a release), the uploads
// and the tables go in, then production is checked. A restart resumes it at
// the step it reached; a failure once production changed puts it all back.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/guard"
	"github.com/cloudground-it/cloudground/internal/jobs"
	"github.com/cloudground-it/cloudground/internal/rpc"
	siteval "github.com/cloudground-it/cloudground/internal/site"
	"github.com/cloudground-it/cloudground/internal/state"
)

const (
	// mergeKeep is how long a merge can be undone: what it replaced is a
	// second copy of files and tables on the same disk.
	mergeKeep = 14 * 24 * time.Hour
	// mergesListed is how many merges a copy's page shows.
	mergesListed = 20
)

// mergePayload is what the merge jobs run from: the record has the rest.
type mergePayload struct {
	StagingID int64 `json:"staging_id"`
	MergeID   int64 `json:"merge_id"`
}

// mergeError is why a merge failed, by its key in the catalogue: its record
// is read long after, in another language maybe.
type mergeError struct {
	key  string
	args []string
	msg  string
}

func (e *mergeError) Error() string                  { return e.msg }
func (e *mergeError) MessageKey() (string, []string) { return e.key, e.args }

func mergeStopped() error {
	return &mergeError{key: "staging.stopped", msg: "stopped before production changed"}
}

func mergeInterrupted() error {
	return &mergeError{key: "staging.interrupted", msg: "interrupted by restarts of the panel before it ended"}
}

// mergeRequest is a merge as the panel asks for it.
type mergeRequest struct {
	Items []state.MergeItem `json:"items"`
	// Tables of the database, and production's domain typed out for them:
	// theirs is the one part of a merge that replaces what visitors wrote.
	Tables  []string `json:"tables"`
	Confirm string   `json:"confirm"`
	// Paths are the pages measured and checked.
	Paths []string `json:"paths"`
	// AcceptSlower lets in a copy that is only slower or heavier than
	// production: a finished site over an empty one always is.
	AcceptSlower bool `json:"accept_slower"`
}

// plan is the merge asked for, or why it is refused.
func (req mergeRequest) plan(prod state.Site) (state.MergePlan, error) {
	p := state.MergePlan{Items: req.Items, Tables: req.Tables, Paths: req.Paths, Slower: req.AcceptSlower}
	if len(p.Items) == 0 && len(p.Tables) == 0 {
		return p, refuse(probInvalid, "select something to merge")
	}
	for i, it := range p.Items {
		if it.ID == "" || it.Digest == "" {
			return p, refuse(probInvalid, "each item needs the id and the digest a comparison gave it")
		}
		if it.Name == "" || len(it.Name) > 200 {
			p.Items[i].Name = it.ID[strings.Index(it.ID, ":")+1:]
		}
	}
	bounds := rpc.StagingMergeParams{Merge: 1, Items: picks(p), Tables: p.Tables}
	if err := bounds.Validate(); err != nil {
		return p, refuse(probInvalid, err.Error())
	}
	if len(p.Tables) > 0 && req.Confirm != prod.Domain {
		return p, refuse(probInvalid, "type the production domain to confirm merging the database")
	}
	if len(p.Paths) == 0 {
		p.Paths = guard.DefaultProbePaths
	}
	if err := guard.ValidateProbePaths(p.Paths); err != nil {
		return p, refuse(probInvalid, err.Error())
	}
	p.Stages = mergeStages(p)
	return p, nil
}

func isMediaItem(it state.MergeItem) bool { return strings.HasPrefix(it.ID, "media:") }

func hasCode(p state.MergePlan) bool {
	return slices.ContainsFunc(p.Items, func(it state.MergeItem) bool { return !isMediaItem(it) })
}

// mergeStages is the steps p takes, in order.
func mergeStages(p state.MergePlan) []state.MergeStage {
	out := []state.MergeStage{state.StageMeasure, state.StageSave}
	if hasCode(p) {
		out = append(out, state.StageFiles)
	}
	if slices.ContainsFunc(p.Items, isMediaItem) {
		out = append(out, state.StageMedia)
	}
	if len(p.Tables) > 0 {
		out = append(out, state.StageDatabase)
	}
	return append(out, state.StageVerify)
}

func picks(p state.MergePlan) []rpc.StagingPick {
	out := make([]rpc.StagingPick, len(p.Items))
	for i, it := range p.Items {
		out[i] = rpc.StagingPick{ID: it.ID, Digest: it.Digest, Leave: it.Leave}
	}
	return out
}

// Merge records a merge of stg into prod and queues it.
func (st stagingService) Merge(actor string, prod, stg state.Site, p state.MergePlan) (state.StagingMerge, jobs.Task, error) {
	srv := st.srv
	stagingMu.Lock()
	defer stagingMu.Unlock()
	if err := st.ready(prod, stg); err != nil {
		return state.StagingMerge{}, jobs.Task{}, err
	}
	rec, err := srv.Store.StagingCopyOf(stg)
	if err != nil {
		return state.StagingMerge{}, jobs.Task{}, err
	}
	m, err := srv.Store.CreateStagingMerge(state.StagingMerge{SiteID: prod.ID, CopyID: stg.ID, CopyName: rec.Name,
		Actor: actor, Stage: p.Stages[0], Plan: p})
	if err != nil {
		return m, jobs.Task{}, err
	}
	task, err := srv.enqueue(jobs.Spec{Kind: "staging.merge", SiteID: prod.ID, Locks: siteLocks(prod.ID, stg.ID),
		Payload: mergePayload{StagingID: stg.ID, MergeID: m.ID}})
	if err != nil {
		srv.endMerge(m.ID, state.MergeFailed, err)
		return m, jobs.Task{}, queueFailure{err}
	}
	detail := fmt.Sprintf("%s: %d items, %d tables", stg.Domain, len(p.Items), len(p.Tables))
	switch {
	case p.Force:
		detail += ", whatever the measurements"
	case p.Slower:
		detail += ", even if slower"
	}
	srv.audit(actor, "staging.merge", prod.Domain, detail)
	return m, task, nil
}

// Undo queues the way back from a merge.
func (st stagingService) Undo(actor string, prod, stg state.Site, id int64) (jobs.Task, error) {
	srv := st.srv
	stagingMu.Lock()
	defer stagingMu.Unlock()
	if err := st.free(prod, stg); err != nil {
		return jobs.Task{}, err
	}
	newest, err := srv.Store.NewestStagingMerge(prod.ID)
	if err != nil {
		return jobs.Task{}, err
	}
	_, err = srv.Store.MutateStagingMerge(id, func(m *state.StagingMerge) error {
		switch undoable(*m, newest) {
		case undoYes:
			m.Status, m.UndoDeploymentID = state.MergeUndoing, 0
			m.SetError(nil)
			return nil
		case undoNewer:
			return refuse(probConflict, "a newer merge went into production: undo that one first")
		case undoExpired:
			return refuse(probConflict, "what this merge replaced is no longer kept")
		}
		return refuse(probConflict, "this merge is not in production")
	})
	if err != nil {
		return jobs.Task{}, err
	}
	task, err := srv.enqueue(jobs.Spec{Kind: "staging.undo", SiteID: prod.ID, Locks: siteLocks(prod.ID, stg.ID),
		Payload: mergePayload{StagingID: stg.ID, MergeID: id}})
	if err != nil {
		srv.keepMerged(id, err)
		return jobs.Task{}, queueFailure{err}
	}
	srv.audit(actor, "staging.undo", prod.Domain, stg.Domain)
	return task, nil
}

// Whether a merge can be undone.
const (
	undoYes     = "yes"
	undoNewer   = "newer"
	undoExpired = "expired"
	undoNo      = "no"
)

// undoable says it of m, when newest is the last merge in production. A
// merge that failed and could not be put back can be, too: that is the way
// out of a production left half merged.
func undoable(m state.StagingMerge, newest int64) string {
	switch {
	case m.Kept && (m.Status == state.MergeDone || m.Status == state.MergeFailed && !m.Restored):
		return undoYes
	case m.Status == state.MergeDone && newest > m.ID:
		return undoNewer
	case m.Status == state.MergeDone:
		return undoExpired
	}
	return undoNo
}

// endMerge records how a merge ended.
func (s *Server) endMerge(id int64, status state.MergeStatus, cause error) {
	_, err := s.Store.MutateStagingMerge(id, func(m *state.StagingMerge) error {
		m.Status, m.EndedAt = status, time.Now()
		m.SetError(cause)
		return nil
	})
	s.logIfErr(err, "MutateStagingMerge")
}

// keepMerged records an undo that did not happen: the merge is what it was,
// and says why.
func (s *Server) keepMerged(id int64, cause error) {
	_, err := s.Store.MutateStagingMerge(id, func(m *state.StagingMerge) error {
		m.Status = state.MergeDone
		if !m.Restored {
			m.Status = state.MergeFailed
		}
		m.SetError(cause)
		if mergeGone(cause) {
			m.Kept = false
		}
		return nil
	})
	s.logIfErr(err, "MutateStagingMerge")
}

// mergeGone is the agent no longer having what a merge replaced.
func mergeGone(err error) bool {
	e := agentrpc.AsError(err)
	return e != nil && e.Key == "staging.mergeGone"
}

func (s *Server) registerMergeKinds(q *jobs.Queue) {
	q.Register(jobs.Kind{Name: "staging.merge", Run: s.runStagingMerge, Rerun: true,
		Canceled: s.settleMerge, Interrupted: s.settleMerge})
	q.Register(jobs.Kind{Name: "staging.undo", Run: s.runStagingUndo, Rerun: true,
		Canceled: s.settleUndo, Interrupted: s.settleUndo})
}

// settleMerge is staging.merge's hook for a job that will not run (again).
// It asks the agent nothing: a merge that may have changed production says
// so, and can be undone.
func (s *Server) settleMerge(j state.Job) {
	if m, ok := s.hookMerge(j, state.MergeRunning); ok {
		s.leaveMerge(m, j.Status == state.JobCanceled)
	}
}

func (s *Server) leaveMerge(m state.StagingMerge, canceled bool) {
	cause := mergeInterrupted()
	if canceled {
		cause = mergeStopped()
	}
	s.abandonBuild(m.SiteID, m.DeploymentID)
	touched := m.Stage != state.StageMeasure && m.Stage != state.StageSave
	_, err := s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error {
		m.Status, m.EndedAt = state.MergeFailed, time.Now()
		if touched {
			m.Restored, m.Kept, cause = false, true, mergeInterrupted()
		}
		m.SetError(cause)
		return nil
	})
	s.logIfErr(err, "MutateStagingMerge")
}

// settleUndo is staging.undo's: undoing again finishes what it began.
func (s *Server) settleUndo(j state.Job) {
	if m, ok := s.hookMerge(j, state.MergeUndoing); ok {
		s.leaveUndo(m, j.Status == state.JobCanceled)
	}
}

func (s *Server) leaveUndo(m state.StagingMerge, canceled bool) {
	s.abandonBuild(m.SiteID, m.UndoDeploymentID)
	var cause error
	if !canceled {
		cause = mergeInterrupted()
	}
	s.keepMerged(m.ID, cause)
}

// settleLeftMerges settles the merges at work that no job is at work on: one
// whose record could not be written when its job ended. Left so, the copy's
// page would say for ever that it is merging.
func (s *Server) settleLeftMerges() {
	left, err := s.Store.UnfinishedStagingMerges()
	if err != nil || len(left) == 0 {
		s.logIfErr(err, "UnfinishedStagingMerges")
		return
	}
	// Read after them: a merge has its job before it is seen without one.
	stagingMu.Lock()
	defer stagingMu.Unlock()
	active, err := s.Store.ActiveJobs()
	if err != nil {
		s.logIfErr(err, "ActiveJobs")
		return
	}
	busy := map[int64]bool{}
	for _, j := range active {
		var p mergePayload
		if (j.Kind == "staging.merge" || j.Kind == "staging.undo") && json.Unmarshal([]byte(j.Payload), &p) == nil {
			busy[p.MergeID] = true
		}
	}
	for _, m := range left {
		if busy[m.ID] {
			continue
		}
		// As it is now: its job may have ended it in between.
		if m, err = s.Store.StagingMerge(m.ID); err != nil {
			continue
		}
		switch m.Status {
		case state.MergeRunning:
			s.leaveMerge(m, false)
		case state.MergeUndoing:
			s.leaveUndo(m, false)
		}
	}
}

func (s *Server) hookMerge(j state.Job, status state.MergeStatus) (state.StagingMerge, bool) {
	var p mergePayload
	if json.Unmarshal([]byte(j.Payload), &p) != nil {
		return state.StagingMerge{}, false
	}
	m, err := s.Store.StagingMerge(p.MergeID)
	return m, err == nil && m.Status == status
}

// abandonBuild fails the release a merge or an undo was building. Its
// directory may be there, and one being promoted may be live: the
// reconcile looks.
func (s *Server) abandonBuild(siteID, deploymentID int64) {
	if deploymentID == 0 {
		return
	}
	d, err := s.Store.GetDeployment(deploymentID)
	if err != nil {
		return
	}
	switch d.Status {
	case state.DeployPending, state.DeployBuilding:
		s.logIfErr(s.move(&d, state.DeployFailed, state.DeploymentUpdate{}), "MoveDeployment")
		s.flagReconcile(siteID)
	case state.DeployPromoting, state.DeployVerifying:
		s.flagReconcile(siteID)
	}
}

// mergeRun is one run of a merge's job, or of its undo's.
type mergeRun struct {
	s         *Server
	m         state.StagingMerge
	prod, stg state.Site
	progress  func(int, string)
}

func (s *Server) mergeRun(r *jobs.Run) (*mergeRun, error) {
	var p mergePayload
	if err := r.Payload(&p); err != nil {
		return nil, err
	}
	m, err := s.Store.StagingMerge(p.MergeID)
	if err != nil {
		return nil, fmt.Errorf("the merge's record: %w", err)
	}
	mr := &mergeRun{s: s, m: m, progress: r.Progress}
	if mr.prod, err = s.jobSite(m.SiteID, r.Job().Kind); err == nil {
		mr.stg, err = s.jobSite(m.CopyID, r.Job().Kind)
	}
	return mr, err
}

// note records something about the merge.
func (mr *mergeRun) note(fn func(*state.StagingMerge)) error {
	m, err := mr.s.Store.MutateStagingMerge(mr.m.ID, func(m *state.StagingMerge) error { fn(m); return nil })
	if err == nil {
		mr.m = m
	}
	return err
}

// errMergeRefused is a merge its measurements stopped, already recorded.
var errMergeRefused = errors.New("performance guard stopped the merge")

// runStagingMerge is staging.merge.
func (s *Server) runStagingMerge(ctx context.Context, r *jobs.Run) error {
	mr, err := s.mergeRun(r)
	if err != nil {
		if mr != nil {
			s.endMerge(mr.m.ID, state.MergeFailed, err)
		}
		return err
	}
	if mr.m.Status != state.MergeRunning {
		return fmt.Errorf("the merge is already %s", mr.m.Status)
	}
	if mr.m.Error != "" {
		// A restart cut the way back short: production is put back first.
		return mr.restore(context.WithoutCancel(ctx), &mergeError{key: mr.m.ErrorKey, args: mr.m.ErrorArgs, msg: mr.m.Error})
	}
	steps := map[state.MergeStage]func(context.Context) error{
		state.StageMeasure: mr.measure, state.StageSave: mr.save, state.StageFiles: mr.files,
		state.StageMedia: mr.media, state.StageDatabase: mr.database, state.StageVerify: mr.verify,
	}
	touched := false
	for _, stage := range mr.m.Plan.Stages[max(0, slices.Index(mr.m.Plan.Stages, mr.m.Stage)):] {
		if stage != state.StageMeasure && stage != state.StageSave && !touched {
			// From here production changes: a cancel stops nothing any more.
			touched, ctx = true, context.WithoutCancel(ctx)
		}
		err := mr.note(func(m *state.StagingMerge) { m.Stage = stage })
		if err == nil {
			err = steps[stage](ctx)
		}
		switch {
		case err == nil:
			continue
		case touched:
			return mr.restore(ctx, err)
		case ctx.Err() != nil && jobs.ShuttingDown(ctx):
			return err // it runs again, from this step
		case errors.Is(err, errMergeRefused):
			return err
		case ctx.Err() != nil:
			err = mergeStopped()
		}
		mr.drop(ctx)
		s.endMerge(mr.m.ID, state.MergeFailed, err)
		return cmpErr(ctx.Err(), err)
	}
	return mr.finish(ctx)
}

// cmpErr is the first of errs that is one: a job canceled ends canceled.
func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// push is Safe Push's measurement of the same two sites.
func (mr *mergeRun) push(sites ...state.Site) (*safePush, error) {
	sp, err := mr.s.newSafePush(mr.prod, guardWorkers(sites...), state.Deployment{}, deployPayload{Paths: mr.m.Plan.Paths}, mr.progress)
	if err != nil {
		return nil, err
	}
	sp.stg = mr.stg
	return sp, nil
}

// measure compares the copy with production. The whole copy is measured, a
// superset of what goes in. The measurements are what production is checked
// against, also when they do not stop the merge (goesIn).
func (mr *mergeRun) measure(ctx context.Context) error {
	if err := checkpoint(ctx, mr.progress, "the comparison"); err != nil {
		return err
	}
	sp, err := mr.push(mr.prod, mr.stg)
	if err != nil {
		return err
	}
	report, err := sp.compare(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if err := mr.note(func(m *state.StagingMerge) { m.GuardJSON = string(b) }); err != nil {
		return err
	}
	if !goesIn(mr.m.Plan, report) {
		mr.s.endMerge(mr.m.ID, state.MergeBlocked, nil)
		sp.tell(report)
		return fmt.Errorf("%w: %w", errMergeRefused, whyBlocked(report))
	}
	mr.progress(30, "Guard verdict: "+string(report.Verdict))
	return checkpoint(ctx, mr.progress, "setting aside what the merge replaces")
}

// goesIn says whether the measurements let the merge p in: they pass, p is
// forced whatever they say, or p takes a slower copy and every page of it
// answers as production's does.
func goesIn(p state.MergePlan, r guard.Report) bool {
	return r.Verdict == guard.VerdictPass || p.Force || p.Slower && len(r.Broken) == 0
}

// whyBlocked is the reason a merge stopped at its measurements, in words the
// alert's email can carry. The job's log has Guard's own.
func whyBlocked(r guard.Report) error {
	switch {
	case len(r.Broken) > 0:
		pages := strings.Join(r.Broken, ", ")
		return &mergeError{key: "staging.blockedBroken", args: []string{pages}, msg: "these pages of the copy fail or answer differently from production: " + pages}
	case r.Verdict == guard.VerdictInconclusive:
		return &mergeError{key: "staging.blockedUnsure", msg: "the server was too busy to measure the copy"}
	}
	pages := slowPages(r)
	if pages == "" {
		return &mergeError{key: "staging.blockedHeavier", msg: "the copy uses more queries or memory than production"}
	}
	return &mergeError{key: "staging.blockedSlower", args: []string{pages}, msg: "the copy is slower than production: " + pages}
}

// slowPages lists the pages slower than r's thresholds allow, each with
// production's median time and the copy's.
func slowPages(r guard.Report) string {
	var out []string
	for _, p := range r.Paths {
		if p.MedianRatio <= 1+r.Thresholds.MaxSlowdownPct/100 || p.MedianDeltaMs < r.Thresholds.MinSlowdownMs {
			continue
		}
		before, _ := sampleOf(r.Baseline, p.Path)
		now, _ := sampleOf(r.Candidate, p.Path)
		out = append(out, fmt.Sprintf("%s %.0f → %.0f ms", p.Path, before.P50Millis, now.P50Millis))
	}
	return strings.Join(out, ", ")
}

func sampleOf(list []guard.Sample, path string) (guard.Sample, bool) {
	i := slices.IndexFunc(list, func(s guard.Sample) bool { return s.Path == path })
	if i < 0 {
		return guard.Sample{}, false
	}
	return list[i], true
}

func (mr *mergeRun) params() rpc.StagingMergeParams {
	return rpc.StagingMergeParams{Production: mr.prod, Staging: mr.stg, Merge: mr.m.ID}
}

// save has the agent check that both sides are as they were chosen from,
// set aside what production will lose and build the release with the copy's
// code. Run again, it starts over with a new release.
func (mr *mergeRun) save(ctx context.Context) error {
	s := mr.s
	s.abandonBuild(mr.m.SiteID, mr.m.DeploymentID)
	p := mr.params()
	p.Items, p.Tables = picks(mr.m.Plan), mr.m.Plan.Tables
	var d state.Deployment
	if hasCode(mr.m.Plan) {
		var err error
		if d, err = mr.newBuild(mr.m.GuardJSON, func(m *state.StagingMerge, id int64) { m.DeploymentID = id }); err != nil {
			return err
		}
		p.ReleaseID = d.ReleaseID
	}
	mr.progress(35, "Setting aside what the merge replaces")
	var res rpc.StagingMergeResult
	if err := agentrpc.Into(context.WithoutCancel(ctx), s.Agent, agentrpc.PrepareMerge, p, &res); err != nil {
		return err
	}
	if err := mr.note(func(m *state.StagingMerge) { m.Media = res.Media }); err != nil {
		return err
	}
	mr.progress(45, fmt.Sprintf("%d files of code and %d uploads to change", res.Files, res.Media))
	if err := checkpoint(ctx, mr.progress, "changing production"); err != nil {
		return err
	}
	if d.ID == 0 {
		return nil
	}
	return mr.built(&d, res.Release)
}

// newBuild records the release the agent is about to build, and has keep
// write its number on the merge.
func (mr *mergeRun) newBuild(guardJSON string, keep func(*state.StagingMerge, int64)) (state.Deployment, error) {
	d, err := mr.s.Store.CreateDeployment(state.Deployment{
		SiteID: mr.prod.ID, ReleaseID: siteval.NewReleaseID(time.Now()), Status: state.DeployPending,
	})
	if err != nil {
		return d, err
	}
	if err := mr.note(func(m *state.StagingMerge) { keep(m, d.ID) }); err != nil {
		return d, err
	}
	return d, mr.s.move(&d, state.DeployBuilding, state.DeploymentUpdate{GuardJSON: guardJSON})
}

// built records it made, and about to go live.
func (mr *mergeRun) built(d *state.Deployment, res *rpc.DeployResult) error {
	if res == nil {
		return errors.New("every file of the code chosen was left out: there is nothing to merge")
	}
	mr.s.recordFiles(res.Managed)
	return mr.s.move(d, state.DeployPromoting, state.DeploymentUpdate{Path: res.Path, Checksum: res.Checksum})
}

// files makes the release with the copy's code live.
func (mr *mergeRun) files(ctx context.Context) error {
	d, err := mr.s.Store.GetDeployment(mr.m.DeploymentID)
	if err != nil {
		return err
	}
	if d.Status != state.DeployPromoting {
		return nil // it went live before a restart
	}
	if err := mr.promote(ctx, d); err != nil {
		return err
	}
	return mr.s.move(&d, state.DeployVerifying, state.DeploymentUpdate{})
}

// promote makes d live. What it replaces is recorded first: the way back.
func (mr *mergeRun) promote(ctx context.Context, d state.Deployment) error {
	s := mr.s
	if _, err := s.rememberRollbackTo(ctx, mr.prod, d); err != nil {
		return fmt.Errorf("could not read the live release, so %s was not promoted: %w", d.ReleaseID, err)
	}
	mr.progress(55, "Promoting "+d.ReleaseID)
	if err := agentrpc.Into(ctx, s.Agent, agentrpc.PromoteRelease, rpc.ReleaseParams{Site: mr.prod, ReleaseID: d.ReleaseID}, nil); err != nil {
		// The agent may have swapped current before it failed (a PHP
		// reload): then the release is live.
		if cur, cerr := s.currentRelease(ctx, mr.prod); cerr != nil || cur != d.ReleaseID {
			return err
		}
		mr.progress(-1, "The promote failed after making the release live: "+err.Error())
	}
	return nil
}

func (mr *mergeRun) media(ctx context.Context) error {
	mr.progress(65, "Merging the uploads")
	return mr.apply(ctx, "media")
}

func (mr *mergeRun) database(ctx context.Context) error {
	mr.progress(75, fmt.Sprintf("Merging %d tables", len(mr.m.Plan.Tables)))
	return mr.apply(ctx, "database")
}

func (mr *mergeRun) apply(ctx context.Context, part string) error {
	p := mr.params()
	p.Part = part
	return agentrpc.Into(ctx, mr.s.Agent, agentrpc.ApplyMerge, p, nil)
}

// verify checks production against how it answered before the merge.
func (mr *mergeRun) verify(ctx context.Context) error {
	s := mr.s
	var d state.Deployment
	if hasCode(mr.m.Plan) {
		var err error
		if d, err = s.Store.GetDeployment(mr.m.DeploymentID); err != nil {
			return err
		}
		if d.Status == state.DeployPromoted {
			return nil // checked before a restart
		}
	}
	s.purgeQuietly(ctx, mr.prod)
	mr.progress(88, "Checking production after the merge")
	report, err := mr.check(ctx)
	if err != nil {
		return &mergeError{key: "staging.unverified", args: []string{err.Error()}, msg: "production could not be checked after the merge: " + err.Error()}
	}
	b, _ := json.Marshal(report)
	if report.Verdict == guard.VerdictBlock {
		s.logIfErr(mr.note(func(m *state.StagingMerge) { m.GuardJSON = string(b) }), "MutateStagingMerge")
		why := strings.Join(report.Reasons, "; ")
		return &mergeError{key: "staging.regressed", args: []string{why}, msg: "production answered worse after the merge: " + why}
	}
	if d.ID == 0 {
		return nil
	}
	return s.move(&d, state.DeployPromoted, state.DeploymentUpdate{GuardJSON: string(b)})
}

// check measures production after the merge. When the merge was forced, a
// page that now answers as it did on the copy is as it was accepted: held
// to how production answered before, every such merge would be put back.
func (mr *mergeRun) check(ctx context.Context) (guard.Report, error) {
	var before guard.Report
	if err := json.Unmarshal([]byte(mr.m.GuardJSON), &before); err != nil || len(before.Baseline) == 0 {
		return before, errors.New("the comparison left no measurements to check against")
	}
	sp, err := mr.push(mr.prod)
	if err != nil {
		return before, err
	}
	paths := make([]string, len(before.Baseline))
	for i, b := range before.Baseline {
		paths[i] = b.Path
	}
	report, err := sp.engine.Verify(ctx, sp.production, before.Baseline, paths, sp.thresholds)
	if err != nil || report.Verdict != guard.VerdictBlock || !mr.m.Plan.Force {
		return report, err
	}
	accepted := acceptedSamples(before, report)
	return sp.engine.Verify(ctx, sp.production, accepted, paths, sp.thresholds)
}

// acceptedSamples is before's baseline, with the copy's sample of each page
// that live production answers as the copy did.
func acceptedSamples(before, live guard.Report) []guard.Sample {
	out := slices.Clone(before.Baseline)
	for i, b := range out {
		now, seen := sampleOf(live.Candidate, b.Path)
		onCopy, measured := sampleOf(before.Candidate, b.Path)
		if seen && measured && now.Status == onCopy.Status {
			out[i] = onCopy
		}
	}
	return out
}

// finish records a merge that went in.
func (mr *mergeRun) finish(ctx context.Context) error {
	s := mr.s
	p := mr.params()
	p.Outcome = "merged"
	if err := agentrpc.Into(ctx, s.Agent, agentrpc.SettleMerge, p, nil); err != nil {
		// Production is right: only the next comparison is less precise.
		mr.progress(-1, "warning: the copy's record was not updated: "+err.Error())
	}
	if err := mr.note(func(m *state.StagingMerge) {
		m.Status, m.Kept, m.EndedAt = state.MergeDone, true, time.Now()
	}); err != nil {
		return err
	}
	mr.recount()
	s.warmInBackground(mr.prod)
	mr.progress(100, mr.stg.Domain+" merged into "+mr.prod.Domain)
	return nil
}

// recount forgets what the last comparison counted: it is not so any more.
func (mr *mergeRun) recount() {
	c, err := mr.s.Store.StagingCopyOf(mr.stg)
	if err == nil {
		c.Changes = nil
		err = mr.s.Store.SaveStagingCopy(mr.prod.ID, c)
	}
	mr.s.logIfErr(err, "SaveStagingCopy")
}

// drop undoes the preparation of a merge that will not change production.
func (mr *mergeRun) drop(ctx context.Context) {
	mr.s.abandonBuild(mr.m.SiteID, mr.m.DeploymentID)
	if mr.m.Stage == state.StageMeasure {
		return
	}
	mr.s.settleMergeAs(context.WithoutCancel(ctx), mr.prod, mr.stg, mr.m.ID, "dropped")
}

func (s *Server) settleMergeAs(ctx context.Context, prod, stg state.Site, id int64, outcome string) {
	err := agentrpc.Into(ctx, s.Agent, agentrpc.SettleMerge, rpc.StagingMergeParams{
		Production: prod, Staging: stg, Merge: id, Outcome: outcome}, nil)
	if err != nil {
		s.Log.Warn("the agent could not close a staging merge", "site", prod.Domain, "merge", id, "outcome", outcome, "err", err)
	}
}

// restore puts production back after a failure and ends the merge.
func (mr *mergeRun) restore(ctx context.Context, cause error) error {
	// Kept with the cause while it runs: a restart meanwhile resumes here.
	// Production comes first: it is put back even if this cannot be written.
	mr.s.logIfErr(mr.note(func(m *state.StagingMerge) { m.SetError(cause) }), "MutateStagingMerge")
	mr.progress(92, "Putting production back: "+cause.Error())
	back := mr.putBack(ctx)
	// An agent that went down with the step is up again in seconds.
	for _, wait := range putBackWaits {
		if back == nil {
			break
		}
		mr.progress(-1, "Trying again in "+wait.String()+": "+back.Error())
		time.Sleep(wait)
		back = mr.putBack(ctx)
	}
	if back != nil && hasCode(mr.m.Plan) {
		// Which release is live could not be settled.
		mr.s.flagReconcile(mr.m.SiteID)
	}
	if err := mr.note(func(m *state.StagingMerge) {
		m.Status, m.EndedAt = state.MergeFailed, time.Now()
		m.Restored, m.Kept = back == nil, back != nil
	}); err != nil {
		return err
	}
	if back != nil {
		return fmt.Errorf("%w; production could not be put back: %w", cause, back)
	}
	mr.progress(98, "Production is as it was before the merge")
	return cause
}

// putBackWaits are the pauses between the attempts to put production back.
var putBackWaits = []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second}

// putBack returns production to what it was: the release it served, then
// its uploads and tables. It can be repeated.
func (mr *mergeRun) putBack(ctx context.Context) error {
	s := mr.s
	if hasCode(mr.m.Plan) {
		d, err := s.Store.GetDeployment(mr.m.DeploymentID)
		if err != nil {
			return err
		}
		cur, err := s.currentRelease(ctx, mr.prod)
		if err != nil {
			return err
		}
		if cur == d.ReleaseID {
			sp := &safePush{s: s, prod: mr.prod, d: d, progress: mr.progress}
			if err := sp.rollback(ctx, mr.m.GuardJSON, "the merge failed", nil); err != nil {
				return err
			}
		} else if d.Status == state.DeployPromoting {
			s.logIfErr(s.move(&d, state.DeployCreated, state.DeploymentUpdate{}), "MoveDeployment")
		}
	}
	err := agentrpc.Into(ctx, s.Agent, agentrpc.UndoMerge, rpc.StagingUndoParams{Production: mr.prod, Merge: mr.m.ID, Checked: true}, nil)
	if err != nil && !mergeGone(err) {
		return err
	}
	s.settleMergeAs(ctx, mr.prod, mr.stg, mr.m.ID, "undone")
	s.purgeQuietly(ctx, mr.prod)
	return nil
}

// runStagingUndo is staging.undo: production's uploads and tables go back
// at once, its code in a new release.
func (s *Server) runStagingUndo(ctx context.Context, r *jobs.Run) error {
	mr, err := s.mergeRun(r)
	if err != nil {
		if mr != nil {
			s.keepMerged(mr.m.ID, err)
		}
		return err
	}
	if mr.m.Status != state.MergeUndoing {
		return fmt.Errorf("the merge is already %s", mr.m.Status)
	}
	if err := checkpoint(ctx, r.Progress, "undoing the merge"); err != nil {
		if !jobs.ShuttingDown(ctx) {
			s.keepMerged(mr.m.ID, nil)
		}
		return err
	}
	if err := mr.undo(context.WithoutCancel(ctx), r.Job().Attempts > 1); err != nil {
		s.abandonBuild(mr.m.SiteID, mr.m.UndoDeploymentID)
		s.keepMerged(mr.m.ID, err)
		return err
	}
	if err := mr.note(func(m *state.StagingMerge) {
		m.Status, m.Kept, m.Restored, m.EndedAt = state.MergeUndone, false, true, time.Now()
	}); err != nil {
		return err
	}
	mr.recount()
	s.warmInBackground(mr.prod)
	mr.progress(100, mr.prod.Domain+" is as it was before the merge")
	return nil
}

// undo resumes where a restart stopped it: the release it made says how far
// it had got.
func (mr *mergeRun) undo(ctx context.Context, again bool) error {
	s := mr.s
	if err := mr.settleMerged(ctx); err != nil {
		return err
	}
	var d state.Deployment
	if mr.m.UndoDeploymentID != 0 {
		var err error
		if d, err = s.Store.GetDeployment(mr.m.UndoDeploymentID); err != nil {
			return err
		}
	}
	if d.Status != state.DeployPromoting && d.Status != state.DeployPromoted {
		var err error
		d, err = mr.undoRelease(ctx)
		switch {
		case again && d.ID == 0 && mergeGone(err):
			// All was back, and what was kept is gone: only this record
			// was left to write.
		case err != nil:
			return err
		}
	}
	if d.Status == state.DeployPromoting {
		if err := mr.promote(ctx, d); err != nil {
			s.logIfErr(s.move(&d, state.DeployCreated, state.DeploymentUpdate{}), "MoveDeployment")
			s.reconcileLive(ctx, mr.prod)
			return err
		}
		if err := s.move(&d, state.DeployPromoted, state.DeploymentUpdate{}); err != nil {
			return err
		}
	}
	s.purgeQuietly(ctx, mr.prod)
	s.settleMergeAs(ctx, mr.prod, mr.stg, mr.m.ID, "undone")
	return nil
}

// settleMerged says what became of the merge's own release when the merge
// ended without knowing: live or not, the undo's takes its place.
func (mr *mergeRun) settleMerged(ctx context.Context) error {
	if mr.m.DeploymentID == 0 {
		return nil
	}
	d, err := mr.s.Store.GetDeployment(mr.m.DeploymentID)
	if err != nil || d.Status != state.DeployPromoting && d.Status != state.DeployVerifying {
		return err
	}
	cur, err := mr.s.currentRelease(ctx, mr.prod)
	if err != nil {
		return err
	}
	if cur == d.ReleaseID {
		return mr.s.move(&d, state.DeployPromoted, state.DeploymentUpdate{})
	}
	return mr.s.move(&d, state.DeployCreated, state.DeploymentUpdate{})
}

// undoRelease has the agent put back the uploads and tables and build the
// release with production's own code, about to go live (none when the merge
// had no code). It refuses when production changed since what was merged,
// also after a merge that stopped half way: a file is then the merge's or
// the one from before.
func (mr *mergeRun) undoRelease(ctx context.Context) (state.Deployment, error) {
	s := mr.s
	var d state.Deployment
	if hasCode(mr.m.Plan) && mr.m.DeploymentID != 0 {
		s.abandonBuild(mr.m.SiteID, mr.m.UndoDeploymentID)
		var err error
		if d, err = mr.newBuild("", func(m *state.StagingMerge, id int64) { m.UndoDeploymentID = id }); err != nil {
			return d, err
		}
	}
	mr.progress(20, "Putting back what the merge replaced")
	var res rpc.StagingMergeResult
	if err := agentrpc.Into(ctx, s.Agent, agentrpc.UndoMerge, rpc.StagingUndoParams{Production: mr.prod, Merge: mr.m.ID,
		ReleaseID: d.ReleaseID}, &res); err != nil {
		return d, err
	}
	if d.ID == 0 {
		return d, nil
	}
	return d, mr.built(&d, res.Release)
}

// forgetMerges has the agent drop what it keeps of the merges made from a
// copy about to go: nobody can ask to undo them any more.
func (st stagingService) forgetMerges(ctx context.Context, prod, stg state.Site) {
	kept, err := st.srv.Store.KeptStagingMerges()
	st.srv.logIfErr(err, "KeptStagingMerges")
	for _, m := range kept {
		if m.CopyID == stg.ID {
			st.srv.settleMergeAs(ctx, prod, stg, m.ID, "dropped")
		}
	}
}

// runStagingSweep ends the time to undo of the merges older than mergeKeep,
// and settles those a job left at work.
func (s *Server) runStagingSweep(ctx context.Context, r *jobs.Run) error {
	s.settleLeftMerges()
	kept, err := s.Store.KeptStagingMerges()
	if err != nil {
		return err
	}
	n := 0
	for _, m := range kept {
		if m.Status != state.MergeDone && m.Status != state.MergeFailed || time.Since(m.EndedAt) < mergeKeep {
			continue
		}
		prod, err := s.Store.GetSite(m.SiteID)
		if err != nil {
			return err
		}
		stg, err := s.Store.GetSite(m.CopyID)
		if err != nil {
			return err
		}
		// Recorded first: an undo asked for meanwhile is refused.
		if _, err := s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error {
			if m.Status == state.MergeUndoing {
				return errMergeBusy
			}
			m.Kept = false
			return nil
		}); errors.Is(err, errMergeBusy) {
			continue
		} else if err != nil {
			return err
		}
		s.settleMergeAs(ctx, prod, stg, m.ID, "dropped")
		n++
	}
	r.Progress(100, fmt.Sprintf("%d merges can no longer be undone", n))
	return nil
}

var errMergeBusy = errors.New("the merge is being undone")

// mergeView is a merge as the panel shows it, in the reader's language.
type mergeView struct {
	ID        int64              `json:"id"`
	CopyID    int64              `json:"copy_id"`
	CopyName  string             `json:"copy_name"`
	CreatedAt time.Time          `json:"created_at"`
	EndedAt   *time.Time         `json:"ended_at,omitempty"`
	Actor     string             `json:"actor"`
	Status    state.MergeStatus  `json:"status"`
	Stages    []state.MergeStage `json:"stages"`
	Stage     state.MergeStage   `json:"stage"`
	Items     []string           `json:"items"`
	Tables    []string           `json:"tables"`
	Media     int                `json:"media"`
	Guard     json.RawMessage    `json:"guard,omitempty"`
	Error     string             `json:"error,omitempty"`
	// Restored is false when a failed merge left production half merged.
	Restored bool   `json:"restored"`
	Undo     string `json:"undo"`
}

func viewMerge(m state.StagingMerge, newest int64, lang string) mergeView {
	v := mergeView{ID: m.ID, CopyID: m.CopyID, CopyName: m.CopyName, CreatedAt: m.CreatedAt, Actor: m.Actor, Status: m.Status,
		Stages: m.Plan.Stages, Stage: m.Stage, Items: make([]string, len(m.Plan.Items)), Tables: m.Plan.Tables, Media: m.Media,
		Error: m.Error, Restored: m.Restored, Undo: undoable(m, newest)}
	for i, it := range m.Plan.Items {
		v.Items[i] = it.Name
	}
	if v.Tables == nil {
		v.Tables = []string{}
	}
	if m.GuardJSON != "" {
		v.Guard = json.RawMessage(m.GuardJSON)
	}
	if !m.EndedAt.IsZero() {
		v.EndedAt = &m.EndedAt
	}
	if msg, ok := localized(lang, m.ErrorKey, m.ErrorArgs); ok {
		v.Error = msg
	}
	return v
}

func (s *Server) handleListMerges(w http.ResponseWriter, r *http.Request, c *call) {
	list, err := s.Store.StagingMerges(c.Copy.ID, mergesListed)
	if err != nil {
		internalError(w, "StagingMerges", err, "")
		return
	}
	newest, err := s.Store.NewestStagingMerge(c.Site.ID)
	if err != nil {
		internalError(w, "NewestStagingMerge", err, "")
		return
	}
	out := make([]mergeView, len(list))
	for i, m := range list {
		out[i] = viewMerge(m, newest, readerLanguage(r, c))
	}
	respond(w, http.StatusOK, out)
}

func (s *Server) handleMergeCopy(w http.ResponseWriter, r *http.Request, c *call) {
	var req mergeRequest
	if err := decode(r, &req); err != nil {
		respondErr(w, http.StatusBadRequest, "malformed request")
		return
	}
	plan, err := req.plan(c.Site)
	if err != nil {
		replyFailure(w, err)
		return
	}
	s.answerMerge(w, r, c, plan)
}

func (s *Server) answerMerge(w http.ResponseWriter, r *http.Request, c *call, plan state.MergePlan) {
	m, task, err := s.stagingSvc().Merge(c.Actor(), c.Site, c.Copy, plan)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"task": task, "merge": viewMerge(m, 0, readerLanguage(r, c))})
}

// pathMerge is the merge of c.Copy the route's {merge} names.
func (s *Server) pathMerge(r *http.Request, c *call) (state.StagingMerge, error) {
	id, err := strconv.ParseInt(r.PathValue("merge"), 10, 64)
	if err != nil || id <= 0 {
		return state.StagingMerge{}, refuse(probInvalid, "invalid id")
	}
	m, err := s.Store.StagingMerge(id)
	if errors.Is(err, state.ErrNotFound) || err == nil && m.CopyID != c.Copy.ID {
		return m, refuse(probNotFound, "merge not found")
	}
	return m, err
}

func (s *Server) handleForceMerge(w http.ResponseWriter, r *http.Request, c *call) {
	m, err := s.pathMerge(r, c)
	if err == nil && m.Status != state.MergeBlocked {
		err = refuse(probConflict, "only a merge that its measurements stopped can be forced")
	}
	if err != nil {
		replyFailure(w, err)
		return
	}
	plan := m.Plan
	plan.Force = true
	s.answerMerge(w, r, c, plan)
}

func (s *Server) handleUndoMerge(w http.ResponseWriter, r *http.Request, c *call) {
	m, err := s.pathMerge(r, c)
	if err != nil {
		replyFailure(w, err)
		return
	}
	task, err := s.stagingSvc().Undo(c.Actor(), c.Site, c.Copy, m.ID)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"task": task})
}
