package staging

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudground-it/cloudground/internal/agent/ops/release"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// pairFixture is a WordPress production site with a copy cloned from it by
// Create, and the tables each side has, by checksum.
type pairFixture struct {
	*fixture
	tables map[string]map[string]string // database -> table -> checksum
	pushed map[string]string            // production's tables once something was imported in it
}

const liveRelease = "releases/20260101-000000/"

func newPair(t *testing.T) *pairFixture {
	t.Helper()
	f := &pairFixture{fixture: newFixture(t)}
	f.production(t, false)
	for name, content := range map[string]string{
		"wp-includes/version.php":                         "<?php\n$wp_version = '6.7.1';\n",
		"wp-content/plugins/forms/forms.php":              "<?php\n/*\n * Plugin Name: Contact Forms\n * Version: 5.8.0\n */",
		"wp-content/plugins/forms/form.css":               "a{}",
		"wp-content/plugins/slider/slider.php":            "<?php\n/* Plugin Name: Slider\nVersion: 3.1 */",
		"wp-content/plugins/seo/seo.php":                  "<?php\n/* Plugin Name: SEO\nVersion: 24.1 */",
		"wp-content/themes/t/style.css":                   "/*\nTheme Name: Shop\nVersion: 2.3\n*/",
		"wp-content/themes/t/functions.php":               "<?php // functions",
		"wp-content/themes/t/parts/old.html":              "old",
		"wp-content/cache/page.html":                      "cached",
		"wp-content/mu-plugins/cloudground-connector.php": "<?php // ours",
	} {
		f.set(t, f.prod, name, content)
	}
	f.set(t, f.prod, "wp-content/uploads/2026/11/a.jpg", "first")
	f.set(t, f.prod, "wp-content/uploads/wc-logs/x.log", "log")
	f.tables = map[string]map[string]string{
		"site_3": {"wp_options": "p1", "wp_terms": "p1", "wp_users": "p1"},
		"site_4": {},
	}
	f.maria.Dumps["site_3"], f.maria.Dumps["site_4"] = "-- production's rows\n", "-- the copy's rows\n"
	f.maria.OnQuery = func(q string, args []any) ([]string, error) {
		name := func(s string) (string, string) { // database and table of `d`.`t`
			_, s, _ = strings.Cut(s, "FROM `")
			d, s, _ := strings.Cut(s, "`.`")
			tb, _, _ := strings.Cut(s, "`")
			return d, tb
		}
		switch {
		case strings.HasPrefix(q, "SELECT COUNT(*) FROM information_schema.TABLES"):
			return []string{"9"}, nil
		case strings.Contains(q, "information_schema.TABLES"):
			var out []string
			for n := range f.tables[args[0].(string)] {
				out = append(out, n)
			}
			slices.Sort(out)
			return out, nil
		case strings.Contains(q, "information_schema.COLUMNS"):
			return []string{"id", "na`me"}, nil
		case strings.Contains(q, "SUM(CRC32("):
			d, tb := name(q)
			if d == "site_3" && f.maria.Imported[d] != "" {
				maps.Copy(f.tables[d], f.pushed)
				f.pushed = nil
			}
			return []string{f.tables[d][tb]}, nil
		case strings.HasPrefix(q, "SELECT COUNT(*) FROM `"):
			return []string{"12"}, nil
		}
		return nil, nil
	}
	f.Records = filepath.Join(f.dir, "records")
	rel := &release.Ops{Open: f.Open}
	f.Build = rel.BuildEdited
	// The import of production's dump fills the copy's database.
	f.wp.out = func(args []string) string {
		if args[0] == "search-replace" && len(f.tables["site_4"]) == 0 {
			for n := range f.tables["site_3"] {
				f.tables["site_4"][n] = "c1"
			}
		}
		return ""
	}
	if _, err := f.Create(context.Background(), rpc.StagingParams{Production: f.prod, Staging: f.stg, DBPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	return f
}

// file is where a site has the file a comparison calls name.
func (f *pairFixture) file(s state.Site, name string) string {
	if rest, ok := strings.CutPrefix(name, "wp-content/uploads/"); ok {
		return filepath.Join(s.RootPath, "shared/uploads", rest)
	}
	return filepath.Join(s.RootPath, "current", name)
}

var clock = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// set writes a file with a time of its own, as an edit does.
func (f *pairFixture) set(t *testing.T, s state.Site, name, content string) {
	t.Helper()
	p := f.file(s, name)
	write(t, p, content)
	clock = clock.Add(time.Second)
	if err := os.Chtimes(p, clock, clock); err != nil {
		t.Fatal(err)
	}
}

func (f *pairFixture) rm(t *testing.T, s state.Site, name string) {
	t.Helper()
	if err := os.RemoveAll(f.file(s, name)); err != nil {
		t.Fatal(err)
	}
}

func (f *pairFixture) read(s state.Site, name string) string {
	b, err := os.ReadFile(f.file(s, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "(none)"
	}
	return string(b)
}

func (f *pairFixture) compared(t *testing.T) rpc.StagingCompareResult {
	t.Helper()
	res, err := f.Compare(context.Background(), rpc.StagingParams{Production: f.prod, Staging: f.stg})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// lines are a comparison's items as "id side copy/production version".
func lines(res rpc.StagingCompareResult) []string {
	var out []string
	for _, it := range res.Items {
		l := it.ID + " " + it.Side + " " + it.Copy + "/" + it.Production
		if v := it.Versions; v != nil {
			l += " " + v.Base + ">" + v.Copy + ">" + v.Production
		}
		var files []string
		for _, f := range it.Files {
			files = append(files, filepath.Base(f.Path)+":"+f.Copy+"/"+f.Production)
		}
		out = append(out, l+" ["+strings.Join(files, " ")+"]")
	}
	return out
}

func wantLines(t *testing.T, res rpc.StagingCompareResult, want ...string) {
	t.Helper()
	if got := lines(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("compared:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// work is what a developer did in the copy and what went on in production.
func (f *pairFixture) work(t *testing.T) {
	t.Helper()
	f.set(t, f.stg, "wp-content/themes/t/style.css", "/*\nTheme Name: Shop\nVersion: 2.4\n*/")
	f.set(t, f.stg, "wp-content/themes/t/parts/new.html", "new")
	f.rm(t, f.stg, "wp-content/themes/t/parts/old.html")
	f.rm(t, f.stg, "wp-content/plugins/slider")
	f.set(t, f.stg, "wp-content/plugins/forms/form.css", "a{color:red}")
	f.set(t, f.stg, "wp-content/uploads/2026/12/new.jpg", "banner")
	f.set(t, f.stg, "wp-content/uploads/2026/11/ours.jpg", "ours")
	f.set(t, f.prod, "wp-content/plugins/forms/forms.php", "<?php\n/*\n * Plugin Name: Contact Forms\n * Version: 5.8.2\n */")
	f.set(t, f.prod, "wp-content/plugins/seo/seo.php", "<?php\n/* Plugin Name: SEO\nVersion: 24.2 */")
	f.set(t, f.prod, "wp-content/uploads/2026/11/theirs.jpg", "theirs")
	f.set(t, f.prod, "wp-content/cache/page.html", "cached again")
	f.set(t, f.prod, "wp-content/uploads/wc-logs/x.log", "more log")
	f.tables["site_4"]["wp_options"], f.tables["site_4"]["wp_forms"] = "c2", "c1"
	f.tables["site_3"]["wp_options"], f.tables["site_3"]["wp_terms"] = "p2", "p2"
}

var worked = []string{
	"plugin:forms both modified/modified 5.8.0>5.8.0>5.8.2 [form.css:modified/ forms.php:/modified]",
	"plugin:seo production /modified 24.1>24.1>24.2 [seo.php:/modified]",
	"theme:t copy modified/ 2.3>2.4>2.3 [new.html:added/ old.html:removed/ style.css:modified/]",
	"plugin:slider copy removed/ 3.1>>3.1 [slider.php:removed/]",
	"media:wp-content/uploads/2026/11 copy modified/ [ours.jpg:added/]",
	"media:wp-content/uploads/2026/11 production /modified [theirs.jpg:/added]",
	"media:wp-content/uploads/2026/12 copy modified/ [new.jpg:added/]",
}

func TestCompareSaysWhichSideChanged(t *testing.T) {
	f := newPair(t)
	res := f.compared(t)
	wantLines(t, res)
	if res.BaseAt == "" || res.Truncated {
		t.Fatalf("%+v", res)
	}
	for _, tb := range res.Tables {
		if tb.Side != "" || tb.Protected != (tb.Name == "wp_users") {
			t.Fatalf("a fresh clone's table: %+v", tb)
		}
	}
	// A deploy gives every file a new time: the content has not changed.
	now := time.Now()
	os.Chtimes(f.file(f.prod, "index.php"), now, now)
	wantLines(t, f.compared(t))

	f.work(t)
	res = f.compared(t)
	want := slices.Clone(worked)
	slices.SortStableFunc(want, func(a, b string) int { return 0 })
	got := lines(res)
	slices.Sort(got)
	slices.Sort(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("compared:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, it := range res.Items {
		if it.ID == "plugin:forms" && (it.Name != "Contact Forms" || !it.Whole) || it.ID == "theme:t" && (it.Name != "Shop" || it.Whole) {
			t.Errorf("item %+v", it)
		}
	}
	sides := map[string]string{}
	for _, tb := range res.Tables {
		sides[tb.Name] = tb.Group + " " + tb.Side
	}
	for name, want := range map[string]string{"wp_options": "settings both", "wp_terms": "content production", "wp_forms": "other copy", "wp_users": "other "} {
		if sides[name] != want {
			t.Errorf("table %s = %q, want %q", name, sides[name], want)
		}
	}
}

// The same change on both sides is no difference.
func TestCompareSkipsWhatBothChangedAlike(t *testing.T) {
	f := newPair(t)
	f.set(t, f.stg, "wp-content/plugins/seo/seo.php", "<?php // same")
	f.set(t, f.prod, "wp-content/plugins/seo/seo.php", "<?php // same")
	f.rm(t, f.stg, "wp-content/plugins/slider")
	f.rm(t, f.prod, "wp-content/plugins/slider")
	wantLines(t, f.compared(t))
}

// Without a record every difference is on both sides, and what only
// production has is never taken for something the copy removed.
func TestCompareWithoutARecord(t *testing.T) {
	f := newPair(t)
	f.work(t)
	if err := os.Remove(f.baselinePath(f.stg.ID)); err != nil {
		t.Fatal(err)
	}
	res := f.compared(t)
	if res.BaseAt != "" {
		t.Fatalf("a baseline out of nothing: %q", res.BaseAt)
	}
	for _, it := range res.Items {
		if it.Side != onBoth {
			t.Errorf("%s is on %s", it.ID, it.Side)
		}
	}
	ops, err := f.picked(t, res, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if strings.Contains(op.Path, "theirs.jpg") || strings.Contains(op.Path, "old.html") {
			t.Errorf("a merge would touch production's own %s", op.Path)
		}
	}
}

// picked are the files a merge of every item of res would change.
func (f *pairFixture) picked(t *testing.T, res rpc.StagingCompareResult, leave map[string][]string) ([]mergeOp, error) {
	t.Helper()
	c, done, err := f.Ops.look(f.prod, f.stg)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	return c.pick(picks(res, leave), map[string]string{})
}

func picks(res rpc.StagingCompareResult, leave map[string][]string) []rpc.StagingPick {
	var out []rpc.StagingPick
	for _, it := range res.Items {
		if it.Side != onProduction {
			out = append(out, rpc.StagingPick{ID: it.ID, Digest: it.Digest, Leave: leave[it.ID]})
		}
	}
	return out
}

func (f *pairFixture) promote(t *testing.T, res *rpc.DeployResult) {
	t.Helper()
	if res == nil {
		t.Fatal("no release was built")
	}
	cur := filepath.Join(f.prod.RootPath, "current")
	os.Remove(cur)
	if err := os.Symlink("releases/"+res.ReleaseID, cur); err != nil {
		t.Fatal(err)
	}
}

func TestMergeAndUndo(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	// What the panel and a browser hold as .gz follows the asset.
	f.set(t, f.prod, "wp-content/themes/t/style.css.gz", "the old one, compressed")
	seen := f.compared(t)
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 7, ReleaseID: "20261227-120000",
		Items: picks(seen, map[string][]string{"theme:t": {"wp-content/themes/t/parts/old.html"}}), Tables: []string{"wp_options", "wp_forms"}}
	res, err := f.Prepare(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 5 || res.Media != 2 {
		t.Fatalf("prepared %+v", res)
	}
	// Nothing in production changed yet.
	if got := f.read(f.prod, "wp-content/plugins/slider/slider.php") + f.read(f.prod, "wp-content/uploads/2026/12/new.jpg"); !strings.Contains(got, "Slider") || !strings.Contains(got, "(none)") {
		t.Fatalf("production changed while the merge was prepared: %s", got)
	}
	f.promote(t, res.Release)
	f.pushed = map[string]string{"wp_options": "p3", "wp_forms": "p3"}
	for _, part := range []string{"media", "database", "database"} { // a repeated step is harmless
		p.Part = part
		if _, err := f.Apply(ctx, p); err != nil {
			t.Fatal(part, err)
		}
	}
	if kept, _ := os.ReadFile(filepath.Join(f.mergeDir(3, 7), savedTables)); string(kept) != "-- production's rows\n" {
		t.Fatalf("kept of production's tables: %q", kept)
	}
	// The fake appends: twice, as the step was repeated.
	if got := f.maria.Imported["site_3"]; got != strings.Repeat("-- the copy's rows\n", 2) {
		t.Fatalf("production imported %q", f.maria.Imported["site_3"])
	}
	check := func(when string, want map[string]string) {
		t.Helper()
		for name, content := range want {
			if got := f.read(f.prod, name); got != content {
				t.Errorf("%s: production's %s = %q, want %q", when, name, got, content)
			}
		}
	}
	check("merged", map[string]string{
		"wp-content/themes/t/style.css":         "/*\nTheme Name: Shop\nVersion: 2.4\n*/",
		"wp-content/themes/t/style.css.gz":      "(none)",
		"wp-content/themes/t/parts/new.html":    "new",
		"wp-content/themes/t/parts/old.html":    "old", // left out
		"wp-content/plugins/slider":             "(none)",
		"wp-content/plugins/slider/slider.php":  "(none)",
		"wp-content/plugins/forms/form.css":     "a{color:red}",
		"wp-content/plugins/forms/forms.php":    "<?php\n/*\n * Plugin Name: Contact Forms\n * Version: 5.8.0\n */", // the copy's, whole
		"wp-content/plugins/seo/seo.php":        "<?php\n/* Plugin Name: SEO\nVersion: 24.2 */",                     // production's own
		"wp-content/uploads/2026/12/new.jpg":    "banner",
		"wp-content/uploads/2026/11/theirs.jpg": "theirs",
	})
	p.Outcome = "merged"
	if _, err := f.Settle(ctx, p); err != nil {
		t.Fatal(err)
	}
	left := f.compared(t)
	wantLines(t, left,
		"plugin:seo production /modified 24.1>24.1>24.2 [seo.php:/modified]",
		"theme:t copy modified/ 2.3>2.4>2.4 [old.html:removed/]",
		"media:wp-content/uploads/2026/11 production /modified [theirs.jpg:/added]")
	for _, tb := range left.Tables {
		if (tb.Name == "wp_options" || tb.Name == "wp_forms") && tb.Side != "" {
			t.Errorf("a merged table still differs: %+v", tb)
		}
	}

	// A row written while the merge was being verified is production's.
	f.tables["site_3"]["wp_options"] = "p4"
	if i := slices.IndexFunc(f.compared(t).Tables, func(tb rpc.StagingCompareTable) bool { return tb.Name == "wp_options" && tb.Side == onProduction }); i < 0 {
		t.Error("a row written after the push is not production's change")
	}

	// Undone, production has what it had, and the copy's work is to be
	// merged again.
	back, err := f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 7, ReleaseID: "20261227-130000"})
	if err != nil {
		t.Fatal(err)
	}
	f.promote(t, back.Release)
	check("undone", map[string]string{
		"wp-content/themes/t/style.css":         "/*\nTheme Name: Shop\nVersion: 2.3\n*/",
		"wp-content/themes/t/parts/new.html":    "(none)",
		"wp-content/plugins/forms/forms.php":    "<?php\n/*\n * Plugin Name: Contact Forms\n * Version: 5.8.2\n */",
		"wp-content/plugins/forms/form.css":     "a{}",
		"wp-content/plugins/slider/slider.php":  "<?php\n/* Plugin Name: Slider\nVersion: 3.1 */",
		"wp-content/plugins/seo/seo.php":        "<?php\n/* Plugin Name: SEO\nVersion: 24.2 */",
		"wp-content/uploads/2026/12/new.jpg":    "(none)",
		"wp-content/uploads/2026/11/theirs.jpg": "theirs",
	})
	if _, err := os.Stat(filepath.Join(f.prod.RootPath, "shared/uploads/2026/12")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the undo left an empty folder of uploads")
	}
	if !strings.HasSuffix(f.maria.Imported["site_3"], "-- production's rows\n") {
		t.Fatalf("production's tables were not put back: %q", f.maria.Imported["site_3"])
	}
	if !slices.ContainsFunc(f.maria.Statements(), func(s string) bool { return strings.HasPrefix(s, "DROP TABLE IF EXISTS `site_3`.`wp_forms`") }) {
		t.Fatal("a table production did not have was not dropped")
	}
	delete(f.tables["site_3"], "wp_forms")
	f.tables["site_3"]["wp_options"] = "p2"
	p.Outcome = "undone"
	if _, err := f.Settle(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, want := lines(f.compared(t)), slices.Clone(worked)
	slices.Sort(got)
	slices.Sort(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("after the undo:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, err := f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 7}); agentrpc.AsError(err) == nil || agentrpc.AsError(err).Code != agentrpc.CodeNotFound {
		t.Fatalf("undone twice: %v", err)
	}
}

// What a person did not see is not merged, and nothing is left behind.
func TestMergeIsRefusedWhenSomethingChangedSince(t *testing.T) {
	f := newPair(t)
	f.work(t)
	seen := f.compared(t)
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 8, ReleaseID: "20261227-120000", Items: picks(seen, nil)}
	f.set(t, f.prod, "wp-content/plugins/forms/forms.php", "<?php // updated again")
	_, err := f.Prepare(context.Background(), p)
	if e := agentrpc.AsError(err); e == nil || e.Code != agentrpc.CodeConflict || e.Key != "staging.changed" || e.Args[0] != "forms" {
		t.Fatalf("prepare = %v", err)
	}
	if _, err := os.Stat(f.mergeDir(3, 8)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a refused merge left its folder")
	}
	// Nor a protected table, nor another copy's merge.
	p.Items, p.Tables = nil, []string{"wp_users"}
	if _, err := f.Prepare(context.Background(), p); agentrpc.AsError(err) == nil {
		t.Fatalf("a protected table: %v", err)
	}
}

// An undo that would lose what production did after the merge is refused.
func TestUndoIsRefusedWhenProductionChangedWhatWasMerged(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 9, ReleaseID: "20261227-120000", Items: picks(f.compared(t), nil)}
	res, err := f.Prepare(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	f.promote(t, res.Release)
	p.Part = "media"
	if _, err := f.Apply(ctx, p); err != nil {
		t.Fatal(err)
	}
	f.set(t, f.prod, "wp-content/plugins/forms/forms.php", "<?php // updated after the merge")
	_, err = f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 9, ReleaseID: "20261227-130000"})
	if e := agentrpc.AsError(err); e == nil || e.Key != "staging.undoChanged" || e.Args[0] != "wp-content/plugins/forms/forms.php" {
		t.Fatalf("undo = %v", err)
	}
	if f.read(f.prod, "wp-content/uploads/2026/12/new.jpg") != "banner" {
		t.Fatal("a refused undo changed production")
	}
	// The panel's own, right after a failed check, does not ask.
	if _, err := f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 9, Checked: true}); err != nil {
		t.Fatal(err)
	}
	if f.read(f.prod, "wp-content/uploads/2026/12/new.jpg") != "(none)" {
		t.Fatal("the uploads were not put back")
	}
}

// A site's wp-config.php holds its database and its keys, and stays its own
// even where something put a file in place of the link to it.
func TestWPConfigIsNeverMerged(t *testing.T) {
	f := newPair(t)
	for _, s := range []state.Site{f.prod, f.stg} {
		os.Remove(f.file(s, "wp-config.php"))
		f.set(t, s, "wp-config.php", "<?php // "+s.Domain)
	}
	wantLines(t, f.compared(t))
}

// Of a tree too large to walk only a part is known, and part of a plugin
// is not what goes in production.
func TestCodeOfACutWalkIsNotMerged(t *testing.T) {
	f := newPair(t)
	f.work(t)
	seen := f.compared(t)
	defer func(n int) { maxWalked = n }(maxWalked)
	maxWalked = 4
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 8, ReleaseID: "20261227-120000", Items: picks(seen, nil)}
	if _, err := f.Prepare(context.Background(), p); agentrpc.AsError(err) == nil || !strings.Contains(err.Error(), "too many files") {
		t.Fatalf("prepare = %v", err)
	}
	p.Items = slices.DeleteFunc(p.Items, func(it rpc.StagingPick) bool { return !strings.HasPrefix(it.ID, "media:") })
	if res, err := f.Prepare(context.Background(), p); err != nil || res.Media != 2 || res.Files != 0 {
		t.Fatalf("uploads alone: %+v, %v", res, err)
	}
}

// Uploads go in after the checks and the release: what production did to
// one meanwhile is seen, and neither the merge nor its way back loses it.
func TestUploadsChangedDuringAMergeAreKept(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	const own = "wp-content/uploads/2026/11/a.jpg"
	f.set(t, f.stg, own, "the copy's")
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 9, ReleaseID: "20261227-120000", Items: picks(f.compared(t), nil), Part: "media"}
	if _, err := f.Prepare(ctx, p); err != nil {
		t.Fatal(err)
	}
	const late = "wp-content/uploads/2026/12/new.jpg"
	f.set(t, f.prod, late, "a customer's")
	_, err := f.Apply(ctx, p)
	if e := agentrpc.AsError(err); e == nil || e.Key != "staging.changed" || e.Args[0] != late {
		t.Fatalf("apply = %v", err)
	}
	if got := f.read(f.prod, own); got != "the copy's" {
		t.Fatalf("the uploads before it were not merged: %q", got)
	}
	for range 2 { // the panel may have to ask again
		if _, err := f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 9, Checked: true}); err != nil {
			t.Fatal(err)
		}
		if a, b := f.read(f.prod, own), f.read(f.prod, late); a != "first" || b != "a customer's" {
			t.Fatalf("production has %q and %q", a, b)
		}
	}
	// A person's undo keeps asking, however often one failed before.
	_, err = f.Undo(ctx, rpc.StagingUndoParams{Production: f.prod, Merge: 9, ReleaseID: "20261227-130000"})
	if e := agentrpc.AsError(err); e == nil || e.Key != "staging.undoChanged" {
		t.Fatalf("undo = %v", err)
	}
}

