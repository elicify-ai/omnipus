//go:build goolm && stdjson

package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2501 repair (findings F1-F3 in 2501-CODE-REVIEW.md). The oracles come from
// the decision 2026-12-30-2501-skill-text-reaches-the-model.md, section 4 and
// section 7 points 1, 3, 4 and 6:
//
//   - §4.C: the restored beginning is the first 5,000 tokens (12,500
//     characters by our own estimate), and "A longer one ends with the line
//     from B: where to read on."
//   - §4.B: the Skill tool's continuation line is
//     `Part of this skill: characters 0 to <next-1> of <total>. Read the rest
//     before you start: Skill with name "<name>" and offset <next>.`
//   - §7.3: the beginning comes back with the line where to read on.
//   - §7.6: after everything old has gone, restored skill texts leave the
//     block oldest-first and are only named, before a fresh result is
//     shortened; the restored text counts in the budget.
//
// F4 is not repaired and intentionally has no test here.

const (
	readOn2501Slug      = "readon-notebook"
	readOn2501EndNotice = "End of skill."
	// Plain filler in the live turn keeps the budget well above 20,000 tokens,
	// so the quarter-budget cap still holds the restored 5,000-token beginning
	// (sentToolSurfaceTokens now counts only tools really sent).
	readOn2501HistoryFillerChars = 50_000
)

// readOn2501Runes returns runes [from, from+count) of s.
func readOn2501Runes(s string, from, count int) string {
	r := []rune(s)
	return string(r[from : from+count])
}

// readOn2501Line is the Skill tool's continuation line (§4.B) for a part of
// count characters starting at from out of total.
func readOn2501Line(name string, from, count, total int) string {
	next := from + count
	return fmt.Sprintf(`Part of this skill: characters %d to %d of %d. Read the rest before you start: Skill with name %q and offset %d.`,
		from, next-1, total, name, next)
}

var readOn2501NextOffset = regexp.MustCompile(`Read the rest before you start: Skill with name "([^"]+)" and offset ([0-9]+)\.`)

// readOn2501NamedOffset extracts the offset of a continuation line for slug.
func readOn2501NamedOffset(block, slug string) (int, bool) {
	for _, m := range readOn2501NextOffset.FindAllStringSubmatch(block, -1) {
		if m[1] != slug {
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

// newReadOn2501World builds the fixture world without installed skills, with
// Skill and read_file allowed and opted in at Full visibility, plus any extra
// tools the row needs. It otherwise mirrors newPartCWorld.
func newReadOn2501World(t *testing.T, window, pageCap int, extraTools ...string) *partCWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, home+"/config.json")
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = home + "/agents"
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: freshSkillModel}
	cfg.Agents.Defaults.MaxTokens = 1024
	cfg.Agents.Defaults.MaxToolIterations = 12
	cfg.Agents.List = []config.AgentConfig{persistSkillGrantFixture(t, home, config.AgentConfig{
		ID: "mia", Home: home + "/agents/mia", ContextWindowOverride: &window,
	})}
	for name := range cfg.Sandbox.ToolPolicies {
		cfg.Sandbox.ToolPolicies[name] = "deny"
	}
	cfg.Sandbox.ToolPolicies["Skill"] = "allow"
	cfg.Sandbox.ToolPolicies["read_file"] = "allow"
	levels := map[string]string{"Skill": "full", "read_file": "full"}
	for _, name := range extraTools {
		cfg.Sandbox.ToolPolicies[name] = "allow"
		levels[name] = "full"
	}
	cfg.Sandbox.ToolVisibility = freshInstallLevels(levels)
	cfg.Context.BuiltinSuccessCap = pageCap
	// These rows isolate total request pressure, not the independent limit
	// for the tool-result share of the window.
	cfg.Context.ToolResultShareFraction = 1
	return openPartCWorld(t, home, cfg, "")
}

// readOn2501WindowForBudget returns the smallest model window whose context
// budget B equals targetBudget (contextBudget, the ADR-066 formula §4.C uses).
func readOn2501WindowForBudget(t *testing.T, maxTokens, pinned, targetBudget int) int {
	t.Helper()
	base := targetBudget + maxTokens + pinned
	window := (base*20+18)/19 + 2
	for contextBudget(window, maxTokens, pinned) < targetBudget {
		window++
	}
	for window > 0 && contextBudget(window-1, maxTokens, pinned) >= targetBudget {
		window--
	}
	require.GreaterOrEqual(t, contextBudget(window, maxTokens, pinned), targetBudget, "fixture: computed window budget")
	require.LessOrEqual(t, contextBudget(window, maxTokens, pinned), targetBudget+2, "fixture: computed window budget is exact")
	return window
}

