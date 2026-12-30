package agent

// B10 (#2486): approvals and limits.
//
// Expected values come from docs/internal/specs/2486-tool-calls-together.md:
//   - two bodies overlap and settle before an Ask opens; its timeout starts
//     at open; later calls wait for the decision;
//   - deny, timeout and a revoked standing grant each refuse only that call;
//   - the last verifier quota slot lets one call run and refuses the rest;
//   - a tool-local quota refusal is that call's result only;
//   - an exact repeat drains identical pending calls; the oscillation breaker
//     refuses the fifth cycle; a same-round goal refuses a trailing ask;
//   - verifier caps remain serial.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// togetherGatedHTTP starts a local server whose handlers enter the shared
// gate and hold until released, writing each path's own fixture text.
func togetherGatedHTTP(t *testing.T, markers map[string]string) (*httptest.Server, *togetherGate) {
	t.Helper()
	paths := make([]string, 0, len(markers))
	for p := range markers {
		paths = append(paths, p)
	}
	gate := newTogetherGate(paths...)
	mux := http.NewServeMux()
	for p, marker := range markers {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			gate.arrive(p)
			defer gate.leave(p)
			gate.holdContext(r.Context(), p)
			_, _ = io.WriteString(w, marker)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(gate.releaseAll)
	return srv, gate
}

// togetherCountingHTTP starts a local server that answers every path with its
// marker and counts requests; bodies do not hold.
func togetherCountingHTTP(t *testing.T, markers map[string]string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	mux := http.NewServeMux()
	for p, marker := range markers {
		mux.HandleFunc(p, func(w http.ResponseWriter, _ *http.Request) {
			n.Add(1)
			_, _ = io.WriteString(w, marker)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &n
}

func togetherSetPolicies(t *testing.T, al *AgentLoop, policies map[string]config.ToolPolicy) {
	t.Helper()
	names := make([]string, 0, len(policies))
	for name := range policies {
		names = append(names, name)
	}
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		if inst, ok := al.GetRegistry().GetAgent(agentID); ok {
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
		}
	}
	offerToolLevels(al.GetConfig(), names...)
}

// togetherWaitOverlap fails loudly with what entered instead when the two
// expected bodies never met.
func togetherWaitOverlap(t *testing.T, gate *togetherGate, paths []string, expected string) {
	t.Helper()
	entered, ok := waitTogetherPaths(gate, paths, togetherOverlapWait)
	if ok {
		return
	}
	maxActive := togetherGateMaxActive(gate)
	gate.releaseAll()
	t.Fatalf("expected %s: both bodies %v open at the same time; what entered instead: %v, max active bodies %d",
		expected, paths, entered, maxActive)
}

func togetherGateMaxActive(gate *togetherGate) int {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.maxActive
}

// togetherReleaseSecondFirst releases the second body, waits for it to finish
// while the first is still open, then releases the first (spec B11: a second
// body can finish first).
func togetherReleaseSecondFirst(t *testing.T, gate *togetherGate, first, second string) {
	t.Helper()
	gate.releaseOne(second)
	if _, ok := waitTogetherFinishedPath(gate, second, togetherSettleWait); !ok {
		gate.releaseAll()
		t.Fatalf("expected the second body %q to finish first while %q stayed open; finished so far: %v",
			second, first, gate.finishedPaths())
	}
	gate.releaseOne(first)
	if _, ok := waitTogetherFinishedPath(gate, first, togetherSettleWait); !ok {
		gate.releaseAll()
		t.Fatalf("expected the first body %q to finish after the second body %q finished; finished so far: %v",
			first, second, gate.finishedPaths())
	}
}

func togetherContainsAll(haystack []string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for _, h := range haystack {
			if h == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// togetherAssertOwnResult requires one call's result to carry its own fixture
// text and not its sibling's.
func togetherAssertOwnResult(t *testing.T, provider *testutil.ScenarioProvider, callID, want string, notWant ...string) string {
	t.Helper()
	got := toolResultText(t, provider, callID)
	assert.Contains(t, got, want, "call %s must return its own fixture value %q; got: %s", callID, want, got)
	for _, n := range notWant {
		assert.NotContains(t, got, n, "call %s must not receive its sibling's fixture value %q; got: %s", callID, n, got)
	}
	return got
}

// ---------------------------------------------------------------------------
// Approval fixture
// ---------------------------------------------------------------------------

type togetherAskProbe struct {
	tools.BaseTool
	name    string
	result  string
	mu      sync.Mutex
	calls   int
	entered chan struct{}
}

func newTogetherAskProbe(name, result string) *togetherAskProbe {
	return &togetherAskProbe{name: name, result: result, entered: make(chan struct{}, 8)}
}

func (p *togetherAskProbe) Name() string        { return p.name }
func (p *togetherAskProbe) Description() string { return "approval probe tool for #2486 tests" }
func (p *togetherAskProbe) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (p *togetherAskProbe) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (p *togetherAskProbe) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	select {
	case p.entered <- struct{}{}:
	default:
	}
	return &tools.ToolResult{ForLLM: p.result}
}

func (p *togetherAskProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type togetherApprover struct {
	mu             sync.Mutex
	requests       []PolicyApprovalReq
	finishedAtOpen [][]string
	gate           *togetherGate
	approved       bool
	reason         string
	// timeout, when positive, is a real timer armed when RequestApproval opens;
	// it resolves the wait with the denial reason "timeout" only when it fires.
	timeout     time.Duration
	release     chan struct{}
	releaseOnce sync.Once
	entered     chan struct{}
}

func newTogetherApprover(gate *togetherGate, approved bool, reason string) *togetherApprover {
	return &togetherApprover{
		gate:     gate,
		approved: approved,
		reason:   reason,
		release:  make(chan struct{}),
		entered:  make(chan struct{}, 4),
	}
}

func (a *togetherApprover) RequestApproval(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
	a.mu.Lock()
	a.requests = append(a.requests, req)
	if a.gate != nil {
		_, fin, _, _ := a.gate.snapshot()
		a.finishedAtOpen = append(a.finishedAtOpen, append([]string(nil), fin...))
	}
	timeout := a.timeout
	a.mu.Unlock()
	select {
	case a.entered <- struct{}{}:
	default:
	}
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-a.release:
		return a.approved, a.reason, false
	case <-timer:
		return false, "timeout", false
	case <-ctx.Done():
		return false, "cancel", false
	}
}

func (a *togetherApprover) releaseNow() {
	a.releaseOnce.Do(func() { close(a.release) })
}

func (a *togetherApprover) snapshotRequests() []PolicyApprovalReq {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]PolicyApprovalReq(nil), a.requests...)
}

func (a *togetherApprover) finishedSnapshots() [][]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([][]string, 0, len(a.finishedAtOpen))
	for _, f := range a.finishedAtOpen {
		out = append(out, append([]string(nil), f...))
	}
	return out
}

func newTogetherApprovalLoop(t *testing.T, provider *testutil.ScenarioProvider) (*AgentLoop, *togetherAskProbe, *togetherAskProbe) {
	t.Helper()
	al, _ := togetherHomeLoop(t, provider)
	registerTogetherFetchTool(t, al)
	ask := newTogetherAskProbe("ask_probe", "t2486-ask-probe-ran")
	after := newTogetherAskProbe("after_probe", "t2486-after-probe-ran")
	al.RegisterTool(ask)
	al.RegisterTool(after)
	togetherSetPolicies(t, al, map[string]config.ToolPolicy{
		"fetch_url":   config.ToolPolicyAllow,
		"ask_probe":   config.ToolPolicyAsk,
		"after_probe": config.ToolPolicyAllow,
	})
	return al, ask, after
}

// togetherApprovalPrefixSubtest covers the shared prefix: two fetch bodies
// overlap, settle (the second finishing first), then Ask opens; a later call
// waits for the decision; the decision outcome is checked by the caller.
func togetherApprovalPrefixSubtest(t *testing.T, label string, approved bool, reason string) {
	t.Helper()
	const (
		markerA = "TOGETHER-B10-FETCH-A-8c1"
		markerB = "TOGETHER-B10-FETCH-B-8c2"
	)
	server, gate := togetherGatedHTTP(t, map[string]string{"/a": markerA, "/b": markerB})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("fetch-a", server.URL+"/a"),
		togetherFetchCall("fetch-b", server.URL+"/b"),
		autoToolCall("ask-call", "ask_probe", `{}`),
		autoToolCall("after-call", "after_probe", `{}`),
	}).WithText("done-" + label)
	al, ask, after := newTogetherApprovalLoop(t, provider)
	approver := newTogetherApprover(gate, approved, reason)
	if label == "timeout" {
		// The real timer starts when RequestApproval opens, after the earlier
		// bodies settled; it outlasts the watch below so the later call is
		// seen not starting while Ask waits.
		approver.timeout = togetherAbsenceWindow + time.Second
	}
	al.SetToolApprover(approver)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	togetherWaitOverlap(t, gate, []string{"/a", "/b"},
		"B10: two tool bodies overlap and settle before Ask opens")
	togetherReleaseSecondFirst(t, gate, "/a", "/b")

	select {
	case <-approver.entered:
	case <-time.After(togetherSettleWait):
		gate.releaseAll()
		approver.releaseNow()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected Ask approval to open for ask_probe after both earlier bodies settled; approver was never entered (finished bodies: %v)",
			gate.finishedPaths())
	}

	finishedSnaps := approver.finishedSnapshots()
	if len(finishedSnaps) == 0 || !togetherContainsAll(finishedSnaps[0], "/a", "/b") {
		approver.releaseNow()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected both earlier bodies [/a /b] to have finished before Ask opened (spec B10: bodies settle before Ask opens); finished when the approver was entered: %v",
			finishedSnaps)
	}
	// The earlier calls must be settled in the saved transcript before the
	// approval opens, not merely have finished their HTTP handlers.
	savedAtOpen, errAtOpen := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, errAtOpen, "read the transcript when Ask opens")
	statusA, countA := togetherCallStatus(savedAtOpen, "fetch-a")
	statusB, countB := togetherCallStatus(savedAtOpen, "fetch-b")
	assert.True(t, countA, "fetch-a must have a saved record when Ask opens")
	assert.True(t, countB, "fetch-b must have a saved record when Ask opens")
	assert.Equal(t, "success", statusA, "fetch-a must be settled before Ask opens (spec Settle: reply order; B10)")
	assert.Equal(t, "success", statusB, "fetch-b must be settled before Ask opens (spec Settle: reply order; B10)")
	countsAtOpen := togetherSavedCallCounts(t, turn.store, turn.sid)
	assert.Equal(t, 1, countsAtOpen["fetch-a"], "fetch-a must have one saved record when Ask opens")
	assert.Equal(t, 1, countsAtOpen["fetch-b"], "fetch-b must have one saved record when Ask opens")

	// A later call must wait for the approval decision.
	select {
	case <-after.entered:
		approver.releaseNow()
		turn.wait(togetherSettleWait)
		t.Fatalf("a later call (after_probe) started while Ask was waiting; spec B10 requires later calls to wait for the approval decision")
	case <-time.After(togetherAbsenceWindow):
	}

	if label != "timeout" {
		approver.releaseNow()
	}
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the approval decision or timeout")
	require.NoError(t, turn.err, "a refused ask must leave the turn running so the later call can run")

	reqs := approver.snapshotRequests()
	require.Len(t, reqs, 1, "Ask must open exactly once for ask_probe")
	assert.Equal(t, "ask_probe", reqs[0].ToolName)
	assert.Equal(t, "ask-call", reqs[0].ToolCallID)

	togetherAssertOwnResult(t, provider, "fetch-a", markerA, markerB)
	togetherAssertOwnResult(t, provider, "fetch-b", markerB, markerA)

	askResult := toolResultText(t, provider, "ask-call")
	assert.Contains(t, askResult, "permission_denied",
		"a denied Ask result must carry permission_denied; got: %s", askResult)
	assert.Contains(t, askResult, reason,
		"the refusal must name the decision reason %q; got: %s", reason, askResult)
	assert.Zero(t, ask.count(), "the ask policy's tool body must never run when approval is refused")

	afterResult := toolResultText(t, provider, "after-call")
	assert.Contains(t, afterResult, "t2486-after-probe-ran",
		"the later allowed call must run after the refusal; got: %s", afterResult)
	assert.Equal(t, 1, after.count(), "the later allowed call runs once")
}

