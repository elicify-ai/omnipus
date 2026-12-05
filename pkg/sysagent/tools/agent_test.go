// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/routing"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// testCfgSource is the fixture's live-config slot for tests that exercise the
// MutateConfig contract. getCfg is the GetConfig half — a locked read, like
// AgentLoop.GetConfig's RLock (pkg/agent/loop_accessors.go) — and publish is
// the swap half. Build one with newTestCfgSource.
type testCfgSource struct {
	mu  sync.Mutex
	cfg *config.Config
}

func newTestCfgSource(initial *config.Config) (*testCfgSource, func() *config.Config) {
	src := &testCfgSource{cfg: initial}
	return src, src.getCfg
}

func (s *testCfgSource) getCfg() *config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// testMutateConfig follows the AgentLoop.MutateConfig contract
// (pkg/agent/loop_config.go::mutateConfigLocked): serialize calls, hand fn a
// deep clone, and publish the clone by pointer swap only when fn succeeds. fn
// never receives — and never mutates — the pointer getCfg returns, so a
// reader that takes the pointer once and reads the object afterwards is never
// racing a writer; that is the invariant the F3 race guard
// (agent_tools_config_save_race_red_test.go) holds the fixture to.
func testMutateConfig(src *testCfgSource) func(fn func(*config.Config) error) error {
	return func(fn func(*config.Config) error) error {
		src.mu.Lock()
		defer src.mu.Unlock()
		clone, err := src.cfg.Clone()
		if err != nil {
			return fmt.Errorf("test fixture: clone config for mutation: %w", err)
		}
		if err := fn(clone); err != nil {
			return err
		}
		src.cfg = clone
		return nil
	}
}

// testMutateConfigInPlace is the single-threaded fixture: fn receives the live
// pointer getCfg returns and mutates it in place, serialized by mu. It does
// NOT follow the AgentLoop.MutateConfig publication contract. A test that
// exercises publication, refusal, concurrency or any -race pair must use
// testMutateConfig(newTestCfgSource(...)) instead: assertions that read a
// captured cfg variable after a mutation only hold while mutation is in-place,
// and in-place mutation of the handed-out pointer is exactly the shape the F3
// race guard exists to catch.
func testMutateConfigInPlace(mu *sync.Mutex, getCfg func() *config.Config) func(fn func(*config.Config) error) error {
	return func(fn func(*config.Config) error) error {
		mu.Lock()
		defer mu.Unlock()
		return fn(getCfg())
	}
}

// TestMutateConfigFixture_FnNeverGetsTheLivePointer pins the fixture's own
// contract (the F3 fixture defect, coordinator ruling on round 22): fn
// receives a deep clone, never the pointer getCfg returns; a failed fn
// publishes nothing; a successful fn publishes a NEW pointer and the object
// an earlier getCfg call handed out stays untouched. Oracle: the
// AgentLoop.MutateConfig contract, pkg/agent/loop_config.go::mutateConfigLocked
// ("Deep copy so fn's mutations never touch the live object GetConfig handed
// out (and still hands out) to concurrent unlocked readers").
func TestMutateConfigFixture_FnNeverGetsTheLivePointer(t *testing.T) {
	src, getCfg := newTestCfgSource(config.DefaultConfig())
	before := getCfg()

	mutErr := errors.New("fn refuses")
	var saw *config.Config
	err := testMutateConfig(src)(func(c *config.Config) error {
		saw = c
		return mutErr
	})
	if !errors.Is(err, mutErr) {
		t.Fatalf("fn's own error must come back, got %v", err)
	}
	if saw == before {
		t.Fatal("fn received the pointer getCfg returns: the fixture hands out the live object, breaking the MutateConfig contract")
	}
	if getCfg() != before {
		t.Fatal("a failed mutation published: getCfg no longer returns the config from before the failed fn")
	}

	handedOut := getCfg()
	err = testMutateConfig(src)(func(c *config.Config) error {
		c.Gateway.Port = 9999
		return nil
	})
	if err != nil {
		t.Fatalf("a successful mutation must not error, got %v", err)
	}
	published := getCfg()
	if published == handedOut {
		t.Fatal("a successful mutation did not publish a new pointer: fn mutated the live object in place")
	}
	if handedOut.Gateway.Port == 9999 {
		t.Fatal("the object getCfg handed out was mutated by fn: no deep-copy isolation between fn and the handed-out pointer")
	}
	if published.Gateway.Port != 9999 {
		t.Fatalf("the mutation was not published: gateway.port = %d, want 9999", published.Gateway.Port)
	}
}

// newTestDeps creates a minimal Deps for agent tool unit tests.
// GetCfg returns the captured pointer. The config writer is the one the
// gateway wires (config.UpdateConfigFile) on a config.json in the temp home;
// before each update the live config is written there when the file lacks it
// or holds something else, and publication keeps the captured pointer equal to
// the stored view, so callers verify state through cfg.
//
// ADR-054: create_agent/update_agent/delete_agent persist real entity files
// under Home/entities/agents/ (agentstore) now — Home MUST be an
// isolated-per-call directory. The historical shared fixed path
// ("/tmp/omnipus-test") would leak entity files across test functions within
// the same test binary run, causing order-dependent AGENT_ALREADY_EXISTS /
// AGENT_NOT_FOUND failures. t.TempDir() gives each call its own unique
// directory and removes it when the test ends.
func newTestDeps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	cfg := config.DefaultConfig()
	var mu sync.Mutex
	getCfg := func() *config.Config { return cfg }
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	deps := &systools.Deps{
		Home:               home,
		ConfigPath:         configPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfigInPlace(&mu, getCfg),
		UpdateConfigLocked: cfgfile.UpdateLocked(configPath, getCfg),
		CredStore:          nil,
	}
	installLiveSessionStore(t, deps, home)
	return deps, cfg
}

// newTestDepsWithRealSave creates Deps backed by a real temp-dir config.json.
// Use this to catch JSON serialization regressions (missing tags, etc.).
func newTestDepsWithRealSave(t *testing.T) (*systools.Deps, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	if err := cfgfile.Save(cfgPath, cfg); err != nil {
		t.Fatalf("newTestDepsWithRealSave: seed config: %v", err)
	}
	var mu sync.Mutex
	getCfg := func() *config.Config { return cfg }
	deps := &systools.Deps{
		Home:               dir,
		ConfigPath:         cfgPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfigInPlace(&mu, getCfg),
		UpdateConfigLocked: cfgfile.UpdateLocked(cfgPath, getCfg),
		CredStore:          nil,
	}
	return deps, cfgPath
}