// An agent killed as it wrote a file leaves its temporary beside it: what
// goes on from there removes it, and no comparison calls it a change.
func TestWhatADeadAgentLeftBesideAFileGoes(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	left := func(s state.Site, dir string) string {
		p := f.file(s, "wp-content/uploads/"+dir+"/"+mergeTemp)
		write(t, p, "half")
		return p
	}
	gone := func(when, p string) {
		t.Helper()
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s: %s is still there (%v)", when, p, err)
		}
	}
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 9, Items: picks(f.compared(t), nil), Part: "media"}
	p.Items = slices.DeleteFunc(p.Items, func(it rpc.StagingPick) bool { return !strings.HasPrefix(it.ID, "media:") })
	if _, err := f.Prepare(ctx, p); err != nil {
		t.Fatal(err)
	}
	was := lines(f.compared(t))
	tmp, own := left(f.prod, "2026/12"), left(f.stg, "2026/12")
	if got := lines(f.compared(t)); !slices.Equal(got, was) {
		t.Fatalf("compared %v, want %v", got, was)
	}
	// Undone before it had written anything there, with the folder it made.
	undo := rpc.StagingUndoParams{Production: f.prod, Merge: 9, Checked: true}
	if _, err := f.Undo(ctx, undo); err != nil {
		t.Fatal(err)
	}
	gone("undo", filepath.Dir(tmp))
	left(f.prod, "2026/12")
	if _, err := f.Apply(ctx, p); err != nil {
		t.Fatal(err)
	}
	gone("apply", tmp)
	if _, err := f.Ops.Update(ctx, rpc.StagingUpdateParams{Production: f.prod, Staging: f.stg, Mode: "keep"}); err != nil {
		t.Fatal(err)
	}
	gone("update", own)
}

