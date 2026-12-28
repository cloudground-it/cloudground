package staging

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/cloudground-it/cloudground/internal/agent/ops/db"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// What a file did since the baseline.
const (
	added    = "added"
	modified = "modified"
	removed  = "removed"
)

// Where an item changed.
const (
	onCopy       = "copy"
	onProduction = "production"
	onBoth       = "both"
)

// The answer's bounds: what a person looks through. A merge works on the
// whole of an item, listed or not.
const (
	maxItems     = 400
	maxItemFiles = 200
)

// unit is what a file belongs to, the thing a person merges.
type unit struct {
	id, group, name string
	// dir holds all of it, "" for WordPress itself.
	dir string
	// whole: half of it would not work, so it goes all together.
	whole bool
}

// coreFile matches the files of WordPress at the top of a release.
var coreFile = regexp.MustCompile(`^(index\.php|wp-[a-z0-9-]+\.php|xmlrpc\.php|license\.txt|readme\.html)$`)

// yearMonth matches the folders WordPress files uploads in.
var yearMonth = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}$`)

// unitOf says what the file name belongs to (SPEC §8.1).
func unitOf(name string, wordpress bool) unit {
	parts := strings.Split(name, "/")
	if rest, ok := strings.CutPrefix(name, uploadsDir+"/"); ok {
		sub := ""
		if p := strings.SplitN(rest, "/", 3); len(p) == 3 && yearMonth.MatchString(p[0]+"/"+p[1]) {
			sub = "/" + p[0] + "/" + p[1]
		} else if len(p) > 1 {
			sub = "/" + p[0]
		}
		return unit{id: "media:" + uploadsDir + sub, group: "media", name: "uploads" + sub, dir: uploadsDir + sub}
	}
	folder := func(n int) unit {
		n = min(n, len(parts)-1)
		dir := strings.Join(parts[:n], "/")
		return unit{id: "files:" + dir, group: "files", name: cmp.Or(dir, "."), dir: dir}
	}
	if !wordpress {
		return folder(1)
	}
	switch {
	case parts[0] == "wp-admin" || parts[0] == "wp-includes" || len(parts) == 1 && coreFile.MatchString(name):
		return unit{id: "core", group: "core", name: "WordPress", whole: true}
	case parts[0] != "wp-content":
		return folder(1)
	case len(parts) > 2 && parts[1] == "plugins":
		return unit{id: "plugin:" + parts[2], group: "plugins", name: strings.TrimSuffix(parts[2], ".php"), dir: strings.Join(parts[:3], "/"), whole: true}
	case len(parts) > 3 && parts[1] == "themes":
		return unit{id: "theme:" + parts[2], group: "themes", name: parts[2], dir: strings.Join(parts[:3], "/")}
	}
	return folder(2)
}

// change is one file that is not the same on both sides.
type change struct {
	path string
	// copy and prod are what happened to it on each side, "" for nothing.
	copy, prod string
}

// item is one unit with changes.
type item struct {
	unit
	side       string
	copy, prod string
	changes    []change // by path
}

// comparison is a copy next to production, with what they last matched (nil when
// it was never recorded).
type comparison struct {
	prod, stg *side
	base      *baseline
	wordpress bool
	items     []item
}

// happened is what became of a file recorded as was, or not recorded.
func happened(s *side, name string, was node, recorded bool) string {
	_, now := s.get(name)
	switch {
	case !recorded && now:
		return added
	case recorded && !now:
		return removed
	case recorded && !s.was(name, was):
		return modified
	}
	return ""
}

// compare finds what differs and says on which side it changed (SPEC §8).
func compare(prod, stg *side, base *baseline, wordpress bool) *comparison {
	c := &comparison{prod: prod, stg: stg, base: base, wordpress: wordpress}
	names := map[string]bool{}
	for n := range prod.files {
		names[n] = true
	}
	for n := range stg.files {
		names[n] = true
	}
	if base != nil {
		for n := range base.Files {
			names[n] = true
		}
	}
	units := map[string]unit{}
	byUnit := map[string][]change{}
	for n := range names {
		_, inCopy := stg.get(n)
		_, inProd := prod.get(n)
		if !inCopy && !inProd || inCopy && inProd && alike(stg, prod, n) {
			continue
		}
		ch := change{path: n}
		switch {
		case base != nil:
			was, ok := base.Files[n]
			ch.copy, ch.prod = happened(stg, n, was, ok), happened(prod, n, was, ok)
		case !inProd:
			ch.copy = added
		case !inCopy:
			// Nothing says the copy ever had it: never a removal.
			ch.prod = added
		default:
			ch.copy, ch.prod = modified, modified
		}
		if ch.copy == "" && ch.prod == "" {
			continue
		}
		u := unitOf(n, wordpress)
		units[u.id] = u
		byUnit[u.id] = append(byUnit[u.id], ch)
	}
	for id, changes := range byUnit {
		slices.SortFunc(changes, func(a, b change) int { return strings.Compare(a.path, b.path) })
		c.items = append(c.items, c.split(units[id], changes)...)
	}
	order := map[string]int{"core": 0, "plugins": 1, "themes": 2, "files": 3, "media": 4}
	slices.SortFunc(c.items, func(a, b item) int {
		return cmp.Or(order[a.group]-order[b.group], strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), strings.Compare(a.side, b.side))
	})
	return c
}

// split makes a unit's changes into what a person decides about. Changed on
// both sides, a plugin is one decision. A folder is one only when the same
// file changed on both: files the two sides changed apart do not touch, and
// are an item each.
func (c *comparison) split(u unit, changes []change) []item {
	var ours, theirs []change
	clash := false
	for _, ch := range changes {
		if ch.copy != "" {
			ours = append(ours, ch)
		}
		if ch.prod != "" {
			theirs = append(theirs, ch)
		}
		clash = clash || ch.copy != "" && ch.prod != ""
	}
	of := func(side string, list []change) item {
		it := item{unit: u, side: side, changes: list}
		if side != onProduction {
			it.copy = c.unitChange(c.stg, u, ours)
		}
		if side != onCopy {
			it.prod = c.unitChange(c.prod, u, theirs)
		}
		return it
	}
	switch {
	case c.base == nil && (u.whole || len(ours) > 0), clash, u.whole && len(ours) > 0 && len(theirs) > 0:
		return []item{of(onBoth, changes)}
	case len(ours) > 0 && len(theirs) > 0:
		return []item{of(onCopy, ours), of(onProduction, theirs)}
	case len(ours) > 0:
		return []item{of(onCopy, ours)}
	}
	return []item{of(onProduction, theirs)}
}

// unitChange is what happened to the unit as a whole on one side: added
// when there was none of it, removed when nothing is left.
func (c *comparison) unitChange(s *side, u unit, changes []change) string {
	if c.base != nil && len(changes) == 0 {
		return ""
	}
	if u.dir == "" || u.group == "files" || u.group == "media" {
		return modified
	}
	within := func(name string) bool { return name == u.dir || strings.HasPrefix(name, u.dir+"/") }
	was := false
	if c.base != nil {
		for n := range c.base.Files {
			if within(n) {
				was = true
				break
			}
		}
	} else {
		// Nothing says how it was: it is told by the other side.
		other := c.prod
		if s == c.prod {
			other = c.stg
		}
		for n := range other.files {
			if within(n) {
				was = true
				break
			}
		}
	}
	for n := range s.files {
		if within(n) {
			if was {
				return modified
			}
			return added
		}
	}
	return removed
}

// digest names an item's changes as they are now on both sides.
func (c *comparison) digest(it item) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\n", it.id, it.side)
	for _, ch := range it.changes {
		a, _ := c.stg.get(ch.path)
		b, _ := c.prod.get(ch.path)
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d %d %d %d\n", ch.path, ch.copy, ch.prod, a.Size, a.MTime, b.Size, b.MTime)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// The headers WordPress reads a component's name and version from.
var (
	pluginName  = regexp.MustCompile(`(?mi)^[ \t/*#@]*Plugin Name:(.*)$`)
	themeName   = regexp.MustCompile(`(?mi)^[ \t/*#@]*Theme Name:(.*)$`)
	version     = regexp.MustCompile(`(?mi)^[ \t/*#@]*Version:(.*)$`)
	coreVersion = regexp.MustCompile(`(?m)^\$wp_version\s*=\s*['"]([^'"]+)['"]`)
)

// headerSize is how much of a file WordPress looks for a header in.
const headerSize = 8 << 10

// describe is a component's name and version as s has it, "" for what its
// files do not say.
func (s *side) describe(u unit) (name, ver string) {
	switch u.group {
	case "core":
		if m := coreVersion.FindSubmatch(s.head("wp-includes/version.php")); m != nil {
			return "", tidy(string(m[1]))
		}
	case "themes":
		return header(s.head(u.dir+"/style.css"), themeName)
	case "plugins":
		if _, ok := s.files[u.dir]; ok {
			return header(s.head(u.dir), pluginName)
		}
		var mains []string
		for n := range s.files {
			if path.Dir(n) == u.dir && strings.HasSuffix(n, ".php") {
				mains = append(mains, n)
			}
		}
		slices.Sort(mains)
		for _, n := range mains {
			if name, ver := header(s.head(n), pluginName); name != "" {
				return name, ver
			}
		}
	}
	return "", ""
}

func header(b []byte, name *regexp.Regexp) (string, string) {
	m := name.FindSubmatch(b)
	if m == nil {
		return "", ""
	}
	v := version.FindSubmatch(b)
	if v == nil {
		return tidy(string(m[1])), ""
	}
	return tidy(string(m[1])), tidy(string(v[1]))
}

// tidy makes a header's text fit to show: one line, no comment's end, no
// control character, not endless.
func tidy(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "*/"))
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

func (s *side) head(name string) []byte {
	f, err := s.r.OpenFile(s.rel(name), unix.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, headerSize))
	return b
}