// readOn2501SetBudget sets the instance's model window to the smallest window
// whose budget B equals targetBudget, and returns the resulting budget.
func readOn2501SetBudget(t *testing.T, w *partCWorld, targetBudget int) int {
	t.Helper()
	maxTokens := w.inst.MaxTokens
	pinned := pinnedCoreOverheadTokens(w.inst) + int(w.inst.fullSkillTokens.Load())
	window := readOn2501WindowForBudget(t, maxTokens, pinned, targetBudget)
	w.inst.mu.Lock()
	w.inst.ContextWindow = window
	w.inst.WindowSource = WindowSourceOperator
	w.inst.mu.Unlock()
	budget := agentContextBudget(w.inst)
	require.GreaterOrEqual(t, budget, targetBudget, "fixture: computed window budget")
	require.LessOrEqual(t, budget, targetBudget+2, "fixture: computed window budget is exact")
	t.Logf("fixture: target_budget=%d window=%d budget=%d max_tokens=%d pinned=%d", targetBudget, window, budget, maxTokens, pinned)
	return budget
}

// readOn2501LiveTokens returns the token estimate of the live window messages
// exactly as recoveryWindowHistory hands them to trimWindowChecked.
func readOn2501LiveTokens(t *testing.T, w *partCWorld) int {
	t.Helper()
	view := w.view(t)
	msgs, _ := view.History()
	return sumMessageTokens(msgs)
}

// --- F1, loaded in one piece -------------------------------------------------

func TestSkillRestoreReadOn2501SinglePiece(t *testing.T) {
	const size = 13_400 // 12,500 restored characters plus 900 left to read
	body := freshSkillBody("readon-single", size, true)
	require.Equal(t, size, utf8.RuneCountInString(body), "fixture: long multi-byte skill body length in characters")
	require.Greater(t, len(body), size, "fixture: body really carries multi-byte characters")
	s := partCSkill{readOn2501Slug, body}
	w := newReadOn2501World(t, 95_000, 0)
	partCMountProject(t, w, s)

	load := w.calls(t, "Load the whole notebook.", partCLoad("readon-single-load", s.slug, 0))
	page := freshSkillResult(t, load[1].messages, "readon-single-load")
	require.Equal(t, body, page.Content, "fixture: the 13,400-character skill loads in one piece with no continuation notice")
	slot := w.archivedResult(t, "readon-single-load", body)
	w.evictEarlierTurns(t)

	const secondID = "readon-single-read-on"
	var calledOffset int
	called := false
	reqs := w.turn(t, "Continue the notebook from the restored beginning.", func(r partCRequest) (*providers.LLMResponse, error) {
		if called {
			return partCStop()
		}
		off, ok := readOn2501NamedOffset(r.earlier(), s.slug)
		if !ok {
			return partCStop()
		}
		called = true
		calledOffset = off
		return partCCall(r, partCLoad(secondID, s.slug, off))
	})
	first := reqs[0]
	partCEvicted(t, first.window, slot)

	block := first.earlier()
	prefix := readOn2501Runes(body, 0, partCPrefix)
	wantLine := readOn2501Line(s.slug, 0, partCPrefix, size)
	require.Contains(t, block, prefix, "restored block must hold the first 12,500 characters of the skill")
	require.Contains(t, block, wantLine+"\n"+prefix,
		"restored beginning of a longer skill must open with the Skill tool's continuation line and the right numbers %q, followed by a line break and the first 12,500 characters; block starts %q",
		wantLine, block[:min(len(block), 400)])
	assert.Equal(t, 1, strings.Count(block, prefix), "restored beginning appears once in Earlier")
	assert.NotContains(t, block, readOn2501Runes(body, 0, partCPrefix+1), "restored block must stop at exactly 12,500 characters")

	// RED on 68656028d842: clipSavedSkill returns the cut prefix with no
	// continuation line at all.
	require.True(t, strings.HasSuffix(strings.TrimRight(block, "\n"), wantLine),
		"restored beginning of a longer skill must end with the Skill tool's continuation line and the right numbers %q; block ends %.200q",
		wantLine, block[max(0, len(block)-200):])
	require.Equal(t, partCPrefix, calledOffset, "scripted model must call Skill with the offset named in the restored line")
	require.Len(t, reqs, 2, "the Skill call at the named offset must reach the provider once")

	answer := freshSkillResult(t, reqs[1].messages, secondID).Content
	remaining := readOn2501Runes(body, partCPrefix, size-partCPrefix)
	assert.Equal(t, remaining+"\n"+readOn2501EndNotice, answer,
		"beginning plus the answer at the named offset must give the original text without a gap and without an overlap")
}

