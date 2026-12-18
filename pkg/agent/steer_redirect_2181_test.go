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
//
// REAIM (16 Dec 2026, lead order; release base moved to 5fc34298e): the
// committed rows drove the redirect's two halves by hand (sr2181StopHalf +
// sr2181ResumeHalf), which builds "stopped, NO redirect mark, redirect
// revive pending". In production that state is unreachable through the real
// redirect: RedirectSteeredSession (pkg/agent/steer_redirect.go:60) marks
// the session first (markRedirectStop, steer_redirect.go:83 →
// task_redirect_stop.go:75) BEFORE its stop (:96), and the mark ends only
// after the revive attempt (the waiter's endRedirectStop defer). The #1214
// fix decides on that mark; against a markless stopped record a steer is a
// plain stop-revive — correct, and the wrong branch for this test. Rows 1
// and 2 now enter through RedirectSteeredSession itself; row 2b keeps the
// fixture halves (its determinism needs the TEST to invoke the revival —
// the real waiter self-polls and would race the steer into the seam) and
// makes the mark explicitly, verbatim production's mark → stop → revive →
// end sequence. sr2181StopHalf stays markless: the #1231 rider reuses it for
// a plain person Stop, which carries no mark. The oracle is unchanged (the
// steer delivered once, not lost, not failed; FR-014/016, SC-003). REAIM
// oracle note (16 Dec, Grok CHECK): the old require.True(revived) in row 1
// was the fixture's proxy for delivery; its replacement is the RUN-LEVEL
// oracle (the helper's second provider call carries the replacement), NOT
// the transcript counts, which stay as the separate "delivered exactly
// once" fact (kept, binding Grok condition 1).
//
// V4 ORACLE (16 Dec, CA 11:40Z yes in principle; Grok CHECK-reaim-test10-v4
// binding conditions): the run-level oracle is the ORDER FORM — in the
// post-window call the replacement instruction is present, and a steer text
// in the same call comes AFTER it (firstRedir >= 0 && (firstSteer < 0 ||
// firstRedir < firstSteer)). Reason: the fixed behaviour delivers the queued
// steer INTO the redirected turn after the replacement (fix diagnostic:
// input [system, task, REDIR@2, STEER@3, scaffold]), so the previous
// last-message require.Contains picked the steer text and failed on correct
// behaviour; the replacement's POSITION, not the last message, is the
// run-level fact. MANDATORY companion (the CA): reportUndeliveredRedirect
// must never fire — requireParentClean2181 is nil-safe on e.SubagentMessage
// and rejects the steer_redirect.go:261 frame sentence ("Re-issue delegate
// redirect, or use delegate resume."), the deterministic release defect
// signal; rows 1 and 2b also assert it early (require.Never) so the release
// red is ON this check, independent of the input race's order.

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

// sr2181Seam installs the CA-sanctioned reviveBeforeReservationTestHook
// (steering.go, nil by default, decisions/2026-12-04-ca-l4-test-seams.md) so
// that the FIRST caller of the seam on sessionID parks until releaseBar
// closes; every later caller passes at once (an atomic CAS, not a sync.Once:
// Once.Do's second caller blocks on the Once's own mutex until the first
// caller's closure RETURNS — round 8f deadlocked exactly there). The hook is
// restored by cleanup; the returned restore func restores it early (the
// #1214-fixed steer never reaches the seam, so a later resume half must not
// park).
func sr2181Seam(t *testing.T, sessionID string) (parkEntered, releaseBar chan struct{}, restore func()) {
	t.Helper()
	parkEntered = make(chan struct{})
	releaseBar = make(chan struct{})
	var parked int32
	prevHook := reviveBeforeReservationTestHook
	t.Cleanup(func() { reviveBeforeReservationTestHook = prevHook })
	reviveBeforeReservationTestHook = func(sid string) {
		if sid != sessionID {
			return
		}
		if atomic.CompareAndSwapInt32(&parked, 0, 1) {
			close(parkEntered)
			<-releaseBar
		}
	}
	return parkEntered, releaseBar, func() { reviveBeforeReservationTestHook = prevHook }
}

