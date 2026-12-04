package omnpkg

import (
	"context"
	"sync"
)

// OpSlot is the one package-operation slot (large files LJ-12 as changed by
// CA ruling 38 and its correction): an export (with its export check) and
// the checking of an upload (the extraction) take it; apply and undo stay
// outside it (they already run one at a time, 409 import_in_progress). A
// second operation waits for the slot, holding its connection, and is never
// refused for waiting; there is no threshold and no setting. The slot keeps
// the heap of large packages to one operation at a time (LJT-18 figures).
type OpSlot struct {
	ch chan struct{}
}

// NewOpSlot returns a free slot.
func NewOpSlot() *OpSlot {
	return &OpSlot{ch: make(chan struct{}, 1)}
}

// Acquire waits until the slot is free or ctx ends. On success the caller
// must call release exactly once when its operation ends; a second call is
// a no-op. When ctx ends first the slot is not taken and ctx.Err() is
// returned, so a person who closes the connection while waiting leaves
// nothing behind.
func (s *OpSlot) Acquire(ctx context.Context) (release func(), err error) {
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s.ch <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var once sync.Once
	return func() { once.Do(func() { <-s.ch }) }, nil
}

// packageOps is this process's one slot: one install runs in one gateway
// process, and the export and upload routes share it.
var packageOps = NewOpSlot()

// AcquirePackageOp takes this process's package-operation slot (see OpSlot).
func AcquirePackageOp(ctx context.Context) (release func(), err error) {
	return packageOps.Acquire(ctx)
}