// --- F1, first saved part longer than the restore limit ---------------------

func TestSkillRestoreReadOn2501FirstSavedPartReplacesOldLine(t *testing.T) {
	const size, pageCap = 42_000, 22_000
	body := freshSkillBody("readon-paged", size, false)
	require.Equal(t, size, utf8.RuneCountInString(body))
	s := partCSkill{readOn2501Slug, body}
	w := newReadOn2501World(t, 95_000, pageCap)
	partCMountProject(t, w, s)

	firstPage := w.calls(t, "Load the first page.", partCLoad("readon-paged-load", s.slug, 0))
	page := freshSkillResult(t, firstPage[1].messages, "readon-paged-load").Content
	match := readOn2501NextOffset.FindStringSubmatch(page)
	require.NotNil(t, match, "fixture: saved first part advertises its continuation")
	require.Equal(t, s.slug, match[1], "fixture: saved first part names its skill")
	offset, err := strconv.Atoi(match[2])
	require.NoError(t, err)
	require.Equal(t, pageCap, offset, "fixture: configured page cap sets the saved first cut")
	oldLine := readOn2501Line(s.slug, 0, pageCap, size)
	require.Contains(t, page, oldLine, "fixture: saved first part carries the old continuation line with its page numbers")
	slot := w.archivedResult(t, "readon-paged-load", body[:pageCap])
	w.evictEarlierTurns(t)

	const secondID = "readon-paged-read-on"
	var calledOffset int
	called := false
	reqs := w.turn(t, "Continue the notebook from the restored beginning.", func(r partCRequest) (*providers.LLMResponse, error) {
		if called {
			return partCStop()
		}
		off, ok := readOn2501NamedOffset(r.earlier(), s.slug)
		if !ok {
			return partCStop()
		}
		called = true
		calledOffset = off
		return partCCall(r, partCLoad(secondID, s.slug, off))
	})
	first := reqs[0]
	partCEvicted(t, first.window, slot)

	block := first.earlier()
	prefix := readOn2501Runes(body, 0, partCPrefix)
	wantLine := readOn2501Line(s.slug, 0, partCPrefix, size)
	require.Contains(t, block, prefix, "restored block must hold the first 12,500 characters of the saved part")
	assert.NotContains(t, block, readOn2501Runes(body, 0, partCPrefix+1), "restored block must stop at exactly 12,500 characters")

	// RED on 68656028d842: clipSavedSkill keeps the saved page's old notices
	// (0..21999, offset 22000) while the middle of that page is cut off.
	assert.Zero(t, first.occurrences(oldLine),
		"the old continuation line with the saved page's numbers must not be in the request any more")
	assert.Contains(t, block, wantLine,
		"the restored part must carry the continuation line for what is really there (0..12499, next offset 12500)")
	require.Equal(t, partCPrefix, calledOffset, "scripted model must call Skill with the offset named in the replaced line")
	require.Len(t, reqs, 2, "the Skill call at the named offset must reach the provider once")

	answer := freshSkillResult(t, reqs[1].messages, secondID).Content
	// The Skill tool frames a middle part with the same notice at top and end.
	firstLine, _, _ := strings.Cut(answer, "\n")
	require.Contains(t, firstLine, fmt.Sprintf("characters %d to ", partCPrefix), "answer page must start at the named offset")
	bodyText := strings.TrimSuffix(strings.TrimPrefix(answer, firstLine+"\n"), "\n"+firstLine)
	wantPage := readOn2501Runes(body, partCPrefix, utf8.RuneCountInString(bodyText))
	assert.Equal(t, wantPage, bodyText,
		"answer page must be the exact original characters from the named offset with no gap and no overlap")
}

// --- F1 guard: an uncut skill has no continuation line ----------------------

