//go:build windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
)

// childLeadsGroup: Windows has no process groups of the Unix kind.
func childLeadsGroup(*exec.Cmd) bool { return false }

// killDevServerChild ends an owned program. The stop here is always a forced
// one.
func killDevServerChild(child *DevServerChild) error {
	return stopDevServerProcess(child.pid, child, devServerStopHooks{})
}

// stopDevServerProcess ends the dev server's own process. What the process
// started is not followed here. An owned program is ended through its
// handle, which refuses once the program has been collected; a bare process
// number only when it is above 1. It returns ErrDevServerStillRunning, wrapped
// with the reason, when the stop was refused.
func stopDevServerProcess(pid int, child *DevServerChild, _ devServerStopHooks) error {
	var err error
	switch {
	case child != nil:
		err = child.signalAlone(os.Kill)
	case pid <= 1:
		return nil
	default:
		proc, findErr := os.FindProcess(pid)
		if findErr != nil {
			slog.Debug("dev_servers: stop target not found", "pid", pid, "error", findErr)
			return nil
		}
		err = proc.Kill()
	}
	if err == nil || errors.Is(err, os.ErrProcessDone) || errors.Is(err, errDevServerChildCollected) {
		return nil
	}
	return fmt.Errorf("%w: the stop was refused: %w", ErrDevServerStillRunning, err)
}
