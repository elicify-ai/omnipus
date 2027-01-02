// archive_backend.go: the archive-backed implementation of the session store
// interfaces — SessionStore (reader + writer) and ContextWindowStore — over the
// addressed day archive (ArchiveDayStore) and its content-free window
// (AddressedWindow). Session-core C-ARCHIVE / U2 Decision D (spec FR-004/005/006,
// DEL-12).
//
// WHY this file exists: Decision D replaces the separate `.context` model JSONL
// backend with the ONE addressed archive. This backend is the drop-in the
// UnifiedStore constructor will hold in place of *memory.JSONLStore (slice 2),
// so `pkg/agent`'s turn loop keeps its existing store interface while the bytes
// on disk are the addressed archive. It deliberately does NOT wrap a
// JSONLStore: it re-homes the window/projection/rollback algorithms onto the
// archive (spec Decision D, "not a compatibility backend").
//
// ORDINAL MODEL: the interfaces expose a zero-based `archive_line` ordinal
// (ProjectionKey.ArchiveLine, WindowState.Skip/Count). An ordinal is assigned per
// MODEL PLACEMENT, in placement order, and is the stable public recall selector:
// a payload whose view_membership is model/both takes the next ordinal when it
// is appended; a model_ref placement takes its own ordinal and resolves to its
// source payload; a chat-only saved input has none until it is placed. The
// ordinal -> record mapping lives in the content-free ordinal index
// (ordinal_index.go), so a window read costs the active window, not the
// lifetime (FR-005). Unpublished archive records are retained-but-excluded
// residue: they have no ordinal and no window can reach them.
//
// The dense lifetime methods (SnapshotWindow, AppendWindowMessage, ReadArchive,
// ScanArchive) remain only until their callers move to WindowView /
// ReadModelSlots (session-core U2 caller-migration steps 2-8); they read through
// the index, in ordinal order.
//
//   - Provenance: legacy SessionWriter appends mint EntrySource from the role
//     only; the explicit AppendModelMessage seam takes the producer's trusted
//     source and membership.
//   - Raw recall representation: ScanArchiveRange quotes the literal stored
//     model_message JSON (spec raw-range amendment), never the whole envelope.
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/routing"
	"github.com/oklog/ulid/v2"
)

// archiveBackendMetaFile is the content-free backend state persisted beside the
// archive partitions: the ordinal cursor, anchor, retained-but-excluded spans,
// projection state and hydrated flag. It carries marks and ordinals only — never
// provider content.
const archiveBackendMetaFile = "backend_meta.json"

// archiveBackend is the archive-backed session store. It is safe for concurrent
// use; each chat has its own gate for read-modify-write operations.
type archiveBackend struct {
	registry sync.Mutex
	kept     keptWindows
	gates    sync.Map
	baseDir  string
	stores   map[string]*ArchiveDayStore
	// provider, when set, hands out the one ArchiveDayStore per session id that
	// the owning UnifiedStore shares with its transcript writers.
	provider func(sessionID string) (*ArchiveDayStore, error)
}

func newArchiveBackend(baseDir string) *archiveBackend {
	return &archiveBackend{baseDir: baseDir, stores: make(map[string]*ArchiveDayStore)}
}

// Compile-time guarantees that the backend is a drop-in for the store
// interfaces the UnifiedStore constructor will hold in place of the JSONL
// backend (slice 2).
var (
	_ SessionStore       = (*archiveBackend)(nil)
	_ ContextWindowStore = (*archiveBackend)(nil)
)

func (b *archiveBackend) store(key string) (*ArchiveDayStore, error) {
	id := owningSessionID(key)
	if b.provider != nil {
		return b.provider(id)
	}
	b.registry.Lock()
	defer b.registry.Unlock()
	if s, ok := b.stores[id]; ok {
		return s, nil
	}
	s, err := NewArchiveDayStore(b.baseDir, id)
	if err != nil {
		return nil, err
	}
	b.stores[id] = s
	return s, nil
}

// owningSessionID maps an agent routing key to the immutable owning session id
// the model content belongs to (ARCHITECT-ANSWER-CUTOVER-SLICE4.md, "Identity";
// Decision D "no current-agent/active-agent guessing"). Only the strict grammar
// "agent:<agentID>:session:<nonempty id>" names a session; every other key kind
// (a plain session id, a chat-scoped key, or a compound key that merely contains
// ":session:" in a non-canonical position) is left unchanged. This uses the same
// strict parser as steering.go's sessionIDFromScopeKey.
func (b *archiveBackend) chatGate(key string) *sync.Mutex {
	id := owningSessionID(key)
	if gate, loaded := b.gates.Load(id); loaded {
		if mu, ok := gate.(*sync.Mutex); ok {
			return mu
		}
	}
	gate, _ := b.gates.LoadOrStore(id, &sync.Mutex{})
	mu, ok := gate.(*sync.Mutex)
	if !ok {
		panic("archive backend: invalid chat gate")
	}
	return mu
}

func owningSessionID(key string) string {
	parsed := routing.ParseAgentSessionKey(key)
	if parsed == nil {
		return key
	}
	id, ok := strings.CutPrefix(parsed.Rest, "session:")
	if !ok {
		return key
	}
	if id == "" {
		return key
	}
	return id
}

// archiveBackendMeta is the persisted, content-free backend window state.
type archiveBackendMeta struct {
	Skip       int `json:"skip"`
	Count      int `json:"count"`
	ClearFloor int `json:"clear_floor,omitempty"`
	// ExpiryNote is the FR-007 agent expiry notice of the last retention expiry
	// that moved the window cursor. The next requests carry it until a /clear.
	ExpiryNote string                 `json:"expiry_note,omitempty"`
	AnchorLine *int                   `json:"anchor_archive_line,omitempty"`
	Retracted  []memory.ArchiveSpan   `json:"retracted,omitempty"`
	Projection []archiveProjectionRow `json:"projection,omitempty"`
	// ConvSourceTorn records that the one-time CONV conversion tolerated a torn
	// final line (N2=B) and therefore RETAINED the legacy source bytes rather
	// than retiring them. A later boot must not delete them either.
	ConvSourceTorn bool `json:"conv_source_torn,omitempty"`
}

