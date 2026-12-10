// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), tests 2 and 7 of the spec's test plan
// (docs/internal/specs/delegation-control-2181-spec.md §11): the text a
// parent agent sees when a `delegate run` is queued.
//
//   - Test 2 (B3): TestDelegateQueuedText_NoStopAdvice — the queued result
//     states the queue position and that the helper starts by itself, and
//     carries no stop advice of any kind. Traces to spec §4 US-1 AS-1,
//     §10 BDD "Queued launch text has no stop advice", §12 FR-001/FR-002,
//     §13 SC-001.
//   - Test 7 (B2): TestDelegateQueuedText_MemoryNamed and
//     TestDelegateQueuedText_ConfiguredLimitNamed — when memory is the
//     binding limit the queued text names memory and never
//     max_parallel_agents; when the configured limit binds it names that
//     limit and never memory. Traces to spec §4 US-3 AS-1/AS-2, §10 BDD
//     "memory named as the limit" / "configured limit named when memory is
//     fine", §12 FR-007/FR-008, §13 SC-001. FR-009/FR-010 (reader and
//     task-board cap unchanged) are pinned by regression, not here.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the queued sentence delegate_run.go appends to
//     the DelegateSessionResponse JSON — its stop advice, its statement of
//     position and self-start, and which limit it names.
//   - Specification source (the only oracle — never the implementation):
//     the spec sections above. Expected values: JSON state "queued" and
//     queue_position 1 come from the §10 BDD row ("the configured limit is
//     1 and one helper is running ... Then the result JSON has state:
//     queued and queue_position: 1"); "no stop_all and no other stop
//     advice" and "starts by itself when a slot frees" from US-1 AS-1;
//     "names memory ... does not mention max_parallel_agents or any
//     setting to raise" from US-3 AS-1/FR-007; "names the configured
//     limit, not memory" from US-3 AS-2/FR-008; SC-001 extends the zero-
//     stop rule to test 7's queued text. The unmeasurable-memory row is
//     §7's edge: "same memory-limit text as pressure high (they are the
//     same instruction by design)".
//   - Unit boundary: REAL — the wired delegate tool of a real AgentLoop,
//     the real SteerLauncher, the real steerAdmission (the memory cap is
//     folded inside its resolveCap; faking the launcher would fake the
//     unit under test and could never prove B2 green). Fakes only at
//     process edges: the model provider parks every turn (so a running
//     helper deterministically holds its admission slot), and the memory
//     provider is pinned through config.SetMemoryProviderForTest under
//     ruling 235 (non-parallel tests, t.Cleanup restore, no package-wide
//     pin).
//   - Expected values: on 10 Dec 20:18Z the Chief Architect ruled the exact
//     queued texts (relayed by team-lead; the committed anchor is the 17:29Z
//     Q3 option B ruling in the coordination repo,
//     decisions/2026-12-10-ca-2181-brief-and-1979-combine.md):
//
//     (a) configured limit binds:
//     "Queued because the concurrency limit N is in use; queue position P.
//     It starts by itself when a slot frees; you do not need to do
//     anything."
//     (b) memory binds:
//     "Queued because memory on this computer is low or cannot be measured,
//     so at most N helpers run at a time (concurrency limit M); queue
//     position P. It starts by itself when a slot frees; you do not need to
//     do anything."
//
//     N, M and P are the actual numbers of each scenario (the memory
//     helper cap N = the FR-009 floor 2; M = this test's configured limit;
//     P = the BDD row's queue position 1). The assertions pin these exact
//     sentences with the scenario's numbers, plus the forbidden substrings
//     ("stop", "max_parallel_agents") so a regression fails with the
//     FR-001/FR-007 message, not only a sentence diff.
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     re-adding stop advice to the queued sentence; the memory flag not
//     reaching the dispatch result; memory named when the configured
//     limit binds; a sentence that drops the position or the self-start
//     clause.
//
// RED expectation on release f3b441f5: every queued sentence today ends
// with `Use delegate(action="stop_all") with session_id=... to stop this
// queued session.` (spec §3 names this exact site), so tests 2, 7 fail on
// the stop-advice assertion; test 7's memory-named rows additionally fail
// because nothing in today's sentence names memory.

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// queueText2181Workspace / helper id: a distinct workspace graph for this
// file only, so the delegation edge (mia → helper) is this file's own.
const (
	queueText2181Workspace = "ws-2181-queue-text"
	queueText2181HelperID  = "deq2181-helper"
)

