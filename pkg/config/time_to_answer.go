// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import "time"

// DefaultToolApprovalTimeout applies when gateway.tool_approval_timeout is unset.
const DefaultToolApprovalTimeout = 600 * time.Second

// TimeToAnswer is how long a call that needs a person waits for the answer: a
// question for approval, or the second step of a website's sign-in.
func (g GatewayConfig) TimeToAnswer() time.Duration {
	if g.ToolApprovalTimeout <= 0 {
		return DefaultToolApprovalTimeout
	}
	return time.Duration(g.ToolApprovalTimeout) * time.Second
}
