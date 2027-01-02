//go:build goolm && stdjson

package agent

// Issue #2487: a skill that is loaded twice must reach the model exactly once
// while the chat window is kept in memory. The first copy leaves the window,
// the same skill is loaded again through the real save path, and the kept
// window only learns about that reload through the mark the save puts on the
// slot it hands to the in-memory window. The test separates memory from disk
// by rewriting the saved reload record in place with an equal byte length
// between two loads: a window read fresh from disk must serve the rewritten
// bytes, a window kept in memory must still serve the saved ones, and the
// restored instructions must stay identical in both cases.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	twiceSlug       = "twice-notebook"
	twiceLabel      = "amberload"
	twiceEditLabel  = "umberload"
	twiceFirstID    = "twice-first"
	twiceWarmID     = "twice-warm"
	twicePostEditID = "twice-postedit"
)

func twice2487LiveSlot(view session.WindowView, id string) (session.ModelSlot, bool) {
	for _, slot := range view.Live {
		if slot.Message.Role == "tool" && slot.Message.ToolCallID == id {
			return slot, true
		}
	}
	return session.ModelSlot{}, false
}

// twice2487EditArchivedLoad rewrites one saved tool result in place, keeping
// every byte length so the archive offsets stay valid. Only a line that
// carries both the tool-call id and the marker is touched, so the first
// load's record and the assistant records are never changed.
func twice2487EditArchivedLoad(t *testing.T, baseDir, key, callID, from, to string) {
	t.Helper()
	require.Equal(t, len(from), len(to), "SETUP: the archive edit must keep the record length so offsets stay valid")
	edited := 0
	err := filepath.WalkDir(filepath.Join(baseDir, key), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if !bytes.Contains(data, []byte(callID)) || !bytes.Contains(data, []byte(from)) {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if strings.Contains(line, callID) && strings.Contains(line, from) {
				lines[i] = strings.ReplaceAll(line, from, to)
				edited++
			}
		}
		joined := strings.Join(lines, "\n")
		if len(joined) != len(data) {
			return fmt.Errorf("SETUP: the archive edit changed the length of %s", path)
		}
		return os.WriteFile(path, []byte(joined), 0o600)
	})
	require.NoError(t, err, "SETUP: the saved load record must stay editable in place")
	require.Equal(t, 1, edited, "SETUP: exactly one saved record must match the reloaded call")
}

// twice2487WarmTurn loads the same skill twice more inside one turn. Between
// the two loads the saved copy of the first reload is rewritten on disk with
// equal byte length, so any later disk read diverges from the kept-in-memory
// window (#2487).
func twice2487WarmTurn(t *testing.T, w *partCWorld, baseDir, key, from, to string) []partCRequest {
	t.Helper()
	step := 0
	reqs := w.turn(t, "Load the same notebook again, then once more.", func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 1:
			return partCCall(r, partCLoad(twiceWarmID, twiceSlug, 0))
		case 2:
			twice2487EditArchivedLoad(t, baseDir, key, twiceWarmID, from, to)
			return partCCall(r, partCLoad(twicePostEditID, twiceSlug, 0))
		default:
			return partCStop()
		}
	})
	require.Len(t, reqs, 3, "fixture: two loads must produce the assembling request and two following requests")
	return reqs
}

