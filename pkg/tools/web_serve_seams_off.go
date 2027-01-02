// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !s1seams

package tools

import "github.com/elicify-ai/omnipus/pkg/sandbox"

// launchDevChild is the start of a dev-server program. The s1seams test build
// has its own version with a fault point (web_serve_s1seams.go).
func (t *WebServeTool) launchDevChild(
	parts []string, workspaceDir, logRoot string, env []string, port int32, limits sandbox.Limits,
) (*sandbox.DevServerChild, *sandbox.BackgroundLog, error) {
	return sandbox.StartDevServerChild(parts, workspaceDir, logRoot, env, port, limits)
}