// parseSuccess unmarshals the tool result body into a map. Fails the test if
// the body is not valid JSON. Success responses from successJSON do not include
// a "success" field — they are the data object directly. Error responses (from
// errorJSON) do include "success":false. We only fail if "success" is explicitly
// false.
func parseSuccess(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("result body is not valid JSON: %v\nbody: %s", err, body)
	}
	// errorJSON sets success=false explicitly; a missing key means success.
	if success, ok := m["success"]; ok {
		if b, _ := success.(bool); !b {
			t.Fatalf("expected success, got error response: %s", body)
		}
	}
	return m
}

// parseError unmarshals the tool result body into a map and asserts success is
// explicitly false (as produced by errorJSON).
func parseError(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("result body is not valid JSON: %v\nbody: %s", err, body)
	}
	if success, ok := m["success"]; !ok {
		t.Fatalf("expected error response with success=false, got: %s", body)
	} else if b, _ := success.(bool); b {
		t.Fatalf("expected success=false, got success=true: %s", body)
	}
	return m
}

// newTestDepsWithHome creates a minimal Deps that uses a real temp-dir as Home
// (so workspace file paths are real). No config persistence.
func newTestDepsWithHome(t *testing.T) (*systools.Deps, string) {
	t.Helper()
	home := t.TempDir()
	cfg := config.DefaultConfig()
	var mu sync.Mutex
	getCfg := func() *config.Config { return cfg }
	deps := &systools.Deps{
		Home:               home,
		ConfigPath:         filepath.Join(home, "config.json"),
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfigInPlace(&mu, getCfg),
		UpdateConfigLocked: cfgfile.RefuseWrite("the agent, workspace and session tools that use this fixture never write config.json"),
		CredStore:          nil,
	}
	installLiveSessionStore(t, deps, home)
	return deps, home
}

// installLiveSessionStore gives deps the loop's ONE live session store the
// agent-delete cascade runs on (DEL-10, architect final-gate item 1: the cascade
// never opens a store of its own). Tests create their sessions through it
// (liveSessionStore).
func installLiveSessionStore(t *testing.T, deps *systools.Deps, home string) {
	t.Helper()
	live, err := session.NewUnifiedStore(filepath.Join(home, "sessions"))
	if err != nil {
		t.Fatalf("test setup: open the live session store: %v", err)
	}
	t.Cleanup(func() { _ = live.Close() })
	deps.DeleteSessionStore = func() systools.AgentSessionStore { return live }
}

// liveSessionStore returns the live shared session store newTestDepsWithHome
// installed in deps.
func liveSessionStore(deps *systools.Deps) *session.UnifiedStore {
	store, ok := deps.DeleteSessionStore().(*session.UnifiedStore)
	if !ok {
		panic("liveSessionStore: DeleteSessionStore is not a *session.UnifiedStore")
	}
	return store
}

// TestAgentCreate_WithColor verifies that create persists color
// into the AgentConfig in-memory and returns them in the response.
//
// Traces to: wave5b-system-agent-spec.md — BRD §D.4.2 agent.create
func TestAgentCreate_WithColor(t *testing.T) {
	// Fixture keyed by the id the name produced before ids became generated UUIDs.
	systools.UseNameKeyedAgentIDsForTest(t)
	deps, _ := newTestDeps(t)
	tool := systools.NewAgentCreateTool(deps)

	result := tool.Execute(context.Background(), map[string]any{
		"name":        "Research Bot",
		"description": "A research assistant",
		"soul":        "You are a research bot.",
		"model":       "test/model",
		"color":       "#6E8BA8",
	})

	if result.IsError {
		t.Fatalf("expected success, got error: %s", result.ForLLM)
	}

	// ADR-054: verify the persisted entity record (entities/agents/<id>.json)
	// via the agent store, not cfg.Agents.List — create_agent no longer
	// touches the in-memory config's roster at all.
	agent, err := agentstore.New(deps.Home).Get("research-bot")
	if err != nil {
		t.Fatalf("expected agent entity record to exist: %v", err)
	}
	if agent.ID != "research-bot" {
		t.Errorf("ID = %q, want %q", agent.ID, "research-bot")
	}
	if agent.Color != "#6E8BA8" {
		t.Errorf("Color = %q, want %q", agent.Color, "#6E8BA8")
	}
}

// TestAgentDelete_RequiresConfirm verifies that delete without confirm=true is
// rejected, and with confirm=true the agent is removed from the list.
//
// Traces to: wave5b-system-agent-spec.md — BRD §D.4.2 agent.delete
func TestAgentDelete_RequiresConfirm(t *testing.T) {
	deps, _ := newTestDeps(t)
	// ADR-054: pre-populate a REAL entity record (entities/agents/my-agent.json)
	// — delete_agent now resolves against the agent store, not cfg.Agents.List.
	store := agentstore.New(deps.Home)
	if err := store.Create("my-agent", &config.AgentConfig{ID: "my-agent", Name: "My Agent"}); err != nil {
		t.Fatalf("test setup: create agent entity record: %v", err)
	}

	tool := systools.NewAgentDeleteTool(deps)

	// Without confirm — must fail.
	resultNoConfirm := tool.Execute(context.Background(), map[string]any{
		"id":      "my-agent",
		"confirm": false,
	})
	if !resultNoConfirm.IsError {
		t.Fatal("expected error when confirm=false, got success")
	}
	parseError(t, resultNoConfirm.ForLLM)
	if _, err := store.Get("my-agent"); err != nil {
		t.Fatalf("agent should not be deleted when confirm=false: Get failed: %v", err)
	}

	// With confirm=true — must succeed and remove agent.
	resultConfirmed := tool.Execute(context.Background(), map[string]any{
		"id":       "my-agent",
		"confirm":  true,
		"revision": currentAgentRevision(t, deps, "my-agent"),
	})
	if resultConfirmed.IsError {
		t.Fatalf("expected success with confirm=true, got error: %s", resultConfirmed.ForLLM)
	}
	parseSuccess(t, resultConfirmed.ForLLM)
	if _, err := store.Get("my-agent"); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("expected agent entity record to be deleted, Get error = %v", err)
	}
}

