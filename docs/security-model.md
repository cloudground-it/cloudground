# Security model

*Explanation.* The trust boundaries of CloudGround, how each one is enforced, and what the
internal review found. The exact rules live in the SPEC.md files cited here; this page is the map.

## Boundaries

```mermaid
flowchart TB
  subgraph outside[Outside the server]
    browser[Browser]
    script[Script with an API token]
  end
  subgraph server[The server]
    nginx[nginx :8443]
    api[panel-api<br/>user cloudground, no capabilities]
    agent[panel-agent<br/>root]
    subgraph siteA[site A: cg-site-1]
      phpA[PHP-FPM master<br/>sandboxed unit]
    end
    subgraph siteB[site B: cg-site-2]
      phpB[PHP-FPM master<br/>sandboxed unit]
    end
  end
  browser -->|1 TLS, session cookie, 2FA| nginx --> api
  script -->|1 TLS, Bearer cgt_…| nginx
  api -->|2 peer uid + agent token,<br/>typed methods| agent
  phpA -->|3 site token, own domains only| api
  phpA -.-x|4 no path| phpB
```

| # | Boundary | Enforced by |
| --- | --- | --- |
| 1 | browser or script → panel | TLS; argon2id passwords; opaque session tokens in the database, so they can be revoked; cookies `HttpOnly`, `SameSite=Strict`; per-network and per-account sign-in limits that delay and never lock (a delay grows to a minute for the network that fails, and adds at most 2 s for the owner signing in from elsewhere); optional TOTP with replay refused; an optional rule that admins must enrol in 2FA; API tokens only for enabled admins, for automating sites: never for account, user, token, site-shell or routing routes, nor for the panel's governance (the 2FA requirement, backup destination and keys, alert webhook, DNS credential, release channel, firewall, panel certificate, self-update, accepting drift, moving the backups, restoring from another server) (internal/api/SPEC.md §1.2, §1.2.1, §2) |
| 2 | API → agent | peer uid from the kernel, a shared token in constant time, a fixed method table, central site validation ([the agent/API boundary](./agent-api-boundary.md)) |
| 3 | WordPress → panel | a per-site connector token, looked up by its hash; a purge keeps only URLs on that site's domain and aliases (internal/api/SPEC.md §8) |
| 4 | site → site, site → system | a Unix user, a PHP-FPM master and a systemd sandbox per site, a database account per site (below) |

## Keeping sites apart

Each site has its own Unix user `cg-site-<id>`, its own systemd slice and its own PHP-FPM master
(internal/phpfpm/SPEC.md). One master per site keeps OPcache and APCu, which live in the master's
shared memory, out of other sites' reach. The tenant boundary is the unit's mount namespace, not
`open_basedir`, which cost 28 % of uncached throughput on the test box.

The sandbox (`phpfpm.Sandbox`, pinned in `internal/phpfpm/testdata/sandbox.golden`) is one list of
unit properties shared by the PHP master, the site shell and wp-cli and cron runs:

- the whole of `/srv/sites` and `/var/log/cloudground` is an empty read-only mount, with only the
  site's own tree and log folder bound back, read-write;
- the panel's own folders, nginx, certificates, MariaDB's configuration and backups are
  inaccessible; `/home` is hidden;
- private `/tmp` and `/dev`; other users' processes are invisible;
- `NoNewPrivileges`, an empty capability bounding set, no namespaces, the kernel's tunables,
  modules, logs and clock protected.

PHP itself runs with `disable_functions = exec,passthru,shell_exec,system,proc_open,popen`, and keeps
its temporary files, uploads and sessions in the site's own `tmp/`.

SFTP logins are chrooted to the site root, which is owned by root so the tenant cannot replace it.
A login can take SSH keys only: its password is locked and sshd does not offer it one
(ops/sftp SPEC §3.1); turning SFTP on with a key and no password does that by default.
The optional site shell is a second login, `cg-shell-<id>`, with the same uid; its session runs as a
transient unit inside the same sandbox (internal/agent/ops/sftp/SPEC.md). Only an administrator,
signed in with a session, can add a shell key.

