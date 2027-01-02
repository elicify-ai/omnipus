//go:build goolm && stdjson

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §11 and §12 point 1: within one clean-up no place is read twice, also when a
// newer load frees room so that an older place is needed, and the block is the
// same as one worked out afresh.
func TestSkillRestoreBudget2501NewGreedyReachReadsOnce(t *testing.T) {
	const filler = 160
	w := newPartCWorld(t, 145_000, 0)
	pilot := budget2501Skill("heldout-remote-swatch", 11_250) // 4,500 tokens
	large := make([]partCSkill, 6)
	for i := range large {
		large[i] = budget2501Skill(fmt.Sprintf("heldout-large-%d", i), 12_500) // 5,000 tokens each
	}
	root := budget2501Mount(t, w, append([]partCSkill{pilot}, large...)...)
	older := budget2501Load(t, w, pilot, "heldout-pilot", true)
	cleanup2501Fill(t, w, filler)
	for i, s := range large {
		budget2501Load(t, w, s, fmt.Sprintf("heldout-large-load-%d", i), true)
	}
	cleanup2501EvictThrough(t, w, w.view(t))
	// Each complete load is user, call, result, reply. This leaves the
	// pilot well beyond the first dense ordinary and skill read pages.
	const startSkip = 4 + filler + 6*4
	require.Equal(t, startSkip, w.view(t).State.Skip)
	require.Equal(t, 2, older.Ordinal)
	partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The first swatch group is complete."}, "agent", nil)

	// The sixth large beginning is already eclipsed while its replacement
	// is live. It is the smaller page entering the evicted selection that
	// changes what fits and makes the old pilot reachable on stage two.
	replacement := partCSkill{large[5].slug, freshSkillBody("heldout-small-replacement", 1_250, false)}
	partCWriteProject(t, budget2501ProjectPath(root, replacement.slug), replacement)
	newPage := budget2501Load(t, w, replacement, "heldout-live-replacement", true)
	require.Equal(t, startSkip+3, newPage.Ordinal)
	const input = "Keep the newest painted marker in view."
	budget2501NewestPair(t, w, input)
	budget2501FreezeClock(t)
	ts, messages := budget2501Assemble(t, w, input)
	require.Equal(t, 25_000, ts.skillRecovery.bodyBudget, "fixture: aggregate, not quarter share, limits selection")
	start := w.view(t)
	require.Equal(t, startSkip, start.State.Skip)
	require.Equal(t, startSkip+7, start.State.Count, "fixture: one plain reply, a complete load turn and the newest pair are live")
	p, observer, restore := budget2501Checkpoint(t, w, ts, messages)

	budget2501Slide(t, w, p, startSkip+1)
	budget2501Suffix(t, p.breadcrumb, []partCSkill{large[4], large[3], large[2], large[1], large[0]}, "")
	assert.Zero(t, observer.reads[older.Ordinal], "the pilot's physical position was not reached before the selection changed")

	budget2501Slide(t, w, p, startSkip+5)
	assert.Equal(t, 1, observer.reads[older.Ordinal], "the eligible older pilot receives its first real read in stage two")
	for ordinal, count := range observer.reads {
		assert.Equal(t, 1, count, "physical archive position %d read more than once in one checkpoint", ordinal)
	}
	assert.Equal(t, 1, observer.reads[newPage.Ordinal], "newly evicted replacement was read from the archive")
	restore()

	// Publish the actual staged state with the checked store before asking
	// the non-memoized start-of-turn renderer for the same final archive.
	require.NoError(t, w.store.CommitWindow(t.Context(), w.provider.key, start.State, p.state))
	staged := cleanup2501Send(t, w, ts, p.messages)
	ref := budget2501Turn(w, input)
	ref.skillTurnStart = ts.skillTurnStart
	refMessages := w.al.assembleMessages(t.Context(), ref, nil, "", nil, nil)
	require.NoError(t, ref.contextWindowError())
	fresh := cleanup2501Send(t, w, ref, refMessages)
	require.Equal(t, staged.window.State, fresh.window.State, "both renders refer to the same committed archive")
	stagedPlain, stagedBlock := cleanup2501Prompt(t, staged)
	freshPlain, freshBlock := cleanup2501Prompt(t, fresh)
	assert.True(t, stagedBlock == freshBlock && stagedPlain == freshPlain && stagedPlain == stagedBlock,
		"complete staged Earlier block must equal the unchanged greedy selection on the final state")
	budget2501Suffix(t, stagedBlock, []partCSkill{replacement, large[4], large[3], large[2], large[1], pilot}, large[0].slug)
	assert.Zero(t, staged.occurrences(large[5].body), "the superseded sixth beginning never returns")
	stagedNotices, freshNotices := budget2501Notices(staged), budget2501Notices(fresh)
	if assert.Len(t, stagedNotices, 1, "staged eviction has one separate notice") {
		assert.True(t, strings.Contains(stagedNotices[0], "left your view this turn"), "notice accounts for eviction")
		assert.False(t, strings.Contains(stagedNotices[0], "shortened"), "no tool result was shortened")
	}
	assert.Empty(t, freshNotices, "fresh selection adds no cleanup notice")
}