// TestAgentUpdate_PartialFields verifies that updating only `name` does not
// clobber color already set on the agent.
//
// Traces to: wave5b-system-agent-spec.md — BRD §D.4.2 agent.update
func TestAgentUpdate_PartialFields(t *testing.T) {
	deps, _ := newTestDeps(t)
	// ADR-054: pre-populate a REAL entity record — update_agent now resolves
	// against the agent store, not cfg.Agents.List.
	store := agentstore.New(deps.Home)
	if err := store.Create("my-agent", &config.AgentConfig{
		ID:    "my-agent",
		Name:  "Old Name",
		Color: "#FF0000",
	}); err != nil {
		t.Fatalf("test setup: create agent entity record: %v", err)
	}

	tool := systools.NewAgentUpdateTool(deps)
	result := tool.Execute(context.Background(), map[string]any{
		"id":       "my-agent",
		"revision": currentAgentRevision(t, deps, "my-agent"),
		"name":     "New Name",
	})

	if result.IsError {
		t.Fatalf("update failed: %s", result.ForLLM)
	}

	agent, err := store.Get("my-agent")
	if err != nil {
		t.Fatalf("read back updated agent entity record: %v", err)
	}
	if agent.Name != "New Name" {
		t.Errorf("Name = %q, want %q", agent.Name, "New Name")
	}
	// Color must be unchanged.
	if agent.Color != "#FF0000" {
		t.Errorf("Color changed to %q; expected %q", agent.Color, "#FF0000")
	}
}

// TestAgentCreate_PersistsToDisk verifies that create writes color to
// disk. Catches JSON-tag typos and pointer-marshaling regressions.
//
// ADR-054: agents are per-entity records under entities/agents/<id>.json now,
// not config.json's agents.list — this pins the NEW on-disk location. A
// sibling assertion (config.json itself carries no agents.list content after
// the create) proves the ADR's headline benefit: creating an agent no longer
// touches config.json at all.
//
// Traces to: wave5b-system-agent-spec.md — BRD §D.4.2 agent.create (persistence)
func TestAgentCreate_PersistsToDisk(t *testing.T) {
	// Fixture keyed by the id the name produced before ids became generated UUIDs.
	systools.UseNameKeyedAgentIDsForTest(t)
	deps, cfgPath := newTestDepsWithRealSave(t)

	result := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
		"name":        "Disk Bot",
		"description": "A disk bot",
		"soul":        "You are a disk bot.",
		"model":       "test/model",
		"color":       "#6E8BA8",
	})
	if result.IsError {
		t.Fatalf("create failed: %s", result.ForLLM)
	}

	entityPath := filepath.Join(deps.Home, "entities", "agents", "disk-bot.json")
	data, err := os.ReadFile(entityPath)
	if err != nil {
		t.Fatalf("read agent entity record %s: %v", entityPath, err)
	}
	var entry map[string]any
	if unmarshalErr := json.Unmarshal(data, &entry); unmarshalErr != nil {
		t.Fatalf("unmarshal agent entity record: %v", unmarshalErr)
	}
	if entry["color"] != "#6E8BA8" {
		t.Errorf("disk color = %v, want #6E8BA8", entry["color"])
	}

	// config.json itself must carry no agents.list content.
	cfgData, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(cfgData, &raw); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	if agentsSection, ok := raw["agents"].(map[string]any); ok {
		if list, ok := agentsSection["list"].([]any); ok && len(list) > 0 {
			t.Errorf("config.json agents.list = %v, want empty — agents must persist only to entities/agents/", list)
		}
	}
}

// TestAgentDelete_RefusesLockedAgent verifies locked (core) agents cannot be deleted.
// The guard is now based on the Locked field, not on a hardcoded agent ID (FR-045).
//
// Traces to: architect finding #3 — self-deactivation guard
func TestAgentDelete_RefusesLockedAgent(t *testing.T) {
	deps, _ := newTestDeps(t)
	// ADR-054: seed a locked core agent as a REAL entity record — delete_agent
	// now resolves the Locked check against the agent store, not
	// cfg.Agents.List.
	store := agentstore.New(deps.Home)
	if err := store.Create("locked-core", &config.AgentConfig{
		ID:     "locked-core",
		Name:   "Locked Core",
		Locked: true,
	}); err != nil {
		t.Fatalf("test setup: create agent entity record: %v", err)
	}
	result := systools.NewAgentDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id":       "locked-core",
		"confirm":  true,
		"revision": currentAgentRevision(t, deps, "locked-core"),
	})
	if !result.IsError {
		t.Fatal("expected error when deleting locked agent, got success")
	}
	m := parseError(t, result.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	// Anti-shortcut: AgentDeleteTool.Execute has SIX distinct error returns,
	// and FOUR of them satisfy a bare "code != nil" check — AGENT_NOT_FOUND
	// (store.Get miss, e.g. a fixture pointed at the wrong Home), two other
	// SAVE_FAILED variants (a non-ErrNotFound store.Get error, or a
	// store.Delete failure), and the intended locked rejection, which has its
	// OWN dedicated AGENT_LOCKED code — not SAVE_FAILED, which a UAT run
	// found this tool's locked-agent rejection was (incorrectly) reusing,
	// disagreeing with REST's DELETE /api/v1/agents/{id} handler's dedicated
	// "agent_locked" code for the identical refusal (pkg/gateway/rest.go's
	// deleteAgent). A regression that resolved this test's store against the
	// wrong Home would yield AGENT_NOT_FOUND — non-nil, AND the seeded
	// record would trivially "survive" (it was never visible to the tool in
	// the first place) — passing both this check and the survival check
	// below while the locked-agent guard is never actually exercised. Assert
	// the exact code AND that the message names the locked-core-agent reason.
	if errBlock["code"] != "AGENT_LOCKED" {
		t.Errorf("expected error code AGENT_LOCKED, got %v", errBlock["code"])
	}
	msg, _ := errBlock["message"].(string)
	if !strings.Contains(msg, "locked seeded agent") {
		t.Errorf("expected message naming the locked-core-agent rejection, got %q", msg)
	}
	// The agent must still exist — the locked check must run BEFORE delete.
	if _, err := store.Get("locked-core"); err != nil {
		t.Errorf("locked agent entity record must survive a rejected delete, Get error = %v", err)
	}
}

