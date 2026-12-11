// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), tests 10 and 11 of the spec's test plan
// (docs/internal/specs/delegation-control-2181-spec.md §11): US-6 — a steer
// racing a redirect (#1214 rider).
//
//   - Test 10 TestSteerDuringRedirect_DeliveredOnceNotFailed — FR-014 and
//     FR-016, US-6 AS-1/AS-3, BDD "steer during redirect delivered once",
//     SC-003 (must hold under -race -count=3). TWO rows, per the lead's
//     instruction, one per interleaving:
//     row 1: the steer arrives first, while a redirect is pending
//     (stop landed, revival not yet run);
//     row 2: the redirect revives first, then the steer arrives while the
//     redirected turn runs.
//     Oracle (US-6 AS-1): the steer is queued and delivered in the
//     redirected turn, exactly one revival runs, the redirect instruction
//     is not lost, and the helper is not failed.
//   - Test 11 TestSteerDuringRedirect_NoInternalErrorText — FR-015, US-6
//     AS-2, BDD "no internal error text reaches the model": every
//     model-facing result and every parent-facing message in the race
//     carries neither "stale generation" nor "an execution is already
//     registered". May pass on release; it is the regression guard the
//     fix must keep green.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the two real halves of a delegate redirect
//     (StopSession's single-session stop; the resume half's revive with the
//     replacement instruction, reviveStoppedSession(asRedirect=true) — the
//     exact call RedirectSteeredSession's waiter makes) interleaved with a
//     real delegate steer through the wired delegate tool, which reaches
//     steerReviveStopped for a stopped helper and the ordinary steering
//     queue for a live one.
//   - Specification source (the only oracle — never the implementation):
//     the sections above. Expected values: "delivered once" = exactly one
//     transcript entry carries the steer text; "the redirect instruction is
//     not lost" = exactly one transcript entry carries it and the resume
//     half reports revived=true; "exactly one revival ran" = the lifecycle
//     generation never moves again after the redirect's own revival (its
//     shape — same-generation continuation or a minted G+1 — is release
//     detail, not the oracle); "not failed" = the final record is terminal
//     and not failed; FR-015's two forbidden phrases are quoted verbatim
//     from FR-015.
//   - Determinism (the BDD row's "deterministic hook, no sleeps"): the
//     race window is opened by driving the redirect's own two halves in a
//     fixed order with condition waits only (require.Eventually on the
//     lifecycle record and on provider arrivals) — no fixed sleeps, no
//     real waiter timing. The helper parks inside its model-provider calls
//     (the process edge), so "the redirected turn is live" is a fact, not
//     a race.
//   - Unit boundary: REAL — the real AgentLoop, SteerLauncher, delegate
//     tool (run/steer actions), StopSession, and the resume half's revive.
//     Fakes only at process edges: the parked model provider and the
//     memory provider pinned healthy under ruling 235.
//   - Release expectation labels: row 1 is RED on release f3b441f5 (the
//     steer's own revival consumes the stopped state, so the resume half
//     reports revived=false and the replacement instruction is lost);
//     row 2 may pass on release (a steer into a live turn queues and is
//     drained) — it pins the invariant under -race in the second
//     interleaving; test 11 may pass on release (its refusal surface is
//     authored text today). Passes are reported, not hidden.
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     a steer reviving a stopped helper again (row 1 catches it: two
//     revivals or a lost instruction); dropping the queued steer instead
//     of draining it (row 2 catches it); mapping the admission refusal
//     into model-facing text (test 11 catches it); marking the helper
//     failed on the race (both rows catch it).
//   - Known gaps: "exactly one revival ran" is observed through the
//     lifecycle generation counter, not an internal call count — a
//     revival that bumps the generation without dispatching is
//     indistinguishable from the single correct one here; the spec fixes
//     no distinct observable for it.

package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	sr2181Workspace = "ws-2181-steer-redirect"
	sr2181HelperID  = "sr2181-helper"
	sr2181SteerText = "focus on the retry path only"
	sr2181RedirText = "switch to the fallback sender and finish"
)

// FR-015 verbatim: no model-facing text may contain either phrase.
var sr2181ForbiddenTexts = []string{"stale generation", "an execution is already registered"}

