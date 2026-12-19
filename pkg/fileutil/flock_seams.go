// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fileutil

import "sync/atomic"

// Test seams of WithFlock (Skills & Tools spec, tests 72 and 74).

var (
	unlockFault atomic.Pointer[func(lockPath string) error]
	flockNoop   atomic.Bool
)

// SetUnlockFaultForTest makes WithFlock's release report f's error after fn
// returned, as a failed unlock would. Tests only.
func SetUnlockFaultForTest(f func(lockPath string) error) (restore func()) {
	prev := unlockFault.Swap(&f)
	return func() { unlockFault.Store(prev) }
}

// SetFlockNoopForTest makes WithFlock call fn straight through without a file
// lock, as on Windows, so only the in-process mutexes exclude writers. Tests
// only.
func SetFlockNoopForTest() (restore func()) {
	prev := flockNoop.Swap(true)
	return func() { flockNoop.Store(prev) }
}

func unlockFaultFor(lockPath string) error {
	if f := unlockFault.Load(); f != nil && *f != nil {
		return (*f)(lockPath)
	}
	return nil
}
