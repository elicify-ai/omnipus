package gateway

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2181 F-O1D-1 (UAT O1D, CA ruling #cross-team 1583374550576664587): while
// an approval card in a task run's helper tree waits for the person, the
// parent starts NO new goal turns — no tries spent, zero model calls — and
// the run stays live. Approving lets the helper's call run and the run end.
//
// The O1D shape: the parent delegates a helper, the helper's Ask call raises
// the card, and the parent keeps ending its turns with "still waiting" and no
// claim. Before the fix each such turn spent one goal try; with the fake
// model a try takes milliseconds, so the 20 tries ran out at once and the
// executor restarted the run (a new run session).

// holdHoldTime is far longer than 20 tries' worth of turns with this fake
// model (each try is one immediate model call).
const holdHoldTime = 3 * time.Second

const holdStillWaiting = "Still waiting for the helper's approval; nothing to claim yet."

type holdRootProvider struct {
	mu       sync.Mutex
	calls    int
	pending  func() bool
	observed <-chan struct{}
}

func (p *holdRootProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *holdRootProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	still := &providers.LLMResponse{Content: holdStillWaiting}
	claim := &providers.LLMResponse{ToolCalls: []providers.ToolCall{l11263Claim()}}
	switch n {
	case 1:
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{l11263Delegate(l11263Leaf)}}, nil
	case 2:
		// The parent's second turn ends only once the helper's card waits:
		// from here on every turn the parent ends is a "still waiting" turn.
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !p.pending() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return still, nil
	}
	select {
	case <-p.observed:
		return claim, nil
	default:
	}
	if p.pending() {
		return still, nil
	}
	select {
	case <-p.observed:
		return claim, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *holdRootProvider) GetDefaultModel() string { return "test-model" }

func l11263ModelCalls(p *l11263Provider) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next
}

// holdGoalTriesUsed is the task goal's spent-try counter (the goal record's
// Round, which every spent goal try advances).
func holdGoalTriesUsed(t *testing.T, h *l11263Harness, taskID string) int {
	t.Helper()
	g, err := tools.GoalStoreForTasks(h.api.taskStore).GetByOwner(gen.GoalOwnerKindTask, taskID)
	require.NoError(t, err)
	return g.Round
}

func TestTaskRunApprovalHold2181_WaitingHelperCardSpendsNoTries(t *testing.T) {
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Leaf: leaf})
	root := &holdRootProvider{
		pending:  func() bool { return len(h.reg.pendingApprovals()) > 0 },
		observed: leaf.observed,
	}
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root

	created := h.createCheckedTask2305(t)
	h.startBoard(t, created) // a person's Run now: B4 case (a), the card waits for the person
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApprovalFor(t, "write_file")
	require.Eventually(t, func() bool { return root.count() >= 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent ends a turn while the helper's card waits")

	// Let the executor settle the turn that just ended, then count.
	time.Sleep(200 * time.Millisecond)
	rootCalls, leafCalls := root.count(), l11263ModelCalls(leaf)
	// Every turn the parent has ended so far ended while the card waited.
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id),
		"F-O1D-1: a turn that ends while the helper's card waits spends no goal try")
	deadline := time.Now().Add(holdHoldTime)
	for time.Now().Before(deadline) {
		require.Equal(t, rootCalls, root.count(),
			"F-O1D-1: while the helper's card waits, the parent starts no new goal turn (zero model calls)")
		require.Equal(t, leafCalls, l11263ModelCalls(leaf), "the waiting helper makes no model call either")
		current, err := h.api.taskStore.Get(created.Id)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, current.Status, "F-O1D-1: the run stays live while the card waits")
		require.Equal(t, runSession, current.SessionID, "F-O1D-1: the run is not restarted in a new session")
		pending := h.reg.pendingApprovals()
		require.Len(t, pending, 1, "the card still waits for the person")
		require.Equal(t, entry.ApprovalID, pending[0].ApprovalID)
		require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "F-O1D-1: no goal try is spent while the card waits")
		time.Sleep(50 * time.Millisecond)
	}

	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID, "the approved run ends in the run it started in")
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the helper's write_file run")
	require.Equal(t, l11263Content, string(data))
	require.True(t, strings.HasPrefix(final.Result, "Blocked"), "the run ends through the parent's claim; got %q", final.Result)
	require.Contains(t, final.Result, "write_file approval probe finished")
	require.NotContains(t, final.Result, "within 20 tries", "no try budget ran out")
	// The exact count, derived from the run's own turns: turn 1 (delegate,
	// then "still waiting") ended while the helper's card waited, so it spends
	// no try (F-O1D-1); turn 2 ends through the blocked claim, which spends no
	// try (no Judge call, no attempt). The run therefore used 0 goal tries; a
	// try counted for the waiting, at any point, makes this 1 or more.
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id),
		"F-O1D-1: after Approve the run's goal shows no try spent on the waiting (expected exactly 0)")
}

// ---- #2181 F-O1D-1 follow-up (CHECK 8865dc72fc, CA rulings #cross-team
// 1583424178776969348 and 1583424727312236655) ----
//
// Every wait below is bounded, so a hold that never ends is a test failure
// within seconds, never a package timeout.

// holdEndBound is how long a hold may take to end after the event that ends
// it. The card's own wake is immediate; a task ended without a card change is
// seen by the hold's recheck (about one second).
const holdEndBound = 5 * time.Second

// holdQuietWindow is how long the tests watch for a parent turn that must not
// happen. It is longer than the hold's recheck interval, so a recheck that
// wrongly releases the hold is inside the window.
const holdQuietWindow = 2500 * time.Millisecond

// holdMetClaimSetupBound is the one extended limit: the met-claim setup wait
// ("the claim is accepted and its turn has ended") may take 15 s, because the
// re-claim backoff below may legitimately spend about 12.7 s before a slow
// helper settles; it only waits for the start of the test and goes on at once
// once the claim is accepted. holdEndBound and holdQuietWindow stay as they
// are everywhere else.
const holdMetClaimSetupBound = 15 * time.Second

