package staging

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudground-it/cloudground/internal/agent/ops/db"
	"github.com/cloudground-it/cloudground/internal/agent/ops/release"
	"github.com/cloudground-it/cloudground/internal/agent/sitefs"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// A merge (SPEC §9) is several calls, because Performance Guard and the
// promotion of the release, between them, are the panel's. Prepare settles
// what changes, in a plan the others follow; until Apply, or the release's
// promotion, production is untouched.

// savedFiles is where a merge's folder keeps the files it replaced, by the
// name a comparison gives them.
const savedFiles = "files"

// savedTables is its dump of the tables it replaced.
const savedTables = "tables.sql"

// errNoRecords is a merge on an agent told to keep no records.
var errNoRecords = agentrpc.Invalid("this agent keeps no staging records")

// Prepare settles merge p.Merge: it checks that both sides still are as
// the person saw them, keeps production's version of every file that goes
// or changes, and builds the release with the copy's code. Repeating it
// starts over.
func (o *Ops) Prepare(ctx context.Context, p rpc.StagingMergeParams) (rpc.StagingMergeResult, error) {
	prod, stg := p.Production, p.Staging
	var res rpc.StagingMergeResult
	if err := pair(prod, stg); err != nil {
		return res, err
	}
	if o.Records == "" {
		return res, errNoRecords
	}
	if len(p.Items) == 0 && len(p.Tables) == 0 {
		return res, agentrpc.Invalid("select something to merge")
	}
	unlock, err := o.lockPair(prod, stg)
	if err != nil {
		return res, err
	}
	defer unlock()
	if len(p.Tables) > 0 {
		if err := o.pushable(ctx, prod, stg, p.Tables); err != nil {
			return res, err
		}
	}
	c, done, err := o.look(prod, stg)
	if err != nil {
		return res, err
	}
	defer done()
	if (c.prod.cut || c.stg.cut) && slices.ContainsFunc(p.Items, func(it rpc.StagingPick) bool { return !strings.HasPrefix(it.ID, "media:") }) {
		// Half of WordPress, or of a plugin, would go in.
		return res, agentrpc.Invalid("the site has too many files of code to merge")
	}
	plan := mergePlan{Merge: p.Merge, Production: prod.ID, Copy: stg.ID, Versions: map[string]string{}, Tables: p.Tables}
	if plan.Ops, err = c.pick(p.Items, plan.Versions); err != nil {
		return res, err
	}

	dir := o.mergeDir(prod.ID, p.Merge)
	if err := os.RemoveAll(dir); err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Join(dir, savedFiles), 0o700); err != nil {
		return res, err
	}
	kept := false
	defer func() {
		if !kept {
			os.RemoveAll(dir)
		}
	}()
	saved, err := sitefs.Open(filepath.Join(dir, savedFiles), recordsOwner())
	if err != nil {
		return res, err
	}
	defer saved.Close()
	for i, op := range plan.Ops {
		if n, had := c.prod.get(op.Path); had {
			n.Sum = c.prod.sum(op.Path)
			plan.Ops[i].Had, plan.Ops[i].Before = true, n
			if err := put(c.prod.r, c.prod.rel(op.Path), saved, op.Path); err != nil {
				return res, fmt.Errorf("keep production's %s: %w", op.Path, err)
			}
		}
		if isMedia(op.Path) {
			res.Media++
		} else {
			res.Files++
		}
	}
	if err := o.writePlan(plan); err != nil {
		return res, err
	}
	if res.Files > 0 {
		from, err := c.stg.r.Sub(c.stg.live)
		if err != nil {
			return res, err
		}
		defer from.Close()
		if res.Release, err = o.buildWith(ctx, prod, p.ReleaseID, plan.Ops, func(op mergeOp) (*sitefs.Root, bool) { return from, op.Put }); err != nil {
			return res, err
		}
	}
	kept = true
	return res, nil
}

// recordsOwner owns what the agent keeps: root, or whoever runs the tests.
func recordsOwner() sitefs.Owner { return sitefs.Owner{UID: os.Getuid(), GID: os.Getgid()} }

