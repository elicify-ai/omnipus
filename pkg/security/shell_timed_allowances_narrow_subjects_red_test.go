//go:build goolm && stdjson

package security_test

// Order 59 / CHECK F17 and F21: S-121, C-26, D17#1–5/#12–13.
// Plan: use actual grant methods and lookups for every narrow subject.
// The network subjects (D17#6, #7, #9) and the live-proxy instrument were
// removed with #2305: the stored internet permission, the session token and
// the sweep no longer exist. D17#12 keeps the remaining three kinds
// (tool, shell_family, path).
// Mutations (independent CHECK): widen path/family, share another agent's
// grants, fingerprint an ordinary call, shorten a running allowance with a
// later shorter answer. GREEN/mutation proof is deferred.

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShellTimedAllowances_NarrowSubjects(t *testing.T) {
	const chat1, chat2, mia, jim = "chat-1-mia", "chat-2-mia", "mia", "jim"
	t.Run("D17#1 exact command follows agent but stays exact", func(t *testing.T) {
		s := security.NewApprovalGrantStore()
		args := map[string]any{"command": "npm run test"}
		require.True(t, s.Record(chat1, mia, "bash", args))
		require.True(t, s.IsAllowed(chat1, mia, "bash", args), "instrument: source grant exists")
		assert.True(t, s.IsAllowed(chat2, mia, "bash", args), "D17#1: same agent in another chat")
		assert.False(t, s.IsAllowed(chat1, mia, "bash", map[string]any{"command": "npm run build"}), "exact command is not another command")
		assert.False(t, s.IsAllowed(chat1, jim, "bash", args), "D17#8: another agent never inherits the answer")
	})
	t.Run("D17#2–3 family follows agent without crossing token or background boundary", func(t *testing.T) {
		s := security.NewApprovalGrantStore()
		g := security.ShellPrefixGrant{Binary: "/usr/bin/npm", ArgPrefix: "run test"}
		require.True(t, s.RecordPrefixGrant(chat1, mia, "bash", g))
		require.True(t, s.IsPrefixAllowed(chat1, mia, "bash", g.Binary, []string{"run", "test"}, false), "instrument: real source family covers its own words")
		assert.True(t, s.IsPrefixAllowed(chat2, mia, "bash", g.Binary, []string{"run", "test", "--", "--watch"}, false), "D17#2")
		for _, chat := range []string{chat1, chat2} {
			assert.False(t, s.IsPrefixAllowed(chat, mia, "bash", g.Binary, []string{"run", "testfoo"}, false), "D17#3: token boundary in %s", chat)
			assert.False(t, s.IsPrefixAllowed(chat, mia, "bash", g.Binary, []string{"run", "test"}, true), "foreground never covers background in %s", chat)
			assert.False(t, s.IsPrefixAllowed(chat, jim, "bash", g.Binary, []string{"run", "test"}, false), "D17#8")
		}
	})
	t.Run("D17#4–5 path and access follow only the same agent", func(t *testing.T) {
		s := security.NewApprovalGrantStore()
		want := []fspolicy.PathGrant{{Path: "/home/p/Desktop/out.pdf", Access: fspolicy.PathGrantAccessWrite}}
		require.True(t, s.RecordPathGrant(chat1, mia, want[0]))
		require.Equal(t, want, s.PathGrantsFor(chat1, mia), "instrument: exact source path/access")
		assert.Equal(t, want, s.PathGrantsFor(chat2, mia), "D17#4–5: the exact one-item list, no unrelated path or widened access")
		assert.Empty(t, s.PathGrantsFor(chat2, jim), "D17#8: no other-agent path grant")
	})
	t.Run("D17#12 a shorter second answer never shortens a running allowance", testNarrowTimedLaterEndWins)
	t.Run("D17#13 ordinary card covers other arguments for that agent", func(t *testing.T) {
		s := security.NewApprovalGrantStore()
		a, b := map[string]any{"task_id": "t1"}, map[string]any{"task_id": "t2"}
		require.True(t, s.Record(chat1, mia, "delete_task", a))
		require.True(t, s.IsAllowed(chat1, mia, "delete_task", a), "instrument: real source grant")
		assert.True(t, s.IsAllowed(chat1, mia, "delete_task", b), "whole tool, not just argument A")
		assert.True(t, s.IsAllowed(chat2, mia, "delete_task", b), "whole tool in the agent's other chat")
		assert.False(t, s.IsAllowed(chat1, jim, "delete_task", a), "D17#8")
	})
}

// testNarrowTimedLaterEndWins is Dataset D17 row 12 (S-121): "`delete_task` card A answered 'Allow for 3
// hours', then a second card answered 'Allow for 1 hour'" → "end stays at 3 hours" (C-26 "A second
// answer for the same subject": the later end time wins; an answer never shortens a running
// allowance). The row names the whole-tool kind; the three narrow shell kinds follow the same
// rule and run here too. Expected ends are literals derived from C-26's lengths, never read from
// the store's reply to an earlier call.
func testNarrowTimedLaterEndWins(t *testing.T) {
	start := allowanceStoreStart()
	for _, kind := range []string{"tool", "shell_family", "path"} {
		t.Run(kind, func(t *testing.T) {
			subject := allowanceStoreSubjectOfKind(t, kind)
			clock := &allowanceStoreClock{wall: start}
			store := newTimedStoreWithClock(t, clock)
			first := recordActualTimedStore(t, store, "mia", subject, "3h")
			require.Equal(t, time.Date(2026, time.November, 22, 15, 0, 0, 0, time.UTC), first, "instrument: the first answer ends at 15:00")
			clock.advance(30 * time.Minute)
			second := recordActualTimedStore(t, store, "mia", subject, "1h")
			assert.Equal(t, time.Date(2026, time.November, 22, 15, 0, 0, 0, time.UTC), second,
				"D17#12: the second answer reports the end that stays, not its own 13:30")
			clock.advance(time.Hour) // 13:30, the end the shorter second answer would have had.
			assertActualStoreSubject(t, store, "chat-2-mia", "mia", subject, true)
			assertActualStoreSubject(t, store, "chat-2-jim", "jim", subject, false) // D17#8: running allowance, still Mia's alone
			clock.advance(90*time.Minute - time.Nanosecond)                         // one nanosecond before 15:00
			assertActualStoreSubject(t, store, "chat-2-mia", "mia", subject, true)
			clock.advance(time.Nanosecond)
			assertActualStoreSubject(t, store, "chat-2-mia", "mia", subject, false)
		})
	}
}

// allowanceStoreSubjectOfKind returns the shared fixture subject of one kind.
func allowanceStoreSubjectOfKind(t *testing.T, kind string) allowanceStoreSubject {
	t.Helper()
	for _, subject := range allowanceStoreSubjects(t.TempDir()) {
		if subject.kind == kind {
			return subject
		}
	}
	t.Fatalf("fixture: no allowance subject of kind %q", kind)
	return allowanceStoreSubject{}
}
