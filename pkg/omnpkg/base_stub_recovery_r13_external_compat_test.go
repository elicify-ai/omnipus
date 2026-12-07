package omnpkg_test

// Lead-authorized aa79 test-only interface bridges. Recovery tests use real
// DirStore and RecoveryOps, not these unrelated agent/workspace/scratch
// services. Accidental use of an unavailable service fails, never fakes success.
// This file and its internal-package companion are a separate compatibility
// commit; no existing assertion, signature or production file is changed.

import (
	"errors"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func (*fakeHost) Agents() omnpkg.AgentAccess { return nil }

func (*fakeWorkspaces) JoinTeam(string, string) (bool, error) {
	return false, errors.New("R13 compatibility bridge: workspace JoinTeam is unavailable; recovery must use RecoveryOps")
}

func (*fakeWorkspaces) LeaveTeam(string, string, *omnpkg.UndoGuard) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errors.New("R13 compatibility bridge: workspace LeaveTeam is unavailable; recovery must use RecoveryOps")
}

func (*fakePrivate) TempDir(string) (string, error) {
	return "", errors.New("R13 compatibility bridge: memory-only private scratch is unavailable; recovery must use real DirStore")
}