func TestSkillRestoreReadOn2501ShortSkillHasNoLine(t *testing.T) {
	body := freshSkillBody("readon-short", 1500, false)
	s := partCSkill{readOn2501Slug, body}
	w := newReadOn2501World(t, 95_000, 0)
	partCMountProject(t, w, s)
	w.calls(t, "Load the short notebook.", partCLoad("readon-short-load", s.slug, 0))
	slot := w.archivedResult(t, "readon-short-load", body)
	w.evictEarlierTurns(t)

	r := w.turn(t, "Check the short notebook.", nil)[0]
	partCEvicted(t, r.window, slot)
	partCExactlyOnce(t, r, body)
	// Guard: this row is already green on 68656028d842 (no skill carries a
	// continuation line there). It guards §7.3: only a skill that was cut
	// gets the "where to read on" wording.
	assert.NotContains(t, r.earlier(), "Part of this skill:", "an uncut restored skill must not carry a continuation line")
	assert.NotContains(t, r.earlier(), "Read the rest before you start", "an uncut restored skill has no rest to read on")
}

// --- F2: pre-turn trim counts restored text and drops it before fresh ------

type readOn2501TrimWorld struct {
	*partCWorld
	skill      partCSkill
	skillSlot  session.ModelSlot
	freshSlot  session.ModelSlot
	freshCall  providers.ToolCall
	freshBody  string
	freshWhole string
	fence      int
}

func newReadOn2501TrimWorld(t *testing.T, skillSize int, freshSize int) *readOn2501TrimWorld {
	t.Helper()
	skill := partCSkill{readOn2501Slug, freshSkillBody("readon-long", skillSize, false)}
	freshBody := freshSkillBody("readon-fresh-keep", freshSize, false)
	w := newReadOn2501World(t, 95_000, 0)
	partCMountProject(t, w, skill)

	w.calls(t, "Load the long notebook.", partCLoad("readon-trim-load", skill.slug, 0))
	skillSlot := w.archivedResult(t, "readon-trim-load", skill.body)

	fence := w.view(t).State.Count
	read := w.read(t, "readon-trim-fresh", freshBody)
	readPrompt := strings.Repeat("q", readOn2501HistoryFillerChars) + " Read the fixture file and keep its result."
	w.calls(t, readPrompt, read)
	freshSlot := w.archivedResult(t, read.ID, freshBody)
	require.Contains(t, freshSlot.Message.Content, freshBody, "fixture: the fresh tool result reached the archive whole")

	// Old turns are gone: evict everything before the fresh-result turn.
	for w.view(t).State.Skip < fence {
		w.trimOldTurn(t)
	}
	view := w.view(t)
	partCEvicted(t, view, skillSlot)
	_, freshLive := view.Slot(freshSlot.Ordinal)
	require.True(t, freshLive, "fixture: fresh tool result is live in the retained window")
	return &readOn2501TrimWorld{
		partCWorld: w, skill: skill, skillSlot: skillSlot, freshSlot: freshSlot,
		freshCall: read, freshBody: freshBody, freshWhole: freshSlot.Message.Content, fence: fence,
	}
}

// readOn2501SkillCharge estimates the restored skill subsection's charge in
// the same 2.5 characters/token heuristic §4.C uses for fullSkillTokens. It
// starts at render's saved-instructions heading, or at the named-only line
// after the body is dropped.
func readOn2501SkillCharge(block, slug string) int {
	start := strings.Index(block, "\n\n### Saved instructions for ")
	if start < 0 {
		start = strings.Index(block, "\n\n- "+slug+":")
	}
	if start < 0 {
		return 0
	}
	return utf8.RuneCountInString(block[start:]) * 2 / 5
}

// sizeWindowForRestoredSkill sets a window whose budget fits the live history
// and tool surface plus slack, but not plus the 5,000-token restored beginning.
func (f *readOn2501TrimWorld) sizeWindowForRestoredSkill(t *testing.T) (history, surface, budget int) {
	t.Helper()
	history = readOn2501LiveTokens(t, f.partCWorld)
	surface = f.al.sentToolSurfaceTokens(f.inst, "", f.provider.key)
	const slack = 2_500 // less than the 5,000-token restored beginning, leaving it no room
	budget = readOn2501SetBudget(t, f.partCWorld, history+surface+slack)
	require.GreaterOrEqual(t, budget/4, partCPerSkill, "fixture: quarter-budget cap must hold the restored 5,000-token beginning")
	require.LessOrEqual(t, history+surface, budget, "fixture: history alone fits the budget")
	require.Less(t, budget, history+surface+partCPerSkill, "fixture: history plus a restored 5,000-token beginning does not fit")
	return history, surface, budget
}