// ---------------------------------------------------------------------------
// Verifier budget fixture
// ---------------------------------------------------------------------------

// togetherBudgetForNextTurn registers vb for the next turn's ID as soon as
// the turn start event carries it, and unregisters it at cleanup.
func togetherBudgetForNextTurn(t *testing.T, al *AgentLoop, vb *VerifierBudget) {
	t.Helper()
	var once sync.Once
	var turnID string
	al.SetEventSyncTap(func(evt Event) {
		if evt.Kind != EventKindTurnStart || evt.Meta.TurnID == "" {
			return
		}
		once.Do(func() {
			turnID = evt.Meta.TurnID
			RegisterVerifierBudget(turnID, vb)
		})
	})
	t.Cleanup(func() {
		al.SetEventSyncTap(nil)
		if turnID != "" {
			UnregisterVerifierBudget(turnID)
		}
	})
}

// ---------------------------------------------------------------------------
// Exact repeat stub
// ---------------------------------------------------------------------------

type togetherRepeatStub struct {
	tools.BaseTool
	name        string
	release     chan struct{}
	releaseOnce sync.Once
	entered     chan struct{}
	mu          sync.Mutex
	calls       int
	active      int
	maxActive   int
}

func newTogetherRepeatStub(name string) *togetherRepeatStub {
	return &togetherRepeatStub{name: name, release: make(chan struct{}), entered: make(chan struct{}, 16)}
}

