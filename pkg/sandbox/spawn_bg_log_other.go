//go:build !linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import "os"

// openBackgroundLog has no way here to get a reading handle from the open one:
// the log is not read back.
func openBackgroundLog(*os.File) *BackgroundLog { return nil }
