// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_hub_projection.go: the active-turn projection (#823 BE-DESIGN.md §4.4).
//
// A snapshot catch-up rebuilds a session from its persisted transcript, read
// AFTER the connection was bound to the hub. What the transcript cannot hold
// yet is everything published but not persisted: the answer text streaming
// right now or a tool call still running. The
// projection keeps exactly that, updated inside the hub's publish critical
// section, so "what the snapshot shows" plus "what arrives live after the
// bind" is always the whole session with no gap. Items the transcript read
// already covers are filtered out by id when the snapshot is sent, so nothing
// is shown twice.
package gateway

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// hubFrameKind classifies a published frame for the projection. Frames of
// kind hubKindOther do not touch it.
type hubFrameKind uint8

const (
	hubKindOther hubFrameKind = iota
	hubKindToken
	hubKindDone
	hubKindToolStart
	hubKindToolResult
	hubKindItem // media, turn-level error: shown until the turn's done
)

// hubFrameMeta is what publish needs to know about a frame to keep the
// projection current, without re-parsing the frame's JSON.
type hubFrameMeta struct {
	kind hubFrameKind
	// key: tool call id (tool kinds) or a unique item key (hubKindItem).
	key string
	// token only.
	turnID    string
	messageID string
	agentID   string
	content   string
	// savedOnly marks a durable-only item (#2017): the transcript already
	// holds what it shows — a saved Retry's settled record — so it is not
	// unfinished turn state.
	savedOnly bool
}

// Projection bounds (BE-DESIGN.md §3.1).
const (
	hubProjectionMaxBytes = 2 << 20 // 2 MiB of retained active-turn state
	// hubProjectionTokenChunk bounds one snapshot token frame's content:
	// TokenFrame.content has maxLength 65536 in the contract.
	hubProjectionTokenChunk = 64 * 1024
)

// projItem is one still-unfinished thing a snapshot must reproduce.
type projItem struct {
	kind hubFrameKind // hubKindToken, hubKindToolStart (a tool call), hubKindItem
	key  string
	id   string // tool call id (what the replay's emitted set holds)

	// Token items: the message text so far.
	turnID    string
	messageID string
	agentID   string
	text      []byte

	// Tool / item frames, unsequenced, in the order they must be sent.
	start []byte
	end   []byte

	// namedCopy: a provider notice item holding a helper's top-chat copy
	// (#1537), kept across this chat's own done.
	namedCopy bool

	// savedOnly: a durable-only item (#2017) — a saved Retry's preview
	// group. The transcript's settled record covers it, so the projected
	// copy serves only clients already bound (B06/B07); it is not an
	// unfinished turn and never pins the hub against idle eviction.
	savedOnly bool
}

// runningTool reports a tool call whose result has not been published yet.
func (it *projItem) runningTool() bool {
	return it.kind == hubKindToolStart && len(it.start) > 0 && len(it.end) == 0
}

// activeTurnProjection is guarded by sessionHub.mu.
type activeTurnProjection struct {
	order []string
	items map[string]*projItem
	bytes int
	// truncated: items were evicted this turn to stay within budget (the
	// warning is logged once per turn).
	truncated bool
}

// projSnapshotItem is a copied-out projection item, safe to read after
// sessionHub.mu is released.
type projSnapshotItem struct {
	kind      hubFrameKind
	key       string
	id        string
	turnID    string
	messageID string
	agentID   string
	text      string
	start     []byte
	end       []byte
}

// active reports whether any turn is still unfinished — the gate that keeps
// an idle-eviction sweep from dropping a hub mid-turn (§3.2). A savedOnly
// item (#2017 — a saved Retry's group) never counts: its settled record is
// durable in the transcript, so after a saved Retry an idle chat's hub
// stays evictable until the chat's next real turn.
//
// Sub-agent spans are deliberately NOT projection items (merge-review
// F2/F3): ADR-091 persists every subagent_start/subagent_end into the
// parent's transcript BEFORE publishing it (pkg/agent/steer_frames.go), and a
// snapshot's transcript replay re-emits the span from that entry
// (replay.go::dispatchPersistedSubagentStart), so a projected span was dead
// weight — and, with the orphan watchdog retired, a child that never ends
// would have kept its parent's hub alive forever. An evicted and recreated
// hub answers a stale cursor with a snapshot (retention_exceeded), which
// rebuilds open spans from the transcript.
func (p *activeTurnProjection) active() bool {
	for _, it := range p.items {
		if it != nil && !it.savedOnly {
			return true
		}
	}
	return false
}