// holdMetClaimRetryWaits is the growing wait before each NEW claim after a
// refusal: 100 ms, 200 ms … 6.4 s. Seven waits with the delegate, the first
// claim and the closing text fill the turn's step limit of 10 exactly, so a
// helper that settles within about 12.7 s of the first claim is affordable.
var holdMetClaimRetryWaits = []time.Duration{
	100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond,
	800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond,
	6400 * time.Millisecond,
}

// The met-claim test's script arithmetic, proven from the bus's own event
// record (#1125): the parent makes ONE turn — the delegate (iteration 1), the
// met goal_claim (iteration 2) and the plain text that ends the turn once
// goal_claim's result is in (iteration 3) — all under one turn id, then
// turn_end. The engine may refuse a met claim while a direct sub-agent still
// runs ("N sub-agents are still running"); the script then waits a growing
// time (100 ms … 6.4 s) and claims again, as a real agent does, so every
// refused claim adds exactly one
// further model call to the SAME turn. The base below is the three-call
// minimum; the baseline asserts base + refused, never a bare three. Approving
// the card judges the held claim and ends the run with no further parent
// call. The numbers are asserted, not assumed: an unexplained extra call or
// turn fails at the baseline instead of masquerading as a hold violation.
const (
	holdMetClaimBaseCalls  = 3
	holdMetClaimSetupTurns = 1
)

// holdScriptRoot is the parent's model for the follow-up tests: turn 1 runs
// first; turn 2 ends only once a card waits, with ending (text or a claim);
// later turns say "still waiting" while a card waits and otherwise make the
// closing claim once release is closed.
type holdScriptRoot struct {
	mu      sync.Mutex
	calls   int
	claimed bool
	first   []providers.ToolCall
	ending  *providers.LLMResponse
	claim   providers.ToolCall
	pending func() bool
	release <-chan struct{}
	// endGate, when set, holds turn 2 (after a card waits) until it is
	// closed, so a test can read its baselines while the card is pending
	// and the parent's turn has not ended yet.
	endGate <-chan struct{}
	// gateEntered/gateReturned are the held-premise signals for the test that
	// parks the parent at endGate (case B): the script closes gateEntered
	// when case 2 reaches the endGate select and gateReturned when case 2
	// returns its ending, so the test can assert that call 2 has begun and
	// has NOT returned while the card waits — as a state, never a sleep.
	// Nil (the default) changes nothing; only the root that owns an endGate
	// allocates them (in its own literal, so the script's close is the only
	// writer and the test's read is race-free).
	gateEntered      chan struct{}
	gateEnteredOnce  sync.Once
	gateReturned     chan struct{}
	gateReturnedOnce sync.Once
	// awaitHelperOutcome wires outcomeQueued, the interrupt_received edge
	// (the helper's outcome queued into the parent's live turn). The
	// early-order tests use it to make the claim call wait until the outcome
	// is queued — the outcome then provably precedes the read call's prompt,
	// which reads it, and the exact count of 4 is deterministic. The
	// late-order test wires it so its READ call can wait for the answer that
	// lands during that call's flight. Without it the outcome can land just
	// after the read call's prompt was built (the late shape), and the call
	// count then depends on timing.
	awaitHelperOutcome bool
	outcomeQueued      <-chan struct{}
	// secondCallBegan, when set, is closed by the parent provider itself the
	// moment its claim turn's SECOND call (the read call) begins. The
	// late-order test hands the channel to its leaf's finalGate: the helper's
	// answer is produced only once that call is in flight, so it cannot be
	// absorbed into the prompt that call already sent, and the call's own
	// outcomeQueued wait holds the call open until the answer is really
	// queued — the turn must then continue once more to read it. Nil (the
	// default) changes nothing.
	secondCallBegan     chan struct{}
	secondCallBeganOnce sync.Once
	// awaitMetClaim marks the one test whose parent claims status met. Its
	// script then behaves like a real agent at the engine's claim gate: when
	// the newest goal_claim answer in the request it receives is the refusal
	// "N sub-agents are still running", it waits a growing time (100 ms … 6.4 s)
	// and claims again (the
	// retry's evidence line differs, so no two consecutive calls are
	// identical), counts the refused claims, and once the claim is accepted
	// ends its turn with plain text. ANY OTHER goal_claim error is recorded
	// as the claim failure answer and ends the turn — the test reports it
	// immediately instead of waiting out the bound. False (the default)
	// changes nothing for the other tests, whose claims are status blocked
	// and never refused by the direct-children gate.
	awaitMetClaim bool
	// refusedClaims counts goal_claim refusals the script re-claimed after.
	// The baseline adds it to holdMetClaimBaseCalls: an unexplained extra
	// call still fails there.
	refusedClaims int
	// usedClaimAnswers holds the tool call ids of the goal_claim answers the
	// script has already acted on, so each answer is counted exactly once —
	// a duplicate delivery of the same call is an error, not a second count.
	usedClaimAnswers map[string]bool
	// claimFailureAnswer holds the newest goal_claim answer when it was
	// neither the refusal nor an accepted claim payload — a goal_claim error
	// the script does not retry. Empty means every answer was understood.
	claimFailureAnswer string
}

// refusedCount returns how many goal_claim refusals the script re-claimed.
func (p *holdScriptRoot) refusedCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refusedClaims
}

// claimFailure returns the recorded unexpected goal_claim answer, if any.
func (p *holdScriptRoot) claimFailure() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.claimFailureAnswer
}

// newestMetClaimAnswer returns the NEWEST goal_claim answer in the request's
// messages — the tool result of the last call whose id names the met claim or
// one of its retries — with its tool call id, not an older one still in the
// history. A missing or empty newest answer comes back as ("", "").
func (p *holdScriptRoot) newestMetClaimAnswer(msgs []providers.Message) (string, string) {
	id, answer := "", ""
	for _, msg := range msgs {
		if msg.Role == "tool" && strings.HasPrefix(msg.ToolCallID, "approval-met") {
			id, answer = msg.ToolCallID, msg.Content
		}
	}
	return id, answer
}