// versions are those of every component of s, for its baseline.
func (s *side) versions(wordpress bool) map[string]string {
	out := map[string]string{}
	if !wordpress {
		return out
	}
	seen := map[string]bool{}
	for n := range s.files {
		u := unitOf(n, true)
		if seen[u.id] || u.group == "files" || u.group == "media" {
			continue
		}
		seen[u.id] = true
		if _, v := s.describe(u); v != "" {
			out[u.id] = v
		}
	}
	return out
}

// view is an item as the API gives it.
func (c *comparison) view(it item) rpc.StagingItem {
	v := rpc.StagingItem{ID: it.id, Group: it.group, Name: it.name, Side: it.side, Copy: it.copy, Production: it.prod,
		Files: []rpc.StagingFile{}, FilesTotal: len(it.changes), Whole: it.whole, Digest: c.digest(it)}
	for _, ch := range it.changes {
		if len(v.Files) < maxItemFiles {
			v.Files = append(v.Files, rpc.StagingFile{Path: ch.path, Copy: ch.copy, Production: ch.prod})
		}
		if it.group == "media" {
			from := c.stg
			if it.side == onProduction {
				from = c.prod
			}
			n, _ := from.get(ch.path)
			v.Bytes += n.Size
		}
	}
	if it.group == "core" || it.group == "plugins" || it.group == "themes" {
		name, ours := c.stg.describe(it.unit)
		prodName, theirs := c.prod.describe(it.unit)
		v.Name = cmp.Or(name, prodName, it.name)
		v.Versions = &rpc.StagingVersions{Copy: ours, Production: theirs}
		if c.base != nil {
			v.Versions.Base = c.base.Versions[it.id]
		}
	}
	return v
}