func (s *togetherRepeatStub) Name() string        { return s.name }
func (s *togetherRepeatStub) Description() string { return "repeat probe tool for #2486 tests" }
func (s *togetherRepeatStub) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"status": map[string]any{"type": "string", "description": "status filter"},
	}}
}
func (s *togetherRepeatStub) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (s *togetherRepeatStub) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	s.mu.Lock()
	s.calls++
	n := s.calls
	s.active++
	if s.active > s.maxActive {
		s.maxActive = s.active
	}
	s.mu.Unlock()
	select {
	case s.entered <- struct{}{}:
	default:
	}
	if n == 1 {
		select {
		case <-s.release:
		case <-ctx.Done():
		}
	}
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
	return &tools.ToolResult{ForLLM: "t2486-repeat-ok"}
}

func (s *togetherRepeatStub) releaseFirst() {
	s.releaseOnce.Do(func() { close(s.release) })
}

func (s *togetherRepeatStub) snapshot() (calls, maxActive int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.maxActive
}

// ===========================================================================
// B10
// ===========================================================================

func runTogetherApprovalAndLimits(t *testing.T) {
	t.Helper()

	t.Run("deny", func(t *testing.T) {
		togetherApprovalPrefixSubtest(t, "deny", false, "user")
	})
	t.Run("timeout", func(t *testing.T) {
		togetherApprovalPrefixSubtest(t, "timeout", false, "timeout")
	})
	t.Run("revoke", togetherApprovalRevokeCase)
	t.Run("last turn quota slot", togetherApprovalLastTurnQuota)
	t.Run("tool-local quota refusal affects only its own call", togetherApprovalToolLocalQuota)
	t.Run("exact repeat", togetherApprovalExactRepeat)
	t.Run("oscillation", togetherApprovalOscillation)
	t.Run("same-round goal", togetherApprovalSameRoundGoal)
	t.Run("verifier caps remain serial", togetherApprovalVerifierCapsSerial)
}

