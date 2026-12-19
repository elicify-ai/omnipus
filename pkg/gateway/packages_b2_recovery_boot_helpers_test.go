package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2-S-100, 101, 101a, 125, 128, 141): the recovery tests built on
// b2RecoverySeed call recoverImportsBeforeRoster on a REST API fixture, so
// they cannot show the order the product runs at start-up (recovery, then the
// first roster load) and a store the fixture's live agent loop already opened
// hides any store the recovery would open. These helpers give the same
// operation record to a REAL start-up: a fresh data folder, then
// runContextWithOptions.loadConfigAndProvider (the call that runs
// bootRecoverImports and then seedAndPersistAgentRoster), then, when a test
// needs the agent loop, initializeAgentLoop. Nothing here replaces a product
// function; the only fake is the model transport, which no test calls.

// b2BootWorkspaceID is workspace W of the real start-up fixtures.
const b2BootWorkspaceID = "44444444-4444-4444-8444-444444444444"

// b2BootExistingMember is on W's team before the import; every "W's team as
// before" assertion compares against it.
const b2BootExistingMember = "b2-existing-member"

// b2BootHome returns a fresh data folder of an install that has already started
// once: a saved default config, then one settling start-up (b2FirstStartSettled), with the
// package seams cleared so every recovery write goes through the real audit
// logger. A new folder per test keeps the process-lifetime roster regression
// guard (lastNonEmptyRosters) from carrying one test's roster into another's.
// mutate may adjust the saved config before the settling start-up.
func b2BootHome(t *testing.T, mutate func(*config.Config)) string {
	t.Helper()
	usePackageSeams(t)
	home := t.TempDir()
	// The home is set before DefaultConfig is built: the TestMain home-leak guard
	// fails a test that resolves the default home outside its own.
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	if mutate != nil {
		mutate(cfg)
	}
	// SaveConfig was retired from pkg/config on this line (its references
	// survive only in comments); the one config.json writer is now
	// UpdateConfigFile (pkg/config/config_file_write.go::UpdateConfigFile),
	// which treats a missing file as an empty document — so the typed
	// default (possibly mutated) is handed over through the change exactly
	// the way release's SaveConfig serialized it (MarshalIndent of *Config
	// via its MarshalJSON; the release extras — the CurrentVersion bump and
	// the virtual-model filter — are no-ops for DefaultConfig), and the
	// writer's own conventions (atomic write, the registered C-2 heal) apply.
	// Same fixture semantics: a saved default config, then the settling
	// start-up normalizes it. Assertion untouched.
	// UpdateConfigFile returns (ConfigWrite, error): the write result is
	// discarded (the settling start-up re-reads the file), the error keeps
	// the same require.NoError assertion the SaveConfig call had.
	_, err := config.UpdateConfigFile(filepath.Join(home, "config.json"), func(m map[string]any) error {
		raw, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, &m)
	})
	require.NoError(t, err)
	b2FirstStartSettled(t, home)
	return home
}

// b2FirstStartSettled starts the empty data folder once and keeps nothing of that start-up,
// so the core agents are seeded and saved the way every install that has run
// before has them. An interrupted import always belongs to such an install; the
// settling start-up exists because a FIRST start is different in a way that
// would corrupt every byte comparison below: coreagent.SeedConfig reports a
// change when it adds the core agents, and gateway_boot_roster.go::
// persistSeededCoreAgents then replaces the stored record of EVERY agent in the
// roster (store.Update with the roster's copy), imported agents included. A
// comparison of an agent's record across a first start measures that rewrite, not
// the recovery (disputes D29; TestPackagesB2BootSettledStartLeavesAgentsAlone is
// the control that a settled start-up rewrites none).
func b2FirstStartSettled(t *testing.T, home string) {
	t.Helper()
	rc := b2Boot(t, home)
	require.NotEmpty(t, b2RosterIDs(rc.cfg), "the settling start-up seeded the core agents")
	saved, err := os.ReadDir(agentstore.RecordsDir(home))
	require.NoError(t, err, "the settling start-up saved the core agents' records")
	require.NotEmpty(t, saved, "the settling start-up saved the core agents' records")
}

// b2BootAgentID is the ID of agent i (0-based) in a real start-up fixture.
func b2BootAgentID(i int) string { return fmt.Sprintf("11111111-1111-4111-8111-%012d", i+1) }

// b2BootSeed is b2BootSeedState plus the extended journal on disk (state
// started, B2A-15): the home a gateway that stopped mid-import leaves behind.
func b2BootSeed(t *testing.T, home string, kinds []string, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	f := b2BootSeedState(t, home, kinds, pendings, published)
	f.write(t)
	return f
}

