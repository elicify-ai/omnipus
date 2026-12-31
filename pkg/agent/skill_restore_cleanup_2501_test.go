//go:build goolm && stdjson

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	cleanup2501PageCap    = 9_000
	cleanup2501Start      = 1024
	cleanup2501Historical = "Find the first two pages of the swatch ledger."
	cleanup2501Input      = "Keep the newest painted swatch at the end of the ledger."
	cleanup2501Fresh      = "The newest swatch is blue."
	cleanup2501Groups     = 6
	cleanup2501Count      = cleanup2501Start + 1 + (cleanup2501Groups+1)*2
	cleanup2501End        = cleanup2501Count - 2
	cleanup2501Head       = "## Earlier in this conversation (evicted from the live window)\n"
)

// A forwarding observer, installed only during the one timed cleanup. It
// counts successful real addressed reads, not range calls or live snapshots.
type cleanup2501Store struct {
	*session.UnifiedStore
	reads     map[int]int
	ranges    [][2]int
	snapshots [][3]int // Skip, Count, live slot count
	commits   [][2]int // Skip before and after durable publication
	frontiers []int
	high      int
}

func (s *cleanup2501Store) ReadModelSlots(ctx context.Context, key string, from, to int, fn func(session.ModelSlot, []byte) error) error {
	s.ranges = append(s.ranges, [2]int{from, to})
	high := s.high
	err := s.UnifiedStore.ReadModelSlots(ctx, key, from, to, func(slot session.ModelSlot, raw []byte) error {
		if err := fn(slot, raw); err != nil {
			return err
		}
		s.reads[slot.Ordinal]++
		high = max(high, slot.Ordinal+1)
		return nil
	})
	if err == nil && high > s.high {
		s.high = high
		s.frontiers = append(s.frontiers, high)
	}
	return err
}

func (s *cleanup2501Store) WindowView(ctx context.Context, key string) (session.WindowView, error) {
	v, err := s.UnifiedStore.WindowView(ctx, key)
	if err == nil {
		s.snapshots = append(s.snapshots, [3]int{v.State.Skip, v.State.Count, len(v.Live)})
	}
	return v, err
}

func (s *cleanup2501Store) CommitWindow(ctx context.Context, key string, before, after memory.WindowState) error {
	if err := s.UnifiedStore.CommitWindow(ctx, key, before, after); err != nil {
		return err
	}
	s.commits = append(s.commits, [2]int{before.Skip, after.Skip})
	return nil
}

func cleanup2501EvictThrough(t *testing.T, w *partCWorld, v session.WindowView) {
	t.Helper()
	after := v.State.Clone()
	after.Skip, after.AnchorLine = after.Count, nil
	require.NoError(t, w.store.CommitWindow(t.Context(), w.provider.key, v.State, after), "fixture: publish the synthetic history as evicted")
}

func cleanup2501Fill(t *testing.T, w *partCWorld, count int) {
	t.Helper()
	var view session.WindowView
	for n := 0; n < count; n++ {
		text := fmt.Sprintf("Ledger note %04d: the violet dividers keep sorted swatches and their labels in the original order.", n)
		_, view = partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: text}, "agent", nil)
		if (n+1)%32 == 0 || n+1 == count {
			cleanup2501EvictThrough(t, w, view)
		}
	}
}

func cleanup2501AppendGroup(t *testing.T, w *partCWorld, id, result string) session.ModelSlot {
	t.Helper()
	call := scriptedToolCall(id, "read_file", `{"path":"ledger.txt"}`)
	issuer, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", ToolCalls: []providers.ToolCall{call}}, "agent", nil)
	slot, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "tool", ToolCallID: id, Content: result}, "tool", &issuer.Addr)
	return slot
}

func cleanup2501Turn(w *partCWorld) *turnState {
	opts := processOptions{SessionKey: w.provider.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws, UserMessage: cleanup2501Input}
	return newTurnState(w.inst, opts, w.al.newTurnEventScope(w.inst.ID, w.provider.key))
}

