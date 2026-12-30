# Changelog

What changes in each CloudGround release, newest first. Every release has a heading of the form
`## vX.Y.Z`: the panel's update notice links straight to it, so the heading carries the tag and
nothing else.

Entries say what a person running the panel will notice. The reasons and the measurements are in
the commits.

## v1.3.1

- **fewer emails about vulnerable plugins**: the same alert came back every six hours, once per site,
  until the plugin was updated. Now it's sent when the vulnerability is found, then once a week while
  it's still there, with all your sites in one message. The other alerts still come back every six hours.
- **an alert goes away once you've updated**: a WordPress update made from the panel is followed by a new
  vulnerability check, instead of waiting for the next day's. If you update from WordPress itself, the
  panel checks again before it sends a reminder.

## v1.3.0

- **a merge can take a slower copy from the start**: a finished site is always slower than the nearly
  empty one it replaces, so the merge had to be stopped once before you could choose Merge anyway. The
  merge window now has a box for it. A page of the copy that gives errors stops the merge all the same.
- **a stopped merge says why in plain words**: which page is slower and by how much, or which one gives
  errors, on the page and in the alert's email.
- the notice of a task that failed gives the reason in your language, no longer in English.
- **no more false PHP alerts**: a site whose PHP was reloading for an instant, as after a panel update,
  was reported as failed.

## v1.2.1

- **a merge takes as many database tables as the site has**: it stopped at 50, fewer than a WordPress
  with a few plugins, and said so only after you confirmed. The same goes for copying tables from
  staging to the live site.
- **merged plugin tables get the live site's address**: when you merged database tables, those that
  belong to a plugin kept the staging address in their rows, and a merge of plugin tables alone failed.
  If you merged or copied plugin tables with an earlier version, look for the staging address in the
  live site's database: Quarry's search and replace changes it.
- **email works on port 465 with STARTTLS chosen**: that port wants TLS from the start, so nothing was
  sent, alerts included. The panel now connects the right way, and the form tells you when the port and
  the security don't match.
- an email error says when the server never answered, instead of just "EOF".

## v1.2.0

- **a site can have up to five staging copies**, each with its own name and address: one for a
  redesign, one for an update to try. The Staging page lists them, and each has a page of its own.
- **you choose what goes from a copy to the live site**: the page shows what changed in the copy, by
  plugin, theme, month of uploads and database table, and what the live site changed meanwhile. What
  changed on both sides asks you which version stays. Merging leaves the rest of the live site alone.
- **a merge that goes wrong puts everything back**: the pages are measured first, and the merge stops
  if the copy does worse. Afterwards the live site is checked, and if a page gives errors it didn't
  give before, files, uploads and tables all go back as they were. You can also undo the last merge
  yourself, for 14 days. No backup repository is needed for this.
- **a copy can be brought up to date from the live site** without losing the work done in it, or
  started over. It keeps its address, password and certificate.
- **restart the server from the panel**: Services has a Restart server button, and says when an update
  is waiting for one. The panel follows the restart until the server answers again.
- **schedule a restart**, for tonight or another day. Running backups and updates finish first, and
  if they take over an hour the restart is skipped and an alert says why.
- **"Update now" shows only when there is a new version**: Settings says which version runs, whether
  there is a newer one and when that was last checked. "Check now" looks right away. While the
  panel updates, a dialog follows it until the new version answers.

Before this release the whole code was read again, looking for ways in and for lost data. These
fixes come from there, and most of them concern every version up to v1.1.3:

- **stopping a database import can no longer empty the site's database**: if the job was stopped, or
  the panel restarted, just as the safety copy of the database was about to start, CloudGround took
  an empty copy for a good one and put that back. SQL imports, database restores and the push of
  staging tables were affected. Now the job stops and nothing changes.
- **backups include the database's procedures, functions and events**: they were left out without a
  word, so a restore lost them. WordPress itself has none; some plugins and custom sites do.
- **a certificate nginx cannot use is refused when you add it**, with the reason, and the previous
  one stays. A key that was too short passed the panel's check and then stopped every change to
  every site.