// b2BootSeedState writes under home the state an import of len(kinds) agents
// leaves, without its journal (f.doc is built, not written): W with one earlier
// team member, the first `pendings` agents as real pending records with their
// owned files, and the first `published` agents renamed, on W's team with their
// self-row. kinds holds "main" or "worker" per agent (a main agent is a custom,
// chat-capable agent; a worker is not). It is b2RecoverySeed without the REST
// API.
func b2BootSeedState(t *testing.T, home string, kinds []string, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	ws := b2BootWorkspaceID
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: ws, Name: "B2 recovery", Status: "active", CoreTeam: []string{b2BootExistingMember}}))
	f := &b2RecoveryFixture{home: home, ws: ws, staging: b2FixtureStagingID}
	store := agentstore.New(home)
	edges := []workspace.DelegationEdge{{FromAgent: "foreign-x", ToAgent: "foreign-y"}}
	ids := make([]string, 0, len(kinds))
	for i, kind := range kinds {
		id := b2BootAgentID(i)
		name := fmt.Sprintf("B2 Agent %d", i+1)
		soul, md := "B2 owned soul "+name, "B2 owned instructions "+name
		depth := 10 // fixed historical self-row for ownership, not current settings
		row := workspace.DelegationEdge{FromAgent: id, ToAgent: id, Modes: []workspace.DelegationMode{"direct", "task"}, Depth: &depth}
		item := map[string]any{"source_id": fmt.Sprintf("b2-source-%02d", i), "final_name": name,
			"new_id": id, "agent_kind": kind, "seeded_self_row": row}
		agentType := config.AgentTypeWorker
		if kind == "main" {
			agentType = config.AgentTypeCustom
		}
		if i < pendings {
			// An imported agent is created by the shared create path, which stores the
			// default figure, role and colour when the package names none
			// (agent_create_core.go). A record without them is not what an import
			// leaves, and a start-up would "migrate" it (coreagent.SeedConfig's
			// migrateUnenforcedAgentIdentity) by rewriting every agent record.
			agentRecord := &config.AgentConfig{ID: id, Name: name, Type: agentType,
				Figure: coreagent.DefaultFigure, Role: coreagent.DefaultRole, Color: coreagent.DefaultColor}
			res, err := store.CreatePendingState(id, agentRecord, soul, md)
			require.NoError(t, err, "real, readable pending fixture")
			item["revision"] = res.Revision
			require.Equal(t, soul, string(fileBytes(t, filepath.Join(home, "agents", id, "SOUL.md"))), "SOUL.md fixture bytes")
			require.Equal(t, md, string(fileBytes(t, filepath.Join(home, "agents", id, "AGENT.md"))), "AGENT.md fixture bytes")
		}
		if i < published {
			require.NoError(t, store.PublishPending(id))
			item["published"] = true
			addTeamMember(t, home, ws, id)
			edges = append(edges, row)
		}
		ids = append(ids, id)
		f.items = append(f.items, item)
	}
	f.edges = edges
	f.saveEdges(t)
	f.doc = map[string]any{"state": string(omnpkg.JournalStarted), "staging_id": f.staging,
		"workspace_id": ws, "new_agent_ids": ids}
	return f
}

// b2Boot runs the real start-up of a data folder up to and including the first
// roster load: credential store, config, bootRecoverImports and then
// seedAndPersistAgentRoster, in the order loadConfigAndProvider runs them. It does
// not build the agent loop (b2StartLoop does), so a test can look at the disk
// and at the roster exactly as they are before any live session store exists.
func b2Boot(t *testing.T, home string) *runContextWithOptions {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv("OMNIPUS_MASTER_KEY", strings.Repeat("0", 64)) // synthetic fixture only
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // no HTTP server; optional provisioning receives cancellation, not a readiness claim
	rc := &runContextWithOptions{ctx: ctx, homePath: home, configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
	err, stop := rc.loadConfigAndProvider()
	if rc.credStore != nil {
		t.Cleanup(rc.credStore.Close)
	}
	require.NoError(t, err, "real credential/config/recovery/roster start-up")
	require.False(t, stop)
	// loadConfigAndProvider opened this home's shared pool. Keep it alive
	// through every boot in this test, then stop its sweeper at test cleanup.
	sessions := gatewayMailSessionsFor(home)
	t.Cleanup(sessions.Close)
	return rc
}

// b2RosterIDs lists the agent IDs of the roster a start-up loaded.
func b2RosterIDs(cfg *config.Config) []string {
	ids := make([]string, 0, len(cfg.Agents.List))
	for _, a := range cfg.Agents.List {
		ids = append(ids, a.ID)
	}
	return ids
}

// b2RecoveryAudit returns the package.recovery entries of the real audit log of
// home, in written order. A log that does not exist holds none (a start-up that
// recovered nothing writes none); any other read problem fails the test.
func b2RecoveryAudit(t *testing.T, home string) []audit.Entry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "system", "audit.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err, "the audit log could be read")
	var out []audit.Entry
	for _, line := range splitAuditLines(raw) {
		var entry audit.Entry
		require.NoError(t, json.Unmarshal(line, &entry), "audit line=%s", line)
		if entry.Event == audit.EventPackageRecovery {
			out = append(out, entry)
		}
	}
	return out
}
