package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// #2305 §10 L882: the scheduled run's non-destructive shell call runs once
// without a question. The loopback server is only a network peer, not the tool.
func TestTrain3Fix1_AutoShellNetworkRunsWithoutCardInScheduledTask(t *testing.T) {
	shellTaskNoCard2305(t, false, true)
}

func shellTaskNoCard2305(t *testing.T, person, network bool) {
	t.Helper()
	pinNoKernelSandboxFor2181(t)
	const marker = "shell-task-output-2305"
	const probePath = "/task-shell-2305"
	callID := "nosandbox-shell"
	command := "touch notes/x"
	var requests atomic.Int32
	if network {
		t.Setenv("NO_PROXY", "127.0.0.1,localhost")
		t.Setenv("no_proxy", "127.0.0.1,localhost")
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != probePath {
				http.NotFound(w, r)
				return
			}
			requests.Add(1)
			_, _ = w.Write([]byte(marker))
		}))
		t.Cleanup(peer.Close)
		callID = "approval-shell"
		command = "curl -s --max-time 3 " + peer.URL + probePath
	}
	worker := l11263Script(l11263Call(callID, "bash", map[string]any{"command": command}), l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	file := filepath.Join(h.workDir, "notes", "x")
	if !network {
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
		require.NoFileExists(t, file)
	}
	if person {
		// Use the real main resolver to keep the live parent chain present.
		h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	}
	created := h.createTask(t, "")
	var ownChat string
	if person {
		h.startBoard(t, created)
		ownChat = h.awaitTaskRunSession(t, created.Id)
	} else {
		h.startScheduled(t, created)
	}
	final := h.awaitTask(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	if person {
		require.Equal(t, ownChat, final.SessionID)
	}
	result, ok := worker.result(callID)
	require.True(t, ok, "the worker receives an immediate result")
	if network {
		require.Equal(t, marker, strings.TrimSpace(result), "curl must return the actual response")
		require.EqualValues(t, 1, requests.Load(), "the peer must receive exactly one curl request")
	} else {
		require.FileExists(t, file, "touch must create the file")
	}
	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(final.SessionID)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, entry := range entries {
		for _, c := range entry.ToolCalls {
			if string(c.ID) == callID {
				calls = append(calls, c)
			}
		}
	}
	require.Len(t, calls, 1, "one settled visible row")
	require.Equal(t, "success", calls[0].Status)
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "bash"), "an executed call must not generate a denial audit")
	h.requireNoApprovals(t)
}