func (p *activeTurnProjection) item(key, id string, kind hubFrameKind) *projItem {
	if p.items == nil {
		p.items = make(map[string]*projItem)
	}
	it := p.items[key]
	if it == nil {
		it = &projItem{kind: kind, key: key, id: id}
		p.items[key] = it
		p.order = append(p.order, key)
	}
	return it
}

// update applies one published frame (unsequenced bytes) to the projection.
// Caller holds sessionHub.mu.
func (p *activeTurnProjection) update(meta hubFrameMeta, frame []byte, sessionID string) {
	var touched string
	switch meta.kind {
	case hubKindToken:
		key := "msg:" + meta.messageID
		if meta.messageID == "" {
			key = "turn:" + meta.turnID
		}
		it := p.item(key, meta.messageID, hubKindToken)
		it.turnID, it.messageID = meta.turnID, meta.messageID
		if meta.agentID != "" {
			it.agentID = meta.agentID
		}
		it.text = append(it.text, meta.content...)
		p.bytes += len(meta.content)
		touched = key
	case hubKindToolStart:
		it := p.item("tool:"+meta.key, meta.key, hubKindToolStart)
		p.bytes += len(frame) - len(it.start)
		it.start = frame
		if meta.turnID != "" {
			it.turnID = meta.turnID
		}
		touched = "tool:" + meta.key
	case hubKindToolResult:
		it := p.item("tool:"+meta.key, meta.key, hubKindToolStart)
		p.bytes += len(frame) - len(it.end)
		it.end = frame
		touched = "tool:" + meta.key
	case hubKindItem:
		it := p.item("item:"+meta.key, meta.key, hubKindItem)
		p.bytes += len(frame) - len(it.start)
		it.start = frame
		if meta.turnID != "" {
			it.turnID = meta.turnID
		}
		// The newest publish for a key reclassifies it: a live turn's group
		// is turn state again even if a saved Retry had marked the key
		// durable-only (#2017).
		it.savedOnly = meta.savedOnly
		touched = "item:" + meta.key
		if isProviderNoticeKey(meta.key) {
			// #1537 FR-008: a turn's provider notices replay in the order
			// they were last published within that turn, so an older retry
			// superseded by a later recovered (or a silence clear followed
			// by a new retry) cannot come back as the final state. Across
			// turns each turn keeps the position of its first notice
			// (FR-009, Q11 A). Other item kinds keep their first-created
			// order.
			p.moveAfterTurnProviderNotices(touched, it.turnID)
			it.namedCopy = isNamedProviderCopy(frame)
		}
	case hubKindDone:
		// done(T) is published only after T's final answer was persisted
		// (persist-before-done, §4.3), and every earlier round and tool call
		// was persisted before it too, except for the ordinary Stop save
		// deadline (#2486): that failed done closes the live projection, not
		// the pending save. #1537 FR-008: a helper's named provider notice
		// copy is not part of this chat's own turn and is
		// never persisted; it stays until that helper turn ends.
		p.clearKeepingNamedProviderCopies()
		return
	default:
		return
	}
	if p.bytes > hubProjectionMaxBytes {
		evicted := p.evictOlder(touched)
		if evicted > 0 && !p.truncated {
			p.truncated = true
			logsafeWarn("ws: active-turn projection exceeded its budget — evicting its oldest items; a snapshot now "+
				"shows the transcript plus the newest in-progress items",
				"event", "hub_projection_truncated", "session_id", sessionID, "bytes", p.bytes, "evicted", evicted)
		}
	}
}

// evictOlder drops the oldest items, never the one just updated (keep),
// until the projection is back within hubProjectionMaxBytes or keep is the
// only item left. The item being written — typically the answer still
// streaming — therefore always stays whole (#823 review finding 4: the first
// version froze every message's text at the cap instead). An evicted item
// was published but not yet persisted, so a snapshot taken meanwhile no
// longer shows it; that is the budget's accepted cost, logged once per turn.
func (p *activeTurnProjection) evictOlder(keep string) int {
	evicted := 0
	for p.bytes > hubProjectionMaxBytes {
		// Oldest first. A tool call still running (start, no result yet) is
		// never evicted (final-review N6): its result would arrive later with
		// no call to attach to. Its start frame is small, so this cannot
		// defeat the cap by much.
		victim := -1
		for i, key := range p.order {
			if it := p.items[key]; key != keep && (it == nil || !it.runningTool()) {
				victim = i
				break
			}
		}
		if victim < 0 {
			break
		}
		key := p.order[victim]
		if it := p.items[key]; it != nil {
			p.bytes -= len(it.text) + len(it.start) + len(it.end)
		}
		delete(p.items, key)
		p.order = append(p.order[:victim], p.order[victim+1:]...)
		evicted++
	}
	return evicted
}

