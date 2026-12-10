// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Oracle: spec 00a3b7086, session-kind-vs-channel-spec.md FR-032/033/035
// (lines 778/780/788), table L (805), tool-running edge case (837), and
// be-report.md R3-T6. A person's Stop during a redirected connector turn's
// tool execution must withdraw the request and send L-1 exactly once before
// admitting the waiting human message. No reminder or later answer.
//
// Backpressure at the real outbound bus holds the end hook inside its L-1
// publication. The old execution must remain owned through that hook. This
// makes premature retirement observable without relying on who wins a race
// between the hook and a waiting message. No production routine is mocked.
import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	r3t6Instruction = "R3T6 instruction that a person stops while its tool runs"
	r3t6Waiting     = "R3T6 a person's later message waiting for that turn to finish"
	r3t6L1          = "Your instruction was stopped."
)

// The only fake is the model edge. The tool is run by the real turn engine;
// stopGateTool is the existing uncancellable, successful-tool fixture.
type r3t6Provider struct {
	toolName string
	calls    atomic.Int32
}

func (p *r3t6Provider) Chat(_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.calls.Add(1)
	for _, m := range messages {
		if m.Role == "user" && strings.Contains(m.Content, r3t6Waiting) {
			return &providers.LLMResponse{Content: "the waiting message's answer"}, nil
		}
	}
	if p.calls.Load() == 1 {
		return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: []providers.ToolCall{
			stopTurnToolCall("r3t6-tool-call", p.toolName),
		}}, nil
	}
	return nil, fmt.Errorf("R3-T6: stopped instruction unexpectedly called the model again")
}

func (p *r3t6Provider) GetDefaultModel() string { return "r3t6" }

type r3t6Admission struct {
	sessionID       string
	requestOpen     bool
	outputUnblocked bool
}

