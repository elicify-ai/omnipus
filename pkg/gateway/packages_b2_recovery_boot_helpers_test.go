package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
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
	require.NoError(t, config.SaveConfig(filepath.Join(home, "config.json"), cfg))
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

// b2BootSeed is b2BootSeedState plus the operation record on disk (state
// applying): the home a gateway that stopped mid-import leaves behind.
func b2BootSeed(t *testing.T, home string, kinds []string, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	f := b2BootSeedState(t, home, kinds, pendings, published)
	f.write(t)
	return f
}

// b2BootSeedState writes under home the state an import of len(kinds) agents
// leaves, without its operation record (f.doc is built, not written): W with
// one earlier team member, the first `pendings` agents as real pending records
// with their owned files, and the first `published` agents renamed, on W's team
// with their self-row. kinds holds "main" or "worker" per agent (a main agent is
// a custom, chat-capable agent; a worker is not). It is b2RecoverySeed without
// the REST API.
func b2BootSeedState(t *testing.T, home string, kinds []string, pendings, published int) *b2RecoveryFixture {
	t.Helper()
	ws := b2BootWorkspaceID
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: ws, Name: "B2 recovery", Status: "active", CoreTeam: []string{b2BootExistingMember}}))
	f := &b2RecoveryFixture{home: home, ws: ws, id: "33333333-3333-4333-8333-333333333333"}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	store := agentstore.New(home)
	edges := []workspace.DelegationEdge{{FromAgent: "foreign-x", ToAgent: "foreign-y"}}
	for i, kind := range kinds {
		id := b2BootAgentID(i)
		name := fmt.Sprintf("B2 Agent %d", i+1)
		soul, md := "B2 owned soul "+name, "B2 owned instructions "+name
		depth := 10 // fixed historical self-row for ownership, not current settings
		row := workspace.DelegationEdge{FromAgent: id, ToAgent: id, Modes: []workspace.DelegationMode{"direct", "task"}, Depth: &depth}
		item := map[string]any{"seq": i + 1, "source_id": fmt.Sprintf("b2-source-%02d", i), "source_name": name,
			"final_name": name, "new_id": id, "agent_kind": kind, "seeded_self_row": row,
			"owned_files": map[string]any{"soul_sha256": sha256hex([]byte(soul)), "agent_md_sha256": sha256hex([]byte(md))}}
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
		f.items = append(f.items, item)
	}
	f.edges = edges
	f.saveEdges(t)
	f.doc = map[string]any{"import_id": f.id, "staging_id": "22222222-2222-4222-8222-222222222222",
		"package_sha256": sha256hex([]byte("independent crash fixture")), "mode": "new", "workspace_id": ws,
		"created_at": now, "updated_at": now, "state": "applying", "items": f.items,
		"result_inputs": map[string]any{"needs_secrets": []any{}, "changed_since_preview": []any{}}}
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

// b2StartLoop builds the agent loop of an already booted run context, as the
// gateway does right after loadConfigAndProvider. It returns a shutdown that is
// safe to call more than once and is also registered for the end of the test
// (writers, live limits, then the loop: the order the other boot tests use).
func b2StartLoop(t *testing.T, rc *runContextWithOptions) (shutdown func()) {
	t.Helper()
	rc.provider = &restMockProvider{} // the only model transport; no paid call is made
	err, stop := rc.initializeAgentLoop()
	var once sync.Once
	shutdown = func() {
		once.Do(func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), bootBackgroundStopTimeout)
			defer cancel()
			rc.stopBootBackgroundWriters(stopCtx)
			requireBootWritersJoined(t, rc.bootBackgroundDone)
			if rc.liveLimits != nil {
				rc.liveLimits.Close()
				agent.SetLiveWindowLookup(nil)
			}
			if rc.agentLoop != nil {
				rc.agentLoop.Close()
			}
		})
	}
	t.Cleanup(shutdown)
	require.NoError(t, err, "the agent loop starts on the recovered roster")
	require.False(t, stop)
	return shutdown
}

