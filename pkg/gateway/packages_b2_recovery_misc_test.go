package gateway

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// A pre-B2 journal (one new_agent_id) is still recovered as today — finished
// forward when its agent is published (S1a, kept by B2A-16's DB2-1/C6), its
// settled staging folder removed. An unfinished journal's own pending agent is
// settled before the roster (B2A-16): never published, it is undone, so it is
// gone after boot (ruling on item c). Not covered here or anywhere else in
// this package: whether a journal whose recovery failed again keeps its
// referenced pendings across the orphan sweep (the B2A-17 keep).
// TestPackagesB2RecoveryDuringUndo proves only a successful retry — it
// injects no new failure at boot, so it shows every agent of the import gone
// after recovery completes; no test here shows a pending surviving a failed
// recovery.
func TestPackagesB2LegacyJournalAndOwnedPending(t *testing.T) {
	f := b2RecoverySeed(t, 1, 1, 0) // one pending agent named by an unfinished B2 journal
	legacyID := "55555555-5555-4555-8555-555555555555"
	writePublished(t, f.api.homePath, legacyID, f.ws)
	writeStagingJournal(t, f.api.homePath, "legacy-b2-control", legacyID, f.ws, omnpkg.JournalStarted)
	f.boot(t)
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), legacyID+".json"),
		"the pre-B2 published journal still finishes forward")
	require.NoDirExists(t, filepath.Join(f.api.homePath, "backups", ".staging", "legacy-b2-control"),
		"the settled legacy staging folder is removed as today")
	b2RequireGone(t, f, 0)
}