func togetherApprovalRevokeCase(t *testing.T) {
	const markerA = "TOGETHER-B10-REVOKE-A-7e1"
	server, gate := togetherGatedHTTP(t, map[string]string{"/a": markerA})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("revoke-fetch", server.URL+"/a"),
		autoToolCall("revoke-ask", "ask_probe", `{}`),
	}).WithText("done-revoke")
	al, ask, _ := newTogetherApprovalLoop(t, provider)
	approver := newTogetherApprover(nil, false, "user")
	approver.releaseNow()
	al.SetToolApprover(approver)

	grants := al.ApprovalGrants()
	require.True(t, grants.Record("together-revoke-session", "mia", "ask_probe", map[string]any{}),
		"SETUP: record a standing grant for ask_probe")
	require.True(t, grants.IsAllowedForAgent("mia", "ask_probe", map[string]any{}))

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	if _, ok := waitTogetherPaths(gate, []string{"/a"}, togetherSettleWait); !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the earlier fetch body /a to enter; entered instead: %v", gate.enteredPaths())
	}
	grants.ClearAgent("mia")
	require.False(t, grants.IsAllowedForAgent("mia", "ask_probe", map[string]any{}),
		"the standing grant must be gone after revoke")
	gate.releaseOne("/a")
	if _, ok := waitTogetherFinishedPath(gate, "/a", togetherSettleWait); !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("the fetch body /a did not finish after release")
	}
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the revoked call is refused")
	require.NoError(t, turn.err)

	reqs := approver.snapshotRequests()
	require.Len(t, reqs, 1, "a revoked grant must send ask_probe to the approver once")
	assert.Equal(t, "ask_probe", reqs[0].ToolName)
	assert.Zero(t, ask.count(), "the revoked grant must not run ask_probe's body")
	askResult := toolResultText(t, provider, "revoke-ask")
	assert.Contains(t, askResult, "permission_denied",
		"the revoked call's result must carry permission_denied; got: %s", askResult)
}