// archiveProjectionRow mirrors memory's unexported projectionEntry so the state
// round-trips through this backend's own meta file.
type archiveProjectionRow struct {
	ToolCallID     string                 `json:"tool_call_id"`
	ArchiveLine    int                    `json:"archive_line"`
	State          memory.ProjectionState `json:"state,omitempty"`
	SourceRunes    *int                   `json:"retained_source_runes,omitempty"`
	TranscriptAddr *memory.RecordAddress  `json:"transcript_addr,omitempty"`
}

// payloadLine is one model-archive line: its exact address, its decoded envelope
// and the literal JSON bytes of its private model_message (for the raw recall
// path — never the whole envelope, which would leak source/marks).
type payloadLine struct {
	addr     ArchiveAddress
	rec      ArchiveRecord
	rawModel []byte
}

// --- SessionReader ---

// GetHistory returns the live (post-Skip) window messages.
func (b *archiveBackend) GetHistory(key string) []providers.Message {
	view, err := b.WindowView(context.Background(), key)
	if err != nil {
		slog.Error("archive_backend: get history", "key", key, "error", err)
		return []providers.Message{}
	}
	msgs, _ := view.History()
	return msgs
}

// ReadArchive returns the full model archive from ordinal 0, ignoring Skip. It
// is an explicit full read (recall, CONV, tests) — never a per-step read.
func (b *archiveBackend) ReadArchive(_ context.Context, key string) ([]memory.ArchivedMessage, error) {
	lines, err := b.payloadLines(key)
	if err != nil {
		return nil, err
	}
	out := make([]memory.ArchivedMessage, len(lines))
	for i, l := range lines {
		if out[i], err = archivedMessage(l); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Projection returns the persisted projection state.
func (b *archiveBackend) Projection(key string) memory.ProjectionMeta {
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		slog.Error("archive_backend: get projection", "key", key, "error", err)
		return memory.ProjectionMeta{Entries: memory.ProjectionSet{}}
	}
	return projectionFromMeta(meta)
}

// --- SessionWriter ---
//
// Every writer returns its own write's error (#1178, amendment §4.2) in
// addition to logging it: the log is operator detail, the return is the
// caller's only signal.

func (b *archiveBackend) AddMessage(sessionKey, role, content string) error {
	if err := b.appendMessage(sessionKey, providers.Message{Role: role, Content: content}); err != nil {
		slog.Error("archive_backend: add message", "key", sessionKey, "error", err)
		return err
	}
	return nil
}

func (b *archiveBackend) AddFullMessage(sessionKey string, msg providers.Message) error {
	if err := b.appendMessage(sessionKey, msg); err != nil {
		slog.Error("archive_backend: add full message", "key", sessionKey, "error", err)
		return err
	}
	return nil
}

func (b *archiveBackend) SetProjectionState(key string, pk memory.ProjectionKey, state memory.ProjectionState) error {
	if err := validateArchiveProjection(pk, state); err != nil {
		slog.Error("archive_backend: set projection", "key", key, "error", err)
		return err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.setProjectionLocked(key, pk, state, nil)
}

func (b *archiveBackend) setProjectionLocked(key string, pk memory.ProjectionKey, state memory.ProjectionState, batch *chatSaveBatch) error {
	store, err := b.store(key)
	if err != nil {
		return err
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		slog.Error("archive_backend: set projection: read meta", "key", key, "error", err)
		return err
	}
	pm := projectionFromMeta(meta)
	pm.Entries[pk] = state
	if state == memory.ProjectionEmptied {
		pm.SourceRunes[pk] = 0
	}
	meta.Projection = metaFromProjection(pm)
	if err := b.stageMetaLocked(store, meta, batch); err != nil {
		slog.Error("archive_backend: set projection: write meta", "key", key, "error", err)
		return err
	}
	return nil
}

// Save is a no-op: every append already fsyncs, and evicted lines must stay.
func (b *archiveBackend) Save(_ string) error { return nil }

// Close releases nothing (per-session stores hold no long-lived handles).
func (b *archiveBackend) Close() error { return nil }

// --- ContextWindowStore ---

func (b *archiveBackend) CommitWindow(ctx context.Context, key string, before, after memory.WindowState) error {
	return b.commitWindow(ctx, key, before, after, false)
}

// RestoreWindow undoes an uninstalled candidate; it may move Skip backwards.
func (b *archiveBackend) RestoreWindow(ctx context.Context, key string, before, after memory.WindowState) error {
	return b.commitWindow(ctx, key, before, after, true)
}

func (b *archiveBackend) commitWindow(ctx context.Context, key string, before, after memory.WindowState, restore bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.commitWindowLocked(key, before, after, restore, nil)
}

func (b *archiveBackend) commitWindowLocked(key string, before, after memory.WindowState, restore bool, batch *chatSaveBatch) error {
	store, err := b.store(key)
	if err != nil {
		return err
	}
	n, err := store.OrdinalCount()
	if err != nil {
		return err
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		return err
	}
	if !windowStateEqual(meta, before) {
		return memory.ErrWindowChanged
	}
	if after.Count != before.Count || after.Count != n || after.Skip < 0 ||
		(!restore && after.Skip < before.Skip) || after.Skip > after.Count ||
		after.ClearFloor < 0 || after.ClearFloor > after.Skip {
		return errors.New("archive_backend: invalid checkpoint cursor")
	}
	if err := validateWindowAnchor(store.readOrdinalRows, after); err != nil {
		return err
	}
	meta.Skip = after.Skip
	meta.Count = after.Count
	if after.DropExpiryNote || after.ClearFloor > meta.ClearFloor {
		meta.ExpiryNote = "" // a /clear starts over: nothing before it is announced
	}
	if after.RestoreExpiryNote != "" {
		meta.ExpiryNote = after.RestoreExpiryNote // the undo of that /clear
	}
	meta.ClearFloor = after.ClearFloor
	meta.AnchorLine = cloneIntPtr(after.AnchorLine)
	meta.Projection = metaFromProjection(after.Projection)
	if err := b.stageMetaLocked(store, meta, batch); err != nil {
		return err
	}
	return nil
}

// RollbackWindow restores the given turn-start state AND records the appended span
// it predates as a retained-but-excluded effect (FR-006). It never rewrites the
// archive: the aborted bytes stay on disk and stay recallable.
func (b *archiveBackend) RollbackWindow(ctx context.Context, key string, start memory.WindowState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.rollbackWindowLocked(key, start, nil)
}

func (b *archiveBackend) rollbackWindowLocked(key string, start memory.WindowState, batch *chatSaveBatch) error {
	store, err := b.store(key)
	if err != nil {
		return err
	}
	n, err := store.OrdinalCount()
	if err != nil {
		return err
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		return err
	}
	if start.Count < 0 || start.Count > n {
		return errors.New("archive_backend: rollback archive is shorter than snapshot")
	}
	meta.Retracted = archiveRetractSpan(meta.Retracted, start.Count, n)
	meta.Skip = start.Skip
	meta.Count = n
	meta.ClearFloor = start.ClearFloor
	meta.AnchorLine = cloneIntPtr(start.AnchorLine)
	meta.Projection = metaFromProjection(start.Projection)
	return b.stageMetaLocked(store, meta, batch)
}

// --- bounded window surface (U2 caller-migration step 1) ---

// WindowView builds the bounded snapshot: the window state, the live slots, the
// anchor and the turn counters. Its cost is the active window plus one anchor
// read — it never walks the evicted prefix.
func (b *archiveBackend) WindowView(ctx context.Context, key string) (WindowView, error) {
	if err := ctx.Err(); err != nil {
		return WindowView{}, err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.viewLocked(key, nil, false)
}

// AppendModelMessage is the checked model append: the producer chooses the
// membership and supplies the trusted source and, for a tool result, the exact
// address of the assistant record that issued the call. It returns the new slot
// and the bounded view after the append — no lifetime snapshot, no guessed
// identity.
func (b *archiveBackend) AppendModelMessage(ctx context.Context, key string, in ModelAppend) (ModelSlot, WindowView, error) {
	if err := ctx.Err(); err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.appendModelAndViewLocked(key, in, nil)
}

func (b *archiveBackend) appendModelAndViewLocked(key string, in ModelAppend, batch *chatSaveBatch) (ModelSlot, WindowView, error) {
	slot, err := b.appendModelLocked(key, in, batch)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	view, err := b.viewLocked(key, batch, false)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	return slot, view, nil
}

// PlaceSavedInput places a saved, chat-only input into model order exactly once
// by appending a body-free model_ref at the consumption fence (Decision B). The
// placement takes its own ordinal. A second placement of the same source returns
// ErrAlreadyConsumed. The caller applies the existing consumption/Stop fence.
func (b *archiveBackend) PlaceSavedInput(ctx context.Context, key string, source ArchiveAddress) (ModelSlot, WindowView, error) {
	return b.placeSavedInput(ctx, key, source, -1)
}

// placeSavedInput is PlaceSavedInput with an optional bounded once-only check:
// fromOrdinal >= 0 is the model-slot count when the source was saved, so an
// earlier placement can only sit in rows [fromOrdinal, count). A negative
// value keeps the lifetime scan for a source the saved-input directory does
// not track.
func (b *archiveBackend) placeSavedInput(ctx context.Context, key string, source ArchiveAddress, fromOrdinal int) (ModelSlot, WindowView, error) {
	if err := ctx.Err(); err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.placeSavedInputLocked(key, source, fromOrdinal, nil)
}

func (b *archiveBackend) placeSavedInputLocked(key string, source ArchiveAddress, fromOrdinal int, batch *chatSaveBatch) (ModelSlot, WindowView, error) {
	store, err := b.store(key)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	// Consumption survives window eviction and process restart. Read the
	// archive's body-free references rather than treating the active window
	// as the lifetime consumed set (PW-D16). No second index/store is needed.
	alreadyPlaced, err := savedSourceAlreadyPlaced(store, source, fromOrdinal)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	if alreadyPlaced {
		return ModelSlot{}, WindowView{}, ErrAlreadyConsumed
	}
	src, err := store.ReadAt(source)
	if err != nil {
		return ModelSlot{}, WindowView{}, fmt.Errorf("model placement: resolve source: %w", err)
	}
	if src.ModelMessage == nil || src.Type == EntryTypeModelRef {
		return ModelSlot{}, WindowView{}, fmt.Errorf("model placement: source %s is not a payload record", source.EntryID)
	}
	if src.ViewMembership != ViewMembershipChat {
		return ModelSlot{}, WindowView{}, fmt.Errorf(
			"model placement: source %s is %q membership and already holds its own model slot", source.EntryID, src.ViewMembership)
	}
	rec, err := newModelRefRecord(store, source, src)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	addr, row, err := b.appendWindowRecord(store, rec, batch)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	meta.Count = row.Ordinal + 1
	if saveErr := b.stageMetaLocked(store, meta, batch); saveErr != nil {
		return ModelSlot{}, WindowView{}, saveErr
	}
	msg, err := DecodeModelPayload(*src.ModelMessage)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	view, err := b.viewLocked(key, batch, false)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	return ModelSlot{Ordinal: row.Ordinal, Addr: addr, Message: msg, TS: row.TS, UserTurn: row.UserTurn}, view, nil
}

// ReadModelSlots streams the slots with ordinals in [from, to] through the
// ordinal index: the work is the width of the range, never the lifetime. fn
// receives the slot and the LITERAL stored model_message JSON. A slot whose
// record cannot be resolved is an error, never a silently short range.
func (b *archiveBackend) ReadModelSlots(ctx context.Context, key string, from, to int, fn func(ModelSlot, []byte) error) error {
	if from < 0 || to < from {
		return fmt.Errorf("archive_backend: archive_range must have 0 <= from <= to, got [%d,%d]", from, to)
	}
	store, err := b.store(key)
	if err != nil {
		return err
	}
	gate := b.chatGate(key)
	gate.Lock()
	cut, err := pinModelRows(store, from, to)
	gate.Unlock()
	if err != nil {
		return err
	}
	return cut.read(ctx, fn)
}

// --- extra store surface used by UnifiedStore ---

// scanChunk is how many index rows ScanArchive reads at a time.
const scanChunk = 128

// ScanArchive streams model slots to fn by ordinal, stopping on false. It is an
// explicit recall read: it walks the index in chunks and loads one slot at a
// time, never materializing the archive.
func (b *archiveBackend) ScanArchive(ctx context.Context, key string, fn func(idx int, msg memory.ArchivedMessage) bool) error {
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	store, err := b.store(key)
	if err != nil {
		return err
	}
	n, err := store.OrdinalCount()
	if err != nil {
		return err
	}
	for from := 0; from < n; from += scanChunk {
		rows, err := store.readOrdinalRows(from, min(n, from+scanChunk))
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			slot, _, err := loadSlot(store, row)
			if err != nil {
				return err
			}
			if !fn(slot.Ordinal, memory.ArchivedMessage{Message: slot.Message, TS: slot.TS}) {
				return nil
			}
		}
	}
	return nil
}

// ScanArchiveRange yields the LITERAL stored JSON bytes of each selected
// ordinal's private model_message (spec raw-range amendment), never the whole
// envelope, so source/route/mark fields never leak into recall output.
func (b *archiveBackend) ScanArchiveRange(ctx context.Context, key string, from, to int, fn func(int, []byte, memory.ArchivedMessage) error) error {
	return b.ReadModelSlots(ctx, key, from, to, func(slot ModelSlot, raw []byte) error {
		return fn(slot.Ordinal, raw, memory.ArchivedMessage{Message: slot.Message, TS: slot.TS})
	})
}

// ScanEvictedArchive streams the evicted prefix (ordinals below Skip).
func (b *archiveBackend) ScanEvictedArchive(ctx context.Context, key string, fn func(int, []byte, memory.ArchivedMessage) error) (int, error) {
	store, err := b.store(key)
	if err != nil {
		return 0, err
	}
	gate := b.chatGate(key)
	gate.Lock()
	meta, err := b.loadMetaLocked(key)
	if err != nil || meta.Skip == 0 {
		gate.Unlock()
		return 0, err
	}
	cut, err := pinModelRows(store, 0, meta.Skip-1)
	gate.Unlock()
	if err != nil {
		return meta.Skip, err
	}
	return meta.Skip, cut.read(ctx, func(slot ModelSlot, raw []byte) error {
		return fn(slot.Ordinal, raw, memory.ArchivedMessage{Message: slot.Message, TS: slot.TS})
	})
}

// appendMessage appends one legacy SessionWriter message: the role-derived
// membership and source it has always had, and, for a tool result, the issuing
// assistant found among the window's rows. The explicit AppendModelMessage seam
// is the replacement; this stays until every producer has moved to it.
func (b *archiveBackend) appendMessage(key string, msg providers.Message) error {
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	_, err := b.appendLegacyLocked(key, msg, nil)
	return err
}

func (b *archiveBackend) appendLegacyLocked(key string, msg providers.Message, batch *chatSaveBatch) (ModelSlot, error) {
	in := ModelAppend{
		Message:        msg,
		ViewMembership: ViewMembershipModel,
		Source:         EntrySource{Kind: sourceKindForRole(msg.Role)},
	}
	if msg.Role == "tool" {
		issuer, err := b.issuerAddrLocked(key, msg.ToolCallID)
		if err != nil {
			return ModelSlot{}, err
		}
		in.ToolResultFor = &issuer
	}
	return b.appendModelLocked(key, in, batch)
}

// issuerAddrLocked finds the assistant record that issued callID among the
// window's rows, newest first (providers reuse ids such as call_0 every turn, so
// the most recent issuer is the producer of a result that follows its call).
func (b *archiveBackend) issuerAddrLocked(key, callID string) (ArchiveAddress, error) {
	store, err := b.store(key)
	if err != nil {
		return ArchiveAddress{}, err
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		return ArchiveAddress{}, err
	}
	n, err := store.OrdinalCount()
	if err != nil {
		return ArchiveAddress{}, err
	}
	rows, err := store.readOrdinalRows(clampSkip(meta.Skip, n), n)
	if err != nil {
		return ArchiveAddress{}, err
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role != "assistant" {
			continue
		}
		for _, id := range rows[i].CallIDs {
			if id == callID {
				return rows[i].content(), nil
			}
		}
	}
	return ArchiveAddress{}, fmt.Errorf("archive_backend: tool result %q has no issuing assistant in the window", callID)
}

// appendModelLocked appends one checked model message and publishes its ordinal.
// the chat gate must be held.
func (b *archiveBackend) appendModelLocked(key string, in ModelAppend, batch *chatSaveBatch) (ModelSlot, error) {
	if err := in.validate(); err != nil {
		return ModelSlot{}, err
	}
	store, err := b.store(key)
	if err != nil {
		return ModelSlot{}, err
	}
	rec, err := newPayloadRecord(store, in)
	if err != nil {
		return ModelSlot{}, err
	}
	addr, row, err := b.appendWindowRecord(store, rec, batch)
	if err != nil {
		return ModelSlot{}, err
	}
	if row == nil {
		return ModelSlot{}, fmt.Errorf("archive_backend: record %s took no model slot", rec.ID)
	}
	meta, err := b.loadMetaLocked(key)
	if err != nil {
		return ModelSlot{}, err
	}
	meta.Count = row.Ordinal + 1
	if err := b.stageMetaImageLocked(store, meta, batch); err != nil {
		b.kept.drop(store)
		return ModelSlot{}, err
	}
	slot := ModelSlot{Ordinal: row.Ordinal, Addr: addr, Message: in.Message, TS: row.TS, UserTurn: row.UserTurn, SkillPart: rec.SkillPart}
	if batch != nil {
		if growErr := b.growKeptWindow(store, slot, rec, batch.archiveBytes); growErr != nil {
			return ModelSlot{}, growErr
		}
	}
	return slot, nil
}

// viewLocked builds the bounded WindowView. the chat gate must be held.
func (b *archiveBackend) viewLocked(key string, batch *chatSaveBatch, requireIdentityForReadRepair bool) (WindowView, error) {
	store, err := b.store(key)
	if err != nil {
		return WindowView{}, err
	}
	image, refused := store.windowSave.snapshot()
	meta, err := selectWindowMeta(store, image, refused)
	if err != nil {
		return WindowView{}, err
	}
	var charge *windowCharge
	var epoch uint64
	if batch != nil && !refused.active {
		kept, token, found := b.kept.get(store)
		if found && windowStateEqual(meta, kept.view.State) && slices.Equal(meta.Retracted, kept.view.Excluded) {
			// Reuse the archive lines, not a stale copy of the notice that a
			// reversible clear must be able to restore after a failed divider.
			view := cloneKeptView(kept.view)
			view.ExpiryNote = meta.ExpiryNote
			return view, nil
		}
		epoch = token
		charge = &windowCharge{}
	}
	n, readRows, err := store.windowRows(refused)
	if err != nil {
		return WindowView{}, err
	}
	repairCount := !refused.active && meta.Count != n
	meta.Count = n
	if meta.Skip < 0 || meta.Skip > n {
		return WindowView{}, errors.New("archive_backend: invalid context window cursor")
	}
	state := memory.WindowState{Skip: meta.Skip, Count: meta.Count, ClearFloor: meta.ClearFloor, AnchorLine: cloneIntPtr(meta.AnchorLine),
		Projection: projectionFromMeta(meta)}
	if anchorErr := validateWindowAnchor(readRows, state); anchorErr != nil {
		return WindowView{}, anchorErr
	}
	// Rows from Skip-1 (for the prior user-turn count) to the end.
	first := meta.Skip
	if first > 0 {
		first--
	}
	rows, err := readRows(first, n)
	if err != nil {
		return WindowView{}, err
	}
	view := WindowView{State: state, ExpiryNote: meta.ExpiryNote, Excluded: append([]memory.ArchiveSpan(nil), meta.Retracted...)}
	if meta.Skip > 0 {
		view.PriorUserTurns = rows[0].UserTurn
		rows = rows[1:]
	}
	view.turnsAfter = make([]int, 0, len(rows))
	for _, row := range rows {
		view.turnsAfter = append(view.turnsAfter, row.UserTurn)
		if retractedOrdinal(meta.Retracted, row.Ordinal) {
			continue
		}
		slot, _, err := loadChargedSlot(store, row, charge)
		if err != nil {
			return WindowView{}, err
		}
		view.Live = append(view.Live, slot)
	}
	if meta.Skip > 0 {
		lead, err := b.leadLocked(store, meta.Skip, charge, readRows)
		if err != nil {
			return WindowView{}, err
		}
		view.Lead = lead
	}
	if a := meta.AnchorLine; a != nil && !retractedOrdinal(meta.Retracted, *a) {
		arows, err := readRows(*a, *a+1)
		if err != nil {
			return WindowView{}, err
		}
		slot, _, err := loadChargedSlot(store, arows[0], charge)
		if err != nil {
			return WindowView{}, err
		}
		view.Anchor = &slot
	}
	if repairCount && requireIdentityForReadRepair {
		if _, identityErr := u5ReadIdentityFile(store.dir()); identityErr != nil {
			// The view already has the correct count. Do not write a sidecar
			// without readable identity.
			slog.Warn("archive: skipped persisting the window count because session identity could not be read",
				"session_id", store.sessionID, "error", identityErr)
			repairCount = false
		}
	}
	if repairCount {
		if err := b.repairWindowCount(key, store, meta, batch); err != nil {
			return WindowView{}, err
		}
	}
	if charge != nil && charge.bytes <= keptWindowChatLimit {
		if _, refusedNow := store.windowSave.snapshot(); !refusedNow.active {
			b.kept.keep(store, epoch, keptWindow{view: cloneKeptView(view), bytes: charge.bytes})
		}
	}
	return view, nil
}

func (b *archiveBackend) repairWindowCount(key string, store *ArchiveDayStore, meta archiveBackendMeta, batch *chatSaveBatch) error {
	// Confirm the replacement before publishing it. Neither the cursor nor
	// protected exclusions and projections are inferred from the row count.
	if batch == nil {
		return b.writeMetaLocked(key, meta, fileutil.WriteFileAtomicSyncDir)
	}
	return b.stageMetaImageLocked(store, meta, batch)
}

// leadLocked reads the evicted tail an open tool group still owns: the slots
// directly before skip, back to and including the nearest user or assistant slot
// (at most leadLimit). The walk uses index rows only; only the slots it keeps are
// loaded.
func (b *archiveBackend) leadLocked(store *ArchiveDayStore, skip int, charge *windowCharge, readRows windowRowReader) ([]ModelSlot, error) {
	lo := max(0, skip-leadLimit)
	rows, err := readRows(lo, skip)
	if err != nil {
		return nil, err
	}
	start := 0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role == "user" || rows[i].Role == "assistant" {
			start = i
			break
		}
	}
	rows = rows[start:]
	out := make([]ModelSlot, 0, len(rows))
	present := make(map[string]bool)
	for _, row := range rows {
		// Lead rows are context before the window; one whose partition was expired
		// by retention is gone for good and is left out rather than failing the read.
		ok, err := store.rowResolvable(row, present)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		slot, _, err := loadChargedSlot(store, row, charge)
		if err != nil {
			return nil, err
		}
		out = append(out, slot)
	}
	return out, nil
}

// payloadLines enumerates this session's model slots as content lines, in
// ordinal order. It is an explicit full read (recall, tests, the dense snapshot).
func (b *archiveBackend) payloadLines(key string) ([]payloadLine, error) {
	gate := b.chatGate(key)
	gate.Lock()
	defer gate.Unlock()
	return b.payloadLinesLocked(key)
}

func (b *archiveBackend) payloadLinesLocked(key string) ([]payloadLine, error) {
	store, err := b.store(key)
	if err != nil {
		return nil, err
	}
	n, err := store.OrdinalCount()
	if err != nil {
		return nil, err
	}
	rows, err := store.readOrdinalRows(0, n)
	if err != nil {
		return nil, err
	}
	out := make([]payloadLine, 0, len(rows))
	for _, row := range rows {
		raw, rec, err := store.ReadAtRaw(row.content())
		if err != nil {
			return nil, err
		}
		out = append(out, payloadLine{addr: row.content(), rec: rec, rawModel: literalModelMessage(raw)})
	}
	return out, nil
}

// loadSlot reads one slot's record (following a model_ref to its source) and
// decodes its message. raw is the literal stored model_message JSON.
func loadSlot(store *ArchiveDayStore, row ordinalRow) (ModelSlot, []byte, error) {
	slot, raw, err := loadChargedSlot(store, row, nil)
	if err != nil {
		return ModelSlot{}, nil, err
	}
	return slot, literalModelMessage(raw), nil
}

func loadChargedSlot(store *ArchiveDayStore, row ordinalRow, charge *windowCharge) (ModelSlot, []byte, error) {
	raw, rec, err := store.ReadAtRaw(row.content())
	if err != nil {
		return ModelSlot{}, nil, fmt.Errorf("window: read model slot %d: %w", row.Ordinal, err)
	}
	slot, err := decodeModelSlot(row, rec)
	if err != nil {
		return ModelSlot{}, nil, err
	}
	charge.add(row.content(), len(raw))
	return slot, raw, nil
}

func decodeModelSlot(row ordinalRow, rec ArchiveRecord) (ModelSlot, error) {
	if rec.ModelMessage == nil {
		return ModelSlot{}, fmt.Errorf("window: model slot %d resolves no payload", row.Ordinal)
	}
	msg, err := DecodeModelPayload(*rec.ModelMessage)
	if err != nil {
		return ModelSlot{}, fmt.Errorf("window: decode model slot %d: %w", row.Ordinal, err)
	}
	return ModelSlot{Ordinal: row.Ordinal, Addr: row.Slot, Message: msg, TS: row.TS, UserTurn: row.UserTurn,
		Origin: rec.ModelOrigin, SkillPart: rec.SkillPart}, nil
}

func clampSkip(skip, n int) int {
	if skip < 0 {
		return 0
	}
	if skip > n {
		return n
	}
	return skip
}

func retractedOrdinal(spans []memory.ArchiveSpan, ordinal int) bool {
	for _, s := range spans {
		if ordinal >= s.Start && ordinal < s.End {
			return true
		}
	}
	return false
}

// loadMetaLocked reads the backend meta, defaulting to a fresh zero state.
func (b *archiveBackend) loadMetaLocked(key string) (archiveBackendMeta, error) {
	store, err := b.store(key)
	if err != nil {
		return archiveBackendMeta{}, err
	}
	image, refused := store.windowSave.snapshot()
	return selectWindowMeta(store, image, refused)
}

func selectWindowMeta(store *ArchiveDayStore, image *stagedWindowImage, refused refusedWindow) (archiveBackendMeta, error) {
	if refused.previous != nil {
		return *refused.previous, nil
	}
	if image != nil {
		return image.meta, nil
	}
	return readWindowMeta(store)
}

func readWindowMeta(store *ArchiveDayStore) (archiveBackendMeta, error) {
	data, err := os.ReadFile(filepath.Join(store.dir(), archiveBackendMetaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return archiveBackendMeta{}, nil
	}
	if err != nil {
		return archiveBackendMeta{}, fmt.Errorf("archive_backend: read meta: %w", err)
	}
	var m archiveBackendMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return archiveBackendMeta{}, fmt.Errorf("archive_backend: decode meta: %w", err)
	}
	return m, nil
}

func (b *archiveBackend) appendWindowRecord(store *ArchiveDayStore, rec ArchiveRecord, batch *chatSaveBatch) (ArchiveAddress, *ordinalRow, error) {
	if batch == nil {
		return store.AppendIndexed(rec)
	}
	return store.appendIndexed(rec, batch)
}

func (b *archiveBackend) stageMetaLocked(store *ArchiveDayStore, m archiveBackendMeta, batch *chatSaveBatch) error {
	b.kept.drop(store)
	return b.stageMetaImageLocked(store, m, batch)
}

func (b *archiveBackend) stageMetaImageLocked(store *ArchiveDayStore, m archiveBackendMeta, batch *chatSaveBatch) error {
	if batch == nil {
		return b.saveMetaLocked(store.sessionID, m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	batch.image = &stagedWindowImage{meta: m, data: data}
	store.windowSave.stage(batch.image)
	return nil
}

func (b *archiveBackend) saveMetaLocked(key string, m archiveBackendMeta) error {
	return b.writeMetaLocked(key, m, fileutil.WriteFileAtomic)
}

func (b *archiveBackend) writeMetaLocked(key string, m archiveBackendMeta, write func(string, []byte, os.FileMode) error) error {
	store, err := b.store(key)
	if err != nil {
		return err
	}
	dir := store.dir()
	if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
		return fmt.Errorf("archive_backend: create dir: %w", mkErr)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("archive_backend: encode meta: %w", err)
	}
	if err := write(filepath.Join(dir, archiveBackendMetaFile), data, 0o600); err != nil {
		return fmt.Errorf("archive_backend: write meta: %w", err)
	}
	store.windowSave.stage(nil)
	return nil
}

// newPayloadRecord builds one model message as a validated payload envelope from
// a checked append. For a role "tool" message it resolves the producing assistant
// record from the producer-supplied address (one bounded read) and refuses an
// issuer that does not declare the call — an unprovable result is never stored.
func newPayloadRecord(store *ArchiveDayStore, in ModelAppend) (ArchiveRecord, error) {
	mp, err := EncodeModelPayload(in.Message)
	if err != nil {
		return ArchiveRecord{}, err
	}
	id, err := newArchivePayloadID()
	if err != nil {
		return ArchiveRecord{}, err
	}
	src := in.Source
	rec := ArchiveRecord{
		TranscriptEntry: TranscriptEntry{
			ID: id, ViewMembership: in.ViewMembership,
			Timestamp: time.Now().UTC(),
			AgentID:   in.AgentID,
		},
		ModelMessage: &mp,
		Source:       &src,
		SkillPart:    in.SkillPart,
	}
	// The payload lives only in model_message. A record the chat view also shows
	// (membership both) carries the chat-visible fields as well; a model-only
	// record must not, or the chat projection would double-render it.
	if in.ViewMembership == ViewMembershipBoth {
		rec.Role, rec.Content = in.Message.Role, in.Message.Content
	}
	if in.Message.Role == "tool" {
		issuer, err := store.ReadAt(*in.ToolResultFor)
		if err != nil {
			return ArchiveRecord{}, fmt.Errorf("archive_backend: tool result %q: resolve issuing assistant: %w", in.Message.ToolCallID, err)
		}
		if issuer.ModelMessage == nil || issuer.ModelMessage.Role != "assistant" || !payloadDeclaresCall(*issuer.ModelMessage, in.Message.ToolCallID) {
			return ArchiveRecord{}, fmt.Errorf("archive_backend: record %s does not declare tool call %q", in.ToolResultFor.EntryID, in.Message.ToolCallID)
		}
		rec.ToolResultFor = &ToolResultFor{AssistantEntryID: issuer.ID, ToolCallID: in.Message.ToolCallID}
	}
	return rec, nil
}

func payloadDeclaresCall(mp ModelPayload, callID string) bool {
	for _, tc := range mp.ToolCalls {
		if tc.ID == callID {
			return true
		}
	}
	return false
}

// newModelRefRecord builds the body-free model_ref placement of a saved source.
func newModelRefRecord(store *ArchiveDayStore, source ArchiveAddress, src ArchiveRecord) (ArchiveRecord, error) {
	effectID, err := newModelRefID()
	if err != nil {
		return ArchiveRecord{}, err
	}
	return ArchiveRecord{
		TranscriptEntry: TranscriptEntry{
			ID:             effectID,
			Type:           EntryTypeModelRef,
			ViewMembership: ViewMembershipModel,
			Timestamp:      store.now().UTC(),
			AgentID:        src.AgentID,
		},
		ModelRef: &ModelRef{EntryID: source.EntryID, PartitionKey: source.PartitionKey, ByteOffset: source.ByteOffset},
	}, nil
}

func newArchivePayloadID() (string, error) {
	id, err := ulid.New(ulid.Timestamp(time.Now()), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("archive_backend: generate payload id: %w", err)
	}
	return "msg_" + id.String(), nil
}

// sourceKindForRole mints the transitional provenance kind from the role only;
// the admission-time trusted source is wired by the caller-migration slice.
func sourceKindForRole(role string) string {
	switch role {
	case "user":
		return "user"
	case "assistant":
		return "agent"
	case "system":
		return "system"
	case "tool":
		return "tool"
	default:
		return "anonymous"
	}
}

// literalModelMessage extracts the LITERAL stored JSON bytes of a payload's
// private model_message from the record's own raw line, so raw-range recall
// quotes it exactly as saved (spec Decision C raw-range amendment: "extracted
// from the retained record without rewriting it"). It never re-marshals the
// record, and it returns the WHOLE envelope's private sibling fields nowhere —
// only the model_message value is returned.
func literalModelMessage(rawLine []byte) []byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rawLine, &fields); err != nil {
		return nil
	}
	raw, ok := fields["model_message"]
	if !ok {
		return nil
	}
	return raw
}

