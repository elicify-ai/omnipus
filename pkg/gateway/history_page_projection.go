package gateway

import (
	"context"
	"encoding/json"
	"errors"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
)

type historyPageProjectionDeps struct {
	MediaStore  media.MediaStore
	ToolStore   *toolResultStore
	TerminalAsk *askuser.PendingSet
	Lifecycle   lifecycleRecordLoader
	// Home is the gateway's $OMNIPUS_HOME, for MediaPart.library_ref
	// (chat-links FR-021); "" falls back to config.OmnipusHomeDir().
	Home string
}
type preparedHistoryPage struct {
	Page               session.ChatHistoryPage
	Response           generated.SessionHistoryResponse
	ReplayFrames       [][]byte
	saveRefusal        error // selected and validated history is still readable
	encodedResponse    []byte
	emitted            map[string]bool
	terminalAskEmitted bool
}
type historyPreparedGroup struct {
	// message and encoded are the ones of the page prepared last. They differ
	// from plain only by ToolCall.media, which depends on the page's groups.
	message            generated.Message
	encoded            []byte
	plain              historyMessageVariant
	variants           map[string]historyMessageVariant
	frames             [][]byte
	media              map[int]*historyPreparedMedia
	emitted            map[string]bool
	terminalAskEmitted bool
}
type historyPageRequest struct {
	sessionID string
	opts      session.ChatHistoryPageOptions
	deps      historyPageProjectionDeps
	cut       string
	memo      map[session.HistoryPosition]historyPreparedGroup
	media     *historyReadOnlyMedia
	lifecycle *historyReadOnlyLifecycle
	// Captured once before selection, included in every actual carrier weight.
	sessionTokensTotal *int
	// libraryWorkspaceID is the session's workspace, read once per page from
	// its meta, for MediaPart.library_ref (chat-links FR-021). Empty or failed
	// meta leaves it "" and the field is omitted.
	libraryWorkspaceID string
	// keep names the one carrier copy the caller still sends; Read releases
	// the others as soon as the page is validated and encoded.
	keep historyCarrierKeep
}

// historyCarrierKeep is the carrier copy a prepared page keeps after Read.
// Preparation builds the source page, generated messages, the encoded REST
// body and the replay frames; each caller sends only one of them, so holding
// the rest while a slow client is served wastes server memory (#1452).
type historyCarrierKeep int

const (
	// historyKeepAll keeps every copy (direct preparation probes).
	historyKeepAll historyCarrierKeep = iota
	// historyKeepBody keeps only the encoded REST messages body.
	historyKeepBody
	// historyKeepMessages keeps only the generated messages (session detail).
	historyKeepMessages
	// historyKeepFrames keeps only the replay frames (WebSocket attach).
	historyKeepFrames
)

// release drops every carrier copy keep does not name. Page metadata
// (page_info counts, continuation flags) stays for the diagnostics summary.
func (p *preparedHistoryPage) release(keep historyCarrierKeep) {
	if keep == historyKeepAll {
		return
	}
	p.Page.Entries = nil
	p.Page.PageInfo.Context = session.ChatHistoryContext{}
	if keep != historyKeepMessages {
		p.Response.Entries = nil
	}
	if keep != historyKeepFrames {
		p.ReplayFrames = nil
		p.emitted = nil
	}
}

func newHistoryPageRequest(sessionID string, opts session.ChatHistoryPageOptions, deps historyPageProjectionDeps) (*historyPageRequest, error) {
	if err := validateEntityID(sessionID); err != nil {
		return nil, err
	}
	if opts.Limit == 0 {
		opts.Limit = session.DefaultChatHistoryLimit
	}
	if opts.MinRows == 0 {
		opts.MinRows = session.DefaultChatHistoryMinRows
	}
	if opts.Limit < 20 || opts.Limit > 100 || opts.MinRows < 1 || opts.MinRows > opts.Limit {
		return nil, session.ErrInvalidHistoryPageRange
	}
	opts.SoftByteBudget = session.DefaultChatHistorySoftByteBudget
	return &historyPageRequest{sessionID: sessionID, opts: opts, deps: deps}, nil
}
func historyProjectionError(cause error) error {
	// Preserve cancellation, but never expose dependency text in the public copy.
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	return &historyPageProjectionError{cause: cause}
}

