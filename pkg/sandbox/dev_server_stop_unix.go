//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"log/slog"
	"syscall"
	"time"
)

// How long a stopped dev server gets: devServerStopGrace to end by itself
// after SIGTERM, then devServerKillWait after SIGKILL.
var (
	devServerStopGrace = 3 * time.Second
	devServerKillWait  = 2 * time.Second
)

// stopDevServerProcess ends a dev server and everything it started: SIGTERM to
// its process group, a short wait, then SIGKILL to what is left. The child is
// started as the leader of its own group (ApplyChildHardening sets Setpgid), so
// the group id is its process id. A child that leads no group of its own (the
// start without limits) is signalled alone.
//
// The group is still addressed when its leader has ended: the id stays taken
// as long as one member lives, so children a crashed parent left behind are
// ended too. "No such process" is the normal answer for a server that is gone.
func stopDevServerProcess(pid int) {
	if pid <= 0 {
		return
	}
	target := pid
	if pgid, err := syscall.Getpgid(pid); (err == nil && pgid == pid) || (err != nil && syscall.Kill(-pid, 0) == nil) {
		target = -pid
	} else if err != nil {
		slog.Debug("dev_servers: stop target already exited", "pid", pid)
		return
	}
	if devServerOnlyEnded(target) {
		slog.Debug("dev_servers: stop target already exited", "pid", pid)
		return
	}
	if err := syscall.Kill(target, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			slog.Debug("dev_servers: stop target already exited", "pid", pid)
		} else {
			slog.Warn("dev_servers: SIGTERM failed", "pid", pid, "error", err)
		}
		return
	}
	if devServerGone(target, devServerStopGrace) {
		return
	}
	if err := syscall.Kill(target, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		slog.Warn("dev_servers: SIGKILL failed", "pid", pid, "error", err)
		return
	}
	if !devServerGone(target, devServerKillWait) {
		slog.Warn("dev_servers: process group still listed after SIGKILL", "pid", pid)
	}
}

// devServerGone waits until nothing of target runs any more, at most wait.
// Processes that have ended and that nobody has collected yet don't count as
// running where that can be seen (devServerOnlyEnded).
func devServerGone(target int, wait time.Duration) bool {
	for end := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if errors.Is(syscall.Kill(target, 0), syscall.ESRCH) || devServerOnlyEnded(target) {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}