func togetherApprovalLastTurnQuota(t *testing.T) {
	server, requests := togetherCountingHTTP(t, map[string]string{
		"/a": "TOGETHER-B10-QUOTA-A-4d1",
		"/b": "TOGETHER-B10-QUOTA-B-4d2",
	})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("quota-a", server.URL+"/a"),
		togetherFetchCall("quota-b", server.URL+"/b"),
	}).WithText("done-quota")
	al, _ := togetherHomeLoop(t, provider)
	registerTogetherFetchTool(t, al)
	vb := NewVerifierBudget(1, 0, 0, 0)
	togetherBudgetForNextTurn(t, al, vb)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the cap refusal")
	require.NoError(t, turn.err, "a capped call is a refused result, not a turn error")
	assert.Equal(t, "done-quota", turn.resp)

	assert.Equal(t, int32(1), requests.Load(),
		"with a one-call verifier slot exactly one body may run; got %d requests", requests.Load())
	togetherAssertOwnResult(t, provider, "quota-a", "TOGETHER-B10-QUOTA-A-4d1", "TOGETHER-B10-QUOTA-B-4d2")
	second := toolResultText(t, provider, "quota-b")
	assert.Contains(t, second, "Adjudication budget cap reached: the tool-call cap was reached.",
		"the call beyond the quota slot must get the verifier cap refusal; got: %s", second)
	assert.NotContains(t, second, "TOGETHER-B10-QUOTA-B-4d2",
		"the call beyond the quota slot must not run its body")
	assert.Equal(t, 1, vb.ToolCalls(), "the allowed call is charged once")
}