// archivedMessage decodes one content line into the interface's ArchivedMessage.
func archivedMessage(l payloadLine) (memory.ArchivedMessage, error) {
	if l.rec.ModelMessage == nil {
		return memory.ArchivedMessage{}, fmt.Errorf("archive_backend: line %s carries no model payload", l.addr.EntryID)
	}
	msg, err := DecodeModelPayload(*l.rec.ModelMessage)
	if err != nil {
		return memory.ArchivedMessage{}, err
	}
	var ts int64
	if !l.rec.Timestamp.IsZero() {
		ts = l.rec.Timestamp.Unix()
	}
	return memory.ArchivedMessage{Message: msg, TS: ts}, nil
}

// validateWindowAnchor mirrors the JSONL anchor rule over the ordinal index: the
// anchor must lie before Skip and name a user message.
func validateWindowAnchor(readRows windowRowReader, state memory.WindowState) error {
	if state.AnchorLine == nil {
		return nil
	}
	a := *state.AnchorLine
	if a < 0 || a >= state.Skip || a >= state.Count {
		return errors.New("archive_backend: invalid checkpoint user anchor")
	}
	rows, err := readRows(a, a+1)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Role != "user" {
		return errors.New("archive_backend: invalid checkpoint user anchor")
	}
	return nil
}