// forgetTurn drops everything turnID left in the projection — its streamed
// text, its tool calls, its media and errors. Used for a turn abandoned
// without a done (ADR-082 review CR4/F2, #823 review item 9), and at
// TurnEnd for a turn with no web streamer, which never publishes a done
// (merge-review F1, websocket_forward_hub.go's hubTurnEnd). For the
// abandoned turn nothing of it was persisted
// and no done will ever close it, so keeping it would show every later
// snapshot a message and tool cards that never finish, and would pin the
// hub against idle eviction forever.
func (p *activeTurnProjection) forgetTurn(turnID string) {
	if turnID == "" {
		return
	}
	keepOrder := p.order[:0]
	for _, key := range p.order {
		it := p.items[key]
		if it != nil && it.turnID == turnID {
			p.bytes -= len(it.text) + len(it.start) + len(it.end)
			delete(p.items, key)
			continue
		}
		keepOrder = append(keepOrder, key)
	}
	p.order = keepOrder
}

func (p *activeTurnProjection) clear() {
	p.order, p.items, p.bytes, p.truncated = nil, nil, 0, false
}

// Projection item key prefixes of the provider notice frames (#1537 limits
// the replay-order and done changes to exactly these two).
const (
	providerRetryItemPrefix  = "provider_retry:"
	providerStatusItemPrefix = "provider_status:"
)

func isProviderNoticeKey(key string) bool {
	return strings.HasPrefix(key, providerRetryItemPrefix) || strings.HasPrefix(key, providerStatusItemPrefix)
}

// namedCopyField is the generated frame's child_session_id key as encoded
// on the wire. Inside a JSON string value a quote is always escaped, so this
// byte sequence occurs only as the object key itself.
var namedCopyField = []byte(`"child_session_id":`) //nolint:gochecknoglobals // immutable lookup bytes

// isNamedProviderCopy reports whether a provider notice frame is a top-chat
// copy of a helper's notice (it carries child_session_id, #1537).
func isNamedProviderCopy(frame []byte) bool {
	return bytes.Contains(frame, namedCopyField)
}

// moveAfterTurnProviderNotices moves the provider notice item key to right
// after the last OTHER provider notice item of the same turn, so it never
// passes another turn's items. A turn's only provider notice stays where it
// is: a new one was just appended, an updated one keeps its first-notice
// position.
func (p *activeTurnProjection) moveAfterTurnProviderNotices(key, turnID string) {
	from, last := -1, -1
	for i, k := range p.order {
		if k == key {
			from = i
			continue
		}
		if it := p.items[k]; it != nil && it.kind == hubKindItem && it.turnID == turnID && isProviderNoticeKey(it.id) {
			last = i
		}
	}
	if from < 0 || last < 0 {
		return
	}
	order := append(p.order[:from:from], p.order[from+1:]...)
	at := last + 1
	if last > from {
		at = last // the removal shifted it down by one
	}
	p.order = append(order[:at:at], append([]string{key}, order[at:]...)...)
}

// clearKeepingNamedProviderCopies is clear for a done: it keeps only the
// named provider notice copies of helper turns, which leave with their own
// helper turn's end (hubTurnEnd → forgetTurn).
func (p *activeTurnProjection) clearKeepingNamedProviderCopies() {
	keep := p.order[:0]
	bytesKept := 0
	for _, key := range p.order {
		it := p.items[key]
		if it != nil && it.kind == hubKindItem && it.namedCopy && isProviderNoticeKey(it.id) {
			keep = append(keep, key)
			bytesKept += len(it.text) + len(it.start) + len(it.end)
			continue
		}
		delete(p.items, key)
	}
	if len(keep) == 0 {
		p.clear()
		return
	}
	p.order, p.bytes, p.truncated = keep, bytesKept, false
}

