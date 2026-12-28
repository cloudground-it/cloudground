package api

// The routes of a site's staging copies (SPEC.md §3.7): the list, one more,
// its name, what differs from production, and bringing production into it.
// Merging a copy into production is staging_merge.go.

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/jobs"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// copyView is a staging copy as the panel lists it.
type copyView struct {
	ID        int64            `json:"id"`
	Name      string           `json:"name"`
	Domain    string           `json:"domain"`
	Status    state.SiteStatus `json:"status"`
	CreatedAt time.Time        `json:"created_at"`
	// SyncedAt is when it last matched production.
	SyncedAt time.Time `json:"synced_at"`
	// DiskBytes is -1 until it is measured.
	DiskBytes int64 `json:"disk_bytes"`
	// Changes is what the last comparison counted.
	Changes *state.StagingChanges `json:"changes,omitempty"`
	// Busy is what a job is doing to it: cloning, updating or merging.
	Busy string `json:"busy,omitempty"`
}

type copiesView struct {
	Copies []copyView `json:"copies"`
	Max    int        `json:"max"`
}

// Copies lists prod's staging copies, the oldest first.
func (st stagingService) Copies(prod state.Site) (copiesView, error) {
	out := copiesView{Copies: []copyView{}, Max: maxStagingCopies}
	sites, err := st.srv.Store.StagingSitesFor(prod.ID)
	if err != nil || len(sites) == 0 {
		return out, err
	}
	usage, err := st.srv.Store.UsageSince(time.Now().Add(-usageRecent))
	if err != nil {
		return out, err
	}
	busy := st.busy(prod, sites)
	for _, site := range sites {
		rec, err := st.srv.Store.StagingCopyOf(site)
		if err != nil {
			return out, err
		}
		v := copyView{ID: site.ID, Name: rec.Name, Domain: site.Domain, Status: site.Status, CreatedAt: site.CreatedAt,
			SyncedAt: rec.SyncedAt, DiskBytes: -1, Changes: rec.Changes, Busy: busy[site.ID]}
		for _, u := range usage[site.ID] {
			if u.DiskBytes >= 0 {
				v.DiskBytes = u.DiskBytes
			}
		}
		out.Copies = append(out.Copies, v)
	}
	return out, nil
}

// usageRecent is how far back the list looks for a copy's size: the
// sampler measures every five minutes.
const usageRecent = time.Hour

// Rename gives a copy another name. Its address stays.
func (st stagingService) Rename(actor string, prod, stg state.Site, name string) error {
	name, err := copyName(name)
	if err != nil {
		return err
	}
	rec, err := st.srv.Store.StagingCopyOf(stg)
	if err != nil {
		return err
	}
	rec.Name = name
	if err := st.srv.Store.SaveStagingCopy(prod.ID, rec); err != nil {
		return err
	}
	st.srv.audit(actor, "staging.rename", stg.Domain, name)
	return nil
}

// free refuses a second thing at a time: what a job is changing, or will.
func (st stagingService) free(prod, stg state.Site) error {
	switch st.busy(prod, []state.Site{stg})[stg.ID] {
	case copyCloning:
		return refuse(probConflict, msgStagingCloning)
	case copyUpdating:
		return refuse(probConflict, "the staging copy is being updated from production")
	case copyMerging:
		return refuse(probConflict, "a merge of this staging copy is under way")
	}
	return nil
}

// disposable refuses to remove a copy that production still needs: one being
// merged, and one whose merge failed half way and could not be put back.
// What production had before that merge goes with the copy, and undoing it is
// the only way back.
func (st stagingService) disposable(prod, stg state.Site) error {
	if st.busy(prod, []state.Site{stg})[stg.ID] == copyMerging {
		return st.free(prod, stg)
	}
	kept, err := st.srv.Store.KeptStagingMerges()
	if err != nil {
		return err
	}
	for _, m := range kept {
		if m.CopyID == stg.ID && m.Status == state.MergeFailed && !m.Restored {
			return refuse(probConflict, "a merge of this staging copy failed and production was not put back: undo it first")
		}
	}
	return nil
}

// ready is free for what needs a whole copy.
func (st stagingService) ready(prod, stg state.Site) error {
	if err := st.free(prod, stg); err != nil {
		return err
	}
	if stg.Status != state.SiteActive {
		return refuse(probConflict, "the staging copy is not active")
	}
	return nil
}

