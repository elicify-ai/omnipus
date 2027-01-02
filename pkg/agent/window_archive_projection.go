package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// archiveProjection shares the evicted history read by the two renderers.
// Only a cleanup supplies a memo and a fixed time; turn assembly reads fresh.
type archiveProjection struct {
	src  slotsBefore
	memo map[int]evictedPosition
	now  time.Time
}

type evictedPosition struct {
	turn       int
	breadcrumb string
	skill      savedSkillPage
}

// rawEvictedPosition only lives in one read page. It never enters the memo.
type rawEvictedPosition struct {
	ordinal, turn int
	msg           memory.ArchivedMessage
	part          *session.SkillPart
}

func readEvictedPage(ctx context.Context, src slotsBefore, lo, hi int) ([]rawEvictedPosition, error) {
	page := make([]rawEvictedPosition, 0, hi-lo+1)
	err := src.readSlots(ctx, lo, hi, func(i, turn int, msg memory.ArchivedMessage, part *session.SkillPart) error {
		page = append(page, rawEvictedPosition{i, turn, msg, part})
		return nil
	})
	return page, err
}

// remember visits only the still-missing ranges. A later selection can first
// reach an older page; the memo does not widen either renderer's search.
func (p archiveProjection) remember(ctx context.Context, lo, hi int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for at := lo; at <= hi; {
		if _, ok := p.memo[at]; ok {
			at++
			continue
		}
		end := at + 1
		for ; end <= hi; end++ {
			if _, ok := p.memo[end]; ok {
				break
			}
		}
		page, err := readEvictedPage(ctx, p.src, at, end-1)
		if err != nil {
			return fmt.Errorf("read evicted slots [%d,%d]: %w", at, end-1, err)
		}
		// The archive lock is released before rendering or clipping text.
		for _, slot := range page {
			entry := evictedPosition{turn: slot.turn, skill: savedSkillPageOf(slot.part, slot.msg.Content)}
			entry.breadcrumb = archiveBreadcrumbEntry(slot.ordinal, entry.turn, slot.msg, func() time.Time { return p.now })
			entry.skill.clip()
			p.memo[slot.ordinal] = entry
		}
		at = end
	}
	return nil
}

func (p archiveProjection) breadcrumbPage(ctx context.Context, lo, hi int, visit func(int, string) bool) error {
	if p.memo != nil {
		if err := p.remember(ctx, lo, hi); err != nil {
			return err
		}
		for i := hi; i >= lo; i-- {
			if !visit(i, p.memo[i].breadcrumb) {
				break
			}
		}
		return nil
	}
	page, err := readEvictedPage(ctx, p.src, lo, hi)
	if err != nil {
		return err
	}
	for i := len(page) - 1; i >= 0; i-- {
		slot := page[i]
		if !visit(slot.ordinal, archiveBreadcrumbEntry(slot.ordinal, slot.turn, slot.msg, breadcrumbNowFn)) {
			break
		}
	}
	return nil
}

func (p archiveProjection) skillPage(ctx context.Context, lo int, pages []savedSkillPage) error {
	hi := lo + len(pages) - 1
	if p.memo != nil {
		if err := p.remember(ctx, lo, hi); err != nil {
			return err
		}
		for i := range pages {
			pages[i] = p.memo[lo+i].skill
		}
		return nil
	}
	// The ordinary turn-start skill scan has no memo. Keep only attested
	// text from the callback, then clip after releasing the archive lock.
	clear(pages)
	if err := p.src.readSlots(ctx, lo, hi, func(i, _ int, msg memory.ArchivedMessage, part *session.SkillPart) error {
		pages[i-lo] = savedSkillPageOf(part, msg.Content)
		return nil
	}); err != nil {
		return err
	}
	for i := range pages {
		pages[i].clip()
	}
	return nil
}
