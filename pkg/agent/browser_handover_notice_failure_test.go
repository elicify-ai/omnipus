package agent

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
	"github.com/stretchr/testify/require"
)

func TestBrowserHandoverStorageFailureReachesModelWithReplyInstruction(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	cfg, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg.Enabled, cfg.Headless, cfg.TrustPathChrome = true, true, true
	cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
	cfg.ProfileDir, cfg.ExecPath = t.TempDir(), parityS022ChromePath(t)
	key, err := browser.ParseBrowsingKeyString(w.keyText())
	require.NoError(t, err)
	w.al.rewireBrowserManagerForKey(key, func(k browser.BrowsingKey) (*browser.BrowserManager, error) {
		mgr, err := browser.NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}))
		if err != nil {
			return nil, err
		}
		mgr.AttachPool(nil, k)
		return mgr, nil
	})
	w.allow(t, "browser_navigate", "browser_handover")
	offerToolLevels(w.al.GetConfig(), "browser_handover")

	const callID = "notice-storage-failure"
	const reason = "Confirm the delivery address on the page"
	const storageError = "test notice storage refused the write"
	var mu sync.Mutex
	var notices []browser.HandoverNotice
	browser.SetHandoverNoticeSink(func(n browser.HandoverNotice) error {
		mu.Lock()
		notices = append(notices, n)
		mu.Unlock()
		return errors.New(storageError)
	})
	t.Cleanup(func() { browser.SetHandoverNoticeSink(nil) })
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("open-delivery", "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall(callID, "browser_handover", fmt.Sprintf(`{"reason":%q,"person_asked":true}`, reason))}},
		{Content: "Please confirm the delivery address on the page.", FinishReason: "stop"},
	})
	sid := parityFireChatTurn(t, w.al, "Open the form and let me confirm the delivery address myself.")
	parityFireWaitTurnSettled(t, w.al, sid)

	mu.Lock()
	asked := append([]browser.HandoverNotice(nil), notices...)
	mu.Unlock()
	require.Len(t, asked, 1, "the real tool attempted to publish the request")
	require.Equal(t, sid, asked[0].ChatSessionID, "the attempted notice must belong to this chat")
	require.Equal(t, reason, asked[0].Reason)
	result := w.provider.resultForCall(sid, callID)
	const expected = "The person was not reached: " + storageError + ". Ask them yourself: conclude your turn and " +
		"tell them in your answer what to do in the browser and to write to you when it is done."
	require.Contains(t, result, expected, "the next model request must contain the approved failure sentence verbatim")
	require.NotContains(t, result, "the person was asked", "the failure must not also claim delivery")
}
