package webrtc

import (
	"slices"
	"sync"
)

// inputObservationLog records queue callback observations without using the
// test clock as a memory barrier. Assertions receive their own slice.
type inputObservationLog[T any] struct {
	mu   sync.Mutex
	rows []T
}

func (r *inputObservationLog[T]) add(row T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, row)
}

func (r *inputObservationLog[T]) snapshot() []T {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.rows)
}

// inputObservationCell holds a scalar that a callback may write after an
// earlier observation, even if the earlier observation followed synctest.Wait.
type inputObservationCell[T any] struct {
	mu    sync.Mutex
	value T
}

func (r *inputObservationCell[T]) update(change func(T) T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value = change(r.value)
}

func (r *inputObservationCell[T]) store(value T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value = value
}

func (r *inputObservationCell[T]) snapshot() T {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.value
}
