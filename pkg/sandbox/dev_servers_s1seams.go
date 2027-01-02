// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build s1seams

package sandbox

// The dev-server observation and fault points for tests. They are compiled
// only in the s1seams test build, so a normal build has no such methods and
// its stop path runs with empty hooks.

// SetPreviewStopSignalHookForTest registers fn to run right before each stop
// signal of this registry goes out (the polite one and the forced one, to a
// registered server or an untracked one). When fn returns an error, the
// signal is not sent and the error stands in for the signal's own result.
// nil removes the hook.
func (r *DevServerRegistry) SetPreviewStopSignalHookForTest(fn func() error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks.beforeSignal = fn
}

// SetPreviewHardStopHookForTest registers fn to run right before the forced
// stop of a server of this registry, after the polite stop and its wait. When
// fn returns an error, the forced stop is not sent and the error stands in
// for its result: the stop then ends as refused. nil removes the hook.
func (r *DevServerRegistry) SetPreviewHardStopHookForTest(fn func() error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks.beforeHardStop = fn
}

// SetPreviewStopJoinObserverForTest registers fn to run when a caller starts
// to wait for a stop that another caller runs, before it waits. nil removes
// the observer.
func (r *DevServerRegistry) SetPreviewStopJoinObserverForTest(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks.joined = fn
}

// StartDevServerChildWithLimitsFaultForTest is StartDevServerChild with fault
// run at the step that sets the limits after the program has started. When
// fault returns an error, that error stands in for the step's own; when it
// returns nil, the real step runs.
func StartDevServerChildWithLimitsFaultForTest(
	parts []string,
	workspaceDir string,
	logRoot string,
	env []string,
	port int32,
	limits Limits,
	fault func() error,
) (*DevServerChild, *BackgroundLog, error) {
	return startDevServerChild(parts, workspaceDir, logRoot, env, port, limits, fault)
}