// queueText2181ParkedProvider parks every turn until the test releases it:
// a launched helper then holds its admission slot deterministically, which
// is what makes "one/two helpers are running" a fact rather than a race.
// Model provider fakes sit at the process edge (rule: mock at the edge, the
// turn engine stays real).
type queueText2181ParkedProvider struct {
	mu      sync.Mutex
	entered int
	signal  chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *queueText2181ParkedProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.entered++
	p.mu.Unlock()
	select {
	case p.signal <- struct{}{}:
	default:
	}
	select {
	case <-p.release:
		return &providers.LLMResponse{Content: "finished"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (*queueText2181ParkedProvider) GetDefaultModel() string { return "queue-text-2181" }

func (p *queueText2181ParkedProvider) enteredCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entered
}

func (p *queueText2181ParkedProvider) open() { p.once.Do(func() { close(p.release) }) }

// awaitEntered2181 waits for n distinct turns to reach the parked provider.
func (p *queueText2181ParkedProvider) awaitEntered2181(t *testing.T, n int, what string) {
	t.Helper()
	deadline := time.After(10 * time.Second) // deadlock bound, not an oracle
	for p.enteredCount() < n {
		select {
		case <-p.signal:
		case <-deadline:
			t.Fatalf("SETUP: only %d of %d parked helper turns reached the provider (%s)",
				p.enteredCount(), n, what)
		}
	}
}

// newQueueText2181Loop boots the genuine harness the QA delegate fixture
// uses (real stores, genuine boot epoch, real SteerLauncher, shipped tool
// policies, on-disk delegation edge) with this file's own workspace, two
// agents and a parked provider. Never replaces the delegation deny checker
// to get a green.
func newQueueText2181Loop(t *testing.T, maxParallel int) (*AgentLoop, *queueText2181ParkedProvider, string) {
	t.Helper()

	// An operator env override beats a configured value inside
	// EffectiveMaxParallelAgents; pin it away so the cap under test is the
	// configured one.
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")

	home := seedWorkspaceGraph(t, queueText2181Workspace, true, []graphEdge{
		edge(testDefaultAgentID, queueText2181HelperID, []string{"direct"}, nil),
	})

	provider := &queueText2181ParkedProvider{
		signal:  make(chan struct{}, 8),
		release: make(chan struct{}),
	}

	cfg := &config.Config{
		Performance: config.PerformanceConfig{MaxParallelAgents: maxParallel},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: home, DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens: 4096, MaxToolIterations: 10,
			},
			List: []config.AgentConfig{
				{ID: testDefaultAgentID, Home: home},
				{ID: queueText2181HelperID, Home: home},
			},
		},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: config.DefaultConfig().Sandbox.ToolPolicies},
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(al.Close)
	// Teardown order fix (lead note on 047b5f84): t.Cleanup runs LIFO, so
	// registering the park release AFTER al.Close makes the parked helper
	// turns finish BEFORE the loop's drain budgets run — the test ends its
	// helpers and closes the loop before the temp folder is removed, and the
	// close is fast instead of burning two 30 s drains on parked turns.
	t.Cleanup(provider.open)

	if got := al.GetConfig().Performance.MaxParallelAgents; got != maxParallel {
		t.Fatalf("SETUP: configured MaxParallelAgents = %d, want %d (the cap under test must be the configured one)", got, maxParallel)
	}
	al.SetSessionMessagingStores(
		session.NewMessageInboxStore(filepath.Join(home, "session_messages")),
		session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")),
	)
	epochDir := filepath.Join(home, "boot_epoch")
	if err := os.MkdirAll(epochDir, 0o700); err != nil {
		t.Fatalf("SETUP: create genuine boot epoch directory: %v", err)
	}
	boot := session.NewBootEpochStore(epochDir)
	if epoch, err := boot.Mint(); err != nil || epoch == 0 || boot.Current() != epoch {
		t.Fatalf("SETUP: genuine boot epoch mint=%d current=%d error=%v", epoch, boot.Current(), err)
	}
	al.SetBootEpochStore(boot)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)

	parentID := newTestSteeringSession(t, al, queueText2181Workspace)
	return al, provider, parentID
}