func TestSkillRestoreReadOn2501F2PreTurnTrimDropsSkillBeforeFreshResult(t *testing.T) {
	f := newReadOn2501TrimWorld(t, 13_400, 4_000)
	history, surface, budget := f.sizeWindowForRestoredSkill(t)

	r := f.turn(t, "Continue and use the fresh result.", nil)[0]
	prefix := readOn2501Runes(f.skill.body, 0, partCPrefix)
	used := r.tokens()
	charge := readOn2501SkillCharge(r.earlier(), f.skill.slug)
	providerCost := used.total - used.tools + surface + charge

	t.Logf("F2 provider request: raw_tokens=%d provider_cost=%d budget=%d history=%d surface=%d restored_charge=%d skip=%d fence=%d skill_body_present=%v fresh_found=%v",
		used.total, providerCost, budget, history, surface, charge, r.window.State.Skip, f.fence,
		strings.Contains(r.earlier(), prefix), func() bool { _, ok := partCFindTool(r, f.freshCall.ID); return ok }())

	// Saved state: the trim must not throw the fresh-result turn away to make
	// room while a droppable restored skill body still exists (§7.6).
	assert.Equal(t, f.fence, r.window.State.Skip, "the pre-turn trim must not evict the fresh-result turn while a restored skill body can leave")

	// RED on 68656028d842: trimWindowChecked does not charge restored skill
	// text (F2), so the restored body is sent to the provider.
	assert.Zero(t, r.occurrences(prefix),
		"the restored skill beginning must be taken out of the request before the fresh result is shortened")
	assert.NotContains(t, strings.ToLower(r.earlier()), "saved instructions for",
		"the dropped skill must be named only, not restored as instructions")
	assert.True(t, partCLineHas(r.earlier(), f.skill.slug, "load it again"),
		"the dropped skill must still be named with reload guidance")

	got, found := partCFindTool(r, f.freshCall.ID)
	if assert.True(t, found, "the fresh tool result must still be in the provider request") {
		assert.Equal(t, f.freshWhole, got.Content, "the fresh tool result must stay whole")
	}
}

func TestSkillRestoreReadOn2501F2NextRequestStaysWithinBudget(t *testing.T) {
	f := newReadOn2501TrimWorld(t, 13_400, 4_000)
	history, surface, budget := f.sizeWindowForRestoredSkill(t)

	r := f.turn(t, "Continue and use the fresh result.", nil)[0]
	used := r.tokens()
	charge := readOn2501SkillCharge(r.earlier(), f.skill.slug)
	cost := used.total - used.tools + surface + charge
	t.Logf("F2 size: next_request_cost=%d budget=%d history=%d surface=%d restored_charge=%d raw=%+v skip=%d fence=%d",
		cost, budget, history, surface, charge, used, r.window.State.Skip, f.fence)

	// The restored text lives inside the system block, so requestTokens
	// (which skips the pinned prompt) does not see it; the budget accounting
	// charges it as a skill subsection plus the sent tool surface, the same
	// way the pre-turn and send-seam checks do (ADR-066, §4.C).
	// RED on 68656028d842: the restored body is left in the provider request
	// and its charge takes the request over the budget.
	require.LessOrEqual(t, cost, budget, "the next request to the model must stay within the budget")
	assert.Equal(t, f.fence, r.window.State.Skip, "the trim must not evict the fresh-result turn to stay within budget")
}