func cleanup2501LoadPages(t *testing.T, w *partCWorld, skill partCSkill) (first, later session.ModelSlot, offset int) {
	t.Helper()
	const firstID, laterID = "cleanup-page-zero", "cleanup-next-page"
	rounds := 0
	reqs := w.turn(t, cleanup2501Historical, func(r partCRequest) (*providers.LLMResponse, error) {
		rounds++
		switch rounds {
		case 1:
			return partCCall(r, partCLoad(firstID, skill.slug, 0))
		case 2:
			page, ok := partCFindTool(r, firstID)
			if !ok {
				return nil, errors.New("fixture: first page never reached the provider")
			}
			var err error
			offset, err = partCNext(page.Content)
			if err != nil {
				return nil, err
			}
			return partCCall(r, partCLoad(laterID, skill.slug, offset))
		default:
			return partCStop()
		}
	})
	require.Len(t, reqs, 3)
	require.Greater(t, offset, 160)
	require.Less(t, offset, partCPrefix)
	require.Equal(t, cleanup2501PageCap, offset, "fixture: configured cap sets the first cut in the ASCII body")
	first = partCResultInRound(t, w, reqs[0], reqs[1], firstID, skill.body[:offset])
	later = partCResultInRound(t, w, reqs[1], reqs[2], laterID, partCLaterText)
	// The design frames a partial page with the same continuation on both
	// ends. A mounted project load has no installed revision or path header.
	for i, page := range []session.ModelSlot{first, later} {
		from, next := i*cleanup2501PageCap, (i+1)*cleanup2501PageCap
		notice := fmt.Sprintf("Part of this skill: characters %d to %d of %d. Read the rest before you start: Skill with name %q and offset %d.", from, next-1, len(skill.body), skill.slug, next)
		require.True(t, page.Message.Content == notice+"\n"+skill.body[from:next]+"\n"+notice, "fixture: archived project page at offset %d is exact and path-independent", from)
	}
	require.NotNil(t, first.SkillPart)
	require.NotNil(t, later.SkillPart)
	require.Equal(t, session.SkillPart{Name: skill.slug, Offset: 0}, *first.SkillPart)
	require.Equal(t, session.SkillPart{Name: skill.slug, Offset: offset}, *later.SkillPart)
	return first, later, offset
}

// cleanup2501Prompt extracts the complete provider-visible Earlier block
// independently from the plain and structured representations. The send
// normalizer joins the separate relief notice onto plain system text but
// keeps it separate from Earlier in SystemParts.
func cleanup2501Prompt(t *testing.T, r partCRequest) (plain, structured string) {
	t.Helper()
	require.NotEmpty(t, r.messages)
	m := r.messages[0]
	require.Equal(t, "system", m.Role)
	require.Equal(t, 1, strings.Count(m.Content, cleanup2501Head), "exactly one Earlier block in plain Content")
	plain = m.Content[strings.Index(m.Content, cleanup2501Head):]
	const notice = "[context notice: "
	var parts, notices []string
	for _, p := range m.SystemParts {
		switch {
		case strings.HasPrefix(p.Text, cleanup2501Head):
			parts = append(parts, p.Text)
		case strings.HasPrefix(p.Text, notice):
			notices = append(notices, p.Text)
		}
	}
	require.Len(t, parts, 1, "exactly one independently captured Earlier block in SystemParts")
	if block, tail, found := strings.Cut(plain, "\n\n"+notice); found {
		require.Len(t, notices, 1, "strip only the separate outgoing pressure notice, not part of Earlier")
		require.True(t, notice+tail == notices[0], "plain pressure notice matches the separate structured notice")
		plain = block
	} else {
		require.Empty(t, notices, "plain and structured agree when there is no separate pressure notice")
	}
	return plain, parts[0]
}

