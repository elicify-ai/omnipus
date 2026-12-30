// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ADR-057 W15/W15b, FR-048, FR-050, FR-101 (U4) — UnifiedStore's per-session
// striped lock and the FR-101 lock-order observation seam.
//
// Before this file, UnifiedStore.mu was a single store-global sync.RWMutex
// (unified.go:161, pre-ADR-057): NewSession held it across two fsync+rename
// cycles plus a directory fsync, and AppendTranscript held it on every
// streamed transcript line, across the append AND a full meta rewrite. Under
// ADR-057 every delegation becomes a real session, so a wide fan-out
// serializes N fsync-bound creates behind one mutex and stalls token
// streaming in every OTHER session in the store (R-8).
//
// FR-048 replaces UnifiedStore.mu with two independent primitives:
//
//  1. A 64-shard FNV-32a keyed mutex pool (u4SessionStripedLock, this file),
//     one shard per session id, giving concurrent sessions independent lock
//     paths. Shape copied VERBATIM from pkg/session/lifecycle_lock.go:17-39's
//     lifecycleStripedLock — do not reinvent the hashing scheme.
//  2. A narrow us.cacheMu (declared in unified.go, next to metaCache) guarding
//     ONLY metaCache, cacheLoadFailures, and the FR-097 parent index — never
//     held across an os.* or fileutil.* call (FR-049).
//
// Lock order (FR-050): sessionLock(id) -> cacheMu, one-directional. Production
// holds at most one session shard at once. Retention checks one session at a
// time and drops the shard before waiting for its save. CreateSessionWithID
// reads the parent under its shard, releases it, then acquires the child's.
//
// FR-101 lock-order seam: the race detector cannot prove acquisition order.
// Every shard acquire/release in this package funnels through the
// package-level sessionLockAcquireFn/sessionLockReleaseFn vars below rather
// than calling (*sync.Mutex).Lock/Unlock directly. The default implementation
// IS the direct call; a test in this package (and ONLY a test in this
// package — these are unexported) may swap them to also record (shard,
// acquire-or-release) before delegating to the same default, making the
// recorded order observable without weakening real mutual exclusion.
//
// Cross-unit contract (spec line ~1007): U2's CreateSessionWithID
// (pkg/session/unified_api.go) depends on lockSession's exact name and
// signature to implement FR-082's protocol. Do not rename it.
//
// ADR-086 cross-package lock order (delivery-plan C-26, wave S2 documents /
// wave S3 implements the retention pass this governs): the goal store
// (pkg/goal, S1) introduces a SECOND lock class alongside this package's
// session shards. The two-package order is fixed and one-directional:
//
//	goalLock(goalID) -> sessionLock(sessionID) -> cacheMu
//
// i.e. a caller already holding a goal store lock may acquire a session
// shard via lockSession or cacheMu; the reverse acquisition order (session
// shard or cacheMu held, then a goal lock taken) is forbidden. This matters
// specifically for goal retention (GOAL-FR-043): the goal sweep is a separate
// pass, run with no session shard held, using the same retention days.
//
// Windows posture (unchanged by this addition, restated here because it
// governs the goal store the same way it governs this one):
// fileutil.WithFlock is a documented no-op on Windows
// (pkg/fileutil/flock_windows.go), so the goal store's cross-process
// mutual-exclusion guarantee, like this package's own, is POSIX-only — on
// Windows only the in-process striped mutex protects concurrent writes to
// either store. go test -race is not a lock-order checker (see the FR-101
// seam above): an inversion of the order stated here must be prevented by
// following this documented protocol, not discovered by a race run that
// does not happen to deadlock.
package session

import (
	"hash/fnv"
	"sync"
)

// u4NumSessionLockShards is the session-store shard count (FR-048(a)),
// matching pkg/session/lifecycle_lock.go's 64-shard convention.
const u4NumSessionLockShards = 64

// u4SessionStripedLock is the 64-shard FNV-32a keyed mutex pool backing
// UnifiedStore's per-session locking. Shape copied verbatim from
// pkg/session/lifecycle_lock.go:17-39's lifecycleStripedLock — a fixed-size
// array of shards, O(1) memory regardless of session count, no reinvented
// hashing scheme.
type u4SessionStripedLock struct {
	locks [u4NumSessionLockShards]sync.Mutex
}

// u4ShardFor returns the shard index for key using the same FNV-32a scheme
// as lifecycleStripedLock.Get. It is a free function (not just a method) so
// a test can compute shard(parentID)/shard(childID) independently of any
// UnifiedStore instance (BDD-92's "acquire(shard(parent))" assertions).
func u4ShardFor(key string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key)) // hash.Hash.Write never returns an error
	return h.Sum32() % u4NumSessionLockShards
}

// shard resolves key to its index and backing mutex in one hash computation.
func (s *u4SessionStripedLock) shard(key string) (uint32, *sync.Mutex) {
	idx := u4ShardFor(key)
	return idx, &s.locks[idx]
}

// sessionLockAcquireFn / sessionLockReleaseFn are the FR-101 lock-order
// observation seam described in this file's doc comment. NEVER exported —
// overriding from outside this package would defeat the seam's purpose of
// letting only an in-package test observe real acquisition order.
var (
	sessionLockAcquireFn = func(shard uint32, mu *sync.Mutex) { mu.Lock() }
	sessionLockReleaseFn = func(shard uint32, mu *sync.Mutex) { mu.Unlock() }
)

// sessionLockHandle is one acquired session shard. Unlock MUST be called
// exactly once, and releases through the same FR-101 seam that acquired it.
type sessionLockHandle struct {
	shard uint32
	mu    *sync.Mutex
}

// Unlock releases the shard this handle holds.
func (h *sessionLockHandle) Unlock() {
	sessionLockReleaseFn(h.shard, h.mu)
}

// lockSession acquires the shard for the given session id (FR-048(a)) through
// the FR-101 seam and returns a handle whose Unlock releases it.
//
// This is the SOLE entry point for per-session locking in the store — every
// method in unified.go that used to take us.mu now takes exactly one
// session's shard via this method for the duration of its filesystem work
// (and, where applicable, the narrower cacheMu nested inside it).
//
// U2's CreateSessionWithID (pkg/session/unified_api.go, cross-unit request,
// spec line ~1007) depends on this exact method name and signature to
// implement FR-082's two-shard protocol: read the parent's meta under
// lockSession(parentID), Unlock it, THEN lockSession(childID) to create the
// child — never both held at once (FR-050).
func (us *UnifiedStore) lockSession(id string) *sessionLockHandle {
	shard, mu := us.sessionLocks.shard(id)
	sessionLockAcquireFn(shard, mu)
	return &sessionLockHandle{shard: shard, mu: mu}
}

// lockAllSessionShards is only an instrumentation control for the lock-order
// test. No production operation takes every shard. The control acquires and
// releases in ascending index order through the same observation seam.
func (us *UnifiedStore) lockAllSessionShards() (unlock func()) {
	for i := uint32(0); i < u4NumSessionLockShards; i++ {
		sessionLockAcquireFn(i, &us.sessionLocks.locks[i])
	}
	return func() {
		for i := uint32(0); i < u4NumSessionLockShards; i++ {
			sessionLockReleaseFn(i, &us.sessionLocks.locks[i])
		}
	}
}
