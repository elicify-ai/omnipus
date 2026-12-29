// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// An agent is told to ask for a login only where its card would be raised. A
// helper raises one only in a chat with Omnipus.
func TestMayAskForLogin_LikeTheCard(t *testing.T) {
	for name, c := range map[string]struct {
		root   string // the agent of the chat
		helper bool
		want   bool
	}{
		"in its own chat":                     {"omnipus", false, true},
		"helper in a chat with Omnipus":       {"omnipus", true, true},
		"helper in a chat with another agent": {"jim", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSecretWakeAcceptanceFixture(t, false, false)
			store := f.al.GetSessionStore()
			chat, err := store.NewSession(session.SessionTypeChat, "webchat", c.root)
			require.NoError(t, err)
			sid, workspace := chat.ID, testHarnessWorkspaceMembershipID
			require.NoError(t, store.SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &workspace}))
			if c.helper {
				child, childErr := store.NewSession(session.SessionTypeDelegate, "webchat", "omnipus")
				require.NoError(t, childErr)
				sid = child.ID
				require.NoError(t, store.SetMeta(sid, session.MetaPatch{WorkspaceID: &workspace, ParentSessionID: &chat.ID}))
			}
			access, ok := f.al.browserResolver().(browser.LoginAccess)
			require.True(t, ok)
			ctx := tools.WithAgentID(tools.WithTranscriptSessionID(context.Background(), sid), "omnipus")

			require.Equal(t, c.want, access.MayAskForLogin(ctx))
			_, err = f.al.SecretRequests().Create(ctx, sid, "omnipus", "chat", "",
				secretrequest.Input{Purpose: "Sign in", Website: "https://shop.example"})
			require.Equal(t, c.want, err == nil, "the card itself: %v", err)
		})
	}
}