// pick turns the items asked for into the files that change, by path.
func (c *comparison) pick(picks []rpc.StagingPick, versions map[string]string) ([]mergeOp, error) {
	var ops []mergeOp
	seen := map[string]bool{}
	for _, want := range picks {
		i := slices.IndexFunc(c.items, func(it item) bool { return it.id == want.ID && it.side != onProduction })
		if i < 0 || seen[want.ID] || c.digest(c.items[i]) != want.Digest {
			name := strings.TrimPrefix(want.ID[strings.Index(want.ID, ":")+1:], "wp-content/")
			return nil, errChanged(name)
		}
		seen[want.ID] = true
		it := c.items[i]
		leave := map[string]bool{}
		if !it.whole {
			for _, p := range want.Leave {
				leave[p] = true
			}
		}
		for _, ch := range it.changes {
			// Whole: production's becomes the copy's, whichever side a
			// file changed on. Otherwise only what the copy changed.
			if leave[ch.path] || !it.whole && ch.copy == "" {
				continue
			}
			op := mergeOp{Path: ch.path}
			if n, ok := c.stg.get(ch.path); ok {
				n.Sum = c.stg.sum(ch.path)
				op.Put, op.After = true, n
			}
			ops = append(ops, op)
		}
		if it.whole {
			_, versions[it.id] = c.stg.describe(it.unit)
		}
	}
	slices.SortFunc(ops, func(a, b mergeOp) int { return strings.Compare(a.Path, b.Path) })
	return ops, nil
}

// errChanged is something chosen that is not as it was looked at.
func errChanged(name string) error {
	return &agentrpc.Error{Code: agentrpc.CodeConflict, Key: "staging.changed", Args: []string{name},
		Message: name + " changed since the comparison; compare again"}
}

