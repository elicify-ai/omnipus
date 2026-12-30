package session

import (
	"maps"
	"slices"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

const keptWindowChatLimit = 8 * 1024 * 1024
const keptWindowStoreLimit = 80 * 1024 * 1024

type keptWindow struct {
	view  WindowView
	bytes int
}

// Only accounting and immutable pointers live under mu; no cloning, file I/O
// or callbacks. Chat gates order changes to the view itself. An epoch prevents
// an in-flight read from restoring a view dropped by turn cleanup.
type keptWindows struct {
	mu    sync.Mutex
	by    map[*ArchiveDayStore]keptWindow
	bytes int
}

func (c *keptWindows) get(store *ArchiveDayStore) (keptWindow, uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, found := c.by[store]
	return entry, store.windowEpoch, found
}

func (c *keptWindows) keep(store *ArchiveDayStore, epoch uint64, entry keptWindow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != store.windowEpoch {
		return
	}
	c.removeLocked(store)
	if entry.bytes <= 0 || entry.bytes > keptWindowChatLimit || c.bytes+entry.bytes > keptWindowStoreLimit {
		return
	}
	if c.by == nil {
		c.by = make(map[*ArchiveDayStore]keptWindow)
	}
	c.by[store] = entry
	c.bytes += entry.bytes
}

func (c *keptWindows) drop(store *ArchiveDayStore) {
	c.mu.Lock()
	defer c.mu.Unlock()
	store.windowEpoch++
	c.removeLocked(store)
}

func (c *keptWindows) removeLocked(store *ArchiveDayStore) {
	if entry, ok := c.by[store]; ok {
		delete(c.by, store)
		c.bytes -= entry.bytes
	}
}

// DropKeptWindow releases only in-memory state at a real turn end. It does
// not consult disk, check confirmation or change the saved window image.
func (us *UnifiedStore) DropKeptWindow(sessionID string) {
	us.archiveMu.Lock()
	store := us.archives[owningSessionID(sessionID)]
	us.archiveMu.Unlock()
	if store != nil {
		us.backend.kept.drop(store)
	}
}

// Only distinct retained source lines count, not the trailing newline or a
// second use of a line that serves as both the anchor and a lead slot.
type windowCharge struct {
	bytes int
	seen  map[ArchiveAddress]struct{}
}

func (c *windowCharge) add(addr ArchiveAddress, n int) {
	if c == nil || c.bytes > keptWindowChatLimit {
		return
	}
	if _, ok := c.seen[addr]; ok {
		return
	}
	if c.seen == nil {
		c.seen = make(map[ArchiveAddress]struct{})
	}
	c.seen[addr] = struct{}{}
	c.bytes += n
}

// Extend a warm view without reopening its source records. The decoded new
// slot matches a cold read, including private provider fields and provenance.
func (b *archiveBackend) growKeptWindow(store *ArchiveDayStore, slot ModelSlot, rec ArchiveRecord, bytes int) error {
	entry, epoch, warm := b.kept.get(store)
	if !warm {
		return nil
	}
	if entry.view.State.Count != slot.Ordinal || bytes <= 0 {
		b.kept.drop(store)
		return nil
	}
	if entry.bytes+bytes > keptWindowChatLimit {
		b.kept.drop(store)
		return nil
	}
	msg, err := DecodeModelPayload(*rec.ModelMessage)
	if err != nil {
		b.kept.drop(store)
		return err
	}
	slot.Message, slot.Origin = msg, rec.ModelOrigin
	entry.view.Live = append(slices.Clone(entry.view.Live), slot)
	entry.view.turnsAfter = append(slices.Clone(entry.view.turnsAfter), slot.UserTurn)
	entry.view.State.Count++
	entry.bytes += bytes
	b.kept.keep(store, epoch, entry)
	return nil
}

func cloneKeptView(in WindowView) WindowView {
	out := in
	out.State = in.State.Clone()
	out.Excluded = slices.Clone(in.Excluded)
	out.turnsAfter = slices.Clone(in.turnsAfter)
	out.Live = cloneKeptSlots(in.Live)
	out.Lead = cloneKeptSlots(in.Lead)
	if in.Anchor != nil {
		slot := *in.Anchor
		slot.Message = cloneKeptMessage(slot.Message)
		out.Anchor = &slot
	}
	return out
}

func cloneKeptSlots(slots []ModelSlot) []ModelSlot {
	out := slices.Clone(slots)
	for i := range out {
		out[i].Message = cloneKeptMessage(out[i].Message)
	}
	return out
}

func cloneKeptMessage(msg providers.Message) providers.Message {
	msg.Media = slices.Clone(msg.Media)
	msg.ThinkingBlocks = slices.Clone(msg.ThinkingBlocks)
	msg.ReasoningDetails = slices.Clone(msg.ReasoningDetails)
	for i := range msg.ReasoningDetails {
		msg.ReasoningDetails[i] = slices.Clone(msg.ReasoningDetails[i])
	}
	msg.SystemParts = slices.Clone(msg.SystemParts)
	for i := range msg.SystemParts {
		if control := msg.SystemParts[i].CacheControl; control != nil {
			cloned := *control
			msg.SystemParts[i].CacheControl = &cloned
		}
	}
	msg.ToolCalls = slices.Clone(msg.ToolCalls)
	for i := range msg.ToolCalls {
		tc := &msg.ToolCalls[i]
		if call := tc.Function; call != nil {
			cloned := *call
			tc.Function = &cloned
		}
		if extra := tc.ExtraContent; extra != nil {
			cloned := *extra
			if extra.Google != nil {
				google := *extra.Google
				cloned.Google = &google
			}
			tc.ExtraContent = &cloned
		}
		tc.Arguments = cloneKeptArguments(tc.Arguments)
	}
	return msg
}

func cloneKeptArguments(in map[string]any) map[string]any {
	out := maps.Clone(in)
	for key, value := range out {
		out[key] = cloneKeptJSONValue(value)
	}
	return out
}

func cloneKeptJSONValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return cloneKeptArguments(v)
	case []any:
		out := slices.Clone(v)
		for i := range out {
			out[i] = cloneKeptJSONValue(out[i])
		}
		return out
	default:
		return value // arguments were decoded from JSON; all other values are scalars
	}
}
