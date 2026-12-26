package browsersession

import (
	"errors"
	"sync"
	"sync/atomic"
)

// Test-only hooks (FR-099 "a test-only hook, following the existing
// Set…ForTest pattern"). No production path sets them; every stop is
// idempotent.

var errWriteRefusedForTest = errors.New("write refused by the test hook")

var (
	writeFailHook    atomic.Pointer[func() bool]
	writeBarrierHook atomic.Pointer[func() <-chan struct{}]
	lockRecordHook   atomic.Pointer[func(goroutine, site string)]

	lockBarrierMu sync.Mutex
	lockBarriers  = map[string]func() <-chan struct{}{} // operation -> one-shot hold
)

func failNextWrite() bool {
	if f := writeFailHook.Load(); f != nil {
		return (*f)()
	}
	return false
}

func holdWrite() {
	if f := writeBarrierHook.Load(); f != nil {
		<-(*f)()
	}
}

func recordLock(goroutine, site string) {
	if f := lockRecordHook.Load(); f != nil {
		(*f)(goroutine, site)
	}
}

func registryLockBarrier(op string) {
	lockBarrierMu.Lock()
	hold, ok := lockBarriers[op]
	if ok {
		delete(lockBarriers, op) // the NEXT operation of that kind only
	}
	lockBarrierMu.Unlock()
	if ok {
		<-hold()
	}
}

func installHook[T any](p *atomic.Pointer[T], v T) (stop func()) {
	p.Store(&v)
	var once sync.Once
	return func() { once.Do(func() { p.Store(nil) }) }
}

// SetWriteFailForTest calls fail before every browser_sessions.json write;
// true makes that write fail. config.json writes are unaffected.
func SetWriteFailForTest(fail func() bool) (stop func()) { return installHook(&writeFailHook, fail) }

// SetWriteBarrierForTest blocks each browser_sessions.json write on the
// channel hold returns, then completes it.
func SetWriteBarrierForTest(hold func() <-chan struct{}) (stop func()) {
	return installHook(&writeBarrierHook, hold)
}

// SetRegistryLockHookForTest records every registry-lock acquisition.
func SetRegistryLockHookForTest(record func(goroutine, site string)) (stop func()) {
	return installHook(&lockRecordHook, record)
}

// SetRegistryLockBarrierForTest holds the next operation of the named kind
// ("sign-in" or "password-change") while it holds the registry lock, after
// its password check and before it publishes, ends or writes anything.
func SetRegistryLockBarrierForTest(operation string, hold func() <-chan struct{}) (stop func()) {
	lockBarrierMu.Lock()
	lockBarriers[operation] = hold
	lockBarrierMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			lockBarrierMu.Lock()
			delete(lockBarriers, operation)
			lockBarrierMu.Unlock()
		})
	}
}
