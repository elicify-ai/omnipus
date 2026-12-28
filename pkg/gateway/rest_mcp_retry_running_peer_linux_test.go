//go:build linux

package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const retryRunningPeerArg = "--retry-running-peer"

func init() {
	if len(os.Args) != 4 || os.Args[1] != retryRunningPeerArg {
		return
	}
	if err := runRetryRunningPeer(os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runRetryRunningPeer(root, cache string) error {
	retryEvent(root, "start")
	if got := os.Getenv("npm_config_cache"); cache == "" || got != cache {
		return fmt.Errorf("peer cache = %q, want %q", got, cache)
	}
	// Recreate the install on both starts so there is something left to clear
	// if a regression allows a third start or clears again after the second.
	if err := os.MkdirAll(filepath.Join(cache, "_npx"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(retryAttemptMarker(cache, os.Getpid()), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}

	input := bufio.NewReader(os.Stdin)
	line, err := input.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read initialize request: %w", err)
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(line, &request); err != nil {
		return err
	}
	var method string
	if err := json.Unmarshal(request["method"], &method); err != nil {
		return err
	}
	id := request["id"]
	if method != "initialize" || len(id) == 0 || string(id) == "null" {
		return fmt.Errorf("peer expected an initialize call, got method %q with id %s", method, id)
	}
	result := map[string]any{
		"protocolVersion": retryProtocol("unsupported"),
		"capabilities":    map[string]any{},
		"serverInfo":      map[string]string{"name": "retry-running-peer", "version": "1"},
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
		return err
	}
	retryEvent(root, "wrong-answer")
	// The peer does not self-exit after answering. A clean input close is the
	// only successful exit path; a forced stop cannot write this evidence.
	if _, err := io.Copy(io.Discard, input); err != nil {
		return fmt.Errorf("wait for input closure: %w", err)
	}
	retryEvent(root, "input-closed")
	return nil
}

// Accepted limit: a peer that answers unusably and exits on input closure
// gets one repeat per press, and no more.
func TestMCPRetryPageRepeatsUnusableRunningPeerOnlyOnce(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	const name = "unusable-running-peer"
	root := filepath.Join(work, name)
	cfg := retryCfg(t, root, "unsupported", 0, false)
	missing := cfg
	missing.Command = filepath.Join(work, "absent-normal-command")
	retryConfigure(t, api, name, missing, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, api.agentLoop.ReconcileMCP(ctx))
	status, _, _ := api.agentLoop.MCPServerStatus(name)
	require.Equal(t, "error", status, "normal start must fail before Retry can clear an install")

	cache := retrySeed(t, api.homePath, name, true)
	cfg.Args = []string{retryRunningPeerArg, root, cache.NPM}
	retryConfigure(t, api, name, cfg, true)
	retryLimits(t, 4*time.Second, time.Second, time.Second)
	logs := &redactionLogCapture{}
	previous := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(previous) })

	answer := retryResponse(t, retryRoute(api, http.MethodPost, name, "/test"))
	require.False(t, answer.Success)
	require.Equal(t, "connection failed: the server did not start or did not answer. Check its command, arguments and environment; details are in the server log.", answer.Message)

	starts := retryEvents(t, root, "start")
	require.Len(t, starts, 2, "one Retry press starts the peer twice, never a third time")
	sort.Slice(starts, func(i, j int) bool { return starts[i].At < starts[j].At })
	first, second := starts[0], starts[1]
	require.NotEqual(t, first.PID, second.PID, "starts must belong to two real processes")
	require.True(t, first.Install, "first start sees the unfinished install")
	require.False(t, second.Install, "the unfinished install is cleared before the second start")
	pids := []int{first.PID, second.PID}
	for _, kind := range []string{"wrong-answer", "input-closed"} {
		var observed []int
		for _, event := range retryEvents(t, root, kind) {
			observed = append(observed, event.PID)
		}
		require.ElementsMatch(t, pids, observed, "both peers must record %s once", kind)
	}
	require.Equal(t, 0, retryLiveCount(root, "start"), "both programs are gone when Retry answers")
	_, err := os.Lstat(filepath.Join(cache.NPM, "_npx", "marker"))
	require.ErrorIs(t, err, os.ErrNotExist, "the seeded unfinished install was removed")
	_, err = os.Lstat(retryAttemptMarker(cache.NPM, first.PID))
	require.ErrorIs(t, err, os.ErrNotExist, "the first peer's install was removed")
	retryMarker(t, retryAttemptMarker(cache.NPM, second.PID), strconv.Itoa(second.PID))
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")

	var causes []string
	for _, record := range logs.snapshot() {
		if record.message == "rest: mcp server test failed" && record.attrs["id"] == name {
			causes = append(causes, record.attrs["error"])
		}
	}
	wantCause := fmt.Sprintf("failed to connect: unsupported protocol version: %q", retryProtocol("unsupported"))
	require.Equal(t, []string{wantCause}, causes, "the log must give one protocol diagnosis for this server, not a timeout")
}