type historyPageProjectionError struct{ cause error }

func (e *historyPageProjectionError) Error() string { return session.ErrHistoryProjection.Error() }
func (e *historyPageProjectionError) Unwrap() error { return e.cause }
func (e *historyPageProjectionError) Is(target error) bool {
	return target == session.ErrHistoryProjection
}
func (r *historyPageRequest) reset(cut string) {
	r.cut = cut
	r.memo = map[session.HistoryPosition]historyPreparedGroup{}
	r.media = nil
	if r.deps.MediaStore != nil {
		r.media = &historyReadOnlyMedia{MediaStore: r.deps.MediaStore, paths: map[string]historyMediaResolution{}}
	}
	r.lifecycle = nil
	if r.deps.Lifecycle != nil {
		r.lifecycle = &historyReadOnlyLifecycle{source: r.deps.Lifecycle, records: map[string]*session.LifecycleRecord{}, errs: map[string]error{}}
	}
}
func (r *historyPageRequest) weigh(ctx context.Context, p session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
	if err := ctx.Err(); err != nil {
		return session.ChatHistoryWeight{}, err
	}
	if r.cut != p.Cut.Generation() {
		r.reset(p.Cut.Generation())
	}
	prepared, err := r.prepare(ctx, p, false)
	if err != nil {
		return session.ChatHistoryWeight{}, historyProjectionError(err)
	}
	weight, err := historyCarrierWeight(prepared, r.memo)
	if err != nil {
		return weight, historyProjectionError(err)
	}
	if historyPageFaultHook != nil {
		historyPageFaultHook(historyPageFaultEvent{SessionID: r.sessionID, Point: "after_weigh", Weight: &weight})
	}
	return weight, nil
}

// historyPreparationLimit bounds concurrent history page preparations per
// process, so the near-admission working set is held at most this many times.
const historyPreparationLimit = 2

var historyPreparationSlots = make(chan struct{}, historyPreparationLimit)

