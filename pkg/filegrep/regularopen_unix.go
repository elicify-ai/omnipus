// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !windows

package filegrep

import (
	"os"
	"syscall"
)

// regularOpenFlags: read-only and non-blocking, so opening a name that was
// swapped to a pipe returns at once instead of waiting for a writer.
const regularOpenFlags = os.O_RDONLY | syscall.O_NONBLOCK