// Use the production send boundary, not the turn bookkeeping's cached block.
// This helper sends only to the same in-process scripted provider as the turn.
func cleanup2501Send(t *testing.T, w *partCWorld, ts *turnState, messages []providers.Message) partCRequest {
	t.Helper()
	p := w.provider
	p.mu.Lock()
	p.requests, p.reply = nil, nil
	p.mu.Unlock()
	rt := &agentLoopRunTurn{al: w.al, ts: ts, turnCtx: t.Context(), activeProvider: p, llmModel: freshSkillModel}
	resp, err := rt.callProviderOnce(messages, nil)
	require.NoError(t, err, "fixture: real send reaches only the scripted provider")
	require.Equal(t, partCDone, resp.Content)
	p.mu.Lock()
	defer p.mu.Unlock()
	require.Len(t, p.requests, 1)
	return p.requests[0]
}

func cleanup2501AssertBlockParity(t *testing.T, w *partCWorld, ts *turnState, out []providers.Message, page session.ModelSlot, offset int) {
	t.Helper()
	got := cleanup2501Send(t, w, ts, out)
	plain, structured := cleanup2501Prompt(t, got)
	// Characterization control: the one-pass assembler freshly reads the same
	// final durable state, without a prior staged checkpoint to reuse. Give it
	// the same initiating ordinal so reload-attempt accounting is identical.
	ref := cleanup2501Turn(w)
	ref.skillTurnStart = ts.skillTurnStart
	reference := w.al.assembleMessages(t.Context(), ref, nil, "", nil, nil)
	require.NoError(t, ref.contextWindowError())
	referenceRequest := cleanup2501Send(t, w, ref, reference)
	wantPlain, wantStructured := cleanup2501Prompt(t, referenceRequest)
	require.Equal(t, got.window.State, referenceRequest.window.State, "same durable state for both sends")
	t.Logf("Earlier characterization: staged_len=%d staged_sha256=%x single_pass_len=%d single_pass_sha256=%x", len(structured), sha256.Sum256([]byte(structured)), len(wantStructured), sha256.Sum256([]byte(wantStructured)))
	assert.True(t, structured == wantStructured, "entire structured Earlier block differs from the uncached single-pass render")
	assert.True(t, plain == wantPlain, "entire plain Earlier block differs from the uncached single-pass render")
	assert.True(t, plain == structured && wantPlain == wantStructured, "both provider representations carry the same entire block")

	ordinary, recovered, found := strings.Cut(structured, "\n\n### Saved instructions for "+partCSlug+"\n\n")
	require.True(t, found, "restored beginning follows the ordinary breadcrumb")
	assert.True(t, strings.Contains(ordinary, fmt.Sprintf("archive_range={from:0,to:%d}", cleanup2501End-1)), "ordinary breadcrumb reaches the last staged eviction")
	assert.True(t, strings.Contains(ordinary, "earlier ranges"), "ordinary snippets hit the normal budget")
	assert.True(t, strings.Contains(ordinary, "just now"), "historical user snippets use the pinned relative clock")
	newest := strings.Index(ordinary, `tool_call_id="cleanup-step-6"`)
	oldest := strings.Index(ordinary, `tool_call_id="cleanup-step-1"`)
	assert.True(t, newest >= 0 && oldest > newest, "ordinary evicted results remain newest first")
	assert.True(t, strings.HasPrefix(recovered, page.Message.Content), "recovered beginning is byte-exact, including the actual continuation")
	assert.True(t, partCInviteAt(recovered, offset), "later page is named by offset with reload advice")
	assert.Zero(t, got.occurrences(partCLaterText), "later-page instructions are never replayed")
	assert.Equal(t, cleanup2501Fresh, freshSkillResult(t, got.messages, "cleanup-newest").Content)
}