// TestAgentCreate_RejectsInvalidColor verifies that invalid hex colors are rejected.
func TestAgentCreate_RejectsInvalidColor(t *testing.T) {
	deps, _ := newTestDeps(t)
	for _, bad := range []string{"red", "#GGGGGG", "#12345", "22C55E", "#6E8BA800"} {
		result := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
			"name":        "Bot",
			"description": "A test bot",
			"soul":        "You are a test bot.",
			"model":       "test/model",
			"color":       bad,
		})
		if !result.IsError {
			t.Errorf("create with color=%q should fail, got success", bad)
		}
		m := parseError(t, result.ForLLM)
		errBlock, _ := m["error"].(map[string]any)
		if errBlock["code"] != "INVALID_COLOR" {
			t.Errorf("color=%q: code = %v, want INVALID_COLOR", bad, errBlock["code"])
		}
	}
}

// TestAgentUpdate_RejectsInvalidColor verifies update validates color.
func TestAgentUpdate_RejectsInvalidColor(t *testing.T) {
	deps, cfg := newTestDeps(t)
	cfg.Agents.List = []config.AgentConfig{{ID: "my-agent", Name: "My Agent"}}
	store := agentstore.New(deps.Home)
	if err := store.Create("my-agent", &config.AgentConfig{ID: "my-agent", Name: "My Agent"}); err != nil {
		t.Fatal(err)
	}
	result := systools.NewAgentUpdateTool(deps).Execute(context.Background(), map[string]any{
		"id":       "my-agent",
		"revision": currentAgentRevision(t, deps, "my-agent"),
		"color":    "not-a-color",
	})
	if !result.IsError {
		t.Fatal("update with invalid color should fail")
	}
	m := parseError(t, result.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	if errBlock["code"] != "INVALID_COLOR" {
		t.Errorf("code = %v, want INVALID_COLOR", errBlock["code"])
	}
}

// NOTE: This test uses a stub MutateConfig backed by sync.Mutex to validate
// the WithConfig internal serialization contract. It does NOT exercise the
// real AgentLoop.MutateConfig / REST GetConfig RWMutex. Cross-subsystem
// race coverage is validated by the integration test TestConcurrentRESTAndSysagentConfigWrite
// in this file. Run with -race to catch data races within the WithConfig/MutateConfig boundary.
func TestWithConfig_SerializesReaderWriter(t *testing.T) {
	src, getCfg := newTestCfgSource(config.DefaultConfig())

	deps := &systools.Deps{
		Home:               t.TempDir(),
		ConfigPath:         filepath.Join(t.TempDir(), "config.json"),
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(src),
		UpdateConfigLocked: cfgfile.RefuseWrite("create_agent writes entity files, never config.json"),
		CredStore:          nil,
	}
	createTool := systools.NewAgentCreateTool(deps)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	// wg tracks every writer/reader goroutine below so the test can block
	// until each has actually RETURNED from its loop — not merely until ctx
	// has been signaled Done. <-ctx.Done() alone (the test's previous final
	// line) only waits for the DEADLINE to fire; it says nothing about
	// whether a goroutine's in-flight createTool.Execute call (which writes
	// real agent-entity files under deps.Home == t.TempDir()) has finished
	// and the goroutine has looped back around to observe ctx.Done() and
	// return. Without this wg, the test function could return — and
	// t.TempDir()'s cleanup could call os.RemoveAll — while a writer
	// goroutine was still mid-write into the entities/ subtree, racing a
	// "TempDir RemoveAll cleanup: directory not empty" failure (the same
	// defect class as TestDelegate_StatusReflectsRealState in pkg/tools and
	// the TaskExecutor goal-loop drain in pkg/agent — an unwaited background
	// goroutine outliving the test function).
	var wg sync.WaitGroup

	// Writers: call system.agent.create concurrently.
	const numWriters = 4
	wg.Add(numWriters)
	for i := range numWriters {
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				default:
					createTool.Execute(ctx, map[string]any{
						"name":        fmt.Sprintf("Bot %d", i),
						"description": "A test bot",
						"soul":        "You are a test bot.",
						"model":       "test/model",
						"color":       "#6E8BA8",
					})
				}
			}
		}()
	}

	// Readers: read cfg.Agents.List via getCfg (same lock path as REST
	// handlers that call GetConfig → RLock). The fixture's getCfg takes the
	// same lock the publish swap takes, mirroring the production reader.
	const numReaders = 4
	wg.Add(numReaders)
	for range numReaders {
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				default:
					_ = len(getCfg().Agents.List)
				}
			}
		}()
	}

	<-ctx.Done()
	wg.Wait()
}

// TestSystemConfigSet_RollbackOnSaveFailure verifies that system.config.set
// leaves the in-memory config as it was when the config write fails before its
// commit point.
//
// Traces to: Blocker 2 — a failed system.config.set must not leave its change
// in memory. Re-aimed to the named operation (Skills & Tools C-19 "Rejection
// and publication": a not-saved operation publishes nothing).
func TestSystemConfigSet_RollbackOnSaveFailure(t *testing.T) {
	cfg := config.DefaultConfig()
	originalPort := cfg.Gateway.Port
	src, getCfg := newTestCfgSource(cfg)

	deps := &systools.Deps{
		Home:         t.TempDir(),
		ConfigPath:   filepath.Join(t.TempDir(), "config.json"),
		GetCfg:       getCfg,
		MutateConfig: testMutateConfig(src),
		// Not committed: the write fails before the rename (C-19 "Commit point").
		UpdateConfigLocked: func(func(map[string]any) error, ...config.UpdateOption) (config.ConfigWrite, error) {
			return config.ConfigWrite{}, errors.New("disk full")
		},
		CredStore: nil,
	}

	tool := systools.NewConfigSetTool(deps)
	result := tool.Execute(context.Background(), map[string]any{
		"key":   "gateway.port",
		"value": float64(9999),
	})

	if !result.IsError {
		t.Fatal("expected error on save failure, got success")
	}
	// Nothing of the failed write may be published: the port keeps its value.
	if live := getCfg(); live.Gateway.Port != originalPort {
		t.Errorf("gateway.port changed by a failed write: got %v, want %v", live.Gateway.Port, originalPort)
	}
}

