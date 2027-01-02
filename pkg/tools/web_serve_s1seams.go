// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build s1seams

package tools

import "github.com/elicify-ai/omnipus/pkg/sandbox"

// The dev-server start's pause and fault points for tests. They are compiled
// only in the s1seams test build, so a normal build has no such methods.

// SetPreviewBeforePublishHookForTest registers fn to run in a dev-server start
// of this tool after the port has answered and before the last look that
// hands out the link. Blocking in fn pauses that one call there. nil removes
// the hook.
func (t *WebServeTool) SetPreviewBeforePublishHookForTest(fn func()) {
	t.devBeforePublish = fn
}

// SetPreviewPostStartLimitsHookForTest registers fn to run in a dev-server
// start of this tool at the step that sets the limits after the program has
// started. When fn returns an error, that error stands in for the step's own;
// when it returns nil, the real step runs. nil removes the hook.
func (t *WebServeTool) SetPreviewPostStartLimitsHookForTest(fn func() error) {
	t.devPostStartFault = fn
}

// launchDevChild is the start of a dev-server program, with the registered
// fault at the limits step. It is a named function, not a stored one, so the
// spawn inventory can follow the child's environment through it (FR-239).
func (t *WebServeTool) launchDevChild(
	parts []string, workspaceDir, logRoot string, env []string, port int32, limits sandbox.Limits,
) (*sandbox.DevServerChild, *sandbox.BackgroundLog, error) {
	if t.devPostStartFault == nil {
		return sandbox.StartDevServerChild(parts, workspaceDir, logRoot, env, port, limits)
	}
	return sandbox.StartDevServerChildWithLimitsFaultForTest(
		parts, workspaceDir, logRoot, env, port, limits, t.devPostStartFault)
}