func togetherApprovalToolLocalQuota(t *testing.T) {
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("local-list-1", "knowledge_list", `{}`),
		autoToolCall("local-list-2", "knowledge_list", `{}`),
		autoToolCall("local-after", "local_after", `{}`),
	}).WithText("done-local-quota")
	al, home := togetherHomeLoop(t, provider)
	togetherKnowledgeBase(t, home)
	limiter := knowledge.NewRetrievalRateLimiter(knowledge.RetrievalRateLimitConfig{PerAgentLimit: 1})
	listTool := knowledge.NewListTool(knowledge.ToolDeps{Home: home, RateLimiter: limiter})
	al.RegisterTool(listTool)
	after := newTogetherAskProbe("local_after", "t2486-local-after-ran")
	al.RegisterTool(after)
	togetherSetPolicies(t, al, map[string]config.ToolPolicy{
		"knowledge_list": config.ToolPolicyAllow,
		"local_after":    config.ToolPolicyAllow,
	})

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the local refusal")
	require.NoError(t, turn.err)

	first := toolResultText(t, provider, "local-list-1")
	second := toolResultText(t, provider, "local-list-2")
	successes, refusals := 0, 0
	for _, got := range []string{first, second} {
		if strings.Contains(got, "KNOWLEDGE BASES") {
			successes++
		}
		if strings.Contains(got, "rate limited") {
			refusals++
			assert.Contains(t, got, "at most 1 knowledge retrieval calls per",
				"the refused call must name the local limit; got: %s", got)
		}
	}
	assert.Equal(t, 1, successes, "one knowledge_list call may spend the single local quota slot; results: %q / %q", first, second)
	assert.Equal(t, 1, refusals, "the other knowledge_list call must get the local rate-limit refusal; results: %q / %q", first, second)
	afterResult := toolResultText(t, provider, "local-after")
	assert.Contains(t, afterResult, "t2486-local-after-ran",
		"a tool-local quota refusal must affect only its own call; the later tool must run; got: %s", afterResult)
	assert.Equal(t, 1, after.count())
}

func togetherApprovalExactRepeat(t *testing.T) {
	var active, maxActive, requests atomic.Int32
	firstEntered := make(chan struct{})
	var firstOnce sync.Once
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	t.Cleanup(release)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		cur := active.Add(1)
		for {
			old := maxActive.Load()
			if cur <= old || maxActive.CompareAndSwap(old, cur) {
				break
			}
		}
		defer active.Add(-1)
		if n == 1 {
			firstOnce.Do(func() { close(firstEntered) })
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "same-result-2486")
	}))
	t.Cleanup(server.Close)
	calls := make([]providers.ToolCall, 0, 8)
	for i := 0; i < 8; i++ {
		calls = append(calls, togetherFetchCall(fmt.Sprintf("rep-%d", i+1), server.URL+"/same"))
	}
	provider := testutil.NewScenario().WithToolCalls(calls).
		WithText("unreachable: the repetition stop must end the turn first")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	togetherSetPolicies(t, al, map[string]config.ToolPolicy{"fetch_url": config.ToolPolicyAllow})
	eventLog := newTogetherEventLog(t, al, nil)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	select {
	case <-firstEntered:
	case <-time.After(togetherSettleWait):
		release()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the first fetch_url body to enter")
	}
	// The repeated identical pending signatures are T-eligible; the exact
	// repeat rule drains them, so no second body may enter while the first is
	// held open (spec B10: drain an identical pending signature).
	select {
	case <-firstEntered:
		release()
		turn.wait(togetherSettleWait)
		t.Fatalf("an identical pending T-eligible call entered its body while the first was still open (maxActive=%d requests=%d); spec B10 exact repeat: an identical pending signature must drain",
			maxActive.Load(), requests.Load())
	case <-time.After(togetherAbsenceWindow):
	}
	release()
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the repeat stop")
	require.NoError(t, turn.err)

	assert.Equal(t, int32(8), requests.Load(), "the 8th identical success must be the last dispatch")
	assert.Equal(t, int32(1), maxActive.Load(), "identical pending calls must drain one at a time")
	assert.Equal(t, 1, provider.CallCount(),
		"all 8 calls came from one answer; the repetition stop ends the turn without another provider round")
	assert.Contains(t, turn.resp,
		"I stopped this turn: I called `fetch_url` with the same arguments 8 times in a row without making progress.")
	assert.Contains(t, turn.resp, "Tell me how you would like to proceed, or ask me to try a different approach.")

	events := eventLog.snapshot()
	wantIDs := []string{"rep-1", "rep-2", "rep-3", "rep-4", "rep-5", "rep-6", "rep-7", "rep-8"}
	assert.Equal(t, wantIDs, togetherEventIDs(events, EventKindToolExecStart, map[string]bool{
		"rep-1": true, "rep-2": true, "rep-3": true, "rep-4": true,
		"rep-5": true, "rep-6": true, "rep-7": true, "rep-8": true,
	}), "the eight identical calls keep reply order in start events: %s", togetherEventsString(events))
	warn, ok := togetherEndEvent(events, "rep-4")
	require.True(t, ok, "the fourth identical call must have an end event")
	assert.Contains(t, warn.result, `called "fetch_url" with these exact arguments 4 times in a row`,
		"the model must be warned at the 4th identical success; got: %s", warn.result)
}