func TestSkillRestoreCleanup2501ReadsEvictedPositionsOnce(t *testing.T) {
	// Exactly six saved places from the real two-page turn follow the filler.
	skill := partCSkill{partCSlug, partCMarkedBody("cleanup-ledger", 24_000, 10_500)}
	w := newPartCWorld(t, 95_000, cleanup2501PageCap)
	partCMountProject(t, w, skill)
	cleanup2501Fill(t, w, cleanup2501Start-6)
	page, later, offset := cleanup2501LoadPages(t, w, skill)
	history := w.view(t)
	require.Equal(t, cleanup2501Start, history.State.Count)
	cleanup2501EvictThrough(t, w, history)
	ts := cleanup2501Turn(w)
	user, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: cleanup2501Input}, "user", nil)
	require.Equal(t, cleanup2501Start, user.Ordinal)
	// Pin all user-snippet labels near the exact saved initiating clock. The
	// archive writes its real timestamps; the observer changes no disk bytes.
	oldClock := breadcrumbNowFn
	fixedClock := time.Unix(user.TS, 0).Add(15 * time.Second)
	breadcrumbNowFn = func() time.Time { return fixedClock }
	t.Cleanup(func() { breadcrumbNowFn = oldClock })

	// Lower only the real share setting, after the Skill loads. Any one older
	// group alone fails this share; only the newest group fits the 4/5 target.
	require.NoError(t, w.al.MutateConfig(func(cfg *config.Config) error {
		cfg.Context.ToolResultShareFraction = 0.05
		return nil
	}))
	groupBody := freshSkillBody("cleanup-pressure", 16_000, false)
	window, _, _ := w.inst.windowSnapshot()
	share := toolResultShareLimit(w.al.GetConfig().Context, window)
	for n := 1; n <= cleanup2501Groups; n++ {
		s := cleanup2501AppendGroup(t, w, fmt.Sprintf("cleanup-step-%d", n), groupBody)
		require.Greater(t, estimateMessageTokens(s.Message), share)
	}
	fresh := cleanup2501AppendGroup(t, w, "cleanup-newest", cleanup2501Fresh)
	require.LessOrEqual(t, estimateMessageTokens(fresh.Message), share*4/5)
	start := w.view(t)
	require.Equal(t, cleanup2501Start, start.State.Skip)
	require.Equal(t, cleanup2501Count, start.State.Count)
	require.Zero(t, start.State.ClearFloor)
	require.Empty(t, start.Excluded)
	require.Empty(t, start.ExpiryNote)
	partCEvicted(t, start, page)
	partCEvicted(t, start, later)
	candidate := w.al.assembleMessages(t.Context(), ts, nil, "", nil, nil)
	require.NoError(t, ts.contextWindowError())
	require.True(t, strings.Contains(ts.windowBreadcrumb, page.Message.Content), "fixture: pre-cleanup assembled the real saved beginning")
	require.Less(t, requestTokens(candidate, nil)+ts.skillRecovery.tokens(candidate), agentContextBudget(w.inst), "fixture: share pressure alone selects whole-group stages")
	// Hash deterministic workload inputs, independent of temporary session IDs
	// and filesystem paths. The actual saved page is included separately.
	workload := fmt.Sprintf("%d/%d/%d/%d/%s/%s/%s/%s/%s", cleanup2501Start, cleanup2501End, share, offset, skill.body, cleanup2501Historical, cleanup2501Input, groupBody, cleanup2501Fresh)
	t.Logf("cleanup fixture: parameters_sha256=%x saved_beginning_sha256=%x saved_later_sha256=%x beginning_ordinal=%d later_ordinal=%d offset=%d share=%d", sha256.Sum256([]byte(workload)), sha256.Sum256([]byte(page.Message.Content)), sha256.Sum256([]byte(later.Message.Content)), page.Ordinal, later.Ordinal, offset, share)

	observed := &cleanup2501Store{UnifiedStore: w.store, reads: make(map[int]int, 1013), high: cleanup2501Start}
	w.inst.Sessions = observed
	before := time.Now()
	out, changed, err := w.al.checkpointWindow(t.Context(), ts, candidate, nil, false)
	elapsed := time.Since(before)
	w.inst.Sessions = w.store
	require.NoError(t, err, "whole real checkpoint completes")
	require.True(t, changed, "whole real checkpoint reports staged progress")
	after := w.view(t)
	cleanup2501AssertReads(t, observed, start, after, elapsed)
	cleanup2501AssertBlockParity(t, w, ts, out, page, offset)
}

