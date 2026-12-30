package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

// entryTypeSavedInput marks a private, deferred model input, not a message
// from the person. Its chat membership stages the payload without a model
// ordinal; ReadTranscriptView excludes it from REST history and attach replay.
const entryTypeSavedInput EntryType = "saved_input"

// SaveChatInput saves an addressed, deferred input with chat membership, without
// assigning a model ordinal. PlaceSavedInput is the separate consumption-fence
// operation. The private input is not a displayed chat row; the caller saves
// that event separately. Retrying an id returns its original address; changing
// its bytes is refused.
// The saved input is also entered in the session's content-free pending
// directory (saved_input_index.go), so ordinary turns can find it without
// reading the archive.
func (us *UnifiedStore) SaveChatInput(sessionID, id, agentID, body string) (ArchiveAddress, error) {
	if err := validateSessionID(sessionID); err != nil {
		return ArchiveAddress{}, err
	}
	if id == "" || strings.TrimSpace(body) == "" {
		return ArchiveAddress{}, fmt.Errorf("saved input requires an id and body")
	}
	ctx := context.Background()
	w, err := us.beginChatWrite(ctx, sessionID, true)
	if err != nil {
		return ArchiveAddress{}, err
	}
	saved, err := us.stageSavedChatInput(w, id, agentID, body)
	if saved.existing && err == nil {
		err = w.waitForExisting(ctx, id)
	} else {
		err = w.finish(ctx, err)
	}
	if err != nil {
		return ArchiveAddress{}, err
	}
	if saved.pending {
		if err := us.publishSavedInput(sessionID, id, saved); err != nil {
			return ArchiveAddress{}, err
		}
	}
	return saved.addr, nil
}

type stagedSavedInput struct {
	addr              ArchiveAddress
	fromOrdinal       int
	existing, pending bool
}

func (us *UnifiedStore) stageSavedChatInput(w *chatWrite, id, agentID, body string) (stagedSavedInput, error) {
	sessionID := w.store.sessionID
	meta, err := us.readMetaLocked(sessionID)
	if err != nil {
		return stagedSavedInput{}, fmt.Errorf("saved input: recipient metadata: %w", err)
	}
	archive := w.store
	idx, err := us.loadSavedInputIndexLocked(sessionID)
	if err != nil {
		return stagedSavedInput{}, err
	}
	var existing ArchiveAddress
	var conflict, indexed, consumed bool
	if entry, ok := idx[id]; ok {
		rec, readErr := archive.ReadAt(entry.Address)
		if readErr != nil {
			return stagedSavedInput{}, fmt.Errorf("saved input %q: read indexed record: %w", id, readErr)
		}
		existing, indexed = entry.Address, true
		conflict = rec.ID != id || rec.ViewMembership != ViewMembershipChat || rec.ModelMessage == nil || rec.Content != body
	} else if err = archive.ScanAll(func(addr ArchiveAddress, rec ArchiveRecord) bool {
		// Wake path only (once per outcome): a retried save of an input that
		// was already placed and left the pending directory must not append a
		// second copy. The scan also learns whether it was consumed — placed
		// into model history, or received by a poll's consumed marker.
		switch {
		case rec.ID == id:
			existing = addr
			conflict = rec.ViewMembership != ViewMembershipChat || rec.ModelMessage == nil || rec.Content != body
		case rec.ModelRef != nil && rec.ModelRef.EntryID == id:
			consumed = true
		case rec.ID == "consumed-"+strings.TrimPrefix(id, "saved-input-"):
			consumed = true
		}
		return true
	}); err != nil {
		return stagedSavedInput{}, err
	}
	if existing.EntryID != "" {
		if conflict {
			return stagedSavedInput{}, fmt.Errorf("saved input %q already exists with different content or membership", id)
		}
		var fromOrdinal int
		if !indexed && !consumed {
			fromOrdinal, err = archive.OrdinalCount()
			if err != nil {
				return stagedSavedInput{}, err
			}
		}
		return stagedSavedInput{addr: existing, fromOrdinal: fromOrdinal, existing: true, pending: !indexed && !consumed}, nil
	}
	payload, err := EncodeModelPayload(providers.Message{Role: "user", Content: body})
	if err != nil {
		return stagedSavedInput{}, err
	}
	fromOrdinal, err := archive.OrdinalCount()
	if err != nil {
		return stagedSavedInput{}, err
	}
	entry := TranscriptEntry{ID: id, Type: entryTypeSavedInput, Role: "user", Content: body, AgentID: agentID,
		Timestamp: time.Now().UTC(), ViewMembership: ViewMembershipChat}
	addr, err := w.appendRecord(ArchiveRecord{TranscriptEntry: entry, ModelMessage: &payload,
		Source: &EntrySource{Kind: "agent"}})
	if err != nil {
		return stagedSavedInput{}, err
	}
	accumulateEntryStats(&meta.Stats, entry)
	meta.UpdatedAt = entry.Timestamp
	us.u6MarkStatsDirtyLocked(sessionID, meta)
	return stagedSavedInput{addr: addr, fromOrdinal: fromOrdinal, pending: true}, nil
}

