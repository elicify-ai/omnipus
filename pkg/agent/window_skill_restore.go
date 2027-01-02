package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	skillRestorePositions = 1000
	skillRestorePerSkill  = 5000
	skillRestoreTotal     = 25000
	skillReloadAdvice     = "Load it again if you need it."
	skillTooLongAdvice    = "This skill is too long for this model: its parts don't fit into this conversation together. Don't load it again. Work with what you have and say so in your answer."
)

type skillPartKey struct {
	name   string
	offset int
}

type savedSkillPage struct {
	part   *session.SkillPart
	text   string
	tokens int
}

func savedSkillPageOf(part *session.SkillPart, text string) savedSkillPage {
	page := savedSkillPage{part: part}
	if part != nil && part.Offset == 0 {
		page.text = text
	}
	return page
}

func (p *savedSkillPage) clip() {
	if p.text != "" {
		p.text, p.tokens = clipSavedSkill(p.part, p.text)
	}
}

func skillKey(part *session.SkillPart) skillPartKey {
	return skillPartKey{name: strings.ToLower(part.Name), offset: part.Offset}
}

// clipSavedSkill preserves the saved framing, but applies the existing
// character-based estimate to instruction text alone. A text cut here gets the
// Skill tool's continuation line for the characters it still holds, at both
// ends like the tool's own parts. The field on the envelope proves
// eligibility; framing is used only to make the cut.
func clipSavedSkill(part *session.SkillPart, text string) (string, int) {
	const runes = skillRestorePerSkill * 5 / 2
	// The banner is not part of the tool's text, so offsets must not count it.
	banner := savedSkillBanner(text)
	start, end, total := len(banner), len(text), 0
	if at := strings.LastIndexByte(text, '\n'); at >= 0 {
		notice := text[at+1:]
		if strings.HasPrefix(notice, "Part of this skill: characters ") {
			// An admission banner can precede the opening continuation.
			if len(notice) < at && strings.HasPrefix(text, notice+"\n") {
				start, end = len(notice)+1, at
			} else if opening := strings.Index(text[:at], "\n"+notice+"\n"); opening >= 0 {
				banner, start, end = text[:opening+1], opening+len(notice)+2, at
			}
			if end == at {
				var from, last int
				if _, err := fmt.Sscanf(notice, "Part of this skill: characters %d to %d of %d.", &from, &last, &total); err != nil {
					total = 0 // not the tool's line; count the saved text instead
				}
			}
		}
	}
	pageStart, pageEnd := start, end
	const frame = "</skill>\n<instructions>\n"
	body := text[start:end]
	if strings.HasPrefix(body, "<skill ") || strings.Contains(body, "\n<skill ") {
		if at := strings.Index(body, frame); at >= 0 {
			afterFrame := start + at + len(frame)
			if closeAt := strings.LastIndex(text[afterFrame:end], "\n</instructions>"); closeAt >= 0 {
				start, end = afterFrame, afterFrame+closeAt
			}
		}
	}
	n := 0
	for at := range text[start:end] {
		if n == runes {
			if total == 0 {
				total = utf8.RuneCountInString(text[start:end])
			}
			notice := tools.SkillPart(*part).Continuation(part.Offset+runes, total)
			return banner + notice + "\n" + text[pageStart:start+at] + text[end:pageEnd] + "\n" + notice, skillRestorePerSkill
		}
		n++
	}
	return text, (n*2 + 4) / 5
}

// savedSkillBanner returns the line admission put before the tool's own text.
func savedSkillBanner(text string) string {
	for _, sig := range injectionSignatures {
		if banner := injectionBanner(sig.name) + "\n"; strings.HasPrefix(text, banner) {
			return banner
		}
	}
	return ""
}

type restoredSkillPart struct {
	key     skillPartKey
	ordinal int
	body    string
}

type skillRestoration struct {
	parts      []restoredSkillPart // newest result first
	attempts   map[skillPartKey]int
	dropped    map[int]bool // relief in this turn, not saved
	text       string       // exact rendered subsection, shared by both prompt representations
	charge     int
	bodyBudget int
}

func (al *AgentLoop) canUseResolvedSkill(agentID, workspaceID string, resolved skills.ResolvedSkill) (bool, error) {
	d, decided, err := al.resolvedSkillDecision(agentID, workspaceID, resolved)
	return err == nil && (!decided || d.Outcome != tools.SkillOutcomeDeny), err
}

func (al *AgentLoop) skillRestorationAllowed(ts *turnState, name string) (bool, error) {
	cb := ts.agent.ContextBuilder
	if cb == nil {
		return false, nil
	}
	workspace := ts.opts.WorkspaceID
	resolved, ok := cb.ResolveSkillFullForWorkspace(workspace, name)
	if !ok {
		return false, nil
	}
	if allowed, err := al.canUseResolvedSkill(ts.agent.ID, workspace, resolved); err != nil || !allowed {
		return false, err
	}
	view, err := cb.readSkillMenuView(workspace)
	if err != nil {
		return false, err
	}
	key := config.NormalizeSkillKey(resolved.Slug)
	if resolved.Shelf == skills.ShelfProject {
		key = config.ProjectSkillKey(workspace, resolved.Slug)
	}
	return view.Level(key) != config.VisibilityFull, nil
}