// §9: a skill at the 1,000th place that left the window comes back, one further
// back gets neither text nor line, and nothing before a clear is read.
func TestSkillRestoreBudget2501SparseHistoryKeepsIndependentFloors(t *testing.T) {
	const cleared = "the cleared copper bookmark"
	const wanted = "the old visible plum bookmark"
	w := newPartCWorld(t, 95_000, 0)
	tooOld := budget2501Skill("heldout-outside-horizon", 1_250)
	boundary := budget2501Skill("heldout-at-horizon", 1_250)
	budget2501Mount(t, w, tooOld, boundary)
	clearedRow, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: cleared}, "user", nil)
	require.NoError(t, clearSessionWindow(w.store, w.provider.key))
	visible, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: wanted}, "user", nil)
	outside := budget2501Load(t, w, tooOld, "heldout-outside-load", true)
	inside := budget2501Load(t, w, boundary, "heldout-at-boundary-load", true)
	require.Equal(t, 0, clearedRow.Ordinal)
	require.Equal(t, 1, visible.Ordinal)
	require.Equal(t, 4, outside.Ordinal)
	require.Equal(t, 8, inside.Ordinal)
	const finalSkip = 1008 // ordinal 8 is exactly the 1,000th position
	budget2501SparseUntil(t, w, finalSkip-1)
	partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The last old swatch is noted."}, "agent", nil)
	const input = "Inspect the newest swatch."
	budget2501NewestPair(t, w, input)
	ts, messages := budget2501Assemble(t, w, input)
	start := w.view(t)
	require.Equal(t, finalSkip-1, start.State.Skip)
	require.Equal(t, 1, start.State.ClearFloor)
	p, observer, restore := budget2501Checkpoint(t, w, ts, messages)
	budget2501Slide(t, w, p, finalSkip)
	assert.Equal(t, 1000, p.state.Skip-inside.Ordinal, "boundary page is within the skill scan")
	assert.Equal(t, 1004, p.state.Skip-outside.Ordinal, "older page is outside the skill scan")
	assert.Equal(t, 1, observer.reads[visible.Ordinal], "ordinary projection physically reached the old user row")
	assert.Equal(t, 1, observer.reads[outside.Ordinal], "ordinary projection reached the older skill position without making it eligible")
	assert.Zero(t, observer.reads[clearedRow.Ordinal], "neither projection reads below ClearFloor")
	restore()
	require.NoError(t, w.store.CommitWindow(t.Context(), w.provider.key, start.State, p.state))
	out := cleanup2501Send(t, w, ts, p.messages)
	plain, block := cleanup2501Prompt(t, out)
	assert.True(t, plain == block, "the sparse projection reaches both outgoing representations")
	ordinary, _, _ := strings.Cut(block, "\n\n### Saved instructions for ")
	assert.True(t, strings.Contains(ordinary, "archive_range={from:1,to:1007}"), "ordinary range keeps its own clear floor")
	marker := false
	for line := range strings.SplitSeq(ordinary, "\n") {
		if strings.Contains(line, "archive_line=1 · ") && strings.Contains(line, `"`+wanted+`"`) {
			marker = true
			break
		}
	}
	assert.True(t, marker, "ordinary projection must reach the visible user marker 1,007 positions back")
	assert.False(t, strings.Contains(ordinary, cleared), "ordinary projection must never quote the cleared marker")
	budget2501Suffix(t, block, []partCSkill{boundary}, "")
	assert.False(t, strings.Contains(p.skillRecovery.text, tooOld.slug), "outside-horizon skill receives neither restored instructions nor advice")
}

