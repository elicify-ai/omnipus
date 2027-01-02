package agent

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/memory"
)

// breadcrumbReadChunk is how many evicted slots one indexed read returns while
// the breadcrumb fills from the newest evicted slot backwards.
const breadcrumbReadChunk = 64

// buildArchiveBreadcrumb renders the actual evicted prefix of a validated window
// snapshot, newest first, through the ordinal index: it reads only as many
// evicted slots as the breadcrumb budget holds, never the whole prefix. Skip is
// explicit because staged relief may advance it before commit. Only capped
// literal snippets/pointers are retained; no recap is manufactured.
//
// "+N earlier ranges" counts by ordinal: every evicted slot older than the first
// one that no longer fits (and every oversize one skipped on the way) is
// omitted, whether or not it would have rendered text.
func buildArchiveBreadcrumb(ctx context.Context, src slotsBefore, skip int) (string, error) {
	return buildArchiveBreadcrumbFrom(ctx, src, 0, skip)
}

// buildArchiveBreadcrumbFrom is buildArchiveBreadcrumb for the evicted slots
// [floor, skip). A /clear sets floor to the slot count it cleared, so nothing
// from the cleared part is quoted into the next request; it stays in the
// archive for recall_conversation.
func buildArchiveBreadcrumbFrom(ctx context.Context, src slotsBefore, floor, skip int) (string, error) {
	return (archiveProjection{src: src}).breadcrumb(ctx, floor, skip)
}

func (p archiveProjection) breadcrumb(ctx context.Context, floor, skip int) (string, error) {
	if skip <= floor {
		return "", nil
	}
	capRunes := breadcrumbTokenCap * breadcrumbCharsPerToken
	reserve := utf8.RuneCountInString(archiveBreadcrumbHeaderFrom(floor, maxIntValue()))
	reserve += utf8.RuneCountInString(fmt.Sprintf("\n+%d earlier ranges", maxIntValue()))
	budget := capRunes - reserve
	var entries []string // newest first
	used, omitted := 0, 0
	for hi, full := skip-1, false; hi >= floor && !full; {
		lo := max(floor, hi-breadcrumbReadChunk+1)
		if err := p.breadcrumbPage(ctx, lo, hi, func(line int, text string) bool {
			if text == "" {
				return true
			}
			n := utf8.RuneCountInString(text) + 1
			if n > budget {
				omitted++
				return true
			}
			if used+n > budget {
				omitted += line + 1 - floor // this slot and everything older (down to the floor)
				full = true
				return false
			}
			entries = append(entries, text)
			used += n
			return true
		}); err != nil {
			return "", fmt.Errorf("breadcrumb: read evicted slots [%d,%d]: %w", lo, hi, err)
		}
		hi = lo - 1
	}
	var out strings.Builder
	out.WriteString(archiveBreadcrumbHeaderFrom(floor, skip))
	for _, e := range entries {
		out.WriteByte('\n')
		out.WriteString(e)
	}
	if omitted > 0 {
		fmt.Fprintf(&out, "\n+%d earlier ranges", omitted)
	}
	return out.String(), nil
}

func archiveBreadcrumbHeader(skip int) string { return archiveBreadcrumbHeaderFrom(0, skip) }

func archiveBreadcrumbHeaderFrom(floor, skip int) string {
	return fmt.Sprintf("## Earlier in this conversation (evicted from the live window)\n"+
		"Use the recall_conversation tool to read any of these verbatim.\narchive_range={from:%d,to:%d}", floor, skip-1)
}

func archiveBreadcrumbEntry(idx, turn int, msg memory.ArchivedMessage, now func() time.Time) string {
	snippet := truncateSnippet(msg.Content, 80)
	if msg.Role == "tool" && msg.ToolCallID != "" {
		return fmt.Sprintf("- tool_call_id=%q, archive_line=%d · %q", msg.ToolCallID, idx, snippet)
	}
	if snippet == "" {
		return ""
	}
	if msg.Role != "user" {
		return fmt.Sprintf("- archive_line=%d · %q", idx, snippet)
	}
	rel := "earlier"
	if msg.TS != 0 {
		rel = formatRelTime(time.Unix(msg.TS, 0), now())
	}
	entities := extractEntities(msg.Content)
	if entities != "" {
		entities = " · " + entities
	}
	return fmt.Sprintf("- turn %d · archive_line=%d · %s · %q%s", turn, idx, rel, snippet, entities)
}
