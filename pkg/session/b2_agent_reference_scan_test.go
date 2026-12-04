package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// B2-S-125/P2 positive control: the live writer must publish the identity
// before NewSession returns; no explicit flush or restart is permitted here.
func TestB2LiveSessionIdentityIsImmediate(t *testing.T) {
	base := filepath.Join(t.TempDir(), "sessions")
	store, err := NewUnifiedStore(base)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewSession(SessionTypeChat, "webchat", "b2-agent")
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(base, meta.ID, "meta.json"))
	require.NoError(t, err, "P2: real identity already exists before flush")
	var identity map[string]any
	require.NoError(t, json.Unmarshal(raw, &identity))
	require.Equal(t, []any{"b2-agent"}, identity["agent_ids"])
	require.NoError(t, store.DeleteSession(meta.ID))
	require.NoFileExists(t, filepath.Join(base, meta.ID, "meta.json"))
}

// session.ScanAgentReferences(baseDir, agentID) is the spec's new read-only,
// lock-free scan of every session's identity file (DB2-21, B2-S-125). It
// reports `found` (some readable identity names the agent) and `complete`
// (every session folder's identity could be read and parsed, and the base
// folder could be listed). The spec gives no Go return type, so the call goes
// through this port: nil on the unchanged release (every row below then fails
// loudly with "BLOCKED"); test-side reconciliation (the same author) assigns it
// in a bind file once the function exists, adapting the implementer's
// signature (test-disputes.md D31).
var b2ScanRefs func(baseDir, agentID string) (found, complete bool)

type b2ScanRow struct {
	kind     string
	found    bool
	complete bool
	// completeIsPinned is false for the one row where revision 7 is ambiguous
	// about `complete` (test-disputes.md D31 (a)): an absent base folder.
	completeIsPinned bool
	// closeBeforeScan closes the live store first, so the tree can be compared
	// byte for byte before and after the scan without background writers.
	closeBeforeScan bool
}

var b2ScanRows = []b2ScanRow{
	{kind: "live_session", found: true, complete: true, completeIsPinned: true},
	{kind: "deleted_session", found: false, complete: true, completeIsPinned: true},
	{kind: "unrelated_session", found: false, complete: true, completeIsPinned: true},
	{kind: "malformed_among_readable", found: false, complete: false, completeIsPinned: true},
	{kind: "missing_identity", found: false, complete: false, completeIsPinned: true},
	{kind: "absent_base_no_creation", found: false, complete: false, completeIsPinned: false},
	{kind: "empty_base", found: false, complete: true, completeIsPinned: true},
	{kind: "malformed_beside_match", found: true, complete: false, completeIsPinned: true},
	{kind: "closed_store_nothing_written", found: true, complete: true, completeIsPinned: true, closeBeforeScan: true},
}

// b2BuildSessions builds the row's sessions through the live store and returns
// the base folder and a function that closes the store (idempotent; also run at
// cleanup). The store stays open for the live rows, which is the point of P2.
func b2BuildSessions(t *testing.T, kind string) (base string, closeStore func()) {
	t.Helper()
	base = filepath.Join(t.TempDir(), "sessions")
	closeStore = func() {}
	switch kind {
	case "absent_base_no_creation":
		return base, closeStore
	case "empty_base":
		require.NoError(t, os.MkdirAll(base, 0o700))
		return base, closeStore
	}

	store, err := NewUnifiedStore(base)
	require.NoError(t, err)
	var once sync.Once
	closeStore = func() { once.Do(func() { require.NoError(t, store.Close()) }) }
	t.Cleanup(closeStore)

	agent := "b2-agent"
	if kind == "unrelated_session" || kind == "malformed_among_readable" {
		agent = "other-agent"
	}
	meta, err := store.NewSession(SessionTypeChat, "webchat", agent)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(base, meta.ID, "meta.json"))
	switch kind {
	case "deleted_session":
		require.NoError(t, store.DeleteSession(meta.ID))
	case "missing_identity":
		require.NoError(t, os.Remove(filepath.Join(base, meta.ID, "meta.json")))
	case "malformed_among_readable", "malformed_beside_match":
		bad, err := store.NewSession(SessionTypeChat, "webchat", "unrelated")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(base, bad.ID, "meta.json"), []byte("{"), 0o600))
	}
	return base, closeStore
}