// snapshot copies the projection out for use after the hub lock is released.
func (p *activeTurnProjection) snapshot() []projSnapshotItem {
	out := make([]projSnapshotItem, 0, len(p.order))
	for _, key := range p.order {
		it := p.items[key]
		if it == nil {
			continue
		}
		out = append(out, projSnapshotItem{
			kind: it.kind, key: it.key, id: it.id, turnID: it.turnID, messageID: it.messageID,
			agentID: it.agentID, text: string(it.text), start: it.start, end: it.end,
		})
	}
	return out
}

// projectionFrames turns snapshot items the transcript replay did NOT
// already emit into the unsequenced frames a snapshot catch-up sends after
// the replay (BE-DESIGN.md §4.1 A6). emitted holds every message id, tool
// call id and span id the replay sent (spans are never projected, see
// activeTurnProjection.active).
func projectionFrames(sessionID string, items []projSnapshotItem, emitted map[string]bool) [][]byte {
	var out [][]byte
	for _, it := range items {
		switch it.kind {
		case hubKindToken:
			if it.messageID != "" && emitted[it.messageID] {
				continue
			}
			out = append(out, projectionTokenFrames(sessionID, it)...)
		case hubKindToolStart:
			// A result whose call is no longer in the projection is never
			// rebuilt on its own: the client would show it as an unmatched
			// tool result (final-review N6).
			if len(it.start) == 0 {
				continue
			}
			// Starts and results are covered separately (D4): history that
			// replayed only the start (the call was still pending at the cut)
			// does not hide the live projection's terminal result.
			if !emitted[it.id] {
				out = appendNonEmpty(out, it.start)
			}
			if !emitted[emittedResultKey(it.id)] {
				out = appendNonEmpty(out, it.end)
			}
		case hubKindItem:
			// A thumbnail group the replay already delivered from the saved
			// record is not sent again (B06: the copy arrived after the
			// replay and showed as a second group).
			if callID, ok := previewItemCallID(it.id); ok && emitted[emittedPreviewKey(callID)] {
				continue
			}
			out = appendNonEmpty(out, it.start)
		}
	}
	return out
}

// previewItemPrefix starts the projection item key of a preview_document
// thumbnail group (webchat_channel.go::sendPreviewGroup).
const previewItemPrefix = "media:preview:"

// previewItemKey is the projection item key of toolCallID's thumbnail group.
// One key per tool call: a later frame for the same group replaces the
// earlier one, as it does in the chat.
func previewItemKey(toolCallID string) string { return previewItemPrefix + toolCallID }

// previewItemCallID is the tool call id of a thumbnail-group item key.
func previewItemCallID(key string) (string, bool) {
	id, ok := strings.CutPrefix(key, previewItemPrefix)
	return id, ok && id != ""
}

func appendNonEmpty(out [][]byte, frames ...[]byte) [][]byte {
	for _, f := range frames {
		if len(f) > 0 {
			out = append(out, f)
		}
	}
	return out
}

// projectionTokenFrames renders one message's text so far as token frames of
// at most hubProjectionTokenChunk bytes each (split on a rune boundary): the
// first with replace:true (the client replaces whatever the bubble holds),
// the rest appended.
func projectionTokenFrames(sessionID string, it projSnapshotItem) [][]byte {
	if it.text == "" {
		return nil
	}
	var out [][]byte
	rest := it.text
	first := true
	for rest != "" {
		cut := len(rest)
		if cut > hubProjectionTokenChunk {
			cut = hubProjectionTokenChunk
			for cut > 0 && !utf8.RuneStart(rest[cut]) {
				cut--
			}
		}
		frame := generated.TokenFrame{
			Type:      string(generated.WsFrameTypeToken),
			SessionId: sessionID,
			Content:   rest[:cut],
		}
		if first {
			replace := true
			frame.Replace = &replace
		}
		if it.turnID != "" {
			turnID := it.turnID
			frame.TurnId = &turnID
		}
		if it.messageID != "" {
			messageID := it.messageID
			frame.MessageId = &messageID
		}
		if it.agentID != "" {
			agentID := it.agentID
			frame.AgentId = &agentID
		}
		data, err := json.Marshal(frame)
		if err != nil {
			logsafeError("ws: marshal projection token failed", "session_id", sessionID, "error", err)
			return out
		}
		out = append(out, data)
		rest = rest[cut:]
		first = false
	}
	return out
}