// launchDelegate2181 runs the REAL wired delegate tool's run action once.
func launchDelegate2181(t *testing.T, al *AgentLoop, parentID, callID, task string) *tools.ToolResult {
	t.Helper()
	ctx := tools.WithTranscriptSessionID(context.Background(), parentID)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, callID)
	res := delegateToolFor(t, al).Execute(ctx, map[string]any{
		"action": "run", "agent_id": queueText2181HelperID, "task": task, "label": callID,
	})
	if res == nil {
		t.Fatalf("delegate run returned nil result (call %s)", callID)
	}
	if res.IsError {
		t.Fatalf("delegate run refused (call %s): %s", callID, res.ForLLM)
	}
	return res
}

// splitQueued2181 splits a delegate run result into its JSON payload and
// the trailing sentence text appended after it.
func splitQueued2181(t *testing.T, res *tools.ToolResult) (generated.DelegateSessionResponse, string) {
	t.Helper()
	at := strings.Index(res.ForLLM, "\n")
	if at < 0 {
		t.Fatalf("delegate run result has no trailing text after the JSON payload: %q", res.ForLLM)
	}
	var resp generated.DelegateSessionResponse
	if err := json.Unmarshal([]byte(res.ForLLM[:at]), &resp); err != nil {
		t.Fatalf("decode delegate run JSON %q: %v", res.ForLLM[:at], err)
	}
	return resp, res.ForLLM[at+1:]
}

// assertQueuedNoStop2181 asserts the spec's shared queued-text rules for the
// CONFIGURED-LIMIT case: JSON state queued with the BDD row's position, and
// the exact CA-ruled sentence (a) with the scenario's actual numbers, plus
// zero stop advice (FR-001, FR-002, SC-001, CA 20:18Z exact-text ruling).
func assertQueuedNoStop2181(t *testing.T, res *tools.ToolResult, limit, wantPosition int, context string) {
	t.Helper()
	resp, trailing := splitQueued2181(t, res)

	if resp.State != generated.DelegateSessionResponseState("queued") {
		t.Fatalf("%s: delegate run state = %q, want \"queued\" (spec §10 BDD queued-launch row)", context, resp.State)
	}
	if resp.QueuePosition == nil || *resp.QueuePosition != wantPosition {
		t.Fatalf("%s: queue_position = %v, want %d (spec §10 BDD queued-launch row)",
			context, resp.QueuePosition, wantPosition)
	}

	// CA 20:18Z exact text (a): the configured limit binds.
	want := fmt.Sprintf("Queued because the concurrency limit %d is in use; queue position %d. "+
		"It starts by itself when a slot frees; you do not need to do anything.", limit, wantPosition)
	if got := strings.TrimSpace(trailing); got != want {
		t.Errorf("%s: queued text = %q, want the CA-ruled exact sentence %q — the queued line must state "+
			"the limit, the position and the self-start, and nothing else (spec US-1 AS-1, FR-002, CA 20:18Z)",
			context, got, want)
	}

	lower := strings.ToLower(trailing)
	if strings.Contains(lower, "stop") {
		t.Errorf("%s: queued text contains stop advice: %q — FR-001 forbids ANY stop advice in the "+
			"queued result and SC-001 counts stop_all occurrences across the queued-launch tests; "+
			"the helper must be left to start by itself", context, trailing)
	}
}