func (us *UnifiedStore) publishSavedInput(sessionID, id string, saved stagedSavedInput) error {
	h := us.lockSession(sessionID)
	defer h.Unlock()
	if _, err := us.readMetaLocked(sessionID); err != nil {
		return err
	}
	idx, err := us.loadSavedInputIndexLocked(sessionID)
	if err != nil {
		return err
	}
	if _, ok := idx[id]; ok {
		return nil
	}
	archive, err := us.openArchiveForUse(sessionID)
	if err != nil {
		return err
	}
	placed, err := savedSourceAlreadyPlaced(archive, saved.addr, saved.fromOrdinal)
	if err != nil || placed {
		return err
	}
	idx[id] = savedInputIndexEntry{Address: saved.addr, FromOrdinal: saved.fromOrdinal, Seq: time.Now().UnixNano()}
	return us.saveSavedInputIndexLocked(sessionID, idx)
}

// SecretResumeEntryPrefix starts the id of the message that tells an agent that
// a person has answered its secure card.
const SecretResumeEntryPrefix = "secret-resume-"

// isInternalInput reports whether entry is input that Omnipus wrote for the
// agent. The agent reads it, the chat never shows it.
func isInternalInput(entry TranscriptEntry) bool {
	return isSavedChatInput(entry) || (entry.Role == "user" && strings.HasPrefix(entry.ID, SecretResumeEntryPrefix))
}

// isSavedChatInput recognizes the private type and the exact old writer's
// user/chat shape with its server-minted id. Never classify by the wake prose:
// a person's message containing the same words must remain visible.
func isSavedChatInput(entry TranscriptEntry) bool {
	if entry.Type == entryTypeSavedInput {
		return true
	}
	const legacyPrefix = "saved-input-"
	return (entry.Type == "" || entry.Type == EntryTypeMessage) &&
		entry.Role == "user" && entry.ViewMembership == ViewMembershipChat &&
		strings.HasPrefix(entry.ID, legacyPrefix) && len(entry.ID) > len(legacyPrefix)
}

// SavedChatInput resolves the durable address and whether it has already been
// placed. A pending input is answered from the content-free directory. An id
// that is not pending falls back to the archive (wake paths only, once per
// outcome): eviction is not permission to place the same logical event again
// after a process restart.
func (us *UnifiedStore) SavedChatInput(sessionID, id string) (ArchiveAddress, bool, error) {
	if err := validateSessionID(sessionID); err != nil {
		return ArchiveAddress{}, false, err
	}
	h := us.lockSession(sessionID)
	defer h.Unlock()
	if _, err := us.readMetaLocked(sessionID); err != nil {
		return ArchiveAddress{}, false, err
	}
	idx, err := us.loadSavedInputIndexLocked(sessionID)
	if err != nil {
		return ArchiveAddress{}, false, err
	}
	archive, err := us.openArchiveForUse(sessionID)
	if err != nil {
		return ArchiveAddress{}, false, err
	}
	if entry, ok := idx[id]; ok {
		// The pending entry is a hint, the archive is the authority: a placement
		// whose index retirement failed (crash or disk error after the model
		// reference landed) is placed, never offered again. The check reads only
		// the rows written since the save.
		placed, placedErr := savedSourceAlreadyPlaced(archive, entry.Address, entry.FromOrdinal)
		if placedErr != nil || !placed {
			return entry.Address, false, placedErr
		}
		if retireErr := us.retireSavedInputLocked(sessionID, id); retireErr != nil {
			return ArchiveAddress{}, false, fmt.Errorf("saved input %q: retire placed input: %w", id, retireErr)
		}
		return entry.Address, true, nil
	}
	var addr ArchiveAddress
	placed := false
	err = archive.ScanAll(func(a ArchiveAddress, rec ArchiveRecord) bool {
		if rec.ID == id && rec.ViewMembership == ViewMembershipChat && rec.ModelMessage != nil {
			addr = a
		}
		if rec.ModelRef != nil && rec.ModelRef.EntryID == id {
			placed = true
		}
		return true
	})
	return addr, placed, err
}

// PendingChatInputs returns the saved wake inputs still in the pending
// directory, in arrival order. A session with none reads no archive record;
// otherwise only each pending record's own address is read.
func (us *UnifiedStore) PendingChatInputs(ctx context.Context, sessionID string) ([]TranscriptEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}
	h := us.lockSession(sessionID)
	defer h.Unlock()
	idx, err := us.loadSavedInputIndexLocked(sessionID)
	if err != nil || len(idx) == 0 {
		return nil, err
	}
	archive, err := us.openArchiveForUse(sessionID)
	if err != nil {
		return nil, err
	}
	pending := make([]TranscriptEntry, 0, len(idx))
	for _, id := range sortedSavedInputIDs(idx) {
		rec, readErr := archive.ReadAt(idx[id].Address)
		if readErr != nil {
			return nil, fmt.Errorf("saved input %q: read pending record: %w", id, readErr)
		}
		pending = append(pending, rec.TranscriptEntry)
	}
	return pending, nil
}

// savedInputFromOrdinal returns the bounded once-only search start for an
// indexed saved input, or ok=false for a source the directory does not track.
func (us *UnifiedStore) savedInputFromOrdinalLocked(sessionID string, source ArchiveAddress) (int, bool, error) {
	idx, err := us.loadSavedInputIndexLocked(sessionID)
	if err != nil {
		return 0, false, err
	}
	for _, entry := range idx {
		if entry.Address == source {
			return entry.FromOrdinal, true, nil
		}
	}
	return 0, false, nil
}
