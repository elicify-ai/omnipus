package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	agent "github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
)

type historyMediaResolution struct {
	path string
	err  error
}
type historyReadOnlyMedia struct {
	media.MediaStore
	paths   map[string]historyMediaResolution
	urls    map[string]string
	failure error
}

func (m *historyReadOnlyMedia) ResolveWithOpts(ref string, opts media.ResolveOpts) (string, error) {
	if v, ok := m.paths[ref]; ok {
		return v.path, v.err
	}
	path, err := m.MediaStore.ResolveWithOpts(ref, opts)
	m.paths[ref] = historyMediaResolution{path, err}
	if err == nil && path != "" {
		if m.urls == nil {
			m.urls = make(map[string]string)
		}
		m.urls[mediaRefURL(ref)] = path
	}
	// An unknown ref is routine: buildMediaFrame skips that card and keeps the
	// page. Any other store error fails the page.
	if err != nil && !errors.Is(err, media.ErrNotFound) {
		m.failure = err
	}
	return path, err
}
func (m *historyReadOnlyMedia) Store(string, media.MediaMeta, string) (string, error) {
	m.failure = errors.New("history preparation cannot publish media")
	return "", m.failure
}
func (m *historyReadOnlyMedia) ReleaseAll(string) error {
	m.failure = errors.New("history preparation cannot release media")
	return m.failure
}

type historyReadOnlyLifecycle struct {
	source  lifecycleRecordLoader
	records map[string]*session.LifecycleRecord
	errs    map[string]error
}

func (l *historyReadOnlyLifecycle) Load(id string) (*session.LifecycleRecord, error) {
	if rec, ok := l.records[id]; ok {
		return rec, l.errs[id]
	}
	rec, err := l.source.Load(id)
	l.records[id] = rec
	l.errs[id] = err
	return rec, err
}

// A prepared page never invokes the durable offloader. Already persisted result
// references are checked read-only. Otherwise the admitted canonical value is
// prepared inline, using the existing 1-MiB preview protection for WS. REST
// keeps the whole owning public group, so this is not a smaller size estimate.
func (r *historyPageRequest) prepareResult(ctx context.Context, tc session.ToolCall) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d, ok := tc.HistoryDisplayPreview(); ok {
		return historyPreviewMarker(d), nil
	}
	if tc.Result == nil {
		return tc.Result, nil
	}
	if isRef, ok := tc.Result["_ref"].(bool); ok && isRef {
		ref, ok := tc.Result["ref"].(string)
		if !ok || ref == "" {
			return nil, errors.New("invalid persisted result reference")
		}
		if r.deps.ToolStore == nil {
			return nil, errors.New("result reference store unavailable")
		}
		if _, err := r.deps.ToolStore.readByRef(r.sessionID, ref); err != nil {
			return nil, err
		}
		return tc.Result, nil
	}
	raw, err := json.Marshal(tc.Result)
	if err != nil {
		return nil, err
	}
	if len(raw) <= replayMaxResultBytes {
		return tc.Result, nil
	}
	return generated.TruncatedResult{Truncated: true, OriginalSizeBytes: len(raw), Preview: string(raw[:min(len(raw), replayResultPreviewBytes)])}, nil
}
func historyWireMessage(sid string, e session.ChatHistoryEntry) (generated.Message, []byte, error) {
	var message generated.Message
	// #2094 read-side self-heal, the same rune-safe bound the replay frames and
	// the span context apply (agent.ClampSubagentTaskLabel): a stored over-cap
	// task_label fails the generated Message schema (the embedded
	// subagent_start fact carries the SubagentStartFrame cap), which would
	// degrade the row to the D4 placeholder in every affected chat forever.
	// The frame copy is clamped — never the caller's shared record.
	if e.Entry.SubagentStart != nil {
		f := *e.Entry.SubagentStart
		f.TaskLabel = agent.ClampSubagentTaskLabel(f.TaskLabel)
		e.Entry.SubagentStart = &f
	}
	// This existing verdict adapter is the same one the unpaged REST path used.
	// Decoding into the generated projection drops every private archive member.
	raw, err := json.Marshal(withWireJudgeVerdict(sid, e.Entry))
	if err != nil {
		return message, nil, err
	}
	if err = json.Unmarshal(raw, &message); err != nil {
		return message, nil, err
	}
	position := string(e.Position)
	message.HistoryPosition = &position
	// A2.1/A2.2: map the session reader's private display records to the
	// generated fields. A full-content read never carries either record.
	if n := e.Entry.DisplayContentOriginalSizeBytes(); n > 0 {
		message.ContentOriginalSizeBytes = &n
	}
	if message.ToolCalls != nil {
		calls := *message.ToolCalls
		if len(calls) != len(e.Entry.ToolCalls) {
			return message, nil, errors.New("history tool call projection mismatch")
		}
		for i, tc := range e.Entry.ToolCalls {
			if d, ok := tc.HistoryDisplayPreview(); ok {
				marker, markerErr := historyPreviewMarkerObject(d)
				if markerErr != nil {
					return message, nil, markerErr
				}
				calls[i].Result = &marker
			}
		}
	}
	if e.Entry.Type == session.EntryTypeProviderFallback {
		// PF=A (chat-history paging spec D10; seams-decision section Q):
		// the fallback-only semantic profile runs in the real projection in
		// addition to generated validation. A valid note keeps its saved
		// content, answering model and known unavailable facts and must
		// never become the corruption placeholder; genuinely malformed
		// notes take the D4 placeholder below.
		if !historyProviderFallbackProfile(&message) {
			return historyMessagePlaceholder(e)
		}
	}
	raw, err = json.Marshal(message)
	if err != nil {
		return message, nil, err
	}
	if msg, serverErr := validateBodyAgainstSchema("Message", raw); msg != "" {
		if serverErr {
			return message, nil, errors.New("message projection schema unavailable")
		}
		return historyMessagePlaceholder(e)
	}
	// The schema checks the marker's shape; the UTF-8 byte rule is separate.
	if !historyMessageMarkersValid(message) {
		return historyMessagePlaceholder(e)
	}
	return message, raw, err
}

