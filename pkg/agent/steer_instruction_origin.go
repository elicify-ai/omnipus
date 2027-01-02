// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// takeLeadOrigin gives a helper the job origin of the lead whose queued
// instruction it reads now: saved on its record, and on its live turn for the
// next command. An empty origin (a notice) changes nothing.
func (al *AgentLoop) takeLeadOrigin(scope string, v joborigin.Value) error {
	if v == "" {
		return nil
	}
	sessionID := normalizeSteeringScope(scope)
	if err := al.GetSessionLifecycleStore().Mutate(sessionID, func(rec *session.LifecycleRecord) error {
		rec.Provenance = v
		return nil
	}); err != nil {
		return fmt.Errorf("save the instruction's job origin on %q: %w", sessionID, err)
	}
	if ts := al.getActiveTurnState(sessionID); ts != nil {
		ts.origin.SetProgramOrigin(v)
	}
	return nil
}

type leadOriginKey struct{}

// withLeadOrigin carries a lead's job origin to a revival that runs outside
// the lead's own turn.
func withLeadOrigin(ctx context.Context, v joborigin.Value) context.Context {
	return context.WithValue(ctx, leadOriginKey{}, v)
}

// revivalLeadOrigin is the job origin a revived helper takes from its lead's
// instruction. A resume without text, or by a person, has none.
func revivalLeadOrigin(ctx context.Context, instruction string) joborigin.Value {
	if v, ok := ctx.Value(leadOriginKey{}).(joborigin.Value); ok {
		return v
	}
	if strings.TrimSpace(instruction) == "" {
		return ""
	}
	return tools.ToolJobOrigin(ctx)
}
