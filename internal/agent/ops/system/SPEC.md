# ops/system — status, services, logs, firewall, drift

The agent's read-mostly view of the machine, and what an operator may change
on it from the panel: restarting a managed service, editing a firewall rule,
upgrading the packages (§7) and rebooting (§8). Written from the e2e suite (`e2e/services_test.go`,
`e2e/features_test.go` firewall/status sections, `e2e/security_test.go` log
routes), the API callers (`internal/api/ops.go`, `system.go`, `alerts.go`,
`scheduler.go`), the UI pages (`services`, `logs`, `firewall`, dashboard).

Everything here goes through the host adapters: `host.Systemd` (D-Bus),
`host.Firewall` (ufw), `host.Exec` (journalctl, sshd, version probes). No
`systemctl` is ever run, save the reboot's (§8), and no tool output is
classified by its wording.

The RPC methods, their parameters and their results are unchanged
(`internal/agentrpc/methods.go`, types in `internal/rpc`).

## 1. SystemStatus

Result: `rpc.SystemStatusResult`.

- CPU count, load average (1 min), memory total/available, uptime from
  `sysprobe.Probe`; disk total/free of the filesystem holding `SitesRoot`.
- `CPUHeadroomPct = clamp(100 - load1*100/cpus, 0, 100)`;
  `MemHeadroomPct = available*100/total`; `DiskHeadroomPct = free*100/total`
  (0 when the total is 0).
- `NginxRunning`, `MariaDBRunning`, `RedisRunning`: the unit runs (§2)
  (`nginx`, `mariadb`, `redis-server`), read over D-Bus.
  A systemd that cannot be asked reports the three as false and logs a
  warning: the dashboard and the 5-minute metric sample still get the load
  numbers. (Contrast `ServiceStatus`, §2.)
- `AgentVersion` is the build's version.
- `BootID` is `/proc/sys/kernel/random/boot_id`, the kernel's identifier of
  the current boot; empty, with a warning, when it cannot be read. It tells a
  server that restarted from one that only stopped answering (§8).
- **No process is started.** The old implementation forked `systemctl
  is-active` three times on every call (measured with the test runner: 3
  forks per poll); a unit test counts the fake exec's calls and requires 0.

## 2. ServiceStatus and RestartService

Managed services, by name → unit: `nginx` → `nginx`, `mariadb` → `mariadb`,
`redis` → `redis-server`, `cloudground-api` → `cloudground-api` (restart
only). Anything else is `invalid` and no job is started.

`ServiceStatus` returns, in this order, `nginx`, `mariadb`, `redis`, then one
`site-php` row. `redis` is optional: the installer no longer installs it
(R-6.1), and where systemd does not know `redis-server` (LoadState
`not-found`) it has no row; an upgraded server that keeps it shows it,
switched off (`disabled`). nginx and mariadb always have their row, a missing
unit included.

- a unit **runs** when its ActiveState is `active` or `reloading`: PHP and nginx
  answer all along while they reload, and a reading taken in that moment raised
  an alert for a site that was up;
- per service, from one `UnitProps` call: `Active` (it runs),
  `Enabled` (UnitFileState `enabled`), `Detail` = the raw ActiveState (the e2e
  compares it with `systemctl show -p ActiveState`), `State` = `running` if
  it runs, else `failed` if ActiveState is `failed`, else `disabled` if not
  enabled, else `stopped`. While running: `MemoryBytes` from MemoryCurrent
  when systemd accounts it, `Since` from ActiveEnterTimestamp.
- `Version`: the program's own answer (`nginx -v`, `mariadbd --version`,
  `redis-server --version`; nginx writes to stderr, so both streams are read),
  the first `N.N[.N]` in it. **Cached per (service, ActiveEnterTimestamp)**:
  a package upgrade restarts the service and so re-probes, and a probe that
  fails (redis not installed) is not retried on every poll. The old cache
  kept only successes, so a missing redis cost one fork per poll forever.
