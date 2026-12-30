package session

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestQuickAppendsWithSlowDrivePublishEveryPageWithoutRebuild(t *testing.T) {
	const (
		totalEntries   = 1200
		heldEntries    = 80
		readEvery      = 100
		driveDelay     = 500 * time.Microsecond
		actionTimeout  = 45 * time.Second
		pageWalkLimits = 200
	)
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	t.Cleanup(func() { _ = s.Close() })
	sid := savingNewChat(t, s)

	logs := savingRound4CaptureLogs(t, slog.LevelWarn)
	slog.Warn("saving backlog log capture control", "session_id", sid)
	require.NotEmpty(t, savingRound4RecordsForSession(t, logs, sid), "the session-tagged log capture must see its control record")

	sessionDir := savingSessionDir(s, sid)
	match := savingUnderDir(sessionDir)
	var first sync.Once
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDrive := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseDrive()
	s.SetSyncChatFileForTest(func(f *os.File) error {
		if !match(f.Name()) {
			return nil
		}
		firstCall := false
		first.Do(func() { firstCall = true })
		if firstCall {
			close(held)
			<-release
			return nil
		}
		time.Sleep(driveDelay)
		return nil
	})
	t.Cleanup(func() {
		releaseDrive()
		s.SetSyncChatFileForTest(nil)
	})

	appendEntry := func(i int) {
		content := fmt.Sprintf("entry %04d", i)
		slot, _, err := s.AppendModelMessage(TurnWaitsLater, sid, ModelAppend{
			Message: userMsg(content), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		require.NoError(t, err, "quick append %d must be accepted", i)
		require.Equal(t, i-1, slot.Ordinal)
		require.Equal(t, content, slot.Message.Content)
	}

	for i := 1; i <= heldEntries; i++ {
		appendEntry(i)
		if i == 1 {
			select {
			case <-held:
			case <-time.After(savingGuard):
				t.Fatal("the first confirmation never reached the slow-drive hook")
			}
		}
	}
	releaseDrive()

	readPage := func(i int) ChatHistoryPage {
		waitCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		err := s.WaitSaved(waitCtx, sid)
		cancel()
		require.NoError(t, err, "WaitSaved at entry %d", i)
		readCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		page, err := s.ReadChatHistoryPage(readCtx, sid, historyOptions(100))
		cancel()
		require.NoError(t, err, "a read between appends at entry %d must not fail", i)
		require.Equal(t, sid, page.SessionID)
		require.NotEmpty(t, page.Entries, "a read between appends at entry %d must show the chat", i)
		last := page.Entries[len(page.Entries)-1].Entry
		require.Equal(t, fmt.Sprintf("entry %04d", i), last.Content, "a read at entry %d must end at the newest confirmed entry", i)
		return page
	}

	for i := heldEntries + 1; i <= totalEntries; i++ {
		appendEntry(i)
		if i%readEvery == 0 {
			_ = readPage(i)
		}
	}

	savingWaitChatPages(t, s, sid, actionTimeout)

	var blocks [][]string
	page := historyRead(t, s, sid, historyOptions(40))
	for pages := 0; ; pages++ {
		require.Less(t, pages, pageWalkLimits, "the backward page walk must terminate")
		block := make([]string, 0, len(page.Entries))
		for _, entry := range page.Entries {
			block = append(block, entry.Entry.Content)
		}
		blocks = append(blocks, block)
		if !page.HasEarlier {
			break
		}
		page = historyRead(t, s, sid, ChatHistoryPageOptions{Limit: 40, Before: page.NextBefore, Weigh: historyFixtureWeigher})
	}
	seenIndex := 0
	for b := len(blocks) - 1; b >= 0; b-- {
		for _, content := range blocks[b] {
			seenIndex++
			require.Equal(t, fmt.Sprintf("entry %04d", seenIndex), content, "page entry %d", seenIndex)
		}
	}
	require.Equal(t, totalEntries, seenIndex)

	for _, record := range savingRound4RecordsForSession(t, logs, sid) {
		msg, _ := record["msg"].(string)
		require.NotEqual(t, "chat history: derived index unavailable", msg, "no derived-index failure may be logged")
		require.NotContains(t, msg, "chat history index rebuild", "the backlog must be published without a rebuild")
	}
}
