package rpc

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/cloudground-it/cloudground/internal/state"
)

// StagingParams names a production site and its staging copy. CreateStaging
// clones the first into the second, with the staging copy's own database
// password and connector token; StagingDiff and StagingTables only read.
type StagingParams struct {
	Production     state.Site `json:"production"`
	Staging        state.Site `json:"staging"`
	DBPassword     string     `json:"db_password"`
	ConnectorToken string     `json:"connector_token"`
}

// Sites lists production, then staging.
func (p *StagingParams) Sites() []*state.Site { return []*state.Site{&p.Production, &p.Staging} }

// StagingDiffResult is how staging's live release differs from
// production's, as paths relative to the release root.
type StagingDiffResult struct {
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Modified []string `json:"modified"`
	// Scanned counts the files compared; Truncated says the comparison
	// stopped at its limit.
	Scanned   int  `json:"scanned"`
	Truncated bool `json:"truncated,omitempty"`
}

// StagingTablesResult lists the staging database's tables, each with the
// push policy's verdict.
type StagingTablesResult struct {
	Database string         `json:"database"`
	Tables   []StagingTable `json:"tables"`
}

// StagingTable is one table of the staging database. A Protected table is
// never pushed over production, for the Reason given.
type StagingTable struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	Reason    string `json:"reason,omitempty"`
}

// SyncStagingDBParams pushes the named tables of staging's database over
// production's.
type SyncStagingDBParams struct {
	Production state.Site `json:"production"`
	Staging    state.Site `json:"staging"`
	Tables     []string   `json:"tables"`
}

// Sites lists production, then staging.
func (p *SyncStagingDBParams) Sites() []*state.Site {
	return []*state.Site{&p.Production, &p.Staging}
}

// StagingFile is one file that differs, by what happened to it on each
// side since the copy last matched production ("" when nothing did).
type StagingFile struct {
	Path       string `json:"path"`
	Copy       string `json:"copy,omitempty"`
	Production string `json:"production,omitempty"`
}

// StagingVersions are a component's versions, as its own files state them.
type StagingVersions struct {
	Base       string `json:"base,omitempty"`
	Copy       string `json:"copy,omitempty"`
	Production string `json:"production,omitempty"`
}

// StagingItem is one thing a merge can take: WordPress, a plugin, a theme,
// a folder of uploads, or a folder of the site.
type StagingItem struct {
	ID    string `json:"id"`
	Group string `json:"group"` // core, plugins, themes, media or files
	Name  string `json:"name"`
	// Side is where it changed: copy, production or both.
	Side       string           `json:"side"`
	Copy       string           `json:"copy,omitempty"`
	Production string           `json:"production,omitempty"`
	Versions   *StagingVersions `json:"versions,omitempty"`
	// Files lists the first of them; FilesTotal counts them all.
	Files      []StagingFile `json:"files"`
	FilesTotal int           `json:"files_total"`
	Bytes      int64         `json:"bytes,omitempty"`
	// Whole: merged all together, never file by file.
	Whole bool `json:"whole"`
	// Digest names this exact set of changes: a merge asks for the item
	// with it, and is refused when either side changed since.
	Digest string `json:"digest"`
}

// StagingCompareTable is one table of the staging database next to
// production's.
type StagingCompareTable struct {
	Name           string `json:"name"`
	Group          string `json:"group"` // content, settings or other
	Side           string `json:"side,omitempty"`
	RowsCopy       int64  `json:"rows_copy"`
	RowsProduction int64  `json:"rows_production"`
	Protected      bool   `json:"protected"`
	Reason         string `json:"reason,omitempty"`
}

// StagingCompareResult is a staging copy next to its production site. BaseAt
// is when they last matched ("" for a copy with no record of it: then every
// difference is on both sides); TablesAt the same for the database.
type StagingCompareResult struct {
	At        string                `json:"at"`
	BaseAt    string                `json:"baseline_at,omitempty"`
	TablesAt  string                `json:"tables_at,omitempty"`
	Items     []StagingItem         `json:"items"`
	Tables    []StagingCompareTable `json:"tables"`
	Truncated bool                  `json:"truncated,omitempty"`
}