func skillRestoreBodyBudget(inputBudget int) int {
	return max(0, min(skillRestoreTotal, inputBudget/4))
}

// restoreWindowSkills considers live placement before evicted results, so an
// evicted copy can never compete with a newer retained load of the same part.
func (al *AgentLoop) restoreWindowSkills(ctx context.Context, ts *turnState, snap session.WindowView, skip int, archive archiveProjection, dropped map[int]bool, budget int) (skillRestoration, error) {
	out := skillRestoration{attempts: make(map[skillPartKey]int), dropped: dropped, bodyBudget: skillRestoreBodyBudget(budget)}
	floor := max(snap.State.ClearFloor, skip-skillRestorePositions)
	if skip <= floor {
		return out, nil
	}
	seen := make(map[skillPartKey]bool)
	for i := len(snap.Live) - 1; i >= 0; i-- {
		slot := snap.Live[i]
		if slot.Ordinal < skip {
			break
		}
		if slot.SkillPart != nil {
			key := skillKey(slot.SkillPart)
			seen[key] = true
			if slot.Ordinal >= ts.skillTurnStart {
				out.attempts[key]++
			}
		}
	}
	allowed := make(map[string]bool)
	used, gaveUp := 0, false
	var pages [breadcrumbReadChunk]savedSkillPage
	for hi := skip - 1; hi >= floor && used < skillRestoreTotal; {
		lo := max(floor, hi-breadcrumbReadChunk+1)
		if err := archive.skillPage(ctx, lo, pages[:hi-lo+1]); err != nil {
			return skillRestoration{}, fmt.Errorf("skill restoration: read evicted slots [%d,%d]: %w", lo, hi, err)
		}
		for line := hi; line >= lo; line-- {
			page := pages[line-lo]
			if page.part == nil {
				continue
			}
			key := skillKey(page.part)
			if key.name == "" || slices.ContainsFunc(snap.Excluded, func(s memory.ArchiveSpan) bool { return line >= s.Start && line < s.End }) {
				continue
			}
			if line >= ts.skillTurnStart {
				out.attempts[key]++
			}
			if seen[key] || key.offset > 0 && seen[skillPartKey{name: key.name}] {
				continue
			}
			seen[key] = true
			ok, checked := allowed[key.name]
			if !checked {
				var err error
				ok, err = al.skillRestorationAllowed(ts, key.name)
				if err != nil {
					logger.WarnCF("agent", "skill restoration: skill access unreadable; the skill is not restored this turn",
						map[string]any{"agent_id": ts.agent.ID, "skill": key.name, "error": err.Error(), "reason": "skill_access_read_failed"})
					ok = false
				}
				allowed[key.name] = ok
			}
			if !ok {
				continue
			}
			part := restoredSkillPart{key: key, ordinal: line}
			// Bodies leave oldest first, so the room one gave up must not go
			// to a load that is older still.
			gaveUp = gaveUp || dropped[line]
			if !gaveUp && page.tokens <= out.bodyBudget-used {
				part.body = page.text
				used += page.tokens
			}
			out.parts = append(out.parts, part)
		}
		hi = lo - 1
	}
	out.render()
	return out, nil
}

func (r *skillRestoration) render() {
	var text strings.Builder
	var names []string
	missing := make(map[string][]int)
	for _, part := range r.parts {
		if part.body != "" {
			fmt.Fprintf(&text, "\n\n### Saved instructions for %s\n\n%s", part.key.name, part.body)
			continue
		}
		if missing[part.key.name] == nil {
			names = append(names, part.key.name)
		}
		missing[part.key.name] = append(missing[part.key.name], part.key.offset)
	}
	for _, name := range names {
		fmt.Fprintf(&text, "\n\n- %s: ", name)
		advice := skillReloadAdvice
		for _, offset := range missing[name] {
			fmt.Fprintf(&text, "The part from offset %d is no longer here. ", offset)
			if r.attempts[skillPartKey{name: name, offset: offset}] >= 2 {
				advice = skillTooLongAdvice
			}
		}
		text.WriteString(advice)
	}
	r.text = text.String()
	r.charge = utf8.RuneCountInString(r.text) * 2 / 5
}

func (r *skillRestoration) dropOldest() bool {
	for i := len(r.parts) - 1; i >= 0; i-- {
		if r.parts[i].body == "" {
			continue
		}
		r.parts = slices.Clone(r.parts)
		r.parts[i].body = ""
		r.dropped = maps.Clone(r.dropped)
		if r.dropped == nil {
			r.dropped = make(map[int]bool)
		}
		r.dropped[r.parts[i].ordinal] = true
		r.render()
		return true
	}
	return false
}

// tokens charges the rendered subsection outside the already-reserved pinned
// prompt. Content and SystemParts are alternate representations, not charges.
func (r skillRestoration) tokens(msgs []providers.Message) int {
	if r.text == "" || len(msgs) == 0 || msgs[0].Role != "system" {
		return 0
	}
	m := msgs[0]
	if len(m.SystemParts) > 0 {
		for _, part := range m.SystemParts {
			if isEarlierConversationBlock(part.Text) && strings.Contains(part.Text, r.text) {
				return r.charge
			}
		}
	} else if strings.Contains(m.Content, r.text) {
		return r.charge
	}
	return 0
}
