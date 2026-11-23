package systools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	workspacepkg "github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// These are loud dependency tests, NOT pretend behavioural proofs. The named
// free functions and their new return carriers do not exist on the RED base.
// Keep fixture/oracle data here for the same test author to bind after GREEN.
func TestB2ImportMembershipRequired(t *testing.T) {
	for _, kind := range []string{"historical_ceiling_lowered", "edited_row_equals_new_seed", "exclusion_after_prepare", "null_seed_then_foreign_row", "exclusion_before_publish"} {
		t.Run(kind, func(t *testing.T) {
			home, ws, id := t.TempDir(), "b2-workspace", "b2-agent"
			redSeedWorkspace(t, home, ws, workspacepkg.Workspace{ID: ws, CoreTeam: []string{"foreign", id}})
			depth := 10 // B2-S-075 explicitly fixes prepare's ceiling to 10.
			if kind == "edited_row_equals_new_seed" || kind == "null_seed_then_foreign_row" {
				depth = 5
			}
			row := workspacepkg.DelegationEdge{FromAgent: id, ToAgent: id, Modes: []workspacepkg.DelegationMode{"direct", "task"}, Depth: &depth}
			unlock := workspacepkg.LockID(ws)
			require.NoError(t, workspacepkg.SaveDelegation(home, ws, []workspacepkg.DelegationEdge{row, {FromAgent: "x", ToAgent: "y"}}))
			unlock()
			t.Fatalf("BLOCKED: ImportJoinAndPublish(ws, id, recordedSelfRow, publish) / LeaveImportedTeamEntry(ws, id, recordedSelfRow) not implemented — required by B2-S-075 DB2-28/32; %s must compare the T1 row, never a recomputed seed", kind)
		})
	}
}

func TestB2OwnedSelfRowFailureRequired(t *testing.T) {
	for _, fault := range []string{"leave_delegation_save", "delegation_sync", "workspace_write", "workspace_sync"} {
		t.Run(fault, func(t *testing.T) {
			home, ws, id := t.TempDir(), "b2-workspace", "b2-agent"
			redSeedWorkspace(t, home, ws, workspacepkg.Workspace{ID: ws, CoreTeam: []string{id}})
			unlock := workspacepkg.LockID(ws)
			require.NoError(t, workspacepkg.SaveDelegation(home, ws, []workspacepkg.DelegationEdge{{FromAgent: id, ToAgent: id}, {FromAgent: "foreign-x", ToAgent: "foreign-y"}}))
			unlock()
			t.Fatalf("BLOCKED: LeaveImportedTeamEntry(ws, id, recordedSelfRow) and its removal fault hooks not implemented — required by B2-S-138/139; %s must return failed self_row or team_entry, never informational left_in_place; retry must remove only owned bytes", fault)
		})
	}
}

func TestB2AgentUseInventoryRequired(t *testing.T) {
	for _, kind := range []string{"live_session_used", "session_deleted_unused", "extra_file_used", "absent_delegation_unused", "incomplete_delegation_not_checked", "used_precedes_not_checked"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			redSeedWorkspace(t, home, "b2-w", workspacepkg.Workspace{ID: "b2-w", CoreTeam: []string{"b2-agent"}})
			store, err := session.NewUnifiedStoreWithHome(filepath.Join(home, "sessions"), home)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			if kind == "live_session_used" || kind == "session_deleted_unused" || kind == "used_precedes_not_checked" {
				meta, err := store.NewSession(session.SessionTypeChat, "webchat", "b2-agent")
				require.NoError(t, err)
				raw, err := os.ReadFile(filepath.Join(home, "sessions", meta.ID, "meta.json"))
				require.NoError(t, err, "P2: no flush before the scan")
				var identity map[string]any
				require.NoError(t, json.Unmarshal(raw, &identity))
				require.Equal(t, []any{"b2-agent"}, identity["agent_ids"])
				if kind == "session_deleted_unused" {
					require.NoError(t, store.DeleteSession(meta.ID))
				}
			}
			if kind == "extra_file_used" {
				dir := filepath.Join(home, "agents", "b2-agent")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("user data"), 0o600))
			}
			if kind == "incomplete_delegation_not_checked" || kind == "used_precedes_not_checked" {
				path, err := workspacepkg.DelegationStorePath(home, "b2-w")
				require.NoError(t, err)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
			}
			t.Fatalf("BLOCKED: AgentUseInventory(home, agentID, workspaceID) not implemented — required by B2-S-125/137/076; %s; scanner must be read-only and must not construct a session store", kind)
		})
	}
}

func TestB2RemoveImportedAgentWithWorkRequired(t *testing.T) {
	for _, kind := range []string{"full_work_and_foreign_data", "task_step_failure_record_last"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			redSeedWorkspace(t, home, "b2-w", workspacepkg.Workspace{ID: "b2-w", CoreTeam: []string{"b2-agent", "x"}})
			redSeedWorkspace(t, home, "b2-v", workspacepkg.Workspace{ID: "b2-v", CoreTeam: []string{"b2-agent", "x"}})
			path, err := workspacepkg.DelegationStorePath(home, "b2-v")
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.WriteFile(path, []byte(`{"workspace_id":"b2-v","delegation":[{"from_agent":"x","to_agent":"b2-agent"},{"from_agent":"a","to_agent":"b","unknown":"must survive"}]}`), 0o600))
			t.Fatalf("BLOCKED: RemoveImportedAgentWithWork(id, item) / step fault-and-order hooks not implemented — required by r7 B2-S-140; %s expects sessions -> tasks -> strict workspaces -> summaries -> DeleteState, shared chats/foreign home files/incomplete delegation byte-identical, record-last on every failure", kind)
		})
	}
}
