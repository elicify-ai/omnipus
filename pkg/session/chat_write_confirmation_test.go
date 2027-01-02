package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2486 B7/B13 and #2487 FR-002: each tool end is pending until its own
// confirmation, even when a previous, successful sync can flush its bytes.
func TestChatWriteConfirmationTracksOnlyItsOwnToolEnd(t *testing.T) {
	s := savingRestart(t, t.TempDir(), nil)
	sid := savingNewChat(t, s)
	targets := make(map[string]ArchiveAddress, 3)
	for _, id := range []string{"first", "second", "third"} {
		targets[id] = appendCall(t, s, sid, id, "running", savingDay())
	}
	setup, cancelSetup := context.WithTimeout(context.Background(), savingGuard)
	defer cancelSetup()
	require.NoError(t, s.WaitChatPagesForTest(setup, sid))

	entered := [2]chan time.Time{make(chan time.Time, 1), make(chan time.Time, 1)}
	gates := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	openFirst := sync.OnceFunc(func() { close(gates[0]) })
	openSecond := sync.OnceFunc(func() { close(gates[1]) })
	path := filepath.Join(s.BaseDir(), sid, archiveCurrentFile)
	refusal := errors.New("second tool end confirmation refused")
	var syncs atomic.Int32
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if f.Name() != path {
			return syncFn()
		}
		i := syncs.Add(1) - 1
		if i >= int32(len(gates)) {
			return syncFn()
		}
		entered[i] <- time.Now()
		<-gates[i]
		if i == 1 {
			return refusal
		}
		return syncFn()
	})
	t.Cleanup(func() {
		openFirst()
		openSecond()
		s.SetSyncChatFileForTest(nil)
	})

	settle := func(id string, receipt *ChatWriteConfirmation) error {
		ctx := WithChatWriteConfirmation(WithTurnWaitsLater(context.Background()), receipt)
		_, err := s.SettleToolCallContext(ctx, sid, targets[id], "running", ToolCall{
			ID: ToolCallID(id), Tool: "web_search", Status: "cancelled",
		})
		return err
	}
	awaitSync := func(i int) time.Time {
		t.Helper()
		select {
		case at := <-entered[i]:
			return at
		case <-time.After(savingGuard):
			t.Fatalf("SETUP OPEN: real transcript sync %d did not start", i+1)
			return time.Time{}
		}
	}
	pending := func(label string, receipt *ChatWriteConfirmation) {
		t.Helper()
		require.True(t, receipt.Admitted(), "%s reached the numbered save cut", label)
		at, err := receipt.Result()
		require.NoError(t, err, "%s cannot fail before its sync returns", label)
		require.True(t, at.IsZero(), "%s cannot be confirmed before its own sync returns", label)
	}

	var first, second, third ChatWriteConfirmation
	require.NoError(t, settle("first", &first))
	awaitSync(0)
	require.NoError(t, settle("second", &second), "a held confirmation does not block admission of the next end")
	pending("first end", &first)
	pending("second end", &second)

	firstReleased := time.Now()
	openFirst()
	secondEntered := awaitSync(1)
	firstAt, firstErr := first.Result()
	require.NoError(t, firstErr)
	require.False(t, firstAt.Before(firstReleased), "first confirmation time must follow release of its real sync")
	require.False(t, firstAt.After(secondEntered), "first confirmation must predate the second sync")
	pending("second end after the first cut", &second)

	secondReleased := time.Now()
	openSecond()
	wait, cancel := context.WithTimeout(context.Background(), savingGuard)
	defer cancel()
	err := s.WaitSaved(wait, sid)
	require.True(t, IsChatSaveRefused(err), "the chat must latch the typed refusal, got %v", err)
	require.ErrorIs(t, err, refusal)
	secondAt, secondErr := second.Result()
	require.Equal(t, err, secondErr, "the exact write must observe the same latched failure as the waiter")
	require.False(t, secondAt.Before(secondReleased), "second end only fails when its own sync returns")
	at, err := first.Result()
	require.Equal(t, firstAt, at, "the later refusal must not change the first end's confirmation")
	require.NoError(t, err)

	require.ErrorIs(t, settle("third", &third), refusal, "a later write is refused before admission")
	require.False(t, third.Admitted())
	at, err = third.Result()
	require.True(t, at.IsZero(), "an unadmitted write must not acquire a confirmation timestamp")
	require.NoError(t, err)
	require.Equal(t, int32(2), syncs.Load(), "no retry or new confirmation after refusal")
}