- **a site's own code can no longer read its git deploy key**, or run anything during a deploy.
- **SFTP that is off stays off**: of two sites created at the same moment, one could accept its SFTP
  keys although the panel said SFTP was off. The update closes it again on the sites you have.
- **a PostgreSQL restore that is cut short changes nothing**: it could keep half of the data and say
  it went well.
- **a backup repository's password stays hidden when it has an @ in it**: accounts that can only
  look saw part of it.
- **a move from an old server that stops answering ends by itself** after three minutes, instead of
  holding the site until a restart.
- **codes of the WordPress two-factor sign-in are counted one by one**, also when many arrive
  together.
- **an update of Ubuntu's packages no longer interrupts a git deploy or a shell session**: the system
  could restart them halfway.
- **the first sites of a new server can be created at the same time**: MariaDB restarts once with the
  first database, and a site created just then failed.
- **the panel opens faster from far away**: its own port, 8443, now speaks HTTP/2.

The security findings are listed in `docs/security-model.md`, under "Findings of the third review".

**After updating, take a new backup** of the sites whose database has procedures, functions or
events: the backups you already have lack them. If you don't know, run "Back up now" on each site.

**A staging copy made before this update** stays, under the name "Staging". CloudGround has no record
of how it started, so it asks you about nearly every difference: answer them, or open the copy,
choose Update copy and start over from the live site. `cgctl safe-push` and the API routes for
staging work as before, on the copy at `staging.<domain>`.

**Upgrading from v1.1.3** is one update, from the panel or with `cgctl update`. HTTP/2 on port 8443
and the protection of deploys from Ubuntu's updates come with the installer: on a server you already
have, run `cgctl install` as root to get them.

## v1.1.3

- **after a WordPress update, browsers get the new version's styles and scripts**: the server
  went on sending the compressed copies made when the site was created or deployed, so wp-admin
  could mix two versions. With WordPress 7.2 the icons of the admin bar showed twice. The copies
  now follow every core update, from wp-admin, automatic or from the panel.
- **built with Go 1.26.12**, for four security fixes in Go's `net/http` (GO-2026-7037,
  GO-2026-7049, GO-2026-7051, GO-2026-7052).

**Sites already updated** are repaired by themselves within minutes of this update. A browser that
kept the old files may need one forced reload (Ctrl+Shift+R, or Cmd+Shift+R on a Mac).

## v1.1.2

- **SFTP and the SSH shell of a staging copy work when you turn them on**: a copy showed them on,
  as on the live site, but the server had made it without either, so every login was refused. A
  new copy now starts with both off, like a new site, and without the live site's keys: turn on
  what you need from the copy's SSH page and add your keys there.

**A staging copy made before this update** still shows them on: turn SFTP and the shell off and
on again from the copy's SSH page, or recreate the copy.

## v1.1.1

- **a staging copy of a site that uses `www.` works**: when WordPress called itself
  `www.<domain>`, the copy kept that address. Its pages loaded scripts and fonts from the live
  site, which the browser blocks, so they stayed blank, and its admin led to the live site's.
  The copy now gets its own address for every name of the site, `www.` and the other aliases
  included, in the database and in `wp-config.php`.
- **pushing tables from staging keeps the live site's address**: a push wrote back the bare
  domain, even on a site whose address is `www.<domain>`. With the settings table among those
  pushed, the site would redirect between the two names without end. A push now uses the
  address the live WordPress has.
- **a site icon the browser cannot draw no longer shows as a broken image**: an SVG icon saved
  with the wrong characters stopped the panel from looking further, and the site list showed a
  broken image for hours. The panel now skips an SVG that is not valid and uses the site's next
  icon, such as its ICO or PNG. If the browser still cannot draw the icon, the panel shows the
  site type's icon.
- updated: Nuxt 4.7.1, Nuxt UI 4.13.1, @nuxtjs/i18n 10.7, VueUse 15.1, CodeMirror, the MySQL
  driver 1.11, pkg/sftp 1.13.13.