A site's database account is granted on its one database. Quarry runs each statement as a
throwaway account granted on that database alone (read-only: `SELECT, SHOW VIEW`), so the database
server, not an inspection of the SQL, enforces the boundary (internal/agent/ops/db/SPEC.md §3).
A read-only panel account sees the tables and their structure only: the rows and the SQL editor
are for administrators and operators, as wp-config.php is in the file manager.

A restore, a restore test and a download take only a snapshot of the site's own domain that this
server recorded (its restic hostname): a repository can hold other sites' backups and other
servers', and a files restore once swapped in whatever tree an ID named (ops/backup SPEC §5,
SR-T6). There is one exception, and it is explicit: restoring a site from another server's backup
(internal/api SPEC §5.10). Only an administrator signed in with a session can ask for it (an API
token gets 403), the domain must be typed, the site must not exist here, the request names the
one server whose snapshot it takes, the restore is whole and into a site the panel has just made,
and both the request and its outcome are in the audit log (`backup.import`, `backup.imported`).
Retention still touches only this server's snapshots.

## Secrets at rest

Every credential the panel keeps (the backup repository password, the object-storage key, the DNS
token for wildcard certificates, the alert webhook, each site's database password, connector token
and staging password, each account's TOTP secret) lives in the `secrets` table, sealed with
AES-256-GCM and bound to its name. The key is a separate file, `/var/lib/cloudground/secret.key`,
mode 0600. Without it the panel refuses to start rather than make a new key that would orphan every
secret (internal/state/SPEC.md, invariant 1–2). Session and API tokens are stored as hashes.

The key sits on the same disk. This protects a copy of `state.db` on its own, not a machine
someone already controls.

## The network

The API listens on a Unix socket behind nginx and on a plaintext loopback port for the connector
only. When the firewall (ufw) is active, the installer opens 22, 80, 443 (TCP, and UDP for HTTP/3)
and 8443. It never turns ufw on: many servers sit behind a provider's firewall already, and a
script enabling ufw can lock the operator out (SSH on another port). When ufw is installed but off,
the end of the install says so and prints the `ufw allow` commands for sshd's real ports and the
panel's, then `ufw enable` (internal/install/SPEC.md §3, steps 24 and 31). The firewall page can
turn it on: it shows the same rules first, and the agent allows them before `ufw enable` and
refuses when they changed since they were shown (internal/agent/ops/system/SPEC.md §4). The client address for
limits and the audit log comes from nginx's `X-Real-IP` only on the Unix socket, which only nginx
can open; on TCP, loopback included, the peer address counts and the header is ignored
(internal/api/SPEC.md §2.7).

**The block list** (issue #21, internal/blocklist/SPEC.md). Repeated failed sign-ins at SSH,
WordPress (wp-login.php, XML-RPC, application passwords) and the panel block the address for a
while: one netfilter table of the panel's, `inet cloudground`, drops its packets before sshd, nginx
or the panel see them, on every port for SSH and panel failures and on the sites' ports for
WordPress ones (6 failures in 10 minutes block for an hour by default;
an IPv6 address counts as its /64). Addresses can also be blocked by hand. Loopback, the server's
own addresses and an allowlist are never blocked, and the panel refuses a block that holds the
address of the person making it; an operator locked out anyway gets back in from the server's
console with `cgctl blocklist unblock <address>` over the API socket, which has no address to
block. What can feed the list is bounded: sshd's lines count only from root in the SSH unit (a
user can write look-alike lines to the journal, and they are ignored), and the WordPress failures
are logged by nginx with the address it saw, so a site's code can count failures only against
addresses that really sent it a sign-in POST.

**A site's refused visitors** (issue #25, internal/engine/SPEC.md §4.7). Each site may answer 403
to addresses, user agents and countries (or serve only some countries), from one nginx file of its
own; the server's own addresses and loopback are never refused, so the panel's checks of the site
still reach it. User agents are a courtesy filter, not a boundary: any client can send any
`User-Agent`. Country rules are as good as DB-IP's monthly data and do nothing against a visitor
behind a proxy or VPN in another country.

## Findings of the internal review

Kept because a list of what was wrong says more about a codebase than a list of what is right.

| Severity | What was wrong | What changed |
| --- | --- | --- |
| High | The SQL console ran as the database superuser with the site's database only as the default schema. An operator of one site could read and write another tenant's tables by naming them in full. | Each statement runs as a throwaway account granted on exactly one database. The grants enforce the boundary. |
| Medium | Every sign-in was recorded as `127.0.0.1`, because the API sits behind nginx. The audit log could not say where a session came from, and every client shared one rate-limit bucket. | `X-Real-IP` is trusted on the Unix socket only, which only nginx reaches. |
| Medium | The file manager checked a path and opened it in a second call, as root, in a folder the tenant owns: a race could send a root read or write outside the site. The `chown` that followed also followed symlinks. | Every site-tree operation goes through `sitefs`: `openat2` beneath the site root, ownership changed through the descriptor. |
| Medium | The sign-in delay ("a delay, never a lock") was slept inside the account's queue of four attempts, panel and Quarry alike. Four wrong passwords a minute from one address, under the per-address limits, kept the queue full, so the real owner got `429` for as long as it went on. Quarry's default database user names (`site_<id>`) are easy to guess. | The delay is slept before the attempt queues, and the queue only holds the password check, bounded per network. Failures count per network (up to a minute of delay, spaced so that parallel guesses from one network or /48 are no faster than sequential ones) and per account from anywhere (at most 2 s), so the owner from another network gets in within a bounded delay. |
| Low | A TOTP code was accepted anywhere in its window with no record of use, so a captured code worked for about 90 seconds. | The last accepted time step is recorded per account and only moves forward. |

## Findings of the second review (October 2026)

A second internal review, before 1.0, went through sign-in, the HTTP routes, the API–agent
boundary, files and archives, SQL, the sites' sandbox, outbound calls and the release chain.

| Severity | What was wrong | What changed |
| --- | --- | --- |
| High | An import into a database on an external MariaDB or MySQL server ran the dump as that server's administrator. `--one-database` only filters statements in the client, so a crafted dump from a site's operator could create accounts or change other databases on that server. [GHSA-2x3m-w3c8-7xj8](https://github.com/cloudground-it/cloudground/security/advisories/GHSA-2x3m-w3c8-7xj8) | The import signs in as the site's own database account, so its triggers and views keep their owner. Without that account's password, it runs as a temporary account granted on that one database, and the task says that triggers, views and routines will not run until they are recreated. The administrator account now only creates and drops accounts and takes the agent's own dumps. |
| Medium | Through the server's mail relay, a site's code could set any `From` or `Sender`, so it could send as another site or as the panel. [GHSA-hv85-58rm-pvxx](https://github.com/cloudground-it/cloudground/security/advisories/GHSA-hv85-58rm-pvxx) | A `From` or `Sender` that is not on one of the site's names, or its sender address, is replaced by the site's sender. The address given becomes `Reply-To` when there is none. A site with a relay of its own is unchanged. |
| Medium | A site's code could mark any POST answer as up to 100 failed sign-ins. One answer blocked whoever had posted, the panel's admin included, on every port: SSH, the panel and every site. [GHSA-fc8m-vwp2-52h4](https://github.com/cloudground-it/cloudground/security/advisories/GHSA-fc8m-vwp2-52h4) | Blocks caused by WordPress failures apply to the sites' ports (80 and 443) only. Failures at SSH and at the panel, and blocks made by hand, still close every port. |
| Medium | A site's code could bind any free TCP or UDP port. While a managed app restarted, another site could take the app's port and get the requests nginx sends there. While the panel restarted, it could take the connector's loopback port and get the WordPress sites' connector tokens. [GHSA-w642-56fp-4cx4](https://github.com/cloudground-it/cloudground/security/advisories/GHSA-w642-56fp-4cx4) | Sites and functions run with `SocketBindDeny` and cannot bind a port. A managed app in TCP-port mode may bind its own, and a new app port must lie outside the range the kernel gives out itself. Ubuntu 24.04's systemd cannot enforce this (Limits, below). |
| Medium | Go 1.26.9's `crypto/x509` was affected by GO-2026-6809 (compromised intermediate certificates), reachable from passkey registration. | Built with Go 1.26.10. CI runs govulncheck and fails on any vulnerability the code can reach. |
| Low | The panel holds 1,024 passkey challenges. Sign-in challenges with no account behind them, from two IPv6 /48s, could fill them, and every passkey ceremony was refused while they did. | Sign-in challenges are limited to 32 per /48, 8 per network and 512 across the panel, so signed-in accounts always find room. |
| Low | With the MCP server on, `/oauth/authorize` sent its errors to the client's `redirect_uri`. Anyone may register a client, so the panel was an open redirect. | Refusals are answered as a 400. |
| Low | An API token could change where a stored credential goes (a database server's host or TLS, a site's relay host) while the panel kept using the sealed password. | With a token, that change takes the password again. |
| Low | A valid connector token was never rate-limited, and each purge started a Cloudflare purge with the panel's token, without bound. | Cloudflare purges are coalesced per site: one at a time, at least 10 s apart. More than 300 URLs become a purge of the site's names. |
| Low | `GET /api/backups/{id}/archive` deletes the archive once sent, yet it was not limited to same-origin requests like other reads with an effect. | It is same-origin only, like the event stream. |

Hardening with no attack behind it:
- `sitefs` changes owner and mode through the descriptor it checked, and refuses a hard link to a file it does not own.
- The alert webhook and the backup endpoints share one rule for public addresses. It also refuses the special IPv4 ranges and the IPv6 forms of an inward address.
- A list of Cloudflare's ranges with a network wider than /12 or /29 is refused, and a change is logged.
- A database server on a link-local address, the cloud metadata address among them, is refused.
- The installer puts the agent token's mode back on every run.
- A full restore retries the removal of the files it replaced, and logs them if they stay.
- A git file repository must be spelled `file:///`.
- Native Go fuzz targets cover the parsers and checks that feed root or rendered files.
- CI runs govulncheck and npm audit.

## Findings of the third review (December 2026)

A third internal review, before v1.2.0, read the whole code again in four parts, looking this time
for lost data as much as for ways in. The panel and the agent were also killed at every step of a
staging merge. No way from a site to root or to another site was found.

| Severity | What was wrong | What changed |
| --- | --- | --- |
| High | A database job stopped just as its safety copy was about to start took an empty copy for a good one, then put that back: the site's database was emptied. It concerned SQL imports, database restores and pushes of staging tables. | A stopped helper always fails, whatever `systemd-run` says, and an empty safety copy stops the job before anything changes. |
| High | Backups left out a database's procedures, functions and events: `mariadb-dump` does, unless told otherwise, and says nothing. A restore empties the database first, so they were lost. | They are in every backup and safety copy, and the restore test creates them too. |
| High | A certificate brought by hand that Go reads and OpenSSL refuses (a 1024-bit key, say) stayed on disk after the site failed to apply. nginx reads every certificate at once, so no site could be changed any more, and nginx would not have started again. | Such a certificate is refused with the reason. The pair changes in one rename, and the previous one comes back when the site cannot be applied. |
| Medium | A site's code could leave a hook in the clone kept for git deploys, and the next deploy ran it with the deploy key at hand. During a deploy it could also read the key through `/proc`. | The clone is made anew each time, out of the site's reach, and the fetch runs in a user namespace of its own. |
| Medium | A path restore, or a merge of a staging copy's uploads, followed a link made by the site on the way. It could lead to the site's `.ssh`, whose keys only an administrator gives. | No folder on the way may be a link. |
| Medium | Deleting or recreating a staging copy also deleted what a half-failed merge needs to put production back. | It is refused until that merge is undone. |
| Medium | A migration from an old host that takes the connection and says nothing held the site's lock until the agent restarted. | The connection ends with the request, and after three minutes of silence. |
| Medium | A PostgreSQL restore whose input was cut short was committed as far as it had got, and reported as good. | The commit is the last thing sent, and its answer must come back. |
| Medium | Two sites created at the same moment could leave one of them out of the group that keeps its SFTP closed: `gpasswd` writes back a list it read before taking its lock. The panel said SFTP was off, and the keys added to that site signed in. No key, no way in: the password is locked. | Accounts and groups change one at a time, and after the update every site whose SFTP is off is put back in the group. |
| Low | A backup could read a database while another job was replacing it, and pass its restore test. | The two wait for each other. |
| Low | A backup repository's password was shown to read-only accounts when it, or the user name before it, held an `@`. | The whole password is found, hidden and sealed. |
| Low | A site's shell, wp-cli or build started just as systemd read its units again could make namespaces of its own: systemd writes that ban to a transient unit's file as an empty value. | The ban is given in a form that is read back as it was. |
| Low | Codes of the WordPress two-factor sign-in posted at the same moment counted as one try. | Tries of one account go one at a time. |

Hardening with no attack behind it:
- What an operation cut short leaves on disk is removed when the agent starts. What may be the only
  copy of a site's files or database is kept, and named in the log.
- The agent refuses to list a folder of more than 50,000 entries: reading them all could end it.
- A migration checks that its files and its database fit on the disk before and while it copies.
- An update whose guard started though systemd's answer was lost is no longer undone under it.

## Limits, stated plainly

- No external audit yet.
- A panel administrator is root on the machine, by design. The operator and read-only roles limit
  those accounts, not an admin.
- A local process can reach the API on loopback. It still needs credentials, and the sign-in limits
  apply.
- The sign-in limits never lock an account, so they cannot stop guessing from many networks at
  once. Each network (and IPv6 /48) is slowed by its own failures, to one guess a minute at an
  account however parallel, and the total grows with the number of networks, bounded by the
  password-check queue, not per account. Long, random passwords and 2FA
  are the defence against that. An attacker behind the owner's own address (a shared NAT, the same
  IPv6 /48) shares that network's delay with the owner.
- SFTP logins are named `cg-site-<id>`, so they are easy to guess. A login kept on a password is
  protected by the password, sshd's own limits (`MaxAuthTries`, `MaxStartups`) and the block list,
  which slows a guesser to a handful of tries an hour per address (per /64 for IPv6); a botnet of
  many addresses still gets that many tries from each. Keys only is the defence against that.
- A site's own code can mark any of its POST responses as a failed sign-in, so it can get the
  addresses that post to it blocked from every site on the server (its own visitors), though not
  from SSH or the panel. It cannot name an address that did not send it a request; the allowlist
  and the server's own addresses are never blocked.
- On Ubuntu 24.04, systemd cannot restrict which ports a site's code binds: its systemd is built
  without the BPF framework that enforces this. While a managed app restarts, another site's code
  could take the app's TCP port, and then it gets the requests nginx sends there. It could take
  the connector's loopback port while the panel restarts, and then it gets the WordPress sites'
  connector tokens. An app on its unix socket, the default, does not have this problem. On Ubuntu
  26.04, a site's code cannot bind any port.
- An import into a database on an external server runs as the site's own database account when
  the panel has its password. Without it, the import runs as a temporary account: triggers, views
  and routines come in but do not run until they are recreated, and the task says so.
- Drift detection covers the files the panel rendered. It is not a file-integrity monitor.
- The sandbox limits what a compromised site can reach. It does not make vulnerable application code
  safe. A way out of the sandbox is a vulnerability: report it as `SECURITY.md` says.

## Where to go next

[Build and test](./build-and-test.md) lists the checks every change passes.
