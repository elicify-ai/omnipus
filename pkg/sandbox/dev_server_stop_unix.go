//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"syscall"
	"time"
)

// How long a stopped dev server gets: devServerStopGrace to end by itself
// after SIGTERM, then devServerKillWait after SIGKILL.
var (
	devServerStopGrace = 3 * time.Second
	devServerKillWait  = 2 * time.Second
)

// childLeadsGroup reports that cmd was started as the leader of its own
// process group (ApplyChildHardening sets Setpgid), so its group's number is
// its process number.
func childLeadsGroup(cmd *exec.Cmd) bool {
	return cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid
}

// devServerTarget is what a stop addresses: id is a process number, or a
// process group as a negative number. With an owner (child) every signal goes
// out only while the owner has not collected the program, so id is still the
// program's own number. Without one, id is a bare number somebody registered.
type devServerTarget struct {
	id    int
	child *DevServerChild
}

// devServerStopTarget says what to address for a dev server, and false when
// there is nothing to address.
//
// An owned program is addressed as its group when it leads one, otherwise
// alone. For a bare process number the group is looked up: the group when the
// process leads one, or when the process is gone and a group of that number
// still has members (children a crashed parent left behind); the process alone
// when it leads no group. Only a number above 1 is a dev server: 0 is a
// reservation without a process yet, and 1 as a group would address every
// process.
func devServerStopTarget(pid int, child *DevServerChild) (devServerTarget, bool) {
	if child != nil {
		if child.group {
			return devServerTarget{id: -child.pid, child: child}, true
		}
		return devServerTarget{id: child.pid, child: child}, true
	}
	if pid <= 1 {
		return devServerTarget{}, false
	}
	pgid, err := syscall.Getpgid(pid)
	switch {
	case err == nil && pgid == pid, err != nil && syscall.Kill(-pid, 0) == nil:
		return devServerTarget{id: -pid}, true
	case err != nil:
		return devServerTarget{}, false
	}
	return devServerTarget{id: pid}, true
}

// signal sends sig (0 only asks whether the target exists).
func (t devServerTarget) signal(sig syscall.Signal) error {
	if t.child == nil {
		return syscall.Kill(t.id, sig)
	}
	err := t.child.whileHeld(func() error { return syscall.Kill(t.id, sig) })
	if errors.Is(err, errDevServerChildNotHeld) {
		return t.child.signalAlone(sig)
	}
	return err
}

// gone waits until nothing of the target runs any more, at most wait.
// Processes that have ended and that nobody has collected yet don't count as
// running where that can be seen (devServerOnlyEnded).
func (t devServerTarget) gone(wait time.Duration) bool {
	for end := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if devServerSignalFoundNothing(t.signal(0)) || devServerOnlyEnded(t.id) {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}

// devServerSignalFoundNothing: the answer of a signal that had nobody to go
// to. That is the normal answer for a server that is gone.
func devServerSignalFoundNothing(err error) bool {
	return errors.Is(err, syscall.ESRCH) || errors.Is(err, errDevServerChildCollected)
}

// stopDevServerProcess ends a dev server and the processes of its group:
// SIGTERM, a short wait, then SIGKILL to what is left. A process that has left
// the group (its own session or group) is not reached.
//
// The group is still addressed when its leader has ended: the number stays
// taken as long as one member lives, and for an owned program until its owner
// collects it, so children a finished parent left behind are ended too.
//
// It returns nil when nothing of the target runs any more, and
// ErrDevServerStillRunning (wrapped with the reason when a signal was refused)
// when something still runs after the forced stop.
func stopDevServerProcess(pid int, child *DevServerChild, hooks devServerStopHooks) error {
	target, ok := devServerStopTarget(pid, child)
	if !ok {
		slog.Debug("dev_servers: nothing to stop", "pid", pid)
		return nil
	}
	send := func(sig syscall.Signal) error {
		if hooks.beforeSignal != nil {
			if err := hooks.beforeSignal(); err != nil {
				return err
			}
		}
		return target.signal(sig)
	}

	err := send(syscall.SIGTERM)
	switch {
	case err == nil:
		if target.gone(devServerStopGrace) {
			return nil
		}
	case devServerSignalFoundNothing(err):
		slog.Debug("dev_servers: stop target already exited", "pid", pid)
		return nil
	default:
		// The forced stop below is still tried, and its result decides.
		slog.Warn("dev_servers: SIGTERM failed", "pid", pid, "error", err)
	}

	err = nil
	if hooks.beforeHardStop != nil {
		err = hooks.beforeHardStop()
	}
	if err == nil {
		err = send(syscall.SIGKILL)
	}
	return target.forcedOutcome(err)
}

// killDevServerChild ends an owned program and its group at once: SIGKILL
// without a polite stop before it. Its outcome is that of
// stopDevServerProcess.
func killDevServerChild(child *DevServerChild) error {
	target, _ := devServerStopTarget(child.pid, child) // an owned program always has a target
	return target.forcedOutcome(target.signal(syscall.SIGKILL))
}

// forcedOutcome is the outcome of a forced stop whose signal returned err. It
// waits for the end of what the signal reached.
func (t devServerTarget) forcedOutcome(err error) error {
	switch {
	case err == nil:
		if t.gone(devServerKillWait) {
			return nil
		}
		return ErrDevServerStillRunning
	case devServerSignalFoundNothing(err) || t.gone(0):
		return nil
	}
	return fmt.Errorf("%w: the forced stop was refused: %w", ErrDevServerStillRunning, err)
}
