package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

func copiesOf(t *testing.T, c *client, prod state.Site) copiesView {
	t.Helper()
	resp, body := c.do("GET", fmt.Sprintf("/api/sites/%d/stagings", prod.ID), nil)
	var out copiesView
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
		t.Fatalf("copies = %d %s", resp.StatusCode, body)
	}
	return out
}

func TestSeveralStagingCopies(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	prod := seedActiveSite(t, s, "shop.example.com", state.SiteStatic, "", 0)
	base := fmt.Sprintf("/api/sites/%d/stagings", prod.ID)
	add := func(name, label string, want int) {
		t.Helper()
		if resp, body := c.do("POST", base, map[string]string{"name": name, "label": label}); resp.StatusCode != want {
			t.Fatalf("copy %q at %q = %d %s, want %d", name, label, resp.StatusCode, body, want)
		}
		waitForTasks(t, s)
	}
	if v := copiesOf(t, c, prod); len(v.Copies) != 0 || v.Max != maxStagingCopies {
		t.Fatalf("a site with none = %+v", v)
	}
	for _, label := range []string{"Upper", "-a", "a-", "a.b", strings.Repeat("a", 31)} {
		add("x", label, http.StatusBadRequest)
	}
	add(strings.Repeat("n", 61), "", http.StatusBadRequest)
	add("  New design ", "new-design", http.StatusAccepted)
	add("again", "new-design", http.StatusConflict)
	add("", "", http.StatusAccepted)

	v := copiesOf(t, c, prod)
	if len(v.Copies) != 2 || v.Copies[0].Name != "New design" || v.Copies[0].Domain != "staging-new-design.shop.example.com" ||
		v.Copies[1].Name != state.DefaultCopyName || v.Copies[1].Domain != "staging.shop.example.com" ||
		v.Copies[0].Status != state.SiteActive || v.Copies[0].Busy != "" || v.Copies[0].DiskBytes != -1 {
		t.Fatalf("copies = %+v", v)
	}
	// Each is a site of its own.
	a, _ := s.Store.GetSite(v.Copies[0].ID)
	b, _ := s.Store.GetSite(v.Copies[1].ID)
	if a.SystemUser == b.SystemUser || a.RootPath == b.RootPath || a.Config.StagingAuthHash == b.Config.StagingAuthHash {
		t.Fatalf("two copies share something: %+v %+v", a, b)
	}

	// The old routes act on staging.<domain>, and a reclone keeps the rest.
	one := fmt.Sprintf("%s/%d", base, a.ID)
	if resp, body := c.do("PATCH", one, map[string]string{"name": "Redesign"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("rename = %d %s", resp.StatusCode, body)
	}
	if resp, body := c.do("POST", fmt.Sprintf("/api/sites/%d/staging/recreate", prod.ID), nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("recreate = %d %s", resp.StatusCode, body)
	}
	waitForTasks(t, s)
	v = copiesOf(t, c, prod)
	if len(v.Copies) != 2 || v.Copies[0].ID != a.ID || v.Copies[0].Name != "Redesign" || v.Copies[1].ID == b.ID || v.Copies[1].Domain != b.Domain {
		t.Fatalf("after a reclone = %+v", v)
	}
	resp, body := c.do("GET", one+"/credentials", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "https://staging-new-design.shop.example.com/") {
		t.Fatalf("credentials = %d %s", resp.StatusCode, body)
	}

	// Another site's number does not reach it.
	other := seedActiveSite(t, s, "other.example.com", state.SiteStatic, "", 0)
	for _, path := range []string{fmt.Sprintf("/api/sites/%d/stagings/%d/merges", other.ID, a.ID), fmt.Sprintf("%s/%d/merges", base, other.ID)} {
		if resp, body := c.do("GET", path, nil); resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "staging copy not found") {
			t.Fatalf("GET %s = %d %s", path, resp.StatusCode, body)
		}
	}

	for i := len(v.Copies); i < maxStagingCopies; i++ {
		add("", fmt.Sprintf("n%d", i), http.StatusAccepted)
	}
	add("one too many", "more", http.StatusConflict)

	// Deleting the site takes them all.
	agent.forget()
	if resp, body := c.do("DELETE", fmt.Sprintf("/api/sites/%d", prod.ID), nil); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	waitForTasks(t, s)
	if left, err := s.Store.StagingSitesFor(prod.ID); err != nil || len(left) != 0 {
		t.Fatalf("copies left behind: %v %v", left, err)
	}
	if n := agent.count(agentrpc.DeleteSite.Name()); n < maxStagingCopies+1 {
		t.Fatalf("%d sites removed", n)
	}
}

func TestCompareAndUpdateACopy(t *testing.T) {
	s, agent, ts := testServer(t)
	c := setupAdmin(t, s, ts)
	prod, stg := safePushSites(t, s)
	base := fmt.Sprintf("/api/sites/%d/stagings/%d", prod.ID, stg.ID)
	agent.setResult(agentrpc.CompareStaging.Name(), rpc.StagingCompareResult{Items: []rpc.StagingItem{
		{ID: "core", Side: "copy", Digest: "x"}, {ID: "plugin:a", Side: "both"}, {ID: "plugin:b", Side: "production"}, {ID: "plugin:c", Side: "copy"}}})
	resp, body := c.do("GET", base+"/compare", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"digest":"x"`) || !strings.Contains(string(body), `"tables":[]`) {
		t.Fatalf("compare = %d %s", resp.StatusCode, body)
	}
	was := copiesOf(t, c, prod).Copies[0]
	if was.Changes == nil || was.Changes.Copy != 2 || was.Changes.Production != 1 || was.Changes.Both != 1 {
		t.Fatalf("counted %+v", was.Changes)
	}

	for _, body := range []map[string]any{{"mode": "some"}, {"mode": "fresh"}, {"mode": "fresh", "confirm": prod.Domain}} {
		if resp, out := c.do("POST", base+"/update", body); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("update %v = %d %s", body, resp.StatusCode, out)
		}
	}
	if resp, out := c.do("POST", base+"/update", map[string]any{"mode": "fresh", "database": true, "confirm": stg.Domain}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("update = %d %s", resp.StatusCode, out)
	}
	waitForTasks(t, s)
	p := agent.last(agentrpc.UpdateStaging.Name()).(rpc.StagingUpdateParams)
	if p.Mode != "fresh" || !p.Database || p.Staging.ID != stg.ID {
		t.Fatalf("asked for %+v", p)
	}
	if now := copiesOf(t, c, prod).Copies[0]; now.Changes != nil || !now.SyncedAt.After(was.SyncedAt) {
		t.Fatalf("after the update %+v", now)
	}
}
