//go:build s1seams

package tools

import "sync/atomic"

type filePathHook struct{ fn func(string) }

var fileChangeHook, fileReadHook atomic.Pointer[filePathHook]

// SetFileChangeLockAcquiredForTest sets a hook between acquisition and reauthorization.
// Call the returned restore function after all calls using the hook have exited.
func SetFileChangeLockAcquiredForTest(fn func(realPath string)) (restore func()) {
	return setFilePathHook(&fileChangeHook, fn)
}

// SetFileReadPauseForTest sets a hook inside an authorized, open file read.
// Call the returned restore function after all calls using the hook have exited.
func SetFileReadPauseForTest(fn func(realPath string)) (restore func()) {
	return setFilePathHook(&fileReadHook, fn)
}

func setFilePathHook(slot *atomic.Pointer[filePathHook], fn func(string)) func() {
	previous := slot.Swap(&filePathHook{fn: fn})
	return func() { slot.Store(previous) }
}

func fileChangeLockAcquired(realPath string) {
	if hook := fileChangeHook.Load(); hook != nil && hook.fn != nil {
		hook.fn(realPath)
	}
}

func fileReadPause(handle *PathHandle) {
	if hook := fileReadHook.Load(); hook != nil && hook.fn != nil {
		hook.fn(handle.abs)
	}
}
