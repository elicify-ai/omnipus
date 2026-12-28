package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row42_RemovedCopyRefusesWithoutSavingPick(t *testing.T) {
	r := fe1979Removed(t)
	before := r.record(t)
	require.NotNil(t, before.IsolationCopyRemoved, "the fixture must really finish with its copy removed")
	p1, p2, calls := isolatedRefusalChoices2162(t, r)

	assertIsolatedPickRefused2162(t, r, p1, p2, before.Generation, calls)
}

func TestModelChoice2162Row42b_CopyRemovedAtRecheckRefusesBeforeSavingPick(t *testing.T) {
	previousHook := revivalRegisteredTestHook
	t.Cleanup(func() { revivalRegisteredTestHook = previousHook })
	r := fe1979Kept(t)
	before := r.record(t)
	require.Nil(t, before.IsolationCopyRemoved, "the first refusal check must see an intact copy")
	_, err := os.Stat(filepath.Join(r.copyDir, ".git"))
	require.NoError(t, err, "the helper's checkout must still exist at the start")
	p1, p2, calls := isolatedRefusalChoices2162(t, r)

	visits := 0
	revivalRegisteredTestHook = func(id string) {
		if id != r.childID {
			return
		}
		visits++
		// Check here, before rollback could conceal an early write of P2.
		saved := readIsolatedRefusalPick2162(t, r)
		assert.Equal(t, p1, saved, "inside the counted revival, before the second refusal check, the saved choice must still be P1")
		t.Logf("registered revival visit %d: saved pick %s/%s", visits, saved.Provider, saved.Model)
		markIsolatedCopyRemoved2162(t, r)
	}

	assertIsolatedPickRefused2162(t, r, p1, p2, before.Generation, calls)
	require.Equal(t, 1, visits, "this person message must reach the registered seam exactly once")
}

func isolatedRefusalChoices2162(t *testing.T, r *efRun) (session.ModelPick, session.ModelPick, *atomic.Int32) {
	t.Helper()
	p1 := session.ModelPick{Provider: choiceP1, Model: choiceX}
	p2 := session.ModelPick{Provider: choiceP2, Model: choiceY}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// efStart already proved the original run reached its provider. Let that
	// execution exit before arming a fresh counter, including the default stub.
	require.Empty(t, r.al.AwaitStoppedTurns(ctx, []string{r.childID}))
	calls := &atomic.Int32{}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "a refused wake must not call a model", http.StatusInternalServerError)
	}))
	t.Cleanup(peer.Close)
	require.NoError(t, r.al.MutateConfig(func(cfg *config.Config) error {
		for _, pick := range []session.ModelPick{p1, p2} {
			cfg.Providers = append(cfg.Providers, &config.ModelConfig{
				Provider: pick.Provider, Model: pick.Model, Models: []string{pick.Model}, Custom: true,
				Protocol: "openai-compatible", APIBase: peer.URL + "/v1",
			})
		}
		return nil
	}))
	for _, pick := range []session.ModelPick{p1, p2} {
		row, err := r.al.GetConfig().GetModelConfig(pick.Provider, pick.Model)
		require.NoError(t, err, "both model choices must be configured, not refused as unavailable")
		require.Equal(t, pick, session.ModelPick{Provider: row.Provider, Model: row.Model})
	}
	r.f.prov.script = func([]providers.Message, []providers.ToolDefinition) *providers.LLMResponse {
		calls.Add(1)
		return &providers.LLMResponse{Content: "unexpected model request"}
	}
	store := r.al.ResolveSessionStore(r.childID)
	require.NoError(t, store.SetMeta(r.childID, session.MetaPatch{ModelPick: &p1}))
	require.Equal(t, p1, readIsolatedRefusalPick2162(t, r), "the chat must start with P1 durably saved")
	return p1, p2, calls
}

func readIsolatedRefusalPick2162(t *testing.T, r *efRun) session.ModelPick {
	t.Helper()
	meta, err := r.al.ResolveSessionStore(r.childID).GetMeta(r.childID)
	require.NoError(t, err, "read the real helper chat metadata")
	return meta.ModelPick
}

func markIsolatedCopyRemoved2162(t *testing.T, r *efRun) {
	t.Helper()
	lifecycle := r.al.GetSessionLifecycleStore()
	mu := lifecycle.Lock(r.childID)
	mu.Lock()
	defer mu.Unlock()
	record, err := lifecycle.LoadLocked(r.childID)
	require.NoError(t, err)
	require.NotNil(t, record.Isolation)
	require.NotNil(t, record.Isolation.EndMark)
	// Supply only the durable result read by the second check. The real
	// cleanup cannot claim removal during a counted revival; never force that
	// mark or remove the fixture's checkout. The kept end is already settled,
	// so append the test journal fact rather than asking it to settle again.
	require.NoError(t, fileutil.AppendJSONL(filepath.Join(lifecycle.Dir(), r.childID+".jsonl"), map[string]any{
		"kind": session.JournalKindIsolationUpdate, "session_id": r.childID,
		"generation": record.Generation, "run_id": record.Isolation.EndMark.RunID,
		"copy_removed": session.IsolationCopyRemoved{Outcome: session.LifecycleCompleted, RemovedAt: time.Now().UTC()},
	}))
}

func assertIsolatedPickRefused2162(t *testing.T, r *efRun, p1, p2 session.ModelPick, generation int, calls *atomic.Int32) {
	t.Helper()
	msg := bus.InboundMessage{
		Channel: "webchat", ChatID: r.childID, SessionID: r.childID,
		Content: "Please continue the work", UserInitiated: true, OperatorPrompt: true,
		GatewayUserID: "finalend1979-owner", Sender: bus.SenderInfo{CanonicalID: "finalend1979-owner"},
		Metadata: map[string]string{
			"agent_id": testDefaultAgentID, "workspace_id": geRow17WSID,
			frameProviderKey: p2.Provider, frameModelKey: p2.Model,
		},
	}
	route, _, err := r.al.resolveMessageRoute(msg)
	require.NoError(t, err)
	handled, err := r.al.reviveInactiveInbound(route, msg)
	assert.False(t, handled, "the person's alternate pick must not wake this helper")
	var refusal *curatedTurnError
	assert.ErrorAs(t, err, &refusal, "the refusal must carry the chat line for the person")
	assert.Equal(t, fe1979PersonC3, userVisibleTurnError(err), "the refusal must be the exact #1979 C-3 person line")
	saved := readIsolatedRefusalPick2162(t, r)
	assert.Equal(t, p1, saved, "the refused wake must leave P1 saved")
	after := r.record(t)
	assert.Equal(t, generation, after.Generation, "the refusal must not dispatch a new generation")
	assert.Equal(t, session.LifecycleCompleted, after.State)
	requests := calls.Load()
	assert.Zero(t, requests, "no model request may reach the default or picked providers after refusal")
	t.Logf("after refusal: saved pick %s/%s; new model requests=%d", saved.Provider, saved.Model, requests)
}
