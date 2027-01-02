// loop_run_turn_types.go: Shared stage-state types for runTurn's extracted conductors
//
// These types used to live in loop.go next to runTurn. Their methods already
// live in loop_run_turn.go / loop_run_turn_iterations.go /
// loop_run_turn_response.go / loop_run_turn_tools.go; this file is the type
// declarations those methods attach to.

package agent

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/protocoltypes"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// agentLoopRunTurn carries the shared state of runTurn across its stages.
type agentLoopRunTurn struct {
	al                       *AgentLoop
	ts                       *turnState
	turnCtx                  context.Context
	activeCandidates         []providers.FallbackCandidate
	activeProvider           providers.LLMProvider
	providerSelectionErr     error
	providerSelectionChecked bool
	iteration                int
	llmOpts                  map[string]any
	llmModel                 string
	// providerSilence is the current provider round's silence watch (issue
	// #1478); nil between rounds. Owned by the turn goroutine.
	providerSilence *providerSilenceWatch
	// providerAttempt / providerMaxAttempts number the provider call the
	// response stage's timeout recovery is making (issue #1664: "attempt N
	// of 3" on the waiting notice); 0 = not counted. Owned by the turn
	// goroutine.
	providerAttempt     int
	providerMaxAttempts int
	// namedRetryPending (#1537 FR-006): a helper turn announced a retry whose
	// named top-chat row no responding/recovered state has cleared yet. Set
	// by the retry producers, cleared by emitProviderStatus; read when the
	// model answers (noteProviderAnswered). Atomic: the silence watch emits
	// from its own goroutine.
	namedRetryPending atomic.Bool
	// A streaming-capable provider already tried this channel. Do not retry
	// a declined factory merely to finalize the plain fallback response.
	streamerLookupDeclined bool
	onToolCallProgress     protocoltypes.OnToolCallProgress
	inspectionImages       map[string][]tools.InspectionImage
	// documentPreviews holds this turn's live preview_document model forms
	// (office-preview spec §4.1, AD-6); released at turn end.
	documentPreviews *turnDocumentPreviews
	// turnUploadMedia is the decoded document media of this turn's own
	// uploads: the PDFs the last resolution encoded and the page images the
	// last attempt stage rendered; it is taken first from the request's
	// 32 MiB preview budget.
	turnUploadMedia turnUploadMedia
	// uploadPageCache keeps this turn's rendered upload page images; the
	// toolPDFPages map keeps the page images of tool PDFs (read_file,
	// library_read) rendered on first need (pdf_present_forms.go).
	uploadPageCache *uploadPageCache
	toolPDFPagesMu  sync.Mutex
	toolPDFPages    map[string]*toolPDFPages
	// providerCallStreamedBytes is reset before each single-candidate retry
	// attempt and counts callback-emitted bytes before streamer.Update. The
	// successful-response tail flush is outside the error/retry path. This
	// prevents retrying a 429 after partial output without optional streamer
	// methods.
	providerCallStreamedBytes atomic.Int64
	// providerAttemptSeq numbers the turn's dispatched provider attempts
	// across every layer (1, 2, 3 …) for the per-attempt log line, and
	// providerFirstFailedAt (Unix nanoseconds, 0 for none) is when this
	// provider round's first attempt failed, for the recovery record line
	// (provider_attempt_log.go).
	providerAttemptSeq    atomic.Int64
	providerFirstFailedAt atomic.Int64
	// providerCallAttachCache scopes ONE provider round (one callProviderOnce):
	// candidate key → the attempt stage with this candidate's inspection
	// IMAGES, upload page images and preview_document forms attached and
	// fitted. §7.4's in-place retries re-invoke the run closure for the SAME
	// candidate — the retry must re-send the same request, so the image
	// attach (and its per-call Reauthorize) runs once per candidate, not
	// once per call. The PDF decision is deliberately NOT cached: its
	// presentation, including each tool and preview PDF's access recheck,
	// runs on every call (issue #1968 FR-10/FR-13, security finding F2).
	// Reset on every callProviderOnce entry: a new round attaches fresh.
	providerCallAttachCache map[string]attemptStage
	// inspectionPDFs holds the turn-private PDF items read_file and
	// library_read returned, keyed by tool call id (issue #1968 FR-7/FR-14).
	// The bytes never leave this map except in an attempt's request copy.
	inspectionPDFs map[string][]tools.InspectionPDF
	// chatPDFs names the chat PDFs this turn's media resolution encoded, for
	// the per-attempt presenter (FR-15). Created on first resolution.
	chatPDFs *chatPDFRegistry
	// pdfAttempts records every provider attempt of the current round with
	// whether it sent a native PDF and how it ended (FR-16). Reset at the
	// start of each callProviderOnce.
	pdfAttempts []pdfAttemptRecord
}

// attemptPresentation is one candidate's prepared request copy within a
// provider round.
type attemptPresentation struct {
	messages []providers.Message
	sentPDF  bool
}

