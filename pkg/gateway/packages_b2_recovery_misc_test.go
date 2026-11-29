package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func b2MapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// B2-S-105: a pre-B2 staging journal is still finished forward, and the orphan
// sweep keeps every pending record named by an operation record, whatever its
// state.
func TestPackagesB2LegacyJournalAndOwnedPending(t *testing.T) {
	f := b2RecoverySeed(t, 1, 1, 0)
	f.doc["state"] = "done"
	f.doc["retain_until"] = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)
	f.write(t)
	id := "55555555-5555-4555-8555-555555555555"
	writePublished(t, f.api.homePath, id, f.ws)
	writeStagingJournal(t, f.api.homePath, "legacy-b2-control", id, f.ws, omnpkg.JournalStarted)
	f.boot(t)
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "the pre-B2 published journal still finishes forward")
	require.NoDirExists(t, filepath.Join(f.api.homePath, "backups", ".staging", "legacy-b2-control"))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".pending"),
		"a pending record named by an operation record is not an orphan, whatever the record state")
}
