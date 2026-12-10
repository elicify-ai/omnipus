package omnpkg_test

// CA159 service-boundary fixture, adapted from the WP-4b scratch fixture.
// Real: registered agent kind, agentstore, mapper, compositor, private files,
// receipts and import/reverse loops. The only error doubles replace an explicitly
// named store call. Workspace membership uses the real systools lock helpers.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const b8ServiceAgent = "81818181-8181-4181-8181-818181818181"
const b8ServiceWorkspace = "b8-destination"
const b8ServiceSkill = "b8-grant"

type b8ServiceTarget struct{ home string }

func (s b8ServiceTarget) InstalledSkill(slug string) bool {
	st, err := os.Stat(filepath.Join(s.home, "skills", slug))
	return err == nil && st.IsDir()
}
func (b8ServiceTarget) KnownTool(string) bool                     { return true }
func (b8ServiceTarget) AlwaysAskTool(string) bool                 { return false }
func (b8ServiceTarget) ProviderConfigured(string) bool            { return true }
func (b8ServiceTarget) GlobalMaxToolIterations() int              { return 0 }
func (b8ServiceTarget) SeedToolPolicies(string) map[string]string { return nil }

type b8ServiceAgents struct {
	store        *agentstore.Store
	home         string
	restoreCalls int
}

func (a *b8ServiceAgents) ReadRaw(id string) (agentstore.RawState, error) { return a.store.ReadRaw(id) }
func (a *b8ServiceAgents) MutateStateWithAgentMD(id, rev string, fn func(*config.AgentConfig) error, soul, md *string) (agentstore.MutationResult, error) {
	return a.store.MutateStateWithAgentMD(id, rev, fn, soul, md)
}
func (a *b8ServiceAgents) AddAssignments(id, rev string, sk map[string]string, mcp []string) (agentstore.MutationResult, error) {
	return a.store.AddAssignments(id, rev, sk, mcp)
}
func (a *b8ServiceAgents) RestoreExact(id, rev string, image agentstore.RawState, before func(string, agentstore.RawState) error) (agentstore.MutationResult, error) {
	a.restoreCalls++
	return a.store.RestoreExact(id, rev, image, before)
}
func (a *b8ServiceAgents) AgentFootprint(id string) (omnpkg.UndoParts, error) {
	rev, err := a.store.PeekRevision(id)
	if err != nil {
		return nil, err
	}
	return omnpkg.UndoParts{"agent:" + id + "/revision": rev}, nil
}
func (a *b8ServiceAgents) ToolPolicies() (func(map[string]config.ToolPolicy, string) string, []string) {
	return tools.EffectivePolicyForAgentLayer(tools.ToolPolicyCfg{GlobalPolicies: map[string]config.ToolPolicy{"bash": "ask"}}), []string{"bash"}
}
func (a *b8ServiceAgents) MapAgent(raw []byte, src string, renames omnpkg.ImportRenames) (*omnpkg.AgentPlan, error) {
	return omnpkg.MapAgentForImport(raw, src, b8ServiceTarget{home: a.home}, renames)
}

type b8ServiceHost struct {
	*fakeHost
	agent     omnpkg.AgentAccess
	workspace omnpkg.WorkspaceAccess
}

func (h *b8ServiceHost) Agents() omnpkg.AgentAccess         { return h.agent }
func (h *b8ServiceHost) Workspaces() omnpkg.WorkspaceAccess { return h.workspace }

// The observer is at the public WorkspaceAccess boundary, not inside the lock.
// The production Checked helper owns the lock and invokes the real guard.
type b8ServiceWorkspaces struct {
	*fakeWorkspaces
	home           string
	beforeJoin     func(string, string)
	afterJoinError error
	beforeLeave    func()
	leaves         int
	added          []bool
}