// metClaimContinue decides the parent's next step from the newest goal_claim
// answer. resp is non-nil only together with again=true, i.e. when the turn
// must continue with a new claim to send; again=false with a nil error means
// "no further claim, end the turn as before", and a non-nil error means the
// context ended during a retry wait, so an ended context is never taken for
// "no retry needed, close the turn". Each answer is counted (and acted on)
// exactly once, by its tool call id: a duplicate delivery of an already-used
// answer, a missing or empty newest answer, and any answer that is neither
// the refusal nor an accepted claim payload are recorded as the claim failure
// for the test to report at once. Two different refusals stay allowed — one
// count per refusal answer.
func (p *holdScriptRoot) metClaimContinue(ctx context.Context, msgs []providers.Message) (resp *providers.LLMResponse, again bool, err error) {
	id, answer := p.newestMetClaimAnswer(msgs)
	p.mu.Lock()
	if answer == "" {
		if p.claimFailureAnswer == "" {
			p.claimFailureAnswer = "no newest goal_claim answer found in the request (missing or empty) — the script stopped claiming"
		}
		p.mu.Unlock()
		return nil, false, nil
	}
	if p.usedClaimAnswers == nil {
		p.usedClaimAnswers = make(map[string]bool)
	}
	if p.usedClaimAnswers[id] {
		if p.claimFailureAnswer == "" {
			p.claimFailureAnswer = fmt.Sprintf("goal_claim answer %q was already used — the same model call was delivered twice, so the newest answer is not a new call's answer", id)
		}
		p.mu.Unlock()
		return nil, false, nil
	}
	p.usedClaimAnswers[id] = true
	p.mu.Unlock()
	switch {
	case strings.Contains(answer, "sub-agents are still running"):
		p.mu.Lock()
		p.refusedClaims++
		retry := p.refusedClaims
		p.mu.Unlock()
		if retry > len(holdMetClaimRetryWaits) {
			// The turn's step limit is reached: say so in plain words instead
			// of letting only "expected N, actual M" show.
			p.mu.Lock()
			if p.claimFailureAnswer == "" {
				p.claimFailureAnswer = fmt.Sprintf(
					"goal_claim step limit reached: 10 model calls in one turn are used up after %d refused claims re-claimed — this answer is refusal number %d, no closing call fits, and the middle helper did not settle within the growing backoff (100 ms … 6.4 s)",
					len(holdMetClaimRetryWaits), retry)
			}
			p.mu.Unlock()
			return nil, false, nil
		}
		// As a real agent: wait before claiming again, the wait growing each
		// time (100 ms … 6.4 s) so a slow helper is affordable within the
		// step limit. The wait ends at once when the context ends.
		timer := time.NewTimer(holdMetClaimRetryWaits[retry-1])
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, false, ctx.Err()
		}
		// The evidence line differs per retry, so no two consecutive calls
		// are identical.
		base, _ := p.claim.Arguments["evidence"].(string)
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{l11263Call(
			fmt.Sprintf("approval-met-retry-%d", retry), "goal_claim",
			map[string]any{"status": "met",
				"evidence": fmt.Sprintf("%s (claim retry %d after the engine refused the previous claim)", base, retry)})}}, true, nil
	case strings.Contains(answer, `"status":"met"`):
		// Accepted and recorded: end the turn with plain text (the proven
		// shape — one turn, the text after the claim's result).
		return nil, false, nil
	default:
		// Any other goal_claim error is not retried: record it for the test
		// to report at once and end the turn.
		p.mu.Lock()
		if p.claimFailureAnswer == "" {
			p.claimFailureAnswer = answer
		}
		p.mu.Unlock()
		return nil, false, nil
	}
}

func (p *holdScriptRoot) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// gateEnteredClosed reports whether case 2 has reached the endGate select —
// the script is parked holding the parent's turn.
func (p *holdScriptRoot) gateEnteredClosed() bool {
	if p.gateEntered == nil {
		return false
	}
	select {
	case <-p.gateEntered:
		return true
	default:
		return false
	}
}

// gateReturnedClosed reports whether case 2 has returned its ending, i.e. the
// parent's closing call is no longer held.
func (p *holdScriptRoot) gateReturnedClosed() bool {
	if p.gateReturned == nil {
		return false
	}
	select {
	case <-p.gateReturned:
		return true
	default:
		return false
	}
}