// §7.6: the restored text also counts when its skill leaves the window in this
// very trim. The turn with the fresh result stays.
func TestSkillRestoreReadOn2501F2SkillLeavesInSameTrim(t *testing.T) {
	skill := partCSkill{readOn2501Slug, freshSkillBody("readon-same-trim", 13_400, false)}
	w := newReadOn2501World(t, 95_000, 0)
	partCMountProject(t, w, skill)
	w.calls(t, "Load the long notebook.", partCLoad("readon-same-trim-load", skill.slug, 0))
	slot := w.archivedResult(t, "readon-same-trim-load", skill.body)
	fence := w.view(t).State.Count
	freshBody := freshSkillBody("readon-same-trim-fresh", 4_000, false)
	read := w.read(t, "readon-same-trim-read", freshBody)
	w.calls(t, strings.Repeat("q", readOn2501HistoryFillerChars)+" Read the fixture file and keep its result.", read)
	fresh := w.archivedResult(t, read.ID, freshBody)
	view := w.view(t)
	require.Zero(t, view.State.Skip, "fixture: the skill's own turn is still live")
	var kept []providers.Message
	for _, s := range view.Live {
		if s.Ordinal >= fence {
			kept = append(kept, s.Message)
		}
	}
	surface := w.al.sentToolSurfaceTokens(w.inst, "", w.provider.key)
	const slack = 2_500 // less than the 5,000-token restored beginning
	budget := readOn2501SetBudget(t, w, sumMessageTokens(kept)+surface+slack)
	require.GreaterOrEqual(t, budget/4, partCPerSkill, "fixture: quarter-budget cap must hold the restored beginning")
	require.Less(t, budget, sumMessageTokens(kept)+surface+partCPerSkill, "fixture: no room for it beside the fresh-result turn")
	require.Greater(t, readOn2501LiveTokens(t, w)+surface, budget, "fixture: the skill's turn has to leave")

	r := w.turn(t, "Continue with the fresh result.", nil)[0]
	partCEvicted(t, r.window, slot)
	assert.Equal(t, fence, r.window.State.Skip, "only the skill's own turn leaves; the fresh-result turn stays")
	got, found := partCFindTool(r, read.ID)
	if assert.True(t, found, "the fresh tool result must still be in the request") {
		assert.Equal(t, fresh.Message.Content, got.Content, "the fresh tool result must stay whole")
	}
	assert.Zero(t, r.occurrences(skill.body[:160]), "there is no room for the restored text")
	assert.True(t, partCLineHas(r.earlier(), skill.slug, "load it again"), "the skill is only named")
}

// §7.6: texts leave oldest first, so the room one of them gives up must not go
// to a skill that is older still.
func TestSkillRestoreReadOn2501F2FreedRoomNotForOlder(t *testing.T) {
	small := partCSkill{"readon-oldest-small", freshSkillBody("readon-oldest", 1_300, false)}
	mid := partCSkill{"readon-middle-long", freshSkillBody("readon-middle", partCPrefix, false)}
	newest := partCSkill{"readon-newest-long", freshSkillBody("readon-newest", partCPrefix, false)}
	w := newPartCWorld(t, 145_000, 0, small, mid, newest)
	for _, s := range []partCSkill{small, mid, newest} {
		w.calls(t, "Load "+s.slug+".", partCLoad(s.slug+"-load", s.slug, 0))
	}
	fence := w.view(t).State.Count
	surface := w.al.sentToolSurfaceTokens(w.inst, "", w.provider.key)
	// Room for one 5,000-token text and the small one, not for two long ones.
	const target, slack = 41_000, 7_500
	require.Greater(t, target-slack, surface, "fixture: positive history size")
	w.turn(t, strings.Repeat("q", (target-slack-surface)*5/2), nil)
	for w.view(t).State.Skip < fence {
		w.trimOldTurn(t)
	}
	history := readOn2501LiveTokens(t, w)
	budget := readOn2501SetBudget(t, w, history+surface+slack)
	smallTokens := len(small.body) * 2 / 5
	require.GreaterOrEqual(t, budget/4, 2*partCPerSkill, "fixture: both long texts fit the quarter")
	require.Less(t, budget/4, 2*partCPerSkill+smallTokens, "fixture: the small oldest one does not fit the quarter beside them")
	require.Less(t, budget-history-surface, 2*partCPerSkill, "fixture: one long text has to leave")
	require.GreaterOrEqual(t, budget-history-surface, partCPerSkill+smallTokens, "fixture: the freed room would hold the small one")

	r := w.turn(t, "Continue.", nil)[0]
	require.Equal(t, fence, r.window.State.Skip, "fixture: no further turn has to leave")
	partCExactlyOnce(t, r, newest.body)
	assert.Zero(t, r.occurrences(mid.body[:160]), "the older long text leaves")
	assert.Zero(t, r.occurrences(small.body[:160]), "its room must not go to a still older skill")
	assert.True(t, partCLineHas(r.earlier(), small.slug, "load it again"), "the oldest skill is only named")
}

// --- F2, second row: changing to a model with a smaller window --------------

type readOn2501HTTPPeer struct {
	mu     sync.Mutex
	bodies []string
}