func cleanup2501AssertReads(t *testing.T, obs *cleanup2501Store, start, end session.WindowView, elapsed time.Duration) {
	t.Helper()
	ordinals := slices.Sorted(maps.Keys(obs.reads))
	require.NotEmpty(t, ordinals, "instrument: forwarded real disk callbacks")
	var total int
	for _, times := range obs.reads {
		total += times
	}
	rangeStarts := make([]int, 0, len(obs.ranges))
	for _, r := range obs.ranges {
		rangeStarts = append(rangeStarts, r[0])
	}
	const upper = 1000 + (cleanup2501End - cleanup2501Start)
	t.Logf("whole cleanup elapsed_ns=%d snapshots_skip_count_live=%v commits=%v start_skip=%d final_skip=%d count=%d staged_cuts=%v", elapsed.Nanoseconds(), obs.snapshots, obs.commits, start.State.Skip, end.State.Skip, end.State.Count, obs.frontiers)
	t.Logf("evicted positions: callbacks=%d distinct=%d ordinal_min=%d ordinal_max=%d repeated_callbacks=%d required_upper_bound=%d range_starts=%v", total, len(ordinals), ordinals[0], ordinals[len(ordinals)-1], total-len(ordinals), upper, rangeStarts)
	require.Equal(t, cleanup2501End, end.State.Skip, "fixture: all six older groups left, but the newest group stayed")
	require.Equal(t, cleanup2501Count, end.State.Count, "cleanup published no extra slots")
	require.Equal(t, [][2]int{{cleanup2501Start, cleanup2501End}}, obs.commits, "one real durable publication")
	require.Contains(t, obs.snapshots, [3]int{cleanup2501Start, cleanup2501Count, cleanup2501Count - cleanup2501Start}, "initial live snapshot counted separately")
	require.Equal(t, []int{1027, 1029, 1031, 1033, 1035, 1037}, obs.frontiers, "real reads reached the high-water mark of each staged cut, not one bulk eviction")
	require.GreaterOrEqual(t, len(ordinals), 1000, "fixture: archive selection exercised the full skill scan horizon")
	assert.GreaterOrEqual(t, ordinals[0], cleanup2501Start-1000, "cleanup must not read before its initial thousand-place horizon")
	assert.Equal(t, cleanup2501End-1, ordinals[len(ordinals)-1], "reader stops before the retained group")
	assert.LessOrEqual(t, total, upper, "ordinary and skill reads together must stay within the initial thousand plus newly evicted positions")
	assert.Equal(t, 0, total-len(ordinals), "no evicted position may be read twice in one cleanup")
}

// This is the serialized view of the actual arguments captured by Chat. It
// includes both system representations, tool definitions and model, but is
// not a vendor HTTP encoding and does not include provider options/headers.
func cleanup2501RequestSize(t *testing.T, r partCRequest) int {
	t.Helper()
	data, err := json.Marshal(struct {
		Model    string                     `json:"model"`
		Messages []providers.Message        `json:"messages"`
		Tools    []providers.ToolDefinition `json:"tools"`
	}{r.model, r.messages, r.defs})
	require.NoError(t, err)
	return len(data)
}

