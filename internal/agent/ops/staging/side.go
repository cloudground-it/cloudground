package staging

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"sync"

	"github.com/cloudground-it/cloudground/internal/agent/ops/release"
	"github.com/cloudground-it/cloudground/internal/agent/sitefs"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
)

// A comparison's bounds (SPEC §8): the code of the largest sites, and years
// of uploads. Past them the result says it is cut.
const maxMedia = 150000

// node is one regular file: its size, its modification time in nanoseconds
// and, once it was needed, its SHA-256 ("" when it was not, or cannot be).
type node struct {
	Size  int64  `json:"s"`
	MTime int64  `json:"m"`
	Sum   string `json:"h,omitempty"`
}

// side is one site's files as a merge sees them: those of its live release
// and its uploads, which every release links to, under one set of names
// (wp-content/uploads/… for the uploads).
type side struct {
	r     *sitefs.Root
	live  string
	files map[string]node
	// full: the walk stopped at its bound, so a missing name proves nothing.
	// cut: it did among the code, so not even a plugin's list is whole.
	full, cut bool
	temps     []string // left by a put that never ended
}

// generated are the folders and files a site writes by itself, never part
// of a comparison: caches, logs, updates in progress, and the stylesheets
// Elementor makes from the database.
var generated = map[string]bool{
	"wp-content/cache":                                true,
	"wp-content/upgrade":                              true,
	"wp-content/upgrade-temp-backup":                  true,
	"wp-content/debug.log":                            true,
	"wp-content/mu-plugins/cloudground-connector.php": true,
	uploadsDir + "/cache":                             true,
	uploadsDir + "/wc-logs":                           true,
	uploadsDir + "/elementor/css":                     true,
}

// look reads the names, sizes and times of r's files.
func look(r *sitefs.Root) (*side, error) {
	live, err := release.Live(r)
	if err != nil {
		return nil, err
	}
	s := &side{r: r, live: live, files: map[string]node{}}
	if err := s.walk(live, "", maxWalked); err != nil {
		return nil, err
	}
	if fi, err := r.Lstat(sharedUploads); err == nil && fi.IsDir() {
		if err := s.walk(sharedUploads, uploadsDir+"/", maxMedia); err != nil {
			return nil, err
		}
	}
	// The ready-made .gz of an asset follows it (ops/release SPEC §4).
	for name := range s.files {
		if base, ok := release.Precompressed(name); ok {
			if _, ok := s.files[base]; ok {
				delete(s.files, name)
			}
		}
	}
	return s, nil
}

