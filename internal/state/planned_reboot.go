package state

import (
	"database/sql"
	"errors"
	"time"
)

// The one reboot of the server planned for later (internal/api/SPEC.md
// §7.7, issue #253).

// RebootState is where a planned reboot stands.
type RebootState string

const (
	RebootPlanned RebootState = "planned" // its time has not come
	RebootWaiting RebootState = "waiting" // its time has come, something holds it off
	RebootAsked   RebootState = "asked"   // the agent has been asked; Detail is the boot that ends
	RebootSkipped RebootState = "skipped" // it did not happen; Reason says why
)

// PlannedReboot is that reboot. Reason and Detail explain a waiting or a
// skipped one.
type PlannedReboot struct {
	At        time.Time
	By        string
	State     RebootState
	Reason    string
	Detail    string
	ChangedAt time.Time // when State was set
}

// PlanReboot plans a reboot for at, in place of the one there was.
func (s *Store) PlanReboot(at time.Time, by string) error {
	_, err := s.db.Exec(`INSERT INTO planned_reboot (id, at, planned_by, state, changed_at) VALUES (1, ?, ?, 'planned', ?)
		ON CONFLICT (id) DO UPDATE SET at = excluded.at, planned_by = excluded.planned_by, state = excluded.state,
			reason = '', detail = '', changed_at = excluded.changed_at`,
		at.UTC().Format(time.RFC3339Nano), by, now())
	return err
}

// PlannedReboot returns the planned reboot; ok is false when there is none.
func (s *Store) PlannedReboot() (p PlannedReboot, ok bool, err error) {
	var at, changed string
	err = s.db.QueryRow(`SELECT at, planned_by, state, reason, detail, changed_at FROM planned_reboot`).
		Scan(&at, &p.By, &p.State, &p.Reason, &p.Detail, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		return PlannedReboot{}, false, nil
	}
	if err != nil {
		return PlannedReboot{}, false, err
	}
	p.At, p.ChangedAt = parseTime(at), parseTime(changed)
	return p, true, nil
}

// SetPlannedReboot moves p to another state and returns it as it is then.
// ok is false, and nothing changes, when p is no longer the planned reboot
// as it was read: someone cancelled it or planned another meanwhile.
func (s *Store) SetPlannedReboot(p PlannedReboot, to RebootState, reason, detail string) (moved PlannedReboot, ok bool, err error) {
	at := now()
	res, err := s.db.Exec(`UPDATE planned_reboot SET state = ?, reason = ?, detail = ?, changed_at = ?
		WHERE at = ? AND state = ? AND changed_at = ?`,
		to, reason, detail, at, p.At.UTC().Format(time.RFC3339Nano), p.State, p.ChangedAt.Format(time.RFC3339Nano))
	if err != nil {
		return p, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return p, false, err
	}
	p.State, p.Reason, p.Detail, p.ChangedAt = to, reason, detail, parseTime(at)
	return p, true, nil
}

// EndPlannedReboot removes p once the server has restarted, unless another
// was planned since p was read.
func (s *Store) EndPlannedReboot(p PlannedReboot) error {
	_, err := s.db.Exec(`DELETE FROM planned_reboot WHERE at = ? AND state = ? AND changed_at = ?`,
		p.At.UTC().Format(time.RFC3339Nano), p.State, p.ChangedAt.Format(time.RFC3339Nano))
	return err
}

// ClearPlannedReboot removes the planned reboot, whatever its state, and
// reports whether there was one.
func (s *Store) ClearPlannedReboot() (bool, error) {
	res, err := s.db.Exec(`DELETE FROM planned_reboot`)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
