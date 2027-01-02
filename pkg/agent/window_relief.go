package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// evictionEndpoint is one oldest-first eviction cut candidate: the removable
// prefix ends at end (exclusive); at is the owning assistant's index.
type evictionEndpoint struct {
	at  int
	end int
}

// evictionEndpoints merges the two evictable endpoint kinds into one
// oldest-first candidate list: complete tool-result groups (ending after
// exactly all declared matching results) and older completed plain assistants
// (ending right after themselves). Trailing completed plain narration may
// stay attached to either endpoint, never the newest assistant — the newest
// assistant is the floor even when it is plain text. windowSteps itself stays
// tool-only for validation, pre-turn whole-turn cuts and result shortening;
// this enumeration only widens what may leave a window (plain-history ruling
// 2026-10-01 §1).
func (p *windowCheckpoint) evictionEndpoints() []evictionEndpoint {
	newest := -1
	for i, m := range p.messages {
		if m.Role == "assistant" {
			newest = i
		}
	}
	attach := func(end int) int {
		for end < len(p.messages) && p.messages[end].Role == "assistant" &&
			len(p.messages[end].ToolCalls) == 0 && end != newest {
			end++
		}
		return end
	}
	var out []evictionEndpoint
	for _, step := range windowSteps(p.messages) {
		if step.complete && step.start != newest {
			out = append(out, evictionEndpoint{at: step.start, end: attach(step.end)})
		}
	}
	for i, m := range p.messages {
		if m.Role == "assistant" && len(m.ToolCalls) == 0 && i != newest {
			out = append(out, evictionEndpoint{at: i, end: attach(i + 1)})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].at < out[b].at })
	return out
}

// slideOldest advances only over an entire complete prefix, choosing the
// oldest merged eviction endpoint (complete tool group or older completed
// plain assistant). Newest/incomplete assistant structure, unarchived
// messages and unconsumed controls block a cut; an incomplete or floor group
// is never crossed, and a plain cut never hides it.
func (p *windowCheckpoint) slideOldest() bool {
	newest := -1
	for i, m := range p.messages {
		if m.Role == "assistant" {
			newest = i
		}
	}
	steps := windowSteps(p.messages)
	for _, endpoint := range p.evictionEndpoints() {
		end := endpoint.end
		cut := p.state.Skip
		for i := endpoint.at; i < end; i++ {
			if p.lines[i] < 0 {
				return false
			}
			cut = max(cut, p.lines[i]+1)
		}
		if cut <= p.state.Skip {
			continue
		}
		for i := 0; i < end; i++ {
			m, line := p.messages[i], p.lines[i]
			if m.Role == "system" || line == p.anchor {
				continue
			}
			if line < 0 || p.ts.protectedWindowMessage(m) {
				return false
			}
		}
		for _, s := range steps {
			if s.start < end && (!s.complete || s.start == newest) {
				return false
			}
		}
		out := make([]providers.Message, 0, len(p.messages))
		lines := make([]int, 0, len(p.lines))
		for i, m := range p.messages {
			line := p.lines[i]
			if line >= 0 && line < cut && line != p.anchor {
				continue
			}
			out = append(out, m)
			lines = append(lines, line)
		}
		p.messages, p.lines = out, lines
		from := turnNumberForArchiveLine(p.archive(), p.state.Skip)
		to := turnNumberForArchiveLine(p.archive(), cut-1)
		p.notice.addEvicted(from, to)
		p.state.Skip = cut
		if p.anchor >= 0 && p.anchor < cut {
			a := p.anchor
			p.state.AnchorLine = &a
		} else {
			p.state.AnchorLine = nil
		}
		for key := range p.state.Projection.Entries {
			if key.ArchiveLine < cut {
				delete(p.state.Projection.Entries, key)
				delete(p.state.Projection.SourceRunes, key)
				delete(p.notice.shortened, key)
			}
		}
		for key := range p.state.Projection.TranscriptAddr {
			if key.ArchiveLine < cut {
				delete(p.state.Projection.TranscriptAddr, key)
			}
		}
		return true
	}
	return false
}

// Older retained results empty oldest-first. Then traverse the newest group's
// declared call order. Fresh Skill loads are eligible only as a last resort
// during forced relief, after every other result has declined shortening.
func (p *windowCheckpoint) shortenNext(force bool) (bool, error) {
	steps := windowSteps(p.messages)
	if len(steps) == 0 {
		return false, nil
	}
	for _, step := range steps[:len(steps)-1] {
		for _, i := range step.results {
			changed, err := p.shortenResult(i, false)
			if changed || err != nil {
				return changed, err
			}
		}
	}
	newest := steps[len(steps)-1]
	fresh := p.awaitingToolResults(newest)
	var freshSkillResults []int
	for _, call := range p.messages[newest.start].ToolCalls {
		freshSkill := fresh && isSkillLoadCall(call)
		if freshSkill && !force {
			continue
		}
		for _, i := range newest.results {
			if p.messages[i].ToolCallID != call.ID {
				continue
			}
			if freshSkill {
				freshSkillResults = append(freshSkillResults, i)
				continue
			}
			changed, err := p.shortenResult(i, true)
			if changed || err != nil {
				return changed, err
			}
		}
	}
	for _, i := range freshSkillResults {
		changed, err := p.shortenResult(i, true)
		if changed || err != nil {
			return changed, err
		}
	}
	return false, nil
}