// walk adds the regular files under rel, named with prefix, up to bound.
func (s *side) walk(rel, prefix string, bound int) error {
	n := 0
	return s.r.Walk(rel, func(p string, fi fs.FileInfo) error {
		name := prefix + strings.TrimPrefix(p, rel+"/")
		if generated[name] || fi.IsDir() && (fi.Name() == ".git" || prefix == "" && name == uploadsDir) {
			if fi.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// wp-config.php is a link to the site's own (ops/release SPEC §1).
		// Where something made a file of it, it still holds that site's
		// database and keys: never the other's.
		if !fi.Mode().IsRegular() || prefix == "" && name == "wp-config.php" {
			return nil
		}
		if path.Base(name) == mergeTemp {
			s.temps = append(s.temps, name)
			return nil
		}
		if n == bound {
			s.full, s.cut = true, s.cut || prefix == ""
			return fs.SkipAll
		}
		n++
		s.files[name] = node{Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
		return nil
	})
}

// isMedia reports whether name is one of the uploads.
func isMedia(name string) bool { return strings.HasPrefix(name, uploadsDir+"/") }

// rel is where name is, from the site's root.
func (s *side) rel(name string) string {
	if isMedia(name) {
		return sharedUploads + strings.TrimPrefix(name, uploadsDir)
	}
	return s.live + "/" + name
}

// get is the file name, asked of the disk when the walk was cut.
func (s *side) get(name string) (node, bool) {
	n, ok := s.files[name]
	if ok || !s.full {
		return n, ok
	}
	fi, err := s.r.Lstat(s.rel(name))
	if err != nil || !fi.Mode().IsRegular() {
		return node{}, false
	}
	return node{Size: fi.Size(), MTime: fi.ModTime().UnixNano()}, true
}

// sum is the SHA-256 of name, "" for an upload, a file over maxHashed or
// one that cannot be read. Uploads are told apart by size and time alone:
// reading years of them would take longer than anyone waits.
func (s *side) sum(name string) string {
	n, ok := s.get(name)
	if !ok || isMedia(name) || n.Size > maxHashed {
		return ""
	}
	if n.Sum == "" {
		b, ok := digest(&tree{r: s.r, rel: s.live}, name)
		if !ok {
			return ""
		}
		n.Sum = hex.EncodeToString(b)
		s.files[name] = n
	}
	return n.Sum
}

// sumAll fills in every sum, a few files at a time.
func (s *side) sumAll() {
	names := make(chan string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sums := map[string]string{}
	for range max(1, runtime.GOMAXPROCS(0)/2) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range names {
				if b, ok := digest(&tree{r: s.r, rel: s.live}, name); ok {
					mu.Lock()
					sums[name] = hex.EncodeToString(b)
					mu.Unlock()
				}
			}
		}()
	}
	for name, n := range s.files {
		if n.Sum == "" && !isMedia(name) && n.Size <= maxHashed {
			names <- name
		}
	}
	close(names)
	wg.Wait()
	for name, sum := range sums {
		n := s.files[name]
		n.Sum = sum
		s.files[name] = n
	}
}

// was reports whether name still is the file recorded as n.
func (s *side) was(name string, n node) bool {
	cur, ok := s.get(name)
	if !ok || cur.Size != n.Size {
		return false
	}
	return cur.MTime == n.MTime || n.Sum != "" && s.sum(name) == n.Sum
}

// held is which file production has where a merge changed one.
type held int

const (
	other  held = iota // neither: production changed it since
	merged             // the merge's
	before             // its own, from before the merge
)

// holds tells which of op's files s, production, has.
func (s *side) holds(op mergeOp) held {
	_, there := s.get(op.Path)
	switch {
	case there == op.Put && (!there || s.was(op.Path, op.After)):
		return merged
	case there == op.Had && (!there || s.was(op.Path, op.Before)):
		return before
	}
	return other
}

// alike reports whether a and b both have name, with the same content.
func alike(a, b *side, name string) bool {
	x, ok := a.get(name)
	if !ok {
		return false
	}
	y, ok := b.get(name)
	if !ok || x.Size != y.Size {
		return false
	}
	if x.MTime == y.MTime {
		return true
	}
	sum := a.sum(name)
	return sum != "" && sum == b.sum(name)
}

// mergeTemp is where a file is written beside its place before it takes it.
const mergeTemp = ".cg-merge-tmp"

// clearTemps removes what an agent that died in a put left beside the
// uploads of ops, in a folder anyone can read.
func clearTemps(r *sitefs.Root, ops []mergeOp) error {
	seen := map[string]bool{}
	for _, op := range ops {
		dir := path.Dir(op.Path)
		if !isMedia(op.Path) || seen[dir] {
			continue
		}
		seen[dir] = true
		tmp := upload(dir + "/" + mergeTemp)
		if _, err := r.Lstat(tmp); err != nil {
			continue
		}
		if err := drop(r, tmp, sharedUploads); err != nil {
			return err
		}
	}
	return nil
}

// put makes toRel in to a copy of the regular file fromRel, with its time,
// in one rename. Its old .gz goes: it would be served instead. No folder on
// the way may be a link: the site's own could lead into its .ssh, whose keys
// only an administrator gives.
func put(from *sitefs.Root, fromRel string, to *sitefs.Root, toRel string) error {
	dir, err := to.MkdirStrict(path.Dir(toRel), 0o755)
	if err != nil {
		return confined(err)
	}
	defer dir.Close()
	name := path.Base(toRel)
	fi, err := from.Lstat(fromRel)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New(fromRel + " is not a regular file any more")
	}
	if err := dir.RemoveAll(mergeTemp); err != nil {
		return confined(err)
	}
	if err := sitefs.CopyTree(from, fromRel, dir, mergeTemp); err != nil {
		return confined(err)
	}
	if fi, err := dir.Lstat(name); err == nil && fi.IsDir() {
		if err := dir.RemoveAll(name); err != nil {
			return confined(err)
		}
	}
	if err := dir.Rename(mergeTemp, name, 0); err != nil {
		return confined(err)
	}
	return dropGzip(dir, name)
}

// drop removes the file rel and the folders it leaves empty, up to top
// ("" for r itself). As in put, no folder on the way may be a link.
func drop(r *sitefs.Root, rel, top string) error {
	dir, err := r.SubStrict(path.Dir(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return confined(err)
	}
	defer dir.Close()
	if err := dir.RemoveAll(path.Base(rel)); err != nil {
		return confined(err)
	}
	if err := dropGzip(dir, path.Base(rel)); err != nil {
		return err
	}
	for d := path.Dir(rel); d != "." && d != top && (top == "" || strings.HasPrefix(d, top+"/")); d = path.Dir(d) {
		if r.Remove(d) != nil {
			break // not empty
		}
	}
	return nil
}

func dropGzip(r *sitefs.Root, rel string) error {
	if _, ok := release.Precompressed(rel + ".gz"); !ok {
		return nil
	}
	if fi, err := r.Lstat(rel + ".gz"); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	return confined(r.RemoveAll(rel + ".gz"))
}

// confined turns a confinement refusal into an error the panel can show.
func confined(err error) error {
	switch {
	case errors.Is(err, sitefs.ErrEscape):
		return agentrpc.Invalid("path escapes the site root")
	case errors.Is(err, sitefs.ErrSymlink):
		return agentrpc.Invalid("the path is a symlink; refusing to follow it")
	}
	return err
}
