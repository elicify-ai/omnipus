package systools_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	workspacepkg "github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Spec revision 7, DB2-21 (use inventory), DB2-28 (the recorded self-row is
// ownership evidence for the inventory too), B2-S-125, B2-S-137, B2-S-076 and
// B2-S-075 (b) and (d).
//
// b2AgentUseInventory is this pack's view of sysagent/tools::AgentUseInventory
// (home, agentID, ws): it returns "used", "unused" or "not_checked" and is read
// only. recorded is the self-row recorded at T1 for the agent (nil for "no row"):
// the import's own team entry and a self-row byte-identical to recorded are not
// use; every other reference is. The precedence among the three answers is
// used, then not_checked, then unused (DB2-21). The function does not exist on
// the unchanged release; the port is nil there and every production row fails
// loudly with "BLOCKED". The bind file (test-disputes.md D31) assigns it.
var b2AgentUseInventory func(t *testing.T, home, agentID, ws string, recorded *workspacepkg.DelegationEdge) string

type b2InventoryCase struct{ kind, want string }

var b2InventoryCases = []b2InventoryCase{
	{"live_session_used", "used"},                        // B2-S-125: a session in the live store, no flush
	{"session_deleted_unused", "unused"},                 // B2-S-125: the session deleted through the live store
	{"extra_file_used", "used"},                          // DB2-21 (e): any entry in the agent's folder beyond SOUL.md and AGENT.md
	{"absent_delegation_unused", "unused"},               // B2-S-137: no delegation file is a complete empty graph
	{"incomplete_delegation_not_checked", "not_checked"}, // B2-S-076: an unreadable record is never proof of absence
	{"used_precedes_not_checked", "used"},                // DB2-21 precedence: used beats not_checked
	{"own_self_row_is_not_use", "unused"},                // DB2-21: the unchanged recorded self-row is not use
	{"edited_self_row_is_use", "used"},                   // B2-S-075 (b): an edited self-row is use
	{"person_row_with_null_record_is_use", "used"},       // B2-S-075 (d): with null recorded any self-row is someone else's
	{"no_store_constructed", ""},                         // B2-S-141 / DB2-21: no session store is opened, nothing is created
}

// b2InventoryFixture builds one variant. Every variant but the last owns a live
// session store (the gateway's), exactly as B2-S-125 requires, and puts the
// import's own team entry on W's core_team.
func b2InventoryFixture(t *testing.T, kind string) (string, *workspacepkg.DelegationEdge) {
	t.Helper()
	home := t.TempDir()
	redSeedWorkspace(t, home, b2Ws, workspacepkg.Workspace{ID: b2Ws, CoreTeam: []string{b2ID}})
	if kind == "no_store_constructed" {
		return home, nil
	}
	store, err := session.NewUnifiedStoreWithHome(filepath.Join(home, "sessions"), home)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	switch kind {
	case "live_session_used", "session_deleted_unused", "used_precedes_not_checked":
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", b2ID)
		require.NoError(t, err)
		raw, err := os.ReadFile(filepath.Join(home, "sessions", meta.ID, "meta.json"))
		require.NoError(t, err, "P2: the identity file exists with no flush before the scan")
		var identity map[string]any
		require.NoError(t, json.Unmarshal(raw, &identity))
		require.Equal(t, []any{b2ID}, identity["agent_ids"])
		if kind == "session_deleted_unused" {
			require.NoError(t, store.DeleteSession(meta.ID))
			require.NoDirExists(t, filepath.Join(home, "sessions", meta.ID))
		}
	case "extra_file_used":
		dir := filepath.Join(home, "agents", b2ID)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("user data"), 0o600))
	}

	var recorded *workspacepkg.DelegationEdge
	row10 := b2SeedRow(t, b2ID, nil, 10)
	row5 := b2SeedRow(t, b2ID, nil, 5)
	switch kind {
	case "incomplete_delegation_not_checked", "used_precedes_not_checked":
		path := b2DelegationPath(t, home, b2Ws)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	case "own_self_row_is_not_use":
		recorded = &row10
		b2SaveDelegation(t, home, b2Ws, []workspacepkg.DelegationEdge{row10, b2Foreign()})
	case "edited_self_row_is_use":
		recorded = &row10
		b2SaveDelegation(t, home, b2Ws, []workspacepkg.DelegationEdge{row5, b2Foreign()})
	case "person_row_with_null_record_is_use":
		b2SaveDelegation(t, home, b2Ws, []workspacepkg.DelegationEdge{row5, b2Foreign()})
	}
	return home, recorded
}

// b2SessionAgentIDs reads the agent ids of every saved session's identity file.
func b2SessionAgentIDs(t *testing.T, sessionsDir string) [][]string {
	t.Helper()
	entries, err := os.ReadDir(sessionsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	var out [][]string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(sessionsDir, entry.Name(), "meta.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, err)
		var identity struct {
			AgentIDs []string `json:"agent_ids"`
		}
		require.NoError(t, json.Unmarshal(raw, &identity))
		out = append(out, identity.AgentIDs)
	}
	return out
}

// b2TreeSnapshot records every path under root with a content hash. The live
// session store owns the sessions/ subtree and flushes statistics into it on its
// own timer, so there only the base folder and the session folders themselves
// are compared; everywhere else a byte of difference is a difference.
func b2TreeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if parts[0] == "sessions" {
			if len(parts) > 2 {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				snapshot[rel] = "dir"
			}
			return nil
		}
		if entry.IsDir() {
			snapshot[rel] = "dir"
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		snapshot[rel] = hex.EncodeToString(sum[:])
		return nil
	}))
	return snapshot
}

