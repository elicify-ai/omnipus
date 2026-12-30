package session

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A refused page publication must reach the caller of WaitChatPagesForTest as
// an error, not disappear as a silent success or a timeout.
func TestRefusedPageSaveReachesWaitChatPagesForTest(t *testing.T) {
	s := savingRestart(t, t.TempDir(), nil)
	t.Cleanup(func() { _ = s.Close() })
	sid := savingNewChat(t, s)

	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "page-wait-seed", Role: "user", AgentID: "mia", Content: "seed page line", Timestamp: savingDay(),
	})
	require.NoError(t, err)
	require.NoError(t, s.WaitChatPagesForTest(context.Background(), sid),
		"SETUP: the seed page publication must settle before the refusal is armed")

	refusal := errors.New("planted history page confirmation refusal")
	refused := make(chan struct{})
	var hitOnce sync.Once
	indexDir := historyIndexDir(s, sid)
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if savingUnderDir(indexDir)(f.Name()) {
			hitOnce.Do(func() { close(refused) })
			return refusal
		}
		return syncFn()
	})

	_, err = s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "page-wait-refused", Role: "user", AgentID: "mia", Content: "refused page line", Timestamp: savingDay().Add(time.Minute),
	})
	require.NoError(t, err, "the canonical transcript save itself is confirmed; only its page publication is refused")

	ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
	defer cancel()
	err = s.WaitChatPagesForTest(ctx, sid)
	select {
	case <-refused:
	default:
		t.Fatalf("SETUP: the page-index confirmation hook was never reached (wait error: %v)", err)
	}
	require.Error(t, err, "a refused page save must be reported to the WaitChatPagesForTest caller")
	assert.False(t, errors.Is(err, context.DeadlineExceeded),
		"the waiter must return the page refusal, not its own deadline: %v", err)
	assert.ErrorIs(t, err, refusal, "the caller must receive the page refusal cause: %v", err)
}