// sr2181ParkedProvider parks the first `parks` turns that reach it (the
// helper's turn holds its state deterministically until the test releases
// it); later turns are answered at once. With ignoreCtx the park ignores
// the turn's cancellation, which is how the fence-in-flight row keeps the
// dying turn registered while the steer is refused.
type sr2181ParkedProvider struct {
	mu        sync.Mutex
	entered   int
	parks     int
	ignoreCtx bool
	signal    chan struct{}
	release   chan struct{}
	once      sync.Once
	requests  [][]providers.Message // every Chat call's input, in arrival order
}

func (p *sr2181ParkedProvider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.entered++
	p.requests = append(p.requests, append([]providers.Message(nil), msgs...))
	park := p.entered <= p.parks
	ignore := p.ignoreCtx
	p.mu.Unlock()
	p.signal <- struct{}{}
	if park {
		if ignore {
			<-p.release
		} else {
			select {
			case <-p.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &providers.LLMResponse{Content: "sr2181 turn done"}, nil
}

func (*sr2181ParkedProvider) GetDefaultModel() string { return "sr2181-parked" }

func (p *sr2181ParkedProvider) enteredCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entered
}

func (p *sr2181ParkedProvider) releaseAll() { p.once.Do(func() { close(p.release) }) }

// AllRequests returns a copy of every recorded Chat input, in arrival order.
func (p *sr2181ParkedProvider) AllRequests() [][]providers.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]providers.Message(nil), p.requests...)
}

func (p *sr2181ParkedProvider) awaitEntered2181(t *testing.T, n int, what string) {
	t.Helper()
	deadline := time.After(15 * time.Second) // deadlock bound, not an oracle
	for p.enteredCount() < n {
		select {
		case <-p.signal:
		case <-deadline:
			t.Fatalf("SETUP: only %d of %d parked turns reached the provider (%s)",
				p.enteredCount(), n, what)
		}
	}
}

// newSR2181Loop boots the genuine harness (real stores, genuine boot epoch,
// real SteerLauncher, shipped tool policies, on-disk delegation edge) with
// this file's own workspace and a parked loop provider.
func newSR2181Loop(t *testing.T, parks int, ignoreCtx bool) (*AgentLoop, *sr2181ParkedProvider, string) {
	t.Helper()
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
	// Ruling 235 (T-R1): pin the memory provider healthy for the whole row;
	// non-parallel test, restored by t.Cleanup.
	restoreMem := config.SetMemoryProviderForTest(
		func() (bool, bool) { return false, true },
		func() (uint64, bool) { return 1 << 30, true },
	)
	t.Cleanup(restoreMem)

	home := seedWorkspaceGraph(t, sr2181Workspace, true, []graphEdge{
		edge(testDefaultAgentID, sr2181HelperID, []string{"direct"}, nil),
	})

	provider := &sr2181ParkedProvider{
		parks:     parks,
		ignoreCtx: ignoreCtx,
		signal:    make(chan struct{}, 16),
		release:   make(chan struct{}),
	}
	// Teardown order (lead note on 047b5f84): the park release is registered
	// AFTER al.Close below (t.Cleanup is LIFO) — parked helper turns finish
	// before the loop's drain budgets run, and the temp folder is quiet when
	// it is removed.

	cfg := &config.Config{
		Performance: config.PerformanceConfig{MaxParallelAgents: 8},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: home, DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens: 4096, MaxToolIterations: 10,
			},
			List: []config.AgentConfig{
				{ID: testDefaultAgentID, Home: home},
				{ID: sr2181HelperID, Home: home},
			},
		},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: config.DefaultConfig().Sandbox.ToolPolicies},
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(al.Close)
	// Registered AFTER al.Close: LIFO makes the park release run first, so
	// parked helper turns finish before the loop drains (teardown-order fix).
	t.Cleanup(provider.releaseAll)
	installTestSessionLauncher(t, al)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)

	parentID := newTestSteeringSession(t, al, sr2181Workspace)
	return al, provider, parentID
}

// sr2181HelperSession is the delegated helper's own session id — lifecycle
// records, delegate actions and transcripts are keyed by SESSION id, never
// by agent id. Set by sr2181Launch; one helper per row, rows run serially.
var sr2181HelperSession string

