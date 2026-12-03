package agentstore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/elicify-ai/omnipus/pkg/entity"
)

// CaptureForExport runs read while holding id's entity lock: the same
// in-process and sidecar locks ReadState, Update and Delete take, so no store
// write to this agent happens while its files are copied into an export
// (spec-large-files-jobs.md LJ-05, DLJ-3). read receives the path of the
// agent's stored record. One agent at a time, with no other lock held by
// this call (ADR G2). Writers that bypass the store (an agent's own file
// tool) are covered by omnpkg.ReadStable's re-read rule, not by this lock.
//
// A bad ID is refused with ErrInvalidAgentID and a missing agent with
// entity.ErrNotFound, both before read runs; read's own error is returned
// wrapped, so errors.Is and errors.As still see it.
func (s *Store) CaptureForExport(id string, read func(recordPath string) error) error {
	if err := ValidateAgentID(id); err != nil {
		return err
	}
	if read == nil {
		return fmt.Errorf("agentstore: capture %q for export: nil read", id)
	}
	err := s.inner.WithLock(id, func(recordPath string) error {
		if _, statErr := os.Lstat(recordPath); statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				return entity.ErrNotFound
			}
			return statErr
		}
		return read(recordPath)
	})
	if err != nil {
		return fmt.Errorf("agentstore: capture %q for export: %w", id, err)
	}
	return nil
}
