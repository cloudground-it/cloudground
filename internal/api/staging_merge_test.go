package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/guard"
	"github.com/cloudground-it/cloudground/internal/i18n"
	"github.com/cloudground-it/cloudground/internal/jobs"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// mergeBench is a production site with a copy, an agent that prepares and
// undoes merges, and a Guard that passes.
type mergeBench struct {
	t         *testing.T
	s         *Server
	agent     *fakeAgent
	c         *client
	prod, stg state.Site
	guard     *fakeProber
	live      *liveTracker
}

func newMergeBench(t *testing.T) *mergeBench {
	waits := putBackWaits
	putBackWaits = []time.Duration{0}
	t.Cleanup(func() { putBackWaits = waits })
	s, agent, ts := testServer(t)
	b := &mergeBench{t: t, s: s, agent: agent, c: setupAdmin(t, s, ts)}
	b.prod, b.stg = safePushSites(t, s)
	release := &rpc.DeployResult{Path: "/srv/sites/push.example.com/releases/x", Checksum: "sum"}
	agent.setResult(agentrpc.PrepareMerge.Name(), rpc.StagingMergeResult{Release: release, Files: 3, Media: 2})
	agent.setResult(agentrpc.UndoMerge.Name(), rpc.StagingMergeResult{Release: release, Files: 3, Media: 2})
	b.guard = &fakeProber{compare: guard.Report{Verdict: guard.VerdictPass, Baseline: baseline}, verify: guard.Report{Verdict: guard.VerdictPass}}
	useProber(t, b.guard)
	b.live = trackLive(agent, "initial")
	return b
}

// everything is a merge with code, uploads and tables.
func (b *mergeBench) everything() map[string]any {
	return map[string]any{
		"items": []map[string]any{
			{"id": "plugin:shop", "name": "Shop", "digest": "d1"},
			{"id": "media:wp-content/uploads/2026", "digest": "d2", "leave": []string{"wp-content/uploads/2026/a.jpg"}},
		},
		"tables": []string{"wp_posts"}, "confirm": b.prod.Domain, "paths": []string{"/"},
	}
}

func (b *mergeBench) url(tail string) string {
	return fmt.Sprintf("/api/sites/%d/stagings/%d%s", b.prod.ID, b.stg.ID, tail)
}

func (b *mergeBench) post(tail string, body any, want int) []byte {
	b.t.Helper()
	resp, out := b.c.do("POST", b.url(tail), body)
	if resp.StatusCode != want {
		b.t.Fatalf("POST %s = %d %s, want %d", tail, resp.StatusCode, out, want)
	}
	return out
}

// run posts to tail, waits for its job and returns it with the newest merge.
func (b *mergeBench) run(tail string, body any) (state.Job, mergeView) {
	b.t.Helper()
	j := waitTaskEnd(b.t, b.s, taskOf(b.t, b.post(tail, body, http.StatusAccepted)).ID)
	waitForTasks(b.t, b.s)
	return j, b.merges()[0]
}

func (b *mergeBench) merges() []mergeView {
	b.t.Helper()
	resp, body := b.c.do("GET", b.url("/merges"), nil)
	var out []mergeView
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
		b.t.Fatalf("merges = %d %s", resp.StatusCode, body)
	}
	return out
}

// steps is what the agent was asked, of what changes a site, in order.
func (b *mergeBench) steps() string {
	b.agent.mu.Lock()
	defer b.agent.mu.Unlock()
	var out []string
	for _, c := range b.agent.history {
		switch p := c.params.(type) {
		case rpc.StagingMergeParams:
			out = append(out, strings.Trim(strings.TrimSuffix(c.method, "StagingMerge")+" "+p.Part+p.Outcome, " "))
		case rpc.StagingUndoParams:
			out = append(out, fmt.Sprintf("Undo checked=%v release=%v", p.Checked, p.ReleaseID != ""))
		case rpc.ReleaseParams:
			out = append(out, c.method)
		}
	}
	b.agent.history = nil
	return strings.Join(out, ", ")
}

func (b *mergeBench) deployments() []state.Deployment {
	b.t.Helper()
	list, err := b.s.Store.ListDeployments(b.prod.ID, 20)
	if err != nil {
		b.t.Fatal(err)
	}
	return list
}

func (b *mergeBench) wantDeployment(want state.DeploymentStatus) {
	b.t.Helper()
	if d := b.deployments(); d[0].Status != want {
		b.t.Fatalf("the merge's release is %s, want %s", d[0].Status, want)
	}
}