func (r *historyPageRequest) Read(ctx context.Context, store *session.UnifiedStore) (preparedHistoryPage, error) {
	if store == nil {
		return preparedHistoryPage{}, historyProjectionError(errors.New("history store unavailable"))
	}
	held := false
	acquire := func() error {
		select {
		case historyPreparationSlots <- struct{}{}:
		default:
			select {
			case historyPreparationSlots <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		held = true
		return nil
	}
	release := func() {
		if held {
			<-historyPreparationSlots
			held = false
		}
	}
	if err := acquire(); err != nil {
		return preparedHistoryPage{}, err
	}
	defer release()
	ctx = session.WithChatHistoryReadPreparation(ctx, func(wait func() error) error {
		release()
		err := wait()
		if err != nil && !session.IsChatSaveRefused(err) {
			return err
		}
		if acquireErr := acquire(); acquireErr != nil {
			return acquireErr
		}
		return err
	}, func() { r.reset("") })
	defer func() { r.memo = nil; r.media = nil; r.lifecycle = nil }()
	r.reset("")
	r.sessionTokensTotal = store.ReadSessionTokensTotal(r.sessionID)
	r.libraryWorkspaceID = ""
	if meta, metaErr := store.GetMeta(r.sessionID); metaErr == nil && meta != nil {
		r.libraryWorkspaceID = meta.WorkspaceID
	}
	opts := r.opts
	opts.Weigh = r.weigh
	page, err := store.ReadChatHistoryPage(ctx, r.sessionID, opts)
	var saveRefusal error
	if err != nil {
		// The store returns an addressed page (even if empty) only if
		// selection succeeded. A refusal without a page is still an error.
		if page.SessionID != r.sessionID || historyStorageFailure(err) || !session.IsChatSaveRefused(err) {
			return preparedHistoryPage{}, err
		}
		saveRefusal = err
	}
	prepared, err := r.prepare(ctx, page, true)
	if err != nil {
		return preparedHistoryPage{}, historyProjectionError(err)
	}
	if historyPageFaultHook != nil {
		historyPageFaultHook(historyPageFaultEvent{SessionID: r.sessionID, Point: "before_carrier_validate", Prepared: &prepared})
	}
	if err = validatePreparedHistoryPage(ctx, prepared); err != nil {
		return preparedHistoryPage{}, err
	}
	prepared.encodedResponse, err = historyEncodeResponse(prepared.Response, r.memo)
	if err != nil {
		return preparedHistoryPage{}, historyProjectionError(err)
	}
	// The memoized group encodings are now copied into the body, and the
	// schema check below reads only the body: release what the caller's
	// carrier does not send before that check allocates.
	r.memo = nil
	prepared.release(r.keep)
	if msg, _ := validateBodyAgainstSchema("SessionHistoryResponse", prepared.encodedResponse); msg != "" {
		return preparedHistoryPage{}, errHistoryPageProtocol
	}
	if r.keep == historyKeepMessages || r.keep == historyKeepFrames {
		prepared.encodedResponse = nil
	}
	// An unselected lookahead and all request-local preparation are not retained
	// by the store or a global/session cache after this carrier is returned.
	r.memo = nil
	r.media = nil
	r.lifecycle = nil
	prepared.saveRefusal = saveRefusal
	return prepared, nil
}
func (r *historyPageRequest) prepare(ctx context.Context, p session.ChatHistoryPage, final bool) (preparedHistoryPage, error) {
	out := preparedHistoryPage{Page: p, Response: generated.SessionHistoryResponse{SessionId: p.SessionID, Entries: []generated.Message{}, HasEarlier: p.HasEarlier, HasLater: p.HasLater, SessionTokensTotal: r.sessionTokensTotal}, ReplayFrames: [][]byte{}, emitted: map[string]bool{}}
	if p.NextBefore != "" {
		v := string(p.NextBefore)
		out.Response.NextBefore = &v
	}
	if p.NextAfter != "" {
		v := string(p.NextAfter)
		out.Response.NextAfter = &v
	}
	info, err := historyWirePageInfo(p.PageInfo, p.SessionID)
	if err != nil {
		return out, err
	}
	out.Response.PageInfo = info
	seenMedia := make(map[string]struct{})
	for _, entry := range p.Entries {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		group, ok := r.memo[entry.Position]
		if !ok {
			group, err = r.prepareGroup(ctx, p, entry)
			if err != nil {
				return out, err
			}
		}
		out.ReplayFrames, err = group.placeOnPage(out.ReplayFrames, seenMedia)
		if err != nil {
			return out, err
		}
		r.memo[entry.Position] = group
		out.Response.Entries = append(out.Response.Entries, group.message)
		for id := range group.emitted {
			out.emitted[id] = true
		}
		out.terminalAskEmitted = out.terminalAskEmitted || group.terminalAskEmitted
	}
	// Historical completion overhead is emitted/metered once, not per owner.
	// Count the actual prepared content frames, excluding this terminator, just
	// as full replay does. This distinguishes replay completion from turn done.
	framesEmitted := float64(len(out.ReplayFrames))
	done := generated.DoneFrame{Type: string(generated.WsFrameTypeDone), SessionId: p.SessionID, Stats: &generated.DoneStats{FramesEmitted: &framesEmitted}}
	b, err := json.Marshal(done)
	if err != nil {
		return out, err
	}
	out.ReplayFrames = append(out.ReplayFrames, b)
	_ = final
	return out, nil
}