// The uploads are the site's to write: a link among them that leads to its
// .ssh does not take the merge there.
func TestMergeDoesNotFollowALinkAmongTheUploads(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.set(t, f.stg, "wp-content/uploads/k/shell_keys", "theirs")
	ssh := filepath.Join(f.prod.RootPath, ".ssh")
	if err := os.MkdirAll(ssh, 0o755); err != nil {
		t.Fatal(err)
	}
	p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: 9, Items: picks(f.compared(t), nil), Part: "media"}
	if _, err := f.Prepare(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../.ssh", filepath.Join(f.prod.RootPath, "shared/uploads/k")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Apply(ctx, p); agentrpc.AsError(err) == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("apply = %v", err)
	}
	if left, _ := os.ReadDir(ssh); len(left) != 0 {
		t.Fatalf(".ssh holds %v", left)
	}
}

// Only the newest merge of a production site can be undone, and a site's
// records go with it.
func TestSettleForgetsOlderMerges(t *testing.T) {
	f := newPair(t)
	for _, n := range []int64{1, 2} {
		f.set(t, f.stg, "wp-content/uploads/2026/12/n.jpg", strings.Repeat("x", int(n)))
		p := rpc.StagingMergeParams{Production: f.prod, Staging: f.stg, Merge: n, Items: picks(f.compared(t), nil), Part: "media", Outcome: "merged"}
		if _, err := f.Prepare(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Apply(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Settle(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(f.mergeDir(3, 1)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the older merge is still kept")
	}
	if _, err := os.Stat(f.mergeDir(3, 2)); err != nil {
		t.Error("the newest merge is not kept:", err)
	}
}

func TestUpdateKeepsTheCopysWork(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	cfg := f.read(f.stg, "wp-config.php")
	res, err := f.Update(ctx, rpc.StagingUpdateParams{Production: f.prod, Staging: f.stg, Mode: "keep"})
	if err != nil || res.Files != 2 || res.Tables != 0 {
		t.Fatalf("update = %+v %v", res, err)
	}
	for name, want := range map[string]string{
		"wp-content/plugins/seo/seo.php":        "<?php\n/* Plugin Name: SEO\nVersion: 24.2 */", // production's
		"wp-content/uploads/2026/11/theirs.jpg": "theirs",
		"wp-content/plugins/forms/form.css":     "a{color:red}", // the copy's
		"wp-content/plugins/forms/forms.php":    "<?php\n/*\n * Plugin Name: Contact Forms\n * Version: 5.8.0\n */",
		"wp-content/uploads/2026/12/new.jpg":    "banner",
		"wp-config.php":                         cfg,
	} {
		if got := f.read(f.stg, name); got != want {
			t.Errorf("the copy's %s = %q, want %q", name, got, want)
		}
	}
	for _, l := range lines(f.compared(t)) {
		if strings.Contains(l, " production ") {
			t.Errorf("still behind: %s", l)
		}
	}
	if len(f.maria.Imported) != 1 || f.maria.Imported["site_4"] != "-- production's rows\n" {
		t.Fatalf("imported %v", f.maria.Imported) // the clone's own import
	}
}

func TestUpdateStartsOver(t *testing.T) {
	ctx := context.Background()
	f := newPair(t)
	f.work(t)
	os.Remove(f.baselinePath(f.stg.ID))
	if _, err := f.Update(ctx, rpc.StagingUpdateParams{Production: f.prod, Staging: f.stg, Mode: "keep"}); agentrpc.AsError(err) == nil || agentrpc.AsError(err).Key != "staging.noBaseline" {
		t.Fatalf("keep without a record: %v", err)
	}
	f.tables["site_4"] = map[string]string{} // emptied, then filled by the import
	res, err := f.Update(ctx, rpc.StagingUpdateParams{Production: f.prod, Staging: f.stg, Mode: "fresh"})
	if err != nil || res.Tables != 3 {
		t.Fatalf("update = %+v %v", res, err)
	}
	got := f.compared(t)
	wantLines(t, got)
	if got.BaseAt == "" {
		t.Fatal("starting over recorded nothing")
	}
	if f.read(f.stg, "wp-content/uploads/2026/12/new.jpg") != "(none)" || f.read(f.stg, "wp-content/plugins/slider/slider.php") == "(none)" {
		t.Fatal("the copy is not production's again")
	}
	if !slices.Contains(f.wp.lines(), "cg-site-4: option update blog_public 0") || !strings.Contains(f.got(), "refresh staging.shop.example.com") {
		t.Fatalf("the copy's database was not made its own: %v %s", f.wp.lines(), f.got())
	}
}

// A plan is another merge's when its numbers do not match its folder.
func TestPlanIsItsOwnMerges(t *testing.T) {
	f := newPair(t)
	if err := os.MkdirAll(f.mergeDir(3, 5), 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(mergePlan{Merge: 6, Production: 3, Copy: 4})
	os.WriteFile(filepath.Join(f.mergeDir(3, 5), "plan.json"), b, 0o600)
	if _, err := f.Undo(context.Background(), rpc.StagingUndoParams{Production: f.prod, Merge: 5}); err == nil {
		t.Fatal("undid another merge's plan")
	}
}