// buildWith makes production's release id: its live one with the code files
// of ops put from where source says, or removed.
func (o *Ops) buildWith(ctx context.Context, prod state.Site, id string, ops []mergeOp, source func(mergeOp) (*sitefs.Root, bool)) (*rpc.DeployResult, error) {
	res, err := o.Build(ctx, rpc.DeployParams{Site: prod, SourceDir: filepath.Join(prod.RootPath, release.CurrentLink), ReleaseID: id},
		[]string{prod.RootPath}, func(tree *sitefs.Root) error {
			for _, op := range ops {
				if isMedia(op.Path) {
					continue
				}
				if from, ok := source(op); ok {
					if err := put(from, op.Path, tree, op.Path); err != nil {
						return fmt.Errorf("put %s in the release: %w", op.Path, err)
					}
				} else if err := drop(tree, op.Path, ""); err != nil {
					return fmt.Errorf("remove %s from the release: %w", op.Path, err)
				}
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// plan reads the plan of p's merge and refuses another pair's.
func (o *Ops) plan(prod, stg state.Site, n int64) (mergePlan, error) {
	if o.Records == "" {
		return mergePlan{}, errNoRecords
	}
	plan, err := o.readPlan(prod.ID, n)
	if errors.Is(err, fs.ErrNotExist) {
		return plan, errMergeGone
	}
	if err == nil && stg.ID != 0 && plan.Copy != stg.ID {
		return plan, agentrpc.Invalid("the merge is another copy's")
	}
	return plan, err
}

// errMergeGone is a merge whose folder is not there (any more).
var errMergeGone = &agentrpc.Error{Code: agentrpc.CodeNotFound, Key: "staging.mergeGone",
	Message: "what this merge replaced is no longer kept"}

// Apply puts one part of a prepared merge in production: its uploads
// (media) or its tables (database). It can be repeated.
func (o *Ops) Apply(ctx context.Context, p rpc.StagingMergeParams) (agentrpc.None, error) {
	var none agentrpc.None
	prod, stg := p.Production, p.Staging
	if err := pair(prod, stg); err != nil {
		return none, err
	}
	unlock, err := o.lockPair(prod, stg)
	if err != nil {
		return none, err
	}
	defer unlock()
	plan, err := o.plan(prod, stg, p.Merge)
	if err != nil {
		return none, err
	}
	switch p.Part {
	case "media":
		return none, o.applyMedia(prod, stg, plan)
	case "database":
		return none, o.applyTables(ctx, prod, stg, plan)
	}
	return none, agentrpc.Invalid("unknown part %q of a merge", p.Part)
}

// upload is where an upload is, from its site's root.
func upload(name string) string { return sharedUploads + strings.TrimPrefix(name, uploadsDir) }

func (o *Ops) applyMedia(prod, stg state.Site, plan mergePlan) error {
	pr, err := o.Open(prod)
	if err != nil {
		return err
	}
	defer pr.Close()
	sr, err := o.Open(stg)
	if err != nil {
		return err
	}
	defer sr.Close()
	if err := clearTemps(pr, plan.Ops); err != nil {
		return err
	}
	now := &side{r: pr, files: map[string]node{}, full: true}
	for _, op := range plan.Ops {
		if !isMedia(op.Path) {
			continue
		}
		switch now.holds(op) {
		case merged:
			continue // by a run a restart cut short
		case other:
			// What was kept of it is not what would be replaced.
			return errChanged(op.Path)
		}
		rel := upload(op.Path)
		if !op.Put {
			if err := drop(pr, rel, sharedUploads); err != nil {
				return fmt.Errorf("remove %s: %w", op.Path, err)
			}
			continue
		}
		fi, err := sr.Lstat(rel)
		if err != nil || fi.Size() != op.After.Size || fi.ModTime().UnixNano() != op.After.MTime {
			return agentrpc.Conflict("%s changed on the copy during the merge", op.Path)
		}
		if err := put(sr, rel, pr, rel); err != nil {
			return fmt.Errorf("copy %s: %w", op.Path, err)
		}
	}
	return nil
}

// applyTables keeps production's version of the tables, restored once in a
// throwaway database to know it can be, then pushes the copy's.
func (o *Ops) applyTables(ctx context.Context, prod, stg state.Site, plan mergePlan) error {
	if len(plan.Tables) == 0 {
		return nil
	}
	if err := o.pushable(ctx, prod, stg, plan.Tables); err != nil {
		return err
	}
	kept := filepath.Join(o.mergeDir(prod.ID, plan.Merge), savedTables)
	if _, err := os.Lstat(kept); errors.Is(err, fs.ErrNotExist) {
		have, err := o.DB.TableNames(ctx, prod.Config.Database.Name)
		if err != nil {
			return fmt.Errorf("list production's tables: %w", err)
		}
		var present []string
		plan.Absent = nil
		for _, t := range plan.Tables {
			if slices.Contains(have, t) {
				present = append(present, t)
			} else {
				plan.Absent = append(plan.Absent, t)
			}
		}
		if err := o.writePlan(plan); err != nil {
			return err
		}
		tmp := kept + ".new"
		defer os.Remove(tmp)
		if len(present) == 0 {
			// Nothing to keep: undoing drops them all.
			if err := os.WriteFile(tmp, nil, 0o600); err != nil {
				return err
			}
		} else {
			if err := o.DB.DumpFile(ctx, prod.Config.Database.Name, tmp, present...); err != nil {
				return fmt.Errorf("keep production's tables: %w", err)
			}
			if _, err := o.DB.VerifyDump(ctx, tmp, false, len(present)); err != nil {
				return fmt.Errorf("test what is kept of production's tables: %w", err)
			}
		}
		// Named so only once whole: a repeat after this does not keep the
		// copy's rows as if they were production's.
		if err := os.Rename(tmp, kept); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	// What the next comparison starts from is read here: by the end of the
	// merge a visitor may have written a row, which is production's change.
	plan.Pushed = map[string]tableBase{}
	for _, t := range plan.Tables {
		sum, err := o.checksum(ctx, stg.Config.Database.Name, t)
		if err != nil {
			return err
		}
		plan.Pushed[t] = tableBase{Copy: sum}
	}
	if err := o.pushTables(ctx, prod, stg, plan.Tables); err != nil {
		return err
	}
	for _, t := range plan.Tables {
		sum, err := o.checksum(ctx, prod.Config.Database.Name, t)
		if err != nil {
			return err
		}
		plan.Pushed[t] = tableBase{Copy: plan.Pushed[t].Copy, Production: sum}
	}
	return o.writePlan(plan)
}

// Undo puts production back as it was before a merge: its uploads and
// tables at once, its code in release p.ReleaseID, for the panel to
// promote (or not at all, when the panel goes back to the old release).
// What production changed of the merged files since is not lost: a person's
// undo is refused, and the merge's own way back (Checked) leaves it.
func (o *Ops) Undo(ctx context.Context, p rpc.StagingUndoParams) (rpc.StagingMergeResult, error) {
	var res rpc.StagingMergeResult
	prod := p.Production
	plan, err := o.plan(prod, state.Site{}, p.Merge)
	if err != nil {
		return res, err
	}
	pr, err := o.Open(prod)
	if err != nil {
		return res, err
	}
	defer pr.Close()
	live, err := release.Live(pr)
	if err != nil {
		return res, err
	}
	s := &side{r: pr, live: live, files: map[string]node{}, full: true}
	// A file can be the merge's or, after an undo that stopped half way, the
	// one from before.
	back := map[string]bool{}
	for _, op := range plan.Ops {
		switch s.holds(op) {
		case merged:
			back[op.Path] = true
		case other:
			if !p.Checked {
				return res, &agentrpc.Error{Code: agentrpc.CodeConflict, Key: "staging.undoChanged", Args: []string{op.Path},
					Message: "production changed " + op.Path + " after the merge: undoing it would lose that change"}
			}
		}
	}
	dir := o.mergeDir(prod.ID, plan.Merge)
	saved, err := sitefs.Open(filepath.Join(dir, savedFiles), recordsOwner())
	if err != nil {
		return res, err
	}
	defer saved.Close()
	for _, op := range plan.Ops {
		if isMedia(op.Path) {
			res.Media++
		} else {
			res.Files++
		}
	}
	// The release first: it can fail with production as it is.
	if p.ReleaseID != "" && res.Files > 0 {
		if res.Release, err = o.buildWith(ctx, prod, p.ReleaseID, plan.Ops, func(op mergeOp) (*sitefs.Root, bool) { return saved, op.Had }); err != nil {
			return res, err
		}
	}
	if err := clearTemps(pr, plan.Ops); err != nil {
		return res, err
	}
	for _, op := range plan.Ops {
		if !isMedia(op.Path) || !back[op.Path] {
			continue
		}
		if op.Had {
			err = put(saved, op.Path, pr, upload(op.Path))
		} else {
			err = drop(pr, upload(op.Path), sharedUploads)
		}
		if err != nil {
			return res, fmt.Errorf("put %s back: %w", op.Path, err)
		}
	}
	return res, o.undoTables(ctx, prod, plan, filepath.Join(dir, savedTables))
}

// undoTables imports production's own version of the tables again and drops
// those it did not have. A merge that never reached them kept none.
func (o *Ops) undoTables(ctx context.Context, prod state.Site, plan mergePlan, kept string) error {
	if len(plan.Tables) == 0 {
		return nil
	}
	if _, err := os.Lstat(kept); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	name := prod.Config.Database.Name
	tx, err := o.DB.Replace(ctx, name, kept, db.Over)
	if err != nil {
		return fmt.Errorf("put production's tables back: %w", err)
	}
	for _, t := range plan.Absent {
		if err := o.tableName(name, t); err != nil {
			return tx.Rollback(err)
		}
		if err := o.DB.MariaDB.Exec(ctx, "DROP TABLE IF EXISTS `"+name+"`.`"+t+"`"); err != nil {
			return tx.Rollback(fmt.Errorf("drop the table %s: %w", t, err))
		}
	}
	tx.Commit()
	o.refresh(ctx, prod)
	return nil
}

// refresh makes a change of tables or files visible; the change stands
// when it fails.
func (o *Ops) refresh(ctx context.Context, s state.Site) {
	if o.Refresh == nil {
		return
	}
	if err := o.Refresh(ctx, s); err != nil {
		o.log().Warn("the change is in; refreshing the site's caches failed", "site", s.Domain, "err", err)
	}
}

// Settle records how a merge ended. Merged: the copy and production now
// match in what was merged, and what older merges of this production kept
// goes, since only the newest can be undone. Undone: they match in what
// they matched before it. Dropped: production never changed.
func (o *Ops) Settle(ctx context.Context, p rpc.StagingMergeParams) (agentrpc.None, error) {
	var none agentrpc.None
	prod, stg := p.Production, p.Staging
	if err := pair(prod, stg); err != nil {
		return none, err
	}
	if o.Records == "" {
		return none, errNoRecords
	}
	unlock, err := o.lockPair(prod, stg)
	if err != nil {
		return none, err
	}
	defer unlock()
	dir := o.mergeDir(prod.ID, p.Merge)
	before := filepath.Join(dir, "baseline.gz")
	switch p.Outcome {
	case "dropped":
		return none, os.RemoveAll(dir)
	case "undone":
		cur, err := readBaseline(o.baselinePath(stg.ID))
		if err == nil && cur != nil && cur.By == p.Merge {
			if old, err := readBaseline(before); err == nil && old != nil {
				if err := old.write(o.baselinePath(stg.ID)); err != nil {
					return none, err
				}
			}
		}
		return none, os.RemoveAll(dir)
	case "merged":
	default:
		return none, agentrpc.Invalid("unknown outcome %q of a merge", p.Outcome)
	}
	plan, err := o.plan(prod, stg, p.Merge)
	if err != nil {
		return none, err
	}
	base, err := readBaseline(o.baselinePath(stg.ID))
	if err != nil {
		return none, err
	}
	// A copy with no baseline gets none from a merge: it covers only part.
	if base != nil && base.By != p.Merge {
		if err := base.write(before); err != nil {
			return none, err
		}
		for _, op := range plan.Ops {
			if op.Put {
				base.Files[op.Path] = op.After
			} else {
				delete(base.Files, op.Path)
			}
		}
		for id, v := range plan.Versions {
			if v == "" {
				delete(base.Versions, id)
			} else {
				base.Versions[id] = v
			}
		}
		for t, sums := range plan.Pushed {
			base.Tables[t] = sums
		}
		base.By = p.Merge
		if err := base.write(o.baselinePath(stg.ID)); err != nil {
			return none, err
		}
	}
	older, _ := filepath.Glob(filepath.Join(o.dir(prod.ID), "merge-*"))
	for _, d := range older {
		if path.Clean(d) != path.Clean(dir) {
			if err := os.RemoveAll(d); err != nil {
				o.log().Warn("removing what an older merge kept failed", "site", prod.Domain, "err", err)
			}
		}
	}
	return none, nil
}