// agentLoopRunTurnFallbacks carries the shared state of runTurn across its stages.
type agentLoopRunTurnFallbacks struct {
	rt               *agentLoopRunTurn
	providerToolDefs []providers.ToolDefinition
	// activityDescriptionTools is the set of model-facing tool names that
	// advertiseActivityDescriptions changed for this request. It rides next
	// to the list so the response can strip the field for exactly those.
	activityDescriptionTools map[string]bool
	callMessages             []providers.Message
	callLLM                  func(messagesForCall []providers.Message, toolDefsForCall []providers.ToolDefinition) (*providers.LLMResponse, error)
	response                 *providers.LLMResponse
	err                      error
}

// agentLoopRunTurnIteration carries the shared state of runTurn across its stages.
type agentLoopRunTurnIteration struct {
	rf              *agentLoopRunTurnFallbacks
	turnMediaStore  media.MediaStore
	turnCatalog     *catalog.Catalog
	turnRefcounter  *sessionRefcounter
	turnStatus      TurnEndStatus
	wsDir           string
	messages        []providers.Message
	cfg             *config.Config
	maxMediaSize    int
	activeModel     string
	pendingMessages []providers.Message
	// pendingSteeringReceipts is issue #870's parallel correlation-id slice
	// for pendingMessages — index i's id (possibly "") belongs to message i.
	// Every append/assign to pendingMessages must append/assign the same
	// number of entries here, in the same order, so the single injection
	// block (loop_run_turn.go's "Inject pending steering messages") can
	// stamp applied_at and emit one steering_receipt per genuinely injected
	// steer, never for one still queued.
	pendingSteeringReceipts []string
	// Live steering can already be in history when another tool response
	// exhausts this turn. Its one post-ceiling continuation carries no text.
	inTurnSteering               bool
	inTurnSteeringOrigin         inputOrigin
	secretCardWriter             secretCardWriter
	secretCardWriterInitialized  bool
	toolCallTruncationRepairUsed bool
	gracefulTerminal             bool
	ret0                         turnResult
	ret1                         error
}

// agentLoopRunTurnRequest carries the shared state of runTurn across its stages.
type agentLoopRunTurnRequest struct {
	ri                  *agentLoopRunTurnIteration
	policyFilteredTools []tools.Tool
	filterTimePolicyMap map[string]string
	goalForce           goalForcingDecision
	useNativeSearch     bool
	offeredTools        offeredToolSet
	secretCardDelivery  secretCardNoteDelivery
	secretCardNoteErr   error
	ret0                turnResult
	ret1                error
}

// agentLoopRunTurnResponse carries the shared state of runTurn across its stages.
type agentLoopRunTurnResponse struct {
	rq                  *agentLoopRunTurnRequest
	citationTracker     *citationTracker
	continuationChain   []providers.Message
	orphanMarkup        providers.OrphanToolMarkup
	hasOrphanMarkup     bool
	normalizedToolCalls []providers.ToolCall
	argumentRefusals    []*tools.ToolResult
	// recordToolArgs[i] is the r17 SR-3 record copy of normalizedToolCalls[i]:
	// what every record, log, event and frame carries. Execution alone uses
	// normalizedToolCalls[i].Arguments.
	recordToolArgs []map[string]any
	ret0           turnResult
	ret1           error

	activityDescriptions toolActivityDescriptions
}

// agentLoopRunTurnTools carries the shared state of runTurn across its stages.
type agentLoopRunTurnTools struct {
	ctx                context.Context
	rr                 *agentLoopRunTurnResponse
	turnChannelManager *channels.Manager
	finalContent       string
	// finalIsModelAnswer reports that finalContent is the model's own
	// completed answer (set by finishTextResponse), not a synthetic stop
	// notice. A truncation outcome is kept separately with its mark when
	// a late follow-up continues the turn (keepAnswerBeforeSteering).
	finalIsModelAnswer bool
	midTurnGuardErr    error
	ret0               turnResult
	ret1               error
}

// agentLoopRunTurnConductor carries the shared state of runTurn across its stages.
type agentLoopRunTurnConductor struct {
	rx         *agentLoopRunTurnTools
	turnCancel context.CancelFunc
	ret0       turnResult
	ret1       error
}

// agentLoopRunTurnConductorFlow reports how a block stage of agentLoopRunTurnConductor wants the conductor to proceed.
type agentLoopRunTurnConductorFlow int

const (
	agentLoopRunTurnConductorNext agentLoopRunTurnConductorFlow = iota
	agentLoopRunTurnConductorReturn
	agentLoopRunTurnConductorContinue
	agentLoopRunTurnConductorBreak
)

// agentLoopRunTurnFinalize carries the shared state of runTurn across its stages.
type agentLoopRunTurnFinalize struct {
	rc *agentLoopRunTurnConductor
}
