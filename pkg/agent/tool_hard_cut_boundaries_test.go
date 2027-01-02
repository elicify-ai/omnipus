package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

// The hard cut has already been requested; this bound excludes the ordinary
// grace period. A stalled publication or receipt is held for the whole bound.
const toolHardCutBound = time.Second

type toolHardCutFixture struct {
	*uat6cTranscriptFixture
	ex              *agentLoopRunTurnToolsExecute
	bus             *EventBus
	live            EventSubscription
	turn, operation context.Context
	providerResult  <-chan error
}

// Stand-in at the provider boundary. The fixture actually starts this call
// using the separately registered provider context, not the turn context.
type hardCutHeldProvider struct{ entered chan struct{} }

func (*hardCutHeldProvider) GetDefaultModel() string { return "held-hard-cut-provider" }

func (p *hardCutHeldProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	close(p.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}

func newToolHardCutFixture(t *testing.T) *toolHardCutFixture {
	t.Helper()
	f := newUAT6cTranscriptFixture(t)
	turn, cancelTurn := context.WithCancel(t.Context())
	t.Cleanup(cancelTurn)
	// Use a sibling context so cancelling the turn alone cannot satisfy both
	// checks. This is the in-flight provider cancellation slot.
	operation, cancelOperation := context.WithCancel(t.Context())
	t.Cleanup(cancelOperation)
	f.ts.setTurnCancel(cancelTurn)
	f.ts.setProviderCancel(cancelOperation)
	ex := f.execution()
	ex.rx.ctx = turn
	ex.rx.rr.rq.ri.cfg = config.DefaultConfig()
	bus := NewEventBus()
	ex.rx.rr.rq.ri.rf.rt.al.eventBus = bus
	t.Cleanup(bus.Close)
	provider := &hardCutHeldProvider{entered: make(chan struct{})}
	providerResult, providerJoined := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() {
		cancelOperation()
		uat6cReceive(t, providerJoined, "join held provider call")
	})
	go func() {
		defer close(providerJoined)
		_, err := provider.Chat(operation, nil, nil, provider.GetDefaultModel(), nil)
		providerResult <- err
	}()
	uat6cReceive(t, provider.entered, "provider call is active before the hard cut")
	return &toolHardCutFixture{uat6cTranscriptFixture: f, ex: ex, bus: bus, live: bus.Subscribe(16),
		turn: turn, operation: operation, providerResult: providerResult}
}

func (f *toolHardCutFixture) start() bool {
	started, stopped := f.ex.startCall(providers.ToolCall{ID: string(uat6cCall), Name: "bash"}, time.Now())
	return started && !stopped
}

// waitCancelledReceipt waits for the real cancelled receipt save to finish and
// for the store to confirm it. The live cancelled end is shown first and says
// nothing about disk; the checks below read the settled receipt, and a refused
// save fails the test here instead of leaving an older record on disk.
func (f *toolHardCutFixture) waitCancelledReceipt(t *testing.T) {
	t.Helper()
	started := f.ex.started
	require.NotNil(t, started, "the hard-cut call installed its outcome")
	uat6cReceive(t, started.endDone, "cancelled receipt write")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, f.store.WaitSaved(ctx, f.sid), "the cancelled receipt must be confirmed")
}

func (f *toolHardCutFixture) checkOutcome(t *testing.T) {
	t.Helper()
	require.NoError(t, f.ts.settleCancelledTool())
	var lifecycle []string
	for {
		select {
		case event := <-f.live.C:
			switch p := event.Payload.(type) {
			case ToolExecStartPayload:
				require.Equal(t, uat6cCall, p.ToolCallID)
				require.Equal(t, f.sid, p.SessionID)
				lifecycle = append(lifecycle, "start")
			case ToolExecEndPayload:
				require.Equal(t, uat6cCall, p.ToolCallID)
				require.Equal(t, f.sid, p.SessionID)
				require.True(t, p.IsError)
				require.True(t, p.Cancelled, "the only end must be a cancellation, not a success")
				lifecycle = append(lifecycle, "cancelled")
			}
		default:
			require.Equal(t, []string{"start", "cancelled"}, lifecycle, "live start precedes exactly one cancelled end")
			f.waitCancelledReceipt(t)
			calls := toolCallsFor(t, f.store, f.sid, uat6cCall)
			require.Len(t, calls, 1, "saved history contains one source for the live call")
			require.Equal(t, "cancelled", calls[0].Status)
			_, source := uat6cOnlyToolSource(t, f.store, f.sid)
			require.Equal(t, f.ts.turnID, source.TurnID, "saved call remains on the original turn")
			return
		}
	}
}

func hardCutWaitContexts(t *testing.T, f *toolHardCutFixture) {
	t.Helper()
	timer := time.NewTimer(toolHardCutBound)
	defer timer.Stop()
	turnDone, operationDone, providerResult := f.turn.Done(), f.operation.Done(), f.providerResult
	for turnDone != nil || operationDone != nil || providerResult != nil {
		select {
		case <-turnDone:
			turnDone = nil
		case <-operationDone:
			operationDone = nil
		case err := <-providerResult:
			require.ErrorIs(t, err, context.Canceled, "the already-running provider call must return cancellation")
			providerResult = nil
		case <-timer.C:
			t.Fatalf("hard cut did not cancel the turn and running provider within %s while the boundary was held: turn=%v provider=%v providerReturned=%t", toolHardCutBound, f.turn.Err(), f.operation.Err(), providerResult == nil)
		}
	}
	require.ErrorIs(t, f.turn.Err(), context.Canceled)
	require.ErrorIs(t, f.operation.Err(), context.Canceled)
}