// TestWithConfig_MapFieldRollback stood here. It guarded the snapshot rollback that
// Skills & Tools C-19 removed; its defect class (a map key surviving a restore) is
// asserted on the publication step in deps_restore_test.go
// (TestWithConfigOperation_RemovedMapKeyDoesNotSurvivePublication and
// TestWithConfigOperation_RefusedOperationPublishesNothing).

// TestConcurrentRESTAndSysagentConfigWrite exercises the concurrency contract
// between the REST safeUpdateConfigJSON path and the sysagent WithConfigOperation path.
// Both paths ultimately write to the same config; the test verifies that
// concurrent calls complete within a tight deadline (no deadlock) and that the
// race detector reports no data races.
//
// This is an integration-level stub using the stub MutateConfig (not the real
// AgentLoop). True cross-subsystem deadlock detection requires the real
// AgentLoop and is covered at the system-test level.
//
// Must be run with -race to be useful: go test -race ./pkg/sysagent/...
func TestConcurrentRESTAndSysagentConfigWrite(t *testing.T) {
	// restConfigMu simulates the REST layer's configMu.
	var restConfigMu sync.Mutex

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	src, getCfg := newTestCfgSource(config.DefaultConfig())
	deps := &systools.Deps{
		Home:               t.TempDir(),
		ConfigPath:         cfgPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(src),
		UpdateConfigLocked: cfgfile.UpdateLocked(cfgPath, getCfg),
		CredStore:          nil,
	}
	createTool := systools.NewAgentCreateTool(deps)

	const deadline = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			default:
				// Simulate REST safeUpdateConfigJSON: acquires restConfigMu, then
				// reads and writes cfg fields under mu (via MutateConfig).
				restConfigMu.Lock()
				_ = deps.WithConfigOperation(func(m map[string]any) error {
					setGatewayPort(m, 8080)
					return nil
				})
				restConfigMu.Unlock()
			}
		}
	}()

	// Sysagent path: acquires mu via MutateConfig (inside createTool.Execute).
	// Never acquires restConfigMu — no deadlock possible.
	for {
		select {
		case <-ctx.Done():
			<-done
			return
		default:
			createTool.Execute(
				ctx,
				map[string]any{
					"name":        "concurrent-bot",
					"description": "test",
					"soul":        "test",
					"model":       "test/model",
					"color":       "#6E8BA8",
				},
			)
		}
	}
}

// TestAgentCreateUpdate_ContentOnly_NoMetadataToolBypass preserves issue
// #240's exact content-only SOUL create/update invariant: no frontmatter
// injection or extra files. r17 AG-06 removes heartbeat from create_agent;
// its former write path is intentionally not a creation fixture anymore.
func TestAgentCreateUpdate_ContentOnly_NoMetadataToolBypass(t *testing.T) {
	// Fixture keyed by the id the name produced before ids became generated UUIDs.
	systools.UseNameKeyedAgentIDsForTest(t)
	deps, home := newTestDepsWithHome(t)

	soulContent := "You are a focused research assistant."

	createTool := systools.NewAgentCreateTool(deps)
	result := createTool.Execute(context.Background(), map[string]any{
		"name":        "Content Only Bot",
		"description": "A content-only research assistant",
		"soul":        soulContent,
		"model":       "test/model",
		"color":       "#6E8BA8",
	})
	if result.IsError {
		t.Fatalf("create failed: %s", result.ForLLM)
	}

	wsPath := filepath.Join(home, "agents", "content-only-bot")

	soulOnDisk, err := os.ReadFile(filepath.Join(wsPath, "SOUL.md"))
	if err != nil {
		t.Fatalf("read SOUL.md: %v", err)
	}
	if string(soulOnDisk) != soulContent {
		t.Errorf("SOUL.md content mismatch:\ngot:  %q\nwant: %q", string(soulOnDisk), soulContent)
	}

	// Update soul — verify SOUL.md still content-only (no frontmatter injection).
	newSoul := "You are now an expert in data analysis."
	updateTool := systools.NewAgentUpdateTool(deps)
	updateResult := updateTool.Execute(context.Background(), map[string]any{
		"id":       "content-only-bot",
		"revision": currentAgentRevision(t, deps, "content-only-bot"),
		"soul":     newSoul,
	})
	if updateResult.IsError {
		t.Fatalf("update failed: %s", updateResult.ForLLM)
	}

	updatedSoul, err := os.ReadFile(filepath.Join(wsPath, "SOUL.md"))
	if err != nil {
		t.Fatalf("re-read SOUL.md after update: %v", err)
	}
	if string(updatedSoul) != newSoul {
		t.Errorf("SOUL.md after update:\ngot:  %q\nwant: %q", string(updatedSoul), newSoul)
	}

	// Verify no unexpected files exist in workspace root.
	entries, err := os.ReadDir(wsPath)
	if err != nil {
		t.Fatalf("readdir workspace: %v", err)
	}
	for _, e := range entries {
		switch e.Name() {
		case "SOUL.md", "HEARTBEAT.md", "sessions", "memory", "skills":
			// expected
		default:
			t.Errorf("unexpected entry in agent workspace after create/update: %q", e.Name())
		}
	}
}