const wholeMerge = "Prepare, PromoteRelease, Apply media, Apply database, Settle merged"

func TestMergeGoesInAndComesBack(t *testing.T) {
	b := newMergeBench(t)
	j, m := b.run("/merge", b.everything())
	if j.Status != state.JobSucceeded || m.Status != state.MergeDone || m.Undo != undoYes || m.Error != "" {
		t.Fatalf("merge = %s %q, %+v", j.Status, j.Error, m)
	}
	if got := b.steps(); got != wholeMerge {
		t.Fatalf("the agent was asked %s", got)
	}
	b.wantDeployment(state.DeployPromoted)
	if want := []string{"Shop", "wp-content/uploads/2026"}; !slices.Equal(m.Items, want) || m.Media != 2 || m.CopyName != state.DefaultCopyName {
		t.Fatalf("view = %+v", m)
	}
	if want := []state.MergeStage{"measure", "save", "files", "media", "database", "verify"}; !slices.Equal(m.Stages, want) {
		t.Fatalf("stages = %v", m.Stages)
	}
	p := b.agent.last(agentrpc.PrepareMerge.Name()).(rpc.StagingMergeParams)
	if p.ReleaseID != b.deployments()[0].ReleaseID || len(p.Items) != 2 || p.Items[1].Leave[0] != "wp-content/uploads/2026/a.jpg" || p.Tables[0] != "wp_posts" {
		t.Fatalf("prepared %+v", p)
	}

	// A second merge: the first can no longer be undone.
	if _, m := b.run("/merge", b.everything()); m.Status != state.MergeDone {
		t.Fatalf("second merge = %+v", m)
	}
	list := b.merges()
	if list[0].Undo != undoYes || list[1].Undo != undoNewer {
		t.Fatalf("undo = %s, %s", list[0].Undo, list[1].Undo)
	}
	b.post(fmt.Sprintf("/merges/%d/undo", list[1].ID), nil, http.StatusConflict)
	b.steps()

	j, m = b.run(fmt.Sprintf("/merges/%d/undo", list[0].ID), nil)
	if j.Status != state.JobSucceeded || m.Status != state.MergeUndone || m.Undo != undoNo {
		t.Fatalf("undo = %s %q, %+v", j.Status, j.Error, m)
	}
	if got := b.steps(); got != "Undo checked=false release=true, PromoteRelease, Settle undone" {
		t.Fatalf("the agent was asked %s", got)
	}
	b.wantDeployment(state.DeployPromoted)
	if got := b.merges()[1].Undo; got != undoExpired {
		t.Fatalf("the older merge's undo = %s", got)
	}
}

// Without code there is no release; the check of production stays.
func TestMergeOfTablesAlone(t *testing.T) {
	b := newMergeBench(t)
	b.agent.setResult(agentrpc.PrepareMerge.Name(), rpc.StagingMergeResult{})
	j, m := b.run("/merge", map[string]any{"tables": []string{"wp_posts"}, "confirm": b.prod.Domain})
	if j.Status != state.JobSucceeded || m.Status != state.MergeDone || b.guard.verifies != 1 {
		t.Fatalf("merge = %s %q, %+v, %d checks", j.Status, j.Error, m, b.guard.verifies)
	}
	if got := b.steps(); got != "Prepare, Apply database, Settle merged" || len(b.deployments()) != 0 {
		t.Fatalf("the agent was asked %s, %d releases", got, len(b.deployments()))
	}
}

func TestMergeStoppedByGuardCanBeForced(t *testing.T) {
	b := newMergeBench(t)
	onCopy := []guard.Sample{{Path: "/", Requests: 20, Status: 404}}
	b.guard.compare = guard.Report{Verdict: guard.VerdictBlock, Reasons: []string{"/ answers 404"}, Baseline: baseline, Candidate: onCopy}
	j, m := b.run("/merge", b.everything())
	if j.Status != state.JobFailed || m.Status != state.MergeBlocked || m.Error != "" || !strings.Contains(string(m.Guard), "answers 404") {
		t.Fatalf("blocked = %s, %+v", j.Status, m)
	}
	if got := b.steps(); got != "" || len(b.deployments()) != 0 {
		t.Fatalf("a blocked merge asked the agent %s", got)
	}
	b.post(fmt.Sprintf("/merges/%d/undo", m.ID), nil, http.StatusConflict)

	// Forced: production answering as the copy did is what was accepted.
	b.guard.verify = guard.Report{Verdict: guard.VerdictBlock, Reasons: []string{"was 200"}, Candidate: onCopy}
	b.guard.onVerify = func(before []guard.Sample) *guard.Report {
		if before[0].Status == 404 {
			return &guard.Report{Verdict: guard.VerdictPass}
		}
		return nil
	}
	j, forced := b.run(fmt.Sprintf("/merges/%d/force", m.ID), nil)
	if j.Status != state.JobSucceeded || forced.ID == m.ID || forced.Status != state.MergeDone {
		t.Fatalf("forced = %s %q, %+v", j.Status, j.Error, forced)
	}
	if got := b.steps(); got != wholeMerge {
		t.Fatalf("the agent was asked %s", got)
	}
	b.post(fmt.Sprintf("/merges/%d/force", forced.ID), nil, http.StatusConflict)
}