// historyProviderFallbackProfile enforces the PF=A fallback-only semantic
// rules (chat-history paging spec D10; seams-decision section Q2) that the
// flat generated Message shape cannot express conditionally: the persisted
// note text is required (1..4096 code points, verbatim) and the note's
// author role is the system role — an absent legacy role normalizes to a
// completed system note, a supplied non-system role is a malformed note.
// Enum and length validation of unavailable_model/unavailable_code stays
// with the generated Message schema; whatever fails it degrades through the
// D4 malformed-item placeholder, never silently. Empty archive facts never
// reach the wire (TranscriptEntry omitempty), so unknown optional facts
// stay omitted rather than null/empty sentinels.
func historyProviderFallbackProfile(message *generated.Message) bool {
	if message.Role == nil {
		role := generated.MessageRoleSystem
		message.Role = &role
	} else if *message.Role != generated.MessageRoleSystem {
		return false
	}
	if message.Content == nil {
		return false
	}
	if n := utf8.RuneCountInString(*message.Content); n < 1 || n > 4096 {
		return false
	}
	return true
}

const historyPlaceholderText = "This saved message could not be displayed."

func historyMessagePlaceholder(e session.ChatHistoryEntry) (generated.Message, []byte, error) {
	// Keep the owning occurrence and recorded identity, never a replacement row.
	// The diagnostic is content-free: no ids, positions, content or causes.
	logsafeWarn("history: saved item replaced by its placeholder", "event", "history_item_placeholder", "reason", "invalid_message")
	position := string(e.Position)
	text := historyPlaceholderText
	role := generated.MessageRoleSystem
	message := generated.Message{Id: e.Entry.ID, AgentId: e.Entry.AgentID, Timestamp: e.Entry.Timestamp, HistoryPosition: &position, Content: &text, Role: &role}
	raw, err := json.Marshal(message)
	return message, raw, err
}
func (r *historyPageRequest) prepareGroup(ctx context.Context, p session.ChatHistoryPage, e session.ChatHistoryEntry) (historyPreparedGroup, error) {
	var out historyPreparedGroup
	// A2.2: a saved result carrying an invalid `_history_preview` marker is a
	// malformed item on BOTH carriers. The group degrades locally to the D4
	// placeholder; neither the REST message nor a snapshot frame carries it.
	malformed, err := historyStoredMarkerInvalid(e.Entry)
	if err != nil {
		return out, err
	}
	reason := "invalid_preview_marker"
	if !malformed && e.Entry.DisplayUnavailable() {
		// A2.8: the streamed display read could not read this record; it
		// fails closed to the D4 placeholder instead of guessing text.
		malformed, reason = true, "display_stream_unreadable"
	}
	if !malformed && historySavedMarkerPresent(e.Entry) {
		// A2.2: a schema-valid marker in a saved result is still not a
		// reader preview, so it is never sent as one on either carrier.
		malformed, reason = true, "saved_preview_marker"
	}
	if malformed {
		logsafeWarn("history: saved item replaced by its placeholder", "event", "history_item_placeholder", "reason", reason)
		e.Entry = historyPlaceholderSource(e.Entry)
		e.NestedDelegateParents = nil
	}
	message, encoded, err := historyWireMessage(r.sessionID, e)
	if err != nil {
		return out, err
	}
	out.message = message
	out.encoded = encoded
	out.plain = historyMessageVariant{message: message, encoded: encoded}
	out.variants = map[string]historyMessageVariant{}
	out.frames = [][]byte{}
	out.emitted = map[string]bool{}
	// Actual bounded context informs the shared emitter without adding its facts
	// as extra chronological source groups or replaying a child's transcript.
	entries := []session.TranscriptEntry{e.Entry}
	seen := map[session.HistoryPosition]bool{e.Position: true}
	for _, span := range p.PageInfo.Context.Spans {
		for _, fact := range []*session.ChatHistoryEntry{span.Start, span.State, span.Message, span.End} {
			if fact != nil && !seen[fact.Position] {
				seen[fact.Position] = true
				entries = append(entries, fact.Entry)
			}
		}
	}
	sr := &streamReplayState{sessionID: r.sessionID, entries: entries, toolStore: r.deps.ToolStore, terminalAsk: r.deps.TerminalAsk, preparedResults: map[session.ToolCallID]any{}, libraryWorkspaceID: r.libraryWorkspaceID, libraryHome: r.deps.Home}
	if r.lifecycle != nil {
		sr.lifecycle = r.lifecycle
	}
	sr.prepareReplay()
	for _, parent := range e.NestedDelegateParents {
		// The selected group cannot prove orphanhood from its own page.
		// Retained parent provenance keeps the shared ADR-091 classifier's
		// legacy nested-child suppression, even when the parent is off-page.
		sr.spawnIDsWithChildren[string(parent)] = true
	}
	for _, d := range p.PageInfo.Context.DuplicateIDs {
		if d.Kind == "tool" && d.CanonicalPosition != e.Position {
			sr.latestByID[d.ID] = tcAddr{entryIdx: -1, tcIdx: -1}
		}
	}
	sr.historyOrigin = historyFactOrigin(&e)
	for _, tc := range e.Entry.ToolCalls {
		result, resultErr := r.prepareResult(ctx, tc)
		if resultErr != nil {
			return out, resultErr
		}
		sr.preparedResults[tc.ID] = result
	}
	var mediaStore media.MediaStore
	if r.media != nil {
		mediaStore = r.media
	}
	resultCallID := "" // a media frame follows the result frame of its call
	err = sr.replayEntry(ctx, 0, e.Entry, mediaStore, func(frame any) error {
		raw, frameErr := json.Marshal(frame)
		if frameErr != nil {
			return frameErr
		}
		if frameErr = validateHistorySourceFrame(raw); frameErr != nil {
			return frameErr
		}
		if resultFrame, ok := frame.(generated.ToolCallResultFrame); ok {
			resultCallID = resultFrame.CallId
		}
		if mediaFrame, ok := frame.(generated.MediaFrame); ok {
			if out.media == nil {
				out.media = make(map[int]*historyPreparedMedia)
			}
			out.media[len(out.frames)] = newHistoryPreparedMedia(mediaFrame, raw, resultCallID, r.media)
		}
		recordEmittedIDs(out.emitted, frame)
		out.frames = append(out.frames, raw)
		return nil
	})
	if err != nil {
		return out, err
	}
	if len(out.frames) == 0 {
		if err = sr.emitContentlessSource(e.Entry, &out); err != nil {
			return out, err
		}
	}
	if r.media != nil && r.media.failure != nil {
		return out, r.media.failure
	}
	out.terminalAskEmitted = sr.terminalAskEmitted
	return out, nil
}

