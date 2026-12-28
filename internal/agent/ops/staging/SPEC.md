# `internal/agent/ops/staging` — staging copies (specification)

A staging site is an ordinary site (`sites` row, Unix user, tree, database,
PHP pool, vhost) whose `StagingOf` names its production site. This package
clones production into it, tells what each of the two changed since they last
matched, merges chosen pieces of the copy into production and undoes that,
and brings production into the copy again. A site can have several copies;
every method is about one. The older calls, from when a site had one copy,
list what differs and push tables (§3, §5, §6). The API owns the records, the
secrets, the measurements and the safety snapshot taken before a push
(Phase 0, R-0.10); the agent owns everything that touches the two sites, and
the policy that says which tables may never be pushed.

## 1. Methods

| Method | Params → Result | Table row |
|---|---|---|
| `CreateStaging` | `StagingParams{Production, Staging, DBPassword, ConnectorToken}` → `CreateSiteResult` | Sites, locks itself, 2 h |
| `StagingDiff` | `StagingParams{Production, Staging}` → `StagingDiffResult` | Sites, read-only, 15 min |
| `StagingTables` | `StagingParams{Production, Staging}` → `StagingTablesResult{Tables: [{Name, Protected, Reason}]}` | Sites, read-only, 2 min |
| `SyncStagingDatabase` | `SyncStagingDBParams{Production, Staging, Tables}` → `{"tables", "count"}` | Sites, locks itself, 2 h |
| `CompareStaging` | `StagingParams{Production, Staging}` → `StagingCompareResult` (§8) | Sites, read-only, 30 min |
| `PrepareStagingMerge` | `StagingMergeParams{Production, Staging, Merge, ReleaseID, Items, Tables}` → `StagingMergeResult{Release, Files, Media}` (§9.1) | Sites, locks itself, 1 h |
| `ApplyStagingMerge` | the same with `Part`: `media` or `database` (§9.2) | Sites, locks itself, 2 h |
| `SettleStagingMerge` | the same with `Outcome`: `merged`, `undone` or `dropped` (§9.4) | Sites, locks itself, 30 min |
| `UndoStagingMerge` | `StagingUndoParams{Production, Merge, ReleaseID, Checked}` → `StagingMergeResult` (§9.3) | Sites, production's lock, 2 h |
| `UpdateStaging` | `StagingUpdateParams{Production, Staging, Mode, Database}` → `StagingUpdateResult{Files, Tables}` (§10) | Sites, locks itself, 2 h |

Every method refuses (`invalid`) a pair where `Staging.StagingOf` is not
`Production.ID`, or where both name the same domain (the second lock would
wait on the first forever).

**Locks.** The two-site handlers take production's lock, then staging's, the
one order every handler uses. `CreateStaging` requires production to exist
(`LockLiveSite`) and takes staging's lock whatever its state: the staging
site is being made. `SyncStagingDatabase` requires both to exist. Inside the
locks only unlocked inner functions run (provisioning, teardown, render):
the lock is not reentrant, and a rollback that took staging's lock again
used to wait on itself forever.

**Selective push of files** is not here: it is a deploy of production with
`SourceSite` and `Overlay` (ops/release SPEC §3.5), which the API's safe push
runs. **Recreate** is the API's: `DeleteSite` of the old copy, a new record,
`CreateStaging`. **Delete** is `DeleteSite`; the staging password file
(`AuthFile`) is part of the site and goes with it (§5).

## 2. Create

