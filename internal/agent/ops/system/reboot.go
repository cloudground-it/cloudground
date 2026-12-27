package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/cloudground-it/cloudground/internal/agent/host"
	"github.com/cloudground-it/cloudground/internal/agentrpc"
	"github.com/cloudground-it/cloudground/internal/rpc"
)

// The server's reboot (SPEC §8).

// What the reboot reads, unless Paths names others (tests).
const (
	defaultBootID   = "/proc/sys/kernel/random/boot_id"
	defaultDpkgLock = "/var/lib/dpkg/lock-frontend"
)

// rebootUnit runs the reboot.
const rebootUnit = "cloudground-reboot"

// bootID is the kernel's identifier of this boot: another one after a
// reboot, and the only proof that there was one. "" when it cannot be read.
func (o *Ops) bootID() string {
	b, err := os.ReadFile(orDefault(o.Paths.BootID, defaultBootID))
	if err != nil {
		o.log().Warn("could not read the boot ID", "err", err)
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Reboot asks systemd to reboot the server and returns the ID of the boot
// it ends. It refuses while packages are being installed, by anyone, and
// while a panel update is being applied: cut there, dpkg is left half done
// and the update's guard cannot roll back.
func (o *Ops) Reboot(ctx context.Context) (rpc.RebootResult, error) {
	if locked(orDefault(o.Paths.DpkgLock, defaultDpkgLock)) {
		return rpc.RebootResult{}, refused("reboot.packages", "packages are being installed on this server: reboot once that has finished")
	}
	g, err := o.Systemd.UnitProps(ctx, o.UpdateGuard)
	if err != nil {
		return rpc.RebootResult{}, fmt.Errorf("read %s status: %w", o.UpdateGuard, err)
	}
	if g.ActiveState == "active" || g.ActiveState == "activating" {
		return rpc.RebootResult{}, refused("reboot.update", "a panel update is being applied: reboot once it has finished")
	}
	id := o.bootID()
	// systemctl and not reboot.target: it goes through logind, which gives
	// Ubuntu's unattended-upgrades the time to stop between two packages.
	// In a unit of its own, since the agent is among what the reboot stops.
	err = o.Systemd.StartTransient(ctx, rebootUnit, "CloudGround: reboot the server", []string{"/usr/bin/systemctl", "reboot"})
	if errors.Is(err, host.ErrUnitExists) {
		return rpc.RebootResult{}, refused("reboot.already", "the server is already rebooting")
	}
	if err != nil {
		return rpc.RebootResult{}, fmt.Errorf("start the reboot: %w", err)
	}
	o.log().Info("rebooting the server", "boot_id", id)
	return rpc.RebootResult{BootID: id}, nil
}

// refused is a conflict the panel can write in the reader's language.
func refused(key, msg string) error {
	return &agentrpc.Error{Code: agentrpc.CodeConflict, Message: msg, Key: key}
}

// locked reports whether another process holds a lock on the file at path,
// as apt and dpkg do while they work. It only asks: the file is read-only
// here, and taking the lock would refuse an apt run that starts meanwhile.
func locked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	lk := unix.Flock_t{Type: unix.F_WRLCK}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lk); err != nil {
		return false
	}
	return lk.Type != unix.F_UNLCK
}