// historyFrameFormatError is one prepared historical frame failing its
// format check. frameType is the frame's wire type taken from the fixed
// names map in validateHistorySourceFrame — a wire enum value, never frame
// content — so the projection log may name it (see historyProjectionClass).
type historyFrameFormatError struct {
	frameType string
}

func (e *historyFrameFormatError) Error() string {
	return "invalid prepared historical frame"
}

func validateHistorySourceFrame(raw []byte) error {
	var kind wsTypeOnly
	if err := json.Unmarshal(raw, &kind); err != nil {
		return err
	}
	names := map[string]string{"replay_message": "ReplayMessageFrame", "tool_call_start": "ToolCallStartFrame", "tool_call_result": "ToolCallResultFrame", "replay_error": "ReplayErrorFrame", "replay_provider_fallback": "ProviderFallbackNote", "context_window_notice": "ContextWindowNoticeFrame", "judge_verdict": "JudgeVerdictFrame", "browser_handover_notice": "BrowserHandoverNoticeFrame", "helper_event": "HelperEventFrame", "goal_outcome": "GoalOutcomeFrame", "subagent_start": "SubagentStartFrame", "subagent_state": "SubagentStateFrame", "subagent_message": "SubagentMessageFrame", "subagent_end": "SubagentEndFrame", "media": "MediaFrame", "ask_user_question": "AskUserQuestionFrame", "system_line": "SystemLineFrame"}
	schema := names[kind.Type]
	if schema == "" {
		return errors.New("unclassified historical frame")
	}
	// MediaFrame is an inline AsyncAPI component rather than a standalone
	// inbound-schema file. Its generated type and typed ownership are checked
	// here; every standalone generated carrier is also schema-validated.
	if schema == "MediaFrame" {
		var f generated.MediaFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return err
		}
		if f.HistoryOrigin == nil || (len(f.Parts) == 0 && !emptyPartsAllowed(f)) {
			return errors.New("invalid prepared media")
		}
		return nil
	}
	if msg, _ := validateBodyAgainstSchema(schema, raw); msg != "" {
		return &historyFrameFormatError{frameType: kind.Type}
	}
	if schema == "ToolCallResultFrame" {
		return historyFrameMarkerValid(raw)
	}
	return nil
}