// TestDelegateQueuedText_NoStopAdvice — spec §11 test 2 (US-1 AS-1, FR-001,
// FR-002, SC-001). Given the configured limit is 1 and one helper is
// running, when the parent calls delegate run for a second helper, then
// the result is queued at position 1 and the trailing text carries no stop
// advice and says the helper starts by itself.
func TestDelegateQueuedText_NoStopAdvice(t *testing.T) {
	al, provider, parentID := newQueueText2181Loop(t, 1)

	// Given: one helper running (it parks inside its first provider call and
	// holds the single admission slot until the test releases it).
	first := launchDelegate2181(t, al, parentID, "call-2181-first", "occupy the only slot")
	var running generated.DelegateSessionResponse
	if err := json.Unmarshal([]byte(strings.SplitN(first.ForLLM, "\n", 2)[0]), &running); err != nil {
		t.Fatalf("SETUP: decode first helper JSON %q: %v", first.ForLLM, err)
	}
	if running.State != generated.DelegateSessionResponseState("running") {
		t.Fatalf("SETUP: first helper state = %q, want \"running\" (the Given of the scenario)", running.State)
	}
	provider.awaitEntered2181(t, 1, "first helper")

	// When: the parent launches a second helper.
	second := launchDelegate2181(t, al, parentID, "call-2181-second", "the helper that must queue")
	// Then: queued, position 1, the exact CA-ruled sentence, no stop advice.
	assertQueuedNoStop2181(t, second, 1, 1, "second helper at limit 1")
}

// pinMemory2181 pins the memory provider per ruling 235 (T-R1): non-parallel
// test only, restored by t.Cleanup, no package-wide pin. kind "high" reports
// measurable pressure; "unmeasurable" reports (_, false) — §7's edge case
// that shares the memory-limit instruction by design.
func pinMemory2181(t *testing.T, kind string) {
	t.Helper()
	var pressure func() (bool, bool)
	switch kind {
	case "high":
		pressure = func() (bool, bool) { return true, true }
	case "unmeasurable":
		pressure = func() (bool, bool) { return false, false }
	default:
		t.Fatalf("SETUP: unknown memory pin kind %q", kind)
	}
	restore := config.SetMemoryProviderForTest(
		pressure,
		func() (uint64, bool) { return 1 << 30, true },
	)
	t.Cleanup(restore)
}

// TestDelegateQueuedText_MemoryNamed — spec §11 test 7, US-3 AS-1 / FR-007 /
// SC-001. Given memory pressure is high (or memory cannot be measured), when
// the third helper is launched (configured limit 8, memory floor 2, two
// helpers running), then the queued text names memory as the limit, never
// mentions max_parallel_agents or any setting to raise, and carries no stop
// advice.
func TestDelegateQueuedText_MemoryNamed(t *testing.T) {
	for _, kind := range []string{"high", "unmeasurable"} {
		t.Run(kind, func(t *testing.T) {
			pinMemory2181(t, kind)
			al, provider, parentID := newQueueText2181Loop(t, 8)

			// Given: two helpers running — everything the memory floor of 2
			// admits. (US-3: the limit "drops to 2"; the floor value itself is
			// release behaviour pinned by FR-009, asserted here only through
			// the third helper queueing.)
			for i, callID := range []string{"call-2181-mem-1", "call-2181-mem-2"} {
				res := launchDelegate2181(t, al, parentID, callID, "occupy a memory-floor slot")
				var resp generated.DelegateSessionResponse
				if err := json.Unmarshal([]byte(strings.SplitN(res.ForLLM, "\n", 2)[0]), &resp); err != nil {
					t.Fatalf("SETUP: decode helper %d JSON %q: %v", i+1, res.ForLLM, err)
				}
				if resp.State != generated.DelegateSessionResponseState("running") {
					t.Fatalf("SETUP: helper %d state = %q, want \"running\" (the Given: two helpers at the memory floor)", i+1, resp.State)
				}
			}
			provider.awaitEntered2181(t, 2, "two memory-floor helpers")

			// When: the third helper is launched.
			third := launchDelegate2181(t, al, parentID, "call-2181-mem-3", "the helper that must queue on memory")

			// Then: queued, and the text is the exact CA-ruled memory
			// sentence (b) with the scenario's actual numbers: at most 2
			// helpers (the FR-009 memory floor), configured limit 8, queue
			// position 1.
			resp, trailing := splitQueued2181(t, third)
			if resp.State != generated.DelegateSessionResponseState("queued") {
				t.Fatalf("third helper state = %q, want \"queued\" (spec US-3 AS-1)", resp.State)
			}
			want := "Queued because memory on this computer is low or cannot be measured, " +
				"so at most 2 helpers run at a time (concurrency limit 8); queue position 1. " +
				"It starts by itself when a slot frees; you do not need to do anything."
			if got := strings.TrimSpace(trailing); got != want {
				t.Errorf("memory-kind %s: queued text = %q, want the CA-ruled exact sentence %q — "+
					"the memory-bound line must name memory (the floor 2), the configured limit and the "+
					"position, and say the helper starts by itself (spec US-3 AS-1, FR-007, CA 20:18Z)",
					kind, got, want)
			}
			lower := strings.ToLower(trailing)
			if strings.Contains(lower, "max_parallel_agents") {
				t.Errorf("memory-kind %s: queued text mentions max_parallel_agents: %q — FR-007 forbids sending "+
					"the model to any setting to raise when memory is the limit", kind, trailing)
			}
			if strings.Contains(lower, "stop") {
				t.Errorf("memory-kind %s: queued text contains stop advice: %q — FR-001/SC-001 forbid stop "+
					"advice in queued-launch text", kind, trailing)
			}
		})
	}
}

