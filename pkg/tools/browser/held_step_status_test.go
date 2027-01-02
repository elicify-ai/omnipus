package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	heldLeaseReasonWithJim = "another turn (jim) is currently driving this browser tab and did not finish within " +
		"the wait budget — retry this call"
	heldLeaseResultWithJim = `browser_click: {"deferred":true,"reason":"` + heldLeaseReasonWithJim + `"}`
)

func heldClickTestPage(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<button id="btn" onclick="window.clicks = (window.clicks || 0) + 1; this.textContent = 'Clicked'">Add</button>`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func heldEvalString(t *testing.T, registry *tools.ToolRegistry, js string) string {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": js})
	require.NotNil(t, res)
	require.False(t, res.IsError, "browser_evaluate must succeed; got: %s", res.ForLLM)
	got, ok := decodeJSON(t, res.ForLLM)["result"].(string)
	require.True(t, ok, "browser_evaluate's result must be the JS string; got: %s", res.ForLLM)
	return got
}

// When another turn holds the write lease until the wait budget runs out, the
// result is also a non-error deferral, with the lease wording and a gate name
// that is not the control gate's.
func TestHeldStepStatus_LeaseContentionDeferralCarriesLeaseGate(t *testing.T) {
	installFakeLeaseClock(t)
	registry, mgr := newPermissiveRegistry(t, controlTestCfg(t))
	mgr.cfg.LeaseWait = 50 * time.Millisecond
	release, ok, holder := mgr.acquireWrite(context.Background(), testKey, testOwner, "jim")
	require.True(t, ok, "SETUP: jim must take the write lease (holder %q)", holder)
	t.Cleanup(release)

	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#btn"})
	require.NotNil(t, res)
	assert.False(t, res.IsError, "a lease deferral is not a failure; got: %s", res.ForLLM)
	assert.Equal(t, heldLeaseResultWithJim, res.ForLLM, "the agent's answer stays word for word")
	require.NotNil(t, res.Deferred, "the lease deferral must carry the structural deferral the engine reads")
	assert.NotEmpty(t, res.Deferred.Gate)
	assert.NotEqual(t, "browser_control", res.Deferred.Gate,
		"another turn's lease is not 'a person is driving' and must not be counted as one")
	assert.Equal(t, heldLeaseReasonWithJim, res.Deferred.Reason)
}

// On a real page: a click held behind another turn's write lease does not touch
// the page; once the lease is free, the next click works and changes the page.
func TestHeldStepStatus_LeaseReleasedNextClickCompletes(t *testing.T) {
	registry, mgr := parityRegistry(t)
	mgr.cfg.LeaseWait = 80 * time.Millisecond
	page := heldClickTestPage(t)
	parityNavigate(t, registry, page.URL)

	release, ok, holder := mgr.acquireWrite(context.Background(), testKey, testOwner, "jim")
	require.True(t, ok, "SETUP: jim must take the write lease (holder %q)", holder)
	t.Cleanup(release)

	held := parityExec(t, registry, "browser_click", map[string]any{"selector": "#btn"})
	require.NotNil(t, held)
	require.False(t, held.IsError, "got: %s", held.ForLLM)
	require.Equal(t, heldLeaseResultWithJim, held.ForLLM)

	release()
	assert.Equal(t, "0", heldEvalString(t, registry, "String(window.clicks || 0)"),
		"the deferred click must not have touched the page")

	done := parityExec(t, registry, "browser_click", map[string]any{"selector": "#btn"})
	require.NotNil(t, done)
	require.False(t, done.IsError, "after the lease is free the click must work; got: %s", done.ForLLM)
	assert.Equal(t, true, decodeJSON(t, done.ForLLM)["success"])
	assert.Equal(t, "1", heldEvalString(t, registry, "String(window.clicks || 0)"))
	assert.Equal(t, "Clicked", heldEvalString(t, registry, "document.getElementById('btn').textContent"))
}
