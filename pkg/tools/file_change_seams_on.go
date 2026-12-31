//go:build s1seams

package tools

import (
	"context"
	"sync"
	"sync/atomic"
)

const fileChangeLockSeams = true

// FileChangeLockObservation reports an acquisition or a failed TryLock on the
// selected file mutex. Legacy picture acquisitions report only RealPath.
type FileChangeLockObservation struct {
	Context   context.Context
	RealPath  string
	Lock      *sync.Mutex
	Contended bool
}

type fileChangeLockHook struct {
	fn func(FileChangeLockObservation)
}
type filePathHook struct{ fn func(string) }

var fileChangeHook atomic.Pointer[fileChangeLockHook]
var fileReadHook atomic.Pointer[filePathHook]

// SetFileChangeLockAcquiredForTest observes acquisition after unlock cleanup is
// installed, or contention before the blocking Lock. Call the returned restore
// function after all calls using the hook have exited.
func SetFileChangeLockAcquiredForTest(fn func(FileChangeLockObservation)) (restore func()) {
	previous := fileChangeHook.Swap(&fileChangeLockHook{fn: fn})
	return func() { fileChangeHook.Store(previous) }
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

// tryObservedFileChangeLock leaves acquisition to the caller's blocking Lock
// when there is no observer or the selected mutex could not be acquired.
func tryObservedFileChangeLock(ctx context.Context, realPath string, stripe *sync.Mutex) bool {
	hook := fileChangeHook.Load()
	if hook == nil || hook.fn == nil {
		return false
	}
	if stripe.TryLock() {
		return true
	}
	hook.fn(FileChangeLockObservation{Context: ctx, RealPath: realPath, Lock: stripe, Contended: true})
	return false
}

// Picture output retains its path-only acquired notification.
func fileChangeLockAcquired(realPath string) {
	if hook := fileChangeHook.Load(); hook != nil && hook.fn != nil {
		hook.fn(FileChangeLockObservation{RealPath: realPath})
	}
}

func observeFileChangeLockAcquired(ctx context.Context, realPath string, stripe *sync.Mutex) {
	if hook := fileChangeHook.Load(); hook != nil && hook.fn != nil {
		hook.fn(FileChangeLockObservation{Context: ctx, RealPath: realPath, Lock: stripe})
	}
}

func fileReadPause(handle *PathHandle) {
	if hook := fileReadHook.Load(); hook != nil && hook.fn != nil {
		hook.fn(handle.abs)
	}
}
