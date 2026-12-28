//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"

	"golang.org/x/sys/unix"
)

// devServerChildHeld: a child's end can be noticed here while its number
// stays taken.
const devServerChildHeld = true

// awaitChildEnded returns when the child process pid has ended. It does not
// collect it (WNOWAIT): the ended process stays listed, and its number stays
// taken, until its owner collects it.
func awaitChildEnded(pid int) error {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
