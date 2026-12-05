// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agentstore

// Skills & Tools C-3 "Unrecognised stored values read as Deny" (CA ruling
// Q-A, FR-098) for agent records: every read of a record (Get, List,
// ReadState) and the copy handed to the registry after a write read an
// unrecognised value in tools.builtin.policies or tools.skills.policies as
// deny. A read from disk logs one Error line per value. Writers decode the
// stored record without this, so a typed writer keeps the stored text until
// that value is saved again.

import (
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// normalizeRead makes the unrecognised permission values of a record read
// from disk read as deny and logs each one, naming the record's file.
func (s *Store) normalizeRead(agent *config.AgentConfig) {
	if agent == nil {
		return
	}
	config.NormalizeAgentPermissions(agent, filepath.Join(s.inner.Dir(), agent.ID+".json"))
}

// notifyWritten hands the registry a record just written, with its
// unrecognised permission values read as deny, the same values Get returns.
// The record is copied first: rec (the caller's record, or the one returned
// to it) is not changed.
func (s *Store) notifyWritten(id string, rec *config.AgentConfig) {
	if s.notifier == nil || rec == nil {
		return
	}
	notified := *rec
	config.NormalizeAgentPermissions(&notified, "")
	s.notifier.AgentUpserted(id, &notified)
}