// A copy that is only slower stops the merge, in words anyone can read,
// unless the merge was asked to take it; one that answers wrong always does.
func TestMergeOfASlowerCopy(t *testing.T) {
	b := newMergeBench(t)
	slower := guard.Report{Verdict: guard.VerdictBlock, Reasons: []string{"BLOCK: /: candidate render time 374% of production"},
		Baseline: []guard.Sample{{Path: "/", Status: 200, P50Millis: 58.8}}, Candidate: []guard.Sample{{Path: "/", Status: 200, P50Millis: 219.8}},
		Paths:      []guard.PathComparison{{Path: "/", MedianRatio: 3.74, MedianDeltaMs: 160}, {Path: "/shop/", MedianRatio: 1.02, MedianDeltaMs: 2}},
		Thresholds: guard.DefaultThresholds()}
	b.guard.compare = slower
	j, m := b.run("/merge", b.everything())
	if m.Status != state.MergeBlocked || j.ErrorKey != "staging.blockedSlower" || strings.Join(j.ErrorArgs, "|") != "/ 59 → 220 ms" {
		t.Fatalf("a slower copy = %+v, job error %q %q", m, j.ErrorKey, j.ErrorArgs)
	}
	if got := b.steps(); got != "" {
		t.Fatalf("a blocked merge asked the agent %s", got)
	}

	ask := b.everything()
	ask["accept_slower"] = true
	if j, m = b.run("/merge", ask); j.Status != state.JobSucceeded || m.Status != state.MergeDone || m.Guard == nil {
		t.Fatalf("accepted = %s %q, %+v", j.Status, j.Error, m)
	}
	if got := b.steps(); got != wholeMerge {
		t.Fatalf("the agent was asked %s", got)
	}

	// Production is checked as after any merge.
	b.guard.verify = guard.Report{Verdict: guard.VerdictBlock, Reasons: []string{"/ now fails"}}
	if j, m = b.run("/merge", ask); m.Status != state.MergeFailed || !m.Restored || j.ErrorKey != "staging.regressed" {
		t.Fatalf("a slower merge that broke production = %+v", m)
	}
	b.steps()

	b.guard.compare.Broken = []string{"/shop/"}
	if j, m = b.run("/merge", ask); m.Status != state.MergeBlocked || j.ErrorKey != "staging.blockedBroken" || strings.Join(j.ErrorArgs, "|") != "/shop/" {
		t.Fatalf("a broken copy = %+v, job error %q %q", m, j.ErrorKey, j.ErrorArgs)
	}
	if got := b.steps(); got != "" {
		t.Fatalf("a broken copy got to the agent: %s", got)
	}
}

func TestWhatLetsAMergeIn(t *testing.T) {
	pass, warn := guard.Report{Verdict: guard.VerdictPass}, guard.Report{Verdict: guard.VerdictWarn}
	unsure := guard.Report{Verdict: guard.VerdictInconclusive}
	slow := guard.Report{Verdict: guard.VerdictBlock}
	broken := guard.Report{Verdict: guard.VerdictBlock, Broken: []string{"/"}}
	for _, c := range []struct {
		name string
		plan state.MergePlan
		want [5]bool // pass, warn, unsure, slow, broken
	}{
		{"plain", state.MergePlan{}, [5]bool{true}},
		{"slower", state.MergePlan{Slower: true}, [5]bool{true, true, true, true, false}},
		{"forced", state.MergePlan{Force: true}, [5]bool{true, true, true, true, true}},
	} {
		for i, r := range []guard.Report{pass, warn, unsure, slow, broken} {
			if got := goesIn(c.plan, r); got != c.want[i] {
				t.Errorf("%s: a %s report (broken %v) goes in = %v", c.name, r.Verdict, r.Broken, got)
			}
		}
	}
	for want, r := range map[string]guard.Report{"staging.blockedUnsure": unsure, "staging.blockedHeavier": slow, "staging.blockedBroken": broken} {
		if key, _ := state.ErrorKeyOf(whyBlocked(r)); key != want {
			t.Errorf("reason = %s, want %s", key, want)
		}
	}
}