// StagingPick is an item of a comparison a merge takes, but for the files
// in Leave.
type StagingPick struct {
	ID     string   `json:"id"`
	Digest string   `json:"digest"`
	Leave  []string `json:"leave,omitempty"`
}

// The bounds of one merge. They stop a malformed request, not a big site: a
// WordPress with a few plugins has over 60 tables. MaxStagingTables bounds a
// database push too.
const (
	MaxStagingPicks  = 500
	MaxStagingLeaves = 5000
	MaxStagingTables = 1000
)

var stagingTableRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// StagingMergeParams asks for one step of the merge numbered Merge: what
// PrepareStagingMerge saves and builds, then what ApplyStagingMerge puts in
// production (Part: media or database), then how it ended (Outcome: merged,
// undone or dropped).
type StagingMergeParams struct {
	Production state.Site    `json:"production"`
	Staging    state.Site    `json:"staging"`
	Merge      int64         `json:"merge"`
	ReleaseID  string        `json:"release_id,omitempty"`
	Items      []StagingPick `json:"items,omitempty"`
	Tables     []string      `json:"tables,omitempty"`
	Part       string        `json:"part,omitempty"`
	Outcome    string        `json:"outcome,omitempty"`
}

// Sites lists production, then staging.
func (p *StagingMergeParams) Sites() []*state.Site {
	return []*state.Site{&p.Production, &p.Staging}
}

// Validate bounds the lists and refuses a table no push could name.
func (p *StagingMergeParams) Validate() error {
	if p.Merge <= 0 {
		return errors.New("the merge has no number")
	}
	if len(p.Items) > MaxStagingPicks {
		return fmt.Errorf("select at most %d items", MaxStagingPicks)
	}
	left := 0
	for _, it := range p.Items {
		left += len(it.Leave)
	}
	if left > MaxStagingLeaves {
		return fmt.Errorf("leave out at most %d files", MaxStagingLeaves)
	}
	if len(p.Tables) > MaxStagingTables {
		return fmt.Errorf("select at most %d database tables", MaxStagingTables)
	}
	seen := map[string]bool{}
	for _, t := range p.Tables {
		if !stagingTableRe.MatchString(t) || seen[t] {
			return fmt.Errorf("invalid or duplicate table %q", t)
		}
		seen[t] = true
	}
	return nil
}

// StagingMergeResult is what a merge's preparation, or its undoing, made:
// the release holding the code (nil when no code changes), and how many
// files of code and media it covers.
type StagingMergeResult struct {
	Release *DeployResult `json:"release,omitempty"`
	Files   int           `json:"files"`
	Media   int           `json:"media"`
}

// StagingUndoParams puts production back as it was before a merge. Where
// production changed one of the merge's files since, a person's undo
// (Checked false) is refused, and the merge's own way back (Checked) leaves
// that file. ReleaseID builds the release with the
// code as it was; empty leaves the code to the caller.
type StagingUndoParams struct {
	Production state.Site `json:"production"`
	Merge      int64      `json:"merge"`
	ReleaseID  string     `json:"release_id,omitempty"`
	Checked    bool       `json:"checked,omitempty"`
}

// Sites lists the production site.
func (p *StagingUndoParams) Sites() []*state.Site { return []*state.Site{&p.Production} }

// StagingUpdateParams brings production's state into a staging copy: only
// what the copy did not change (Mode keep), or everything (fresh).
type StagingUpdateParams struct {
	Production state.Site `json:"production"`
	Staging    state.Site `json:"staging"`
	Mode       string     `json:"mode"`
	Database   bool       `json:"database"`
}

// Sites lists production, then staging.
func (p *StagingUpdateParams) Sites() []*state.Site {
	return []*state.Site{&p.Production, &p.Staging}
}

// Validate refuses an unknown mode.
func (p *StagingUpdateParams) Validate() error {
	if p.Mode != "keep" && p.Mode != "fresh" {
		return errors.New("the mode must be keep or fresh")
	}
	return nil
}

// StagingUpdateResult counts what an update brought into the copy.
type StagingUpdateResult struct {
	Files  int `json:"files"`
	Tables int `json:"tables"`
}
