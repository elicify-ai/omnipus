// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !race || !linux

package preview

// programMemory is the data-size limit of program helpers (AD-6) for every
// build except the Linux race build: release builds on every OS, and the
// race build on Windows and macOS. Only the Linux race build raises it
// (programs_limit_race.go).
const programMemory = 512 << 20