// b2ReferenceScan is the DB2-21 rule written out directly from the spec, as an
// independent reading of the same folder. It is the fixture control's oracle for
// "what does this row's folder contain"; it is not a stand-in for production.
func b2ReferenceScan(t *testing.T, base, agentID string) (found, complete, listable bool) {
	t.Helper()
	entries, err := os.ReadDir(base)
	if err != nil {
		return false, false, false
	}
	complete = true
	for _, entry := range entries {
		require.True(t, entry.IsDir(), "the base holds only session folders; unexpected entry %q (test-disputes.md D31 (a) if the live store writes other entries)", entry.Name())
		raw, err := os.ReadFile(filepath.Join(base, entry.Name(), "meta.json"))
		if err != nil {
			complete = false
			continue
		}
		var identity struct {
			AgentIDs []string `json:"agent_ids"`
		}
		if json.Unmarshal(raw, &identity) != nil {
			complete = false
			continue
		}
		for _, id := range identity.AgentIDs {
			if id == agentID {
				found = true
			}
		}
	}
	return found, complete, true
}

// Fixture controls: they pass on the base and prove each row's folder really
// holds what the row claims (so a row cannot pass or fail for an unintended
// reason), by reading the folder the way DB2-21 describes.
func TestB2ScanAgentReferencesFixtures(t *testing.T) {
	for _, row := range b2ScanRows {
		t.Run(row.kind, func(t *testing.T) {
			base, closeStore := b2BuildSessions(t, row.kind)
			if row.closeBeforeScan {
				closeStore()
			}
			found, complete, listable := b2ReferenceScan(t, base, "b2-agent")
			if row.kind == "absent_base_no_creation" {
				require.False(t, listable, "the base folder does not exist")
				require.NoDirExists(t, base)
				return
			}
			require.True(t, listable)
			require.Equal(t, row.found, found, "the folder holds (or does not hold) a readable identity naming b2-agent")
			require.Equal(t, row.complete, complete, "the folder holds (or does not hold) an unreadable identity")
		})
	}
}

// b2CompleteWant words a row's `complete` expectation for the BLOCKED message:
// the one row where revision 7 is ambiguous pins found and the no-creation
// rule but not `complete` (test-disputes.md D31), and must not read as if it did.
func b2CompleteWant(row b2ScanRow) string {
	if !row.completeIsPinned {
		return "unpinned (D31)"
	}
	return strconv.FormatBool(row.complete)
}

func TestB2ScanAgentReferences(t *testing.T) {
	for _, row := range b2ScanRows {
		t.Run(row.kind, func(t *testing.T) {
			base, closeStore := b2BuildSessions(t, row.kind)
			if row.closeBeforeScan {
				closeStore()
			}
			parent := filepath.Dir(base)
			before := b2SessionTree(t, parent)

			if b2ScanRefs == nil {
				t.Fatalf("BLOCKED: session.ScanAgentReferences(baseDir, agentID) not implemented (or its port b2ScanRefs is not bound) — required by B2-S-125 DB2-21; %s expects found=%t complete=%s with no store constructed by the scanner and no disk writes", row.kind, row.found, b2CompleteWant(row))
			}
			found, complete := b2ScanRefs(base, "b2-agent")

			require.Equal(t, row.found, found, "found: some readable identity names the agent")
			if row.completeIsPinned {
				require.Equal(t, row.complete, complete, "complete: every identity read and the base listed")
			}
			if row.kind == "absent_base_no_creation" {
				require.NoDirExists(t, base, "the scan never creates the base folder (a store constructor would)")
			}
			if row.closeBeforeScan {
				require.Equal(t, before, b2SessionTree(t, parent), "a read-only scan changes nothing on disk (no reconcile, no flush, no new file)")
			}
		})
	}
}

// b2SessionTree maps every path under root to its type and content, for the
// before/after comparison of a read-only call.
func b2SessionTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			out[rel] = "dir"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = string(data)
		return nil
	}))
	return out
}
