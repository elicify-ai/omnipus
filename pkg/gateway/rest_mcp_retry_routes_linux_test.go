//go:build linux

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// A successful temporary connection must not hide a failed normal connection.
func TestMCPRetryReportsFailedNormalConnect(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	root := filepath.Join(work, "honest-answer")
	cfg := retryCfg(t, root, "test-only", 0, false)
	retryConfigure(t, api, "honest-answer", cfg, true)
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "honest-answer", "/test"))
	require.False(t, answer.Success, "a test answer is not proof of a live connection: %s", answer.Message)
	require.Equal(t, "The server answered the test, but Omnipus could not connect it afterwards.", answer.Message)
	require.NotContains(t, answer.Message, "Choose Retry again")
	status, _, _ := api.agentLoop.MCPServerStatus("honest-answer")
	require.NotEqual(t, "connected", status)
	require.Len(t, retryEvents(t, root, "start"), 2, "one Retry test and one failed normal start")
}

// Exercise removal through HTTP, including cancellation and persisted state.
func TestMCPRetryRouteRemovalCancelsBeforeDeleting(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	root := filepath.Join(work, "remove-running")
	finished := make(chan struct{})
	answers := make(chan *httptest.ResponseRecorder, 1)
	t.Cleanup(func() {
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Error("Retry route still running after fixture cleanup")
		}
	})
	cfg := retryCfg(t, root, "serve", 30*time.Second, true)
	retryConfigure(t, api, "remove-running", cfg, true)
	cache := retrySeed(t, api.homePath, "remove-running", true)
	before := retryLiveCount(root, "helper")
	require.Equal(t, 0, before, "fresh fixture has no helpers before Retry")
	go func() { defer close(finished); answers <- retryRoute(api, http.MethodPost, "remove-running", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, root, "initialize")) == 1 }, 5*time.Second, "running Retry handshake")
	require.Equal(t, before+1, retryLiveCount(root, "helper"), "control must observe a real running helper")
	started := time.Now()
	removed := retryRoute(api, http.MethodDelete, "remove-running", "")
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	require.Less(t, time.Since(started), time.Second, "removal must cancel, not wait for a 20-second lock")
	require.Equal(t, 0, retryLiveCount(root, "start"), "removal returned before its Retry program ended")
	require.Equal(t, before, retryLiveCount(root, "helper"), "removal returned before its helper ended")
	select {
	case recorder := <-answers:
		answer := retryResponse(t, recorder)
		require.False(t, answer.Success)
		require.Contains(t, answer.Message, "was removed")
	case <-time.After(5 * time.Second):
		t.Fatal("removal returned but Retry did not stop promptly; cancellation must precede deletion")
	}
	check := func() {
		_, err := os.Lstat(filepath.Dir(cache.NPM))
		require.ErrorIs(t, err, os.ErrNotExist, "removed server cache reappeared")
		_, exists := api.agentLoop.MCPServersSnapshot()["remove-running"]
		require.False(t, exists, "deleted entry reappeared")
		data, readErr := os.ReadFile(filepath.Join(api.homePath, "config.json"))
		require.NoError(t, readErr)
		var persisted config.Config
		require.NoError(t, json.Unmarshal(data, &persisted))
		_, stored := persisted.Tools.MCP.Servers["remove-running"]
		require.False(t, stored, "persisted deleted entry reappeared")
		require.Equal(t, 0, retryLiveCount(root, "start"), "removed Retry process still running")
		require.Equal(t, before, retryLiveCount(root, "helper"), "Retry left a helper beyond the pre-Retry count")
		require.Len(t, retryEvents(t, root, "start"), 1, "no later connecting pass is allowed")
	}
	check()
	time.Sleep(150 * time.Millisecond)
	check()
}

func TestMCPRetryReleasesOwnedFolderBeforeNormalConnect(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "release-before-connect")
	cfg := retryCfg(t, root, "serve", 80*time.Millisecond, false)
	retryConfigure(t, api, "release-before-connect", cfg, true)
	started := time.Now()
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "release-before-connect", "/test"))
	require.True(t, answer.Success, answer.Message)
	require.Less(t, time.Since(started), 2*time.Second, "normal connect must not wait on the Retry's own lock")
	status, count, reason := api.agentLoop.MCPServerStatus("release-before-connect")
	require.Equal(t, "connected", status, reason)
	require.Equal(t, 2, count)
	require.NotNil(t, answer.Tools)
	require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	starts := retryEvents(t, root, "start")
	ends := retryEvents(t, root, "end")
	require.Len(t, starts, 2, "one throwaway test then one real connected program")
	require.Len(t, ends, 1, "Retry process ended; normal program remains connected")
	var first, second int64
	for _, e := range starts {
		if e.PID == ends[0].PID {
			first = e.At
		} else {
			second = e.At
		}
	}
	require.NotZero(t, first)
	require.NotZero(t, second)
	require.Less(t, first, ends[0].At)
	require.LessOrEqual(t, ends[0].At, second, "first process must end before connecting pass starts: starts=%+v ends=%+v", starts, ends)
	t.Logf("actual start/end intervals: starts=%+v ends=%+v", starts, ends)
}