func twice2487AssertWarmTurn(t *testing.T, r0, r1, r2 partCRequest, first session.ModelSlot, body, edited string) {
	t.Helper()
	// Positive control: restoration is active before the reload, from the
	// evicted first copy alone.
	partCExactlyOnce(t, r0, body)
	require.Contains(t, freshSkillResult(t, r1.messages, twiceWarmID).Content, body,
		"fixture: the reloaded skill reached the provider with its whole saved instructions")
	_, live := twice2487LiveSlot(r1.window, twiceWarmID)
	require.True(t, live, "SETUP: the reloaded copy must sit in the live window")
	partCEvicted(t, r1.window, first)
	assert.Zero(t, strings.Count(r1.earlier(), body),
		"the live reload must stop the evicted first copy from being restored")
	assert.Equal(t, 1, r1.occurrences(body),
		"the twice-loaded instructions must reach the model exactly once while the reload is live")

	warmInView, inWindow := twice2487LiveSlot(r2.window, twiceWarmID)
	require.True(t, inWindow, "SETUP: the reloaded copy must stay live after the second reload")
	require.True(t, strings.Contains(warmInView.Message.Content, body),
		"SETUP: the window read after the archive edit must serve the in-memory saved copy")
	require.False(t, strings.Contains(warmInView.Message.Content, edited),
		"SETUP: the window read after the archive edit served the rewritten disk copy, so it did not come from memory")
	_, postLive := twice2487LiveSlot(r2.window, twicePostEditID)
	require.True(t, postLive, "SETUP: the second reload must sit in the live window")
	partCEvicted(t, r2.window, first)
	assert.Zero(t, strings.Count(r2.earlier(), body),
		"neither in-turn copy may be restored while both are live")
	assert.Equal(t, 2, r2.occurrences(body),
		"the turn's repeated loads must appear exactly twice, one copy per load and no restored third copy")
	assert.Zero(t, r2.occurrences(edited),
		"the rewritten disk bytes must not reach the model while the window is kept in memory")
}

func twice2487AssertColdTurn(t *testing.T, cold, r2 partCRequest, first session.ModelSlot, body, edited string) {
	t.Helper()
	coldWarm, live := twice2487LiveSlot(cold.window, twiceWarmID)
	require.True(t, live, "SETUP: the fresh window read must still carry the reloaded copy")
	require.True(t, strings.Contains(coldWarm.Message.Content, edited),
		"SETUP: a window read fresh from disk must serve the rewritten archive bytes, so the edit really diverged disk from memory")
	require.False(t, strings.Contains(coldWarm.Message.Content, body),
		"SETUP: the fresh disk read must not serve the pre-edit bytes, so the instrument is real")
	_, postLive := twice2487LiveSlot(cold.window, twicePostEditID)
	require.True(t, postLive, "SETUP: the fresh window read must carry the second reload")
	partCEvicted(t, cold.window, first)
	assert.Equal(t, 1, cold.occurrences(edited),
		"the rewritten copy read from disk must reach the model exactly once")
	assert.Equal(t, 1, cold.occurrences(body),
		"the intact copy read from disk must reach the model exactly once")
	assert.Zero(t, strings.Count(cold.earlier(), body),
		"the evicted first copy must stay unrestored on the fresh disk read")
	assert.Zero(t, strings.Count(cold.earlier(), edited),
		"the rewritten copy must not be restored on the fresh disk read")
	require.NotEmpty(t, r2.earlier(), "SETUP: the warm request must carry an Earlier block for the comparison")
	require.NotEmpty(t, cold.earlier(), "SETUP: the fresh request must carry an Earlier block for the comparison")
	assert.Equal(t, cold.earlier(), r2.earlier(),
		"the kept-window restoration must stay identical to the fresh-from-disk restoration")
}

// twice2487Bodies prepares the saved skill source and its equal-byte-length
// rewritten twin used to separate the kept-in-memory window from the disk.
func twice2487Bodies() (string, string) {
	body := freshSkillBody(twiceLabel, 1600, false)
	edited := strings.Replace(body, "BEGIN-"+twiceLabel, "BEGIN-"+twiceEditLabel, 1)
	return body, edited
}