func togetherApprovalOscillation(t *testing.T) {
	calls := make([]providers.ToolCall, 0, 10)
	for i := 0; i < 10; i++ {
		name := "osc_create"
		if i%2 == 1 {
			name = "osc_delete"
		}
		calls = append(calls, providers.ToolCall{
			ID:       name + "-" + string(rune('a'+i)),
			Function: &providers.FunctionCall{Name: name, Arguments: `{}`},
		})
	}
	provider := testutil.NewScenario().WithToolCalls(calls).WithText("stopping the loop")
	al := newRepeatStopLoop(t, provider)
	create := &countingOKStubTool{name: "osc_create"}
	del := &countingOKStubTool{name: "osc_delete"}
	al.RegisterTool(create)
	al.RegisterTool(del)
	togetherSetPolicies(t, al, map[string]config.ToolPolicy{
		"osc_create": config.ToolPolicyAllow,
		"osc_delete": config.ToolPolicyAllow,
	})
	sub := al.SubscribeEvents(128)
	defer al.UnsubscribeEvents(sub.ID)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the turn must finish after the breaker refuses the fifth cycle")
	require.NoError(t, turn.err)
	assert.Equal(t, "stopping the loop", turn.resp)

	assert.Equal(t, int32(5), create.calls.Load(), "create runs five times (it starts the fifth cycle)")
	assert.Equal(t, int32(4), del.calls.Load(), "delete runs four times — the fifth is refused before dispatch")
	skipped := 0
	for _, evt := range collectEventStream(sub.C) {
		if evt.Kind != EventKindToolExecSkipped {
			continue
		}
		payload, ok := evt.Payload.(ToolExecSkippedPayload)
		if !ok || payload.Tool != "osc_delete" {
			continue
		}
		assert.Contains(t, payload.Reason, "repetition of the same 2-call cycle",
			"the breaker refusal must name the repeated cycle")
		skipped++
	}
	assert.Equal(t, 1, skipped, "exactly one call is refused as the fifth cycle")
}

func togetherApprovalSameRoundGoal(t *testing.T) {
	provider := &offerGateCaptureProvider{responses: []*providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{
			scriptedToolCall("call_goal_b10", tools.SetGoalToolName,
				`{"definition":"Plan a weekly schedule","criteria":[`+
					`{"text":"a schedule exists","judgment":"boolean"}],`+
					`"assessment":{"clarity":"clear"}}`),
			scriptedToolCall("call_ask_b10", tools.AskUserQuestionToolName,
				`{"questions":[{"header":"Placeholder","question":"Placeholder question - not used",`+
					`"options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]}`),
		}},
		{Content: "working on it now"},
	}}
	al, _ := newGoalLoopTestLoop(t, provider, nil)
	agentInst, ok := al.GetRegistry().GetAgent("native-agent")
	require.True(t, ok, "native-agent not registered")
	allowGoalToolsPolicy(agentInst)
	store, sid := newGoalTestSession(t, al, agentInst.ID)
	setActiveGoalRecordless(t, store, sid, "goal-ask-after-set-goal-b10", "plan my week")
	al.SetAskUserRegistry(newTestAskUserRegistry(t, store))

	opts := processOptions{
		SessionKey: "together-b10-goal-session", Channel: "webchat", ChatID: "c1",
		UserMessage:     "plan my week",
		TranscriptStore: store, TranscriptSessionID: sid,
		DefaultResponse: "done", UserInitiated: true,
	}
	ts := newTurnState(agentInst, opts, al.newTurnEventScope(agentInst.ID, opts.SessionKey))
	result, err := al.runTurn(context.Background(), ts)
	require.NoError(t, err)
	assert.NotEqual(t, TurnEndStatusParked, result.status,
		"a placeholder ask trailing a successful set_goal must never park the turn (spec B10 same-round goal)")
	assert.Equal(t, "working on it now", result.finalContent,
		"the turn must continue to its normal final response")

	rec := mustActiveGoalRecord(t, sid)
	require.NotEmpty(t, rec.Criteria, "the set_goal call itself must still succeed and register the record")
	assert.Equal(t, 0, rec.QuestionRoundsUsed,
		"the refused ask must not spend the question-round budget")
	secondMsgs, _, ok := provider.request(1)
	require.True(t, ok, "the turn must reach a second provider request after the refusal")
	askResult, found := toolResultFor(secondMsgs, "call_ask_b10")
	require.True(t, found, "the refused ask must have a paired tool result")
	assert.Contains(t, askResult, "AskUserQuestion was not called",
		"the refusal result must say the ask was not called")
	assert.Contains(t, askResult, "already registered the goal record with set_goal",
		"the refusal result must name the successful set_goal as the reason")
}