- `site-php`: every `cloudground-php-*.service` unit. Units whose LoadState is
  `not-found` (a deleted site systemd still remembers) are skipped. `Detail` =
  `"<n> running"`; if any other unit does not run, State `failed`, Active
  false and `Detail` gets `", <k> not running: <user> <state>, …"`.
  **The read changes nothing**: the old code ran `reset-failed` on the
  not-found units from inside this read.
- A systemd that cannot be asked is an error, not a page of stopped services
  (the API raises an alert per stopped service).

`RestartService` restarts the unit over D-Bus and returns when systemd's job
has finished (bounded at 3 minutes: MariaDB can be slow); a job that ends in
anything but `done` is the adapter's `ErrJobFailed`. Result
`{"restarted": "<unit>"}`. A unit systemd does not know (LoadState
`not-found`: the package is not installed) is `conflict`, "<name> is not
installed on this server", and no job is started (the job failed, and the API
answered 502). A unit that is not active and whose
UnitFileState is `disabled` is `conflict` and no job is started: systemd's
restart starts a stopped unit, and a service switched off on purpose (Redis,
off until a site needs it, installer) would then listen on loopback for
every site's PHP and shell. The services page shows no restart for a
`disabled` row; this holds for the API too.

## 3. TailLog

Params `{source, site, lines}`; `lines` outside 1..2000 becomes 200.

