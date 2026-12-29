package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Both audit entries of a recording name the host of the page that the tab showed
// at that moment: the host only, and nothing when there was no page or a person drove.
func TestRecordingAudit_NamesTheHostAtStartAndStop(t *testing.T) {
	show := func(address string) func(*testing.T, *BrowserManager) {
		return func(t *testing.T, m *BrowserManager) { showAddress(t, m, testSessionID, address) }
	}
	const first = "https://one.example:8443/private/path?code=hidden#part"
	for _, tc := range []struct {
		name       string
		start      string
		beforeStop func(*testing.T, *BrowserManager)
		want       []any
	}{
		{"another site at the stop", first, show("https://two.example/private/other?code=hidden"), []any{"one.example", "two.example"}},
		{"a blank tab", "about:blank", show("about:blank"), []any{"", ""}},
		{"a person drives at the stop", first, func(t *testing.T, m *BrowserManager) {
			showAddress(t, m, testSessionID, "https://person.example/")
			require.True(t, m.Live().TakeControl(testSessionID, "human-viewer"))
		}, []any{"one.example", ""}},
		{"the tabs are closed", first, func(_ *testing.T, m *BrowserManager) { m.CloseSession(testSessionID) }, []any{"one.example", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, scope, ctx, h := recordingAuditFixture(t)
			showAddress(t, m, testSessionID, tc.start)

			_, refusal := startRecording(ctx, scope, h.log, false)
			require.Nil(t, refusal)
			tc.beforeStop(t, m)
			require.False(t, stopRecording(ctx, scope).IsError)

			requireRecordingHosts(t, h, tc.want)
		})
	}
}

// The agent went on in another set of tabs, so that is where the recording ends.
func TestRecordingAudit_NamesTheTabThatWasRecordedLast(t *testing.T) {
	m, scope, ctx, h := recordingAuditFixture(t)
	showAddress(t, m, testSessionID, "https://one.example/")
	_, refusal := startRecording(ctx, scope, h.log, false)
	require.Nil(t, refusal)

	showAddress(t, m, testOperatorSessionID, "https://three.example/")
	other := scope
	other.owner, other.sid = TabOwnerWorkspace(), testOperatorSessionID
	stopped, cancel := context.WithCancel(ctx) // so that no picture is taken: there is no Chrome here
	cancel()
	recordAction(stopped, browserCall{scope: other, tool: "browser_click", args: map[string]any{}}, tools.SilentResult("ok"))
	require.False(t, stopRecording(ctx, scope).IsError)

	requireRecordingHosts(t, h, []any{"one.example", "three.example"})
}

func recordingAuditFixture(t *testing.T) (*BrowserManager, turnScope, context.Context, *auditHarness) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	agentHome := filepath.Join(home, "agent-home")
	require.NoError(t, os.MkdirAll(agentHome, 0o755))
	m := newTestManagerWithFakeTabs(t)
	scope := turnScope{
		mgr: m, key: testKey, home: testOwner, owner: testOwner, sid: testSessionID,
		files: fileAccess{agentHome: agentHome, restrict: true},
	}
	ctx := tools.WithTurnID(auditToolCtx("recorder"), "turn-1")
	// Runs after the shutdown, which can leave a note for this agent's next result.
	t.Cleanup(func() { recordingNotes(ctx, scope) })
	t.Cleanup(m.Shutdown)
	return m, scope, ctx, newAuditHarness(t)
}

// showAddress lets the active tab of a tab set show address.
func showAddress(t *testing.T, m *BrowserManager, sid, address string) {
	t.Helper()
	_, err := m.Session(sid)
	require.NoError(t, err)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[sid].active().url = address
}

func requireRecordingHosts(t *testing.T, h *auditHarness, want []any) {
	t.Helper()
	entries := h.eventsNamed(t, audit.EventBrowserRecording)
	require.Len(t, entries, 2)
	hosts := make([]any, 0, 2)
	for i, state := range []string{"started", "ended"} {
		details, ok := entries[i]["details"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, state, details["recording"])
		require.Contains(t, details, "host")
		hosts = append(hosts, details["host"])
		all, err := json.Marshal(details)
		require.NoError(t, err)
		for _, part := range []string{"private", "hidden", "8443"} {
			require.NotContains(t, string(all), part)
		}
	}
	require.Equal(t, want, hosts)
}
