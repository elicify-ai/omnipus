//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

type imageAccountingChatProvider struct{ providers.LLMProvider }

func (p imageAccountingChatProvider) Chat(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition,
	model string, opts map[string]any,
) (*providers.LLMResponse, error) {
	res, err := p.LLMProvider.Chat(ctx, messages, defs, model, opts)
	if res != nil && err == nil {
		res.Usage = &providers.UsageInfo{PromptTokens: 700, CompletionTokens: 200, TotalTokens: 900}
	}
	return res, err
}

type imageCostRuntime struct {
	fakeRoomRuntime
	costMu sync.Mutex
	costs  []RoomTurnCost
}

func (r *imageCostRuntime) RoomTurnCost(cost RoomTurnCost) {
	r.costMu.Lock()
	defer r.costMu.Unlock()
	r.costs = append(r.costs, cost)
}

func TestA2CreateImageRecordingDoesNotChangeGroupCostOrLastChatModel(t *testing.T) {
	const room, pricePerChatCall = "picture-cost-fixture-room", 0.125
	picture := imagefixture.Picture(t, color.NRGBA{B: 137, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithProvider(t, nil, func(p providers.LLMProvider) providers.LLMProvider {
		return imageAccountingChatProvider{p}
	}, loopImageStep(loopImageCall("room-picture", "room-picture", "room-picture.png")), loopImageTerminal())
	runtime := &imageCostRuntime{}
	f.loop.SetRoomRuntime(runtime)
	f.loop.SetRoomCallPricer(func(_ string, _ providers.UsageInfo) float64 { return pricePerChatCall })
	meta := imageRecordingSession(t, f)
	meter := &roomCostMeter{al: f.loop, sessionID: meta.ID, inputs: 1, rooms: map[string]int{room: 1}}

	type snapshot struct {
		active, unpriced bool
		cost             float64
		model            string
		chatTokens       int
	}
	snap := func() snapshot {
		active := f.loop.liveTurnForSession(meta.ID)
		if active == nil || active.opts.roomCost != meter {
			return snapshot{}
		}
		_, cost, unpriced, _, _ := meter.snapshot()
		var total int
		if latest := active.GetLastUsage(); latest != nil {
			total = latest.TotalTokens
		}
		return snapshot{active: true, cost: cost, unpriced: unpriced, model: active.lastProducedModel, chatTokens: total}
	}
	before, after := make(chan snapshot, 1), make(chan snapshot, 1)
	require.NoError(t, f.loop.MountHook(NamedHook("fixture-read-room-accounting-around-image", loopImageToolGate{
		before: func(_ context.Context, call *ToolCallHookRequest) {
			if call.Tool == "create_image" {
				before <- snap()
			}
		},
		after: func(_ context.Context, call *ToolResultHookResponse) {
			if call.Tool == "create_image" {
				after <- snap()
			}
		},
	})))
	imageRecordingRunTurn(t, f, meta.ID, meter)
	assertLoopImageRequests(t, server, "room-picture")
	f.assertDisk(t, "room-picture.png", picture)
	f.assertCount(t, meta.ID, 1)
	first := loopImageAwait(t, before, "room meter before picture request")
	second := loopImageAwait(t, after, "room meter after recorded, saved picture and before next chat call")
	require.Equal(t, snapshot{active: true, cost: pricePerChatCall, model: "scripted-model", chatTokens: 900}, first,
		"positive control: the first actual chat-model call sets both the accounting and last-use instruments")
	assert.Equal(t, first, second, "T-49: no change in cost, unpriced status, last-used chat model or its token receipt")
	runtime.costMu.Lock()
	costs := append([]RoomTurnCost(nil), runtime.costs...)
	runtime.costMu.Unlock()
	require.Len(t, costs, 1, "no extra unpriced turn or interim unpriced report")
	assert.Equal(t, room, costs[0].RoomID)
	assert.Equal(t, meta.ID, costs[0].SessionID)
	assert.True(t, costs[0].Priced)
	assert.Equal(t, 2*pricePerChatCall, costs[0].CostUSD, "only the two chat-model calls, not the picture request")
}
