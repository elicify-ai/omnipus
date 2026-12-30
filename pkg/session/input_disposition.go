// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// session-core FR-024 / C-INPUT: a per-session, append-only sidecar that
// records which user inputs Stop DISCARDED before they were delivered into the
// agent's model input. The archived message bytes are never touched - this
// file only labels them, and the REST and replay projections read it to show
// the read-only input_disposition on the original message.
package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const inputDispositionFileName = "input_dispositions.jsonl"

const (
	// InputStateDiscarded is the only disposition state: the input never
	// reached the agent.
	InputStateDiscarded = "discarded"
	// InputReasonStoppedBeforeDelivery is why: a Stop landed first.
	InputReasonStoppedBeforeDelivery = "stopped_before_delivery"
)

// InputDisposition is one discarded-input record (mirrors the wire
// input_disposition on Message / ReplayMessageFrame).
type InputDisposition struct {
	MessageID       string `json:"message_id"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	State           string `json:"state"`
	Reason          string `json:"reason"`
}

func (us *UnifiedStore) inputDispositionPath(sessionID string) string {
	return filepath.Join(us.baseDir, sessionID, inputDispositionFileName)
}

// RecordInputDiscarded durably records that messageID was discarded by Stop
// before delivery. Idempotent: a message already recorded is not recorded
// again. messageID is the original transcript entry id.
func (us *UnifiedStore) RecordInputDiscarded(sessionID, messageID, clientMessageID string) error {
	if err := validateSessionID(sessionID); err != nil {
		return err
	}
	if messageID == "" {
		return errors.New("session: record discarded input: empty message id")
	}
	ctx := context.Background()
	w, err := us.beginChatWrite(ctx, sessionID, false)
	if err != nil {
		return err
	}
	path := us.inputDispositionPath(sessionID)
	existing, err := readInputDispositions(path)
	if err != nil {
		return w.finish(ctx, err)
	}
	key := "disposition:" + messageID
	if _, ok := existing[messageID]; ok {
		return w.waitForExisting(ctx, key)
	}
	rec := InputDisposition{
		MessageID: messageID, ClientMessageID: clientMessageID,
		State: InputStateDiscarded, Reason: InputReasonStoppedBeforeDelivery,
	}
	w.entryID = key
	return w.finish(ctx, stageInputDisposition(path, rec, &w.batch))
}

// InputDispositions returns the session's discarded-input records keyed by
// original message id. A missing file means nothing was discarded.
func (us *UnifiedStore) InputDispositions(sessionID string) (map[string]InputDisposition, error) {
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}
	h := us.lockSession(sessionID)
	defer h.Unlock()
	var limit *int64
	us.archiveMu.Lock()
	store := us.archives[sessionID]
	us.archiveMu.Unlock()
	us.saver.mu.Lock()
	if state := us.saver.chats[store]; state != nil {
		limit = state.refusedDisposition
	}
	us.saver.mu.Unlock()
	return readInputDispositionsWithin(us.inputDispositionPath(sessionID), limit)
}

func readInputDispositions(path string) (map[string]InputDisposition, error) {
	return readInputDispositionsWithin(path, nil)
}

func readInputDispositionsWithin(path string, limit *int64) (map[string]InputDisposition, error) {
	out := map[string]InputDisposition{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("session: read input dispositions: %w", err)
	}
	defer f.Close()
	var reader io.Reader = f
	if limit != nil {
		reader = io.LimitReader(f, *limit)
	}
	sc := bufio.NewScanner(reader)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec InputDisposition
		if err := json.Unmarshal(line, &rec); err != nil || rec.MessageID == "" {
			continue // a torn tail line is skipped, as the other sidecars do
		}
		out[rec.MessageID] = rec
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("session: scan input dispositions: %w", err)
	}
	return out, nil
}

// ReadTranscriptWithDispositions is ReadTranscript plus the read-only
// input_disposition projection (FR-024) on every user entry Stop discarded
// before delivery. The archive bytes are unchanged; the label comes from the
// sidecar, and the entry's own client_message_id is filled into it.
func (us *UnifiedStore) ReadTranscriptWithDispositions(sessionID string) ([]TranscriptEntry, error) {
	entries, err := us.ReadTranscript(sessionID)
	if err != nil {
		return nil, err
	}
	dispositions, err := us.InputDispositions(sessionID)
	if err != nil {
		return nil, err
	}
	if len(dispositions) == 0 {
		return entries, nil
	}
	for i := range entries {
		rec, ok := dispositions[entries[i].ID]
		if !ok {
			continue
		}
		if rec.ClientMessageID == "" {
			rec.ClientMessageID = entries[i].ClientMessageID
		}
		entries[i].InputDisposition = &rec
	}
	return entries, nil
}

func stageInputDisposition(path string, rec InputDisposition, batch *chatSaveBatch) error {
	b, err := historyEncodeDisposition(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	batch.disposition, batch.dispositionStart = true, info.Size()
	_, err = f.Write(b)
	if err != nil {
		err = errors.Join(err, f.Truncate(info.Size()))
	}
	return errors.Join(err, f.Close())
}
