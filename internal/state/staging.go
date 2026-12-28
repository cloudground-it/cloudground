package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cloudground-it/cloudground/internal/api/events"
)

// Staging copies and the merges made from them (internal/api SPEC.md §3.7,
// #259). A copy is a site; what is here is what only a copy has.

// StagingChanges is what the last comparison of a copy counted.
type StagingChanges struct {
	At         time.Time `json:"at"`
	Copy       int       `json:"copy"`
	Production int       `json:"production"`
	Both       int       `json:"both"`
}

// StagingCopy is a copy's name, when it last matched production, and what
// has changed since (nil before the first comparison).
type StagingCopy struct {
	SiteID   int64
	Name     string
	SyncedAt time.Time
	Changes  *StagingChanges
}

// DefaultCopyName names a copy with no record of its own: made by a route
// from when a site had one, or brought by a restore.
const DefaultCopyName = "Staging"

// StagingCopyOf reads what is recorded about the copy, or what a copy with
// no record has.
func (s *Store) StagingCopyOf(copy Site) (StagingCopy, error) {
	c := StagingCopy{SiteID: copy.ID, Name: DefaultCopyName, SyncedAt: copy.CreatedAt}
	var synced, changes string
	err := s.db.QueryRow(`SELECT name, synced_at, changes FROM staging_copies WHERE site_id = ?`, copy.ID).Scan(&c.Name, &synced, &changes)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.SyncedAt = parseTime(synced)
	if changes != "" {
		c.Changes = &StagingChanges{}
		if err := json.Unmarshal([]byte(changes), c.Changes); err != nil {
			return c, fmt.Errorf("the changes of staging copy %d: %w", copy.ID, err)
		}
	}
	return c, nil
}

// SaveStagingCopy records c, in place of what was recorded.
func (s *Store) SaveStagingCopy(productionID int64, c StagingCopy) error {
	changes := ""
	if c.Changes != nil {
		b, err := json.Marshal(c.Changes)
		if err != nil {
			return err
		}
		changes = string(b)
	}
	if _, err := s.db.Exec(`INSERT INTO staging_copies (site_id, name, synced_at, changes) VALUES (?, ?, ?, ?)
		ON CONFLICT (site_id) DO UPDATE SET name = excluded.name, synced_at = excluded.synced_at, changes = excluded.changes`,
		c.SiteID, c.Name, c.SyncedAt.UTC().Format(time.RFC3339Nano), changes); err != nil {
		return err
	}
	s.publish(events.StagingChanged, productionID, map[string]any{"copy_id": c.SiteID})
	return nil
}

// MergeStatus is how a merge stands.
type MergeStatus string

const (
	MergeRunning MergeStatus = "running"
	MergeDone    MergeStatus = "done"
	MergeBlocked MergeStatus = "blocked" // Performance Guard stopped it; production never changed
	MergeFailed  MergeStatus = "failed"
	MergeUndoing MergeStatus = "undoing"
	MergeUndone  MergeStatus = "undone"
)

// MergeStage is the step a merge is at.
type MergeStage string

const (
	StageMeasure  MergeStage = "measure"
	StageSave     MergeStage = "save"
	StageFiles    MergeStage = "files"
	StageMedia    MergeStage = "media"
	StageDatabase MergeStage = "database"
	StageVerify   MergeStage = "verify"
)

// MergeItem is one thing a merge takes, as it was chosen.
type MergeItem struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Digest string   `json:"digest"`
	Leave  []string `json:"leave,omitempty"`
}

// MergePlan is what was asked for, and never changes.
type MergePlan struct {
	Items  []MergeItem `json:"items"`
	Tables []string    `json:"tables"`
	Paths  []string    `json:"paths"`
	Force  bool        `json:"force,omitempty"`
	// Slower: a copy that is only slower or heavier does not stop it.
	Slower bool         `json:"slower,omitempty"`
	Stages []MergeStage `json:"stages"`
}

// StagingMerge is one merge of a copy into its production site.
type StagingMerge struct {
	ID           int64
	SiteID       int64 // production
	CopyID       int64
	CopyName     string
	Actor        string
	Status       MergeStatus
	Stage        MergeStage
	Plan         MergePlan
	Media        int
	DeploymentID int64
	// UndoDeploymentID is the release an undo builds, apart: which of the two
	// is live decides what is in production.
	UndoDeploymentID int64
	GuardJSON        string
	// Error is why it failed, in English; ErrorKey and ErrorArgs, when it
	// has them, name it in the API's catalogue.
	Error     string
	ErrorKey  string
	ErrorArgs []string
	// Restored is false for a failed merge that could not put production
	// back.
	Restored bool
	// Kept: the agent still has what it replaced, so it can be undone.
	Kept      bool
	CreatedAt time.Time
	EndedAt   time.Time
}

const mergeCols = `id, site_id, copy_id, copy_name, actor, status, stage, plan, media, deployment_id, undo_deployment_id, guard, error, error_key, error_args, restored, kept, created_at, ended_at`