func (p *holdScriptRoot) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	still := &providers.LLMResponse{Content: holdStillWaiting}
	switch n {
	case 1:
		return &providers.LLMResponse{ToolCalls: p.first}, nil
	case 2:
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !p.pending() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if p.endGate != nil {
			if p.gateEntered != nil {
				p.gateEnteredOnce.Do(func() { close(p.gateEntered) })
			}
			select {
			case <-p.endGate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if p.gateReturned != nil {
			p.gateReturnedOnce.Do(func() { close(p.gateReturned) })
		}
		if p.ending != nil {
			return p.ending, nil
		}
		return still, nil
	}
	if p.pending() {
		// The met-claim script reads the newest goal_claim answer it was sent
		// and re-claims after the engine's refusal; anything else ends the
		// turn (accepted claims end it with text, other errors are recorded).
		if p.awaitMetClaim {
			resp, again, err := p.metClaimContinue(ctx, msgs)
			if err != nil {
				return nil, err
			}
			if again {
				return resp, nil
			}
		}
		return still, nil
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// The parent claims once and then ends its turn with plain text, as a
	// real model does after it reads the claim result. (Returning the claim
	// on every call made one turn repeat it until the identical-call stop,
	// so a call count no longer counted turns.)
	p.mu.Lock()
	again := p.claimed
	p.claimed = true
	p.mu.Unlock()
	if again {
		// The claim turn's read call. When the late-order test set
		// secondCallBegan, open the helper's gate now — its answer can then
		// only arrive while THIS call is in flight, never in the prompt
		// already sent — and hold the call open (bounded) until the answer is
		// really queued in the live turn (the interrupt_received event), so
		// the turn provably continues once more to read it.
		if p.secondCallBegan != nil {
			p.secondCallBeganOnce.Do(func() { close(p.secondCallBegan) })
		}
		if p.outcomeQueued != nil {
			select {
			case <-p.outcomeQueued:
			case <-time.After(holdEndBound):
				// No outcome reached the live turn: read anyway; the exact
				// turn and call counts then report what happened instead.
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &providers.LLMResponse{Content: holdClaimDone}, nil
	}
	if p.outcomeQueued != nil && p.secondCallBegan == nil {
		// The claim call of the early-order tests (the late-order test is
		// recognised by secondCallBegan and must NOT wait here — its answer
		// comes only during the read call): hold it open (bounded) until the
		// helper's outcome is queued in the live turn, so the outcome
		// provably precedes the read call's prompt — the read call then
		// reads it from its own prompt and the exact count of 4 is
		// deterministic (the 1-in-30 CardExpiry failure of proof run 4 was
		// this race lost once: the answer queued during the read call
		// instead of before its prompt).
		select {
		case <-p.outcomeQueued:
		case <-time.After(holdEndBound):
			// No outcome reached the live turn: claim anyway; the exact
			// turn and call counts then report what happened instead.
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{p.claim}}, nil
}

// holdClaimDone is the fake parent's plain-text end of the turn after its claim.
const holdClaimDone = "Claim made."

func (p *holdScriptRoot) GetDefaultModel() string { return "test-model" }

type holdRun struct {
	h          *l11263Harness
	root       *holdScriptRoot
	leaf       *l11263Provider
	taskID     string
	runSession string
	entry      *approvalEntry
	rootCalls  int
	turns      *holdTurnCounter
	rootTurns  int
}

// holdTurnCounter counts the parent agent's turns on the agent loop's own
// event bus: the turn-level signal the run's turns are counted by. Starts
// (count) are what the run's turns are counted by; ends and model-call
// responses (#1125) tell a test when a turn has really finished — its last
// call is answered and the bus's turn_end has fired — so a baseline can be
// read from an observable edge instead of from a sleep.
type holdTurnCounter struct {
	mu           sync.Mutex
	count        int
	turnEnds     int
	llmResponses int
	// outcomeQueued closes at the first steering message queued into the
	// parent's live turn after release closes: the helper's outcome.
	outcomeQueued chan struct{}
}

func (c *holdTurnCounter) n() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}

// ends is how many of the parent's turns have fired the bus's turn_end.
func (c *holdTurnCounter) ends() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEnds
}

// snapshot returns turn starts, turn ends and answered model calls under ONE
// lock, so a reader never interleaves two reads across a turn boundary — the
// window where an earlier turn's turn_end is already counted while the next
// turn's start is not (#1125: the baseline must never be read mid-turn).
func (c *holdTurnCounter) snapshot() (starts, ends, responses int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count, c.turnEnds, c.llmResponses
}

func countParentTurns(t *testing.T, h *l11263Harness, release <-chan struct{}) *holdTurnCounter {
	t.Helper()
	c := &holdTurnCounter{outcomeQueued: make(chan struct{})}
	var queuedOnce sync.Once
	sub := h.api.agentLoop.SubscribeEvents(4096)
	done := make(chan struct{})
	t.Cleanup(func() {
		h.api.agentLoop.UnsubscribeEvents(sub.ID)
		close(done)
	})
	go func() {
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					return
				}
				if ev.Kind == agent.EventKindInterruptReceived && ev.Meta.AgentID == l11263Agent {
					select {
					case <-release:
						queuedOnce.Do(func() { close(c.outcomeQueued) })
					default:
					}
				}
				if ev.Kind == agent.EventKindTurnStart && ev.Meta.AgentID == l11263Agent {
					c.mu.Lock()
					c.count++
					c.mu.Unlock()
				}
				if ev.Kind == agent.EventKindTurnEnd && ev.Meta.AgentID == l11263Agent {
					c.mu.Lock()
					c.turnEnds++
					c.mu.Unlock()
				}
				if ev.Kind == agent.EventKindLLMResponse && ev.Meta.AgentID == l11263Agent {
					c.mu.Lock()
					c.llmResponses++
					c.mu.Unlock()
				}
			case <-done:
				return
			}
		}
	}()
	return c
}

// startHeldRun starts a person's Run whose parent delegates the leaf, whose
// card then waits, and returns once the parent's turn has ended into the hold.
func startHeldRun(t *testing.T, leaf *l11263Provider, root *holdScriptRoot, configure ...func(*config.Config)) *holdRun {
	t.Helper()
	return startHeldRunWith(t, leaf, root, nil, nil, configure...)
}