func TestSkillRestoreCleanup2501OverflowRetryKeepsCursor(t *testing.T) {
	skill := partCSkill{partCSlug, freshSkillBody("cleanup-stationary-history", 7300, false)}
	w := newPartCWorld(t, 94_000, 0, skill)
	const historical = "cleanup-stationary-skill"
	reqs := w.calls(t, "Save the notebook for a later request.", partCLoad(historical, skill.slug, 0))
	page := partCResultInRound(t, w, reqs[0], reqs[1], historical, skill.body)
	require.NotNil(t, page.SkillPart)
	require.Equal(t, session.SkillPart{Name: skill.slug, Offset: 0}, *page.SkillPart)
	cleanup2501EvictThrough(t, w, w.view(t))
	start := w.view(t)
	require.Equal(t, 4, start.State.Count, "fixture: exactly one completed prior user/tool/assistant turn")
	require.Equal(t, start.State.Count, start.State.Skip, "fixture: no prior live group can be removed")
	require.Nil(t, start.Anchor)
	require.Empty(t, start.Live)
	partCEvicted(t, start, page)

	const input = "Read the little swatch list and keep the result."
	const refusal = "status 400: context_length_exceeded"
	fresh := freshSkillBody("cleanup-stationary-fresh", 1200, false)
	read := w.read(t, "cleanup-stationary-read", fresh)
	var mu sync.Mutex
	var retryEvents []LLMRetryPayload
	w.al.SetEventSyncTap(func(e Event) {
		if p, ok := e.Payload.(LLMRetryPayload); e.Kind == EventKindLLMRetry && ok && e.Meta.SessionKey == w.provider.key {
			mu.Lock()
			retryEvents = append(retryEvents, p)
			mu.Unlock()
		}
	})
	t.Cleanup(func() { w.al.SetEventSyncTap(nil) })
	step := 0
	requests := w.turn(t, input, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 1:
			return partCCall(r, read)
		case 2:
			return nil, errors.New(refusal)
		default:
			return partCStop()
		}
	})
	require.Len(t, requests, 3, "initial tool selection, rejected candidate, then one real resend")
	mu.Lock()
	events := slices.Clone(retryEvents)
	mu.Unlock()
	require.Len(t, events, 1, "one real retry event, not two unrelated model calls")
	assert.Equal(t, 1, events[0].Attempt)
	assert.Equal(t, "context_limit", events[0].Reason)
	assert.Contains(t, events[0].Error, "context_length_exceeded")

	first, next := requests[1], requests[2]
	cleanup2501AssertStationary(t, start, first, next, read.ID, input)
	beforePlain, beforeStructured := cleanup2501Prompt(t, first)
	afterPlain, afterStructured := cleanup2501Prompt(t, next)
	assert.True(t, beforePlain == beforeStructured && afterPlain == afterStructured, "plain and structured outgoing Earlier blocks agree on both attempts")
	assert.Equal(t, 1, strings.Count(beforeStructured, page.Message.Content), "first send carries the exact restored page")
	assert.Zero(t, next.occurrences(skill.body), "retry removes the restored instructions, not just the section heading")
	assert.True(t, partCLineHas(afterStructured, skill.slug, "load it again") && partCInviteAt(afterStructured, 0), "retry keeps exact offset-zero reload advice")
	archived := w.archivedResult(t, read.ID, fresh)
	assert.True(t, archived.Message.Content == freshSkillResult(t, first.messages, read.ID).Content, "first candidate carries the exact whole saved fresh result")
	assert.True(t, archived.Message.Content == freshSkillResult(t, next.messages, read.ID).Content, "retry keeps the exact whole fresh result")
	beforeSize, afterSize := cleanup2501RequestSize(t, first), cleanup2501RequestSize(t, next)
	t.Logf("context-limit retry: initial_skip=%d initial_count=%d first_skip_count=%d/%d retry_skip_count=%d/%d provider_argument_json_bytes=%d->%d retry_reason=%s", start.State.Skip, start.State.Count, first.window.State.Skip, first.window.State.Count, next.window.State.Skip, next.window.State.Count, beforeSize, afterSize, events[0].Reason)
	assert.Less(t, afterSize, beforeSize, "the next actual scripted-provider request is smaller")
}

func cleanup2501AssertStationary(t *testing.T, start session.WindowView, first, next partCRequest, id, input string) {
	t.Helper()
	for _, r := range []partCRequest{first, next} {
		assert.Equal(t, start.State.Skip, r.window.State.Skip, "retry must not move the cursor")
		assert.Equal(t, start.State.Count+3, r.window.State.Count, "only one initiating input and one complete fresh group were added")
		require.Len(t, r.window.Live, 3, "no older live prefix can be evicted to make the retry smaller")
		assert.Equal(t, input, r.window.Live[0].Message.Content)
		assert.Equal(t, "user", r.window.Live[0].Message.Role)
		assert.Equal(t, "assistant", r.window.Live[1].Message.Role)
		require.Len(t, r.window.Live[1].Message.ToolCalls, 1)
		assert.Equal(t, id, r.window.Live[1].Message.ToolCalls[0].ID)
		assert.Equal(t, "tool", r.window.Live[2].Message.Role)
		assert.Equal(t, id, r.window.Live[2].Message.ToolCallID)
	}
}