// TestAgentMetadataTools_RoundTrip verifies the read side of an agent's
// instruction files through get_agent (spec r17 7.12: it replaced
// read_agent_metadata). Content is seeded directly on disk, as the retired
// write companion used to do.
//
// Removed with the tool, because the spec removed the behaviour (r17 7.12):
// the HEARTBEAT.md read (per-agent HEARTBEAT.md is dead data) and the typed
// redirect for the retired memory kind (get_agent has no such file kind; it
// refuses any unknown field name, covered below).
//
// Traces to: issue #240 regression lock B; r17 7.12.1.
func TestAgentMetadataTools_RoundTrip(t *testing.T) {
	deps, home := newTestDepsWithHome(t)
	agentID := "test-roundtrip-agent"

	wsPath := filepath.Join(home, "agents", agentID)
	if err := os.MkdirAll(wsPath, 0o700); err != nil {
		t.Fatalf("setup workspace: %v", err)
	}
	seedAgentEntityForTest(t, home, agentID)
	readTool := systools.NewAgentGetTool(deps)

	t.Run("soul_roundtrip", func(t *testing.T) {
		soul := "Remind the team about the standup at 10am."
		if err := os.WriteFile(filepath.Join(wsPath, "SOUL.md"), []byte(soul), 0o644); err != nil {
			t.Fatalf("seed SOUL.md: %v", err)
		}
		readResult := readTool.Execute(context.Background(), map[string]any{"fields": []any{"soul"}, "id": agentID})
		if readResult.IsError {
			t.Fatalf("get_agent(soul) failed: %s", readResult.ForLLM)
		}
		var body struct {
			Soul string `json:"soul"`
		}
		if err := json.Unmarshal([]byte(readResult.ForLLM), &body); err != nil {
			t.Fatalf("parse get_agent result: %v", err)
		}
		if body.Soul != soul {
			t.Errorf("get_agent returned soul %q, want %q", body.Soul, soul)
		}
	})

	t.Run("retired_file_kinds_are_unknown_fields", func(t *testing.T) {
		for _, field := range []string{"memory", "heartbeat", "totally-wrong"} {
			result := readTool.Execute(context.Background(), map[string]any{"fields": []any{field}, "id": agentID})
			if !result.IsError {
				t.Fatalf("field %q must be refused, got success: %s", field, result.ForLLM)
			}
			if !strings.Contains(result.ForLLM, "unknown field") {
				t.Errorf("field %q: refusal must name the unknown field, got: %s", field, result.ForLLM)
			}
		}
	})
}

// TestAgentGetFieldsDefinition locks the public tool contract after retiring
// read_agent_metadata (r17 7.12.1): the fields enum offers soul and agent_md
// but no heartbeat or memory kind, and no description advertises MEMORY.md.
//
// Traces to: issue #627; r17 7.12.1.
func TestAgentGetFieldsDefinition(t *testing.T) {
	deps, _ := newTestDepsWithHome(t)
	tool := systools.NewAgentGetTool(deps)

	properties, ok := tool.Parameters()["properties"].(map[string]any)
	if !ok {
		t.Fatal("parameters.properties is not an object")
	}
	fieldsSchema, ok := properties["fields"].(map[string]any)
	if !ok {
		t.Fatal("parameters.properties.fields is not an object")
	}
	items, ok := fieldsSchema["items"].(map[string]any)
	if !ok {
		t.Fatal("fields.items is not an object")
	}
	enum, ok := items["enum"].([]any)
	if !ok {
		t.Fatalf("fields enum has type %T, want []any", items["enum"])
	}
	have := map[string]bool{}
	for _, v := range enum {
		s, isString := v.(string)
		if !isString {
			t.Fatalf("enum value %v has type %T, want string", v, v)
		}
		have[s] = true
	}
	for _, want := range []string{"all", "soul", "agent_md", "tool_permissions"} {
		if !have[want] {
			t.Errorf("fields enum must offer %q: %v", want, enum)
		}
	}
	for _, retired := range []string{"heartbeat", "memory"} {
		if have[retired] {
			t.Errorf("fields enum must not offer retired kind %q: %v", retired, enum)
		}
	}
	if strings.Contains(tool.Description(), "MEMORY.md") || strings.Contains(tool.Description(), "HEARTBEAT.md") {
		t.Errorf("tool description must not advertise MEMORY.md or HEARTBEAT.md: %s", tool.Description())
	}
}

// TestBash_NewCustomAgentDeniedByDefault proves FR-B12 (bash-tool-spec.md,
// 7-reviewer gate CRIT-001 / BDD "New custom agent is denied bash by default"):
// a freshly created custom agent — created via the REAL system.agent.create
// tool path (AgentCreateTool.Execute), with no explicit bash policy entry
// supplied by the caller — resolves the tool to "deny" by default.
func TestBash_NewCustomAgentDeniedByDefault(t *testing.T) {
	// Fixture keyed by the id the name produced before ids became generated UUIDs.
	systools.UseNameKeyedAgentIDsForTest(t)
	deps, _ := newTestDeps(t)

	result := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
		"name":        "Research Bot",
		"description": "A research assistant",
		"soul":        "You are a research bot.",
		"model":       "test/model",
		"color":       "#6E8BA8",
		// Deliberately no bash policy override — proving the DEFAULT seed,
		// not a caller-supplied one.
	})
	if result.IsError {
		t.Fatalf("expected success, got error: %s", result.ForLLM)
	}
	// ADR-054: read back the persisted entity record via the agent store, not
	// cfg.Agents.List — create_agent no longer touches the in-memory config's
	// roster at all.
	newAgent, err := agentstore.New(deps.Home).Get("research-bot")
	if err != nil {
		t.Fatalf("expected agent entity record to exist: %v", err)
	}

	// Sanity: the seed actually landed in the persisted policy map.
	if got := newAgent.Tools.Builtin.Policies["bash"]; got != config.ToolPolicyDeny {
		t.Fatalf(`expected seeded Tools.Builtin.Policies["bash"] = %q, got %q`, config.ToolPolicyDeny, got)
	}

	// Resolve through the single authoritative primitive
	// (pkg/tools/compositor.go's EffectiveToolPolicy), built the same way
	// pkg/agent/instance.go's agentToolsCfgToPolicy converts AgentBuiltinToolsCfg
	// for a non-god-mode agent — matching the calling convention in
	// pkg/tools/effective_tool_policy_test.go.
	policies := make(map[string]config.ToolPolicy, len(newAgent.Tools.Builtin.Policies))
	for k, v := range newAgent.Tools.Builtin.Policies {
		policies[k] = v
	}
	polCfg := &tools.ToolPolicyCfg{
		Policies: policies,
	}

	// A fresh agent created via a display name ("Research Bot" -> "research-bot")
	// never matches a core-agent ID, so ResolveType(nil) correctly resolves to
	// AgentTypeCustom without needing the coreagent package's isCoreAgent (which
	// would create an import cycle from here).
	agentType := string(newAgent.ResolveType(nil))
	if agentType != string(config.AgentTypeCustom) {
		t.Fatalf("test setup invariant broken: expected agentType %q, got %q", config.AgentTypeCustom, agentType)
	}

	got := tools.EffectiveToolPolicy(polCfg, tools.ScopeCore, agentType, "bash")
	if got != "deny" {
		t.Fatalf("EffectiveToolPolicy(bash, ScopeCore, %q) = %q, want %q", agentType, got, "deny")
	}
}

