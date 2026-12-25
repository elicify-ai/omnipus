package agent

// Notifications spec §13.2 and §13.7 (sentence: the approved wording of
// workspace_unavailable): when the working folder cannot be opened and the path
// and the reason are known where the error arises, the chat line shows both.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChatTurn_WorkspaceUnavailableShowsPathAndReason(t *testing.T) {
	home := seedWorkspaceTeam(t, "wu1", false, []string{"mia"}, "Blocked folder", "")
	// A file sits where the working folder belongs, so it cannot be opened.
	workDir := workspace.WorkDir(home, "wu1")
	require.NoError(t, os.MkdirAll(filepath.Dir(workDir), 0o700))
	require.NoError(t, os.WriteFile(workDir, []byte("not a folder"), 0o600))

	agentHome := t.TempDir()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              agentHome,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: agentHome}},
		},
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	al := mustNewAgentLoop(t, cfg, msgBus, &mockProvider{})
	t.Cleanup(al.Close)
	mia, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "BLOCKED: agent mia is not registered")
	sub := al.SubscribeEvents(64)
	t.Cleanup(func() { al.UnsubscribeEvents(sub.ID) })
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "web", mia.ID)
	require.NoError(t, err)

	_, runErr := al.runAgentLoop(context.Background(), mia, processOptions{
		SessionKey:          "unavailable-session",
		Channel:             "web",
		ChatID:              meta.ID,
		UserMessage:         "hello",
		DefaultResponse:     defaultResponse,
		SendResponse:        false,
		TranscriptSessionID: meta.ID,
		TranscriptStore:     store,
	})
	require.True(t, errors.Is(runErr, ErrWorkspaceWorkDirUnavailable),
		"BLOCKED: the turn did not end on the unopenable folder: %v", runErr)

	var shown []string
	for _, ev := range drainEvents(sub.C) {
		if p, isError := ev.Payload.(ErrorPayload); ev.Kind == EventKindError && isError {
			assert.Equal(t, string(CodeWorkspaceUnavailable), p.Code)
			shown = append(shown, p.Message)
		}
	}
	require.Len(t, shown, 1, "one error line for the refused turn")
	const lead = "I couldn't open my working folder ("
	const tail = "): not a directory. Check disk space and folder permissions."
	assert.True(t, strings.HasPrefix(shown[0], lead), "the line %q does not open with %q", shown[0], lead)
	assert.True(t, strings.HasSuffix(shown[0], filepath.Join("workspaces", "wu1", "work")+tail),
		"the line %q does not end with the folder's path and the reason", shown[0])

	var saved []string
	for _, e := range readTranscriptEntries(t, store, meta.ID) {
		if e.Status == "error" {
			saved = append(saved, e.Content)
		}
	}
	assert.Equal(t, shown, saved, "the saved line is the line shown")
}
