//go:build linux

package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/cloudground-it/cloudground/internal/agent/host"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
)

func rebootFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.UpdateGuard = "update-guard.service"
	f.Paths.BootID = filepath.Join(f.dir, "boot_id")
	f.Paths.DpkgLock = filepath.Join(f.dir, "lock-frontend")
	for p, body := range map[string]string{f.Paths.BootID: "11111111-2222-3333-4444-555555555555\n", f.Paths.DpkgLock: ""} {
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func isConflict(err error) bool {
	var e *agentrpc.Error
	return errors.As(err, &e) && e.Code == agentrpc.CodeConflict
}

// §8: systemd reboots in a unit of its own, and the answer names the boot
// that ends.
func TestReboot(t *testing.T) {
	f := rebootFixture(t)
	res, err := f.Reboot(context.Background())
	if err != nil || res.BootID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("reboot = %+v, %v", res, err)
	}
	argv, ok := f.sd.TransientArgv(rebootUnit)
	if !ok || len(argv) != 2 || argv[0] != "/usr/bin/systemctl" || argv[1] != "reboot" {
		t.Fatalf("argv %q (started %v)", argv, ok)
	}
	st, err := f.SystemStatus(context.Background())
	if err != nil || st.BootID != res.BootID {
		t.Fatalf("status boot ID %q, %v", st.BootID, err)
	}
	if _, err := f.Reboot(context.Background()); !isConflict(err) {
		t.Fatalf("a second reboot: %v, want a conflict", err)
	}
}

// A dpkg run, whoever started it, holds the reboot off; asking does not
// take the lock.
func TestRebootWaitsForDpkg(t *testing.T) {
	f := rebootFixture(t)
	lock, err := os.OpenFile(f.Paths.DpkgLock, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	// An open-file-description lock conflicts with this process's own
	// questions too, as another process's lock would.
	held := unix.Flock_t{Type: unix.F_WRLCK}
	if err := unix.FcntlFlock(lock.Fd(), unix.F_OFD_SETLK, &held); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Reboot(context.Background()); !isConflict(err) {
		t.Fatalf("with dpkg's lock held: %v, want a conflict", err)
	}
	if _, ok := f.sd.TransientArgv(rebootUnit); ok {
		t.Fatal("rebooted under dpkg")
	}
	held.Type = unix.F_UNLCK
	if err := unix.FcntlFlock(lock.Fd(), unix.F_OFD_SETLK, &held); err != nil {
		t.Fatal(err)
	}
	if locked(f.Paths.DpkgLock) || locked(filepath.Join(f.dir, "missing")) {
		t.Fatal("a free or missing lock file reads as locked")
	}
	if _, err := f.Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRebootWaitsForAPanelUpdate(t *testing.T) {
	f := rebootFixture(t)
	f.sd.SetUnit(host.UnitProps{Name: f.UpdateGuard, ActiveState: "active"})
	if _, err := f.Reboot(context.Background()); !isConflict(err) {
		t.Fatalf("under the update guard: %v, want a conflict", err)
	}
	if _, ok := f.sd.TransientArgv(rebootUnit); ok {
		t.Fatal("rebooted under the update guard")
	}
}