| source | read from | `Path` in the result |
| --- | --- | --- |
| `agent` | journal of `cloudground-agent.service` | `journal:cloudground-agent` |
| `api` | journal of `cloudground-api.service` | `journal:cloudground-api` |
| `php-error` | journal of every site master, `cloudground-php-*.service` | `journal:php-fpm` |
| `nginx-access` | `<NginxLogDir>/access.log` | the path |
| `nginx-error` | `<NginxLogDir>/error.log` | the path |
| `mariadb` | `<MariaDBLogDir>/error.log` | the path |
| `site:<domain>:access` | `<LogRoot>/<domain>/access.log` | the path |
| `site:<domain>:error` | `<LogRoot>/<domain>/error.log` | the path |
| `site:<domain>:php` | `<LogRoot>/<domain>/php-error.log` | the path |
| `site:<domain>:cleanup` | `<LogRoot>/<domain>/cleanup.log` (the scheduled database cleanup's results, #78) | the path |

Anything else is `invalid`. For a site source the domain is the one in the
source; `site`, when given, must name the same domain (the API passes both).
The domain must pass `site.ValidateDomain` (no traversal).

Journal: `journalctl --no-pager -q -o json -n <lines> -u <unit>`, decoded as
typed JSON (MESSAGE may be a string, a byte array or null), rendered one entry
per line as `<RFC 3339 local time> <host> <identifier>[<pid>]: <message>`
(the shape of `-o short-iso`). No entries → `-- No entries --`. A journalctl
failure is an error for every journal source (the old `php-error` path
swallowed it and showed an empty log).

Files (`tailFile`):

- opened `O_RDONLY|O_NOFOLLOW|O_NONBLOCK`: a symlink at the log's name is
  refused, a FIFO cannot hang the agent; anything but a regular file is an
  error. A missing file is the text `(log is empty or not created yet)`.
- only the last 4 MiB are read; if that window starts mid-line the partial
  first line is dropped; then the last `lines` lines; each line over 8 KiB is
  cut to 8 KiB plus ` …(line truncated)`.

## 3b. Site log downloads (#84)

`ListSiteLogs` `{site}` → `{files: [{name, size, modified}]}` and `ReadSiteLogChunk` `{site, name,
offset, length}` → `{data, size}`, both read-only, `Sites: true` (the server validates the site;
the directory is `<LogRoot>/<site.Domain>`).

- **Names.** Only `rpc.ValidSiteLogName`: `access.log` or `error.log`, then optionally `.<1-3 digits>` and
  `.gz` (what nginx writes and logrotate leaves: `access.log.1`, `access.log.2.gz`, …). The name has no
  slash or dot segment, so it cannot leave the directory; `ReadSiteLogChunk` refuses anything else as
  `invalid` (the parameter's `Validate` and again in the handler). `php-error.log`, `cleanup.log`,
  `.bak` copies and every other file are not offered.
- **The directory** must be a real directory (`Lstat`, not a link); a missing one lists no files and
  reads as `not_found`. The file is opened through `os.Root` of that directory (nothing can resolve
  outside it, links included), must be a regular file by `Lstat` and again by `Stat` of the open
  descriptor, and is opened `O_NOFOLLOW|O_NONBLOCK` (a FIFO cannot hang the agent). A link or other
  file at a log's name is `invalid`, and not listed.
- **List.** Regular files only, current logs first (`access.log`, `error.log`), then each kind's
  rotated files from the newest rotation (`access.log.1`, `access.log.2.gz`, …, then `error.log.*`);
  sizes and times from `Lstat`. No files is `[]`.
- **Read.** `length` 1 byte to 4 MiB (`rpc.MaxSiteLogChunk`) from a non-negative offset; the result
  is at most that many bytes from `offset` and the file's size at that moment. An offset at or past
  the end answers no bytes (a `copytruncate` rotation may have emptied the live log meanwhile).

## 4. Firewall

`FirewallStatus` → `{enabled, rules}` from `host.Firewall.Status` (`ufw
status` under C locale; rules are ufw's own lines, which the UI shows as is).
When ufw is inactive, `ufw status` lists no rules although ufw keeps them
and applies them once enabled, so the rules are those of `ufw show added`
without the leading `ufw ` (`allow 22/tcp`), with `enabled: false`; the UI
says they are stored and not enforced.
ufw not installed → `{enabled: false, rules: ["ufw is not available"]}`, not
an error. Any other failure is an error. While ufw is installed and
inactive the status also carries `plan`: the rules `FirewallEnable` allows
before turning it on, `{port, proto, service}` in this order: every port sshd
listens on (§5; 22 when none can be read) as `ssh`, `80/tcp` `http`,
`443/tcp` `https`, `443/udp` `http3`, `8443/tcp` `panel` (the installer's
list, internal/install SPEC §3 step 31).

`FirewallEnable {expect}` turns ufw on from the panel (#14). The installer
never does (it is the operator's decision), and most operators never ran
the commands it printed. The agent computes the plan again and compares it
with `expect`, the plan the operator was shown (`"22/tcp"`, …): any
difference (sshd moved) is `conflict` and ufw is not run. Otherwise it runs
`ufw allow <port>/<proto>` for every rule, in order, and only then `ufw
--force enable` (`--force`: ufw otherwise asks on a terminal); a rule that
fails stops it with ufw still off. ufw already active is no error: the
answer is the status. The answer is the status after enabling. ufw not
installed → `invalid`.

`FirewallRule {action, port, proto, from}`:

- port 1..65535; proto `tcp`/`udp`, anything else becomes `tcp`; `from`, when
  set, is an IP or CIDR. Otherwise `invalid`, before ufw runs.
- **Essential ports can never be closed**: every port sshd listens on
  (§5), 80, 443 and the panel's port (8443). For those, `deny` without
  `from`, or from a CIDR of prefix 0 (`0.0.0.0/0`, `::/0`: every address),
  is `invalid` and ufw is not run. Deleting an allow rule is a lockout
  as surely as a deny, because ufw's incoming default is deny, so `delete`
  there runs only `ufw delete deny` of that shape, which can only widen
  access: the result is `{"rule": "delete deny <port>/<proto>"}`; ufw says
  "Rule deleted" when active and "Rules updated" when inactive (it then
  only rewrites its stored rules); when it had no such deny ("Could not
  delete non-existent rule", in every address family) it is `invalid`,
  naming the allow rule it will not remove. `allow`, and `deny` limited to
  one source, are fine, and that deny can be deleted again (the old guard
  refused every delete on an essential port, so a deny it had accepted could
  not be undone). The old list missed the panel port: `deny 8443` closed the
  panel.
- `allow`/`deny` → `ufw allow|deny <port>/<proto>`, or with `from`:
  `ufw allow|deny from <from> to any port <port> proto <proto>`.
- `delete` removes the deny and the allow rule **of the same shape**: with
  `from`, the source-limited rule. (The old code dropped `from` on delete and
  so removed the port's global rules instead of the one the operator named,
  and it ignored the error of `ufw delete deny`.)
- Result `{"rule": "<action> <port>/<proto>"}` (the API audits it).

## 5. SSH ports

One parser, used by the firewall guard and by the SFTP port shown with a
site's SSH keys (`Agent.sshPort`, the first port).

- `sshd -T` (the effective configuration: Includes, repeated `Port`, Match
  defaults). Every `port N` line, **and the port of every `listenaddress
  host:N` line** — a `ListenAddress` with its own port makes sshd listen
  there and not on `Port`, and the old parser missed it.
- If `sshd -T` fails or reports no port: the `Port` and `ListenAddress` lines
  of `sshd_config` and `sshd_config.d/*.conf`.
- 22 is always in the essential set; the first port found is the SFTP port
  (22 if none).

### 5.1 sshd drop-ins the agent writes

`ApplySSHDDropIn(path, content)` (used by ops/sftp for the site shell,
R-4.5):

- the file already holds `content`: nothing is done (no reload);
- else it is replaced (`rootfile.Replace`, root, 0644) and `sshd -t` checks
  the whole configuration. A refusal puts the previous file back, or
  removes the new one when there was none, and returns the error: sshd is
  never reloaded on a configuration it refuses;
- then the first of `ssh.service`, `sshd.service` that is active is
  reloaded. None active (socket activation, before the first connection)
  is not an error: sshd reads the file when it starts. Neither unit
  readable is an error.

## 6. CheckDrift

Params `{expected: path → sha256}`. For every path:

- not clean, not absolute, or outside the places the panel writes → listed in
  `NotManaged`, never opened (otherwise a root-side hash oracle for any file).
  Managed: below `NginxSites`, `NginxConfDir`, the MariaDB tuning directory,
  `PHPMasterDir`, `NginxAuthDir`; a `cloudground-php-*.service` directly in
  `SystemdDir`, and a `*.conf` directly in its `cloudground-php-*.service.d`
  drop-in directory (the site's slice, R-3.7); anything below `SitesRoot`
  with `/wp-content/mu-plugins/` in its path; and every path in
  `internal/install/managed` (the installer's configuration files, the same
  list `cgctl doctor` checks: internal/install/SPEC.md §7).
- opened `O_NOFOLLOW|O_NONBLOCK` and hashed. Missing, a symlink at the name
  (ELOOP) or anything but a regular file → actual hash `""`: drift of that
  file, not a failure of the whole check. The connector's directory belongs
  to the site, so its user can plant either; the old check failed for every
  site on a symlink and blocked in open(2) on a FIFO. Any other error fails
  the check.
- `Drifted` lists `{path, expected_hash, actual_hash}` where they differ.

## 7. Ubuntu updates (#27)

The server's own packages: what apt would upgrade, security first, and
whether a reboot is needed; and, on request, the upgrade. Every apt run is a
transient root service (`host.AptUnitArgs`, named `cg-apt-…`, which
needrestart leaves alone): the agent's sandbox has apt's and dpkg's state
read-only. The API names no package: it asks for a list, a refresh, or an
upgrade of everything or of the security updates, and the agent works out
the packages itself.

**`SystemUpdates{refresh}`** → `rpc.SystemUpdatesResult`.

1. With `refresh`, `apt-get -o DPkg::Lock::Timeout=60 update -qq` (10 min
   at most); a failure fails the call.
2. The pending upgrades: `apt-get -s -q -o Debug::NoLocking=1 upgrade
   --with-new-pkgs` (a simulation: it changes nothing and takes no lock),
   one package per `Inst <name> [<installed>] (<candidate> <origins>
   [<arch>])` line; `<installed>` is absent for a package the upgrade would
   newly install (a new kernel's). A package is a **security** update when
   one of its origins is an archive ending in `-security`. Names that are
   not Debian package names (`^[a-z0-9][a-z0-9+.-]*$`) are skipped. The
   list is security first, then by name; `security` counts them.
3. `reboot_required`: `/run/reboot-required` exists; `reboot_packages`: the
   names in `/run/reboot-required.pkgs` (at most 100, the same name rule).
4. `lists_updated_at`: the modification time of
   `/var/lib/apt/periodic/update-success-stamp` (written after every
   successful `apt-get update`, Ubuntu's daily one included); zero when it
   is missing.

**`ApplyUpdates{security_only}`** → `rpc.ApplyUpdatesResult{upgraded,
pending}`. The list of step 2 first; nothing to do (none pending, or no
security update with `security_only`) answers at once with `upgraded` 0.
Otherwise, with `-o DPkg::Lock::Timeout=120 -o
Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -y -q`
(a changed configuration file keeps the server's version, and no question
is asked): `upgrade --with-new-pkgs` for everything, or `install
--only-upgrade <the security packages already installed>` (their new
dependencies come with them). 60 minutes at most. `upgraded` is how many
packages the list had to upgrade.

**needrestart.** The upgrade runs with `NEEDRESTART_SUSPEND=1`: Ubuntu's
apt hook would otherwise restart every service that maps an upgraded
library before apt-get returns, the agent among them (for the `journalctl`
it spawns), and the API lost the call's answer ("the agent is not
reachable", seen on the e2e box). Right after it, a transient root service
does needrestart's pass itself: it removes `/run/needrestart/unpacked` (the
marker the hook would act on at the next apt run, a PHP extension's
install say, restarting the agent then) and runs `needrestart -r a -b`
under a configuration that loads the server's own
(`/etc/needrestart/needrestart.conf`, its `conf.d` with it) and adds one
rule: `cloudground-agent` and `cloudground-api` are not restarted (static
Go programs; only a helper they spawned maps the old library). nginx,
MariaDB, the sites' PHP masters and the rest are restarted as needrestart
would have. Without needrestart nothing is done; a failed pass is logged,
not an error. `pending` is `SystemUpdates` after it
(what is left, and whether a reboot is now needed). A failed run is the
error, with apt's output in the agent's journal. An upgrade never
reboots the server: the panel says a reboot is needed, and a person chooses
when (§8).

## 8. Reboot (#252)

**`Reboot{}`** → `rpc.RebootResult{boot_id}`, the `BootID` (§1) of the boot
it ends. The answer comes before the server goes down; the server is back
when `SystemStatus` reports another `BootID`.

1. **Refused** (`conflict`) while another process holds the lock on
   `/var/lib/dpkg/lock-frontend`: apt or dpkg at work, the panel's, Ubuntu's
   unattended-upgrades or a person's over SSH. The lock is asked about
   (`F_GETLK`), never taken: the file is read-only in the agent's sandbox,
   and a lock taken for an instant would refuse an apt run that starts then.
   A file that is missing or unreadable does not hold the reboot off.
2. **Refused** (`conflict`) while the update guard
   (`cloudground-update-guard.service`, ops/panel SPEC §2.4) is running:
   stopped there, it could not roll the update back.
3. The transient unit `cloudground-reboot.service` runs `/usr/bin/systemctl
   reboot`, in a unit of its own because the agent is among what the reboot
   stops. `systemctl` and not a start of `reboot.target`: it goes through
   logind, which honours the delay unattended-upgrades asks for to stop
   between two packages. A unit still there from a moment before is a
   `conflict` too ("already rebooting").

Each refusal carries a translation key (`reboot.packages`, `reboot.update`,
`reboot.already`), for the panel to write it in the reader's language.

Nothing is forced: the units stop in their order (the API and the agent
drain, then MariaDB and nginx stop), each within its own stop timeout. Which
of the panel's own jobs hold a reboot off is the API's to say
(internal/api/SPEC.md §7.6).

## 9. Not here

`PurgeCache` lives in `ops/cache`. Cron (`ApplyCron`, `RunCron`) lives in
`ops/cron`.
