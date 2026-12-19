// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// askuser_restart_1229_test.go — #1229 restart row: the waiting state of a
// parked AskUserQuestion must be TRUE after a gateway-side restart, and
// answering the card must continue the turn.
//
// The row drives the real production path end to end (the through-the-bus
// harness of ask_user_resume_through_bus_test.go), then simulates the restart
// with the established in-package pattern (i1_r1_origin_triggers_test.go): a
// fresh boot epoch, a REOPENED lifecycle store, and the real boot sweep
// (SteerBootRecovery.Run). The ask registry is rebuilt empty and re-armed
// from the durable record exactly as gateway_boot.go does at boot
// (askReg.RearmSession per session) — the registry is in-process state that
// dies with the process; the durable pending record is what survives.
//
// Oracles derive from the #1229 target behaviour and the askuser spec §0.2
// resume contract, never from observed implementation behaviour: after the
// restart the card is still pending, the stored tool call is still parked
// (the sweep must not settle a waiting call), and the submitted answer drives
// a second LLM turn whose prompt carries the §0.2 resume message. If the park
// cannot be resumed after the restart, this row is the finding — it is a
// guard, not a fix.
package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// storedAskCall returns the stored AskUserQuestion tool call of the session
// transcript, failing loudly when the transcript carries none.
func storedAskCall(t *testing.T, store *session.UnifiedStore, sid string) session.ToolCall {
	t.Helper()
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err, "read transcript")
	for i := range entries {
		for j := range entries[i].ToolCalls {
			if entries[i].ToolCalls[j].Tool == tools.AskUserQuestionToolName {
				return entries[i].ToolCalls[j]
			}
		}
	}
	t.Fatalf("no AskUserQuestion tool call stored in transcript of %s — the park never reached the durable transcript", sid)
	return session.ToolCall{}
}

// waitForStoredAskCallStatus polls until the stored AskUserQuestion tool call
// carries wantStatus and returns it. The transcript settle write happens after
// the tool's CreatePending inside the turn, so a poll avoids racing the turn's
// own bookkeeping.
func waitForStoredAskCallStatus(t *testing.T, store *session.UnifiedStore, sid, wantStatus string, timeout time.Duration) session.ToolCall {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if tc := storedAskCall(t, store, sid); tc.Status == wantStatus {
			return tc
		}
		time.Sleep(10 * time.Millisecond)
	}
	tc := storedAskCall(t, store, sid)
	t.Fatalf("stored AskUserQuestion tool call has status %q, want %q within %s — the park's stored record is not the shape #1229 describes",
		tc.Status, wantStatus, timeout)
	return tc
}