func TestMergeThatBreaksProductionIsPutBack(t *testing.T) {
	b := newMergeBench(t)
	b.guard.verify = guard.Report{Verdict: guard.VerdictBlock, Reasons: []string{"/ now fails"}}
	j, m := b.run("/merge", b.everything())
	if j.Status != state.JobFailed || m.Status != state.MergeFailed || !m.Restored || m.Undo != undoNo {
		t.Fatalf("merge = %s, %+v", j.Status, m)
	}
	if want := i18n.T("it", "staging.regressed", "/ now fails"); m.Error != want || j.ErrorKey != "staging.regressed" {
		t.Fatalf("error %q (key %q), want %q", m.Error, j.ErrorKey, want)
	}
	if got := b.steps(); got != "Prepare, PromoteRelease, Apply media, Apply database, RollbackRelease, Undo checked=true release=false, Settle undone" {
		t.Fatalf("the agent was asked %s", got)
	}
	b.wantDeployment(state.DeployRolledBack)
	if b.live.live() != "initial" {
		t.Fatalf("production serves %s", b.live.live())
	}
}

// A step that fails puts back what went in before it. When that fails too
// the merge says so, and undoing it is the way out.
func TestMergeThatCannotBePutBack(t *testing.T) {
	b := newMergeBench(t)
	b.agent.setErr(agentrpc.ApplyMerge.Name(), agentrpc.Conflict("no space left"))
	b.agent.setErr(agentrpc.UndoMerge.Name(), agentrpc.Conflict("still no space"))
	j, m := b.run("/merge", b.everything())
	if j.Status != state.JobFailed || m.Status != state.MergeFailed || m.Restored || m.Undo != undoYes || !strings.Contains(m.Error, "no space left") {
		t.Fatalf("merge = %s, %+v", j.Status, m)
	}
	b.agent.setErr(agentrpc.UndoMerge.Name(), nil)
	b.steps()
	if j, m = b.run(fmt.Sprintf("/merges/%d/undo", m.ID), nil); j.Status != state.JobSucceeded || m.Status != state.MergeUndone || !m.Restored {
		t.Fatalf("undo = %s %q, %+v", j.Status, j.Error, m)
	}
	if got := b.steps(); got != "Undo checked=false release=true, PromoteRelease, Settle undone" {
		t.Fatalf("the agent was asked %s", got)
	}
}

// While production is half merged, the copy holds the only way back: neither
// deleting it nor making it again takes that away. Nor while it is merged.
func TestACopyWithTheWayBackIsNotRemoved(t *testing.T) {
	b := newMergeBench(t)
	refused := func(when, want string) {
		t.Helper()
		for _, r := range [][2]string{
			{"DELETE", b.url("")}, {"DELETE", fmt.Sprintf("/api/sites/%d", b.stg.ID)}, {"POST", fmt.Sprintf("/api/sites/%d/staging/recreate", b.prod.ID)},
		} {
			if resp, out := b.c.do(r[0], r[1], nil); resp.StatusCode != http.StatusConflict || !strings.Contains(string(out), want) {
				t.Fatalf("%s: %s %s = %d %s", when, r[0], r[1], resp.StatusCode, out)
			}
		}
	}
	b.agent.setErr(agentrpc.ApplyMerge.Name(), agentrpc.Conflict("no space left"))
	b.agent.setErr(agentrpc.UndoMerge.Name(), agentrpc.Conflict("no space left"))
	if _, m := b.run("/merge", b.everything()); m.Status != state.MergeFailed || m.Restored || m.Undo != undoYes {
		t.Fatalf("merge = %+v", m)
	}
	refused("half merged", "undo it first")

	release := holdLocks(t, b.s, siteLocks(b.prod.ID)...)
	b.agent.setErr(agentrpc.UndoMerge.Name(), nil)
	b.post(fmt.Sprintf("/merges/%d/undo", b.merges()[0].ID), nil, http.StatusAccepted)
	refused("being undone", "under way")
	release()
	waitForTasks(t, b.s)
	if m := b.merges()[0]; m.Status != state.MergeUndone {
		t.Fatalf("undo = %+v", m)
	}
	if resp, out := b.c.do("DELETE", b.url(""), nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delete = %d %s", resp.StatusCode, out)
	}
	waitForTasks(t, b.s)
}

