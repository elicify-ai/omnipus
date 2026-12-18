package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
)

// #2181 CHECK OPEN-2 (commits 6+7): the chat-intake revive
// (steering.go::enqueueSteeringFromMessage) passes no chat-row text, so when
// it writes a new chat row, that row shows the message itself. The #1231
// tests all name the newest saved row and so never write a new row; here the
// message carries no saved row id, so the revive must write one.
func TestMessageToStoppedHelper_NoSavedRow_NewRowShowsTheMessage_2181(t *testing.T) {
	al, prov, parentID := newSR2181Loop(t, 2 /* parks: the helper's first turn and the revived turn */, false)
	sr2181Launch(t, al, parentID)
	prov.awaitEntered2181(t, 1, "the helper's first turn")
	sr2181StopHalf(t, al, parentID)
	sr2181AwaitLanded(t, al)

	const msg = `r2181-intake-no-row: just reply "ok" and stop.`
	require.NoError(t, al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "chat-" + sr2181HelperSession,
		Content:       msg,
		SessionID:     sr2181HelperSession,
		SessionKey:    "agent:" + sr2181HelperID + ":session:" + sr2181HelperSession,
		GatewayUserID: "r2181-user",
	}), "SETUP: the send was refused before reaching the revive path")

	prov.awaitEntered2181(t, 2, "the revived turn")
	prov.releaseAll()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return err == nil && rec.Terminal()
	}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the send")

	entries, err := al.GetSessionStore().ReadTranscript(sr2181HelperSession)
	require.NoError(t, err)
	var rows []string
	for _, e := range entries {
		if e.Role == "user" && strings.Contains(e.ID, "-instruction-") {
			rows = append(rows, e.Content)
		}
	}
	require.Equal(t, []string{msg}, rows,
		"OPEN-2: the revive writes one new chat row, and it shows the person's message itself")
}