// TestAskUser_ParkSurvivesGatewayRestart_AndAnswerContinuesTurn: a chat-target
// turn parks on AskUserQuestion; the gateway side restarts (fresh boot epoch,
// reopened lifecycle store, real boot sweep, ask registry rebuilt and
// re-armed from the durable record); the card is still pending, the stored
// call is still parked, and the submitted answer drives a second LLM turn
// carrying the §0.2 resume message — a result is produced and the run goes on.
func TestAskUser_ParkSurvivesGatewayRestart_AndAnswerContinuesTurn(t *testing.T) {
	provider := &scriptChatProvider{
		scripted: []*providers.LLMResponse{
			// Call 1 (pre-restart): the AskUserQuestion door — parks the turn.
			e2eToolCallResponse("call_ask_1229", tools.AskUserQuestionToolName,
				`{"questions":[{"header":"Scope","question":"Single or multiplayer?",`+
					`"options":[{"label":"Single","description":"one player"},`+
					`{"label":"Multi","description":"two players"}]}]}`),
			// Call 2 (post-restart): the resume turn the answered card must
			// drive — a plain text reply proves the turn continued.
			e2eTextResponse("Continuing with Single player."),
		},
		fallback: "unexpected extra LLM call after the resume turn completed",
	}

	al, msgBus := newChatTargetAskUserLoop(t, provider)

	// Real messaging stores and a genuinely minted boot epoch from the very
	// start (the newSteerAL wiring): the park turn must run — and write its
	// lifecycle bookkeeping — against the same durable stores the restart
	// below reopens, exactly as one daemon process would own them.
	home := al.GetConfig().Agents.Defaults.Home
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	inbox := session.NewMessageInboxStore(filepath.Join(home, "session_messages"))
	al.SetSessionMessagingStores(inbox, lifecycle)
	epochDir := filepath.Join(home, "boot_epoch")
	require.NoError(t, os.MkdirAll(epochDir, 0o700), "boot epoch dir must exist before Mint (flock parent)")
	boot := session.NewBootEpochStore(epochDir)
	epoch, err := boot.Mint()
	require.NoError(t, err, "mint the genuine boot epoch")
	require.NotZero(t, epoch, "a genuine nonzero boot epoch (dispatch admission refuses 0)")
	al.SetBootEpochStore(boot)

	miaInst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "chat-target agent 'mia' must be registered")
	store := al.GetSessionStore()
	require.NotNil(t, store, "shared session store not available")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", miaInst.ID)
	require.NoError(t, err)
	sid := meta.ID

	// Pre-restart registry: the live registry that owns the pending card.
	reg := askuser.NewRegistry(store, &throughBusResumeDispatcher{msgBus: msgBus}, askuser.Options{})
	al.SetAskUserRegistry(reg)

	runCtx, runCancel := context.WithCancel(context.Background())
	t.Cleanup(runCancel)
	go func() { _ = al.Run(runCtx) }()

	require.NoError(t, msgBus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "chat-1229",
		SessionID:     sid,
		Content:       "Help me pick a single-player tetris game.",
		Sender:        bus.SenderInfo{CanonicalID: "webchat_user"},
		GatewayUserID: "daniel",
		Metadata:      map[string]string{"agent_id": "mia"},
	}))

	// (a) The park: first LLM call answered with the AskUserQuestion door,
	// the card is registered, and the STORED tool call is parked — the
	// durable shape #1229 describes. Without this instrument check the
	// post-restart assertions could pass vacuously.
	waitForLLMCallCount(t, provider, 1, busWaitBudget)
	pending := waitForPendingCard(t, reg, sid, busWaitBudget)
	stored := waitForStoredAskCallStatus(t, store, sid, "parked", busWaitBudget)
	require.Equal(t, "parked", stored.Status,
		"instrument: the parked call must be STORED as parked before the restart (the #1229 stored shape)")
	cardID := pending.CardID

	// (b) THE RESTART — the gateway-side restart pattern: fresh boot epoch
	// over the same home, lifecycle store REOPENED from disk, the real boot
	// sweep, then the ask registry rebuilt empty and re-armed from the
	// durable record (gateway_boot.go's per-session RearmSession). The
	// message bus is a harness constant: the loop under test keeps consuming
	// it, mirroring the resumed daemon process.
	ls := al.GetSessionLifecycleStore()
	boot2 := session.NewBootEpochStore(epochDir)
	_, err = boot2.Mint()
	require.NoError(t, err, "mint the post-restart boot epoch")
	reopened := session.NewLifecycleStore(ls.Dir())
	al.SetSessionMessagingStores(al.GetMessageInboxStore(), reopened)
	al.SetBootEpochStore(boot2)
	al.rebuildChannelSessionIndex()
	recovery := &SteerBootRecovery{
		Lifecycle:  reopened,
		Sessions:   al.GetSessionStore(),
		Inbox:      al.GetMessageInboxStore(),
		Classifier: NewSteerRecordClassifier(reopened, al.GetSessionStore()),
		BootEpoch:  boot2,
	}
	require.NoError(t, recovery.Run(context.Background()), "boot sweep after the simulated restart")

	// (c) The waiting state is TRUE after the restart: a fresh registry
	// re-armed from the durable record knows the card, and the boot sweep
	// did not settle the parked call into a terminal status.
	reg2 := askuser.NewRegistry(store, &throughBusResumeDispatcher{msgBus: msgBus}, askuser.Options{})
	require.NoError(t, reg2.RearmSession(sid), "gateway-boot re-arm of the persisted pending set")
	al.SetAskUserRegistry(reg2)

	pending2, ok := reg2.PendingForSession(sid)
	require.True(t, ok, "the parked card must still be pending after the restart — it is re-armed from the durable record")
	require.Equal(t, cardID, pending2.CardID, "the re-armed card is the same card the SPA renders")
	require.Equal(t, "parked", storedAskCall(t, store, sid).Status,
		"after the boot sweep the parked call must still be stored parked — settling a waiting call would falsify the waiting state (#1229)")

	// (d) The person answers the card on the RE-ARMED registry — the
	// server-side equivalent of the SPA's submit on the reloaded page.
	require.NoError(t, reg2.Submit(
		pending2.CardID, sid, "daniel",
		[]askuser.SubmittedAnswer{
			{Header: "Scope", Selected: []string{"Single"}},
		},
	), "the re-armed pending card must accept the answer after the restart")

	// (e) THE TURN CONTINUES: the resume message drives a SECOND LLM call
	// whose prompt carries the §0.2 correlated resume message for the card,
	// and the continuation lands in the durable transcript — a result is
	// produced and the run goes on.
	waitForLLMCallCount(t, provider, 2, busWaitBudget)
	msgs, ok := provider.lastMessages(2)
	require.True(t, ok, "second LLM call must have captured a prompt")
	foundResume := false
	for i := range msgs {
		if cardIDSeen, ok := askuser.ParseResumeCardID(msgs[i].Content); ok && cardIDSeen == cardID {
			foundResume = true
			break
		}
	}
	assert.True(t, foundResume,
		"the post-restart resume turn's prompt must carry the §0.2 correlated resume message for card_id=%s", cardID)

	// The second call STARTING is not the reply being SAVED: the reply is
	// persisted after the call returns. Wait on the real condition (the stored
	// conversation holds the exact reply) within the same budget — no sleep
	// of a fixed length, same assertion, same message. CA ruling 2026-12-18
	// 11:26Z (R2): the old single read raced the persist.
	continued := false
	deadline := time.Now().Add(busWaitBudget)
	for {
		entries, err := store.ReadTranscript(sid)
		require.NoError(t, err, "read transcript after the resumed turn")
		for i := range entries {
			if entries[i].Role == "assistant" && entries[i].Content == "Continuing with Single player." {
				continued = true
				break
			}
		}
		if continued || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.True(t, continued,
		"the resumed turn's reply must be persisted — the answer produced a result and the run went on after the restart")
}