// The agent went down as it promoted the merge's release: nobody knows
// which release is live. Undoing builds production's own; it once took the
// merge's for it, and made that live as "undone".
func TestUndoOfAMergeThatEndedInTheDark(t *testing.T) {
	b := newMergeBench(t)
	down := agentrpc.Wrap(agentrpc.CodeUnavailable, "The agent is not reachable", nil)
	b.agent.setHook(func(m string) {
		if m == agentrpc.PromoteRelease.Name() {
			b.agent.setErr(m, down)
			b.agent.setErr(agentrpc.CurrentRelease.Name(), down)
		}
	})
	_, m := b.run("/merge", b.everything())
	if m.Status != state.MergeFailed || m.Restored || m.Undo != undoYes {
		t.Fatalf("merge = %+v", m)
	}
	lost := b.deployments()[0]
	if lost.Status != state.DeployPromoting {
		t.Fatalf("its release is %s", lost.Status)
	}
	b.agent.setErr(agentrpc.PromoteRelease.Name(), nil)
	b.agent.setErr(agentrpc.CurrentRelease.Name(), nil)
	b.live = trackLive(b.agent, lost.ReleaseID)
	b.steps()
	if j, m := b.run(fmt.Sprintf("/merges/%d/undo", m.ID), nil); j.Status != state.JobSucceeded || m.Status != state.MergeUndone {
		t.Fatalf("undo = %s %q, %+v", j.Status, j.Error, m)
	}
	if got := b.steps(); got != "Undo checked=false release=true, PromoteRelease, Settle undone" {
		t.Fatalf("the agent was asked %s", got)
	}
	if live := b.live.live(); live == lost.ReleaseID || live != b.deployments()[0].ReleaseID {
		t.Fatalf("production serves %s, the merge's release is %s", live, lost.ReleaseID)
	}
	if got := status(t, b.s, lost.ID); got != state.DeploySuperseded {
		t.Fatalf("the merge's release is %s", got)
	}
}

// An agent that comes back a moment later still puts production back.
func TestPuttingBackIsTriedAgain(t *testing.T) {
	b := newMergeBench(t)
	b.agent.setErr(agentrpc.ApplyMerge.Name(), agentrpc.Conflict("no space left"))
	b.agent.setErr(agentrpc.UndoMerge.Name(), agentrpc.Wrap(agentrpc.CodeUnavailable, "The agent is not reachable", nil))
	tries := 0
	b.agent.setHook(func(m string) {
		if m == agentrpc.UndoMerge.Name() {
			if tries++; tries == 2 {
				b.agent.setErr(m, nil)
			}
		}
	})
	if _, m := b.run("/merge", b.everything()); m.Status != state.MergeFailed || !m.Restored || tries != 2 {
		t.Fatalf("merge = %+v after %d tries", m, tries)
	}
}

