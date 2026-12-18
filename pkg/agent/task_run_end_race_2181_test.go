package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// #2181 2(b) follow-up, CHECK F5 (CA ruling #cross-team 1583436185949315226,
// Q1 = A): a message left in an ended run's queue while another message
// revives the run first is not lost and gets no false error. It joins the
// revived run, as it would have a moment later.

const (
	runEndRaceQueued = "the message that was waiting in the ended run queue"
	runEndRaceWinner = "the later message that revived the run first"
)

// runEndGateProvider holds its first call until gate is closed and records
// every person text it is shown.
type runEndGateProvider struct {
	mu    sync.Mutex
	calls int
	seen  []string
	gate  chan struct{}
}

func (p *runEndGateProvider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	for _, m := range msgs {
		if m.Role == "user" {
			p.seen = append(p.seen, m.Content)
		}
	}
	p.mu.Unlock()
	if first {
		select {
		case <-p.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &providers.LLMResponse{Content: "noted"}, nil
}

func (*runEndGateProvider) GetDefaultModel() string { return "run-end-gate" }

func (p *runEndGateProvider) saw(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.seen {
		if strings.Contains(s, text) {
			return true
		}
	}
	return false
}

func (p *runEndGateProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func TestTaskRunEnd2181_AnotherReviveWins_QueuedMessageJoinsNoFalseError(t *testing.T) {
	al, _, parentID := newSR2181Loop(t, 0, false)
	sr2181Launch(t, al, parentID)
	helper := sr2181HelperSession
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(helper)
		if err != nil || !rec.Terminal() || al.getActiveTurnState(helper) != nil {
			return false
		}
		al.steering.mu.Lock()
		defer al.steering.mu.Unlock()
		return al.steering.terminalizing[normalizeSteeringScope(helper)] == nil
	}, 15*time.Second, 10*time.Millisecond, "SETUP: the helper's run ends and its closing hand-off is finished")

	gate := &runEndGateProvider{gate: make(chan struct{})}
	inst, ok := al.GetRegistry().GetAgent(sr2181HelperID)
	require.True(t, ok)
	inst.Provider = gate

	// A person's message accepted while the run was ending: in the run's
	// queue, with a chat to answer in.
	al.steering.prependItemsScope(helper, []steeringQueueItem{{
		message: providers.Message{Role: "user", Content: runEndRaceQueued},
		origin:  inputOrigin{gatewayUser: "mia", channel: "webchat", chatID: "chat-2181"},
	}})

	// The race: a later message revives the run after the queued one was
	// taken and before it is handed on.
	var winnerOK bool
	var winnerErr error
	runEndHandOnTestHook = func(sessionID string) {
		if sessionID != helper {
			return
		}
		winnerOK, winnerErr = al.reviveStoppedSession(context.Background(), helper,
			steer.Principal{Kind: steer.PrincipalKindHuman, ID: "mia"}, runEndRaceWinner, false)
	}
	t.Cleanup(func() { runEndHandOnTestHook = nil })

	te := al.taskExecutor
	if te == nil {
		te = &TaskExecutor{agentLoop: al}
	}
	te.settleRunEndInput(helper)
	runEndHandOnTestHook = nil
	require.NoError(t, winnerErr, "SETUP: the later message revives the run")
	require.True(t, winnerOK, "SETUP: the later message revives the run first")

	close(gate.gate)
	deadline := time.Now().Add(15 * time.Second)
	for (!gate.saw(runEndRaceWinner) || !gate.saw(runEndRaceQueued)) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !gate.saw(runEndRaceWinner) || !gate.saw(runEndRaceQueued) {
		al.steering.mu.Lock()
		queued := len(al.steering.queues[normalizeSteeringScope(helper)])
		finishing := -1
		if tr := al.steering.terminalizing[normalizeSteeringScope(helper)]; tr != nil {
			finishing = len(tr.finishingItems)
		}
		al.steering.mu.Unlock()
		var rows []string
		if entries, rerr := al.GetSessionStore().ReadTranscript(helper); rerr == nil {
			for _, e := range entries {
				c := e.Content
				if len(c) > 60 {
					c = c[:60]
				}
				rows = append(rows, e.Role+": "+c)
			}
		}
		t.Fatalf("F5: the queued message reaches the revived run (winner seen %v, queued seen %v, model calls %d, "+
			"left in queue %d, finishing buffer %d, run chat %q)", gate.saw(runEndRaceWinner), gate.saw(runEndRaceQueued),
			gate.count(), queued, finishing, rows)
	}

	// No false "not revived" error is sent to the person.
	quiet := time.After(time.Second)
	for {
		select {
		case m := <-al.bus.OutboundChan():
			require.NotEqual(t, "chat-2181", m.ChatID, "F5: no error is posted for a message that was handed on: %q", m.Content)
		case <-quiet:
			return
		}
	}
}