// sr2181Redirect runs the REAL redirect entry, RedirectSteeredSession
// (steer_redirect.go:60 — markRedirectStop :83, StopSession :96, the waiter
// awaitStoppedAndRevive), on its own goroutine. done closes when the CALL
// returns — steer_redirect.go:137-142 starts the waiter in a goroutine and
// returns nil BEFORE the waiter finishes its revive attempt, so done does
// NOT mean the waiter finished, and a nil error on the call is the call's
// acceptance, not the revival's outcome (Grok CHECK, 16 Dec). The
// revival's outcome is observed downstream by condition waits
// (awaitEntered2181, then the run-level oracle), never by done alone.
// REAIM (16 Dec): the committed rows drove the two halves by hand, which
// builds "stopped, no redirect mark, redirect revive pending" — a state no
// live production redirect creates, because the mark always precedes the
// stop and ends only after the revive attempt.
func sr2181Redirect(t *testing.T, al *AgentLoop, parentID, instruction string) (chan struct{}, *error) {
	t.Helper()
	by := steer.Principal{Kind: steer.PrincipalKindAgent, ID: parentID}
	done := make(chan struct{})
	var rerr error
	go func() {
		defer close(done)
		rerr = al.RedirectSteeredSession(context.Background(), sr2181HelperSession, by, instruction)
	}()
	return done, &rerr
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

// sr2181UndeliveredRedirectFrame2181 reports whether the parent's transcript
// carries reportUndeliveredRedirect's subagent_message frame — the
// steer_redirect.go:261 sentence, matched by its unique tail "Re-issue
// delegate redirect" (stop_redirect_root.go:267's different "was not
// applied" sentence goes to the chat as an outbound message and does not
// match). Nil-safe by construction: the frame rides e.SubagentMessage.Text,
// not e.Content, which is why the Content scan below cannot see it (Grok
// CHECK finding, condition 2).
func sr2181UndeliveredRedirectFrame2181(t *testing.T, al *AgentLoop, parentID string) bool {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(parentID)
	require.NoError(t, err)
	for _, e := range entries {
		if e.SubagentMessage == nil || e.SubagentMessage.Text == nil {
			continue
		}
		if strings.Contains(*e.SubagentMessage.Text, "Re-issue delegate redirect") {
			return true
		}
	}
	return false
}

// requireParentClean2181 asserts FR-015 across the parent's transcript —
// the surface reportUndeliveredRedirect and every subagent error use — and
// the MANDATORY error-frame check (CA 11:40Z): reportUndeliveredRedirect
// (steer_redirect.go:255-263) must never have fired at the parent.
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
	require.False(t, sr2181UndeliveredRedirectFrame2181(t, al, parentID),
		"reportUndeliveredRedirect fired at the parent (steer_redirect.go:255-263): the redirect's "+
			"replacement instruction was NOT delivered — US-6 AS-1 requires the redirected turn to "+
			"run with the replacement, never an undelivered drop")
}