// An undo a restart cut short goes on from where it was, down to the last
// write: with all back and nothing kept any more, it is undone.
func TestUndoResumes(t *testing.T) {
	for _, tc := range []struct {
		name string
		code bool
		d    state.DeploymentStatus
		gone bool
		want string
	}{
		{"before the release", true, "", false, "Undo checked=false release=true, PromoteRelease, Settle undone"},
		{"building", true, state.DeployBuilding, false, "Undo checked=false release=true, PromoteRelease, Settle undone"},
		{"promoting", true, state.DeployPromoting, false, "PromoteRelease, Settle undone"},
		{"after the promotion", true, state.DeployPromoted, true, "Settle undone"},
		{"tables alone, all back", false, "", true, "Undo checked=false release=false, Settle undone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newMergeBench(t)
			if tc.gone {
				b.agent.setErr(agentrpc.UndoMerge.Name(), &agentrpc.Error{Code: agentrpc.CodeNotFound, Key: "staging.mergeGone", Message: "gone"})
			}
			plan := state.MergePlan{Tables: []string{"wp_posts"}}
			made := func(status state.DeploymentStatus, id string) int64 {
				d, err := b.s.Store.CreateDeployment(state.Deployment{SiteID: b.prod.ID, ReleaseID: id, Status: status})
				if err != nil {
					t.Fatal(err)
				}
				return d.ID
			}
			var merge, undo int64
			if tc.code {
				plan.Items = []state.MergeItem{{ID: "plugin:shop", Digest: "d"}}
				merge = made(state.DeploySuperseded, "20260101-000000-aaaa")
			}
			if tc.d != "" {
				undo = made(tc.d, "20260101-000001-bbbb")
			}
			plan.Stages = mergeStages(plan)
			m, err := b.s.Store.CreateStagingMerge(state.StagingMerge{SiteID: b.prod.ID, CopyID: b.stg.ID, Stage: state.StageVerify, Plan: plan})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error {
				m.Status, m.Kept, m.DeploymentID, m.UndoDeploymentID = state.MergeUndoing, true, merge, undo
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			mr := &mergeRun{s: b.s, prod: b.prod, stg: b.stg, progress: func(int, string) {}}
			mr.m, _ = b.s.Store.StagingMerge(m.ID)
			if err := mr.undo(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			if got := b.steps(); got != tc.want {
				t.Fatalf("the agent was asked %s, want %s", got, tc.want)
			}
		})
	}
}

// A merge whose job ended without a word is settled, not left running.
func TestMergesLeftAtWorkAreSettled(t *testing.T) {
	b := newMergeBench(t)
	left := func(stage state.MergeStage, status state.MergeStatus) int64 {
		m, err := b.s.Store.CreateStagingMerge(state.StagingMerge{SiteID: b.prod.ID, CopyID: b.stg.ID, Stage: stage})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error { m.Status = status; return nil }); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	early, half, undoing := left(state.StageMeasure, state.MergeRunning), left(state.StageMedia, state.MergeRunning), left(state.StageVerify, state.MergeUndoing)
	release := holdLocks(t, b.s, siteLocks(b.prod.ID)...)
	defer release()
	atWork := left(state.StageMeasure, state.MergeRunning)
	if _, err := b.s.Jobs.Enqueue(jobs.Spec{Kind: "staging.merge", SiteID: b.prod.ID, Locks: siteLocks(b.prod.ID),
		Payload: mergePayload{StagingID: b.stg.ID, MergeID: atWork}}); err != nil {
		t.Fatal(err)
	}
	b.s.settleLeftMerges()
	for id, want := range map[int64]string{early: "failed true false", half: "failed false true", undoing: "done true false", atWork: "running true false"} {
		m, err := b.s.Store.StagingMerge(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%s %v %v", m.Status, m.Restored, m.Kept); got != want {
			t.Errorf("merge %d is %s, want %s", id, got, want)
		}
	}
	release()
	waitForTasks(t, b.s)
}

func TestUndoRefusedByTheAgent(t *testing.T) {
	b := newMergeBench(t)
	_, m := b.run("/merge", b.everything())
	undo := fmt.Sprintf("/merges/%d/undo", m.ID)
	b.agent.setErr(agentrpc.UndoMerge.Name(), &agentrpc.Error{Code: agentrpc.CodeConflict, Key: "staging.undoChanged", Args: []string{"a.php"}, Message: "changed"})
	j, m := b.run(undo, nil)
	if j.Status != state.JobFailed || m.Status != state.MergeDone || m.Undo != undoYes || m.Error != i18n.T("it", "staging.undoChanged", "a.php") {
		t.Fatalf("refused undo = %s, %+v", j.Status, m)
	}
	b.wantDeployment(state.DeployFailed)
	b.agent.setErr(agentrpc.UndoMerge.Name(), &agentrpc.Error{Code: agentrpc.CodeNotFound, Key: "staging.mergeGone", Message: "gone"})
	if _, m = b.run(undo, nil); m.Status != state.MergeDone || m.Undo != undoExpired {
		t.Fatalf("undo of a merge no longer kept = %+v", m)
	}
}

// A side that changed since the comparison: nothing is touched, and what
// was prepared goes.
func TestMergeOfWhatChangedSince(t *testing.T) {
	b := newMergeBench(t)
	b.agent.setErr(agentrpc.PrepareMerge.Name(), &agentrpc.Error{Code: agentrpc.CodeConflict, Key: "staging.changed", Args: []string{"Shop"}, Message: "changed"})
	j, m := b.run("/merge", b.everything())
	if j.Status != state.JobFailed || m.Status != state.MergeFailed || !m.Restored || m.Error != i18n.T("it", "staging.changed", "Shop") {
		t.Fatalf("merge = %s, %+v", j.Status, m)
	}
	if got := b.steps(); got != "Prepare, Settle dropped" {
		t.Fatalf("the agent was asked %s", got)
	}
	b.wantDeployment(state.DeployFailed)
}

// A restart resumes a merge at the step it reached.
func TestMergeResumes(t *testing.T) {
	report, _ := json.Marshal(guard.Report{Verdict: guard.VerdictPass, Baseline: baseline})
	for _, tc := range []struct {
		stage state.MergeStage
		d     state.DeploymentStatus
		cause string
		want  string
		end   state.MergeStatus
	}{
		{state.StageSave, state.DeployBuilding, "", wholeMerge, state.MergeDone},
		{state.StageFiles, state.DeployPromoting, "", "PromoteRelease, Apply media, Apply database, Settle merged", state.MergeDone},
		{state.StageDatabase, state.DeployVerifying, "", "Apply database, Settle merged", state.MergeDone},
		{state.StageVerify, state.DeployPromoted, "", "Settle merged", state.MergeDone},
		{state.StageVerify, state.DeployRolledBack, "it broke", "Undo checked=true release=false, Settle undone", state.MergeFailed},
	} {
		t.Run(string(tc.stage)+" "+string(tc.d), func(t *testing.T) {
			b := newMergeBench(t)
			plan := state.MergePlan{Items: []state.MergeItem{{ID: "plugin:shop", Digest: "d"}, {ID: "media:x", Digest: "d"}}, Tables: []string{"wp_posts"}, Paths: []string{"/"}}
			plan.Stages = mergeStages(plan)
			m, err := b.s.Store.CreateStagingMerge(state.StagingMerge{SiteID: b.prod.ID, CopyID: b.stg.ID, Stage: tc.stage, Plan: plan})
			if err != nil {
				t.Fatal(err)
			}
			d, err := b.s.Store.CreateDeployment(state.Deployment{SiteID: b.prod.ID, ReleaseID: "20260101-000000-abcd", Status: tc.d})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error {
				m.DeploymentID, m.GuardJSON, m.Error = d.ID, string(report), tc.cause
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			runJobNow(t, b.s, jobs.Spec{Kind: "staging.merge", SiteID: b.prod.ID, Locks: siteLocks(b.prod.ID, b.stg.ID),
				Payload: mergePayload{StagingID: b.stg.ID, MergeID: m.ID}})
			if got := b.steps(); got != tc.want {
				t.Fatalf("the agent was asked %s, want %s", got, tc.want)
			}
			if m, _ = b.s.Store.StagingMerge(m.ID); m.Status != tc.end || b.guard.compares != 0 {
				t.Fatalf("merge = %+v, %d comparisons", m, b.guard.compares)
			}
		})
	}
}

// Canceled while it measures, a merge ends there: production was not
// touched, and nothing is prepared.
func TestMergeCanceledWhileMeasuring(t *testing.T) {
	b := newMergeBench(t)
	measuring := make(chan struct{})
	b.guard.onCompare = func(ctx context.Context) error {
		close(measuring)
		<-ctx.Done()
		return ctx.Err()
	}
	id := taskOf(t, b.post("/merge", b.everything(), http.StatusAccepted)).ID
	<-measuring
	if resp, body := b.c.do("POST", fmt.Sprintf("/api/tasks/%d/cancel", id), nil); resp.StatusCode >= 300 {
		t.Fatalf("cancel = %d %s", resp.StatusCode, body)
	}
	j := waitTaskEnd(t, b.s, id)
	m := b.merges()[0]
	if j.Status != state.JobCanceled || m.Status != state.MergeFailed || !m.Restored || m.Error != i18n.T("it", "staging.stopped") {
		t.Fatalf("canceled = %s, %+v", j.Status, m)
	}
	if got := b.steps(); got != "" {
		t.Fatalf("the agent was asked %s", got)
	}
}

// The reconcile leaves a merge's release to the merge, while it is at work.
func TestReconcileLeavesAMergesRelease(t *testing.T) {
	b := newMergeBench(t)
	m, err := b.s.Store.CreateStagingMerge(state.StagingMerge{SiteID: b.prod.ID, CopyID: b.stg.ID, Stage: state.StageMedia})
	if err != nil {
		t.Fatal(err)
	}
	d, err := b.s.Store.CreateDeployment(state.Deployment{SiteID: b.prod.ID, ReleaseID: "20260101-000000-abcd", Status: state.DeployVerifying})
	if err != nil {
		t.Fatal(err)
	}
	reconcile := func(as state.MergeStatus) state.DeploymentStatus {
		t.Helper()
		if _, err := b.s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error { m.DeploymentID, m.Status = d.ID, as; return nil }); err != nil {
			t.Fatal(err)
		}
		runJobNow(t, b.s, jobs.Spec{Kind: "deploy.reconcile", SiteID: b.prod.ID, Payload: sitePayload{SiteID: b.prod.ID}})
		return status(t, b.s, d.ID)
	}
	if got := reconcile(state.MergeRunning); got != state.DeployVerifying {
		t.Fatalf("the reconcile moved it to %s", got)
	}
	if got := reconcile(state.MergeFailed); got == state.DeployVerifying {
		t.Fatal("a release no merge is at work on was left verifying")
	}
}

// The hooks of a job that never runs again settle the merge without the
// agent: production untouched, or possibly half merged.
func TestMergeHooks(t *testing.T) {
	b := newMergeBench(t)
	for _, tc := range []struct {
		stage    state.MergeStage
		job      state.JobStatus
		key      string
		restored bool
	}{
		{state.StageMeasure, state.JobCanceled, "staging.stopped", true},
		{state.StageSave, state.JobFailed, "staging.interrupted", true},
		{state.StageMedia, state.JobFailed, "staging.interrupted", false},
		{state.StageMedia, state.JobCanceled, "staging.interrupted", false},
	} {
		m, err := b.s.Store.CreateStagingMerge(state.StagingMerge{SiteID: b.prod.ID, CopyID: b.stg.ID, Stage: tc.stage})
		if err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(mergePayload{MergeID: m.ID})
		b.s.settleMerge(state.Job{Kind: "staging.merge", Status: tc.job, Payload: string(payload)})
		got, _ := b.s.Store.StagingMerge(m.ID)
		if got.Status != state.MergeFailed || got.ErrorKey != tc.key || got.Restored != tc.restored || got.Kept == tc.restored {
			t.Fatalf("%s %s: %+v", tc.stage, tc.job, got)
		}
	}
}

func TestMergeRequestsRefused(t *testing.T) {
	b := newMergeBench(t)
	for name, change := range map[string]func(map[string]any){
		"nothing chosen":   func(r map[string]any) { r["items"], r["tables"] = nil, nil },
		"no digest":        func(r map[string]any) { r["items"] = []map[string]any{{"id": "plugin:shop"}} },
		"no confirmation":  func(r map[string]any) { r["confirm"] = "" },
		"a table's name":   func(r map[string]any) { r["tables"] = []string{"a; DROP"} },
		"a page elsewhere": func(r map[string]any) { r["paths"] = []string{"http://other.example.com/"} },
	} {
		req := b.everything()
		change(req)
		if resp, body := b.c.do("POST", b.url("/merge"), req); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, resp.StatusCode, body)
		}
	}
	// One thing at a time: a copy a job is at work on takes no other.
	release := holdLocks(t, b.s, siteLocks(b.prod.ID)...)
	defer release()
	b.post("/merge", b.everything(), http.StatusAccepted)
	b.post("/merge", b.everything(), http.StatusConflict)
	b.post("/update", map[string]any{"mode": "keep"}, http.StatusConflict)
	if resp, _ := b.c.do("GET", b.url("/compare"), nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("compare during a merge = %d", resp.StatusCode)
	}
	release()
	waitForTasks(t, b.s)
}

