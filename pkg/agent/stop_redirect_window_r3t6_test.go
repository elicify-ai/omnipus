// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T6 (be-report.md Round 3, cr-2). A redirected Main connector turn is
// running (the model call stands in for tools still in progress). A person's
// Stop lands, and the turn then ends without an error. A human message is
// already waiting for the same Main.
//
// Oracle, spec 00a3b7086 (docs/internal/specs/session-kind-vs-channel-spec.md
// amendment, not this code):
//   - FR-032: the stop record decides, and only a stop accepted after the new
//     turn started counts. The error type does not decide.
//   - FR-033: a person's Stop withdraws the request and sends L-1,
//     "Your instruction was stopped." Never a reminder, never a later answer
//     of that instruction.
//   - Edge case: "The Stop lands while tools run and the turn then ends
//     normally, with or without text" is still case 1. The turn's text is
//     not published.
//   - The waiting human message is admitted only after that decision. The
//     be-report R3-T6 row: L-1 once, the request withdrawn, no reminder.
//
// The production seam ordinaryRedirectAdmittedTestHook (nil unless this test
// sets it, restored with t.Cleanup) fires when the redirected turn is
// admitted, so the Stop and the waiting message are placed then, not on a timer.
import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	r3t6Instruction = "R3T6 instruction that a person stops while it runs"
	r3t6Waiting     = "R3T6 a person typed this while that turn was still running"
	r3t6L1          = "Your instruction was stopped."
)

// r3t6Provider holds the redirected turn's one call, then records whether L-1
// was already queued when the waiting message's call started.
type r3t6Provider struct {
	mu            sync.Mutex
	n             int
	gate          chan struct{}
	secondStarted bool
	sawL1First    bool
	early         []bus.OutboundMessage
	bus           *bus.MessageBus
}

func (p *r3t6Provider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.n++
	n := p.n
	p.mu.Unlock()
	if n == 1 {
		<-p.gate
		return &providers.LLMResponse{Content: "the instruction's own text, which must not be published"}, nil
	}
	p.mu.Lock()
	p.secondStarted = true
	p.mu.Unlock()
	p.takeQueued()
	return &providers.LLMResponse{Content: "the waiting message's answer"}, nil
}

func (p *r3t6Provider) GetDefaultModel() string { return "r3t6" }

func (p *r3t6Provider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

// takeQueued drains outbound messages already queued at the moment the
// waiting message's turn starts. It does not wait.
func (p *r3t6Provider) takeQueued() {
	if p.bus == nil {
		return
	}
	for {
		select {
		case m := <-p.bus.OutboundChan():
			p.mu.Lock()
			p.early = append(p.early, m)
			if m.Content == r3t6L1 {
				p.sawL1First = true
			}
			p.mu.Unlock()
		default:
			return
		}
	}
}

func (p *r3t6Provider) startedSecond() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.secondStarted
}

func (p *r3t6Provider) sawL1() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sawL1First
}

func TestR3T6_StopWhileTheTurnRunsWithdrawsBeforeTheWaitingMessage(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)

	p := &r3t6Provider{gate: make(chan struct{}), bus: f.bus}
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Provider = p

	prev := ordinaryRedirectAdmittedTestHook
	t.Cleanup(func() { ordinaryRedirectAdmittedTestHook = prev })
	admitted := make(chan string, 1)
	ordinaryRedirectAdmittedTestHook = func(sessionID string) {
		select {
		case admitted <- sessionID:
		default:
		}
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	runErrCh := make(chan error, 1)
	go func() { runErrCh <- f.al.Run(runCtx) }()
	t.Cleanup(func() {
		cancelRun()
		select {
		case <-runErrCh:
		case <-time.After(5 * time.Second):
		}
	})

	require.NoError(t, f.al.redirectOrdinarySession(context.Background(), m.ID, r3t6Instruction, "telegram:42", connInst, chat1931),
		"R3-T6 arrange: the connector redirect starts")
	select {
	case got := <-admitted:
		require.Equal(t, m.ID, got, "R3-T6 arrange: the hook reports the Main that was admitted")
	case <-time.After(10 * time.Second):
		t.Fatal("R3-T6 arrange: the redirected turn was never admitted")
	}
	require.Eventually(t, func() bool { return p.count() >= 1 },
		10*time.Second, 20*time.Millisecond,
		"R3-T6 arrange: the redirected turn is inside its call")
	require.Equal(t, 1, pendingR2RegistryCount(f.al),
		"R3-T6 arrange: the admitted instruction is one open request")

	require.NoError(t, f.bus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "web-r3t6",
		Content:       r3t6Waiting,
		SessionID:     m.ID,
		UserInitiated: true,
		Sender:        bus.SenderInfo{CanonicalID: "web-person-r3t6"},
		Metadata:      map[string]string{"agent_id": addrReceiver},
	}), "R3-T6 arrange: a human message is waiting for the same Main")

	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t6"},
	})
	require.NoError(t, stopErr, "R3-T6: the person's Stop is accepted while the turn runs")
	close(p.gate)

	require.Eventually(t, func() bool { return p.startedSecond() },
		15*time.Second, 20*time.Millisecond,
		"R3-T6: the waiting human message is admitted")
	require.True(t, p.sawL1(),
		"R3-T6: the waiting message is admitted only after L-1 was already sent")

	// Anything still queued must not be a second L-1, a reminder, or L-0.
	extraL1 := 0
	if p.sawL1() {
		extraL1 = 1
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case out := <-f.bus.OutboundChan():
			if out.Content == r3t6L1 {
				extraL1++
			}
			require.NotContains(t, out.Content, "Redirect was not applied",
				"R3-T6 / FR-037: L-0 is not sent once the turn had started")
			require.NotEqual(t, "Stopped. Your instruction was not run.", out.Content,
				"R3-T6: a Stop after the turn started is L-1, not L-6")
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}
	require.Equal(t, 1, extraL1, "R3-T6 / table L: the connector is told L-1 exactly once")
	require.Equal(t, 0, pendingR2RegistryCount(f.al),
		"R3-T6 / FR-035: the request is withdrawn, so the registry is empty")

	reminder := false
	for {
		select {
		case in := <-f.bus.InboundChan():
			if in.Metadata[requestReminderMetadataKey] == "1" {
				reminder = true
			}
		default:
			require.False(t, reminder, "R3-T6 / FR-033: a person's Stop sends no reminder")
			return
		}
	}
}
