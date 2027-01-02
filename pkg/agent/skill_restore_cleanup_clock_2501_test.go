//go:build goolm && stdjson

package agent

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkillRestoreCleanup2501KeepsCheckpointTime(t *testing.T) {
	const marker = "amber clock swatch 2501"
	const newest = "Leave the newest swatch in view."
	w := newPartCWorld(t, 95_000, 0)
	row, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: marker}, "user", nil)
	_, history := partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The amber swatch is noted."}, "agent", nil)
	cleanup2501EvictThrough(t, w, history)
	for _, user := range []string{"Note the teal swatch.", "Note the violet swatch.", newest} {
		partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: user}, "user", nil)
		partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The swatch is noted."}, "agent", nil)
	}
	start := w.view(t)
	require.Equal(t, 0, row.Ordinal, "fixture: marker is the first historical user row")
	require.Positive(t, row.TS, "fixture: the real historical row has a saved time")
	require.Equal(t, 2, start.State.Skip, "fixture: first pair already evicted")
	require.Equal(t, 8, start.State.Count, "fixture: three live pairs follow the historical pair")
	require.Zero(t, start.State.ClearFloor, "fixture: marker is still eligible for the breadcrumb")

	savedAt := time.Unix(row.TS, 0)
	t0 := savedAt.Add(20 * time.Second)
	now := t0
	var samples []time.Duration
	oldClock := breadcrumbNowFn
	breadcrumbNowFn = func() time.Time {
		samples = append(samples, now.Sub(t0))
		return now
	}
	t.Cleanup(func() { breadcrumbNowFn = oldClock })

	opts := processOptions{SessionKey: w.provider.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws, UserMessage: newest}
	assemble := func() (*turnState, []providers.Message) {
		ts := newTurnState(w.inst, opts, w.al.newTurnEventScope(w.inst.ID, w.provider.key))
		messages := w.al.assembleMessages(t.Context(), ts, nil, "", nil, nil)
		require.NoError(t, ts.contextWindowError(), "fixture: real start-of-turn assembly")
		return ts, messages
	}
	want := fmt.Sprintf("- turn 1 · archive_line=0 · just now · %q", marker)
	ts, initial := assemble()
	assert.Equal(t, want, cleanupClock2501Line(t, initial, marker), "fresh initial assembly sees a 20-second-old user row")

	// Observe both real staged candidates on one production checkpoint. The
	// steps below are the eviction/render/notice path of checkpointWindow;
	// no rendered text is fed back to the checkpoint by the test.
	samples = nil
	obs := &cleanup2501Store{UnifiedStore: w.store, reads: make(map[int]int)}
	w.inst.Sessions = obs
	t.Cleanup(func() { w.inst.Sessions = w.store })
	p, _, err := newWindowCheckpoint(t.Context(), ts, initial, w.al.GetConfig().Context)
	require.NoError(t, err, "construct the real checkpoint over the synthetic archive")
	require.Equal(t, 2, p.state.Skip, "checkpoint begins at the saved cursor")

	firstAt := now
	first := cleanupClock2501Step(t, w, p, 4, marker)
	firstReadCount := obs.reads[row.Ordinal]
	now = now.Add(time.Minute)
	secondAt := now
	second := cleanupClock2501Step(t, w, p, 6, marker)
	readCount := obs.reads[row.Ordinal]
	cleanupSamples := samples
	w.inst.Sessions = w.store

	t.Logf("clock fixture: staged_skip=2->4->6 count=%d marker_ordinal=%d ages=%s->%s first=%q second=%q reads_after_first=%d reads_total=%d checkpoint_samples=%v", p.state.Count, row.Ordinal, firstAt.Sub(savedAt), secondAt.Sub(savedAt), first, second, firstReadCount, readCount, cleanupSamples)
	assert.Equal(t, time.Minute, secondAt.Sub(firstAt), "clock advances one minute between two real staged renders")
	assert.Equal(t, want, first, "stage one renders the marker with its checkpoint-start label")
	assert.Equal(t, want, second, "stage two must keep the checkpoint-start label after the clock advances")
	assert.Equal(t, 1, readCount, "the already seen historical marker ordinal must be read exactly once across the cleanup")
	assert.Equal(t, []time.Duration{0}, cleanupSamples, "the cleanup samples the clock exactly once, at its start")

	// The staged checkpoint above is intentionally not published. Start a
	// separate real assembly on the same saved history, outside its observer.
	samples = nil
	_, fresh := assemble()
	later := cleanupClock2501Line(t, fresh, marker)
	t.Logf("fresh start-of-turn control: age=%s line=%q", now.Sub(savedAt), later)
	assert.Equal(t, fmt.Sprintf("- turn 1 · archive_line=0 · 1m ago · %q", marker), later, "a separate start-of-turn render uses the new clock")
}

func cleanupClock2501Step(t *testing.T, w *partCWorld, p *windowCheckpoint, cut int, marker string) string {
	t.Helper()
	require.True(t, p.slideOldest(), "stage must evict a real completed pair")
	require.Equal(t, cut, p.state.Skip, "each stage advances to its own cursor")
	require.Equal(t, 8, p.state.Count, "eviction changes the cursor but adds no positions")
	require.NoError(t, p.rebuildBreadcrumb(t.Context(), w.al, false), "stage must re-render via the real breadcrumb code")
	p.refreshNotice()
	assert.Contains(t, p.messages[0].Content, fmt.Sprintf("archive_range={from:0,to:%d}", cut-1), "candidate carries the newly rendered archive range")
	return cleanupClock2501Line(t, p.messages, marker)
}

func cleanupClock2501Line(t *testing.T, messages []providers.Message, marker string) string {
	t.Helper()
	if !assert.NotEmpty(t, messages, "render yields a candidate") || !assert.Equal(t, "system", messages[0].Role) {
		return ""
	}
	var matches []string
	for line := range strings.SplitSeq(messages[0].Content, "\n") {
		if strings.Contains(line, strconv.Quote(marker)) {
			matches = append(matches, line)
		}
	}
	if !assert.Len(t, matches, 1, "historical user marker stays uniquely visible in the rendered system block") {
		return ""
	}
	return matches[0]
}