// startHeldRunWith is startHeldRun with more helper scripts (extra) and a
// hook that runs on the harness before the task starts, so a test can
// install its own counting provider before the run's first turn.
func startHeldRunWith(t *testing.T, leaf *l11263Provider, root *holdScriptRoot, extra map[string]*l11263Provider, beforeStart func(*l11263Harness), configure ...func(*config.Config)) *holdRun {
	t.Helper()
	scripts := map[string]*l11263Provider{l11263Leaf: leaf}
	for id, p := range extra {
		scripts[id] = p
	}
	h := newL11263Harness(t, false, config.ToolPolicyAsk, scripts, configure...)
	if beforeStart != nil {
		beforeStart(h)
	}
	root.pending = func() bool { return len(h.reg.pendingApprovals()) > 0 }
	if root.release == nil {
		root.release = leaf.observed
	}
	turns := countParentTurns(t, h, root.release)
	if root.awaitHelperOutcome {
		root.outcomeQueued = turns.outcomeQueued
	}
	if root.first == nil {
		root.first = []providers.ToolCall{l11263Delegate(l11263Leaf)}
	}
	if root.claim.ID == "" {
		root.claim = l11263Claim()
	}
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApprovalFor(t, "write_file")
	require.Eventually(t, func() bool { return root.count() >= 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent ends a turn while the helper's card waits")
	time.Sleep(200 * time.Millisecond) // let the executor reach the hold
	return &holdRun{h: h, root: root, leaf: leaf, taskID: created.Id, runSession: runSession, entry: entry, rootCalls: root.count(),
		turns: turns, rootTurns: turns.n()}
}

// requireQuiet checks, for holdQuietWindow, that the parent starts no turn
// and spends no try.
func (r *holdRun) requireQuiet(t *testing.T, label string) {
	t.Helper()
	deadline := time.Now().Add(holdQuietWindow)
	for time.Now().Before(deadline) {
		require.Equal(t, r.rootCalls, r.root.count(), "%s: the parent starts no new goal turn (zero model calls)", label)
		require.Equal(t, 0, holdGoalTriesUsed(t, r.h, r.taskID), "%s: no goal try is spent", label)
		time.Sleep(50 * time.Millisecond)
	}
}

// runClosed reports whether the run that opened runSession has closed.
func (r *holdRun) runClosed(t *testing.T) bool {
	t.Helper()
	runs, err := r.h.api.taskStore.ListRuns(r.taskID)
	require.NoError(t, err)
	for _, run := range runs {
		if run.SessionID == r.runSession {
			return run.EndedAt != nil
		}
	}
	return false
}

// requireAnsweredRunEnds is the shared end of the Deny and expiry tests: the
// hold ends at once, the parent takes exactly one more turn (its claim), the
// run ends in its own session, the helper's write never ran, and no try was
// spent at any point.
func (r *holdRun) requireAnsweredRunEnds(t *testing.T, label string) {
	t.Helper()
	require.Eventually(t, func() bool {
		current, err := r.h.api.taskStore.Get(r.taskID)
		return err == nil && task.IsTerminal(current.Status)
	}, holdEndBound, 10*time.Millisecond, "%s: the hold ends and the run finishes, it does not hang until a timeout", label)
	final := r.h.awaitTaskAnswered(t, r.taskID)
	require.Equal(t, r.runSession, final.SessionID, "%s: the run ends in the run it started in", label)
	require.Equal(t, r.rootTurns+1, r.turns.n(), "%s: after the hold the parent takes exactly one turn (its claim)", label)
	// Side check on the same turn: its claim call and its plain-text end.
	require.Equal(t, r.rootCalls+2, r.root.count(), "%s: that one turn makes the claim and then ends", label)
	require.True(t, strings.HasPrefix(final.Result, "Blocked"), "%s: the run ends through the parent's claim; got %q", label, final.Result)
	_, err := os.Stat(filepath.Join(r.h.workDir, l11263File))
	require.True(t, errors.Is(err, os.ErrNotExist), "%s: the refused write never ran", label)
	require.Equal(t, 0, holdGoalTriesUsed(t, r.h, r.taskID), "%s: no goal try was spent", label)
}

func TestTaskRunApprovalHold2181_DenyEndsTheHold(t *testing.T) {
	r := startHeldRun(t, l11263Script(l11263Write()), &holdScriptRoot{awaitHelperOutcome: true})
	r.requireQuiet(t, "before Deny")
	r.h.answerApproval(t, r.entry, ApprovalActionDeny)
	r.requireAnsweredRunEnds(t, "Deny")
}

func TestTaskRunApprovalHold2181_CardHasNoExpiryAndNoEndsTheHold(t *testing.T) {
	// The agent approval wait table is process-wide. Its change channel must
	// not survive this bubble into an ordinary test in the same process.
	const childEnv = "OMNIPUS_TEST_2181_CARD_NO_EXPIRY_CHILD"
	if os.Getenv(childEnv) != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		name := t.Name()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(name)+"$", "-test.v", "-test.count=1", "-test.timeout=50s") // #nosec G204 -- owned test-binary self-exec, no shell
		cmd.Env = append(os.Environ(), childEnv+"=1")
		output, err := cmd.CombinedOutput()
		t.Logf("isolated approval hold child:\n%s", output)
		require.NoError(t, ctx.Err(), "isolated approval hold exceeded its process deadline")
		require.NoError(t, err, "isolated approval hold process failed")
		require.Contains(t, string(output), "=== RUN   "+name+"\n", "the child must select the exact test")
		require.Contains(t, string(output), "\n--- PASS: "+name+" (", "a successful process alone does not prove that the child ran the assertions")
		return
	}
	synctest.Test(t, func(t *testing.T) {
		r := startHeldRun(t, l11263Script(l11263Write()), &holdScriptRoot{awaitHelperOutcome: true})
		r.requireQuiet(t, "before advancing the clock")
		// #2305 §10: advance the actual registry timers past the usual ten
		// minutes, without invoking the timeout handler or waiting in real time.
		start := time.Now()
		time.Sleep(11 * time.Minute)
		require.Equal(t, 11*time.Minute, time.Since(start))
		pending := r.h.reg.pendingApprovals()
		require.Len(t, pending, 1)
		require.Equal(t, r.entry.ApprovalID, pending[0].ApprovalID, "the same card still waits at eleven minutes")
		r.requireQuiet(t, "after eleven minutes without an answer")
		require.Equal(t, r.rootTurns, r.turns.n(), "no parent turn started while the card waited")
		current, err := r.h.api.taskStore.Get(r.taskID)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, current.Status)
		require.Zero(t, current.AttemptCount, "waiting consumed no attempt")
		r.h.answerApproval(t, r.entry, ApprovalActionDeny)
		r.requireAnsweredRunEnds(t, "No after eleven minutes")
	})
}