func TestHardCutDoesNotWaitForToolStartPublicationOrReceipt(t *testing.T) {
	for _, boundary := range []string{"publication", "running receipt"} {
		t.Run(boundary, func(t *testing.T) {
			f := newToolHardCutFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			if boundary == "publication" {
				var once sync.Once
				held := release
				f.bus.SetSyncTap(func(event Event) {
					if p, ok := event.Payload.(ToolExecStartPayload); ok && p.ToolCallID == uat6cCall {
						once.Do(func() { close(entered); <-held })
					}
				})
			} else {
				// The existing encoder barrier pauses the real archive append
				// before any running receipt bytes can reach the filesystem.
				f.ex.recordArgs = map[string]any{"command": &uat6cDispatchJSONBarrier{entered: entered, release: release}}
			}
			startDone, cutDone := make(chan bool, 1), make(chan bool, 1)
			cutLaunched := false
			t.Cleanup(func() {
				if release != nil {
					close(release)
				}
				if startDone != nil {
					uat6cReceive(t, startDone, "join start after boundary release")
				}
				if cutLaunched && cutDone != nil {
					uat6cReceive(t, cutDone, "join cut after boundary release")
				}
			})
			go func(done chan<- bool) { done <- f.start() }(startDone)
			uat6cReceive(t, entered, "real start boundary is held")
			require.NoError(t, f.turn.Err(), "turn was not cancelled by fixture setup")
			require.NoError(t, f.operation.Err(), "provider was not cancelled by fixture setup")
			cutLaunched = true
			go func(done chan<- bool) { done <- f.ts.requestHardAbort() }(cutDone)
			hardCutWaitContexts(t, f)
			// The cut may settle the receipt asynchronously or wait to return;
			// only context cancellation has the fixed budget.
			close(release)
			release = nil
			started := uat6cReceive(t, startDone, "start decision after unblocking")
			startDone = nil
			require.False(t, started, "the held tool must not run after the hard cut")
			accepted := uat6cReceive(t, cutDone, "accepted hard cut")
			cutDone = nil
			require.True(t, accepted)
			f.checkOutcome(t)
		})
	}
}

func TestHardCutFullOrdinarySubscriberDoesNotBlockStartOrCancellation(t *testing.T) {
	f := newToolHardCutFixture(t)
	full := f.bus.Subscribe(1)
	f.bus.Emit(Event{Kind: EventKindToolExecStart}) // one harmless prefill; leave it unread
	<-f.live.C                                      // the independent observer starts with no fixture events
	require.Len(t, full.C, 1, "the ordinary subscriber is full before the real start")
	drops := f.bus.Dropped(EventKindToolExecStart)
	// Stop the stopwatch at the receipt encoder (after start fan-out but
	// before the disk write). 180 ms is below the important-event retry
	// window in review §3, which ordinary start delivery must not spend.
	atWrite, writeRelease := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseWrite := func() { releaseOnce.Do(func() { close(writeRelease) }) }
	f.ex.recordArgs = map[string]any{"command": &uat6cDispatchJSONBarrier{entered: atWrite, release: writeRelease}}
	started := make(chan bool, 1)
	startJoined := false
	t.Cleanup(func() {
		releaseWrite()
		if !startJoined {
			uat6cReceive(t, started, "join ordinary-subscriber start")
		}
	})
	go func() { started <- f.start() }()
	select {
	case <-atWrite:
	case <-time.After(180 * time.Millisecond):
		t.Fatal("an undrained ordinary subscriber delayed start past the nonblocking delivery budget")
	}
	releaseWrite()
	ok := uat6cReceive(t, started, "start with a full ordinary subscriber")
	startJoined = true
	require.True(t, ok)
	require.Equal(t, drops+1, f.bus.Dropped(EventKindToolExecStart), "the bus dropped the full subscriber's copy only")
	require.Len(t, full.C, 1)
	cut := make(chan bool, 1)
	go func() { cut <- f.ts.requestHardAbort() }()
	hardCutWaitContexts(t, f)
	require.True(t, uat6cReceive(t, cut, "hard cut with a full ordinary subscriber"))
	f.checkOutcome(t)
}

func TestHardCutLateOrdinaryToolSuccessCannotReplaceCancellation(t *testing.T) {
	f := newToolHardCutFixture(t)
	require.True(t, f.start())
	require.True(t, f.ts.requestHardAbort())
	hardCutWaitContexts(t, f)
	require.NoError(t, f.ts.settleCancelledTool())
	f.waitCancelledReceipt(t)
	before := f.archiveBytes(t)
	f.ex.tcRecord = uat6cCompletedCall("success")
	require.ErrorIs(t, f.ex.recordAdmittedTranscript(), context.Canceled, "late success cannot be admitted after the cut")
	require.Equal(t, before, f.archiveBytes(t), "late success must not change the durable receipt")
	f.checkOutcome(t)
}
