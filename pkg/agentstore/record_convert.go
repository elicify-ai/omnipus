// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agentstore

// Skills & Tools C-19 "One writer rule" for agent records: every write of an
// agent record reads it inside the record's entity lock and converts what it
// read first (step A: a stored per-agent Skill value becomes per-skill
// overrides), so a write never drops an old value that was not yet
// converted and a delayed converter never writes a stale result. The
// conversion needs the skill list of the agent's mounts, which pkg/skillperm
// reads; it imports this package, so it registers its converter here.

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

// RecordConverter returns the converted form of one agent record's stored
// bytes, read under home. A record that needs no conversion, cannot be
// converted yet (its skill list is incomplete) or is malformed is returned
// as it is; the converter logs why.
type RecordConverter func(home, id string, raw []byte) []byte

var recordConverter RecordConverter

// RegisterRecordConverter installs the converter every record writer
// applies. It is called from a package init (pkg/skillperm), before any
// write.
func RegisterRecordConverter(fn RecordConverter) { recordConverter = fn }

func (s *Store) convertRecord(id string, raw []byte) []byte {
	if recordConverter == nil {
		return raw
	}
	return recordConverter(s.home, id, raw)
}

// UpdateRaw is the one entry for a whole-record write of agent id (C-19):
// inside the record's entity lock it reads the stored bytes, converts them,
// calls change with the converted bytes and writes what change returns with
// an atomic write when it differs from the stored bytes. written reports
// whether a write happened. A missing record is entity.ErrNotFound.
func (s *Store) UpdateRaw(id string, change func(converted []byte) (next []byte, err error)) (written bool, err error) {
	if err := ValidateAgentID(id); err != nil {
		return false, err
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
		converted := s.convertRecord(id, raw)
		var changeErr error
		next, changeErr = change(converted)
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
		if decodeErr := json.Unmarshal(next, &rec); decodeErr == nil {
			if rec.ID == "" {
				rec.ID = id
			}
			if notifyErr := s.notifyOverlaid(id, &rec); notifyErr != nil {
				return true, notifyErr
			}
		}
	}
	return written, nil
}

// updateConverted is the read-modify-write every typed record writer uses:
// inside the record's entity lock it reads the stored bytes, converts them,
// decodes the converted record, applies mutate and writes the result.
func (s *Store) updateConverted(id string, mutate func(*config.AgentConfig) error) (*config.AgentConfig, error) {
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
		rec, decodeErr := decodeRecord(id, s.convertRecord(id, raw))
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

// convertedState replaces the decoded record of a state read with the
// decoded converted record, so a state writer starts from the converted
// record (C-19). The stored bytes and the revision stay as read.
func (s *Store) convertedState(id string, state *State, stored []byte) error {
	converted := s.convertRecord(id, stored)
	if bytes.Equal(converted, stored) {
		return nil
	}
	rec, err := decodeRecord(id, converted)
	if err != nil {
		return err
	}
	state.Agent = rec
	return nil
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