// sr2181Launch runs the real delegate tool's run action once and returns
// when the helper is running and parked inside its first provider call.
func sr2181Launch(t *testing.T, al *AgentLoop, parentID string) {
	t.Helper()
	ctx := tools.WithTranscriptSessionID(context.Background(), parentID)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, "sr2181-launch")
	res := delegateToolFor(t, al).Execute(ctx, map[string]any{
		"action": "run", "agent_id": sr2181HelperID, "task": "do the helper part", "label": "sr2181",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "SETUP: delegate run refused: %s", res.ForLLM)
	var resp struct {
		State     string `json:"state"`
		SessionID string `json:"session_id"`
	}
	firstLine := strings.SplitN(res.ForLLM, "\n", 2)[0]
	require.NoError(t, json.Unmarshal([]byte(firstLine), &resp), "SETUP: decode helper JSON %q", firstLine)
	require.Equal(t, "running", resp.State, "SETUP: helper state = %q, want running", resp.State)
	require.NotEmpty(t, resp.SessionID, "SETUP: delegate run returned no session id")
	sr2181HelperSession = resp.SessionID
}

// sr2181Steer delivers a steer through the real wired delegate tool.
func sr2181Steer(t *testing.T, al *AgentLoop, parentID, text string) *tools.ToolResult {
	t.Helper()
	ctx := tools.WithTranscriptSessionID(context.Background(), parentID)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, "sr2181-steer")
	res := delegateToolFor(t, al).Execute(ctx, map[string]any{
		"action": "steer", "session_id": sr2181HelperSession, "text": text,
	})
	require.NotNil(t, res)
	return res
}

// sr2181StopHalf is the redirect's stop half, verbatim the call
// RedirectSteeredSession makes (stop_session.go::StopSession, this session
// only, channel "agent").
func sr2181StopHalf(t *testing.T, al *AgentLoop, parentID string) {
	t.Helper()
	by := steer.Principal{Kind: steer.PrincipalKindAgent, ID: parentID}
	stopRes, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sr2181HelperSession, By: by, Channel: "agent",
		HooksFor: func(string) CancelHooks { return CancelHooks{} },
	})
	require.NoError(t, err, "SETUP: the redirect's stop half failed: %v", err)
	require.NotEmpty(t, stopRes.Selected, "SETUP: the stop stamped nothing")
	require.Empty(t, stopRes.Report.Unreachable, "SETUP: the stop could not reach the helper")
}

// sr2181AwaitLanded waits (condition, not sleep) until the stop has LANDED:
// the record's state is LifecycleStopped with the fence cleared.
func sr2181AwaitLanded(t *testing.T, al *AgentLoop) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		if err != nil {
			return false
		}
		return rec.State == session.LifecycleStopped && rec.Stop == nil
	}, 15*time.Second, 20*time.Millisecond,
		"SETUP: the helper's stop never landed (state never reached LifecycleStopped with the fence cleared)")
}

// sr2181ResumeHalf is the redirect's resume half, verbatim the call the
// redirect waiter makes (steer_redirect.go::awaitStoppedAndRevive →
// reviveStoppedSession(..., asRedirect=true)).
func sr2181ResumeHalf(t *testing.T, al *AgentLoop, parentID, instruction string) (bool, error) {
	t.Helper()
	by := steer.Principal{Kind: steer.PrincipalKindAgent, ID: parentID}
	return al.reviveStoppedSession(context.Background(), sr2181HelperSession, by, instruction, true)
}

// sr2181CountEntries counts the helper's transcript entries carrying the
// exact text — the delivery count of an instruction (a steered instruction
// enters the turn's input exactly once as one entry).
func sr2181CountEntries(t *testing.T, al *AgentLoop, text string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sr2181HelperSession)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if strings.Contains(e.Content, text) {
			n++
		}
	}
	return n
}

// requireNoInternal2181 asserts FR-015 on a single model-facing text.
func requireNoInternal2181(t *testing.T, where, text string) {
	t.Helper()
	for _, forbidden := range sr2181ForbiddenTexts {
		require.NotContains(t, text, forbidden,
			"%s: model-facing text contains %q — FR-015 forbids internal error text in any "+
				"model-facing result: %s", where, forbidden, text)
	}
}