// §4.C: never more than a quarter of the budget, also when the budget gets
// smaller between building the request and sending it.
func TestSkillRestoreBudget2501SendRepricesRestoredShare(t *testing.T) {
	full := budget2501Skill("heldout-always-full", 1_750)
	oldest := budget2501Skill("heldout-oldest-ordinary", 5_000) // 2,000 tokens
	middle := budget2501Skill("heldout-middle-ordinary", 2_500) // 1,000 tokens
	newest := budget2501Skill("heldout-newest-ordinary", 7_500) // 3,000 tokens
	w := newPartCWorld(t, 95_000, 0, full)
	budget2501Load(t, w, full, "heldout-saved-before-full", false)
	budget2501Mount(t, w, oldest, middle, newest)
	budget2501Load(t, w, oldest, "heldout-old-budget", true)
	budget2501Load(t, w, middle, "heldout-middle-budget", true)
	budget2501Load(t, w, newest, "heldout-new-budget", true)
	cleanup2501EvictThrough(t, w, w.view(t))
	w.close()
	// Only visibility changes. Full now comes from its normal injection,
	// despite there being an eligible historical by-name result on disk.
	w.cfg.Sandbox.SkillVisibility = map[string]string{full.slug: config.VisibilityFull}
	w = openPartCWorld(t, w.home, w.cfg, w.provider.key)
	const input = "Keep the ordinary swatch notes within the new window."
	partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: input}, "user", nil)
	start := w.view(t)
	ts := budget2501Turn(w, input)
	require.Empty(t, w.al.fullSkillsRefusal(ts), "fixture: real Full contribution fits the original request")
	initial := w.al.assembleMessages(t.Context(), ts, nil, "", nil, nil)
	require.NoError(t, ts.contextWindowError())
	require.GreaterOrEqual(t, ts.skillRecovery.bodyBudget, 6_000, "fixture: all three ordinary bodies fit before window resolution changes")

	rt := &agentLoopRunTurn{al: w.al, ts: ts, turnCtx: t.Context(), activeProvider: w.provider, llmModel: freshSkillModel}
	rf := &agentLoopRunTurnFallbacks{rt: rt}
	rq := &agentLoopRunTurnRequest{ri: &agentLoopRunTurnIteration{rf: rf, cfg: w.al.GetConfig(), messages: initial, activeModel: freshSkillModel}}
	rq.prepareCallMessages()
	require.NoError(t, ts.contextWindowError())
	require.NoError(t, rq.secretCardNoteErr)
	require.NotEmpty(t, rf.callMessages)
	require.Equal(t, "system", rf.callMessages[0].Role)
	require.True(t, strings.Contains(rf.callMessages[0].Content, oldest.body), "fixture: prepared request still carries the body the new share must omit")
	budget2501Suffix(t, rf.callMessages[0].Content, []partCSkill{newest, middle, oldest}, "")

	const wantBudget, wantShare = 16_000, 4_000
	require.Less(t, requestTokens(rf.callMessages, rf.providerToolDefs)+ts.skillRecovery.tokens(rf.callMessages), wantBudget,
		"fixture: even unrevised content fits the total request; only the ordinary quarter bound binds")
	budget2501ResolveSmallerWindow(t, w, rf.callMessages[0], full, wantBudget)
	require.NoError(t, rq.checkpointRequest(false), "real pre-send checkpoint re-evaluates the old assembled candidate")
	assert.Equal(t, wantShare, ts.skillRecovery.bodyBudget, "ordinary body allowance is a quarter of the actual resolved input budget")

	out := cleanup2501Send(t, w, ts, rf.callMessages)
	plain, block := cleanup2501Prompt(t, out)
	assert.True(t, plain == block, "the ordinary selection is the same in both outgoing representations")
	budget2501Suffix(t, block, []partCSkill{newest, middle}, oldest.slug)
	assert.Zero(t, out.occurrences(oldest.body), "non-fitting ordinary body is not sent")
	assert.Equal(t, 1, out.occurrences(full.body), "Full body is injected once, never restored as a second copy")
	assert.Equal(t, 1, strings.Count(out.messages[0].Content, full.body), "plain representation also has one Full body")
	assert.False(t, strings.Contains(ts.skillRecovery.text, full.slug), "Full skill has no restoration or reload line")
	assert.Equal(t, start.State, out.window.State, "repricing alone must not change the durable cursor or projection")
	assert.Empty(t, budget2501Notices(out), "no eviction or shortening notice for a share-only refresh")
}

