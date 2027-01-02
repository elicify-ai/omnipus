// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// applyInstructionOrigin is the instruction handover's record write, run
// inside the revive's own record mutation: an accepted instruction from a
// steering session replaces the target's saved job origin with the
// instructing turn's current origin, so the revived turn runs under it from
// its first command and everything it reports back carries it. A bare
// continuation (no instruction text), a person's revive of their own or
// another ordinary conversation (no writer origin), and an ordinary root
// never change the record.
func applyInstructionOrigin(rec *session.LifecycleRecord, origin joborigin.Value, instruction string) {
	if origin == "" || strings.TrimSpace(instruction) == "" {
		return
	}
	rec.ReplaceSteeredOrigin(origin)
}

// EnqueueSteeringMessageWithOrigin is EnqueueSteeringMessageWithStatus for a
// delegate instruction that hands its writer's current job origin to the
// target: when the instruction is accepted, origin replaces a steered
// target's saved origin, and the queued item carries it so a running target
// applies it from the first command after it reads the instruction. An empty
// origin is the plain enqueue.
func (al *AgentLoop) EnqueueSteeringMessageWithOrigin(scope, agentID string, msg providers.Message, correlationID string, origin joborigin.Value) (string, EnqueueStatus, error) {
	resolved, status, err := al.enqueueDelegateSteer(scope, agentID, msg, correlationID, origin)
	return resolved, status, curateSteerRefusal(scope, err)
}