// requireParentClean2181 asserts FR-015 across the parent's transcript —
// the surface reportUndeliveredRedirect and every subagent error use.
func requireParentClean2181(t *testing.T, al *AgentLoop, parentID string) {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(parentID)
	require.NoError(t, err)
	for _, e := range entries {
		for _, forbidden := range sr2181ForbiddenTexts {
			require.NotContains(t, e.Content, forbidden,
				"parent transcript entry contains %q — FR-015 forbids internal error text in any "+
					"parent-facing message: %s", forbidden, e.Content)
		}
	}
}

// TestSteerDuringRedirect_DeliveredOnceNotFailed — spec §11 test 10
// (US-6 AS-1/AS-3, FR-014, FR-016, SC-003). Run under -race -count=3.
func TestSteerDuringRedirect_DeliveredOnceNotFailed(t *testing.T) {
	t.Run("row 1 steer arrives first while a redirect is pending", func(t *testing.T) {
		// Release expectation: RED on release f3b441f5 — the steer's own
		// revival consumes the stopped state, so the redirect's revival is
		// declined and the replacement instruction is lost.
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		sr2181StopHalf(t, al, parentID)
		sr2181AwaitLanded(t, al)

		// The steer arrives while the record is stopped and nothing else is
		// running: exactly US-6 AS-1's "revival pending". No turn await here
		// on purpose: the FIXED behaviour queues the steer without
		// dispatching anything (the redirected turn only exists after the
		// resume half below), while on release the steer's own revival
		// dispatches one — either way the assertions below decide.
		steerRes := sr2181Steer(t, al, parentID, sr2181SteerText)
		requireNoInternal2181(t, "steer result", steerRes.ForLLM)

		// The redirect's revival must still run and apply the instruction.
		revived, rerr := sr2181ResumeHalf(t, al, parentID, sr2181RedirText)
		require.NoError(t, rerr, "the redirect's revival errored during the race")
		require.True(t, revived,
			"the redirect's revival was declined (revived=false) — the steer consumed the stopped "+
				"state with its own revival and the redirect instruction is LOST; US-6 AS-1 / FR-014 "+
				"require the steer to be queued so the redirected turn still runs")

		// The generation the redirect's own revival left: whatever its shape
		// (same-generation continuation or a minted G+1), the queued steer
		// must add ZERO to it — a second revival is what US-6 AS-1 forbids.
		// (Release note: reviveWithExecution continues a LANDED stopped
		// record on the SAME generation, so postResumeGen == baseGen there;
		// the oracle deliberately does not pin that shape.)
		recAfterResume, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		postResumeGen := recAfterResume.Generation

		// Let the redirected turn finish (its park releases; the queued steer
		// drains into the same conversation afterwards).
		prov.releaseAll()
		require.Eventually(t, func() bool {
			rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return err == nil && rec.Terminal()
		}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the race")

		// FR-016: the race must not end the helper failed.
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		require.NotEqual(t, session.LifecycleFailed, rec.State,
			"the helper ended failed because of the race — FR-016 / US-6 AS-3 forbid it")

		// No second revival: the generation never moves after the redirect's
		// own revival.
		require.Equal(t, postResumeGen, rec.Generation,
			"the generation moved from %d to %d during the redirected turn — the queued steer must "+
				"be delivered without a second revival (US-6 AS-1)", postResumeGen, rec.Generation)

		// Delivered once, and the redirect instruction is not lost.
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181SteerText),
			"the steer text was delivered %d times — US-6 AS-1 / FR-014 require it delivered once",
			sr2181CountEntries(t, al, sr2181SteerText))
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181RedirText),
			"the redirect instruction appears %d times in the helper's transcript — it must be "+
				"delivered once (US-6 AS-1: the redirected turn runs with the replacement)",
			sr2181CountEntries(t, al, sr2181RedirText))

		requireParentClean2181(t, al, parentID)
	})

	t.Run("row 2 redirect revives first and then the steer arrives", func(t *testing.T) {
		// Release expectation: may pass on release (a steer into a live turn
		// queues and drains) — this row pins the invariant under -race in
		// the second interleaving; a pass is reported, not hidden.
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		sr2181StopHalf(t, al, parentID)
		sr2181AwaitLanded(t, al)

		// The redirect revives first: the redirected turn runs and parks.
		revived, rerr := sr2181ResumeHalf(t, al, parentID, sr2181RedirText)
		require.NoError(t, rerr, "SETUP: the redirect's revival errored")
		require.True(t, revived, "SETUP: the redirect's revival was declined before any steer — "+
			"the redirect half itself is broken")
		prov.awaitEntered2181(t, 2, "the redirected turn")

		// Now the steer arrives while the REDIRECTED turn is live: it must
		// queue into that turn's steering and be delivered there, without a
		// second revival.
		steerRes := sr2181Steer(t, al, parentID, sr2181SteerText)
		requireNoInternal2181(t, "steer result", steerRes.ForLLM)
		require.False(t, steerRes.IsError, "steering a live redirected turn refused: %s", steerRes.ForLLM)

		// The generation the redirect's revival left (same-generation
		// continuation on release, so it equals the pre-stop generation): the
		// steer into the live redirected turn must add ZERO to it — queueing
		// never revives (US-6 AS-1: no second revival).
		recAfterResume, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		postResumeGen := recAfterResume.Generation

		prov.releaseAll()
		require.Eventually(t, func() bool {
			rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return err == nil && rec.Terminal()
		}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the race")

		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		require.NotEqual(t, session.LifecycleFailed, rec.State,
			"the helper ended failed because of the race — FR-016 / US-6 AS-3 forbid it")
		require.Equal(t, postResumeGen, rec.Generation,
			"the generation moved from %d to %d — a steer into a LIVE redirected turn must queue, "+
				"never revive again (US-6 AS-1: no second revival)", postResumeGen, rec.Generation)
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181SteerText),
			"the steer text was delivered %d times — it must reach the redirected turn once",
			sr2181CountEntries(t, al, sr2181SteerText))
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181RedirText),
			"the redirect instruction appears %d times — it must not be lost or duplicated",
			sr2181CountEntries(t, al, sr2181RedirText))

		requireParentClean2181(t, al, parentID)
	})
	// Row 2b — the loss window the developer named (lead, 10 Dec): the steer
	// action has already observed the helper as STOPPED, THEN the redirect's
	// revival lands, and only then does the steer's own revive run — on a
	// record that is live again. US-6 AS-1 must hold here too: the steer is
	// queued into the redirected turn and delivered once, never lost, never
	// a second revival, never an internal error text.
	//
	// Determinism (no sleeps, no product change): the CA-sanctioned test
	// seam reviveBeforeReservationTestHook (steering.go, nil by default,
	// decisions/2026-12-04-ca-l4-test-seams.md) suspends the steer's revive
	// AFTER it observed the landed stopped record and BEFORE it appends the
	// instruction — inside the window. While it is parked there, the
	// redirect's own revival runs to completion and the redirected turn is
	// live; releasing the hook then resumes the steer's revive on the live
	// record. The interleaving is a fact, not a race.
	t.Run("row 2b steer saw the stop, the redirect revives first, the steer revives last", func(t *testing.T) {
		// Release expectation: RED — release's steer-revive path neither
		// queues into the now-live redirected turn nor re-delivers the text;
		// the developer expects the steer lost ("could not be revived").
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		sr2181StopHalf(t, al, parentID)
		sr2181AwaitLanded(t, al)

		entered := make(chan struct{})
		release := make(chan struct{})
		// The FIRST caller of the seam parks (the steer's revive — the test
		// waits for entered before starting the resume half, so the ordering
		// is guaranteed); every LATER caller (the redirect's revival) must
		// pass through at once. A sync.Once cannot express this: its second
		// caller blocks on the Once's own mutex until the first caller's
		// closure RETURNS (round 8f deadlocked exactly there — the resume
		// half's hook call hung for the full 45-minute budget). An atomic
		// CAS parks exactly one caller and lets the rest through.
		var parked int32
		prevHook := reviveBeforeReservationTestHook
		t.Cleanup(func() { reviveBeforeReservationTestHook = prevHook })
		reviveBeforeReservationTestHook = func(sessionID string) {
			if sessionID != sr2181HelperSession {
				return
			}
			if atomic.CompareAndSwapInt32(&parked, 0, 1) {
				close(entered)
				<-release
			}
		}

		// The steer runs on its own goroutine (the hook parks it mid-revive);
		// every require happens on the test goroutine after it returns.
		delegate := delegateToolFor(t, al)
		steerDone := make(chan struct{})
		var steerRes *tools.ToolResult
		go func() {
			defer close(steerDone)
			ctx := tools.WithTranscriptSessionID(context.Background(), parentID)
			ctx = tools.WithAgentID(ctx, testDefaultAgentID)
			ctx = tools.WithToolCallID(ctx, "sr2181-steer-2b")
			steerRes = delegate.Execute(ctx, map[string]any{
				"action": "steer", "session_id": sr2181HelperSession, "text": sr2181SteerText,
			})
		}()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the steer's revive never reached the reservation seam — the loss window did not open")
		}

		// Inside the window: the redirect's revival lands (same-generation
		// continuation) and dispatches the redirected turn, which parks.
		revived, rerr := sr2181ResumeHalf(t, al, parentID, sr2181RedirText)
		require.NoError(t, rerr, "the redirect's revival errored inside the window")
		require.True(t, revived,
			"SETUP: the redirect's revival was declined inside the window — the window fixture is broken")
		prov.awaitEntered2181(t, 2, "the redirected turn")

		// Resume the steer's revive: it now runs on a LIVE record.
		close(release)
		select {
		case <-steerDone:
		case <-time.After(20 * time.Second):
			t.Fatal("the steer's revive never returned after the window closed")
		}
		require.NotNil(t, steerRes, "the steer action returned no result")
		requireNoInternal2181(t, "steer result", steerRes.ForLLM)

		// No second revival: capture the generation the redirect's own
		// revival left BEFORE the turns finish — whatever the steer's revive
		// did inside the window, the generation must never move again.
		recAfterResume, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		postResumeGen := recAfterResume.Generation

		prov.releaseAll()
		require.Eventually(t, func() bool {
			rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return err == nil && rec.Terminal()
		}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the window")

		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		require.NotEqual(t, session.LifecycleFailed, rec.State,
			"the helper ended failed because of the window — FR-016 / US-6 AS-3 forbid it")

		require.Equal(t, postResumeGen, rec.Generation,
			"the generation moved from %d to %d after the window — the steer must not revive a "+
				"second time (US-6 AS-1)", postResumeGen, rec.Generation)

		// The steer is delivered exactly once into the redirected turn, and
		// the redirect instruction is not lost.
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181SteerText),
			"the steer text appears %d times in the helper's transcript — US-6 AS-1 requires it "+
				"delivered exactly once, never lost (the developer's named loss window)",
			sr2181CountEntries(t, al, sr2181SteerText))
		require.Equal(t, 1, sr2181CountEntries(t, al, sr2181RedirText),
			"the redirect instruction appears %d times — it must not be lost or duplicated",
			sr2181CountEntries(t, al, sr2181RedirText))

		requireParentClean2181(t, al, parentID)
	})
}