// TestBashScopeCore_UnlistedResolvesToDeny_FailClosedBaseline replaces the
// former "...ResolvesToAllow..." regression baseline. That test hand-built a
// ToolPolicyCfg with DefaultPolicy: allow (no "bash" entry) to prove the
// FR-B12 explicit bash:deny seed was "load-bearing" against a fail-open
// default. DefaultPolicy/GlobalDefaultPolicy were removed project-wide
// (CLAUDE.md hard constraint 6): the compositor itself now fails closed to
// "deny" when a tool has no entry on either side (pkg/tools/compositor.go),
// so an unlisted tool can no longer resolve to "allow" at all — bash's
// explicit seed entry is now redundant with (not load-bearing against) the
// systemic fail-closed default, which is the stronger guarantee. This test
// pins that an unlisted ScopeCore tool with no explicit seed and no global
// coverage resolves to "deny", not "allow".
func TestBashScopeCore_UnlistedResolvesToDeny_FailClosedBaseline(t *testing.T) {
	polCfg := &tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{
			// Deliberately NO "bash" entry — proving the fail-closed default,
			// not any explicit seed, is what denies it here.
		},
	}

	got := tools.EffectiveToolPolicy(polCfg, tools.ScopeCore, string(config.AgentTypeCustom), "bash")
	if got != "deny" {
		t.Fatalf("fail-closed baseline broken: expected an unlisted ScopeCore tool with no explicit "+
			"seed and no global coverage to resolve to %q, got %q", "deny", got)
	}
}

// TestCreateAgent_NoGlobalAutoAdd_JoinsContextWorkspace (ADR-046 P1,
// FR-007/008, US-3 AS-2/AS-3) proves create_agent's creation-in-context join:
// agents are metadata — creating one must NEVER auto-add it to any global
// roster. When the tool runs inside a workspace's turn context
// (tools.WithWorkspaceID on ctx), the new agent joins THAT workspace's
// core_team only — every other workspace is left untouched. With no
// workspace context, the new agent is metadata-only: a member of no team at
// all, unable to execute until an operator adds it to a workspace's Team tab.
func TestCreateAgent_NoGlobalAutoAdd_JoinsContextWorkspace(t *testing.T) {
	writeWorkspaceJSON := func(t *testing.T, home, id string) string {
		t.Helper()
		wsDir := filepath.Join(home, "workspaces")
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			t.Fatalf("mkdir workspaces: %v", err)
		}
		path := filepath.Join(wsDir, id+".json")
		body := fmt.Sprintf(`{"id":%q,"name":"ws","status":"active","core_team":[]}`, id)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write workspace %s: %v", id, err)
		}
		return path
	}
	readCoreTeam := func(t *testing.T, path string) []any {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read workspace: %v", err)
		}
		var ws map[string]any
		if err := json.Unmarshal(data, &ws); err != nil {
			t.Fatalf("unmarshal workspace: %v", err)
		}
		team, _ := ws["core_team"].([]any)
		return team
	}

	t.Run("with workspace context: joins that workspace only", func(t *testing.T) {
		deps, home := newTestDepsWithHome(t)
		ctxWsPath := writeWorkspaceJSON(t, home, "ctx-ws")
		otherWsPath := writeWorkspaceJSON(t, home, "other-ws")

		ctx := tools.WithWorkspaceID(context.Background(), "ctx-ws")
		result := systools.NewAgentCreateTool(deps).Execute(ctx, map[string]any{
			"name":        "Ctx Bot",
			"description": "Created in a workspace context",
			"soul":        "You help.",
			"model":       "test/model",
			"color":       "#6E8BA8",
		})
		if result.IsError {
			t.Fatalf("create failed: %s", result.ForLLM)
		}
		body := parseSuccess(t, result.ForLLM)
		agentID, _ := body["id"].(string)
		if agentID == "" {
			t.Fatal("result missing id")
		}

		ctxTeam := readCoreTeam(t, ctxWsPath)
		found := false
		for _, m := range ctxTeam {
			if s, ok := m.(string); ok && s == agentID {
				found = true
			}
		}
		if !found {
			t.Errorf("new agent %q must be added to the context workspace's core_team, got %v", agentID, ctxTeam)
		}

		otherTeam := readCoreTeam(t, otherWsPath)
		if len(otherTeam) != 0 {
			t.Errorf("an unrelated workspace's core_team must remain untouched, got %v", otherTeam)
		}
	})

	t.Run("without workspace context: metadata-only, joins nothing", func(t *testing.T) {
		deps, home := newTestDepsWithHome(t)
		someWsPath := writeWorkspaceJSON(t, home, "some-ws")

		result := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
			"name":        "Metadata Bot",
			"description": "Created with no workspace context",
			"soul":        "You help.",
			"model":       "test/model",
			"color":       "#6E8BA8",
		})
		if result.IsError {
			t.Fatalf("create failed: %s", result.ForLLM)
		}

		someTeam := readCoreTeam(t, someWsPath)
		if len(someTeam) != 0 {
			t.Errorf("no workspace must gain the new agent when create_agent runs with no workspace "+
				"context, got %v", someTeam)
		}
	})
}

// reloadTestProvider is a minimal providers.LLMProvider stub for
// TestAgentDelete_ImmediatelyUnroutableAndUnlisted_NoRestart — it is never
// actually invoked (the test never runs a real LLM turn); it only needs to
// satisfy agent.NewAgentLoop's constructor signature.
type reloadTestProvider struct{}

func (p *reloadTestProvider) Chat(
	_ context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "mock", FinishReason: "stop"}, nil
}

func (p *reloadTestProvider) GetDefaultModel() string { return "mock-model" }