func budget2501Skill(slug string, size int) partCSkill {
	return partCSkill{slug, freshSkillBody(slug, size, false)}
}

func budget2501ProjectPath(root, slug string) string {
	return filepath.Join(root, ".claude", "skills", slug, "SKILL.md")
}

func budget2501Mount(t *testing.T, w *partCWorld, skills ...partCSkill) string {
	t.Helper()
	root := t.TempDir()
	for _, s := range skills {
		path := budget2501ProjectPath(root, s.slug)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		partCWriteProject(t, path, s)
	}
	_, _, err := workspace.CreateMount(w.home, w.ws, partCProjectMount, root)
	require.NoError(t, err, "mount only the synthetic project")
	return root
}

func budget2501Load(t *testing.T, w *partCWorld, skill partCSkill, id string, project bool) session.ModelSlot {
	t.Helper()
	reqs := w.calls(t, "Read the invented swatch notebook.", partCLoad(id, skill.slug, 0))
	slot := partCResultInRound(t, w, reqs[0], reqs[1], id, skill.body)
	require.NotNil(t, slot.SkillPart, "genuine successful Skill load must be attested")
	require.Equal(t, session.SkillPart{Name: skill.slug, Offset: 0}, *slot.SkillPart)
	if project {
		require.True(t, slot.Message.Content == skill.body, "project body has the expected exact size and no path or wrapper")
	}
	return slot
}

func budget2501NewestPair(t *testing.T, w *partCWorld, input string) {
	t.Helper()
	partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: input}, "user", nil)
	partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The newest swatch stays visible."}, "agent", nil)
}

func budget2501SparseUntil(t *testing.T, w *partCWorld, target int) {
	t.Helper()
	start := w.view(t).State.Count
	require.Less(t, start, target)
	for n := start; n < target; n++ {
		_, view := partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", ReasoningContent: "Synthetic swatch note."}, "agent", nil)
		if (n-start+1)%32 == 0 || n+1 == target {
			cleanup2501EvictThrough(t, w, view)
		}
	}
}

func budget2501FreezeClock(t *testing.T) {
	t.Helper()
	old, fixed := breadcrumbNowFn, time.Now()
	breadcrumbNowFn = func() time.Time { return fixed }
	t.Cleanup(func() { breadcrumbNowFn = old })
}

func budget2501Turn(w *partCWorld, input string) *turnState {
	opts := processOptions{SessionKey: w.provider.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws, UserMessage: input}
	return newTurnState(w.inst, opts, w.al.newTurnEventScope(w.inst.ID, w.provider.key))
}