// A group awaiting its next model response was issued this turn and has no
// later assistant message. This also covers a group still collecting results.
func (p *windowCheckpoint) awaitingToolResults(step windowStep) bool {
	if p.ts.initialWindow == nil || p.lines[step.start] < p.ts.initialWindow.Count {
		return false
	}
	for _, m := range p.messages[step.end:] {
		if m.Role == "assistant" {
			return false
		}
	}
	return true
}

func isSkillLoadCall(call providers.ToolCall) bool {
	if call.Function == nil || (call.Name != "Skill" && call.Function.Name != "Skill") {
		return false
	}
	var args struct {
		Name string `json:"name"`
	}
	return json.Unmarshal([]byte(call.Function.Arguments), &args) == nil && strings.TrimSpace(args.Name) != ""
}

func (p *windowCheckpoint) shortenResult(i int, halve bool) (bool, error) {
	m, line := p.messages[i], p.lines[i]
	if line < 0 {
		return false, nil
	}
	key := memory.ProjectionKey{ToolCallID: m.ToolCallID, ArchiveLine: line}
	state := p.state.Projection.Entries[key]
	k, err := retainedSourceRunes(p.messages, i, line, state, p.projectionContext())
	if err != nil {
		return false, err
	}
	if k == 0 {
		return false, nil
	}
	kept := 0
	if halve {
		kept = k / 2
	}
	tool, _ := owningToolCall(p.messages, i, m.ToolCallID)
	content, err := projectSource(p.archive(), line, kept, tool, m.ToolCallID)
	if err != nil {
		return false, err
	}
	// The recall mark can cost more than the source it replaces. Decline
	// without advancing projection state so the caller can try another result.
	if len(content) >= len(m.Content) {
		return false, nil
	}
	p.messages[i].Content = content
	if kept == 0 {
		state = memory.ProjectionEmptied
	} else if state != memory.ProjectionCappedFailure {
		state = memory.ProjectionCapped
	}
	p.state.Projection.Entries[key] = state
	p.state.Projection.SourceRunes[key] = kept
	p.notice.shortened[key] = state
	return true, nil
}

func breadcrumbForWindow(ctx context.Context, slots slotsBefore, floor, skip int) (string, error) {
	// The checkpoint may stage a newer Skip than the snapshot's. Render that
	// exact prefix through the ordinal index, newest evicted slot first.
	return buildArchiveBreadcrumbFrom(ctx, slots, floor, skip)
}

func isEarlierConversationBlock(text string) bool {
	return strings.HasPrefix(text, "## Earlier in this conversation (evicted from the live window)\n")
}

func (p *windowCheckpoint) rebuildBreadcrumb(ctx context.Context, al *AgentLoop, refreshSkills bool) error {
	if len(p.messages) == 0 || p.messages[0].Role != "system" {
		return nil
	}
	moved := p.state.Skip != p.breadcrumbSkip
	if !moved && !refreshSkills && p.skillRecovery.text == p.breadcrumbSkillText {
		return nil
	}
	if moved {
		next, err := p.evicted.breadcrumb(ctx, p.state.ClearFloor, p.state.Skip)
		if err != nil {
			return err
		}
		p.breadcrumbBase, p.breadcrumbSkip = next, p.state.Skip
	}
	if moved || refreshSkills {
		next, err := al.restoreWindowSkills(ctx, p.ts, p.snapshot, p.state.Skip, p.evicted, p.skillRecovery.dropped, agentContextBudget(p.ts.agent))
		if err != nil {
			return err
		}
		p.skillRecovery = next
	}
	old := p.breadcrumb
	p.breadcrumbSkillText = p.skillRecovery.text
	next := earlierConversationBlock(p.breadcrumbBase, p.skillRecovery.text, p.snapshot.ExpiryNote, p.ts.opts.IsTaskRun)
	if next == old {
		return nil
	}
	m := p.messages[0]
	m.SystemParts = append([]providers.ContentBlock(nil), m.SystemParts...)
	found := false
	for i, part := range m.SystemParts {
		if isEarlierConversationBlock(part.Text) || (old != "" && part.Text == old) {
			m.SystemParts[i].Text = next
			old = part.Text
			found = true
			break
		}
	}
	if old != "" && strings.Contains(m.Content, old) {
		m.Content = strings.Replace(m.Content, old, next, 1)
	} else if next != "" {
		m.Content += "\n\n---\n\n" + next
	}
	if !found && len(m.SystemParts) > 0 && next != "" {
		m.SystemParts = append(m.SystemParts, providers.ContentBlock{Type: "text", Text: next})
	}
	// Never introduce a partial structured representation into a plain prompt.
	p.messages[0], p.breadcrumb = m, next
	return nil
}