// CA 16:27Z rule 4: the LATE order, pinned on purpose. The helper's answer
// lands while the parent's closing claim call is RUNNING — the leaf's final
// answer is event-gated on the claim call's start (holdScriptRoot.claimStarted
// closed in the claim path; l11263Provider.finalGate holds the answer until
// then) — never a sleep — so the turn continues once more to read it
// ("Steering arrived after direct LLM response"): the claim turn makes THREE
// calls, r.rootCalls+3 in total. The outcome is the same as the fixed order:
// the parent takes exactly one turn after the hold, the refused write never
// runs, no goal try is spent, and the run's result starts "Blocked" (the
// parent's claim).
func TestTaskRunApprovalHold2181_LateHelperAnswerDuringClaimTurnSecondCall_ExactlyFiveCalls(t *testing.T) {
	// The late order: the helper's answer lands while the parent's claim
	// turn's SECOND call (the read call) is in flight. Two event edges make
	// that ordering provable instead of timed: the read call opens the
	// leaf's gate the moment it begins (secondCallBegan), so the answer
	// cannot exist when that call's prompt was built and cannot be absorbed
	// into it; and the same call then waits for the answer to be really
	// queued in the live turn (the interrupt_received event, bounded by
	// holdEndBound), so it cannot land after the call returned either. The
	// turn must therefore continue once more to read it: three calls in the
	// claim turn, rootCalls+3 in total. (Two earlier gates were tried and
	// were wrong: opening at the claim call's START lets the steering be
	// absorbed into the read call's prompt — 2 calls; opening at the read
	// call's request event still raced the delivery hop, which is slower
	// than an instant provider call — see the report's selection-run-1
	// section for both red runs.)
	second := make(chan struct{})
	// awaitHelperOutcome wires outcomeQueued (the interrupt_received edge):
	// the read call waits for the queued answer. With secondCallBegan set,
	// the claim call skips its own early-order wait.
	root := &holdScriptRoot{awaitHelperOutcome: true, secondCallBegan: second}
	leaf := l11263Script(l11263Write())
	leaf.finalGate = second
	r := startHeldRun(t, leaf, root)
	r.requireQuiet(t, "before Deny")
	r.h.answerApproval(t, r.entry, ApprovalActionDeny)
	require.Eventually(t, func() bool { return r.root.count() >= r.rootCalls+3 }, holdEndBound, 10*time.Millisecond,
		"late order: the claim turn continues once more to read the answer that landed during its second call")
	final := r.h.awaitTaskAnswered(t, r.taskID)
	require.Equal(t, r.runSession, final.SessionID, "late order: the run ends in the run it started in")
	require.Equal(t, r.rootTurns+1, r.turns.n(), "late order: after the hold the parent still takes exactly one turn (its claim)")
	require.Equal(t, r.rootCalls+3, r.root.count(),
		"late order: exactly %d calls in total — the claim turn makes three (claim, read the answer, end)", r.rootCalls+3)
	require.True(t, strings.HasPrefix(final.Result, "Blocked"), "late order: the run ends through the parent's claim; got %q", final.Result)
	_, err := os.Stat(filepath.Join(r.h.workDir, l11263File))
	require.True(t, errors.Is(err, os.ErrNotExist), "late order: the refused write never ran")
	require.Equal(t, 0, holdGoalTriesUsed(t, r.h, r.taskID), "late order: no goal try was spent")
}

func TestTaskRunApprovalHold2181_PersonStopDuringHoldEndsTheRun(t *testing.T) {
	r := startHeldRun(t, l11263Script(l11263Write()), &holdScriptRoot{})
	w := postTaskAction(t, r.h.api, r.taskID, "stop")
	require.Equal(t, 200, w.Code, "the person's Stop: %s", w.Body.String())
	require.Eventually(t, func() bool { return r.runClosed(t) }, holdEndBound, 10*time.Millisecond,
		"Stop during the hold: the run closes, it does not hang until the card expires")
	current, err := r.h.api.taskStore.Get(r.taskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, current.Status)
	require.Equal(t, task.CancelReasonStoppedByUser, current.CancelReason, "the person's Stop stands")
	require.Equal(t, r.runSession, current.SessionID, "the run is not restarted in a new session")
	r.requireQuiet(t, "after Stop")
	runs, err := r.h.api.taskStore.ListRuns(r.taskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "a Stop during the hold starts no new run")
}

// CA case (ii): the task ends with no card change. Only the hold's recheck
// can see it; the card still waits afterwards.
func TestTaskRunApprovalHold2181_TaskEndedWithoutCardChange_HoldReturns(t *testing.T) {
	r := startHeldRun(t, l11263Script(l11263Write()), &holdScriptRoot{})
	failed := task.StatusFailed
	_, err := r.h.api.taskStore.Update(r.taskID, task.Patch{Status: &failed})
	require.NoError(t, err, "another writer ends the task")
	require.Eventually(t, func() bool { return r.runClosed(t) }, holdEndBound, 10*time.Millisecond,
		"a task ended without a card change: the hold returns within a few seconds and the run closes")
	pending := r.h.reg.pendingApprovals()
	require.Len(t, pending, 1, "SETUP: no card changed, the card still waits")
	require.Equal(t, r.entry.ApprovalID, pending[0].ApprovalID)
	r.requireQuiet(t, "after the task ended")
}

// CHECK finding 6: a task another writer moved out of in progress (here back
// to next) while the card waits gets no further turn from this run.
func TestTaskRunApprovalHold2181_TaskLeftInProgress_NoNewTurn(t *testing.T) {
	r := startHeldRun(t, l11263Script(l11263Write()), &holdScriptRoot{})
	next := task.StatusNext
	_, err := r.h.api.taskStore.Update(r.taskID, task.Patch{Status: &next})
	require.NoError(t, err, "another writer moves the task out of in progress")
	r.requireQuiet(t, "after the task left in progress")
	r.h.answerApproval(t, r.entry, ApprovalActionApprove)
	r.requireQuiet(t, "after the card was answered")
	current, err := r.h.api.taskStore.Get(r.taskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusNext, current.Status, "the other writer's status stands")
}