**A staging copy made before this update** keeps the wrong address: recreate it from the site's
Staging page after updating. **Upgrading from v1.1.0** is one update, from the panel or with
`cgctl update`.

## v1.1.0

- **each site shows its own icon**: the site list has a column with the icon a browser shows for
  the site, and the site's page shows it next to the domain. A site without one, or one that is not
  active, shows the icon of its type. The panel reads it through the server's own nginx, so it
  shows before the domain points here, and checks that it is an image before showing it.
- **the Services page lines up**: the reboot notice no longer sits on the updates table, and the
  runtimes are a table like the services above them.
- **built with Go 1.26.11**, for GO-2026-6859 in Go's `net/http`: an HTTP/1 server could crash
  when a request body went over its limit while the answer's headers were being written.
- updated: Nuxt UI 4.13, Nuxt 4.6.4, Vue 3.5.46, Tailwind CSS 4.3.5, pgx 5.13, the MySQL driver
  1.10.2, SQLite 1.62, golang.org/x/crypto 0.59.

**Upgrading from v1.0.3** is one update, from the panel or with `cgctl update`.

## v1.0.3

- **the Plugins page works on sites with Elementor**: it said "Could not list plugins and themes",
  because Elementor prints a PHP notice after wp-cli's answer. The panel now reads the list around
  any notice a plugin prints. The same fix covers the WordPress version, the one-click login and
  the count after a search and replace.
