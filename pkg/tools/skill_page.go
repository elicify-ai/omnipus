package tools

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/programs"
)

func (t *SkillTool) pageLoadedSkill(ctx context.Context, name string, offset int, outcome SkillLoadOutcome) *ToolResult {
	prefix, body, suffix := "", outcome.Content, ""
	if start, end := outcome.InstructionStart, outcome.InstructionEnd; start != 0 || end != 0 {
		if start < 0 || end < start || end > len(body) {
			return ErrorResult("Skill: the instructions could not be separated from their header. Reload the skill.")
		}
		prefix, body, suffix = body[:start], body[start:end], body[end:]
	}
	if t.documentRuntime != nil && documentruntime.IsDocumentSkill(name) {
		suffix = appendDocumentRuntimeGuidance(ctx, suffix, outcome.Folder, *t.documentRuntime)
	}
	// Apply both admission redactions before paging; a secret that straddles
	// the cut would otherwise only reach admission as separate fragments.
	body = programs.MaskTokens(body)
	if t.filterInstructions != nil {
		body = t.filterInstructions(body)
	}
	return skillPage(name, prefix, body, suffix, offset, ToolTextLimits(ctx))
}

// SkillPart identifies the by-name load that returned archived instructions.
type SkillPart struct {
	Name   string
	Offset int
}

// Continuation is the line that says where to read on when only the
// characters before next are present.
func (p SkillPart) Continuation(next, total int) string {
	return skillContinuation(p.Name, p.Offset, next, total)
}

// skillPage frames one contiguous slice of the resolved, filtered text. Offsets
// count Unicode code points and are independent of the current result limit.
func skillPage(name, prefix, text, suffix string, offset int, limits TextLimits) *ToolResult {
	total := utf8.RuneCountInString(text)
	if offset > total {
		return ErrorResult(fmt.Sprintf("Skill: offset %d is past the end. This skill has %d characters; use an offset from 0 to %d.", offset, total, total))
	}
	remaining := total - offset
	page := func(content string, around int, cut bool) *ToolResult {
		result := skillPageResult(content, around, cut)
		if remaining > 0 {
			result.SkillPart = &SkillPart{Name: name, Offset: offset}
		}
		return result
	}
	frame := utf8.RuneCountInString(prefix) + utf8.RuneCountInString(suffix)
	if offset == 0 && skillPageFits(limits, remaining, frame) {
		return page(prefix+text+suffix, frame, false)
	}
	text = text[skillByteOffset(text, offset):]
	const endNotice = "End of skill."
	if offset > 0 && remaining == 0 && skillPageFits(limits, 0, len(endNotice)) {
		return skillPageResult(endNotice, len(endNotice), true)
	}
	if around := frame + len(endNotice) + 1; skillPageFits(limits, remaining, around) {
		return page(prefix+text+suffix+"\n"+endNotice, around, true)
	}

	// Reserve space for both notices using the widest possible offset, and
	// leave at least one source character for the next page.
	body := remaining - 1
	if limits.Text > 0 {
		body = min(body, limits.Text)
	}
	if limits.Message > 0 {
		widestNotice := skillContinuation(name, offset, total, total)
		body = min(body, limits.Message-frame-2*(len(widestNotice)+1))
	}
	if body <= 0 {
		return ErrorResult("Skill: the result limit is too small to return a part. Increase the tool result limit or use a model with a larger context window.")
	}
	notice := skillContinuation(name, offset, offset+body, total)
	return page(notice+"\n"+prefix+text[:skillByteOffset(text, body)]+suffix+"\n"+notice, frame+2*(len(notice)+1), true)
}

func skillPageFits(limits TextLimits, body, around int) bool {
	return (limits.Text <= 0 || body <= limits.Text) && (limits.Message <= 0 || body+around <= limits.Message)
}

func skillContinuation(name string, offset, next, total int) string {
	return fmt.Sprintf("Part of this skill: characters %d to %d of %d. Read the rest before you start: Skill with name %q and offset %d.", offset, next-1, total, name, next)
}

func skillPageResult(text string, around int, cut bool) *ToolResult {
	result := SilentResult(text)
	result.CutText = &CutText{Around: around, Cut: cut}
	return result
}

// skillByteOffset finds a byte boundary without re-encoding the source slice.
func skillByteOffset(text string, offset int) int {
	for at := range text {
		if offset == 0 {
			return at
		}
		offset--
	}
	return len(text)
}