// CA case (i): a helper launched after the hold began raises its own card.
// When the first card is answered, the hold re-reads the whole tree, sees the
// new card and keeps holding.
func TestTaskRunApprovalHold2181_HelperStartedMidHold_KeepsHolding(t *testing.T) {
	gate := make(chan struct{})
	// Two leaf sessions share this script: the first helper writes (card A);
	// the helper launched mid-hold takes the second write (card B).
	leaf := l11263Script(l11263Write(), l11263Write())
	// The middle helper waits on gate, then launches the second leaf helper.
	middle := &l11263Provider{results: make(map[string]string), observed: make(chan struct{}),
		steps: []l11263ModelStep{{call: l11263Delegate(l11263Leaf), wait: gate}}}
	root := &holdScriptRoot{first: []providers.ToolCall{l11263Delegate(l11263Leaf), l11263Delegate(l11263Middle)}}
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Leaf: leaf, l11263Middle: middle})
	root.pending = func() bool { return len(h.reg.pendingApprovals()) > 0 }
	root.release = leaf.observed
	root.claim = l11263Claim()
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	cardA := h.awaitOneAskApprovalFor(t, "write_file")
	require.Eventually(t, func() bool { return root.count() >= 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent ends a turn while card A waits")
	time.Sleep(200 * time.Millisecond)
	r := &holdRun{h: h, root: root, leaf: leaf, taskID: created.Id, runSession: runSession, entry: cardA, rootCalls: root.count()}

	close(gate) // mid-hold: the middle helper launches a new leaf helper
	var cardB *approvalEntry
	require.Eventually(t, func() bool {
		for _, e := range h.reg.pendingApprovals() {
			if e.ApprovalID != cardA.ApprovalID {
				cardB = e
				return true
			}
		}
		return false
	}, 10*time.Second, 10*time.Millisecond, "SETUP: the helper launched mid-hold raises card B")
	// "A different helper" is proven from the run tree's lifecycle records,
	// not from the cards: under #2181 B4 both cards are raised in the run's
	// own chat, so a card's SessionID names that chat, not the helper.
	leafA, leafB := holdLeafSessions(t, h, runSession)
	require.NotEmpty(t, leafA, "SETUP: the first leaf helper is in the run tree")
	require.NotEmpty(t, leafB, "SETUP: the helper launched mid-hold is in the run tree")
	require.NotEqual(t, leafA, leafB, "SETUP: card B belongs to a different helper session")
	r.requireQuiet(t, "card B started")

	h.answerApproval(t, cardA, ApprovalActionApprove)
	r.requireQuiet(t, "card A answered while card B still waits")
	pending := h.reg.pendingApprovals()
	require.Len(t, pending, 1, "card B still waits")
	require.Equal(t, cardB.ApprovalID, pending[0].ApprovalID)

	h.answerApproval(t, cardB, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID)
	require.True(t, strings.HasPrefix(final.Result, "Blocked"), "the run ends through the parent's claim; got %q", final.Result)
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "no goal try was spent on either card")
}

// holdCountingJudge counts Judge calls and answers each with a met verdict.
type holdCountingJudge struct {
	mu    sync.Mutex
	calls int
	inner *metVerdictJudgeProvider
}

func (j *holdCountingJudge) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	j.mu.Lock()
	j.calls++
	j.mu.Unlock()
	return j.inner.Chat(ctx, msgs, defs, model, opts)
}

func (j *holdCountingJudge) GetDefaultModel() string { return j.inner.GetDefaultModel() }

func (j *holdCountingJudge) count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.calls
}

