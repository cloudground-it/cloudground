#!/usr/bin/env bash
# e2e-reboot.sh — reboot a test server through its panel and check that it
# comes back (#252). The e2e suite runs on the server, so a reboot would end
# it: this runs from another machine.
#
#   scripts/e2e-reboot.sh <ssh-target>      e.g. root@203.0.113.10
#
# The server restarts: every site on it is down meanwhile. Never run it on a
# server you care about. It signs in with /root/cloudground-admin.env
# (PANEL_EMAIL, PANEL_PW), as the suite does, and needs root there (or a
# user with passwordless sudo).
#
# It checks that the boot ID changed, in the kernel and in the panel; that
# every service that ran before runs again; that the panel's services page
# shows none stopped; and that the audit log has the reboot.
set -euo pipefail
target=${1:?usage: scripts/e2e-reboot.sh <ssh-target>}
wait_max=${REBOOT_WAIT:-300}

on() { ssh -n -o ConnectTimeout=5 -o BatchMode=yes "$target" "sudo bash -c $(printf %q "$1")"; }
fails=0
ok() { printf 'ok    %s\n' "$1"; }
bad() { printf 'FAIL  %s: %s\n' "$1" "$2"; fails=$((fails + 1)); }

# The panel's API on the server itself, signed in; the session's cookie
# outlives the reboot in /root. These lines are for the server's shell.
# shellcheck disable=SC2016
api='. /root/cloudground-admin.env; J=/root/.e2e-reboot-cookies; B=https://127.0.0.1:8443
call() { curl -sk -m 20 -b $J -c $J -X "$1" -H "Content-Type: application/json" -H "Origin: $B" ${3:+-d "$3"} "$B$2"; }'
units='systemctl list-units --type=service --state=running --no-legend --plain | cut -d" " -f1 | sed "/^user@/d;/^systemd-/d;/^session/d;/^getty@/d;/^serial-getty@/d;/^cg-/d;/^packagekit/d;/^fwupd/d" | sort'

# shellcheck disable=SC2016
on "$api"'; umask 077; rm -f $J; call POST /api/login "{\"email\":\"$PANEL_EMAIL\",\"password\":\"$PANEL_PW\"}" >/dev/null; call GET /api/session' |
  awk '/"user"/ {f=1} END {exit !f}' || { echo "could not sign in to the panel" >&2; exit 2; }
trap 'on "rm -f /root/.e2e-reboot-cookies" || true' EXIT

before=$(on 'cat /proc/sys/kernel/random/boot_id')
running=$(on "$units")
answer=$(on "$api"'; call POST /api/system/reboot "{}"')
case $answer in
*"$before"*) ok "the panel takes the reboot and names the boot that ends" ;;
*) bad "the panel takes the reboot" "$answer"; exit 1 ;;
esac

start=$SECONDS
after=$before
while [[ $after == "$before" || -z $after ]]; do
  if ((SECONDS - start > wait_max)); then
    bad "the server restarts" "no new boot after ${wait_max} s"
    exit 1
  fi
  sleep 3
  after=$(on 'cat /proc/sys/kernel/random/boot_id' 2>/dev/null || true)
done
ok "the server restarted ($((SECONDS - start)) s until SSH answered)"

for _ in $(seq 1 60); do
  missing=$(comm -23 <(printf '%s\n' "$running") <(on "$units"))
  [[ -z $missing ]] && break
  sleep 2
done
if [[ -z $missing ]]; then ok "every service that ran before runs again"; else bad "every service that ran before runs again" "$(tr '\n' ' ' <<<"$missing")"; fi

case $(on "$api"'; call GET /api/system/status') in
*"$after"*) ok "the panel reports the new boot, to the same session" ;;
*) bad "the panel reports the new boot, to the same session" "another answer" ;;
esac
services=$(on "$api"'; call GET /api/services')
case $services in
*'"state":"failed"'* | *'"state":"stopped"'* | '') bad "the services page shows none stopped" "$services" ;;
*) ok "the services page shows none stopped" ;;
esac
case $(on "$api"'; call GET /api/audit') in
*'"server.reboot"'*) ok "the reboot is in the audit log" ;;
*) bad "the reboot is in the audit log" "no server.reboot row" ;;
esac

if ((fails > 0)); then
  echo "RESULT: $fails failed"
  exit 1
fi
echo "RESULT: ok"
