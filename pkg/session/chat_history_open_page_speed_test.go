package session

import (
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md), proof line: "Slow drive, 10 agents: opening below
// 20 ms in the median, no write by the reader." The brief asks for the speed as
// a printed number, not a limit. So this test only prints median and 90 % of
// opening (and asserts the page is right); it never fails on a duration.
//
// Ten chats, each with one freshly written unconfirmed line, every disk
// confirmation slowed by 120 ms. Real store, saver and reader.

func historySpeedPercentile(sorted []time.Duration, fraction float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(fraction*float64(len(sorted))+0.9999) - 1 // nearest-rank
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}

func historySpeedReport(t *testing.T, label string, samples []time.Duration) {
	t.Helper()
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	t.Logf("speed %s: n=%d median=%s p90=%s min=%s max=%s",
		label, len(sorted),
		historySpeedPercentile(sorted, 0.50), historySpeedPercentile(sorted, 0.90),
		sorted[0], sorted[len(sorted)-1])
}

func TestChatHistoryPage_OpenPageSpeedReport(t *testing.T) {
	const (
		agents     = 10
		rounds     = 3
		driveDelay = 120 * time.Millisecond
	)
	s := newTestStore(t)
	dirs := make([]string, 0, agents)
	sids := make([]string, 0, agents)
	for i := 0; i < agents; i++ {
		sid, _ := historyLiveChat(t, s)
		settleChatPages(t, s, sid)
		sids = append(sids, sid)
		dirs = append(dirs, savingSessionDir(s, sid))
	}

	// Every real disk confirmation of these chats is slowed by 120 ms.
	slowMatch := func(name string) bool {
		for _, dir := range dirs {
			if savingUnderDir(dir)(name) {
				return true
			}
		}
		return false
	}
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if slowMatch(f.Name()) {
			time.Sleep(driveDelay)
		}
		return syncFn()
	})
	t.Cleanup(func() { s.SetSyncChatFileForTest(nil) })

	opening := make([]time.Duration, 0, agents*rounds)
	for round := 0; round < rounds; round++ {
		for i, sid := range sids {
			id := fmt.Sprintf("open-%02d-%d", i, round)
			_, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
				ID: id, Role: "user", Content: "line written just before opening", AgentID: "mia",
				Timestamp: savingDay().Add(time.Duration(round+1) * time.Minute), ViewMembership: ViewMembershipChat,
			})
			require.NoError(t, err)
			start := time.Now()
			page := historyRead(t, s, sid, historyOptions(40))
			opening = append(opening, time.Since(start))
			require.Equal(t, id, page.Entries[len(page.Entries)-1].Entry.ID,
				"the opening %s shows the line that was just written", id)
		}
	}
	historySpeedReport(t, fmt.Sprintf("open with 120ms slow drive, %d agents", agents), opening)

	// Control: the same openings once every line is confirmed, under the same
	// slowed drive.
	control := make([]time.Duration, 0, agents)
	for _, sid := range sids {
		historyWaitSaved(t, s, sid)
		settleChatPages(t, s, sid)
		start := time.Now()
		page := historyRead(t, s, sid, historyOptions(40))
		control = append(control, time.Since(start))
		require.NotEmpty(t, page.Entries)
	}
	historySpeedReport(t, "control: confirmed page, same slow drive", control)
}