func (w *b8ServiceWorkspaces) JoinTeam(ws, id string) (bool, error) {
	if w.beforeJoin != nil {
		w.beforeJoin(ws, id)
	}
	joined, added, err := systools.JoinWorkspaceTeamAdded(systools.WorkspaceMembershipOptions{Home: w.home}, ws, id)
	w.added = append(w.added, added)
	if w.afterJoinError != nil {
		return false, errors.Join(err, w.afterJoinError)
	}
	if !joined && err == nil {
		return false, errors.New("test: join was removed before completion")
	}
	return added && joined, err
}
func (w *b8ServiceWorkspaces) LeaveTeam(ws, id string, guard *omnpkg.UndoGuard) (omnpkg.WriteResult, error) {
	w.leaves++
	if w.beforeLeave != nil {
		w.beforeLeave()
	}
	var check func(bool) error
	if guard != nil {
		check = func(member bool) error { return omnpkg.AgentTeamGuard(guard, id, ws, member) }
	}
	res, err := systools.LeaveWorkspaceTeamChecked(systools.WorkspaceMembershipOptions{Home: w.home}, ws, id, check)
	if res.MembershipRemoved {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
}

type b8ServiceFixture struct {
	host       *b8ServiceHost
	agents     *b8ServiceAgents
	workspaces *b8ServiceWorkspaces
	payload    memPayload
	before     agentstore.RawState
	kind       omnpkg.ItemKind
	items      []omnpkg.JournalItem
	durable    [][]omnpkg.JournalItem
}

func b8NewServiceFixture(t *testing.T, mode, policy string, member bool) *b8ServiceFixture {
	t.Helper()
	base := newFakeHost(t)
	store := agentstore.New(base.HomeDir)
	live := config.AgentConfig{ID: b8ServiceAgent, Name: " writer ", Type: "custom", Description: "local description"}
	_, err := store.CreateState(live.ID, &live, "local soul")
	require.NoError(t, err)
	private, err := omnpkg.OpenDirStore(filepath.Join(base.HomeDir, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, private.Close()) })
	base.Config.Agents.List = []config.AgentConfig{live}
	base.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpApply, Mode: mode, Private: private, UndoPolicy: policy, DestinationWorkspaceID: b8ServiceWorkspace}
	team := []string{}
	if member {
		team = append(team, live.ID)
	}
	require.NoError(t, workspace.SaveRecord(base.HomeDir, workspace.Workspace{ID: b8ServiceWorkspace, Name: "Destination", Status: "active", CoreTeam: team}))
	require.NoError(t, workspace.SaveDelegation(base.HomeDir, b8ServiceWorkspace, nil))
	agents := &b8ServiceAgents{store: store, home: base.HomeDir}
	ws := &b8ServiceWorkspaces{fakeWorkspaces: &fakeWorkspaces{}, home: base.HomeDir}
	h := &b8ServiceHost{fakeHost: base, agent: agents, workspace: ws}
	kind, ok := omnpkg.KindOf(omnpkg.ElementTypeAgent)
	require.True(t, ok, "CA155: registered agent kind required")
	record := map[string]any{"id": "src1", "name": "Writer", "type": "custom", "description": "Drafts"}
	if mode == "merge" {
		// Real mapping retains an actually installed skill, so Merge cannot
		// silently take its no-additions shortcut instead of the store call.
		dir := filepath.Join(base.HomeDir, "skills", b8ServiceSkill)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: b8-grant\ndescription: Grant fixture\n---\n# Grant\n"), 0o600))
		record["skills"] = []string{b8ServiceSkill}
	}
	raw, err := json.Marshal(record)
	require.NoError(t, err)
	before, err := store.ReadRaw(live.ID)
	require.NoError(t, err)
	f := &b8ServiceFixture{host: h, agents: agents, workspaces: ws, kind: kind, before: before, payload: memPayload{omnpkg.AgentsPrefix + "src1/agent.json": raw, omnpkg.AgentsPrefix + "src1/SOUL.md": []byte("bundle soul")}}
	kp, err := kind.Plan(context.Background(), h, []omnpkg.ManifestElement{{Type: "agent", SourceID: "src1", Ref: "agent:src1", Name: "Writer"}}, f.payload, false)
	require.NoError(t, err)
	require.Len(t, kp.Rows, 1)
	require.Equal(t, mode, kp.Rows[0].Action)
	require.Equal(t, b8ServiceAgent, kp.Rows[0].TargetID)
	f.items = kp.Items
	return f
}

func (f *b8ServiceFixture) loop() *omnpkg.ImportLoop {
	return omnpkg.NewImportLoop(f.host, omnpkg.Kinds(), f.payload, f.items, func(items []omnpkg.JournalItem) error {
		f.durable = append(f.durable, append([]omnpkg.JournalItem(nil), items...))
		return nil
	})
}
func b8ServicePhase(t *testing.T, items []omnpkg.JournalItem, phase int) omnpkg.JournalItem {
	t.Helper()
	var found []omnpkg.JournalItem
	for _, it := range items {
		if it.Kind == "agent" && it.Phase == phase {
			found = append(found, it)
		}
	}
	require.Len(t, found, 1, "one agent journal step at phase %d", phase)
	return found[0]
}
func b8ServiceTeam(t *testing.T, f *b8ServiceFixture) []string {
	t.Helper()
	w, err := workspace.LoadRecord(f.host.Home(), b8ServiceWorkspace)
	require.NoError(t, err)
	return w.CoreTeam
}
