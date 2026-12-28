//go:build windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"log/slog"
	"os"
)

// stopDevServerProcess ends the dev server's own process. Windows has no
// process groups of the Unix kind; what the process started is not followed
// here. Only a process id above 1 is a dev server.
func stopDevServerProcess(pid int) {
	if pid <= 1 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		slog.Debug("dev_servers: stop target not found", "pid", pid, "error", err)
		return
	}
	if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		slog.Warn("dev_servers: stop failed", "pid", pid, "error", err)
	}
}
