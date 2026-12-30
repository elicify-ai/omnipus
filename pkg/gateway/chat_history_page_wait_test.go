package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// settleChatPages joins page publication already queued or running for the
// seeded chat before the test's first page-side observation. It never starts
// work and never requests a rebuild; a chat with nothing queued returns at
// once. Any wait error fails the test so a failed save cannot pass as a
// settled seed.
func settleChatPages(t *testing.T, store *session.UnifiedStore, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, store.WaitChatPagesForTest(ctx, id), "seed page publication must settle for chat %s", id)
}