1. **Refusals, before anything is made**: the pair check (§1); a WordPress
   production whose database is external (the copy would have no database of
   its own to point at) is `invalid`; so is a staging database name or user
   that is not a name the staging site may take (`internal/site.ClaimableBy`,
   Fase 9b: `^[a-z][a-z0-9_]{2,47}$`, never reserved, never another site's
   `site_<n>`; the API names the copy's `site_<staging id>`): both are wp-cli
   arguments (`config set DB_NAME`, `DB_USER`, step 8), and a value starting
   with `-` would be read as an option (R-10.5), which the shape excludes.
   Production's primary must be recorded as production's (ops/db SPEC §2).
   The check is repeated just before step 8. **Only the primary database is
   staged**: the clone copies production's primary into the copy's, a push
   (§6) moves tables of the copy's primary into production's (both checked
   against the record, after the pair's locks); a site's other databases are
   neither cloned nor pushed (internal/api SPEC §3.7). *Backlog (after the
   release, not in the rewrite plan):* an option to clone all of the site's
   databases into the copy (each under a name of the copy's own, rewritten
   where the application names them) and to push tables of any of them.
   The push's `blogPublic`/`setBlogPublic` (§6) were reviewed with it: the
   database is `db.ValidName`, the table `^[A-Za-z0-9_]{1,64}$`, both
   backquoted, and the values are placeholders; nothing to change.
2. **Skeleton**: the staging site is provisioned like a new site, without
   an application (a WordPress production is provisioned as a plain PHP
   site: the clone replaces the bootstrap). Provisioning refuses to start
   over anything that exists (user, root, database) and removes what it
   made if it fails.
3. **Rollback**: from here on, any failure tears the staging site down
   completely (vhost, pool, database, tree, user), as the caller of an
   unlocked teardown that already holds its lock.
4. **Files**: staging's `releases/initial` is replaced by a copy of
   production's live release, and staging's `shared/uploads` by a copy of
   production's, both with `sitefs.CopyTree` read through production's root
   descriptor: nothing is followed through a link, a link at the top of
   either source fails the clone, hard links become independent files, and
   every created entry belongs to the staging user.
5. **Layout links**: in the copy, `wp-config.php`, `wp-content/uploads` and
   `wp-content/object-cache.php`, where they are links, are made the
   relative links of the layout (ops/release SPEC §1) whatever production's
   pointed at. A relative link already resolves into staging's own
   `shared/`; an absolute one (a site built before R-2.3) would point at
   production's, and the edits below would then reach production's files.
6. **Configuration**: production's `shared/wp-config.php`, read without
   following a link at its name and required to be a regular file, becomes
   staging's (mode 0600, staging's user). A missing one is skipped; any
   other failure to read it fails the clone. Every name of production's is
   rewritten to staging's in the copy (the plain form of §4), so `WP_HOME`
   and `WP_SITEURL`, where defined, name staging. When the copy links the
   object cache drop-in, staging gets its own `shared/object-cache.php`.
7. **Database** (production's database enabled and local): production is
   dumped into a root-only file under the agent's work directory, imported
   into staging's database through the sandboxed client as an account
   scoped to that database, and the file removed.
8. **WordPress**, with wp-cli as the staging user on staging's live
   release:
   - `DB_NAME`, `DB_USER` set to staging's; `DB_PASSWORD` set from stdin
     (bare `--prompt`, which is how wp-cli reads the positional value of
     `config set`; a secret never reaches argv);
   - `WP_ENVIRONMENT_TYPE` = `staging`, `DISALLOW_INDEXING` = `true`;
   - `CLOUDGROUND_SITE_TOKEN` set from stdin to staging's own token or,
     when the API gave none and the copied config has one (`config has`),
     deleted, a failed delete failing the clone: staging never holds
     production's (the old clone ignored a failed delete);
   - `config shuffle-salts`: a staging compromise cannot forge production
     login cookies;
   - the URL rewrite (§4) from each of production's names, its domain and
     aliases, to staging's, over all tables, `--precise`. The domain alone
     was not enough: a site whose WordPress calls itself `www.<domain>`
     kept production's address, its pages loaded production's scripts and
     fonts (cross-origin modules, blocked) and its admin led to
     production's;
   - `blog_public` = `0`: WordPress then sends `noindex`.
9. **Finish**: the skeleton's ownership is re-asserted (`LockSkeleton`),
   staging's configuration is rendered with its own record — the password
   file and the internal key that lets the panel's own requests past it
   come from `Config.StagingAuthHash` (the vhost is root-only, 0600) — and
   the provisioned site is verified (user, live release, vhost, pool,
   database). The rendered files are returned for the API to record.

## 3. Diff

Production's and staging's live releases are walked through their root
descriptors (`sitefs.Walk`, nothing followed). Only regular files count;
`wp-content/uploads` and every `.git` directory are skipped. A file only on
staging is **added**, only on production **removed**; one on both is
**modified** when the sizes differ, or when the modification times differ
and the contents do not (SHA-256, both opened `O_NOFOLLOW` through their
roots; a file over 8 MiB with a different time is reported modified without
hashing). Each list is sorted and holds at most 1000 paths; a release of
50 000 files or more is not walked further. Either limit sets `Truncated`.

## 4. URL rewrite

`wp search-replace` of a site's address as `//<from>` and, as a second
pass, in its JSON-escaped form `\/\/<from>` (block attributes and other JSON
in post content store URLs that way, and a single pass left them pointing
at the other site). Both schemes are covered by the `//` form. With several
names to replace (a clone, §2.8), each gets its two passes, the longest
name first: a name that begins another (`example.com`, `example.com.au`)
would otherwise rewrite part of it.

## 5. Tables and the push policy

`StagingTables` lists staging's database tables (base tables and views,
from `information_schema`, as root). A table is **protected** — never
pushed over production — when its name, lowercased, is:

- a WordPress identity table: ends in `_users` or `_usermeta`;
- on a **store**, live store data: ends in `_posts`, `_postmeta`,
  `_comments`, `_commentmeta` (orders, order notes and reviews live there
  without HPOS), or contains `_wc_order`, `_woocommerce_order`,
  `_woocommerce_sessions`, `_actionscheduler_`, `_wc_customer_lookup`,
  `_woocommerce_payment_token`, `_woocommerce_downloadable_product_permissions`,
  `_wc_download_log`, `_wc_reserved_stock` or `_woocommerce_api_keys`.

Production is a store when it is a WooCommerce site, has the commerce
profile (which installs WooCommerce), or its database has a WooCommerce
table (a name containing `_woocommerce_` or `_wc_`: WooCommerce installed
by hand on a WordPress site). The old policy looked at the site type only,
and let a commerce-profile or hand-installed store push its orders,
customers and saved payment tokens away.

The policy is the agent's; the API asks for it with `StagingTables` and does
not keep a copy.

## 6. Push (SyncStagingDatabase)

1. **Refusals, before any database call**: the pair check; 1 to 1000 tables,
   each `^[A-Za-z0-9_]{1,64}$`, no duplicates; tables protected by the
   static policy (site type and profile); invalid database names.
2. **Locks**: production's, then staging's, both live.
3. **Checks**: every table exists in staging's database (`not_found`
   otherwise); none is protected by the full policy (§5, which reads
   production's table list).
4. **Dump** the selected staging tables into a root-only file.
5. **Replace** (ops/db): production's database is saved whole, the dump is
   imported over it (the other tables stay); a failure here or in any later
   step puts production back exactly as it was.
6. **WordPress**: the URL rewrite (§4) from staging's domain to the name
   production's WordPress gives itself, limited to the pushed tables
   (named, with `--all-tables`: without it wp-cli leaves out the names WordPress
   itself does not know, every plugin's table), `--skip-columns=guid`, as production's user. That name is read before
   the import: the host of `wp option get home --skip-plugins
   --skip-themes` (the last output line that is a URL, as a plugin may
   print around it), when it is one of production's names; otherwise the
   canonical host, otherwise the domain. Rewritten to the bare domain, a
   site whose WordPress and canonical host are `www.<domain>` redirected
   between the two names forever. Then, for each pushed `*_options` table, production's
   own `blog_public` value, read before the import, is written back:
   staging's is `0`, and pushing settings used to de-index production.
7. **Commit**, then **refresh** production (ops/wp `Refresh`): its object
   cache is flushed through its own PHP workers and its PHP reloaded, so the
   pushed rows are what the site serves. Without it, APCu kept serving the
   options and terms from before the push. A failed refresh is logged; the
   push stands.

The API takes and restore-tests the safety snapshot before calling, under
its backup slot (R-0.10), and purges the page cache afterwards.

## 7. Records

To say who changed what, the agent remembers how a copy and production were
when they last matched. The records are root's, under
`/var/lib/cloudground-agent/staging/<site id>/` (`Records`; directories 0700,
files 0600, written whole beside and renamed): someone who can edit a site's
files cannot edit what a merge or its undoing will do as root. They go with
the site (`DeleteSite`, ops/sites).

- **`<copy id>/baseline.gz`**: `at`, `tables_at` (the database's own moment:
  an update can leave the database alone), `by` (the merge that wrote it last,
  0 for a clone or an update), every file as size, modification time and
  SHA-256 (none for uploads and files over 8 MiB), the version of WordPress and of each plugin and theme, and for each
  table a checksum on each side. Both, because the copy's rows carry its own
  addresses and differ from production's from the start. Written after a
  clone, an update and a merge. A tree past the walk's bound gets none: a
  partial one would call every file past it new.
- **`<production id>/merge-<n>/`**: what merge n does and what it replaced
  (§9): `plan.json` (each file as it was and as the merge leaves it, and the
  tables' checksums right after the push), `files/`, `tables.sql`, and the
  copy's `baseline.gz` as it was before.

A copy made before v1.2.0 has no baseline until it is started over (§10).

A table's **checksum** is the count of its rows and the sum of each row's
CRC32, whatever their order: enough to see a change, no proof against someone
hiding one. Of `*_options` only names and values count, without transients
and the options WordPress rewrites all day (`cron`, `rewrite_rules`,
`recently_activated`, …): a copy nobody touched would always look changed.

## 8. Compare

The files of a site are those of its live release and its uploads
(`shared/uploads`), under one set of names. What a site writes by itself is
left out: caches, logs, updates in progress, the panel's connector,
Elementor's generated stylesheets; `.git` too. So is `wp-config.php` at the
top, even as a file in place of the link to the site's own: it has that site's
database and keys. A file is unchanged when its
size and time are the recorded ones, or its content is (SHA-256, up to 8 MiB).
Uploads are told by size and time alone: reading years of them would take
longer than anyone waits, and what copies one keeps its time.

### 8.1 Items

Files are told by what a person thinks of: WordPress itself (`core`: `wp-admin`,
`wp-includes`, its files at the top), each plugin (`plugin:<folder>`), each
theme (`theme:<folder>`), each month of uploads or folder of them
(`media:<dir>`), and every other folder (`files:<dir>`; outside WordPress only
these and media). WordPress and a plugin are **whole**: half of one would not
work, so they are merged all together; the rest can be merged but for some
files. A plugin's or theme's name and version are read from its header, never
by running it.

### 8.2 Sides

With a baseline, each file was added, modified or removed on the copy, on
production, on both or on neither. An item changed only on the copy or only on
production says so. A whole item changed on both is one item, `both`, and
needs a person's answer. A folder is `both` only when the same file changed on
both; otherwise its two halves are an item each, because they do not touch.

Without a baseline nothing says who changed what: whatever differs is `both`,
but a file that only production has is production's. Taken for a removal
made on the copy, it would delete the uploads visitors made since.

Each item carries a **digest** of its files on both sides. A merge names the
item with it, so what is merged is what was looked at.

### 8.3 Tables and bounds

Each of the copy's tables, with the push policy (§5) and the side it changed
on, `content`, `settings` or `other`, and the rows on each side when the copy
changed it. Protected ones are listed and not read. At most 400 items, 200 files
listed in each, and the walk's own bounds; `truncated` says it was cut. A
merge works on the whole of an item, listed or not.

## 9. Merge

Four calls, because Performance Guard and the release's promotion, between
them, are the panel's. Production is untouched until the release is promoted
or a part is applied.

### 9.1 Prepare

Refused when the walk of the code was cut on either side and code was chosen
(400): half of a plugin would go in; uploads and tables still can. Under both
locks: the push policy for the tables; the comparison again, where
an item whose digest is not the one asked for, or that is gone, is a conflict
(`staging.changed`, with its name). Then the plan: each file with what it will
be, or that it goes; for a whole item production's becomes the copy's,
whichever side a file changed on, otherwise only what the copy changed, but
for the files left out. Production's version of each file is copied to
`files/`. With code among them, the release `ReleaseID` is built from
production's live release with those files changed (ops/release `BuildEdited`),
owned by production's user. A failure leaves neither folder nor release.
Repeated, it starts over.

### 9.2 Apply

`media`: the planned uploads are copied into production's, or removed; one that
changed on the copy since the plan is a conflict, and so is one production
changed (`staging.changed`): what was kept of it is not what would be lost.
`database`: production's own
tables are dumped to `tables.sql` first, and that dump restored once in a
throwaway database to know it can be; only then the copy's are pushed (§6,
steps 4 to 7). A table production lacks is noted, for the undo to drop. The
tables' checksums are read around the push and kept in the plan: a row a
visitor writes while the merge is verified is production's change. Both
parts can be repeated: the dump has its name only once whole, so a repeat never
keeps the copy's rows as production's. A file takes its place in one rename from
`.cg-merge-tmp` beside it; one an agent that died left there is removed by the
next call on that folder (apply, undo, a copy's update), and is never part of a
comparison. No folder on a file's way may be a link (`SubStrict`): a site's own
could lead into its `.ssh`.

### 9.3 Undo

Each file is the merge's, the one from before (the merge or an earlier undo
stopped half way), or neither: production changed it since, and that change
would be lost. A person's undo (`Checked` false) is then refused
(`staging.undoChanged`, with the path); the merge's own way back (`Checked`)
leaves that upload as it is and puts back the others. Tables are not checked,
and the panel says so before asking. With `ReleaseID`, the release with production's own code is built first
(it can fail with nothing changed), from the live one, so what production
changed elsewhere stays; without it the caller goes back to a release itself.
Then uploads go back, then the tables, in one import that puts everything back
if it fails. It can be repeated. A merge whose folder is gone is
`staging.mergeGone`.

### 9.4 Settle

- `merged`: the baseline takes what was merged, tables by the checksums of the
  push (§9.2) (not for a copy without one: it
  would cover a part), the old one kept in the merge's folder; the folders of
  production's older merges go, because only the newest can be undone.
- `undone`: the baseline from before comes back, if this merge wrote the last
  one; the folder goes.
- `dropped`: the folder goes. Production never changed, or can no longer be
  put back.

## 10. Update

Brings production's files, and its database when asked, into the copy as it
is: its user, address, password, certificate, keys and `wp-config.php` stay.

- `keep`: only what changed on production alone. What the copy changed stays,
  and so does the whole of a plugin both changed: the next merge will ask.
  Needs a baseline (`staging.noBaseline`).
- `fresh`: everything becomes production's again, the database included, and
  the baseline is written anew.

A site past the walk's bounds is refused: a missing name would prove nothing.
The database is replaced whole, in one import, with the address rewritten and
`blog_public` 0 as in a clone (§2.8). Precompressed assets are made again, and
the copy's caches refreshed. It can be repeated: it starts from what differs
then.

## 11. Verification

Unit (`staging_test.go`, Linux): the pair checks; the clone's links
relative and resolving inside staging, production's config unchanged; the
policy for each kind of store; a push rejected before any database call;
a clone's rewrite of every production name, longest first, in the
database and in the copied `wp-config.php`; a push's URL rewrite in both
forms to the name production's WordPress gives itself (www, a path, noise
around it, no answer, a failed read, a foreign host), `blog_public` written
back, the refresh called; a failed rewrite rolls production back; the diff's three lists.
Agent (`internal/agent`): rollback without deadlock; a planted link at
production's uploads fails the clone and leaves nothing; lock ordering on a
deleted site; the password file removed with the site.
e2e (`features_test.go`): the R-2.3 layout checks, password protection and
the internal key, diff, safe push, recreate, and the R-3.3 checks in
PARITY.md. Merges (`merge_test.go`, Linux): each side's changes told apart,
with and without a baseline; a merge in and out with a file left, uploads
added and removed, tables; what changed since refused; the update's two modes.
e2e (`staging_copies_test.go`, `wordpress staging merge`): the same on a real
WordPress, with the measurements.
