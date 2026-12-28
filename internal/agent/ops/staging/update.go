package staging

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cloudground-it/cloudground/internal/agent/ops/db"
	"github.com/cloudground-it/cloudground/internal/agent/ops/release"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
	"github.com/cloudground-it/cloudground/internal/state"
)

// Update brings production's state into the copy, in place (SPEC §10): its
// user, address, password, certificate, keys and wp-config.php stay. It can
// be repeated: it starts from what differs then.
func (o *Ops) Update(ctx context.Context, p rpc.StagingUpdateParams) (rpc.StagingUpdateResult, error) {
	var res rpc.StagingUpdateResult
	prod, stg := p.Production, p.Staging
	if err := pair(prod, stg); err != nil {
		return res, err
	}
	fresh := p.Mode == "fresh"
	database := (fresh || p.Database) && localDB(prod)
	unlock, err := o.lockPair(prod, stg)
	if err != nil {
		return res, err
	}
	defer unlock()
	if database {
		if err := o.checkDatabases(ctx, prod, stg); err != nil {
			return res, err
		}
	}
	c, done, err := o.look(prod, stg)
	if err != nil {
		return res, err
	}
	defer done()
	if !fresh && c.base == nil {
		return res, &agentrpc.Error{Code: agentrpc.CodeInvalid, Key: "staging.noBaseline",
			Message: "nothing records what this copy and production had in common: start over from production instead"}
	}
	if c.prod.full || c.stg.full {
		return res, agentrpc.Invalid("the site has too many files to update a copy of it")
	}

	for _, n := range c.stg.temps {
		if err := c.stg.r.RemoveAll(c.stg.rel(n)); err != nil {
			return res, confined(err)
		}
	}
	names := c.incoming(fresh)
	for _, n := range names {
		if _, ok := c.prod.get(n); ok {
			err = put(c.prod.r, c.prod.rel(n), c.stg.r, c.stg.rel(n))
		} else {
			top := c.stg.live
			if isMedia(n) {
				top = sharedUploads
			}
			err = drop(c.stg.r, c.stg.rel(n), top)
		}
		if err != nil {
			return res, fmt.Errorf("update %s: %w", n, err)
		}
	}
	res.Files = len(names)
	if _, err := release.RefreshPrecompressed(ctx, c.stg.r, runtime.GOMAXPROCS(0)); err != nil {
		return res, err
	}
	var tables map[string]string
	if database {
		if tables, err = o.checksums(ctx, prod); err != nil {
			return res, err
		}
		if err := o.replaceDatabase(ctx, prod, stg); err != nil {
			return res, err
		}
		res.Tables = len(tables)
	}
	o.refresh(ctx, stg)
	if o.Records == "" {
		return res, nil
	}

	if fresh {
		if err := o.record(ctx, prod, stg, tables); err != nil {
			return res, err
		}
		return res, nil
	}
	c.prod.sumNamed(names)
	for _, n := range names {
		if now, ok := c.prod.get(n); ok {
			c.base.Files[n] = now
		} else {
			delete(c.base.Files, n)
		}
	}
	for _, it := range c.items {
		if it.side == onProduction && it.group != "files" && it.group != "media" {
			if _, v := c.prod.describe(it.unit); v != "" {
				c.base.Versions[it.id] = v
			} else {
				delete(c.base.Versions, it.id)
			}
		}
	}
	if database {
		if c.base.Tables, err = o.tableBases(ctx, stg, tables); err != nil {
			return res, err
		}
		c.base.TablesAt = time.Now().UTC()
	}
	c.base.By = 0
	return res, c.base.write(o.baselinePath(stg.ID))
}

// incoming are the files an update changes in the copy: all that differ,
// or only what the copy left alone. A plugin both changed stays the
// copy's: a merge will ask about it.
func (c *comparison) incoming(fresh bool) []string {
	var out []string
	for _, it := range c.items {
		if !fresh && (it.side == onCopy || it.side == onBoth && it.whole) {
			continue
		}
		for _, ch := range it.changes {
			if fresh || ch.copy == "" {
				out = append(out, ch.path)
			}
		}
	}
	return out
}