func budget2501Assemble(t *testing.T, w *partCWorld, input string) (*turnState, []providers.Message) {
	t.Helper()
	ts := budget2501Turn(w, input)
	messages := w.al.assembleMessages(t.Context(), ts, nil, "", nil, nil)
	require.NoError(t, ts.contextWindowError())
	return ts, messages
}

func budget2501Checkpoint(t *testing.T, w *partCWorld, ts *turnState, messages []providers.Message) (*windowCheckpoint, *cleanup2501Store, func()) {
	t.Helper()
	obs := &cleanup2501Store{UnifiedStore: w.store, reads: make(map[int]int)}
	w.inst.Sessions = obs
	restore := func() { w.inst.Sessions = w.store }
	t.Cleanup(restore)
	p, _, err := newWindowCheckpoint(t.Context(), ts, messages, w.al.GetConfig().Context)
	require.NoError(t, err)
	return p, obs, restore
}

func budget2501Slide(t *testing.T, w *partCWorld, p *windowCheckpoint, skip int) {
	t.Helper()
	require.True(t, p.slideOldest(), "real staged eviction must advance")
	require.Equal(t, skip, p.state.Skip, "stage must reach its own cursor")
	require.NoError(t, p.rebuildBreadcrumb(t.Context(), w.al, false))
	p.refreshNotice()
}

func budget2501Suffix(t *testing.T, block string, bodies []partCSkill, missing string) {
	t.Helper()
	const heading = "\n\n### Saved instructions for "
	var want strings.Builder
	for _, s := range bodies {
		fmt.Fprintf(&want, "%s%s\n\n%s", heading, s.slug, s.body)
	}
	if missing != "" {
		fmt.Fprintf(&want, "\n\n- %s: The part from offset 0 is no longer here. Load it again if you need it.", missing)
	}
	if at := strings.Index(block, heading); assert.GreaterOrEqual(t, at, 0, "at least one full saved beginning is visible") {
		assert.True(t, block[at:] == want.String(), "exact restored bodies, ordering and separate reload advice differ")
	}
}

func budget2501Notices(r partCRequest) []string {
	var notices []string
	for _, p := range r.messages[0].SystemParts {
		if strings.HasPrefix(p.Text, "[context notice: ") {
			notices = append(notices, p.Text)
		}
	}
	return notices
}

func budget2501ResolveSmallerWindow(t *testing.T, w *partCWorld, assembled providers.Message, full partCSkill, wantBudget int) {
	t.Helper()
	var fullBlocks []string
	for _, part := range assembled.SystemParts {
		if strings.HasPrefix(part.Text, "# Active Skills\n") && strings.Contains(part.Text, full.body) {
			fullBlocks = append(fullBlocks, part.Text)
		}
	}
	require.Len(t, fullBlocks, 1, "fixture: one real Full block supplies the input cost")
	// System text contributes one 12-character message frame, at 2/5
	// tokens per character. Pinned core separately reserves 1,000 for history.
	fullCost := (utf8.RuneCountInString(fullBlocks[0]) + 12) * 2 / 5
	require.Positive(t, fullCost)
	require.Equal(t, fullCost, int(w.inst.fullSkillTokens.Load()))
	pinnedCost := len(w.inst.ContextBuilder.BuildSystemPromptWithCache())*2/5 + 1_000
	preHeadroom := wantBudget + w.inst.MaxTokens + pinnedCost + fullCost
	resolved := (20*preHeadroom + 18) / 19 // ceil(20*X/19), the inverse of floor(19*W/20)
	old, exempt, unknown := w.inst.windowSnapshot()
	require.False(t, exempt || unknown)
	require.Less(t, resolved, old, "fixture: changed resolved window is smaller just before send")
	w.inst.mu.Lock()
	w.inst.applyWindowResolutionLocked(WindowResolution{Window: resolved, Source: WindowSourceOperator})
	w.inst.mu.Unlock()
	require.Equal(t, wantBudget, agentContextBudget(w.inst), "output reserve, ceiling-rounded headroom, pinned core and actual Full charge leave exactly 16,000")
}