// b2StartAPI is a REST API over the booted run context, for the lookup and
// Finish clean-up routes. It carries what the other package API fixtures carry
// (newTestRestAPIWithHome, then packageAPI's audit logger) and nothing else.
func b2StartAPI(t *testing.T, rc *runContextWithOptions) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", packageTestBearer)
	require.NotNil(t, rc.agentLoop, "b2StartLoop ran before the API is built")
	api := &restAPI{
		agentLoop:     rc.agentLoop,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(rc.homePath),
		homePath:      rc.homePath,
		taskStore:     task.New(rc.homePath + "/tasks"),
		taskLock:      task.TaskFileLock,
	}
	wirePackageAuditLogger(t, api)
	return api
}

// b2SessionFlushers returns the goroutine ids of the session-store stats
// flushers running in this process. session.newUnifiedStore starts exactly one
// per store ("every store gets a running periodic flusher from construction",
// unified_stats_flush.go::startStatsFlusher) and UnifiedStore.Close stops it, so
// an id that was absent before a step and is present after it marks a store that
// step constructed. It is the one observation of "a live session store was
// constructed" that needs no production seam; a production construction counter
// is requested in disputes D29. A goroutine that has not run yet shows only its
// "created by" line, so that line counts too.
func b2SessionFlushers(t *testing.T) map[string]bool {
	t.Helper()
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	ids := map[string]bool{}
	for _, block := range strings.Split(dump.String(), "\n\n") {
		block = strings.TrimSpace(block)
		if !strings.Contains(block, "(*UnifiedStore).runStatsFlusher") && !strings.Contains(block, "(*UnifiedStore).startStatsFlusher") {
			continue
		}
		header, _, _ := strings.Cut(block, "\n")
		fields := strings.Fields(header)
		require.True(t, len(fields) >= 2 && fields[0] == "goroutine", "goroutine dump header=%q", header)
		ids[fields[1]] = true
	}
	return ids
}

// b2NewFlushers lists the flushers running now that were not running in before:
// the session stores constructed since before was taken.
func b2NewFlushers(t *testing.T, before map[string]bool) []string {
	t.Helper()
	fresh := []string{}
	for id := range b2SessionFlushers(t) {
		if !before[id] {
			fresh = append(fresh, id)
		}
	}
	sort.Strings(fresh)
	return fresh
}

// b2SeedChat leaves a chat naming agentID in <home>/sessions, written by a store
// that belongs to the test and is closed again before the start-up under test,
// so the home carries the identity file a person's chat leaves while the
// gateway under test has constructed nothing. It returns the session ID.
func b2SeedChat(t *testing.T, home, agentID string) string {
	t.Helper()
	store, err := session.NewUnifiedStoreWithHome(filepath.Join(home, "sessions"), home)
	require.NoError(t, err)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	require.NoError(t, store.Close())
	require.FileExists(t, filepath.Join(home, "sessions", meta.ID, "meta.json"), "fixture: the chat identity file")
	return meta.ID
}

// b2SeedMainChat leaves the main chat of agentID in workspace ws, created by the
// store's create-or-reuse call the gateway uses for a Main agent, and one
// message a person sent in it (so the chat counts as used). The store is the
// test's own and is closed again before the start-up under test. It returns the
// session ID.
func b2SeedMainChat(t *testing.T, home, ws, agentID string) string {
	t.Helper()
	store, err := session.NewUnifiedStoreWithHome(filepath.Join(home, "sessions"), home)
	require.NoError(t, err)
	meta, err := store.GetOrCreateMainSessionOwned(ws, agentID, "b2-person")
	require.NoError(t, err)
	require.NoError(t, store.AppendTranscript(meta.ID, session.TranscriptEntry{
		ID: "b2-person-message-1", Role: "user", Content: "A person wrote this in the main chat.",
		AgentID: agentID, Timestamp: time.Now().UTC(),
	}))
	require.NoError(t, store.Close())
	require.FileExists(t, filepath.Join(home, "sessions", meta.ID, "meta.json"), "fixture: the main chat identity file")
	return meta.ID
}

// b2ChatImage is the exact content of a chat folder (b2TreeImage, keyed by
// absolute path) with the requirement that the folder holds files, so a
// "byte-identical" comparison can never pass because both sides are empty.
func b2ChatImage(t *testing.T, dir string) map[string]string {
	t.Helper()
	image := b2TreeImage(t, dir)
	require.NotEmpty(t, image, "the chat folder %s holds files", dir)
	return image
}