func (p *readOn2501HTTPPeer) serve(t *testing.T, answer string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read provider request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		p.bodies = append(p.bodies, string(raw))
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"id": "readon-fixture-reply",
			"choices": []any{map[string]any{
				"message":       map[string]any{"role": "assistant", "content": answer},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		}); err != nil {
			t.Errorf("write provider response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (p *readOn2501HTTPPeer) last(t *testing.T) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.NotEmpty(t, p.bodies, "fixture: the switched model received the request")
	return p.bodies[len(p.bodies)-1]
}

func readOn2501WireText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	return string(raw)
}

func readOn2501DecodeWire(t *testing.T, body string) (model string, msgs []providers.Message) {
	t.Helper()
	var wire struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &wire), "fixture: switched model request is chat JSON")
	for _, m := range wire.Messages {
		msgs = append(msgs, providers.Message{Role: m.Role, Content: readOn2501WireText(m.Content)})
	}
	return wire.Model, msgs
}

func TestSkillRestoreReadOn2501F2ModelSwitchSmallerWindow(t *testing.T) {
	f := newReadOn2501TrimWorld(t, 13_400, 4_000)
	history := readOn2501LiveTokens(t, f.partCWorld)
	surface := f.al.sentToolSurfaceTokens(f.inst, "", f.provider.key)
	pinned := pinnedCoreOverheadTokens(f.inst) + int(f.inst.fullSkillTokens.Load())
	maxTokens := f.inst.MaxTokens
	const slack = 2_500
	targetBudget := history + surface + slack
	require.GreaterOrEqual(t, targetBudget/4, partCPerSkill, "fixture: quarter-budget cap must hold the restored 5,000-token beginning")
	smallWindow := readOn2501WindowForBudget(t, maxTokens, pinned, targetBudget)
	require.GreaterOrEqual(t, smallWindow, history, "fixture: the history fits the smaller model's raw window")
	require.LessOrEqual(t, contextBudget(smallWindow, maxTokens, pinned), targetBudget+2)
	require.Less(t, contextBudget(smallWindow, maxTokens, pinned), history+surface+partCPerSkill,
		"fixture: history plus the restored 5,000-token beginning does not fit the smaller window")

	const smallModel, rowProvider = "readon-small-model", "readon-fixture"
	peer := &readOn2501HTTPPeer{}
	srv := peer.serve(t, partCDone)
	require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
		cfg.Agents.List[0].ContextWindowOverride = nil
		cfg.Context.DefaultContextWindow = &smallWindow
		cfg.Context.ModelOverrides = []config.ContextModelOverride{
			{Provider: rowProvider, Model: smallModel, ContextWindow: smallWindow},
		}
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{
			Provider: rowProvider, Custom: true, Protocol: "openai-compatible",
			APIBase: srv.URL + "/v1", Model: smallModel, Models: []string{smallModel},
		})
		return nil
	}), "fixture: register the smaller model row and operator window")

	const prompt = "Continue and use the fresh result on the smaller model."
	out, err := f.al.runAgentLoop(t.Context(), f.inst, processOptions{
		SessionKey: f.provider.key, Channel: "cli", ChatID: "direct", WorkspaceID: f.ws,
		UserMessage: prompt, DefaultResponse: defaultResponse, SendResponse: false,
		Metadata: map[string]string{"model_name": smallModel},
	})
	require.NoError(t, err, "fixture: the model-switch turn completes")
	require.Equal(t, partCDone, out, "fixture: switched provider reply reaches the turn output")

	model, msgs := readOn2501DecodeWire(t, peer.last(t))
	require.Equal(t, smallModel, model, "fixture: the request really went to the smaller model")
	all := make([]string, 0, len(msgs))
	for _, m := range msgs {
		all = append(all, m.Content)
	}
	text := strings.Join(all, "\n")
	prefix := readOn2501Runes(f.skill.body, 0, partCPrefix)
	t.Logf("F2 model switch: window=%d budget=%d history=%d surface=%d messages=%d skill_body_present=%v fresh_present=%v",
		smallWindow, targetBudget, history, surface, len(msgs), strings.Contains(text, prefix), strings.Contains(text, f.freshBody))

	assert.Zero(t, strings.Count(text, prefix), "the smaller window must take the restored skill text out of the request")
	assert.NotContains(t, strings.ToLower(text), "saved instructions for", "the dropped skill must be named only")
	assert.True(t, partCLineHas(text, f.skill.slug, "load it again"), "the dropped skill must be named with reload guidance")
	var sawFresh bool
	for _, m := range msgs {
		if m.Role == "tool" && strings.Contains(m.Content, f.freshBody) {
			sawFresh = true
			assert.Equal(t, f.freshWhole, m.Content, "the fresh tool result must stay whole after the model switch")
		}
	}
	assert.True(t, sawFresh, "the fresh tool result must still be in the request to the smaller model")

	view := f.view(t)
	assert.Equal(t, f.fence, view.State.Skip, "the smaller-window trim must not evict the fresh-result turn")
	_, live := view.Slot(f.freshSlot.Ordinal)
	assert.True(t, live, "the fresh tool result must remain live after the model switch")
}

