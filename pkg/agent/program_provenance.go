// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func (al *AgentLoop) wakeProvenance(sessionID string) joborigin.Value {
	store := al.GetSessionLifecycleStore()
	if store == nil || sessionID == "" {
		return ""
	}
	rec, err := store.Load(sessionID)
	if errors.Is(err, session.ErrLifecycleNotFound) {
		return ""
	}
	if err != nil || rec.Provenance == joborigin.Damaged {
		logger.WarnCF("agent", "saved job origin is unreadable", map[string]any{
			"session_id": sessionID, "file": filepath.Join(store.Dir(), sessionID+".jsonl"),
		})
		return joborigin.Damaged
	}
	return rec.Provenance
}

// directWorkOrigin takes the captured plan origin or the task run's lifecycle copy.
func (al *AgentLoop) directWorkOrigin(ctx context.Context, sessionID string) inputOrigin {
	if p, ok := ctx.Value(scheduledInputProvenanceKey{}).(joborigin.Value); ok {
		return inputOrigin{provenance: p}
	}
	return inputOrigin{provenance: al.wakeProvenance(sessionID)}
}

func goalWakeProvenance(goalID string) joborigin.Value {
	store := resolveGoalRecordStore()
	g, err := store.Get(goalID)
	if err != nil || g.Provenance == joborigin.Damaged {
		logger.WarnCF("agent", "saved goal origin is unreadable", map[string]any{
			"goal_id": goalID, "file": filepath.Join(store.Dir(), goalID+".json"),
		})
		return joborigin.Damaged
	}
	return g.Provenance
}

// setJobOrigin records the last origin under the admitted execution's claim.
// A helper keeps its launch copy even when it runs a turn for a different job.
func (al *AgentLoop) setJobOrigin(ts *turnState, v joborigin.Value) {
	store := al.GetSessionLifecycleStore()
	claim := al.tsExecutionClaim(ts, "")
	if store != nil && claim.RunID != "" && v != "" {
		unchanged := errors.New("job origin unchanged")
		if err := store.Mutate(claim.SessionID, func(rec *session.LifecycleRecord) error {
			if !claim.matches(rec) {
				return session.ErrLifecycleNotFound
			}
			if rec.SteeredBy != nil || rec.Provenance == v {
				return unchanged
			}
			rec.Provenance = v
			return nil
		}); err != nil && !errors.Is(err, unchanged) {
			logger.WarnCF("agent", "could not save the job origin", map[string]any{"session_id": claim.SessionID})
			v = joborigin.Damaged
		}
	}
	ts.origin.SetProgramOrigin(v)
}

// replaceSteeredOrigin saves an accepted instruction's origin on the steered
// target's record: the instructing turn's current job origin replaces the
// helper's saved copy, so every later entry path — dispatch, revival, wake,
// post-turn drain — reads it. Best-effort by design: the instruction is
// already accepted and queued when this runs, so a store failure is logged
// and the prior origin stays until the next instruction.
func (al *AgentLoop) replaceSteeredOrigin(sessionID string, origin joborigin.Value) {
	store := al.GetSessionLifecycleStore()
	if store == nil || sessionID == "" || origin == "" {
		return
	}
	unchanged := errors.New("instruction origin unchanged")
	if err := store.Mutate(sessionID, func(rec *session.LifecycleRecord) error {
		if !rec.ReplaceSteeredOrigin(origin) {
			return unchanged
		}
		return nil
	}); err != nil && !errors.Is(err, unchanged) {
		logger.WarnCF("agent", "could not save the instruction origin on the helper", map[string]any{"session_id": sessionID})
	}
}