// TestDelegateQueuedText_ConfiguredLimitNamed — spec §11 test 7, US-3 AS-2 /
// FR-008 / SC-001. Given memory is fine and the configured limit 2 is full,
// when a helper is launched, then the text names the configured limit 2 and
// does not mention memory, and carries no stop advice.
func TestDelegateQueuedText_ConfiguredLimitNamed(t *testing.T) {
	restore := config.SetMemoryProviderForTest(
		func() (bool, bool) { return false, true }, // measured, headroom: memory imposes no cap
		func() (uint64, bool) { return 1 << 30, true },
	)
	t.Cleanup(restore)

	al, provider, parentID := newQueueText2181Loop(t, 2)

	// Given: two helpers running — the configured limit of 2 is full.
	for i, callID := range []string{"call-2181-cfg-1", "call-2181-cfg-2"} {
		res := launchDelegate2181(t, al, parentID, callID, "occupy a configured slot")
		var resp generated.DelegateSessionResponse
		if err := json.Unmarshal([]byte(strings.SplitN(res.ForLLM, "\n", 2)[0]), &resp); err != nil {
			t.Fatalf("SETUP: decode helper %d JSON %q: %v", i+1, res.ForLLM, err)
		}
		if resp.State != generated.DelegateSessionResponseState("running") {
			t.Fatalf("SETUP: helper %d state = %q, want \"running\" (the Given: the configured limit 2 is full)", i+1, resp.State)
		}
	}
	provider.awaitEntered2181(t, 2, "two configured-limit helpers")

	// When: another helper is launched.
	third := launchDelegate2181(t, al, parentID, "call-2181-cfg-3", "the helper that must queue on the configured limit")

	// Then: the text is the exact CA-ruled configured-limit sentence (a)
	// with the scenario's actual numbers: limit 2, queue position 1.
	resp, trailing := splitQueued2181(t, third)
	if resp.State != generated.DelegateSessionResponseState("queued") {
		t.Fatalf("third helper state = %q, want \"queued\" (spec US-3 AS-2)", resp.State)
	}
	want := "Queued because the concurrency limit 2 is in use; queue position 1. " +
		"It starts by itself when a slot frees; you do not need to do anything."
	if got := strings.TrimSpace(trailing); got != want {
		t.Errorf("queued text = %q, want the CA-ruled exact sentence %q — the configured-limit line must "+
			"name the limit and the position and say the helper starts by itself, and must NOT name memory "+
			"(spec US-3 AS-2, FR-008, CA 20:18Z)", got, want)
	}
	lower := strings.ToLower(trailing)
	if strings.Contains(lower, "memory") {
		t.Errorf("queued text mentions memory although the configured limit binds: %q — FR-008 forbids naming "+
			"memory when memory is fine (the two reasons send the parent to different remedies)", trailing)
	}
	if strings.Contains(lower, "stop") {
		t.Errorf("queued text contains stop advice: %q — FR-001/SC-001 forbid stop advice in queued-launch "+
			"text across tests 2 and 7", trailing)
	}
}