// What a merge replaced goes after two weeks, and with the copy.
func TestMergesAreKeptForAWhile(t *testing.T) {
	b := newMergeBench(t)
	_, m := b.run("/merge", b.everything())
	b.steps()
	sweep := func() {
		t.Helper()
		if j := runJobNow(t, b.s, jobs.Spec{Kind: "staging.sweep"}); j.Status != state.JobSucceeded {
			t.Fatalf("sweep = %s %q", j.Status, j.Error)
		}
	}
	sweep()
	if got := b.steps(); got != "" || b.merges()[0].Undo != undoYes {
		t.Fatalf("a fresh merge was swept: %s", got)
	}
	if _, err := b.s.Store.MutateStagingMerge(m.ID, func(m *state.StagingMerge) error { m.EndedAt = time.Now().Add(-mergeKeep - time.Hour); return nil }); err != nil {
		t.Fatal(err)
	}
	sweep()
	if got := b.steps(); got != "Settle dropped" || b.merges()[0].Undo != undoExpired {
		t.Fatalf("an old merge: %s, %s", got, b.merges()[0].Undo)
	}

	b.run("/merge", b.everything())
	b.steps()
	if resp, body := b.c.do("DELETE", b.url(""), nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	waitForTasks(t, b.s)
	if got := b.steps(); got != "Settle dropped" {
		t.Fatalf("deleting the copy asked %s", got)
	}
	if _, err := b.s.Store.GetSite(b.stg.ID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("the copy is still there: %v", err)
	}
	if site, err := b.s.Store.GetSite(b.prod.ID); err != nil || site.Status != state.SiteActive {
		t.Fatalf("production = %+v %v", site, err)
	}
}