func TestSkillLoadedTwiceKeptWindowInstructionsAppearOnce2487(t *testing.T) {
	body, edited := twice2487Bodies()
	require.Equal(t, len(body), len(edited), "SETUP: the two marker words must have equal byte length")
	require.NotEqual(t, body, edited, "SETUP: the edit must change the saved bytes")

	w := newPartCWorld(t, 95_000, 0, partCSkill{twiceSlug, body})
	w.calls(t, "Load the notebook once.", partCLoad(twiceFirstID, twiceSlug, 0))
	first := w.archivedResult(t, twiceFirstID, body)
	partCAssertSkillPart(t, partCLinkAt(t, w, first), twiceSlug, 0, "first load")
	w.evictEarlierTurns(t)

	// Freeze only the relative-time decoration of the restored block, so the
	// warm and the fresh-from-disk rendering can be compared word for word.
	now, oldClock := time.Now(), breadcrumbNowFn
	breadcrumbNowFn = func() time.Time { return now }
	t.Cleanup(func() { breadcrumbNowFn = oldClock })

	reqs := twice2487WarmTurn(t, w, w.store.BaseDir(), w.provider.key, "BEGIN-"+twiceLabel, "BEGIN-"+twiceEditLabel)
	r0, r1, r2 := reqs[0], reqs[1], reqs[2]

	warmSlot := w.archivedResult(t, twiceWarmID, edited)
	postSlot := w.archivedResult(t, twicePostEditID, body)
	partCAssertSkillPart(t, partCLinkAt(t, w, warmSlot), twiceSlug, 0, "warm reload")
	partCAssertSkillPart(t, partCLinkAt(t, w, postSlot), twiceSlug, 0, "second reload")

	twice2487AssertWarmTurn(t, r0, r1, r2, first, body, edited)
	// The fixture's turns carry no transcript store, so the kept window is not
	// dropped at their real end; this stands for that turn end so the next
	// read comes fresh from disk (#2487).
	w.store.DropKeptWindow(w.provider.key)
	cold := w.turn(t, "Check the saved notebook instructions.", nil)[0]
	twice2487AssertColdTurn(t, cold, r2, first, body, edited)
}

// TestSkillRepeatCounterCountsInTurnLoadsFromMemory2487 reads the product's
// repeat counter straight off the kept-in-memory window. Two loads of the
// same part inside the warm turn must count as exactly two attempts, and the
// evicted copy from the earlier turn must not add to them (#2487). With the
// saved mark missing from the in-memory slots, the counter must fall to zero.
func TestSkillRepeatCounterCountsInTurnLoadsFromMemory2487(t *testing.T) {
	body, edited := twice2487Bodies()
	w := newPartCWorld(t, 95_000, 0, partCSkill{twiceSlug, body})
	w.calls(t, "Load the notebook once.", partCLoad(twiceFirstID, twiceSlug, 0))
	first := w.archivedResult(t, twiceFirstID, body)
	w.evictEarlierTurns(t)
	reqs := twice2487WarmTurn(t, w, w.store.BaseDir(), w.provider.key, "BEGIN-"+twiceLabel, "BEGIN-"+twiceEditLabel)
	r2 := reqs[2]

	warmInView, inWindow := twice2487LiveSlot(r2.window, twiceWarmID)
	require.True(t, inWindow, "SETUP: the first in-turn reload must sit in the live window")
	require.True(t, strings.Contains(warmInView.Message.Content, body),
		"SETUP: the repeat counter must read the kept-in-memory window, not a disk reread")
	require.False(t, strings.Contains(warmInView.Message.Content, edited),
		"SETUP: the window read after the archive edit served the rewritten disk copy, so it did not come from memory")
	_, postLive := twice2487LiveSlot(r2.window, twicePostEditID)
	require.True(t, postLive, "SETUP: the second in-turn reload must sit in the live window")
	partCEvicted(t, r2.window, first)

	ts := budget2501Turn(w, "Load the same notebook again, then once more.")
	// The real turn sets its first own ordinal right after the placed input,
	// which is the count the assembling request saw.
	ts.skillTurnStart = reqs[0].window.State.Count
	restored, err := w.al.restoreWindowSkills(t.Context(), ts, r2.window, r2.window.State.Skip,
		archiveProjection{src: storeSlots{store: w.store, key: w.provider.key}}, nil, agentContextBudget(w.inst))
	require.NoError(t, err, "SETUP: the real restoration must run on the kept window")
	key := skillPartKey{name: strings.ToLower(twiceSlug), offset: 0}
	assert.Equal(t, 2, restored.attempts[key],
		"the repeat counter (attempts) must count exactly both loads of this turn from the kept window, not the evicted earlier copy")
}