- **the admin password chosen when creating a WordPress site signs in**: a password with `'`, `"`
  or `\` was refused at wp-login.php, because WordPress checks it in a different form from the one
  the install stored. On a site created before the update, sign in from the panel and change the
  password in WordPress, or use `wp user update`.
- **changes made with wp-cli show on the site at once**: a password changed with
  `wp user update`, an option set with `wp option update`, and any other change WordPress makes
  through its object cache, reached the database but not the site's cache, so the old value stayed
  until a full `wp cache flush`. Now the next page request drops the keys wp-cli changed. A change
  written straight to the database (`wp db query`, phpMyAdmin) still needs a flush.
- **the SSL page says what the site has**: active (Let's Encrypt, wildcard or your own), not
  issued yet, issuing, failed with what to check, or expiring soon. It lists the names the
  certificate covers, and the button reads Renew once a certificate exists.
- **the SSH and SFTP page says that one switch covers both**: the access switch also lets the shell
  keys in. With access off, the shell switch is greyed out and says to turn access on first.

**Upgrading from v1.0.2** is one update, from the panel or with `cgctl update`.

## v1.0.2

- **a reinstall after `cgctl uninstall` goes through**: it stopped at "port 80 is already in use",
  because the uninstall kept nginx and nginx went on answering with its stock page. The uninstall
  now stops and disables nginx, which served only CloudGround's sites, and says so at the end with
  the command to start it again (`systemctl enable --now nginx`). The package stays installed.
- **a Python app moved to a TCP port keeps working**: with the default start command the app still
  bound a unix socket, and the site answered 502. When you set a port, the default command now
  binds `127.0.0.1:$PORT`, and back to the socket when you clear the port. A command you wrote
  yourself is never changed; the start command's help says it must bind as the port needs. Node.js
  apps were not concerned.
- **`cgctl uninstall` removes the runtimes** the panel installed, the Node.js
  versions (`/var/lib/cloudground-runtimes`), like the other directories CloudGround owns. They stayed
  behind.
- **`cgctl uninstall` removes the apps' environment files** (`/etc/cloudground-app`): they hold the
  secrets of Node.js and Python apps and stayed on the server.

**Upgrading from v1.0.1** is one update, from the panel or with `cgctl update`.

## v1.0.1

- **an update from the panel brings the release's kernel settings**: a server updated to v1.0.0
  from the panel, or with `cgctl update`, kept the kernel's old range for its own connections
  (1024–65535), so a managed app could be given no TCP port and `cgctl doctor` reported
  `60-cloudground.conf`. The agent now writes and loads the release's settings as it starts after
  an update. A server installed with v1.0.0, or where `cgctl install` ran since, is not concerned.

**Upgrading from v1.0.0** is one update, from the panel or with `cgctl update`.

## v1.0.0

The first stable release. 1.0 is a promise about compatibility: the API, `cgctl` and the MCP tools
stay compatible through 1.x, an update within 1.x never takes away what a 1.x release offers, and
every release restores the backups of every release before it. What changes for a person running
the panel:

- **move the backups**: Settings → Backups → Move takes every backup to a new repository, either
  by copying the snapshots across or after you copied the files yourself. The panel checks that
  every backup is there before it points anything at the new place, then runs a restore test of
  each site's latest backup from it. An SFTP destination shows the panel's key to add there;
- **restore on a new server**: a fresh CloudGround connected to an existing repository lists the
  sites it holds from other servers, and restores one in full: the site is created with its
  type, PHP version, aliases and cache settings, and its database accounts come back with their
  own passwords, so the application connects as before. Each backup now carries a short
  description of its site for this; a backup from before 1.0 asks for the type and PHP version;
- **restores across updates, proved**: the end-to-end suite installs real older releases, backs a
  site up on each, updates to the new release from the panel and restores it in every mode;
- **a stable API**: docs/api.md says what stays the same through 1.x, and how anything that will
  go is announced first;
- the kernel hands out ports from 32768 to 65535 for the server's own connections, no longer from
  1024: the ports below stay with services, and a managed app's new TCP port must be one of them.
  An app keeps the port it has.

**Security.** The second internal review found these, all fixed in this release:

- GHSA-2x3m-w3c8-7xj8 (high): an import into a database on an external server ran the dump as the
  server's administrator; it now runs as the site's own database account;
- GHSA-hv85-58rm-pvxx (medium): through the server's relay, a site could send mail as another site
  or as the panel; a sender not of the site is replaced by the site's own;
- GHSA-fc8m-vwp2-52h4 (medium): a site's code could get a visitor blocked from SSH and the panel;
  WordPress failures now block the sites' ports only;
- GHSA-w642-56fp-4cx4 (medium): a site's code could take a managed app's port, or the connector's,
  while it restarted; on Ubuntu 26.04 sites and functions bind no port. Ubuntu 24.04 cannot enforce
  this: keep apps on their unix socket there;
- GO-2026-6809 (medium, in Go's `crypto/x509`): built with Go 1.26.10;
- five low-severity fixes: passkey challenges, an open redirect while the MCP server is on, a
  credential moved by an API token, Cloudflare purges, the backup archive download. The hardening
  that came with them is in docs/security-model.md.

**Upgrading from v0.9.x** is one update, from the panel or with `cgctl update`. On a server without
`libbpf1` the update installs it and re-executes systemd, so the port rule applies at once; running
services are not restarted. Backups taken before the update restore as before.

## v0.9.0

Functions on their own. What changes for a person running the panel:

- **functions are no longer part of a site**: they have their own entry in the sidebar, after
  Sites, and their own page with Code, Addresses, Settings, Runs and Releases. Each one runs as a
  system user of its own, isolated from every site and from the other functions;
- **addresses**: set a functions domain in Settings → Functions (say `fn.example.com`) and every
  function answers at `https://fn.example.com/<name>`, with one Let's Encrypt certificate. A
  function can also have domains of its own (say `api.example.com`) that answer it at `/`, with
  their own certificate. A function with no domain cannot be reached from the Internet, but still
  runs from Test and on its schedule;
- **code in several files, with dependencies**: a `package.json` or a `requirements.txt` is
  installed for each release, so a rollback brings back the same dependencies, and a failed
  install leaves the live release as it was;
- **a bearer token**, checked by nginx before the function starts (401 without it), shown once
  and renewable; and allowed CORS origins per function;
- shorter texts across the panel, in all five languages: hints that only repeated their label are
  gone, and the ones left say what is not obvious.

