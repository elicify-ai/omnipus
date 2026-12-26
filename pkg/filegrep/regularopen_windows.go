// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build windows

package filegrep

import "os"

// regularOpenFlags: read-only. Opening a file on Windows does not wait for a
// writer, so no non-blocking flag is needed.
const regularOpenFlags = os.O_RDONLY