// Fixture controls: they pass on the unchanged release because they read the
// fixtures straight from disk. Each shows the variant really holds the reference
// (or the absence of one) the spec's answer depends on, and that the snapshot
// instrument used by the read-only guard can see a write.
func TestB2AgentUseInventoryFixtures(t *testing.T) {
	require.Len(t, b2InventoryCases, 10)
	for _, c := range b2InventoryCases {
		t.Run(c.kind, func(t *testing.T) {
			home, recorded := b2InventoryFixture(t, c.kind)
			agentIDs := b2SessionAgentIDs(t, filepath.Join(home, "sessions"))
			// The element list is parsed only by the variants that hold a valid record:
			// the incomplete variants hold bytes that must NOT parse.
			elements := func() []string { return b2DelegationElements(t, home, b2Ws) }
			switch c.kind {
			case "live_session_used", "used_precedes_not_checked":
				require.Equal(t, [][]string{{b2ID}}, agentIDs, "one saved session names the agent, visible on disk with no flush")
			case "session_deleted_unused":
				require.Empty(t, agentIDs, "the deleted session leaves no identity file behind")
			case "extra_file_used":
				raw, err := os.ReadFile(filepath.Join(home, "agents", b2ID, "notes.txt"))
				require.NoError(t, err)
				require.Equal(t, "user data", string(raw))
				require.Empty(t, agentIDs)
			case "absent_delegation_unused":
				require.Nil(t, b2DelegationBytes(t, home, b2Ws), "no delegation file exists")
				require.Empty(t, agentIDs)
			case "incomplete_delegation_not_checked":
				raw := b2DelegationBytes(t, home, b2Ws)
				require.Equal(t, "{", string(raw))
				require.False(t, json.Valid(raw), "the record cannot be read completely")
				require.Empty(t, agentIDs)
			case "own_self_row_is_not_use":
				require.NotNil(t, recorded)
				require.Equal(t, []string{b2Marshal(t, *recorded), b2Marshal(t, b2Foreign())}, elements(), "the stored self-row is byte-identical to the recorded one")
			case "edited_self_row_is_use":
				require.NotNil(t, recorded)
				stored := elements()
				require.NotEqual(t, b2Marshal(t, *recorded), stored[0], "the stored self-row differs from the recorded one")
				require.Equal(t, b2ID, b2SelfRowOf(t, stored[0]))
			case "person_row_with_null_record_is_use":
				require.Nil(t, recorded, "the agent was excluded at prepare")
				require.Equal(t, b2ID, b2SelfRowOf(t, elements()[0]), "a person drew a self-row for it")
			case "no_store_constructed":
				require.NoDirExists(t, filepath.Join(home, "sessions"), "the fixture owns no session store, so a created base folder can only come from the code under test")
			}
		})
	}

	// The read-only guard compares whole-tree snapshots. It must be able to see a
	// created file, a changed file and a created session base folder.
	home, _ := b2InventoryFixture(t, "no_store_constructed")
	base := b2TreeSnapshot(t, home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "sessions"), 0o700))
	require.NotEqual(t, base, b2TreeSnapshot(t, home), "a created session base folder changes the snapshot")
	home2, _ := b2InventoryFixture(t, "absent_delegation_unused")
	base = b2TreeSnapshot(t, home2)
	require.NoError(t, os.WriteFile(filepath.Join(home2, "workspaces", b2Ws+".json"), []byte("{}"), 0o600))
	require.NotEqual(t, base, b2TreeSnapshot(t, home2), "a changed workspace record changes the snapshot")
	base = b2TreeSnapshot(t, home2)
	require.NoError(t, os.WriteFile(filepath.Join(home2, "stray.lock"), nil, 0o600))
	require.NotEqual(t, base, b2TreeSnapshot(t, home2), "a created file changes the snapshot")
}

// b2SelfRowOf returns the agent id of a compacted element that names one agent on
// both sides, or "" when it is not a self-row.
func b2SelfRowOf(t *testing.T, element string) string {
	t.Helper()
	var edge workspacepkg.DelegationEdge
	require.NoError(t, json.Unmarshal([]byte(element), &edge))
	if edge.FromAgent != edge.ToAgent {
		return ""
	}
	return edge.FromAgent
}

// B2-S-125, B2-S-137, B2-S-076, B2-S-075 (b)/(d), DB2-21: the inventory answers
// from disk, completely or not at all, and never writes, creates or removes
// anything (B2-S-141: no session store is constructed before the roster).
func TestB2AgentUseInventoryRequired(t *testing.T) {
	for _, c := range b2InventoryCases {
		t.Run(c.kind, func(t *testing.T) {
			home, recorded := b2InventoryFixture(t, c.kind)
			if b2AgentUseInventory == nil {
				t.Fatalf("BLOCKED: AgentUseInventory(home, agentID, workspaceID) not implemented (or its port b2AgentUseInventory is not bound) — required by B2-S-125/137/076/075 DB2-21; %s; the scanner must be read-only and must not construct a session store", c.kind)
			}
			before := b2TreeSnapshot(t, home)
			got := b2AgentUseInventory(t, home, b2ID, b2Ws, recorded)
			require.Equal(t, before, b2TreeSnapshot(t, home), "the inventory reads from disk and writes, creates and removes nothing")
			if c.kind == "no_store_constructed" {
				// A home with no session base folder holds no session; whether that
				// counts as complete is not pinned here (test-disputes.md D31), but the
				// agent can never be reported used, and the folder must not appear.
				require.Contains(t, []string{"unused", "not_checked"}, got, "no reference exists anywhere")
				require.NoDirExists(t, filepath.Join(home, "sessions"), "no session store was constructed")
				return
			}
			require.Equal(t, c.want, got, "inventory answer for %s", c.kind)
		})
	}
}