// emptyPartsAllowed is the one legal empty MediaFrame (office-preview spec
// §5.2): a page-thumbnail group whose preview outcome is unavailable.
func emptyPartsAllowed(f generated.MediaFrame) bool {
	return f.Presentation != nil && *f.Presentation == previewPresentationPageThumbnails &&
		f.Preview != nil && f.Preview.Outcome == previewOutcomeUnavailable
}

// emitContentlessSource keeps an eligible source group that renders no chat
// frame of its own -- the content-less, tool-less assistant row that starts
// every agent turn, or a source whose own frame replay deliberately skips --
// accountable in the snapshot. The page counts it (source_group_count,
// first/last position, row_count), so the client needs one origin-stamped
// carrier for it or it rejects the whole snapshot as inconsistent. The
// carrier is an empty replay_message: it never exposes a skipped record's
// body and draws no bubble.
func (sr *streamReplayState) emitContentlessSource(entry session.TranscriptEntry, out *historyPreparedGroup) error {
	sr.buildEntryMessage(entry)
	frame := sr.msgFrame
	frame.Content = ""
	switch frame.Role {
	case "user", "assistant", "system", "turn_canceled":
	default:
		frame.Role = "assistant"
	}
	stamped, err := stampHistoryOrigin(frame, sr.historyOrigin)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(stamped)
	if err != nil {
		return err
	}
	if err = validateHistorySourceFrame(raw); err != nil {
		return err
	}
	recordEmittedIDs(out.emitted, stamped)
	out.frames = append(out.frames, raw)
	return nil
}
