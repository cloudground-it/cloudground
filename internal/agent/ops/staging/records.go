package staging

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// What the agent keeps between a copy's clone and its merges (SPEC §7), in
// root's own directory: an operator who can edit a site's files cannot edit
// what a merge or its undoing will do as root.

// baseline is what a copy and production had when they last matched: every
// file, the components' versions, and a checksum of every table on each
// side (the copy's rows carry its own addresses, so they differ from the
// start).
type baseline struct {
	At       time.Time            `json:"at"`
	TablesAt time.Time            `json:"tables_at"`
	By       int64                `json:"by,omitempty"` // the merge that wrote it, 0 for a clone or an update
	Files    map[string]node      `json:"files"`
	Versions map[string]string    `json:"versions"`
	Tables   map[string]tableBase `json:"tables"`
}

// tableBase is a table's checksum on each side; "" for a side without it.
type tableBase struct {
	Copy       string `json:"copy"`
	Production string `json:"production"`
}

// recordsLimit bounds a record read back.
const recordsLimit = 512 << 20

func (o *Ops) dir(siteID int64) string {
	return filepath.Join(o.Records, strconv.FormatInt(siteID, 10))
}

func (o *Ops) baselinePath(copyID int64) string { return filepath.Join(o.dir(copyID), "baseline.gz") }

// mergeDir is where merge n of production keeps what it replaced.
func (o *Ops) mergeDir(productionID, n int64) string {
	return filepath.Join(o.dir(productionID), "merge-"+strconv.FormatInt(n, 10))
}

// readBaseline is the copy's baseline, or nil when there is none: a copy
// made before they were kept.
func readBaseline(file string) (*baseline, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("read what the copy matched: %w", err)
	}
	var b baseline
	if err := json.NewDecoder(io.LimitReader(z, recordsLimit)).Decode(&b); err != nil {
		return nil, fmt.Errorf("read what the copy matched: %w", err)
	}
	if b.Files == nil {
		b.Files = map[string]node{}
	}
	if b.Versions == nil {
		b.Versions = map[string]string{}
	}
	if b.Tables == nil {
		b.Tables = map[string]tableBase{}
	}
	return &b, nil
}

func (b *baseline) write(file string) error {
	return writeRecord(file, func(w io.Writer) error {
		z := gzip.NewWriter(w)
		if err := json.NewEncoder(z).Encode(b); err != nil {
			return err
		}
		return z.Close()
	})
}

// writeRecord replaces file in one rename, readable by root alone.
func writeRecord(file string, fill func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = fill(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

// mergeOp is one file a merge changes in production.
type mergeOp struct {
	Path string `json:"path"`
	// Put: the copy's file goes in, as After. Otherwise production's goes.
	Put   bool `json:"put"`
	After node `json:"after"`
	// Had: production had the file, as Before, kept under files/ in the
	// merge's folder.
	Had    bool `json:"had"`
	Before node `json:"before"`
}

// mergePlan is what one merge does, settled when it was prepared; the steps
// after it, and its undoing, follow it and nothing else.
type mergePlan struct {
	Merge      int64             `json:"merge"`
	Production int64             `json:"production"`
	Copy       int64             `json:"copy"`
	Ops        []mergeOp         `json:"ops"`
	Versions   map[string]string `json:"versions"` // of the components taken whole ("" removed)
	Tables     []string          `json:"tables"`
	// Absent are the tables production did not have: undoing drops them.
	Absent []string `json:"absent"`
	// Pushed are the merged tables' checksums from when they went in.
	Pushed map[string]tableBase `json:"pushed,omitempty"`
}

func (o *Ops) readPlan(productionID, n int64) (mergePlan, error) {
	var p mergePlan
	b, err := os.ReadFile(filepath.Join(o.mergeDir(productionID, n), "plan.json"))
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("read the merge's plan: %w", err)
	}
	if p.Merge != n || p.Production != productionID {
		return p, errors.New("the merge's plan is another merge's")
	}
	return p, nil
}

func (o *Ops) writePlan(p mergePlan) error {
	return writeRecord(filepath.Join(o.mergeDir(p.Production, p.Merge), "plan.json"), func(w io.Writer) error {
		return json.NewEncoder(w).Encode(p)
	})
}
