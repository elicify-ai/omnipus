// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"errors"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func provenanceOrigins(v joborigin.Value) []string {
	if v == "" {
		return nil
	}
	return []string{string(v)}
}

func storedProvenance(origins []string) joborigin.Value { return joborigin.FromList(origins) }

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

func (al *AgentLoop) sessionInstructionOrigin(sessionID string) inputOrigin {
	if p, ok := al.planOwningSession(sessionID); ok {
		return inputOrigin{provenance: storedProvenance(p.Provenance).OrWeb()}
	}
	return inputOrigin{provenance: al.wakeProvenance(sessionID).OrWeb()}
}

func (al *AgentLoop) goalWakeProvenance(sessionID, goalID string) joborigin.Value {
	if g, err := resolveGoalRecordStore().Get(goalID); err == nil && g != nil {
		return storedProvenance(g.Provenance).OrWeb()
	}
	return al.wakeProvenance(sessionID).OrWeb()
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
