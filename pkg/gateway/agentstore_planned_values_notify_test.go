//go:build goolm && stdjson

package gateway

// Skills & Tools #1963, final spec rev 13b, C-19 "A file that cannot be
// written": while an agent's record still holds an old per-agent Skill value
// (its conversion could not be written), "every reader uses the converted view
// ... the agent-store read overlay gives a record that still holds a per-agent
// Skill value its converted view. So the screen, the API and the turns show and
// apply the same values" (NM-04). D13 row 9: the record stays byte-identical,
// the agent's Deny is applied from the converted view.
//
// The registry the running loop uses is fed by the store's notifier, so every
// write path must hand it the same record Store.Get returns, not the raw record
// on disk. This covers Store.Create, Store.Update, Store.MutateState,
// Store.MutateStateWithAgentMD and Store.CreateState.
//
// Oracle: the record Store.Get returns right after the write (the converted
// view) — the registry must never hold a different value than a read.
//
// Re-created for rev 13b: the earlier form made the agent "wait" by stopping a
// ledgered upgrade before the agent's write; nothing of that exists any more.
// The waiting agent is now the one of D13 row 9: its record cannot be written.
// The write seam is armed for the conversion only and released before the store
// writes under test, so those writes go through.

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type plannedValuesNotifier struct {
	mu   sync.Mutex
	last map[string]*config.AgentConfig
}

func (n *plannedValuesNotifier) AgentUpserted(id string, cfg *config.AgentConfig) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.last == nil {
		n.last = map[string]*config.AgentConfig{}
	}
	n.last[id] = cfg
}

func (n *plannedValuesNotifier) AgentDeleted(string) {}

func (n *plannedValuesNotifier) got(t *testing.T, id string) *config.AgentConfig {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	rec, ok := n.last[id]
	require.True(t, ok, "the write notified the registry for %q", id)
	return rec
}

// waitingAgentHome is an old-shape home whose conversion could not write
// test-agent's record (D13 row 9): the record stays as it was, holding the old
// per-agent Skill value deny.
func waitingAgentHome(t *testing.T) string {
	t.Helper()
	home := seedOldShapeHome(t, "deny")
	failed, disarm := watchFileWrites(t, waitingAgentID+".json", true)
	_, err := upgradefix.ConvertAgentRecords(t)(home, agentstore.New(home))
	disarm()
	require.Error(t, err, "setup: the conversion reports the record it could not write")
	require.Positive(t, failed.Load(), "instrument: the write seam failed a write of the agent's record")
	record := waitingReadJSON(t, waitingAgentRecordFile(home))
	policies := waitingChild(t, waitingChild(t, waitingChild(t, record, "tools"), "builtin"), "policies")
	require.Equal(t, "deny", policies["Skill"], "setup: the stored record still holds the old per-agent Skill value")
	return home
}

func skillOverrides(a *config.AgentConfig) map[string]config.ToolPolicy {
	if a == nil || a.Tools == nil || a.Tools.Skills == nil {
		return nil
	}
	return a.Tools.Skills.Policies
}

func builtinSkillEntry(a *config.AgentConfig) (config.ToolPolicy, bool) {
	if a == nil || a.Tools == nil {
		return "", false
	}
	v, ok := a.Tools.Builtin.Policies["Skill"]
	return v, ok
}

// assertNotifiedAsRead compares the registry's record with Store.Get.
func assertNotifiedAsRead(t *testing.T, store *agentstore.Store, n *plannedValuesNotifier, id string) {
	t.Helper()
	read, err := store.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, skillOverrides(read), "instrument: Get serves the converted skill overrides of a record that still holds an old Skill value")
	_, readHasOld := builtinSkillEntry(read)
	require.False(t, readHasOld, "instrument: Get drops the old Skill tool entry of such a record")
	notified := n.got(t, id)
	assert.Equal(t, skillOverrides(read), skillOverrides(notified),
		"NM-04: the registry receives the converted skill overrides, as Get returns them")
	_, notifiedHasOld := builtinSkillEntry(notified)
	assert.False(t, notifiedHasOld, "NM-04: the registry does not receive the old Skill tool entry")
}

func oldShapeRecord() config.AgentConfig {
	record := config.AgentConfig{
		ID: waitingAgentID, Name: waitingAgentID, Type: config.AgentTypeCustom,
		Skills: []string{waitingSkillKey}, Tools: coreagent.NewCustomAgentToolsCfg(),
	}
	record.Tools.Builtin.Policies["Skill"] = config.ToolPolicyDeny
	return record
}

func TestAgentStoreWritePaths_NotifyPlannedValues(t *testing.T) {
	t.Run("Update", func(t *testing.T) {
		home := waitingAgentHome(t)
		store, n := agentstore.New(home), &plannedValuesNotifier{}
		store.SetNotifier(n)
		_, err := store.Update(waitingAgentID, func(a *config.AgentConfig) error {
			a.Description = "changed while the conversion waits"
			return nil
		})
		require.NoError(t, err)
		assertNotifiedAsRead(t, store, n, waitingAgentID)
	})
	t.Run("MutateState", func(t *testing.T) {
		home := waitingAgentHome(t)
		store, n := agentstore.New(home), &plannedValuesNotifier{}
		store.SetNotifier(n)
		state, err := store.ReadState(waitingAgentID)
		require.NoError(t, err)
		_, err = store.MutateState(waitingAgentID, state.Revision, func(a *config.AgentConfig) error {
			a.Description = "changed while the conversion waits"
			return nil
		}, nil)
		require.NoError(t, err)
		assertNotifiedAsRead(t, store, n, waitingAgentID)
	})
	t.Run("MutateStateWithAgentMD", func(t *testing.T) {
		home := waitingAgentHome(t)
		store, n := agentstore.New(home), &plannedValuesNotifier{}
		store.SetNotifier(n)
		state, err := store.ReadState(waitingAgentID)
		require.NoError(t, err)
		md := "# Agent notes\n"
		_, err = store.MutateStateWithAgentMD(waitingAgentID, state.Revision, func(a *config.AgentConfig) error {
			a.Description = "changed while the conversion waits"
			return nil
		}, nil, &md)
		require.NoError(t, err)
		assertNotifiedAsRead(t, store, n, waitingAgentID)
	})
	for _, path := range []string{"Create", "CreateState"} {
		t.Run(path, func(t *testing.T) {
			home := waitingAgentHome(t)
			// The waiting agent's record is gone and written again through the
			// create path while it still holds the old per-agent Skill value.
			require.NoError(t, os.Remove(filepath.Join(home, "entities", "agents", waitingAgentID+".json")))
			store, n := agentstore.New(home), &plannedValuesNotifier{}
			store.SetNotifier(n)
			record := oldShapeRecord()
			if path == "Create" {
				require.NoError(t, store.Create(waitingAgentID, &record))
			} else {
				_, err := store.CreateState(waitingAgentID, &record, "")
				require.NoError(t, err)
			}
			assertNotifiedAsRead(t, store, n, waitingAgentID)
			v, ok := builtinSkillEntry(&record)
			assert.True(t, ok && v == config.ToolPolicyDeny, "the caller's own record is not changed by the overlay")
		})
	}
}