// look opens both sites and compares them. The caller closes the result.
func (o *Ops) look(prod, stg state.Site) (*comparison, func(), error) {
	pr, err := o.Open(prod)
	if err != nil {
		return nil, nil, err
	}
	sr, err := o.Open(stg)
	if err != nil {
		pr.Close()
		return nil, nil, err
	}
	done := func() { sr.Close(); pr.Close() }
	fail := func(err error) (*comparison, func(), error) {
		done()
		return nil, nil, err
	}
	ps, err := look(pr)
	if err != nil {
		return fail(fmt.Errorf("read production's files: %w", err))
	}
	ss, err := look(sr)
	if err != nil {
		return fail(fmt.Errorf("read the copy's files: %w", err))
	}
	var base *baseline
	if o.Records != "" {
		if base, err = readBaseline(o.baselinePath(stg.ID)); err != nil {
			// As for a copy that has none: every difference is asked about.
			o.log().Warn("the record of what a staging copy matched cannot be read", "site", stg.Domain, "err", err)
			base = nil
		}
	}
	return compare(ps, ss, base, isWordPress(prod)), done, nil
}

// Compare says what differs between a copy and production, and on which
// side each thing changed since they last matched (SPEC §8).
func (o *Ops) Compare(ctx context.Context, p rpc.StagingParams) (rpc.StagingCompareResult, error) {
	res := rpc.StagingCompareResult{At: time.Now().UTC().Format(time.RFC3339), Items: []rpc.StagingItem{}, Tables: []rpc.StagingCompareTable{}}
	if err := pair(p.Production, p.Staging); err != nil {
		return res, err
	}
	c, done, err := o.look(p.Production, p.Staging)
	if err != nil {
		return res, err
	}
	defer done()
	res.Truncated = c.prod.full || c.stg.full
	for _, it := range c.items {
		if len(res.Items) == maxItems {
			res.Truncated = true
			break
		}
		res.Items = append(res.Items, c.view(it))
	}
	if c.base != nil {
		res.BaseAt = c.base.At.UTC().Format(time.RFC3339)
		res.TablesAt = c.base.TablesAt.UTC().Format(time.RFC3339)
	}
	if localDB(p.Production) && localDB(p.Staging) {
		if res.Tables, err = o.compareTables(ctx, p.Production, p.Staging, c.base); err != nil {
			return res, err
		}
	}
	return res, nil
}