// TestSteerDuringRedirect_NoInternalErrorText — spec §11 test 11 (US-6 AS-2,
// FR-015): the same race forced into a refusal — every model-facing and
// parent-facing text carries neither forbidden phrase.
func TestSteerDuringRedirect_NoInternalErrorText(t *testing.T) {
	t.Run("steer refused while the stop fence is in flight", func(t *testing.T) {
		// Release expectation: may pass on release — today's refusal here is
		// the authored "is stopping" sentence; this row keeps FR-015 true on
		// this surface through the fix.
		al, prov, parentID := newSR2181Loop(t, 1 /* parks */, true /* ignoreCtx */)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		// Stamp the stop with the dying turn still registered (the park
		// ignores the cancellation): the fence is in flight.
		sr2181StopHalf(t, al, parentID)
		require.Eventually(t, func() bool {
			rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return err == nil && rec.Stop != nil && rec.Stop.Generation == rec.Generation &&
				!rec.Terminal() && rec.State != session.LifecycleStopped
		}, 10*time.Second, 20*time.Millisecond,
			"SETUP: no in-flight stop fence was stamped for the helper's current generation")

		// The race forced into a refusal: the steer cannot be queued into a
		// dying turn and must not revive it either.
		steerRes := sr2181Steer(t, al, parentID, sr2181SteerText)
		require.True(t, steerRes.IsError,
			"a steer into a session whose stop is in flight must be refused, got: %s", steerRes.ForLLM)
		requireNoInternal2181(t, "in-flight-fence steer refusal", steerRes.ForLLM)

		// Land the stop and finish the row cleanly.
		prov.releaseAll()
		sr2181AwaitLanded(t, al)
		requireParentClean2181(t, al, parentID)
	})
}