func scanMerge(row scanner) (StagingMerge, error) {
	var m StagingMerge
	var plan, args, created, ended string
	err := row.Scan(&m.ID, &m.SiteID, &m.CopyID, &m.CopyName, &m.Actor, &m.Status, &m.Stage, &plan, &m.Media, &m.DeploymentID, &m.UndoDeploymentID,
		&m.GuardJSON, &m.Error, &m.ErrorKey, &args, &m.Restored, &m.Kept, &created, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.CreatedAt, m.EndedAt = parseTime(created), parseTime(ended)
	if err := json.Unmarshal([]byte(plan), &m.Plan); err != nil {
		return m, fmt.Errorf("the plan of merge %d: %w", m.ID, err)
	}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &m.ErrorArgs); err != nil {
			return m, fmt.Errorf("the error of merge %d: %w", m.ID, err)
		}
	}
	return m, nil
}

// SetError records why the merge failed (nil: it did not).
func (m *StagingMerge) SetError(err error) {
	m.Error, m.ErrorKey, m.ErrorArgs = "", "", nil
	if err != nil {
		m.Error = err.Error()
		m.ErrorKey, m.ErrorArgs = ErrorKeyOf(err)
	}
}

// CreateStagingMerge records a merge about to run.
func (s *Store) CreateStagingMerge(m StagingMerge) (StagingMerge, error) {
	plan, err := json.Marshal(m.Plan)
	if err != nil {
		return m, err
	}
	res, err := s.db.Exec(`INSERT INTO staging_merges (site_id, copy_id, copy_name, actor, status, stage, plan, created_at) VALUES (?, ?, ?, ?, 'running', ?, ?, ?)`,
		m.SiteID, m.CopyID, m.CopyName, m.Actor, m.Stage, string(plan), now())
	if err != nil {
		return m, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return m, err
	}
	s.publish(events.StagingChanged, m.SiteID, map[string]any{"copy_id": m.CopyID, "merge_id": id})
	return s.StagingMerge(id)
}

// StagingMerge reads one merge.
func (s *Store) StagingMerge(id int64) (StagingMerge, error) {
	return scanMerge(s.db.QueryRow(`SELECT `+mergeCols+` FROM staging_merges WHERE id = ?`, id))
}

// StagingMerges reads the newest merges of a copy.
func (s *Store) StagingMerges(copyID int64, limit int) ([]StagingMerge, error) {
	return s.merges(`copy_id = ? ORDER BY id DESC LIMIT ?`, copyID, limit)
}

// KeptStagingMerges reads the merges whose replaced files the agent keeps,
// of every site, newest first.
func (s *Store) KeptStagingMerges() ([]StagingMerge, error) {
	return s.merges(`kept = 1 ORDER BY id DESC`)
}

func (s *Store) merges(where string, args ...any) ([]StagingMerge, error) {
	rows, err := s.db.Query(`SELECT `+mergeCols+` FROM staging_merges WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StagingMerge{}
	for rows.Next() {
		m, err := scanMerge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MutateStagingMerge changes how a merge stands, in one transaction: fn
// gets it as it is now; its error leaves it so.
func (s *Store) MutateStagingMerge(id int64, fn func(*StagingMerge) error) (StagingMerge, error) {
	var m StagingMerge
	err := s.writeTx(func(conn *sql.Conn, ctx context.Context) error {
		var err error
		if m, err = scanMerge(conn.QueryRowContext(ctx, `SELECT `+mergeCols+` FROM staging_merges WHERE id = ?`, id)); err != nil {
			return err
		}
		if err := fn(&m); err != nil {
			return err
		}
		ended := ""
		if !m.EndedAt.IsZero() {
			ended = m.EndedAt.UTC().Format(time.RFC3339Nano)
		}
		args := ""
		if len(m.ErrorArgs) > 0 {
			b, err := json.Marshal(m.ErrorArgs)
			if err != nil {
				return err
			}
			args = string(b)
		}
		if _, err := conn.ExecContext(ctx, `UPDATE staging_merges SET status = ?, stage = ?, media = ?, deployment_id = ?, undo_deployment_id = ?, guard = ?, error = ?, error_key = ?, error_args = ?, restored = ?, kept = ?, ended_at = ? WHERE id = ?`,
			m.Status, m.Stage, m.Media, m.DeploymentID, m.UndoDeploymentID, m.GuardJSON, m.Error, m.ErrorKey, args, m.Restored, m.Kept, ended, id); err != nil {
			return err
		}
		if m.Kept {
			// The agent keeps the newest merge's alone (ops/staging SPEC §9).
			_, err = conn.ExecContext(ctx, `UPDATE staging_merges SET kept = 0 WHERE site_id = ? AND id < ?`, m.SiteID, id)
		}
		return err
	})
	if err != nil {
		return m, err
	}
	s.publish(events.StagingChanged, m.SiteID, map[string]any{"copy_id": m.CopyID, "merge_id": id, "status": m.Status, "stage": m.Stage})
	return m, nil
}

// UnfinishedStagingMerges reads the merges and undos at work, or that a job
// left so.
func (s *Store) UnfinishedStagingMerges() ([]StagingMerge, error) {
	return s.merges(`status IN ('running', 'undoing') ORDER BY id`)
}

// NewestStagingMerge is the number of the last merge into production that
// went in and was not undone (0: none).
func (s *Store) NewestStagingMerge(productionID int64) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM staging_merges WHERE site_id = ? AND status = 'done'`, productionID).Scan(&id)
	return id, err
}

// MergeOwnsDeployment reports whether a merge still at work made the
// deployment: its job settles it, not the reconcile.
func (s *Store) MergeOwnsDeployment(deploymentID int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM staging_merges WHERE ? IN (deployment_id, undo_deployment_id) AND status IN ('running', 'undoing')`, deploymentID).Scan(&n)
	return n > 0, err
}