**Upgrading from v0.8.x: the functions' URLs change.** At its first start the panel moves every
function out of its site, with its code, releases, variables and secrets. The old address
`https://<site>/.functions/<name>` stops answering: set a functions domain (or a domain of the
function's own) and point whatever calls the function at the new URL. A function whose name is
already taken by another site's becomes `<name>-<site id>`. If one cannot be moved, it stays in its
site, an alert says why, and the panel tries again at its next start.

## v0.8.2

What changes for a person running the panel:

- the Traffic tab's chart is readable: page views and visitors are two lines with an axis, dates
  and a tooltip on hover (or with the arrow keys), and the last 48 hours are thin bars.

## v0.8.1

What changes for a person running the panel:

- on Node.js, Python, PHP, Laravel, static and proxy sites the Functions tab is in the row of tabs,
  right after Releases, instead of under "More"; on Node.js and Python sites App comes second;
- the demo shows the v0.5.0–v0.8.0 features with sample data (a Node.js and a Python site,
  functions, traffic, redirects, deploy from Git, external database servers, an AI assistant),
  and its bottom bar no longer covers the end of the page.

## v0.8.0

Beyond WordPress. What changes for a person running the panel:

- **Node.js and Python sites**: two new site types run your app as a service of the site's own
  user, inside its sandbox and resource limits, behind nginx on a private socket. Node.js 20, 22
  or 24 is downloaded from nodejs.org and checked against its published checksums; Python is the
  server's, with a virtual environment per site. Each release installs its own dependencies
  (`npm ci`, or pip in the venv), so a rollback brings back exactly what that release ran; a
  failed install leaves the live release live. Variables and encrypted secrets, the app's log,
  automatic restarts and its health on the new App tab; deploy from Git works the same way;
- **functions**: small Node.js or Python handlers at `https://<domain>/.functions/<name>`, or on
  a schedule. Nothing runs between requests: each call starts its own process with its memory
  and time limits, and a flood is held back (per client and per site) instead of piling up
  processes. Invocations, status, duration and output in the panel; code changes are releases
  you can roll back;
- fixed: a managed app restarted several times in a row (a deploy, a rollback, saving its
  variables) could be left stopped by systemd's start limit.

## v0.7.0

Traffic and visibility. What changes for a person running the panel:

- **redirects and the canonical name** per site: choose whether the site answers at `www.` or at
  the bare domain (the other name redirects to it in one hop, the certificate covers both), and
  add up to 200 exact or prefix 301/302 redirects. Redirects are answered before the page cache,
  so a cached page never hides one;
- **traffic statistics** from each site's own access logs, on the server, with no third party and
  no cookie: requests, page views, visitors, bots, status codes, cache hits, top pages and
  not-found paths, kept as daily totals for 90 days. Visitors are counted without storing any
  address. On the new Traffic tab;
- **Cloudflare**: for a site behind Cloudflare, the panel sees the real visitor address (trusted
  only from Cloudflare's published networks, refreshed daily), the block list still applies, and
  a purge from the panel also purges Cloudflare's cache with a purge-only API token;
- **download a site's full logs**, access and error, rotated ones included, from the panel or with
  `cgctl logs`; every download is in the audit log;
- **a clickable demo** of the panel with sample data, published with each stable release at
  get.cloudground.it/demo/: nothing you do there leaves your browser;
- missing static files (a 404 on an image or a stylesheet) are now written to the site's access
  log; served static files still are not.

## v0.6.0

Data. What changes for a person running the panel:

- **external database servers**: register a MariaDB/MySQL or PostgreSQL server in Settings
  (admin only; the password is encrypted and never shown again) and create a site's databases
  and users there. Backups with their restore test, restores, the console, exports and Quarry
  follow the database to its server (Quarry and the console are MariaDB/MySQL only for now).
  PostgreSQL needs TLS; a site's main database stays on this server;
- **restore one file or folder** from a backup, still behind a tested safety snapshot;
- **download a backup** as an archive, streamed, for administrators and for operators on their own
  sites, every download in the audit log; the archive is refused when the disk would not hold it,
  and deleted once sent or after a day;
- **new backup destinations**: Backblaze B2 and SFTP, next to S3-compatible storage and a local
  folder; for SFTP the panel makes the key;
- **move a site from another host**: give the old server's SSH/SFTP access, see a dry run (files,
  size, WordPress or not, the host key, whether it fits), then CloudGround copies the files and the
  database and imports them behind a safety snapshot. The password or key is used once and kept
  nowhere. Administrators only;
- fixed: the backup of a site whose PostgreSQL database had no tables failed its restore test.

## v0.5.0

Remote access and AI. What changes for a person running the panel:

- **passkeys** for panel accounts: a second factor after the password, or the whole sign-in with
  fingerprint, face or PIN; several per account, named and removable. They work when the panel is
  opened at its domain over HTTPS, not at its IP address;
- **recovery codes**: ten single-use codes for when the phone is lost, shown once and made anew on
  demand; a lost factor can now be replaced without root;
- **required two-step verification**, set in Settings → Access: off, for administrators or for
  every account; an account that must set it up is sent to its Security page after the password;
- changing a factor asks for the password and a current factor; an administrator can reset
  another account's factors;
- **deploy from Git**: a per-site webhook for GitHub, GitLab, Gitea and Forgejo builds a release
  from a branch and makes it live, with the usual rollback. The repository is fetched and the
  optional build command runs as the site user; private repositories use a deploy key the panel
  makes. On the Releases tab, or `cgctl git-deploy`;
- **a remote MCP server**, off by default: turned on in Settings → Access, it lets AI assistants
  (Claude, ChatGPT and other MCP clients) read and manage the server with OAuth. Each connection is
  approved with the password and a second factor, can only write where it was allowed to, and
  destructive actions (restore, staging push, deleting a site) wait for a confirmation in the
  panel. Turning it off disconnects every assistant. It needs the panel on its own domain with a
  trusted certificate;
- fixed: after a release was made live or rolled back, a static file could still come from the
  previous release for up to a minute.

## v0.4.0

WordPress care. What changes for a person running the panel:

- WordPress updates, from the buttons or on a per-site schedule, run behind a restore-tested
  snapshot: the site is measured before and after, and restored on its own when the update
  breaks it; without a backup repository an update is refused;
- weekly database cleanup for WordPress sites, off by default: expired transients go and each
  post keeps its last N revisions, after a dry run and, the first time, a tested snapshot;
  `cgctl cleanup`;
- email from sites: PHP's `mail()` and `wp_mail` now go out through an SMTP relay, server-wide or
  per site, with a test button and an SPF/DKIM/DMARC checklist; staging copies still send nothing;
- email is a second channel for alerts, next to the webhook;
- a maintenance page per site, from the Protection page or `cgctl maintenance`: visitors get a
  503 with `Retry-After` and your title and message, while listed addresses and a preview link
  still see the site;
- development mode: a site's page cache is bypassed for 15, 30 or 60 minutes, then turns back
  on by itself;
- Ubuntu updates from the panel: the pending packages, security ones first, installed all at once
  or only the security ones, and a notice when the server needs a reboot;
- What's new: after an update, the panel shows what changed, from this changelog.

## v0.3.2

A new logo, and the panel in the colours of cloudground.it. What changes for a person running
the panel:

- the new CloudGround logo, in the panel, its browser and home-screen icons and the README;
- the colours match cloudground.it and its documentation: the logo's blue for the main action
  of a screen, links and focus, cooler greys; every text keeps WCAG AA contrast in both themes;
- every row of tabs (a site's tools, logs, settings, the new-site wizard) looks and behaves
  the same, and the top bar has the height and spacing of the site's.

## v0.3.1

The panel in a new look, and a wizard to create a site. What changes for a person running the panel:

- the panel has a new visual design;
- a new site is created with a wizard on its own page, `/sites/new`, in 5 steps, with the logos
  of the services it offers;
- the Domain step accepts aliases and checks that the domain's DNS points at the server
  (`GET /api/sites/dns-check`);
- fixed: the alert that offers to restore the wizard's saved draft had a close button without
  a proper label.

## v0.3.0

Site security. What changes for a person running the panel:

- WordPress sites are checked against a public vulnerability database (WPVulnerability): the
  panel lists the core, plugin and theme versions with known issues and the version that fixes
  them;
- malware scan of a site's files, opt-in, with ClamAV: scheduled or on demand, quarantine of a
  flagged file, alerts;
- two-factor sign-in for WordPress accounts, per site, from the panel;
- one-click WordPress hardening, each item on its own and reversible;
- a block list: addresses that keep failing to sign in (panel, SSH, wp-login, xmlrpc) are blocked
  at the firewall for a while, with an allowlist; see them on the new Blocking page or with
  `cgctl blocklist`;
- per-site blocking of visitors by address or network, user agent or country (country data:
  DB-IP Lite, CC BY 4.0);
- the agent's long jobs (backups, restores, imports, scans) run in units of their own, so the
  agent keeps a memory limit; Ubuntu's needrestart no longer restarts them halfway;
- a self-update installs the system packages a new release needs;
- fixed: in v0.2.0 every alert webhook was refused, public ones included, because the API could
  not list the server's addresses;
- when the panel's service fails to start, the installer names it and shows its log;
- interface: the sidebar shows the version once, empty states sit higher, tab bars are no longer
  clipped.

## v0.2.0

Security, data safety and per-site resources. What changes for a person running the panel:

- per-site resources: CPU, memory, tasks and disk use with a 24-hour and 30-day history in a new
  Resources tab; memory, CPU and task limits that an admin sets and that apply without a restart;
  alerts when a site stays over its threshold or its disk use passes a set size;
- uptime monitoring per site, off by default: a check every minute from the server, an alert
  after two failures in a row, cleared when the site answers again;
- protect any path of a site with a username and password, from the panel or `cgctl protect`;
- choose the hour of daily and weekly backups; list and install common PHP extensions per PHP
  version;
- restore only some of a site's databases, from the restore dialog or with
  `cgctl backup restore --database`;
- turn the firewall on from the panel: it shows the rules first (the real SSH port, the web ports
  and the panel's) and allows them before enabling;
- SFTP accounts can be set to SSH keys only, the default when a key is given;
- a migration import takes a safety snapshot first, as restores and Safe Push already did;
- alerts, webhooks and the task list name operations in words, in the reader's language; webhook
  bodies keep the raw fields in a `cloudground` object;
- hardening: tighter bounds on what the agent captures from the commands it runs; each site gets
  its own `/dev/shm` and IPC namespace; backup, dump and editor leftovers in a site's public folder
  answer 404; read-only accounts see cron commands shortened; a password inside a backup
  repository URL is stored sealed, and `cgctl uninstall` no longer prints it;
- long sign-in waits and long requests (database queries, repository tests, uploads) now finish
  instead of failing at 30 seconds;
- faster uncached PHP: the tracing JIT is really on;
- one copy of @vueuse in the interface.

## v0.1.0

The first public release. What CloudGround does:

- one command to install the panel on Ubuntu 24.04 or 26.04 LTS, with signed releases; updates
  from the panel or with `cgctl update`, which keep a snapshot of the panel's state and roll back
  by themselves when the new release does not come up; `cgctl uninstall`, which keeps the sites,
  their databases and the backup credentials unless told otherwise;
- WordPress, WooCommerce, PHP, Laravel, static and reverse-proxy sites, each with its own Unix
  user, PHP-FPM master and systemd sandbox;
- nginx page cache with precise purges from the WordPress connector, compressed once and served
  stale while it refreshes; PHP, OPcache and MariaDB sized from the machine;
- per-site databases and database users, created when you want them, with all or read-only
  privileges; the database name, user and password chosen when the site is created, and a
  summary to keep;
- CloudGround Quarry, the database tool at `/quarry`: open it from the panel or sign in with a
  database user's own password; browse, edit, search, SQL with Explain and Simulate (run a write
  in a transaction that is always rolled back), import and export;
- staging copies and Safe Push, which promotes a release only when its measurements hold up;
- encrypted off-site backups to S3-compatible storage or this server, with scheduled test
  restores and a guided setup;
- sign-in protection that slows the network guessing a password without locking the owner out,
  2FA, roles, API tokens and an audit log;
- the web interface in English, Italian, French, Spanish and German, the HTTP API, and `cgctl`.
