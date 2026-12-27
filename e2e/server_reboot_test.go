//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	bootIDFile   = "/proc/sys/kernel/random/boot_id"
	dpkgLockFile = "/var/lib/dpkg/lock-frontend"
)

// serverReboot (#252): the panel tells which boot this is, and refuses a
// reboot while dpkg's lock is held (by this test, as apt takes it) and to an
// API token. #253: one can be planned, is replaced by another and is
// cancelled. The reboot itself would end this run: scripts/e2e-reboot.sh
// does both, now and planned, from another machine.
func (h *harness) serverReboot(t *testing.T) {
	boot, err := os.ReadFile(bootIDFile)
	if err != nil {
		h.fail(t, "#252: read the kernel's boot ID", "%v", err)
		return
	}
	_, b := h.api.get("/api/system/status")
	h.check(t, "#252: the status carries the kernel's boot ID", jsonField(b, "boot_id"), strings.TrimSpace(string(boot)))

	// Everything below asks for a reboot that must not happen: dpkg's lock
	// is held throughout, so a check that stops working is caught by the
	// agent's refusal and not by the box going down.
	lock, err := os.OpenFile(dpkgLockFile, os.O_RDWR, 0)
	if err != nil {
		h.fail(t, "#252: open dpkg's lock", "%v", err)
		return
	}
	defer lock.Close()
	held := unix.Flock_t{Type: unix.F_WRLCK}
	taken := false
	for range 60 {
		if taken = unix.FcntlFlock(lock.Fd(), unix.F_SETLK, &held) == nil; taken {
			break
		}
		time.Sleep(time.Second)
	}
	if !taken {
		h.fail(t, "#252: take dpkg's lock", "still held by another process after a minute")
		return
	}

	reboots := func() int {
		_, audit := h.api.get("/api/audit")
		return strings.Count(string(audit), `"server.reboot"`)
	}
	audited := reboots()
	c, b := h.api.post("/api/system/reboot", `{}`)
	h.assert(t, "#252: no reboot while packages are being installed", c == 409 && !strings.Contains(string(b), "task_id"), "#252: HTTP %d %s", c, head(b, 200))
	h.check(t, "#252: the refused reboot started nothing", h.run("systemctl", "is-active", "cloudground-reboot").Trim(), "inactive")
	h.check(t, "#252: the refused reboot is not in the audit log", fmt.Sprint(reboots()), fmt.Sprint(audited))

	// Far enough ahead that nothing here can let it come due.
	h.undo("cancel the planned reboot", func() { h.api.del("/api/system/reboot/plan") })
	var planned struct {
		Planned *struct {
			At time.Time `json:"at"`
		} `json:"planned"`
	}
	for _, days := range []int{10, 20} {
		at := time.Now().Add(time.Duration(days) * 24 * time.Hour).UTC().Truncate(time.Second)
		c, _ = h.api.put("/api/system/reboot/plan", map[string]any{"at": at})
		_, b = h.api.get("/api/system/reboot")
		planned.Planned = nil
		_ = json.Unmarshal(b, &planned)
		h.assert(t, fmt.Sprintf("#253: a reboot planned in %d days is the one planned", days),
			c == 200 && planned.Planned != nil && planned.Planned.At.Equal(at), "#253: HTTP %d %s", c, head(b, 200))
	}
	c, _ = h.api.put("/api/system/reboot/plan", map[string]any{"at": time.Now().Add(-time.Hour)})
	h.check(t, "#253: a reboot cannot be planned for the past", fmt.Sprint(c), "400")
	c, _ = h.api.del("/api/system/reboot/plan")
	_, b = h.api.get("/api/system/reboot")
	h.check(t, "#253: a cancelled reboot is no longer planned", fmt.Sprintf("%d %s", c, strings.TrimSpace(string(b))), `204 {"planned":null}`)

	c, b = h.api.post("/api/tokens", map[string]any{"name": fmt.Sprintf("e2e-reboot-%d", h.pid), "expires_in_days": 1})
	var created struct {
		Token    string `json:"token"`
		APIToken struct {
			ID int64 `json:"id"`
		} `json:"api_token"`
	}
	if c != 201 || json.Unmarshal(b, &created) != nil || created.Token == "" {
		h.fail(t, "#252: create an API token", "HTTP %d", c)
		return
	}
	h.undo("revoke the e2e reboot token", func() { h.api.del(fmt.Sprintf("/api/tokens/%d", created.APIToken.ID)) })
	// In a file, not on a command line ps can show.
	header := fmt.Sprintf("/root/cg-e2e-reboot-token-%d", h.pid)
	if err := os.WriteFile(header, []byte("Authorization: Bearer "+created.Token+"\n"), 0o600); err != nil {
		h.fail(t, "#252: write the token file", "%v", err)
		return
	}
	h.undo("remove the e2e reboot token file", func() { _ = os.Remove(header) })
	r := h.run("curl", "-sk", "-o", "/dev/null", "-w", "%{http_code}", "-X", "POST", "-H", "Content-Type: application/json",
		"-H", "@"+header, "-d", "{}", "https://127.0.0.1:8443/api/system/reboot")
	h.check(t, "#252: an API token cannot reboot the server", strings.TrimSpace(r.Out), "403")
}
