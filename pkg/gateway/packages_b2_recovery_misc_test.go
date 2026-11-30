package gateway

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2A-17: the orphan-pending sweep keeps every pending agent named in any
// unfinished journal's list, and a pre-B2 journal (one new_agent_id) is still
// recovered as today — finished forward when its agent is published (S1a).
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
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".pending"),
		"B2A-17: a pending agent named in an unfinished journal's list is not an orphan")
}