// windowStateEqual compares a persisted meta to a WindowState (cursor + anchor +
// projection), the compare half of the commit CAS.
func windowStateEqual(meta archiveBackendMeta, state memory.WindowState) bool {
	if meta.Skip != state.Skip || meta.Count != state.Count || meta.ClearFloor != state.ClearFloor {
		return false
	}
	if !intPtrEqual(meta.AnchorLine, state.AnchorLine) {
		return false
	}
	return projectionEqual(projectionFromMeta(meta), state.Projection)
}

// projectionFromMeta rebuilds the in-memory projection view.
func projectionFromMeta(meta archiveBackendMeta) memory.ProjectionMeta {
	pm := memory.ProjectionMeta{
		Entries:        make(memory.ProjectionSet),
		SourceRunes:    make(map[memory.ProjectionKey]int),
		TranscriptAddr: make(map[memory.ProjectionKey]memory.RecordAddress),
	}
	for _, row := range meta.Projection {
		pk := memory.ProjectionKey{ToolCallID: row.ToolCallID, ArchiveLine: row.ArchiveLine}
		if row.State != "" {
			pm.Entries[pk] = row.State
		}
		if row.SourceRunes != nil && *row.SourceRunes >= 0 {
			pm.SourceRunes[pk] = *row.SourceRunes
		}
		if row.TranscriptAddr != nil {
			pm.TranscriptAddr[pk] = *row.TranscriptAddr
		}
	}
	return pm
}

