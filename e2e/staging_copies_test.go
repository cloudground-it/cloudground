//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// #259: a site has several staging copies, and what one of them changed is
// merged into production by the piece, undone, and put back by itself when
// production gets worse (internal/api SPEC §3.7, ops/staging SPEC §7–10).

// copyItem and copyCompare are the part of a comparison the checks read.
type copyItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Side   string `json:"side"`
	Copy   string `json:"copy"`
	Digest string `json:"digest"`
	Files  []struct {
		Path string `json:"path"`
	} `json:"files"`
}

type copyCompare struct {
	Base   string     `json:"baseline_at"`
	Items  []copyItem `json:"items"`
	Tables []struct {
		Name      string `json:"name"`
		Side      string `json:"side"`
		Protected bool   `json:"protected"`
	} `json:"tables"`
}

// on is the item named id that changed on side.
func (c copyCompare) on(id, side string) copyItem {
	for _, it := range c.Items {
		if it.ID == id && it.Side == side {
			return it
		}
	}
	return copyItem{}
}

func (c copyCompare) sides() string {
	var out []string
	for _, it := range c.Items {
		out = append(out, it.ID+" "+it.Side)
	}
	for _, t := range c.Tables {
		if t.Side != "" && !t.Protected {
			out = append(out, t.Name+" "+t.Side)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

type copyMerge struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	Stage    string `json:"stage"`
	Error    string `json:"error"`
	Restored bool   `json:"restored"`
	Undo     string `json:"undo"`
	Guard    struct {
		Verdict string   `json:"verdict"`
		Broken  []string `json:"broken"`
	} `json:"guard"`
	reason string // why its job failed
}

// stagingBench is a copy of the feature site and the two sites' trees.
type stagingBench struct {
	f          *feat
	id         int64
	dom        string
	cu         string // the copy's system user
	cp, pp     string // current release of the copy and of production
	cup, pup   string // uploads of the copy and of production
	theme      string
	lastReport copyMerge
	slower     bool // its merges take a copy that is only slower
}

func (b *stagingBench) url(tail string) string {
	return b.f.api("/stagings/%d%s", b.id, tail)
}

func (b *stagingBench) compare(t *testing.T) copyCompare {
	t.Helper()
	c, out := b.f.h.api.get(b.url("/compare"))
	var cmp copyCompare
	if err := json.Unmarshal(out, &cmp); c != 200 || err != nil {
		t.Logf("compare: HTTP %d %s", c, head(out, 400))
	}
	return cmp
}

func (b *stagingBench) newest() copyMerge {
	_, out := b.f.h.api.get(b.url("/merges"))
	var list []copyMerge
	if json.Unmarshal(out, &list) != nil || len(list) == 0 {
		return copyMerge{}
	}
	return list[0]
}

// merge merges items (all but the files left out) and tables, and returns
// how it ended. A box too busy to measure says so (inconclusive) and is
// asked again, as a person would.
func (b *stagingBench) merge(t *testing.T, items []copyItem, leave map[string][]string, tables ...string) copyMerge {
	t.Helper()
	body := map[string]any{"tables": tables, "confirm": b.f.fs, "paths": []string{"/sample-page/"}}
	if b.slower {
		body["accept_slower"] = true
	}
	var picked []map[string]any
	for _, it := range items {
		picked = append(picked, map[string]any{"id": it.ID, "name": it.Name, "digest": it.Digest, "leave": leave[it.ID]})
	}
	body["items"] = picked
	for try := 0; ; try++ {
		c, out := b.f.h.api.post(b.url("/merge"), body)
		if c != 202 {
			t.Logf("merge: HTTP %d %s", c, head(out, 400))
			return copyMerge{Status: fmt.Sprintf("HTTP %d", c)}
		}
		b.f.h.api.waitTask(taskID(out), 900*time.Second)
		m := b.newest()
		m.reason = b.f.h.api.task(taskID(out)).Error
		if m.Status != "blocked" || m.Guard.Verdict == "block" || try == 3 {
			t.Logf("merge: %+v", m)
			return m
		}
	}
}

func (b *stagingBench) undo(t *testing.T, m copyMerge) copyMerge {
	t.Helper()
	_, out := b.f.h.api.post(b.url(fmt.Sprintf("/merges/%d/undo", m.ID)), `{}`)
	b.f.h.api.waitTask(taskID(out), 600*time.Second)
	m = b.newest()
	t.Logf("undo: %+v %s", m, head(out, 300))
	return m
}

func (h *harness) wordpressStagingMerge(t *testing.T) {
	f, ok := h.featureSite(t)
	if !ok {
		return
	}
	label := "merge"
	_, out := h.api.post(f.api("/stagings"), map[string]string{"name": "Merge test", "label": label})
	task := taskID(out)
	h.assert(t, "#259: one more staging copy is accepted", task != 0, "answer: %s", head(out, 300))
	h.check(t, "#259: the copy is cloned", h.api.waitTask(task, 300*time.Second), "succeeded")
	b := &stagingBench{f: f, dom: "staging-" + label + "." + f.fs}
	var list struct {
		Copies []struct {
			ID           int64
			Name, Domain string
		} `json:"copies"`
	}
	_, out = h.api.get(f.api("/stagings"))
	_ = json.Unmarshal(out, &list)
	for _, c := range list.Copies {
		if c.Domain == b.dom && c.Name == "Merge test" {
			b.id = c.ID
		}
	}
	if b.id == 0 {
		h.fail(t, "#259: the list has the copy by its name and address", "copies: %s", head(out, 600))
		return
	}
	drop := h.undo("delete the merge test's staging copy", func() {
		h.api.relogin()
		h.api.del(b.url(""))
		h.api.teardownGone(b.id)
	})
	defer drop()
	b.cu = h.api.site(b.id).SystemUser
	croot := "/srv/sites/" + b.dom
	b.cp, b.pp = croot+"/current", f.fp
	b.cup, b.pup = croot+"/shared/uploads", "/srv/sites/"+f.fs+"/shared/uploads"
	b.theme = h.wp(f.fsu, f.fp, "option", "get", "stylesheet").Trim()

	h.check(t, "#259: a copy just made differs in nothing", b.compare(t).sides(), "")
	b.pieces(t)
	b.putBack(t)
	b.slowerCopy(t)
	b.update(t)

	h.check(t, "#259: deleting the copy is accepted", code(h.api.del(b.url(""))), "202")
	h.check(t, "#259: the copy goes", h.api.teardownGone(b.id), "yes")
	h.check(t, "#259: production still answers", h.get(f.fs, "/sample-page/").CodeStr(), "200")
}

// pieces: what each side changed is told apart, only what is chosen goes
// in, and undoing it leaves production as it was.
func (b *stagingBench) pieces(t *testing.T) {
	h, f := b.f.h, b.f
	month := time.Now().UTC().Format("2006/01")
	plugin := "wp-content/plugins/cg-e2e-merge/cg-e2e-merge.php"
	inTheme := "wp-content/themes/" + b.theme + "/"
	php := "<?php\n/*\nPlugin Name: Merge Test\nVersion: 1.2.3\n*/\n"
	for _, d := range []string{b.cp + "/wp-content/plugins/cg-e2e-merge", b.cup + "/" + month} {
		h.as(b.cu, "mkdir", "-p", d)
	}
	h.as(f.fsu, "mkdir", "-p", b.pup+"/"+month)
	h.mustWriteAs(t, b.cp+"/"+plugin, php, b.cu)
	h.mustWriteAs(t, b.cp+"/"+inTheme+"cg-e2e-new.txt", "from the copy\n", b.cu)
	h.mustWriteAs(t, b.cp+"/"+inTheme+"cg-e2e-stay.txt", "left on the copy\n", b.cu)
	h.mustWriteAs(t, b.cup+"/"+month+"/cg-copy.txt", "copy upload\n", b.cu)
	h.mustWriteAs(t, b.pup+"/"+month+"/cg-prod.txt", "production upload\n", f.fsu)
	h.mustWriteAs(t, b.pp+"/wp-content/mu-plugins/cg-e2e-prod.php", "<?php // production's own\n", f.fsu)
	clean := h.undo("remove the merge test's files from production", func() {
		h.remove(b.pup+"/"+month+"/cg-prod.txt", b.pup+"/"+month+"/cg-copy.txt", f.fp+"/wp-content/mu-plugins/cg-e2e-prod.php", f.fp+"/wp-content/plugins/cg-e2e-merge")
	})
	defer clean()
	term := h.wp(b.cu, b.cp, "term", "create", "category", "Merge Category", "--porcelain").Trim()
	home := h.wp(f.fsu, f.fp, "option", "get", "home").Trim()

	// #263: a plugin's many tables, new in the copy; one merge took 50 at most.
	const many = 60
	pdb, cdb := h.api.site(f.fid).Config.Database.Name, h.api.site(b.id).Config.Database.Name
	var create, dropMany strings.Builder
	var extra []string
	for i := range many {
		n := fmt.Sprintf("wp_cg_many_%02d", i)
		extra = append(extra, n)
		fmt.Fprintf(&create, "CREATE TABLE %s (id INT PRIMARY KEY, v VARCHAR(190)); INSERT INTO %s VALUES (1, 'https://%s/%d');", n, n, b.dom, i)
		fmt.Fprintf(&dropMany, "DROP TABLE IF EXISTS %s;", n)
	}
	if res := h.run("mariadb", cdb, "-e", create.String()); res.Code != 0 {
		h.fail(t, "#263 control: the copy gets a plugin's tables", "%s", head([]byte(res.Out), 300))
	}
	dropExtra := h.undo("drop the merge test's tables from production", func() { h.run("mariadb", pdb, "-e", dropMany.String()) })
	defer dropExtra()
	manyIn := func() string {
		return h.run("mariadb", "-N", "-e", "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='"+pdb+"' AND table_name LIKE 'wp\\_cg\\_many\\_%'").Trim()
	}

	cmp := b.compare(t)
	media := "media:wp-content/uploads/" + month
	want := []string{media + " copy", media + " production", "plugin:cg-e2e-merge copy", "theme:" + b.theme + " copy", "wp_term_taxonomy copy", "wp_terms copy"}
	for _, w := range want {
		h.assert(t, "#259: the comparison tells "+w, slices.Contains(strings.Split(cmp.sides(), ", "), w), "it has %s", cmp.sides())
	}
	h.check(t, "#259: a plugin is called by its own name", cmp.on("plugin:cg-e2e-merge", "copy").Name, "Merge Test")
	h.check(t, "#259: merging the database asks for production's domain",
		code(h.api.post(b.url("/merge"), map[string]any{"tables": []string{"wp_terms"}, "confirm": b.dom})), "400")

	before := readlink("/srv/sites/" + f.fs + "/current")
	m := b.merge(t, []copyItem{cmp.on("plugin:cg-e2e-merge", "copy"), cmp.on("theme:"+b.theme, "copy"), cmp.on(media, "copy")},
		map[string][]string{"theme:" + b.theme: {inTheme + "cg-e2e-stay.txt"}}, append([]string{"wp_terms", "wp_term_taxonomy"}, extra...)...)
	h.check(t, "#259: the chosen pieces are merged", m.Status+" "+m.Undo, "done yes")
	h.assert(t, "#259: the code goes live as a new release", readlink("/srv/sites/"+f.fs+"/current") != before, "still %s", before)
	state := func() string {
		var out []string
		for name, p := range map[string]string{"plugin": b.pp + "/" + plugin, "theme": b.pp + "/" + inTheme + "cg-e2e-new.txt",
			"upload": b.pup + "/" + month + "/cg-copy.txt", "left": b.pp + "/" + inTheme + "cg-e2e-stay.txt",
			"own-code": b.pp + "/wp-content/mu-plugins/cg-e2e-prod.php", "own-upload": b.pup + "/" + month + "/cg-prod.txt"} {
			if exists(p) {
				out = append(out, name)
			}
		}
		if term != "" && strings.Contains(h.wp(f.fsu, f.fp, "term", "list", "category", "--field=name").Out, "Merge Category") {
			out = append(out, "category")
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	h.check(t, "#259: production has what was chosen, and keeps its own", state(), "category own-code own-upload plugin theme upload")
	if exists(b.pp + "/" + plugin) {
		owner, _ := statOwnerMode(b.pp + "/" + plugin)
		h.check(t, "#259: what was merged belongs to production's user", owner, f.fsu)
	}
	h.check(t, "#263: every one of a merge's many tables goes in", manyIn(), fmt.Sprint(many))
	h.check(t, "#266: a plugin's table has production's address", h.run("mariadb", "-N", pdb, "-e", "SELECT v FROM "+extra[many-1]).Trim(), fmt.Sprintf("https://%s/%d", f.fs, many-1))
	h.check(t, "#259: production keeps its own address", h.wp(f.fsu, f.fp, "option", "get", "home").Trim(), home)
	h.check(t, "#259: production answers after the merge", h.get(f.fs, "/sample-page/").CodeStr(), "200")
	cmp = b.compare(t)
	h.assert(t, "#259: what was merged no longer differs", cmp.on("plugin:cg-e2e-merge", "copy").ID == "" && cmp.on(media, "copy").ID == "", "it has %s", cmp.sides())
	h.check(t, "#259: what was left out still waits on the copy", fmt.Sprint(len(cmp.on("theme:"+b.theme, "copy").Files)), "1")

	// Production changes a merged file: undoing would lose it.
	h.mustWriteAs(t, b.pp+"/"+plugin, php+"// edited in production\n", f.fsu)
	m = b.undo(t, m)
	h.assert(t, "#259: undoing is refused while production has changed since", m.Status == "done" && strings.Contains(m.Error, plugin), "merge: %+v", m)
	h.mustWriteAs(t, b.pp+"/"+plugin, php, f.fsu)
	m = b.undo(t, m)
	h.check(t, "#259: the merge is undone", m.Status, "undone")
	h.check(t, "#259: production is as it was", state(), "own-code own-upload")
	h.check(t, "#263: undoing takes the tables production did not have away", manyIn(), "0")
	h.check(t, "#259: production answers after the undo", h.get(f.fs, "/sample-page/").CodeStr(), "200")
	cmp = b.compare(t)
	h.assert(t, "#259: after the undo the copy's changes wait again", cmp.on("plugin:cg-e2e-merge", "copy").ID != "" && cmp.on(media, "copy").ID != "", "it has %s", cmp.sides())
}

// putBack: a change that only breaks production passes the measurement on
// the copy; production is checked, and put back whole.
func (b *stagingBench) putBack(t *testing.T) {
	h, f := b.f.h, b.f
	bad := "/wp-content/mu-plugins/cg-e2e-prod-500.php"
	h.mustWriteAs(t, b.cp+bad, fmt.Sprintf("<?php if (($_SERVER['HTTP_HOST'] ?? '') !== %q && PHP_SAPI !== 'cli') { http_response_code(500); exit; }\n", b.dom), b.cu)
	defer h.remove(b.cp + bad)
	name := h.wp(b.cu, b.cp, "option", "get", "blogdescription").Trim()
	h.wp(b.cu, b.cp, "option", "update", "blogdescription", "merged tagline")
	defer h.wp(b.cu, b.cp, "option", "update", "blogdescription", name)
	was := h.wp(f.fsu, f.fp, "option", "get", "blogdescription").Trim()
	before := readlink("/srv/sites/" + f.fs + "/current")
	cmp := b.compare(t)
	var item copyItem
	for _, it := range cmp.Items {
		if slices.ContainsFunc(it.Files, func(f struct {
			Path string `json:"path"`
		}) bool {
			return "/"+f.Path == bad
		}) {
			item = it
		}
	}
	m := b.merge(t, []copyItem{item}, nil, "wp_options")
	h.assert(t, "#259: a merge that breaks production fails and is put back", m.Status == "failed" && m.Restored && m.Stage == "verify", "merge: %+v", m)
	h.check(t, "#259: production serves the release it had", readlink("/srv/sites/"+f.fs+"/current"), before)
	h.check(t, "#259: production has its own options again", h.wp(f.fsu, f.fp, "option", "get", "blogdescription").Trim(), was)
	h.check(t, "#259: production answers again", h.get(f.fs, "/sample-page/").CodeStr(), "200")
}

// slowerCopy: a copy that is only slower stops the merge, unless it was asked
// to take one; it is then not put back for being slow. A copy that fails
// stops it all the same.
func (b *stagingBench) slowerCopy(t *testing.T) {
	h, f := b.f.h, b.f
	slow := "/wp-content/mu-plugins/cg-e2e-slow.php"
	const wait = "if (PHP_SAPI !== 'cli') { usleep(150000); }\n"
	h.mustWriteAs(t, b.cp+slow, "<?php "+wait, b.cu)
	defer h.remove(b.cp + slow)
	clean := h.undo("remove the merge test's slow plugin from production", func() { h.remove(f.fp + slow) })
	defer clean()
	item := func() copyItem {
		for _, it := range b.compare(t).Items {
			for _, f := range it.Files {
				if "/"+f.Path == slow {
					return it
				}
			}
		}
		return copyItem{}
	}
	before := readlink("/srv/sites/" + f.fs + "/current")
	m := b.merge(t, []copyItem{item()}, nil)
	h.assert(t, "#268: a slower copy stops the merge", m.Status == "blocked" && len(m.Guard.Broken) == 0, "merge: %+v", m)
	h.check(t, "#268: production is untouched", readlink("/srv/sites/"+f.fs+"/current"), before)
	h.assert(t, "#268: the reason names the page and its times", strings.Contains(m.reason, "/sample-page/") && strings.Contains(m.reason, " ms"), "reason: %q", m.reason)

	b.slower = true
	defer func() { b.slower = false }()
	m = b.merge(t, []copyItem{item()}, nil)
	h.check(t, "#268: a merge asked to take a slower copy goes in, and stays", m.Status+" "+m.Undo, "done yes")
	h.assert(t, "#268: production has the slower code", exists(b.pp+slow), "no %s", b.pp+slow)
	h.check(t, "#268: production answers after it", h.get(f.fs, "/sample-page/").CodeStr(), "200")
	h.check(t, "#268: it is undone", b.undo(t, m).Status, "undone")
	h.assert(t, "#268: undoing takes the slower code away", !exists(b.pp+slow), "%s is still there", b.pp+slow)

	before = readlink("/srv/sites/" + f.fs + "/current")
	h.mustWriteAs(t, b.cp+slow, "<?php if (PHP_SAPI !== 'cli') { http_response_code(500); exit; }\n", b.cu)
	m = b.merge(t, []copyItem{item()}, nil)
	h.assert(t, "#268: a copy that fails stops the merge all the same", m.Status == "blocked" && slices.Equal(m.Guard.Broken, []string{"/sample-page/"}), "merge: %+v", m)
	h.check(t, "#268: production serves the release it had", readlink("/srv/sites/"+f.fs+"/current"), before)
}

// update: news from production come to the copy, which keeps its own work and
// its address, or starts afresh.
func (b *stagingBench) update(t *testing.T) {
	h, f := b.f.h, b.f
	news, mine := "/cg-e2e-news.txt", "/cg-e2e-mine.txt"
	h.mustWriteAs(t, b.pp+news, "news\n", f.fsu)
	h.mustWriteAs(t, b.cp+mine, "mine\n", b.cu)
	defer h.remove(b.pp + news)
	home := h.wp(b.cu, b.cp, "option", "get", "home").Trim()
	was := h.wp(f.fsu, f.fp, "option", "get", "blogdescription").Trim()
	h.wp(f.fsu, f.fp, "option", "update", "blogdescription", "news from production")
	defer h.wp(f.fsu, f.fp, "option", "update", "blogdescription", was)
	_, out := h.api.post(b.url("/update"), `{"mode":"keep","database":true}`)
	h.check(t, "#259: the copy is updated from production", h.api.waitTask(taskID(out), 600*time.Second), "succeeded")
	h.check(t, "#259: the copy has production's file and its own", readTrim(b.cp+news)+" "+readTrim(b.cp+mine), "news mine")
	h.check(t, "#259: the copy has production's database at its own address",
		h.wp(b.cu, b.cp, "option", "get", "blogdescription").Trim()+" "+h.wp(b.cu, b.cp, "option", "get", "home").Trim(), "news from production "+home)
	h.check(t, "#259: starting afresh asks for the copy's domain", code(h.api.post(b.url("/update"), `{"mode":"fresh"}`)), "400")
	_, out = h.api.post(b.url("/update"), map[string]any{"mode": "fresh", "database": true, "confirm": b.dom})
	h.check(t, "#259: the copy starts afresh from production", h.api.waitTask(taskID(out), 600*time.Second), "succeeded")
	h.check(t, "#259: a fresh copy differs in nothing", b.compare(t).sides(), "")
	_, user, pass := h.stagingLogin(b)
	r := h.get(b.dom, "/sample-page/", "Authorization", "Basic "+b64([]byte(user+":"+pass)))
	h.check(t, "#259: the updated copy answers with the password it had", r.CodeStr(), "200")
	if left, _ := filepath.Glob("/var/lib/cloudground-agent/staging/*/merge-*"); len(left) > 1 {
		t.Logf("merges kept: %v", left)
	}
	_ = os.Remove(b.cp + mine)
}

func (h *harness) stagingLogin(b *stagingBench) (url, user, pass string) {
	_, out := h.api.get(b.url("/credentials"))
	return jsonField(out, "url"), jsonField(out, "user"), jsonField(out, "password")
}