// TestSteerDuringRedirect_DeliveredOnceNotFailed — spec §11 test 10
// (US-6 AS-1/AS-3, FR-014, FR-016, SC-003). Run under -race -count=3.
func TestSteerDuringRedirect_DeliveredOnceNotFailed(t *testing.T) {
	t.Run("row 1 steer arrives first while a redirect is pending", func(t *testing.T) {
		// REAIM (16 Dec): the redirect enters through the REAL
		// RedirectSteeredSession (markRedirectStop → StopSession → the waiter
		// awaitStoppedAndRevive), not the fixture's hand-driven halves. The
		// committed row built "stopped, no redirect mark, redirect revive
		// pending" — a state no live production redirect creates: the mark
		// always precedes the stop (steer_redirect.go:83 before :96) and ends
		// only after the revive attempt (the waiter's endRedirectStop defer).
		// The CA seam parks the redirect's own WAITER mid-revive, which is
		// exactly the production pending window: mark held, record
		// LifecycleStopped, replacement not yet applied. The steer then fully
		// acts inside that window, and only then is the waiter released.
		// Release expectation: RED — the mark-blind steer
		// (delegate_followup.go:237-239 routes any LifecycleStopped record to
		// steerReviveStopped without consulting the mark) revives the helper
		// itself, so the waiter's revival declines and the replacement
		// instruction is LOST (reportUndeliveredRedirect tells the parent).
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		parkEntered, releaseBar, _ := sr2181Seam(t, sr2181HelperSession)
		redirDone, redirErr := sr2181Redirect(t, al, parentID, sr2181RedirText)
		select {
		case <-parkEntered:
		case <-time.After(15 * time.Second):
			t.Fatal("SETUP: the redirect's waiter never reached the reservation seam — " +
				"the pending window did not open")
		}

		// The steer arrives INSIDE the pending window (mark held, record
		// stopped, revival suspended before its reservation) and fully acts.
		// No turn await here on purpose: the FIXED behaviour queues the steer
		// without dispatching anything (the redirected turn only exists once
		// the waiter is released below), while on release the steer's own
		// revival dispatches one — either way the assertions below decide.
		steerRes := sr2181Steer(t, al, parentID, sr2181SteerText)
		requireNoInternal2181(t, "steer result", steerRes.ForLLM)

		// Release the waiter: its revival now runs on whatever the steer
		// left. done closes when the CALL returns — steer_redirect.go:137-142
		// returns before the waiter finishes — so the NoError below is the
		// call's acceptance, not the revival's outcome; the outcome is
		// observed by the condition waits that follow.
		close(releaseBar)
		select {
		case <-redirDone:
		case <-time.After(20 * time.Second):
			t.Fatal("SETUP: RedirectSteeredSession never returned (the call returns before its waiter finishes — steer_redirect.go:137-142; the revival's outcome is observed downstream)")
		}
		require.NoError(t, *redirErr, "SETUP: RedirectSteeredSession returned an error (the call's acceptance — the revival's outcome is observed by the run-level oracle below)")

		// THE RUN-LEVEL ORACLE (US-6 AS-1's operative clause): the redirected
		// turn must RUN WITH THE REPLACEMENT — the helper's next provider call
		// carries the replacement as its instruction. A transcript count alone
		// cannot see the release defect this row hunts: on release the
		// append-before-dispatch race still lands the redirect TEXT while the
		// redirect's own dispatch FAILS ("the replacement instruction could
		// not be delivered … stale generation: an execution is already
		// registered"; reportUndeliveredRedirect tells the parent to re-issue)
		// — the re-aim's first run passed on exactly that false ground. The
		// FIXED behaviour queues the steer, so the post-window call is the
		// redirected turn itself.
		prov.awaitEntered2181(t, 2, "the post-window turn")

		// THE MANDATORY ERROR-FRAME CHECK (CA 11:40Z; Grok v4 condition 2),
		// asserted EARLY so the release red lands ON this check and cannot
		// depend on the input race's order: on release the waiter's revive
		// declines ("an execution is already registered") and the frame lands
		// within the waiter's first polls (redirectPollInterval = 200ms,
		// steer_redirect.go:38); on the fixed behaviour both deliveries
		// succeed and no frame ever exists. The 3 s window is 15 polls —
		// generous for the waiter to have finished, fast (ms) to fail.
		require.Never(t, func() bool {
			return sr2181UndeliveredRedirectFrame2181(t, al, parentID)
		}, 3*time.Second, 20*time.Millisecond,
			"reportUndeliveredRedirect fired: the redirect's replacement was not delivered to the "+
				"redirected turn (steer_redirect.go:255-263) — US-6 AS-1; the CA's mandatory check")

		// THE RUN-LEVEL ORACLE (US-6 AS-1's operative clause), v4 ORDER FORM:
		// the replacement instruction is present in the post-window call and
		// a steer text in the same call comes AFTER it. The fixed behaviour
		// delivers replacement-then-queued-steer into the redirected turn
		// (diagnostic: [system, task, REDIR@2, STEER@3, scaffold]); release's
		// race-append carries both in a race-dependent order into the
		// steer-revived turn ([.., STEER@2, REDIR@3, ..] and variants), where
		// the redirect's own dispatch FAILED (reportUndeliveredRedirect —
		// caught by the mandatory check above). The old last-message
		// require.Contains failed on the FIX (it picked the steer text) and
		// is what v4 replaces; the steer may also legitimately arrive only in
		// a later call (firstSteer stays -1, the predicate holds).
		postWindowReq := prov.AllRequests()[1]
		firstRedir, firstSteer := -1, -1
		for i, m := range postWindowReq {
			if m.Role != "user" || strings.HasPrefix(m.Content, "## Current Time") {
				continue
			}
			if firstRedir < 0 && strings.Contains(m.Content, sr2181RedirText) {
				firstRedir = i
			}
			if firstSteer < 0 && strings.Contains(m.Content, sr2181SteerText) {
				firstSteer = i
			}
		}
		require.True(t, firstRedir >= 0 && (firstSteer < 0 || firstRedir < firstSteer),
			"the post-window call must carry the replacement instruction, and a steer text in the "+
				"same call must come AFTER it (got firstRedir=%d, firstSteer=%d, input %v) — the "+
				"replacement is the redirected turn's framing instruction (US-6 AS-1); a "+
				"steer-before-replacement order is the release race's steer-revived turn, not the "+
				"redirected one", firstRedir, firstSteer, postWindowReq)

		// The generation after the redirect's revival settled: whatever its
		// shape (same-generation continuation or a minted G+1), nothing may
		// move it afterwards — a second revival is what US-6 AS-1 forbids.
		// (Release note: reviveWithExecution continues a LANDED stopped
		// record on the SAME generation, and the waiter's decline moves
		// nothing, so postRevivalGen == the pre-stop generation there; the
		// oracle deliberately does not pin that shape.)
		recAfterRevival, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		postRevivalGen := recAfterRevival.Generation

		// Let the redirected (or steer-revived) turn finish; on the FIXED
		// behaviour the queued steer drains into the redirected turn
		// afterwards.
		prov.releaseAll()
		require.Eventually(t, func() bool {
			rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return loadErr == nil && rec.Terminal()
		}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the race")

		// FR-016: the race must not end the helper failed.
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		require.NotEqual(t, session.LifecycleFailed, rec.State,
			"the helper ended failed because of the race — FR-016 / US-6 AS-3 forbid it")

		// No second revival: the generation never moves after the redirect's
		// own revival.
		require.Equal(t, postRevivalGen, rec.Generation,
			"the generation moved from %d to %d during the redirected turn — the queued steer must "+
				"be delivered without a second revival (US-6 AS-1)", postRevivalGen, rec.Generation)

		// Delivered once, and the redirect instruction is not lost. (The old
		// require.True(revived) was the fixture's PROXY for delivery; its
		// replacement is the RUN-LEVEL oracle above — the second provider
		// call carrying the replacement. These transcript counts are NOT
		// that oracle: on release they false-passed while the redirect's
		// delivery failed (reaim1, the append-before-dispatch race). They
		// pin the separate "delivered exactly once, never duplicated" fact,
		// US-6 AS-1 / FR-014.)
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
		// REAIM (16 Dec): the redirect is the REAL RedirectSteeredSession run
		// to completion (mark → stop → waiter's revival → the mark ends in
		// the waiter's defer, exactly as production). Release expectation:
		// may pass on release (a steer into a live turn queues and drains) —
		// this row pins the invariant under -race in the second interleaving;
		// a pass is reported, not hidden.
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		// The redirect runs its full production sequence; the redirected turn
		// dispatches and parks.
		redirDone, redirErr := sr2181Redirect(t, al, parentID, sr2181RedirText)
		prov.awaitEntered2181(t, 2, "the redirected turn")
		select {
		case <-redirDone:
		case <-time.After(20 * time.Second):
			t.Fatal("SETUP: RedirectSteeredSession never returned")
		}
		require.NoError(t, *redirErr, "SETUP: RedirectSteeredSession returned an error")

		// Now the steer arrives while the REDIRECTED turn is live (and the
		// mark has ended in the waiter's defer, exactly as production): it
		// must queue into that turn's steering and be delivered there,
		// without a second revival.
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
			rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return loadErr == nil && rec.Terminal()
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
	// REAIM (16 Dec): the redirect's mark now precedes the stop (the real
	// markRedirectStop call, verbatim RedirectSteeredSession steer_redirect.go
	// :83 → :96, and endRedirectStop after the revive attempt, verbatim the
	// waiter's defer) — the committed row built the markless shape, which no
	// live production redirect creates. This row keeps the fixture halves
	// (not the real RedirectSteeredSession) because its determinism needs the
	// TEST to invoke the revival — the real waiter self-polls and would race
	// the steer into the seam.
	//
	// Determinism (no sleeps, no product change): the CA-sanctioned test
	// seam reviveBeforeReservationTestHook (steering.go, nil by default,
	// decisions/2026-12-04-ca-l4-test-seams.md) suspends the steer's revive
	// AFTER it observed the landed stopped record and BEFORE it appends the
	// instruction — inside the window. While it is parked there, the
	// redirect's own revival runs to completion and the redirected turn is
	// live; releasing the hook then resumes the steer's revive on the live
	// record. On the #1214-FIXED behaviour the steer never reaches the seam
	// at all — it sees the mark and queues — so the wait accepts either
	// shape: the steer parked in the seam (release), or the steer returned
	// (queued; fix). Both shapes then run the SAME assertions below.
	t.Run("row 2b steer saw the stop, the redirect revives first, the steer revives last", func(t *testing.T) {
		// Release expectation: PASS pin (round 8g) — release's steer-revive
		// path delivers the steer into the now-live redirected turn once;
		// fixed expectation: the steer queues at the mark and drains into the
		// redirected turn (same assertions).
		al, prov, parentID := newSR2181Loop(t, 2 /* parks */, false)
		sr2181Launch(t, al, parentID)
		prov.awaitEntered2181(t, 1, "the helper's first turn")

		// The redirect's mark, verbatim RedirectSteeredSession (:83) — a
		// plain person Stop carries NO mark (sr2181StopHalf stays markless;
		// the #1231 rider reuses it for exactly that), so the mark is made
		// here, in the row, before the stop half.
		markID := al.taskExecutor.markRedirectStop(sr2181HelperSession)
		require.NotZero(t, markID, "SETUP: markRedirectStop marked nothing")
		sr2181StopHalf(t, al, parentID)
		sr2181AwaitLanded(t, al)

		// The FIRST caller of the seam parks; every later caller passes at
		// once (atomic CAS — a sync.Once cannot express this: its second
		// caller blocks on the Once's own mutex until the first caller's
		// closure RETURNS; round 8f deadlocked exactly there).
		entered, release, clearSeam := sr2181Seam(t, sr2181HelperSession)

		// The steer runs on its own goroutine (on release the hook parks it
		// mid-revive); every require happens on the test goroutine after it
		// returns.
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
		// Either the steer parked in the seam (release: it entered the revive
		// path) or it already returned (fixed: it saw the mark and queued,
		// never entering the revive path). Bounded, not an oracle.
		var steerParked bool
		select {
		case <-entered:
			steerParked = true
		case <-steerDone:
			steerParked = false
		case <-time.After(15 * time.Second):
			t.Fatal("the steer neither reached the reservation seam nor returned — the window is broken")
		}
		if !steerParked {
			// Fixed behaviour: the queued steer never reaches the seam, so
			// the resume half below (the first seam caller) must not park.
			clearSeam()
		}

		// Inside the window: the redirect's revival lands (same-generation
		// continuation) and dispatches the redirected turn, which parks. The
		// record still reads stopped here in BOTH shapes (release: the steer
		// is parked BEFORE its reservation; fixed: the steer queued without
		// reviving) — so the revival must succeed.
		revived, rerr := sr2181ResumeHalf(t, al, parentID, sr2181RedirText)
		require.NoError(t, rerr, "the redirect's revival errored inside the window")
		require.True(t, revived,
			"SETUP: the redirect's revival was declined inside the window — the window fixture is broken")
		prov.awaitEntered2181(t, 2, "the redirected turn")

		// THE MANDATORY ERROR-FRAME CHECK (CA 11:40Z; Grok v4 condition 2),
		// same early form as row 1: the redirect's revival succeeds inside the
		// window in BOTH shapes (release: the steer is parked before its
		// reservation; fixed: the steer queued without reviving), so no frame
		// may ever exist here either.
		require.Never(t, func() bool {
			return sr2181UndeliveredRedirectFrame2181(t, al, parentID)
		}, 3*time.Second, 20*time.Millisecond,
			"reportUndeliveredRedirect fired: the redirect's replacement was not delivered to the "+
				"redirected turn (steer_redirect.go:255-263) — US-6 AS-1; the CA's mandatory check")

		// The redirected turn runs WITH THE REPLACEMENT (US-6 AS-1), not
		// merely the text in the transcript — v4 ORDER FORM, same as row 1:
		// the replacement present, a steer text in the same call after it.
		// Row 2b's steer may legitimately drain into a LATER call (release:
		// it queues into the live redirected turn after this call is composed)
		// — firstSteer stays -1 there and the predicate holds; the steer's
		// delivery is pinned by the once-count below.
		redirReq := prov.AllRequests()[1]
		firstRedir, firstSteer := -1, -1
		for i, m := range redirReq {
			if m.Role != "user" || strings.HasPrefix(m.Content, "## Current Time") {
				continue
			}
			if firstRedir < 0 && strings.Contains(m.Content, sr2181RedirText) {
				firstRedir = i
			}
			if firstSteer < 0 && strings.Contains(m.Content, sr2181SteerText) {
				firstSteer = i
			}
		}
		require.True(t, firstRedir >= 0 && (firstSteer < 0 || firstRedir < firstSteer),
			"the redirected turn's provider call must carry the replacement instruction, and a "+
				"steer text in the same call must come after it (got firstRedir=%d, firstSteer=%d) "+
				"— US-6 AS-1", firstRedir, firstSteer)

		if steerParked {
			// Resume the steer's revive: it now runs on a LIVE record.
			close(release)
			select {
			case <-steerDone:
			case <-time.After(20 * time.Second):
				t.Fatal("the steer's revive never returned after the window closed")
			}
		}
		// Otherwise (fixed behaviour): the steer returned its queued result
		// above; it must drain into the redirected turn (asserted below).
		require.NotNil(t, steerRes, "the steer action returned no result")
		requireNoInternal2181(t, "steer result", steerRes.ForLLM)

		// The waiter's defer, verbatim production: the mark ends after the
		// revive attempt (RedirectSteeredSession's waiter defer /
		// task_redirect_stop.go endRedirectStop).
		al.taskExecutor.endRedirectStop(sr2181HelperSession, markID)

		// No second revival: capture the generation the redirect's own
		// revival left BEFORE the turns finish — whatever the steer's revive
		// did inside the window, the generation must never move again.
		recAfterResume, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		require.NoError(t, err)
		postResumeGen := recAfterResume.Generation

		prov.releaseAll()
		require.Eventually(t, func() bool {
			rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
			return loadErr == nil && rec.Terminal()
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

// TestSteerDuringInFlightRedirectStop_DeliveredOnceToRedirectedTurnNeverDyingTurn
// — spec §11 test 10's EARLIER window, the one Grok's product check left OPEN
// (CHECK-2181-fix2-product-grok.md, "H-5"): the steer arrives while the
// redirect's stop is IN FLIGHT — the redirect's own mark is held
// (AgentLoop.RedirectPending true), the stop fence is stamped for the current
// generation, and the record is STILL LifecycleRunning — not after the stop
// has landed (the committed row 1 window). FR-014 (spec L575): "A steer to a
// helper mid-redirect MUST be delivered once to the redirected turn without a
// second revival." CA pins (14:53Z, #cross-team 1583133421511905301):
// (1) the steer text appears exactly once and ONLY in the redirected turn,
// never in the dying turn; (2) no second run or revival afterwards.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the real delegate steer action racing a real
//     RedirectSteeredSession inside the in-flight-stop window, then the
//     redirect landing (stop → waiter's revive with the replacement → the
//     redirected turn) on the REAL agent loop — no mocked drain, no fixture
//     halves: the committed row 2b keeps its halves for seam determinism,
//     this row needs none.
//   - Specification source (the only oracle — never the implementation):
//     FR-014 as quoted above, US-6 AS-1/AS-3, FR-015, FR-016, SC-003, plus
//     the CA's two pins. Expected values: "accepted" = the delegate steer
//     action returns a non-error result inside the window; "delivered once,
//     only in the redirected turn" = the first provider request carrying the
//     replacement instruction is the boundary of the redirected turn — NO
//     request before it carries the steer text (the dying turn must never
//     consume it), and the steer text MUST appear in at least one request at
//     or after that boundary (delivered, never abandoned or dropped — the
//     abandoned shape also writes exactly one transcript entry containing
//     the text, which is why the transcript count alone is not a delivery
//     oracle), with any steer text in or after that boundary coming after
//     the replacement (the committed v4 order form, extended across
//     requests); "exactly once" is counted at the MODEL EDGE (F1): the
//     steer text appears exactly once across EVERY message of EVERY
//     provider request and zero times in the dying turn's requests; the
//     helper's transcript carries the steer text exactly once and the
//     replacement exactly once; "no second revival" = the dying turn's
//     provider-call count frozen AT THE STOP (F2, == 1 there) and the
//     helper's total provider calls bounded 2..3, plus the lifecycle
//     generation and entry counter frozen after the redirected turn
//     settles (the spec fixes no distinct internal observable for a
//     revival count — the committed precedent's known-gaps note applies
//     here too).
//   - Determinism (no sleeps): the window is held OPEN mechanically — the
//     dying turn parks inside its provider call with the park IGNORING the
//     stop's cancellation (the same shape the committed FR-015 row uses),
//     so the record stays LifecycleRunning under the stamped fence until
//     the test releases it. The steer fully acts inside that verified
//     window; the redirect then lands by condition waits only.
//   - Unit boundary: REAL — the real AgentLoop, RedirectSteeredSession
//     (mark → StopSession → the waiter), the wired delegate tool's steer
//     action, the steering queue, and the drain. Fakes only at the process
//     edge: the parked model provider and the memory provider pinned
//     healthy under ruling 235.
//   - Release/fix expectations: on the pre-fix product (c744c5451) RED —
//     the delegate steer action refuses an in-flight-fence session outright,
//     so the steer is never delivered to the redirected turn (FR-014
//     violated; the RED lands on the acceptance assert). On the fix
//     (cab11be2a) the CA's pins decide: if the dying turn's post-turn drain
//     consumes the queued steer (the steeredDrainRecord concern Grok
//     marked OPEN), this row stays RED on the fix — a product gap, reported
//     plainly, the test NOT adjusted; if green, ONE mutant that lets the
//     dying turn drain the steer must kill this row (CHECK scope, lead
//     14:50Z / CA 14:53Z).
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     refusing the steer again (the redirect-pending exception removed —
//     acceptance assert + transcript count 0); letting the dying turn's
//     drain take the queued steer (steer text in a pre-replacement request);
//     the drain dequeuing and then ABANDONING the queued steer (the
//     non-vacuous delivery assert: no provider request ever carries the
//     text — mutant-verified this session, mut3); appending the steer TWICE
//     to the provider messages (the Sonnet checker's M-DUP — killed by the
//     F1 exactly-once model-edge count); a post-finish revival or second
//     run (generation/entry-count movement after the settled observation +
//     the F2 total bound of 2..3 provider calls and final ≤ start+1,
//     frozen from the stop); losing
//     the replacement (reportUndeliveredRedirect's frame —
//     requireParentClean2181).
//   - Known gaps: a same-generation continuation is not distinguished from
//     a minted G+1 for the redirect's own revival (release detail, not the
//     oracle); a steer delivered in a drain continuation call AFTER the
//     redirected turn's first call counts as delivered to the redirected
//     turn (the committed precedent's rule).
func TestSteerDuringInFlightRedirectStop_DeliveredOnceToRedirectedTurnNeverDyingTurn(t *testing.T) {
	al, prov, parentID := newSR2181Loop(t, 2 /* parks */, true /* ignoreCtx: the dying turn stays registered while parked, so the fence is genuinely in flight */)
	sr2181Launch(t, al, parentID)
	prov.awaitEntered2181(t, 1, "the helper's dying turn")
	// F2's generation anchor (lead 21:24Z brief change): the helper's START
	// generation, read once the dying turn is parked on its provider call —
	// before any redirect activity, so the final-generation bound is
	// final ≤ start+1 against the launch generation.
	recStart, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
	require.NoError(t, err)
	startGen := recStart.Generation

	// The REAL redirect entry on its own goroutine: markRedirectStop →
	// StopSession stamps the fence → the waiter polls. The call returns
	// before the waiter finishes (steer_redirect.go:137-142); done is the
	// call's acceptance, never the revival's outcome.
	redirDone, redirErr := sr2181Redirect(t, al, parentID, sr2181RedirText)

	// GROK'S WINDOW, verified before the steer acts: the redirect's mark is
	// held (RedirectPending), the stop fence is stamped for the CURRENT
	// generation, and the record is STILL LifecycleRunning — the dying turn
	// has not stopped. Nothing lands the stop while the park ignores its
	// cancellation, so once true this stays true until releaseAll.
	require.Eventually(t, func() bool {
		if !al.RedirectPending(sr2181HelperSession) {
			return false
		}
		rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return loadErr == nil && rec.Stop != nil && rec.Stop.Generation == rec.Generation &&
			rec.State == session.LifecycleRunning && !rec.Terminal()
	}, 10*time.Second, 20*time.Millisecond,
		"SETUP: the redirect's in-flight window never opened (mark held + fence stamped + record still running)")

	// The steer arrives INSIDE the window, through the real wired delegate
	// tool. FR-014: it must be accepted and queued for the redirected turn —
	// never refused, never left undelivered.
	steerRes := sr2181Steer(t, al, parentID, sr2181SteerText)
	requireNoInternal2181(t, "steer result", steerRes.ForLLM)
	require.False(t, steerRes.IsError,
		"FR-014: a steer accepted while the redirect's stop is in flight must be queued for the "+
			"redirected turn, never refused: %s", steerRes.ForLLM)

	// Land the redirect: the dying turn returns, the stop lands, the waiter
	// revives with the replacement, the redirected turn runs — and the
	// queued steer must reach THAT turn and nowhere else.
	prov.releaseAll()
	// F2 (Sonnet CHECK-2181-h5-sonnet.md, lead 20:52Z): the dying turn's
	// provider-call count freezes AT THE STOP — the moment the redirect's
	// stop has landed on the record (fence cleared, LifecycleStopped) or the
	// helper went terminal — NOT only at the settled observation. Everything
	// the count does from here is the redirected turn's, and the total is
	// bounded at the end.
	require.Eventually(t, func() bool {
		rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		if loadErr != nil {
			return false
		}
		return (rec.State == session.LifecycleStopped && rec.Stop == nil) || rec.Terminal()
	}, 30*time.Second, 20*time.Millisecond,
		"SETUP: the redirect's stop never landed on the helper (neither LifecycleStopped with the fence cleared nor terminal)")
	dyingCallsAtStop := prov.enteredCount()
	require.Equal(t, 1, dyingCallsAtStop,
		"the dying turn must have made exactly one provider call before the redirect's stop landed — "+
			"more would mean it consumed steering or ran again inside the in-flight window")
	select {
	case <-redirDone:
	case <-time.After(30 * time.Second):
		t.Fatal("SETUP: RedirectSteeredSession never returned")
	}
	require.NoError(t, *redirErr,
		"SETUP: RedirectSteeredSession returned an error (the call's acceptance — the revival's outcome is observed by the run-level oracle below)")

	require.Eventually(t, func() bool {
		rec, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return loadErr == nil && rec.Terminal()
	}, 30*time.Second, 20*time.Millisecond,
		"the helper never reached a terminal state after the in-flight-window race")
	rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
	require.NoError(t, err)
	require.NotEqual(t, session.LifecycleFailed, rec.State,
		"the helper ended failed because of the race — FR-016 / US-6 AS-3 forbid it")

	// THE RUN-LEVEL ORACLE (CA pin 1), across every provider call in
	// arrival order. The first request carrying the replacement instruction
	// is the redirected turn's boundary: the replacement only enters the
	// input after ReviveStoppedSession appends it, which happens only after
	// the stop has landed — so every request BEFORE it belongs to the dying
	// turn, and none of them may carry the steer text.
	requests := prov.AllRequests()
	firstRedirReq, firstRedirMsg := -1, -1
	firstSteerReq, firstSteerMsg := -1, -1
	steerBeforeRedirect := false
	for ri, req := range requests {
		for mi, m := range req {
			if m.Role != "user" || strings.HasPrefix(m.Content, "## Current Time") {
				continue
			}
			if firstRedirReq < 0 && strings.Contains(m.Content, sr2181RedirText) {
				firstRedirReq, firstRedirMsg = ri, mi
			}
			if strings.Contains(m.Content, sr2181SteerText) {
				if firstSteerReq < 0 {
					firstSteerReq, firstSteerMsg = ri, mi
				}
				if firstRedirReq < 0 || ri < firstRedirReq {
					steerBeforeRedirect = true
				}
			}
		}
	}
	require.True(t, firstRedirReq >= 0,
		"the redirected turn never ran with the replacement instruction — the replacement was "+
			"lost across %d provider calls (US-6 AS-1)", len(requests))
	require.False(t, steerBeforeRedirect,
		"CA pin 1: the steer text reached a provider call BEFORE the redirected turn's first call "+
			"(first steer at request %d, first replacement at request %d) — the dying turn consumed "+
			"the queued steer, which FR-014 forbids: it must be delivered once to the REDIRECTED "+
			"turn, never to the dying one", firstSteerReq, firstRedirReq)
	// DELIVERY IS NOT VACUOUS (mutant-verified, this session's mut3): the
	// steer MUST reach the model edge of the redirected turn — a request at
	// or after the replacement boundary must carry it. Without this assert a
	// steer dequeued and ABANDONED by the dying turn's drain still passes:
	// the abandonment notice also writes exactly one transcript entry
	// containing the text (so the count below stays 1) while no provider
	// request ever sees it — delivered nowhere, which FR-014 forbids the
	// same as a loss.
	require.True(t, firstSteerReq >= 0,
		"the steer text never reached any turn's model edge (no provider request carries it, "+
			"firstSteerReq=%d) — FR-014 requires it DELIVERED once to the redirected turn: a queued "+
			"steer the dying turn's drain abandons (or any silent drop) is the same violation as a "+
			"lost one", firstSteerReq)
	if firstSteerReq >= 0 {
		require.True(t, firstSteerReq > firstRedirReq ||
			(firstSteerReq == firstRedirReq && firstSteerMsg > firstRedirMsg),
			"the steer text (request %d, message %d) must come after the replacement instruction "+
				"(request %d, message %d) in the redirected turn's input — the replacement is the "+
				"redirected turn's framing instruction (US-6 AS-1, the committed v4 order form)",
			firstSteerReq, firstSteerMsg, firstRedirReq, firstRedirMsg)
	}

	// F1 (Sonnet CHECK-2181-h5-sonnet.md, lead 20:52Z): "delivered exactly
	// once" at the MODEL EDGE — the steer text appears EXACTLY ONCE across
	// every message of every provider request the model sees (not only in
	// the first request that carries it), and ZERO times in any request of
	// the dying turn. Counted WITHOUT the role/time-scaffold filter: delivery
	// under another role must not be invisible (checker F3). This kills the
	// checker's M-DUP double-delivery mutant, which appends the steer twice
	// to the provider messages and keeps the transcript at one entry.
	steerOccurrencesAll := 0
	steerOccurrencesDying := 0
	for ri, req := range requests {
		for _, m := range req {
			n := strings.Count(m.Content, sr2181SteerText)
			steerOccurrencesAll += n
			if firstRedirReq >= 0 && ri < firstRedirReq {
				steerOccurrencesDying += n
			}
		}
	}
	require.Equal(t, 1, steerOccurrencesAll,
		"the steer text appears %d times across every message of every provider request the model "+
			"sees — FR-014 requires it delivered to the redirected turn EXACTLY ONCE at the model "+
			"edge; twice is the double-delivery shape (the transcript can still show one entry)",
		steerOccurrencesAll)
	require.Equal(t, 0, steerOccurrencesDying,
		"the steer text appears %d times in the dying turn's provider requests (every request "+
			"before the first replacement-carrying one) — FR-014 forbids the dying turn consuming "+
			"it at all", steerOccurrencesDying)

	// Delivered exactly once, and the replacement is not lost (the committed
	// transcript counts, kept binding).
	require.Equal(t, 1, sr2181CountEntries(t, al, sr2181SteerText),
		"the steer text was delivered %d times — US-6 AS-1 / FR-014 require it delivered once, "+
			"never duplicated and never dropped", sr2181CountEntries(t, al, sr2181SteerText))
	require.Equal(t, 1, sr2181CountEntries(t, al, sr2181RedirText),
		"the replacement instruction appears %d times — it must not be lost or duplicated",
		sr2181CountEntries(t, al, sr2181RedirText))

	// CA pin 2: no second run or revival afterwards. Everything has settled
	// (terminal above); from this observation nothing may move the
	// generation or start another provider call — the post-finish
	// ReviveStoppedSession path (steer_completion.go) would show up exactly
	// here.
	settledGen := rec.Generation
	settledEntered := prov.enteredCount()
	require.Never(t, func() bool {
		cur, loadErr := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return loadErr != nil || cur.Generation != settledGen || prov.enteredCount() != settledEntered
	}, 3*time.Second, 50*time.Millisecond,
		"CA pin 2: after the redirected turn settled the generation moved from %d or another "+
			"provider call started (entered %d before) — a second revival or second run is what "+
			"FR-014 forbids", settledGen, settledEntered)

	// F2 total bound (Sonnet CHECK-2181-h5-r2-sonnet.md; lead 21:24Z brief
	// change, R9): the pins (FR-014, CA 14:53Z) fix no call count, and the
	// drain-continuation shape — the queued steer delivered in a second
	// redirected-turn call — is a legitimate release variant this fixture's
	// known-gaps note already names, so the previous "exactly 2" over-pinned
	// today's product. The SPEC bound instead: the helper's total provider
	// calls are 2 or 3 — exactly one dying call (frozen above at the stop)
	// plus one redirected-turn call (its initial steering poll delivering
	// replacement and steer) or a second one carrying the steer as a drain
	// continuation. More than 3 is a second run or revival (FR-014); fewer
	// than 2 means the steer never reached the model edge. And the final
	// generation is at most start+1: the redirect's own revival may continue
	// the start generation or mint exactly one more — any further movement
	// is a revival.
	totalCalls := prov.enteredCount()
	require.GreaterOrEqual(t, totalCalls, 2,
		"the helper made %d provider calls in total — fewer than the spec bound of 2 means the "+
			"steer never reached the model edge", totalCalls)
	require.LessOrEqual(t, totalCalls, 3,
		"the helper made %d provider calls in total — the spec bound allows at most 3 "+
			"(exactly 1 dying + the redirected turn's one or two calls); more is a second "+
			"run/revival, which FR-014 forbids", totalCalls)
	require.LessOrEqual(t, rec.Generation, startGen+1,
		"the helper's final generation is %d with start %d — more than start+1 means a second "+
			"revival minted a further generation, which FR-014 forbids", rec.Generation, startGen)

	requireParentClean2181(t, al, parentID)
}
