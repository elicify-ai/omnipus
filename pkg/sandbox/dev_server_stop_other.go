//go:build !windows && !linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// devServerOnlyEnded can't be answered without /proc: false, so the caller
// goes by the signal's own answer.
func devServerOnlyEnded(int) bool { return false }
