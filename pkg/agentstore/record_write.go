// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agentstore

// Skills & Tools C-19 "One writer rule" for agent records: every write of an
// agent record reads it inside the record's entity lock and applies its own
// change to what it read, so a delayed writer never writes a stale result.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// UpdateRaw is the one entry for a whole-record write of agent id (C-19):
// inside the record's entity lock it reads the stored bytes, calls change
// with them and writes what change returns with
// an atomic write when it differs from the stored bytes. written reports
// whether a write happened. A missing record is entity.ErrNotFound. When the
// written bytes do not decode as an agent record, the write stays committed
// (written is true) and the error says the running agent list was not told.
func (s *Store) UpdateRaw(id string, change func(stored []byte) (next []byte, err error)) (written bool, err error) {
	if idErr := ValidateAgentID(id); idErr != nil {
		return false, idErr
	}
	var next []byte
	err = s.inner.WithLock(id, func(path string) error {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return entity.ErrNotFound
			}
			return fmt.Errorf("read record: %w", readErr)
		}
		var changeErr error
		next, changeErr = change(raw)
		if changeErr != nil {
			return changeErr
		}
		if next == nil || bytes.Equal(next, raw) {
			return nil
		}
		if writeErr := fileutil.WriteFileAtomic(path, next, 0o600); writeErr != nil {
			if errors.Is(writeErr, fileutil.ErrAfterCommit) {
				written = true
			}
			return writeErr
		}
		written = true
		return nil
	})
	if err != nil {
		return written, fmt.Errorf("agentstore: update record %q: %w", id, err)
	}
	if written {
		var rec config.AgentConfig
		if decodeErr := json.Unmarshal(next, &rec); decodeErr != nil {
			// The write is committed (written stays true, like a commit
			// followed by a failed sync); the running registry was not told.
			return written, fmt.Errorf("agentstore: update record %q: written, but the running agent list was not updated: %w", id, decodeErr)
		}
		if rec.ID == "" {
			rec.ID = id
		}
		s.notifyWritten(id, &rec)
	}
	return written, nil
}

// updateRecord is the read-modify-write every typed record writer uses:
// inside the record's entity lock it reads the stored bytes, decodes them,
// applies mutate and writes the result.
func (s *Store) updateRecord(id string, mutate func(*config.AgentConfig) error) (*config.AgentConfig, error) {
	if err := ValidateAgentID(id); err != nil {
		return nil, err
	}
	var result *config.AgentConfig
	err := s.inner.WithLock(id, func(path string) error {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return entity.ErrNotFound
			}
			return fmt.Errorf("entity: read %q: %w", id, readErr)
		}
		rec, decodeErr := decodeRecord(id, raw)
		if decodeErr != nil {
			return decodeErr
		}
		if mutateErr := mutate(rec); mutateErr != nil {
			return mutateErr
		}
		data, marshalErr := json.MarshalIndent(rec, "", "  ")
		if marshalErr != nil {
			return fmt.Errorf("entity: marshal %q: %w", id, marshalErr)
		}
		if writeErr := fileutil.WriteFileAtomic(path, data, 0o600); writeErr != nil {
			return writeErr
		}
		result = rec
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func decodeRecord(id string, data []byte) (*config.AgentConfig, error) {
	var rec config.AgentConfig
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("entity: parse %q: %w", id, err)
	}
	if rec.ID == "" {
		rec.ID = id
	}
	return &rec, nil
}