// --- F3: recalled text plus restored skill text that do not fit ------------

func TestSkillRestoreReadOn2501F3RecallRefusedWithRestoredSkill(t *testing.T) {
	const nonce = "READON-RECALL-NONCE-7f3a"
	const fillerChars = 18_500 // ~7,400 tokens for the recalled turn, between the charge and the slack below
	skill := partCSkill{readOn2501Slug, freshSkillBody("readon-recall-long", 13_400, false)}
	w := newReadOn2501World(t, 95_000, 0, "recall_conversation")
	partCMountProject(t, w, skill)

	// Turn 1: a large, evictable turn carrying the recalled marker at its end
	// (past the breadcrumb's short quote of the user line).
	big := strings.Repeat("r", fillerChars-len(nonce)) + nonce
	w.turn(t, big, nil)

	// Turn 2: load the long skill so its restored beginning sits in the block.
	w.calls(t, "Load the long notebook.", partCLoad("readon-recall-load", skill.slug, 0))
	skillSlot := w.archivedResult(t, "readon-recall-load", skill.body)

	// Turn 3: a live tail large enough that the quarter-budget cap still
	// holds the restored 5,000-token beginning after turns 1 and 2 are evicted.
	fence := w.view(t).State.Count
	tailPrompt := strings.Repeat("t", readOn2501HistoryFillerChars) + " Keep the live turn short."
	w.turn(t, tailPrompt, nil)
	for w.view(t).State.Skip < fence {
		w.trimOldTurn(t)
	}
	view := w.view(t)
	partCEvicted(t, view, skillSlot)

	const prompt = "Bring back the first turn's note."
	promptTokens := estimateMessageTokens(providers.Message{Role: "user", Content: prompt})
	history := readOn2501LiveTokens(t, w)
	surface := w.al.sentToolSurfaceTokens(w.inst, "", w.provider.key)
	const spanRoom = 9_000 // above the ~7,500-token recalled turn and below it plus the 5,000-token restored charge
	budget := readOn2501SetBudget(t, w, history+promptTokens+surface+spanRoom)
	require.GreaterOrEqual(t, budget/4, partCPerSkill, "fixture: quarter-budget cap must hold the restored 5,000-token beginning")
	t.Logf("F3 setup: budget=%d history=%d prompt=%d surface=%d nonce_len=%d", budget, history, promptTokens, surface, len(nonce))

	const recallID = "readon-recall-call"
	call := scriptedToolCall(recallID, "recall_conversation", `{"turn_range":"1-1"}`)
	step := 0
	reqs := w.turn(t, prompt, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		if step == 1 {
			return partCCall(r, call)
		}
		return partCStop()
	})
	require.Len(t, reqs, 2, "fixture: recall tool call and its answer request")
	first, second := reqs[0], reqs[1]
	prefix := readOn2501Runes(skill.body, 0, partCPrefix)
	require.Contains(t, first.earlier(), prefix, "fixture: the restored skill beginning is in the request")
	require.Zero(t, first.occurrences(nonce), "fixture: the recalled turn is evicted before the recall")

	result := freshSkillResult(t, second.messages, recallID).Content
	t.Logf("F3 recall result: len=%d text=%.120q nonce_in_second=%d markers_in_second=%d",
		len(result), result, second.occurrences(nonce), second.occurrences("[Recalled earlier turns"))

	assert.NotContains(t, result, "in your context",
		"a recall that cannot stay beside the restored skill text must not promise the text is in context")
	assert.Contains(t, result, "do not fit the current window",
		"the recall must be refused up front with the non-fit message, not injected and thrown out straight away")
	assert.Zero(t, second.occurrences(nonce), "the recalled text must not be sent while it cannot stay")
	assert.Zero(t, second.occurrences("[Recalled earlier turns"), "no recall marker may appear in the request")
}