// Compare is a copy next to production: what each changed since they last
// matched. What it counts is kept for the list of copies.
func (st stagingService) Compare(ctx context.Context, prod, stg state.Site) (rpc.StagingCompareResult, error) {
	var res rpc.StagingCompareResult
	if err := st.ready(prod, stg); err != nil {
		return res, err
	}
	if err := agentrpc.Into(ctx, st.srv.Agent, agentrpc.CompareStaging, rpc.StagingParams{Production: prod, Staging: stg}, &res); err != nil {
		return res, agentFailure{err}
	}
	if res.Items == nil {
		res.Items = []rpc.StagingItem{}
	}
	if res.Tables == nil {
		res.Tables = []rpc.StagingCompareTable{}
	}
	counted := state.StagingChanges{At: time.Now().UTC()}
	for _, it := range res.Items {
		switch it.Side {
		case "copy":
			counted.Copy++
		case "production":
			counted.Production++
		default:
			counted.Both++
		}
	}
	// A job that began meanwhile makes the count old before it is kept.
	if st.ready(prod, stg) == nil {
		rec, err := st.srv.Store.StagingCopyOf(stg)
		if err == nil {
			rec.Changes = &counted
			err = st.srv.Store.SaveStagingCopy(prod.ID, rec)
		}
		st.srv.logIfErr(err, "SaveStagingCopy")
	}
	return res, nil
}

// copyUpdate asks for production's state in a copy: only where the copy
// changed nothing (keep), or everywhere (fresh), which takes the copy's
// domain typed out.
type copyUpdate struct {
	Mode     string `json:"mode"`
	Database bool   `json:"database"`
	Confirm  string `json:"confirm"`
}

// Update queues the update of a copy from production.
func (st stagingService) Update(actor string, prod, stg state.Site, req copyUpdate) (jobs.Task, error) {
	srv := st.srv
	switch {
	case req.Mode != "keep" && req.Mode != "fresh":
		return jobs.Task{}, refuse(probInvalid, "the mode must be keep or fresh")
	case req.Mode == "fresh" && req.Confirm != stg.Domain:
		return jobs.Task{}, refuse(probInvalid, "type the staging copy's domain to confirm: its changes will be lost")
	}
	stagingMu.Lock()
	defer stagingMu.Unlock()
	if err := st.ready(prod, stg); err != nil {
		return jobs.Task{}, err
	}
	task, err := srv.startJob(jobReq{kind: "staging.update", siteID: prod.ID, locks: siteLocks(prod.ID, stg.ID),
		payload: stagingPayload{StagingID: stg.ID}},
		func(ctx context.Context, prod state.Site, progress func(int, string)) error {
			stg, err := srv.Store.GetSite(stg.ID)
			if err != nil {
				return fmt.Errorf("the staging copy: %w", err)
			}
			progress(10, "Bringing "+prod.Domain+" into "+stg.Domain)
			var res rpc.StagingUpdateResult
			if err := agentrpc.Into(ctx, srv.Agent, agentrpc.UpdateStaging, rpc.StagingUpdateParams{
				Production: prod, Staging: stg, Mode: req.Mode, Database: req.Database}, &res); err != nil {
				return err
			}
			st.synced(prod, stg)
			srv.purgeQuietly(ctx, stg)
			progress(100, fmt.Sprintf("%s updated: %d files, %d tables", stg.Domain, res.Files, res.Tables))
			return nil
		})
	if err != nil {
		return jobs.Task{}, queueFailure{err}
	}
	srv.audit(actor, "staging.update", stg.Domain, req.Mode)
	return task, nil
}

func (s *Server) handleListCopies(w http.ResponseWriter, _ *http.Request, c *call) {
	out, err := s.stagingSvc().Copies(c.Site)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusOK, out)
}

func (s *Server) handleCreateCopy(w http.ResponseWriter, r *http.Request, c *call) {
	var req newCopy
	if err := decode(r, &req); err != nil {
		respondErr(w, http.StatusBadRequest, "malformed request")
		return
	}
	stg, task, err := s.stagingSvc().Create(r.Context(), c.Actor(), c.Site, req)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"staging": c.siteView(stg), "task": task})
}

func (s *Server) handleRenameCopy(w http.ResponseWriter, r *http.Request, c *call) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		respondErr(w, http.StatusBadRequest, "malformed request")
		return
	}
	if err := s.stagingSvc().Rename(c.Actor(), c.Site, c.Copy, req.Name); err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteCopy(w http.ResponseWriter, _ *http.Request, c *call) {
	task, err := s.siteSvc().Delete(c.Actor(), c.Copy)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleCopyCredentials(w http.ResponseWriter, _ *http.Request, c *call) {
	cred, err := s.stagingSvc().Credentials(c.Actor(), c.Copy)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusOK, cred)
}

func (s *Server) handleCompareCopy(w http.ResponseWriter, r *http.Request, c *call) {
	res, err := s.stagingSvc().Compare(r.Context(), c.Site, c.Copy)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusOK, res)
}

func (s *Server) handleUpdateCopy(w http.ResponseWriter, r *http.Request, c *call) {
	var req copyUpdate
	if err := decode(r, &req); err != nil {
		respondErr(w, http.StatusBadRequest, "malformed request")
		return
	}
	task, err := s.stagingSvc().Update(c.Actor(), c.Site, c.Copy, req)
	if err != nil {
		replyFailure(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"task": task})
}