// CA Q2: a met claim made while a card waits is held, and judged exactly once
// after the card settles.
func TestTaskRunApprovalHold2181_MetClaimWhileCardWaits_JudgedOnceAfter(t *testing.T) {
	met := l11263Call("approval-met", "goal_claim", map[string]any{"status": "met", "evidence": "the helper's write is done"})
	// The card waits in a GRANDCHILD: the parent delegates the middle helper,
	// which delegates the leaf (critical) and ends its own turn. goal_claim
	// refuses a met claim while a DIRECT sub-agent still runs, so only this
	// shape lets the met claim reach the run loop while the card waits. If the
	// claim lands while the middle still runs, the engine refuses it and the
	// script — awaitMetClaim — claims again after a growing wait (100 ms …
	// 6.4 s), as a real agent does; the refusal itself has its own product test
	// (pkg/agent/goal_q2b_reject_running_children_test.go). Every refused
	// claim adds exactly one further parent model call to the SAME turn, and
	// the baseline below asserts base + refused, so nothing can hide there.
	root := &holdScriptRoot{ending: &providers.LLMResponse{ToolCalls: []providers.ToolCall{met}}, claim: met,
		first: []providers.ToolCall{l11263Delegate(l11263Middle)}, awaitMetClaim: true}
	middle := l11263Script(l11263Delegate(l11263Leaf))
	// The counting Judge is installed before the task starts, so a Judge call
	// made while the card waits (the parent's met claim comes in its FIRST
	// turn's second call, during setup — one turn, three calls plus one per
	// refused claim, see the constants below) is counted, not sent to the
	// default Judge model.
	var judge *holdCountingJudge
	r := startHeldRunWith(t, l11263Script(l11263Write()), root, map[string]*l11263Provider{l11263Middle: middle}, func(h *l11263Harness) {
		judgeInst, ok := h.api.agentLoop.GetRegistry().GetAgent(string(coreagent.IDJudge))
		require.True(t, ok, "SETUP: the Judge is registered")
		judge = &holdCountingJudge{inner: &metVerdictJudgeProvider{criteriaIDs: func() []string {
			tasks, err := h.api.taskStore.List(task.Filter{})
			if err != nil || len(tasks) != 1 {
				return nil
			}
			g, err := tools.GoalStoreForTasks(h.api.taskStore).GetByOwner(gen.GoalOwnerKindTask, tasks[0].ID)
			if err != nil || g == nil {
				return nil
			}
			ids := make([]string, 0, len(g.Criteria)+len(g.DoD))
			for _, c := range g.Criteria {
				ids = append(ids, c.ID)
			}
			for _, c := range g.DoD {
				ids = append(ids, c.ID)
			}
			return ids
		}}}
		judgeInst.Provider = judge
	}, func(cfg *config.Config) {
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentForTaskRunTests(t))
	})
	// The setup waits for the script's own acceptance, not for a wall clock:
	// the parent may claim while the middle helper still runs, and the engine
	// then refuses the claim ("N sub-agents are still running") — the script
	// re-claims after a growing wait until it is accepted, all inside the same
	// turn. The baseline is taken only once the claim is really accepted AND the
	// parent's turn has ended, on the bus's own edges, read under one lock:
	// every parent model call is answered (nothing in flight), every parent
	// turn the loop started has fired its turn_end, and the turn count sits at
	// the script's one turn — the snapshot can never pass with a turn still
	// running, because a turn in flight keeps ends one behind starts. A claim
	// that is never accepted, or a helper that never ends, fails at this
	// bound. No clock, and no reading of the app's internal state: the script
	// reacts only to the goal_claim answers the engine itself sends it.
	// (The old baseline was a 200 ms sleep after the claim call BEGAN, so on
	// a slow runner the ending text call landed after the snapshot, the quiet
	// loop then counted it as a new turn and failed "expected 2, actual 3" at
	// this test's Q2 line — #1125, CI job 160230495586.)
	require.Eventually(t, func() bool {
		if root.claimFailure() != "" {
			return true // reported right after the wait; do not burn the bound on a planted other error
		}
		starts, ends, responses := r.turns.snapshot()
		return holdMetClaimAccepted(t, r.h, r.runSession) &&
			responses >= holdMetClaimBaseCalls && ends == starts && starts == holdMetClaimSetupTurns
	}, holdMetClaimSetupBound, 10*time.Millisecond,
		"SETUP: the parent's met claim is accepted and its turn has ended (every model call answered, no turn still running, the script's one turn)")
	// Any goal_claim answer that is neither the refusal nor an accepted claim
	// payload ends the test here, with the answer itself — not later, and not
	// as a timeout.
	require.Empty(t, root.claimFailure(),
		"SETUP: goal_claim answered with an unexpected error and the script stopped claiming: %q", root.claimFailure())
	rootCalls := r.root.count()
	refused := root.refusedCount()
	setupTurns := r.turns.n()
	t.Logf("met-claim setup: %d refused claim(s) re-claimed with the growing backoff, %d root model calls, %d turn(s)", refused, rootCalls, setupTurns)
	// The baseline is the script's own arithmetic, asserted explicitly: the
	// parent makes three model calls plus one for every refused claim, in
	// exactly ONE turn, and that turn has really ended, because the hold
	// starts no further turn. A real extra parent turn fails HERE, before the
	// quiet loop compares against this base (a new turn always makes at least
	// one call), and an unexplained extra call — one the engine did not cause
	// with a refusal — makes the count exceed base + refused and fails HERE.
	require.Equal(t, holdMetClaimBaseCalls+refused, rootCalls,
		"SETUP: the script's parent turn makes three model calls plus one per refused claim (delegate; met claim [+ re-claims]; the text that ends the claim turn)")
	require.Equal(t, holdMetClaimSetupTurns, setupTurns,
		"SETUP: the script's parent calls sit in exactly one turn")
	require.Equal(t, r.turns.n(), r.turns.ends(),
		"SETUP: every parent turn the setup started has really ended")
	require.Equal(t, 0, judge.count(), "Q2: a met claim made while the card waits makes no Judge call (setup)")
	require.True(t, holdMetClaimAccepted(t, r.h, r.runSession),
		"SETUP: the parent's met claim was accepted while the card waited")
	t.Logf("SETUP baseline: %d parent model calls in %d turns, all ended (%d refused claim(s) re-claimed)", rootCalls, setupTurns, refused)
	// The claim was made while the card waited. The quiet window's promises
	// are unchanged: no new parent turn (the turn count never grows past the
	// setup's), no new model call, no Judge call, no goal try.
	deadline := time.Now().Add(holdQuietWindow)
	for time.Now().Before(deadline) {
		require.Equal(t, 0, judge.count(), "Q2: a met claim made while the card waits makes no Judge call")
		require.Equal(t, rootCalls, r.root.count(), "Q2: and the parent starts no new turn")
		require.Equal(t, setupTurns, r.turns.n(), "Q2: and no new parent turn starts")
		require.Equal(t, 0, holdGoalTriesUsed(t, r.h, r.taskID), "Q2: and no goal try is spent")
		time.Sleep(50 * time.Millisecond)
	}
	r.h.answerApproval(t, r.entry, ApprovalActionApprove)
	final := r.h.awaitTaskAnswered(t, r.taskID)
	require.Equal(t, task.StatusDone, final.Status, "the held claim is judged met once the card settles; result %q", final.Result)
	require.Equal(t, 1, judge.count(), "Q2: exactly one Judge call, after the card settled")
	require.Equal(t, r.runSession, final.SessionID)
}

// holdLeafSessions returns the leaf helper the run steers directly and the
// leaf helper its middle helper steers, from the lifecycle records.
func holdLeafSessions(t *testing.T, h *l11263Harness, runSession string) (direct, viaMiddle string) {
	t.Helper()
	lifecycle := h.api.agentLoop.GetSessionLifecycleStore()
	children, err := lifecycle.List(session.LifecycleFilter{SteeringSessionID: runSession})
	require.NoError(t, err)
	middle := ""
	for _, c := range children {
		switch c.AgentID {
		case l11263Leaf:
			direct = c.SessionID
		case l11263Middle:
			middle = c.SessionID
		}
	}
	if middle == "" {
		return direct, ""
	}
	grand, err := lifecycle.List(session.LifecycleFilter{SteeringSessionID: middle})
	require.NoError(t, err)
	for _, c := range grand {
		if c.AgentID == l11263Leaf {
			viaMiddle = c.SessionID
		}
	}
	return direct, viaMiddle
}

// holdMetClaimAccepted reports whether the run's chat holds a goal_claim
// call that settled without an error, i.e. the claim was recorded.
func holdMetClaimAccepted(t *testing.T, h *l11263Harness, runSession string) bool {
	t.Helper()
	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(runSession)
	if err != nil {
		return false
	}
	for _, e := range entries {
		for _, call := range e.ToolCalls {
			if call.Tool == "goal_claim" && call.Status == "success" {
				return true
			}
		}
	}
	return false
}