// contentTables are the endings of the tables WordPress keeps content in.
var contentTables = []string{"_posts", "_postmeta", "_terms", "_termmeta", "_term_taxonomy", "_term_relationships", "_comments", "_commentmeta", "_links"}

func tableGroup(name string, wordpress bool) string {
	name = strings.ToLower(name)
	switch {
	case !wordpress:
		return "other"
	case strings.HasSuffix(name, "_options"):
		return "settings"
	case slices.ContainsFunc(contentTables, func(s string) bool { return strings.HasSuffix(name, s) }):
		return "content"
	}
	return "other"
}

// compareTables lists the copy's tables with the push policy (§5) and the
// side each changed on. A name no push could take is left out.
func (o *Ops) compareTables(ctx context.Context, prod, stg state.Site, base *baseline) ([]rpc.StagingCompareTable, error) {
	if err := o.checkDatabases(ctx, prod, stg); err != nil {
		return nil, err
	}
	store, err := o.isStore(ctx, prod)
	if err != nil {
		return nil, err
	}
	pdb, sdb := prod.Config.Database.Name, stg.Config.Database.Name
	names, err := o.DB.TableNames(ctx, sdb)
	if err != nil {
		return nil, fmt.Errorf("list the copy's tables: %w", err)
	}
	theirs, err := o.DB.TableNames(ctx, pdb)
	if err != nil {
		return nil, fmt.Errorf("list production's tables: %w", err)
	}
	slices.Sort(names)
	out := []rpc.StagingCompareTable{}
	for _, n := range names {
		if !tableRe.MatchString(n) {
			continue
		}
		t := rpc.StagingCompareTable{Name: n, Group: tableGroup(n, isWordPress(prod))}
		if why := Protected(n, store); why != "" {
			t.Protected, t.Reason = true, why
			out = append(out, t)
			continue
		}
		var now tableBase
		if now.Copy, err = o.checksum(ctx, sdb, n); err != nil {
			return nil, err
		}
		inProd := slices.Contains(theirs, n)
		if inProd {
			if now.Production, err = o.checksum(ctx, pdb, n); err != nil {
				return nil, err
			}
		}
		switch {
		case base == nil && now.Copy == now.Production:
		case base == nil:
			t.Side = onBoth
		default:
			was := base.Tables[n]
			ours, their := now.Copy != was.Copy, now.Production != was.Production
			switch {
			case ours && their:
				t.Side = onBoth
			case ours:
				t.Side = onCopy
			case their:
				t.Side = onProduction
			}
		}
		if t.Side == onCopy || t.Side == onBoth {
			if t.RowsCopy, err = o.rows(ctx, sdb, n); err != nil {
				return nil, err
			}
			if inProd {
				if t.RowsProduction, err = o.rows(ctx, pdb, n); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// noisyOptions are the options WordPress writes by itself all day: a copy
// nobody touched would always look changed.
const noisyOptions = ` WHERE option_name NOT LIKE '\_transient\_%' AND option_name NOT LIKE '\_site\_transient\_%'` +
	` AND option_name NOT IN ('cron', 'rewrite_rules', 'recently_activated', 'recently_edited', 'db_upgraded', 'can_compress_scripts', 'auto_updater.lock', 'core_updater.lock')`

// columnsQuery lists a table's columns, in order.
const columnsQuery = `SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`

// checksum tells whether a table's rows changed: their count and the sum
// of each row's CRC, whatever the order. It is no proof against an
// adversary, who could only hide a change from the list.
func (o *Ops) checksum(ctx context.Context, database, table string) (string, error) {
	if err := o.tableName(database, table); err != nil {
		return "", err
	}
	where, cols := "", []string(nil)
	if strings.HasSuffix(strings.ToLower(table), "_options") {
		where, cols = noisyOptions, []string{"option_name", "option_value"}
	} else {
		var err error
		if cols, err = o.DB.MariaDB.QueryStrings(ctx, columnsQuery, database, table); err != nil {
			return "", fmt.Errorf("read the columns of %s: %w", table, err)
		}
	}
	if len(cols) == 0 {
		return "", nil
	}
	for i, c := range cols {
		// As bytes: columns of different collations do not concatenate.
		cols[i] = "IFNULL(CAST(`" + strings.ReplaceAll(c, "`", "``") + "` AS BINARY), 0x00)"
	}
	q := "SELECT CONCAT(COUNT(*), ':', IFNULL(SUM(CRC32(CONCAT_WS(0x1F, " + strings.Join(cols, ", ") + "))), 0)) FROM `" + database + "`.`" + table + "`" + where
	got, err := o.DB.MariaDB.QueryStrings(ctx, q)
	if err != nil {
		return "", fmt.Errorf("compare the table %s: %w", table, err)
	}
	if len(got) != 1 {
		return "", fmt.Errorf("compare the table %s: %d answers", table, len(got))
	}
	return got[0], nil
}

func (o *Ops) rows(ctx context.Context, database, table string) (int64, error) {
	if err := o.tableName(database, table); err != nil {
		return 0, err
	}
	got, err := o.DB.MariaDB.QueryStrings(ctx, "SELECT COUNT(*) FROM `"+database+"`.`"+table+"`")
	if err != nil || len(got) != 1 {
		return 0, fmt.Errorf("count the rows of %s: %v", table, err)
	}
	return strconv.ParseInt(got[0], 10, 64)
}

// tableName refuses what must not be put between backquotes.
func (o *Ops) tableName(database, table string) error {
	if !tableRe.MatchString(table) || !db.ValidName(database) {
		return agentrpc.Invalid("invalid database or table name")
	}
	return nil
}