// metaFromProjection flattens the in-memory projection view for persistence.
func metaFromProjection(pm memory.ProjectionMeta) []archiveProjectionRow {
	srcByKey := make(map[memory.ProjectionKey]int, len(pm.SourceRunes))
	for k, v := range pm.SourceRunes {
		srcByKey[k] = v
	}
	tlByKey := make(map[memory.ProjectionKey]memory.RecordAddress, len(pm.TranscriptAddr))
	for k, v := range pm.TranscriptAddr {
		tlByKey[k] = v
	}
	keys := make(map[memory.ProjectionKey]struct{}, len(pm.Entries))
	for k := range pm.Entries {
		keys[k] = struct{}{}
	}
	for k := range srcByKey {
		keys[k] = struct{}{}
	}
	for k := range tlByKey {
		keys[k] = struct{}{}
	}
	rows := make([]archiveProjectionRow, 0, len(keys))
	for k := range keys {
		row := archiveProjectionRow{ToolCallID: k.ToolCallID, ArchiveLine: k.ArchiveLine, State: pm.Entries[k]}
		if v, ok := srcByKey[k]; ok {
			vv := v
			row.SourceRunes = &vv
		}
		if v, ok := tlByKey[k]; ok {
			vv := v
			row.TranscriptAddr = &vv
		}
		rows = append(rows, row)
	}
	sortRows(rows)
	return rows
}