func togetherApprovalVerifierCapsSerial(t *testing.T) {
	const (
		markerA = "TOGETHER-B10-VERIFIER-A-6f1"
		markerB = "TOGETHER-B10-VERIFIER-B-6f2"
	)
	server, gate := togetherGatedHTTP(t, map[string]string{"/a": markerA, "/b": markerB})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("verifier-a", server.URL+"/a"),
		togetherFetchCall("verifier-b", server.URL+"/b"),
	}).WithText("done-verifier")
	al, _ := togetherHomeLoop(t, provider)
	registerTogetherFetchTool(t, al)
	vb := NewVerifierBudget(5, 0, 0, 0)
	togetherBudgetForNextTurn(t, al, vb)
	eventLog := newTogetherEventLog(t, al, nil)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	if _, ok := waitTogetherPaths(gate, []string{"/a"}, togetherAbsenceWindow+togetherSettleWait); !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the first verifier call /a to enter; entered instead: %v", gate.enteredPaths())
	}
	deadline := time.After(togetherAbsenceWindow)
watchSecond:
	for {
		select {
		case p := <-gate.enteredC:
			if p == "/b" {
				_, _, _, maxActive := gate.snapshot()
				gate.releaseAll()
				turn.wait(togetherSettleWait)
				t.Fatalf("verifier budget present: /b entered while /a was still open (maxActive=%d); spec B10 says verifier caps remain serial", maxActive)
			}
		case <-deadline:
			break watchSecond
		}
	}
	gate.releaseOne("/a")
	if _, ok := waitTogetherFinishedPath(gate, "/a", togetherSettleWait); !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the first verifier call /a to finish; finished: %v", gate.finishedPaths())
	}
	if _, ok := waitTogetherPaths(gate, []string{"/b"}, togetherSettleWait); !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the second verifier call /b to run after /a finished; entered: %v", gate.enteredPaths())
	}
	gate.releaseOne("/b")
	require.True(t, turn.wait(togetherSettleWait), "the verifier turn must finish after both calls run")
	require.NoError(t, turn.err)

	togetherAssertOwnResult(t, provider, "verifier-a", markerA, markerB)
	togetherAssertOwnResult(t, provider, "verifier-b", markerB, markerA)
	assert.Equal(t, 2, vb.ToolCalls(), "both verifier calls are charged")
	_, _, _, maxActive := gate.snapshot()
	assert.Equal(t, 1, maxActive, "verifier budget present: serial execution keeps one body open at a time (spec B10)")
	events := eventLog.snapshot()
	endA := togetherEventIndex(events, EventKindToolExecEnd, "verifier-a")
	startB := togetherEventIndex(events, EventKindToolExecStart, "verifier-b")
	require.GreaterOrEqual(t, endA, 0, "verifier-a has an end event: %s", togetherEventsString(events))
	require.GreaterOrEqual(t, startB, 0, "verifier-b has a start event: %s", togetherEventsString(events))
	assert.Less(t, endA, startB, "verifier caps remain serial: verifier-b must start only after verifier-a's end settles (spec B10): %s", togetherEventsString(events))
}