// sumNamed fills in the sums of names.
func (s *side) sumNamed(names []string) {
	for _, n := range names {
		s.sum(n)
	}
}

// replaceDatabase makes the copy's database production's, with the copy's
// address and no indexing; a failure leaves it as it was.
func (o *Ops) replaceDatabase(ctx context.Context, prod, stg state.Site) error {
	if err := os.MkdirAll(o.WorkDir, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(o.WorkDir, "staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dump := filepath.Join(dir, "production.sql")
	if err := o.DB.DumpFile(ctx, prod.Config.Database.Name, dump); err != nil {
		return fmt.Errorf("dump production's database: %w", err)
	}
	tx, err := o.DB.Replace(ctx, stg.Config.Database.Name, dump, db.Fresh)
	if err != nil {
		return fmt.Errorf("import production's database: %w", err)
	}
	if isWordPress(prod) {
		if err := o.address(ctx, prod, stg); err != nil {
			return tx.Rollback(err)
		}
	}
	tx.Commit()
	return nil
}

// checksums are those of every table of a site a merge could name.
func (o *Ops) checksums(ctx context.Context, s state.Site) (map[string]string, error) {
	names, err := o.DB.TableNames(ctx, s.Config.Database.Name)
	if err != nil {
		return nil, fmt.Errorf("list the tables of %s: %w", s.Domain, err)
	}
	out := map[string]string{}
	for _, n := range names {
		if !tableRe.MatchString(n) {
			continue
		}
		if out[n], err = o.checksum(ctx, s.Config.Database.Name, n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// tableBases pairs production's checksums, read before its database was
// dumped, with the copy's now. A row production wrote in between shows as a
// change of production's, which it is.
func (o *Ops) tableBases(ctx context.Context, stg state.Site, production map[string]string) (map[string]tableBase, error) {
	ours, err := o.checksums(ctx, stg)
	if err != nil {
		return nil, err
	}
	out := map[string]tableBase{}
	for n, sum := range ours {
		out[n] = tableBase{Copy: sum, Production: production[n]}
	}
	return out, nil
}

// record writes what the copy has now as what it and production match in:
// just cloned, or started over. tables are production's checksums from
// before its database was dumped, nil when it was not.
func (o *Ops) record(ctx context.Context, prod, stg state.Site, tables map[string]string) error {
	r, err := o.Open(stg)
	if err != nil {
		return err
	}
	defer r.Close()
	s, err := look(r)
	if err != nil {
		return err
	}
	if s.full {
		// A partial record would call every file past it new.
		return os.RemoveAll(o.baselinePath(stg.ID))
	}
	s.sumAll()
	now := time.Now().UTC()
	b := baseline{At: now, TablesAt: now, Files: maps.Clone(s.files), Versions: s.versions(isWordPress(prod)), Tables: map[string]tableBase{}}
	if tables != nil {
		if b.Tables, err = o.tableBases(ctx, stg, tables); err != nil {
			return err
		}
	}
	return b.write(o.baselinePath(stg.ID))
}

// address gives a cloned database the copy's address in place of every
// name of production's, and keeps it out of the search engines (SPEC §2.8).
func (o *Ops) address(ctx context.Context, prod, stg state.Site) error {
	// Every name of production's, its aliases too: WordPress may call
	// itself www.<domain>, and links may use any of them.
	if err := o.rewriteURLs(ctx, stg, hosts(prod, stg.Domain), strings.ToLower(stg.Domain), "--all-tables", "--precise"); err != nil {
		return fmt.Errorf("staging address: %w", err)
	}
	if err := o.wp(ctx, stg, "", "option", "update", "blog_public", "0"); err != nil {
		return fmt.Errorf("staging noindex: %w", err)
	}
	return nil
}