func projectionEqual(a, b memory.ProjectionMeta) bool {
	if len(a.Entries) != len(b.Entries) ||
		len(a.SourceRunes) != len(b.SourceRunes) || len(a.TranscriptAddr) != len(b.TranscriptAddr) {
		return false
	}
	for k, v := range a.Entries {
		if b.Entries[k] != v {
			return false
		}
	}
	for k, v := range a.SourceRunes {
		if b.SourceRunes[k] != v {
			return false
		}
	}
	for k, v := range a.TranscriptAddr {
		if b.TranscriptAddr[k] != v {
			return false
		}
	}
	return true
}

func validateArchiveProjection(pk memory.ProjectionKey, state memory.ProjectionState) error {
	if pk.ToolCallID == "" {
		return errors.New("archive_backend: projection: empty tool_call_id")
	}
	if pk.ArchiveLine < 0 {
		return fmt.Errorf("archive_backend: projection: negative archive_line %d", pk.ArchiveLine)
	}
	switch state {
	case memory.ProjectionCapped, memory.ProjectionCappedFailure, memory.ProjectionEmptied:
		return nil
	default:
		return fmt.Errorf("archive_backend: projection: unknown state %q", state)
	}
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// archiveRetractSpan adds the half-open span [start,end) to the retained-but-
// excluded set, coalescing abutting/overlapping spans. It mirrors
// pkg/memory/window.go::retractSpan (which is unexported) so the same FR-006
// rollback effect is expressed in this package's own words.
func archiveRetractSpan(spans []memory.ArchiveSpan, start, end int) []memory.ArchiveSpan {
	if end <= start {
		return spans
	}
	if start < 0 {
		start = 0
	}
	out := append([]memory.ArchiveSpan(nil), spans...)
	out = append(out, memory.ArchiveSpan{Start: start, End: end})
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	merged := out[:0]
	for _, s := range out {
		if len(merged) > 0 && s.Start <= merged[len(merged)-1].End {
			if s.End > merged[len(merged)-1].End {
				merged[len(merged)-1].End = s.End
			}
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

// sortRows orders projection rows deterministically by (archive_line, tool_call_id).
func sortRows(rows []archiveProjectionRow) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ArchiveLine != rows[j].ArchiveLine {
			return rows[i].ArchiveLine < rows[j].ArchiveLine
		}
		return rows[i].ToolCallID < rows[j].ToolCallID
	})
}

// savedSourceAlreadyPlaced reports whether a model_ref for source exists. With
// fromOrdinal >= 0 only the ordinal rows written since the save are read.
func savedSourceAlreadyPlaced(store *ArchiveDayStore, source ArchiveAddress, fromOrdinal int) (bool, error) {
	if fromOrdinal >= 0 {
		count, err := store.OrdinalCount()
		if err != nil {
			return false, err
		}
		if fromOrdinal > count {
			fromOrdinal = count
		}
		rows, err := store.readOrdinalRows(fromOrdinal, count)
		if err != nil {
			return false, err
		}
		for _, row := range rows {
			if row.Source != nil && *row.Source == source {
				return true, nil
			}
		}
		return false, nil
	}
	alreadyPlaced := false
	err := store.ScanAll(func(_ ArchiveAddress, rec ArchiveRecord) bool {
		if rec.ModelRef != nil && rec.ModelRef.EntryID == source.EntryID &&
			rec.ModelRef.PartitionKey == source.PartitionKey && rec.ModelRef.ByteOffset == source.ByteOffset {
			alreadyPlaced = true
			return false
		}
		return true
	})
	return alreadyPlaced, err
}