// TestAgentDelete_ImmediatelyUnroutableAndUnlisted_NoRestart is the DoD proof
// for the fix to system.agent.delete/update: both used to write ONLY the
// entity file (agentstore.Store.Delete/Update) — neither mutating the live
// in-memory config nor calling t.deps.ReloadFunc(), unlike AgentCreateTool,
// which already did. A deleted agent therefore stayed live (still routable
// AND still listed) until the process restarted.
//
// This test wires a REAL *agent.AgentLoop's hot-reload path
// (ReloadProviderAndConfig) behind deps.ReloadFunc, mirroring exactly what
// pkg/gateway's own reloadTrigger does in production (re-derive
// cfg.Agents.List/SkippedAgentIDs from the entity store via
// agentstore.Store.List — what populateAgentsListFromEntityStore does —
// then hand the fresh config to ReloadProviderAndConfig to rebuild the
// registry). It proves that calling delete_agent alone, with NO restart and
// NO other call, makes the agent disappear from BOTH the live registry
// (GetAgent/ListAgentIDs) and the channel-binding routing cascade.
func TestAgentDelete_ImmediatelyUnroutableAndUnlisted_NoRestart(t *testing.T) {
	// Fixture keyed by the id the name produced before ids became generated UUIDs.
	systools.UseNameKeyedAgentIDsForTest(t)
	home := t.TempDir()

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              filepath.Join(home, "workspace"),
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         8192,
				MaxToolIterations: 10,
			},
		},
	}

	provider := &reloadTestProvider{}
	al, err := agent.NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	if err != nil {
		t.Fatalf("NewAgentLoop: %v", err)
	}

	const agentID = "reload-test-agent"
	// Bind the "telegram" channel wildcard to the agent BEFORE it exists —
	// ordinary config (an operator can configure a binding for an agent that
	// gets created later, or that existed in a previous session).
	cfg.Bindings = []config.AgentBinding{
		{AgentID: agentID, Match: config.BindingMatch{Channel: "telegram", AccountID: "*"}},
	}

	// reloadFunc mirrors pkg/gateway's real reloadTrigger: re-derive
	// cfg.Agents.List/SkippedAgentIDs from the entity store (exactly what
	// populateAgentsListFromEntityStore does), then hand the fresh config to
	// ReloadProviderAndConfig so the registry is rebuilt from it.
	reloadFunc := func() error {
		agents, skipped, listErr := agentstore.New(home).List()
		if listErr != nil {
			return fmt.Errorf("list agent entity records: %w", listErr)
		}
		newCfg := *al.GetConfig()
		newCfg.Agents.List = agents
		newCfg.SkippedAgentIDs = skipped
		return al.ReloadProviderAndConfig(context.Background(), provider, &newCfg)
	}

	deps := &systools.Deps{
		Home:   home,
		GetCfg: al.GetConfig,
		MutateConfig: func(fn func(*config.Config) error) error {
			return fn(al.GetConfig())
		},
		UpdateConfigLocked: cfgfile.RefuseWrite("create_agent and delete_agent write entity files, never config.json"),
		ReloadFunc:         reloadFunc,
		// The production wiring: the loop's one live session store (DEL-10).
		DeleteSessionStore: func() systools.AgentSessionStore {
			if s := al.GetSessionStore(); s != nil {
				return s
			}
			return nil
		},
	}

	createResult := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
		"name":        "Reload Test Agent",
		"description": "proves delete_agent hot-reloads without a restart",
		"soul":        "You are a test agent.",
		"model":       "test-model",
		"color":       "#6E8BA8",
	})
	if createResult.IsError {
		t.Fatalf("create_agent failed: %s", createResult.ForLLM)
	}
	created := parseSuccess(t, createResult.ForLLM)
	if got, _ := created["id"].(string); got != agentID {
		t.Fatalf("create_agent id = %q, want %q (slug mismatch — fix the test's expected ID)", got, agentID)
	}

	// A SECOND, surviving agent — deliberately kept in the roster so that
	// after agentID is deleted, cfg.Agents.List is non-empty. Without this,
	// pickAgentID's own len(agents)==0 branch (a pre-existing, unrelated
	// quirk: with a completely empty roster it trusts a binding's raw agent
	// ID as-is, since there is nothing to validate against) would make the
	// post-delete route resolve to the literal string "reload-test-agent"
	// regardless of whether the entity/registry were actually refreshed —
	// masking the very hot-reload behavior this test exists to prove.
	keeperResult := systools.NewAgentCreateTool(deps).Execute(context.Background(), map[string]any{
		"name":        "Keeper Agent",
		"description": "stays in the roster after the other agent is deleted",
		"soul":        "You persist.",
		"model":       "test-model",
		"color":       "#6E8BA8",
	})
	if keeperResult.IsError {
		t.Fatalf("create_agent (keeper) failed: %s", keeperResult.ForLLM)
	}

	// Precondition: create_agent's OWN ReloadFunc call already makes the
	// agent immediately live — registered AND routable — with no restart.
	reg := al.GetRegistry()
	if _, ok := reg.GetAgent(agentID); !ok {
		t.Fatalf("test setup: expected %q to be registered immediately after create", agentID)
	}
	resolver := routing.NewRouteResolver(al.GetConfig())
	route := resolver.ResolveRoute(boundTelegramRouteInput(agentID))
	if route.AgentID != agentID {
		t.Fatalf("test setup: expected the telegram binding to route to %q, got %q (matched_by=%s)",
			agentID, route.AgentID, route.MatchedBy)
	}

	// Delete the agent — the fix under test.
	deleteResult := systools.NewAgentDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id":       agentID,
		"confirm":  true,
		"revision": currentAgentRevision(t, deps, agentID),
	})
	if deleteResult.IsError {
		t.Fatalf("delete_agent failed: %s", deleteResult.ForLLM)
	}
	parseSuccess(t, deleteResult.ForLLM)

	// The entity record is gone on disk (pre-existing behavior, unaffected
	// by this fix).
	if _, err := agentstore.New(home).Get(agentID); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("expected the entity record to be deleted, Get error = %v", err)
	}

	// UNLISTED, with NO restart: the live registry must no longer contain it.
	regAfter := al.GetRegistry()
	if _, ok := regAfter.GetAgent(agentID); ok {
		t.Error("BUG: deleted agent is still present in the live registry — delete_agent did not hot-reload")
	}
	for _, id := range regAfter.ListAgentIDs() {
		if id == agentID {
			t.Error("BUG: deleted agent still appears in ListAgentIDs() — delete_agent did not hot-reload")
		}
	}

	// UNROUTABLE, with NO restart: the same channel binding must no longer
	// resolve to the deleted agent — the bound route drops (FR-121).
	resolverAfter := routing.NewRouteResolver(al.GetConfig())
	routeAfter := resolverAfter.ResolveRoute(boundTelegramRouteInput(agentID))
	if routeAfter.AgentID == agentID {
		t.Error("BUG: the telegram binding still routes to the deleted agent — delete_agent did not hot-reload")
	}
}