func TestR3T6_StopWhileTheTurnRunsWithdrawsBeforeTheWaitingMessage(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	gate := newStopGateTool("r3t6_gate")
	p := &r3t6Provider{toolName: gate.Name()}
	inst, ok := f.al.GetRegistry().GetAgent(addrReceiver)
	require.True(t, ok)
	inst.Provider = p
	cfg := f.al.GetConfig()
	if cfg.Sandbox.ToolPolicies == nil {
		cfg.Sandbox.ToolPolicies = make(map[string]string)
	}
	cfg.Sandbox.ToolPolicies[gate.Name()] = "allow"
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{gate.Name(): config.ToolPolicyAllow}})
	f.al.RegisterTool(gate)
	offerToolLevels(f.al.GetConfig(), gate.Name())
	t.Cleanup(gate.letGo)

	var hookCalls atomic.Int32
	var outputUnblocked atomic.Bool
	var requestID string
	firstAdmitted := make(chan string, 1)
	waitingAdmitted := make(chan r3t6Admission, 1)
	previous := ordinaryRedirectAdmittedTestHook
	t.Cleanup(func() { ordinaryRedirectAdmittedTestHook = previous })
	ordinaryRedirectAdmittedTestHook = func(id string) {
		if hookCalls.Add(1) == 1 {
			firstAdmitted <- id
			return
		}
		_, open := f.al.pendingRequests.Load(requestID)
		waitingAdmitted <- r3t6Admission{id, open, outputUnblocked.Load()}
	}

	require.NoError(t, f.al.redirectOrdinarySession(context.Background(), m.ID, r3t6Instruction, "telegram:42", connInst, chat1931))
	select {
	case id := <-firstAdmitted:
		require.Equal(t, m.ID, id, "R3-T6 instrument: the production admission hook saw the redirected Main")
	case <-time.After(10 * time.Second):
		t.Fatal("R3-T6 instrument: the redirected Main never reached the admission hook")
	}
	select {
	case <-gate.started:
	case <-time.After(10 * time.Second):
		t.Fatal("R3-T6 instrument: the real turn never entered the blocking tool")
	}
	captures := captures1931(t, f, m.ID)
	require.Len(t, captures, 1, "R3-T6 instrument: exactly one captured instruction")
	for id := range captures {
		requestID = id
	}
	require.Equal(t, int32(1), gate.execs.Load(), "R3-T6 instrument: one real tool is running")
	f.al.admission.mu.Lock()
	owner := f.al.admission.activeScopes[m.ID]
	var execution *executionDisposition
	if owner != nil {
		execution = owner.execution
	}
	f.al.admission.mu.Unlock()
	require.NotNil(t, execution, "R3-T6 instrument: the running tool has an execution owner")

	// Accept the Stop while the tool still holds; the tool returns success,
	// not context.Canceled. Stop does not discard the later message below.
	result, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t6"},
	})
	require.NoError(t, stopErr)
	require.NoError(t, result.RootErr, "R3-T6 instrument: the Stop was accepted, not unreachable")
	require.Empty(t, result.Report.Unreachable)

	// Hold the hook's actual outbound send, not a mock hook. Fill the real
	// bounded channel with identified fixture messages; no consumer runs yet.
	capacity := cap(f.bus.OutboundChan())
	require.Positive(t, capacity)
	require.Zero(t, len(f.bus.OutboundChan()), "R3-T6 instrument: no connector answer preceded the Stop")
	for i := 0; i < capacity; i++ {
		require.True(t, f.bus.TryPublishOutbound(bus.OutboundMessage{Channel: "r3t6-fixture", Content: "backpressure"}))
	}
	var unblock sync.Once
	releaseOutput := func() {
		unblock.Do(func() {
			outputUnblocked.Store(true)
			for i := 0; i < capacity; i++ {
				<-f.bus.OutboundChan()
			}
		})
	}
	t.Cleanup(releaseOutput)

	waitingCtx, cancelWaiting := context.WithCancel(context.Background())
	waitingDone := make(chan error, 1)
	go func() {
		defer close(waitingDone)
		_, _, runErr := f.al.processMessage(waitingCtx, bus.InboundMessage{
			Channel: "webchat", ChatID: "web-r3t6", Content: r3t6Waiting,
			SessionID: m.ID, GatewayUserID: "web-person-r3t6", UserInitiated: true,
			Sender:   bus.SenderInfo{CanonicalID: "web-person-r3t6"},
			Metadata: map[string]string{"agent_id": addrReceiver},
		})
		waitingDone <- runErr
	}()
	t.Cleanup(func() {
		cancelWaiting()
		releaseOutput()
		gate.letGo()
		select {
		case <-waitingDone:
		case <-time.After(10 * time.Second):
			t.Error("R3-T6 cleanup: waiting caller did not join")
		}
		await1931Requests(t, f.al)
	})
	gate.letGo()

	// settleRequest runs before L-1's blocked send. If admission wins on the
	// broken parent, it can instead clear the old stop record: report that
	// outcome as the same ordering violation, not as a timing adjustment.
	require.Eventually(t, func() bool {
		_, open := f.al.pendingRequests.Load(requestID)
		return !open || len(waitingAdmitted) != 0
	}, 10*time.Second, 20*time.Millisecond, "R3-T6: the stopped request must be withdrawn before the waiting admission")
	select {
	case early := <-waitingAdmitted:
		t.Fatalf("R3-T6: waiting message admitted before the end hook finished: request_open=%v output_unblocked=%v", early.requestOpen, early.outputUnblocked)
	default:
	}
	execution.mu.Lock()
	turnRan, turnErr := execution.turnRan, execution.turnErr
	execution.mu.Unlock()
	require.True(t, turnRan, "R3-T6 instrument: the stopped execution really ran")
	require.NoError(t, turnErr, "R3-T6 instrument: the tool-running turn ended normally, not through an error hook")
	select {
	case <-execution.done:
		t.Fatal("R3-T6: execution retired before its end hook finished sending L-1; a waiting human message can revive it too early")
	default:
	}

	releaseOutput()
	select {
	case next := <-waitingAdmitted:
		require.Equal(t, m.ID, next.sessionID)
		require.False(t, next.requestOpen, "R3-T6: request withdrawn before waiting message admission")
		require.True(t, next.outputUnblocked, "R3-T6: no new admission during the end hook's blocked publication")
	case <-time.After(10 * time.Second):
		t.Fatal("R3-T6: waiting human message was not admitted after the hook completed")
	}
	select {
	case runErr := <-waitingDone:
		require.NoError(t, runErr, "R3-T6: waiting message completes after the stopped turn is settled")
	case <-time.After(10 * time.Second):
		t.Fatal("R3-T6: waiting message never completed")
	}
	await1931Requests(t, f.al)

	var connector []bus.OutboundMessage
	for len(f.bus.OutboundChan()) != 0 {
		out := <-f.bus.OutboundChan()
		if out.Channel == connInst {
			connector = append(connector, out)
		}
	}
	require.Len(t, connector, 1, "R3-T6: exactly one connector notice, no later instruction answer or L-0")
	require.Equal(t, chat1931, connector[0].ChatID)
	require.Equal(t, r3t6L1, connector[0].Content, "R3-T6 / table L: byte-exact L-1")
	stored, found, ledgerErr := f.al.RequestLedger().Get(m.ID, requestID)
	require.NoError(t, ledgerErr)
	require.True(t, found)
	require.True(t, stored.Discarded, "R3-T6 / FR-035: the original request is durably withdrawn")
	require.Zero(t, pendingR2RegistryCount(f.al), "R3-T6: no request remains eligible for a later answer")
	for len(f.bus.InboundChan()) != 0 {
		in := <-f.bus.InboundChan()
		require.NotEqual(t, "1", in.Metadata[requestReminderMetadataKey], "R3-T6 / FR-033: no reminder after a person's Stop")
	}
}
