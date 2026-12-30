package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Session-core U8 (C-ADDRESS / C-REPLY, FR-027/028/045): peer requests and
// source-owner replies. The tool (pkg/tools/message_address.go) validates the
// call shape; this file is the server side:
//
//   - SendPeer admits a request to an eligible pair's main session after the
//     RECEIVER's existing send_message policy and the still-a-member check;
//   - AdmitRequest is the one place a request is written: the capture first,
//     then the entry, so a request the model can see is always answerable;
//   - Reply resolves reply_to in the responder's own ledger and returns the
//     answer through the capture's source (conversation append, or the source
//     owner's connector via bus.ReturnRoute and the final egress check).
//
// Trust decisions (security review): see pkg/addressing's package comment
// (T1-T4) plus
//
//	T5  Eligibility (member + chat-target, Admin default-workspace exception)
//	    comes from AddressDeps, not from the model.
//	T6  The answer's author is the responder taken from the turn context
//	    (ToolAgentID/ToolWorkspaceID), never from arguments; it grants nothing.
//	T7  Receiver policy is read from the receiver's own AgentInstance via the
//	    existing two-layer resolver; no new permission map.

// AddressDeps are the gateway-owned facts and delivery the router needs.
type AddressDeps interface {
	// PairEligible reports whether (workspaceID, agentID) currently owns an
	// eligible main: a member (or Admin in the default workspace) that is a
	// chat target. An unreadable workspace is an error, never "eligible".
	PairEligible(workspaceID, agentID string) (bool, error)
	// PublishGuestReply delivers an already-persisted guest reply to the
	// source session's live viewers.
	PublishGuestReply(sessionID string, entry session.TranscriptEntry)
}

// SetAddressDeps installs the gateway seam. Safe to call after boot.
func (al *AgentLoop) SetAddressDeps(d AddressDeps) { al.addressDeps.Store(&d) }

func (al *AgentLoop) loadAddressDeps() AddressDeps {
	if p := al.addressDeps.Load(); p != nil {
		return *p
	}
	return nil
}

// RequestLedger returns the request ledger rooted at the session store, or
// nil when no store is wired.
func (al *AgentLoop) RequestLedger() *addressing.Ledger {
	store := al.GetSessionStore()
	if store == nil {
		return nil
	}
	if l := al.requestLedger.Load(); l != nil && l.dir == store.BaseDir() {
		return l.ledger
	}
	l := &ledgerHolder{dir: store.BaseDir(), ledger: addressing.NewLedger(store.BaseDir())}
	al.requestLedger.Store(l)
	return l.ledger
}

type ledgerHolder struct {
	dir    string
	ledger *addressing.Ledger
}

// AddressRouter implements tools.PeerRouter and tools.ReplyRouter over a live
// AgentLoop. Tools hold this value, not a snapshot, so a reload never leaves
// a stale router behind.
type AddressRouter struct{ al *AgentLoop }

var (
	_ tools.PeerRouter  = AddressRouter{}
	_ tools.ReplyRouter = AddressRouter{}
)

// ErrPeerRefused wraps every refusal that admitted nothing.
var ErrPeerRefused = errors.New("peer request refused")

// RequestAdmission describes a request to admit to a receiver's main session.
type RequestAdmission struct {
	Receiver addressing.Pair
	// Content is the request as its sender wrote it.
	Content string
	Sender  addressing.Sender
	Source  addressing.Source
	// SenderLabel is the human-readable origin shown in the request header.
	SenderLabel string
	// AskApproved is true when the receiver's send_message policy was Ask at
	// preflight and that Ask was approved for this request.
	AskApproved bool
	// SenderMessageID is the sender's own message id (web client_message_id) when
	// a person sent the request from a chat; it lets a held request's delivery
	// move that message's row on (SetRequestDeliveredHook).
	SenderMessageID string
	// BeforeCommit, when set, runs after the FINAL authorization decision
	// (including any approval wait and its re-read) and before anything of the
	// receiver exists. A caller whose own source-side effects must follow the
	// decision (the WebSocket path saves and echoes the user's message) commits
	// them here, so a refusal - including a late denied Ask - can never leave
	// them behind (U8 r4 F12). An error aborts the admission with no receiver
	// write; it is returned unchanged.
	BeforeCommit func() error
	// Provenance is the sender's provenance (I-2): the sending agent turn's,
	// or {web} for a person typing in the web chat. It is recorded on the
	// capture; zero is unresolved and never makes the receiving turn eligible.
	Provenance joborigin.Value
}

// AdmitRequest records the capture, appends the request to the receiver's main
// session and starts (or joins) the receiver's turn through the ordinary
// intake. It returns the admitted request id (the entry id the store wrote).
func (al *AgentLoop) AdmitRequest(ctx context.Context, a RequestAdmission) (requestID, receiverSessionID string, err error) {
	requestID, receiverSessionID, _, err = al.admitRequest(ctx, a)
	return requestID, receiverSessionID, err
}

// AdmitRequestReportingHeld is AdmitRequest plus whether the request was HELD
// (the receiver was stopped, so it waits until the receiver runs again). The
// WebSocket intake uses it to tell the sender's row.
func (al *AgentLoop) AdmitRequestReportingHeld(ctx context.Context, a RequestAdmission) (held bool, err error) {
	_, _, held, err = al.admitRequest(ctx, a)
	return held, err
}

// admitRequest is AdmitRequest plus whether the request is HELD: the receiver
// was stopped when it was admitted, so the request is kept in the ledger and
// delivered when the receiver runs again (deliverHeldRequests) instead of
// starting a turn.
func (al *AgentLoop) admitRequest(ctx context.Context, a RequestAdmission) (requestID, receiverSessionID string, held bool, err error) {
	store := al.GetSessionStore()
	ledger := al.RequestLedger()
	if store == nil || ledger == nil {
		return "", "", false, fmt.Errorf("%w: session store unavailable", ErrPeerRefused)
	}
	if err = a.Receiver.Validate(); err != nil {
		return "", "", false, fmt.Errorf("%w: %w", ErrPeerRefused, err)
	}
	// F1: authorization is read again HERE, after any Ask approval returned and
	// before the receiver's main, the capture or the entry exist. A membership
	// or policy change made while approval was pending refuses the request
	// with nothing written.
	if err = al.recheckReceiverAdmission(ctx, a.Receiver, a.Source.SessionID, a.AskApproved); err != nil {
		return "", "", false, err
	}
	if a.BeforeCommit != nil {
		if err = a.BeforeCommit(); err != nil {
			return "", "", false, err
		}
	}
	// No person creates this main: if it is new, it is owned by the operator
	// (the first configured account; empty when none is configured).
	meta, err := store.GetOrCreateMainSessionOwned(a.Receiver.WorkspaceID, a.Receiver.AgentID, al.systemMainOwner())
	if err != nil {
		return "", "", false, storageRefusal("the receiver's conversation could not be prepared", err, ErrPeerRefused)
	}
	receiverSessionID = meta.ID
	requestID = uuid.New().String()

	// A stopped receiver is not woken by a request (it carries no human
	// authority): the request is HELD. Decided here so the capture records it and
	// the held request's delivery can move its sender's row on.
	held = al.receiverStopped(receiverSessionID)
	capture := addressing.Capture{
		RequestID:         requestID,
		ReceiverSessionID: receiverSessionID,
		Receiver:          a.Receiver,
		Sender:            a.Sender,
		Source:            a.Source,
		AdmittedAt:        time.Now().UTC(),
		Text:              composeRequestText(requestID, a.SenderLabel, a.Content),
		Held:              held,
		SenderMessageID:   a.SenderMessageID,
		Provenance:        provenanceOrigins(a.Provenance),
	}
	// Capture first: if the append below fails the capture is discarded; if it
	// were written second, a request the model can see might be unanswerable.
	if err := ledger.Put(capture); err != nil {
		return "", "", false, storageRefusal("the request could not be recorded", err, ErrPeerRefused)
	}
	al.pendingRequests.Store(requestID, receiverSessionID)
	entry := session.TranscriptEntry{
		ID:        requestID,
		Role:      "user",
		AgentID:   a.Receiver.AgentID,
		Content:   capture.Text,
		Timestamp: capture.AdmittedAt,
		// Display label of the left-side sender (F15), from the router-built
		// Sender, never from the request text.
		Participant: participantFromSender(a.Sender, al.agentDisplayName),
	}
	if err := store.AppendTranscriptStrict(receiverSessionID, entry); err != nil {
		al.settleRequest(requestID)
		if dErr := ledger.Discard(receiverSessionID, requestID); dErr != nil {
			logger.WarnCF("agent", "request capture could not be discarded after a failed append",
				map[string]any{"request_id": requestID, "error": dErr.Error()})
		}
		return "", "", false, storageRefusal("the request could not be recorded", err, ErrPeerRefused)
	}
	al.publishUserEntry(receiverSessionID, entry)
	// The wake below is still published for a held request - a Resume that lands
	// between the check above and the wake picks the request up - and a wake that
	// meets the stop is dropped, leaving the request held.
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// The admission wake is "on its way": another turn admitted before it is
	// processed must not publish a second copy of the same text.
	al.claimWakeSlot(requestID)
	if err := al.publishCaptureWake(pubCtx, capture); err != nil {
		al.heldRepublished.Delete(requestID)
		// The request is durable in the receiver's main and answerable; only
		// the turn start failed. It is HELD exactly like a request for a stopped
		// receiver: the capture says so (its delivery then moves the sender's row
		// on), the web sender's row says waiting and an agent sender is told it
		// was queued - never "failed"/"refused", which invites a re-send and a
		// duplicate request. The receiver's next admitted turn delivers it.
		logger.WarnCF("agent", "request recorded but the receiver's turn could not be started; held for its next turn",
			map[string]any{"request_id": requestID, "session_id": receiverSessionID, "error": err.Error()})
		// What the sender is told must be what the ledger says: the delivery tick
		// is owed only to a capture recorded as held. A turn admitted since the
		// capture was written may already have delivered the request (no longer
		// waiting), and a ledger fault leaves the capture as first recorded.
		marked, mErr := ledger.MarkHeld(receiverSessionID, requestID)
		if mErr != nil {
			logger.ErrorCF("agent", "a request whose wake failed could not be marked held; its sender's row keeps the state recorded at admission",
				map[string]any{"request_id": requestID, "session_id": receiverSessionID, "error": mErr.Error()})
		} else {
			held = marked
		}
	}
	return requestID, receiverSessionID, held, nil
}

// publishRequestWake is the ONE publication of a request's owner wake: the
// admission publishes it, and a held request is re-published through it when
// its receiver runs again, so both are the same message by construction.
//
// A request carries no human authority on the RECEIVER's conversation (FR-045:
// no transfer of Stop/grants). It reuses the owner-wake marker:
// reviveInboundIsHumanTurn rejects it and prepareOrdinaryExecution admits it as
// the non-human principal, which starts the next round of a finished or idle
// chat but never continues a stopped one - the request stays in the transcript
// (final-gate SG-01). Not UserInitiated / OperatorPrompt either (fail closed
// for /goal, /loop and the browser wheel; scripts/check-operator-prompt-sites.sh
// counts this as one non-operator PublishInbound site).
//
// extra adds metadata to the wake (a group-chat room request adds its no-join
// marker and room id, room_request.go) - the same one publication site.
func (al *AgentLoop) publishRequestWake(ctx context.Context, receiver addressing.Pair, sender addressing.Sender, requestID, receiverSessionID, content string, extra ...map[string]string) error {
	// No capture in hand, so no recorded provenance: unresolved (I-2, fail
	// closed). Admission and held delivery publish through publishCaptureWake.
	return al.publishRequestWakeMessage(ctx, requestWakeMessage(receiver, sender, "", requestID, receiverSessionID, content, extra...))
}

// publishCaptureWake is publishRequestWake for a stored capture: it also hands
// the request's files to the turn (#1449 FR-019).
func (al *AgentLoop) publishCaptureWake(ctx context.Context, c addressing.Capture, extra ...map[string]string) error {
	msg := requestWakeMessage(c.Receiver, c.Sender, storedProvenance(c.Provenance), c.RequestID, c.ReceiverSessionID, c.Text, extra...)
	msg.Media = append([]string(nil), c.Media...)
	return al.publishRequestWakeMessage(ctx, msg)
}

// publishRequestWakeMessage is the one PublishInbound site both request wakes
// share; msg is always built by requestWakeMessage (owner-wake marker, never
// OperatorPrompt or UserInitiated).
func (al *AgentLoop) publishRequestWakeMessage(ctx context.Context, msg bus.InboundMessage) error {
	return al.bus.PublishInbound(ctx, msg)
}

// requestWakeMessage is the owner wake of an admitted request.
// prov is the request's recorded provenance (I-2: the peer request row).
func requestWakeMessage(receiver addressing.Pair, sender addressing.Sender, prov joborigin.Value, requestID, receiverSessionID, content string, extra ...map[string]string) bus.InboundMessage {
	meta := map[string]string{"agent_id": receiver.AgentID, "workspace_id": receiver.WorkspaceID, ownerWakeMetadataKey: "1"}
	if sender.Agent.AgentID != "" {
		// §6.18: the receiving turn's origin is this peer ("asked by <Agent>").
		meta[requestSenderAgentMetadataKey] = sender.Agent.AgentID
	}
	for _, m := range extra {
		for k, v := range m {
			meta[k] = v
		}
	}
	return bus.InboundMessage{
		Channel:           "webchat",
		ChatID:            "request:" + requestID,
		Sender:            bus.SenderInfo{CanonicalID: "request:" + requestID},
		Content:           content,
		SessionID:         receiverSessionID,
		TranscriptEntryID: requestID,
		Metadata:          meta,
		Provenance:        prov,
	}
}

// composeRequestText is the server-composed envelope the receiver reads. The
// body is untrusted text; the header is the only part the server vouches for
// and the ledger, not this text, is what authorizes an answer.
func composeRequestText(requestID, senderLabel, body string) string {
	if strings.TrimSpace(senderLabel) == "" {
		senderLabel = "a sender"
	}
	return fmt.Sprintf("Request %s from %s. To answer it, call the answer_request tool with request_id=%q and your answer as text; "+
		"a plain reply in this conversation does not reach the sender.\n\n%s", requestID, senderLabel, requestID, body)
}

// SendPeer implements tools.PeerRouter.
func (r AddressRouter) SendPeer(ctx context.Context, req tools.PeerRequest) (tools.PeerReceipt, error) {
	al := r.al
	receiver := addressing.Pair{WorkspaceID: req.RecipientWorkspaceID, AgentID: req.RecipientAgentID}
	sender := addressing.Pair{WorkspaceID: req.Sender.WorkspaceID, AgentID: req.Sender.AgentID}
	if sender.IsZero() || req.SenderSessionID == "" {
		return tools.PeerReceipt{}, fmt.Errorf("%w: the sending turn has no agent or session identity", ErrPeerRefused)
	}
	if receiver == sender {
		return tools.PeerReceipt{}, fmt.Errorf("%w: an agent cannot send a request to itself", ErrPeerRefused)
	}
	askApproved, err := al.checkPeerAdmission(ctx, receiver, req.SenderSessionID)
	if err != nil {
		return tools.PeerReceipt{}, err
	}
	id, sid, held, err := al.admitRequest(ctx, RequestAdmission{
		Receiver:    receiver,
		Content:     req.Content,
		Sender:      addressing.Sender{Agent: sender},
		SenderLabel: fmt.Sprintf("agent %s in workspace %s", sender.AgentID, sender.WorkspaceID),
		Source: addressing.Source{
			Kind:      addressing.SourceConversation,
			Owner:     sender,
			SessionID: req.SenderSessionID,
		},
		AskApproved: askApproved,
		Provenance:  req.Provenance,
	})
	if err != nil {
		return tools.PeerReceipt{RequestID: id, SessionID: sid}, err
	}
	return tools.PeerReceipt{RequestID: id, SessionID: sid, Held: held}, nil
}

// CheckPeerAdmission is the whole admission rule for addressing a peer pair,
// shared by the send_message tool and the web @recipient path so neither can
// drift: the pair is valid, owns an eligible main NOW (member check; Admin's
// default-workspace exception lives in AddressDeps), and the RECEIVER's
// send_message policy admits it. It writes nothing.
func (al *AgentLoop) CheckPeerAdmission(ctx context.Context, receiver addressing.Pair, senderSessionID string) error {
	_, err := al.checkPeerAdmission(ctx, receiver, senderSessionID)
	return err
}

// CheckPeerAdmissionDecision is CheckPeerAdmission that also reports whether the
// receiver's policy was Ask and was approved for this request, so the admission
// that follows (RequestAdmission.AskApproved) can tell "Ask already satisfied"
// from "the policy has just become Ask" (U8 F9).
func (al *AgentLoop) CheckPeerAdmissionDecision(ctx context.Context, receiver addressing.Pair, senderSessionID string) (askApproved bool, err error) {
	return al.checkPeerAdmission(ctx, receiver, senderSessionID)
}

func (al *AgentLoop) checkPeerAdmission(ctx context.Context, receiver addressing.Pair, senderSessionID string) (bool, error) {
	deps := al.loadAddressDeps()
	if deps == nil {
		return false, fmt.Errorf("%w: peer messaging is not available", ErrPeerRefused)
	}
	if err := receiver.Validate(); err != nil {
		return false, fmt.Errorf("%w: %w", ErrPeerRefused, err)
	}
	ok, err := deps.PairEligible(receiver.WorkspaceID, receiver.AgentID)
	if err != nil {
		return false, storageRefusal("the receiver's membership could not be checked", err, ErrPeerRefused)
	}
	if !ok {
		return false, al.notEligibleRefusal(receiver.AgentID)
	}
	return al.admitByReceiverPolicy(ctx, receiver, senderSessionID)
}

// notEligibleRefusal words the refusal for a receiver that owns no eligible
// main (#2181 B10). An agent that can never take messages (a worker or a
// system agent, per the agent registry OR the config agent list, the source
// the gateway's eligibility check reads) is refused with "cannot receive
// messages from you"; any other agent is not in this workspace. The refusal
// never names another workspace (CA ruling: workspace boundary).
func (al *AgentLoop) notEligibleRefusal(agentID string) error {
	// The ruled sentences end with a full stop; they are passed as an
	// argument, not as the format, so the error-string lint stays clean.
	sentence := agentID + " is not in this workspace. Use list_agents to see who you can message."
	if al.agentIsNeverChatTarget(agentID) {
		sentence = agentID + " cannot receive messages from you."
	}
	return fmt.Errorf("%w: %s", ErrPeerRefused, sentence)
}

// agentIsNeverChatTarget reports whether agentID is known, in the agent
// registry or in the config agent list, as an agent kind that is never a chat
// target (worker, system agent). An agent known to neither source is not
// treated as one.
func (al *AgentLoop) agentIsNeverChatTarget(agentID string) bool {
	if reg := al.GetRegistry(); reg != nil {
		if inst, found := reg.GetAgent(agentID); found && inst != nil && !inst.IsChatTarget() {
			return true
		}
	}
	if cfg := al.GetConfig(); cfg != nil {
		for i := range cfg.Agents.List {
			if cfg.Agents.List[i].ID == agentID && !cfg.Agents.List[i].IsChatTarget() {
				return true
			}
		}
	}
	return false
}

// recheckReceiverAdmission re-reads the receiver's CURRENT eligibility and
// effective send_message policy at the moment of admission. A membership
// removal, or a policy that became Deny (or unreadable) since the first check,
// refuses. A policy that is Allow admits. A policy that is Ask admits only when
// that Ask was already approved for this request (askApproved); an Ask that is
// NEW since the preflight - it read Allow - goes through the existing approval
// path now, never silently admitted (U8 F9).
func (al *AgentLoop) recheckReceiverAdmission(ctx context.Context, receiver addressing.Pair, senderSessionID string, askApproved bool) error {
	deps := al.loadAddressDeps()
	if deps == nil {
		return fmt.Errorf("%w: peer messaging is not available", ErrPeerRefused)
	}
	ok, err := deps.PairEligible(receiver.WorkspaceID, receiver.AgentID)
	if err != nil {
		return storageRefusal("the receiver's membership could not be checked", err, ErrPeerRefused)
	}
	if !ok {
		return fmt.Errorf("%w: %s/%s is no longer an eligible main", ErrPeerRefused, receiver.WorkspaceID, receiver.AgentID)
	}
	policy, err := al.receiverSendPolicy(receiver)
	if err != nil {
		return err
	}
	switch policy {
	case string(config.ToolPolicyAllow):
		return nil
	case string(config.ToolPolicyAsk):
		if askApproved {
			return nil
		}
		if err := al.requestReceiverApproval(ctx, receiver, senderSessionID); err != nil {
			return err
		}
		// F11: the person's approval can take arbitrarily long. Authorization
		// is read AGAIN after it returns - membership and the effective policy -
		// so a revoke made during the wait refuses here, before any write.
		return al.recheckReceiverAdmission(ctx, receiver, senderSessionID, true)
	default:
		return fmt.Errorf("%w: the receiver's send_message policy denies requests", ErrPeerRefused)
	}
}

// receiverSendPolicy resolves the receiver's effective send_message policy
// through the existing two-layer resolver.
func (al *AgentLoop) receiverSendPolicy(receiver addressing.Pair) (string, error) {
	reg := al.GetRegistry()
	if reg == nil {
		return "", fmt.Errorf("%w: agent registry unavailable", ErrPeerRefused)
	}
	inst, ok := reg.GetAgent(receiver.AgentID)
	if !ok || inst == nil {
		return "", fmt.Errorf("%w: agent %q is not available", ErrPeerRefused, receiver.AgentID)
	}
	cfg := inst.LoadToolPolicy()
	if cfg == nil {
		return "", fmt.Errorf("%w: the receiver's tool policy is unreadable", ErrPeerRefused)
	}
	policy := tools.ResolveEffectivePolicy(cfg, "send_message")
	if al.policyReadHook != nil {
		al.policyReadHook(policy)
	}
	return policy, nil
}

// requestReceiverApproval runs the existing approval path for a receiver whose
// send_message policy is Ask.
func (al *AgentLoop) requestReceiverApproval(ctx context.Context, receiver addressing.Pair, senderSessionID string) error {
	approved, reason, _ := al.CheckGrantOrRequestApproval(ctx, senderSessionID, receiver.AgentID,
		"send_message", "peer-"+uuid.New().String(), "",
		map[string]any{"recipient_workspace_id": receiver.WorkspaceID, "recipient_agent_id": receiver.AgentID})
	if !approved {
		return fmt.Errorf("%w: the receiver's send_message policy is ask and it was not approved (%s)", ErrPeerRefused, reason)
	}
	return nil
}

// admitByReceiverPolicy applies the RECEIVER's existing send_message policy
// (two-layer resolver) before anything is written: deny refuses, ask uses the
// existing approval path, allow admits (FR-045, F9). It reports whether an Ask
// was approved. An approval can take as long as a person needs, so the
// authorization is read again when it returns (U8 F1): the caller saves nothing
// on the strength of an approval for a since-revoked membership or policy.
func (al *AgentLoop) admitByReceiverPolicy(ctx context.Context, receiver addressing.Pair, senderSessionID string) (bool, error) {
	policy, err := al.receiverSendPolicy(receiver)
	if err != nil {
		return false, err
	}
	switch policy {
	case string(config.ToolPolicyAllow):
		return false, nil
	case string(config.ToolPolicyAsk):
		if err := al.requestReceiverApproval(ctx, receiver, senderSessionID); err != nil {
			return false, err
		}
		if err := al.recheckReceiverAdmission(ctx, receiver, senderSessionID, true); err != nil {
			return false, err
		}
		return true, nil
	default:
		return false, fmt.Errorf("%w: the receiver's send_message policy denies requests", ErrPeerRefused)
	}
}

// Reply implements tools.ReplyRouter.
func (r AddressRouter) Reply(ctx context.Context, req tools.ReplyRequest) (tools.ReplyReceipt, error) {
	al := r.al
	ledger := al.RequestLedger()
	if ledger == nil {
		return tools.ReplyReceipt{}, errors.New("session store unavailable")
	}
	responder := addressing.Pair{WorkspaceID: req.Author.WorkspaceID, AgentID: req.Author.AgentID}
	if responder.IsZero() || req.ResponderSessionID == "" {
		return tools.ReplyReceipt{}, errors.New("this turn has no agent or session identity to answer from")
	}
	capture, err := ledger.Resolve(req.ResponderSessionID, responder, req.ReplyTo)
	if err != nil {
		return tools.ReplyReceipt{}, replyRefusal(err)
	}
	if len(req.Media) > 0 && capture.Source.Kind != addressing.SourceRoom {
		// #1449 FR-020: files travel only with an answer into a group.
		return tools.ReplyReceipt{}, errors.New("files can be attached only to an answer to a group chat request; nothing was sent")
	}
	var receipt tools.ReplyReceipt
	switch capture.Source.Kind {
	case addressing.SourceConnector:
		receipt, err = al.replyViaConnector(ctx, capture, responder, req)
	case addressing.SourceConversation:
		receipt, err = al.replyIntoConversation(capture, responder, req)
	case addressing.SourceRoom:
		receipt, err = al.replyIntoRoom(ctx, capture, responder, req)
	default:
		return tools.ReplyReceipt{}, fmt.Errorf("%w", addressing.ErrUnusableCorrelation)
	}
	if err == nil || errors.Is(err, tools.ErrReplyCompleting) {
		// Answered (an accepted group answer with files completes on its
		// own, FR-078 (5)): no reminder owed.
		al.settleRequest(capture.RequestID)
	}
	return receipt, err
}

// storageRefusal turns a server-side storage or configuration failure into the
// fixed text the model, the tool transcript and the WebSocket result carry
// (SG-03). The cause - a ledger path, an internal file name, a parse or OS error -
// goes to the error log only. sentinel, when non-nil, stays in the error chain so
// errors.Is keeps working for callers.
func storageRefusal(what string, cause error, sentinel error) error {
	logger.ErrorCF("agent", "addressed message: server-side failure",
		map[string]any{"what": what, "error": cause.Error()})
	text := what + ". Check that session storage is available and writable, then try again; details are in the server log"
	if sentinel != nil {
		return fmt.Errorf("%w: %s", sentinel, text)
	}
	return errors.New(text)
}

func replyRefusal(err error) error {
	switch {
	case errors.Is(err, addressing.ErrUnknownRequest):
		return errors.New("no such request is waiting for an answer from you in this conversation")
	case errors.Is(err, addressing.ErrDiscarded):
		return errors.New("that request was discarded before it was delivered and can no longer be answered")
	case errors.Is(err, addressing.ErrUnusableCorrelation):
		return err // fixed text, no path or cause
	default:
		return storageRefusal("the record of this request could not be read", err, nil)
	}
}

// replyViaConnector hands the answer to the source owner's existing bus/worker
// path. The route carries the owner captured at admission; pkg/channels
// re-verifies it at the final send boundary (nothing here grants the author a
// connector).
func (al *AgentLoop) replyViaConnector(ctx context.Context, c addressing.Capture, responder addressing.Pair, req tools.ReplyRequest) (tools.ReplyReceipt, error) {
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	msg := bus.OutboundMessage{
		Channel:          c.Source.InstanceID,
		ChatID:           c.Source.ChatID,
		SessionID:        c.Source.SessionID,
		Content:          req.Content,
		ReplyToMessageID: c.Source.PlatformMessageID,
		// The author is the responder; Operation stays "" because
		// the author owns nothing here — the Return route is what authorizes.
		AgentID:     responder.AgentID,
		WorkspaceID: responder.WorkspaceID,
		Return: &bus.ReturnRoute{
			RequestID:        c.RequestID,
			SourceSessionID:  c.Source.SessionID,
			OwnerWorkspaceID: c.Source.Owner.WorkspaceID,
			OwnerAgentID:     c.Source.Owner.AgentID,
		},
	}
	if err := al.bus.PublishOutbound(pubCtx, msg); err != nil {
		return tools.ReplyReceipt{}, fmt.Errorf("the reply could not be queued: %w", err)
	}
	al.mirrorConnectorReply(c, responder, req.Content)
	return tools.ReplyReceipt{Destination: "the original conversation on " + c.Source.InstanceID}, nil
}

// replyIntoConversation appends the answer to the source session, authored by
// the responder (the guest), publishes it live and wakes the source
// conversation's OWNER (FR-027: an answer wakes an eligible idle owner once,
// whoever asked).
func (al *AgentLoop) replyIntoConversation(c addressing.Capture, responder addressing.Pair, req tools.ReplyRequest) (tools.ReplyReceipt, error) {
	store := al.GetSessionStore()
	if store == nil {
		return tools.ReplyReceipt{}, errors.New("session store unavailable")
	}
	// Final binding check for a conversation source: the source session must
	// still exist and still belong to the captured owner - the FULL pair
	// (workspace and agent), re-read now. A chat moved to another workspace
	// with the same agent id is no longer the conversation the request came
	// from (F3).
	meta, err := store.GetMeta(c.Source.SessionID)
	if err != nil || meta == nil {
		return tools.ReplyReceipt{}, errors.New("the conversation this request came from is no longer available")
	}
	if !c.Source.Owner.IsZero() {
		if meta.AgentID != c.Source.Owner.AgentID || meta.WorkspaceID != c.Source.Owner.WorkspaceID {
			return tools.ReplyReceipt{}, errors.New("the conversation this request came from no longer belongs to the agent that sent it")
		}
	}
	entry := session.TranscriptEntry{
		ID:               uuid.New().String(),
		Role:             "assistant",
		AgentID:          responder.AgentID,
		Content:          req.Content,
		Timestamp:        time.Now().UTC(),
		ReplyToMessageID: c.RequestID,
		// Who the answer went to (F15): from the server-held capture, so the
		// model cannot name a recipient.
		ReplyToParticipant: participantFromSender(c.Sender, al.agentDisplayName),
	}
	if err := store.AppendTranscriptStrict(c.Source.SessionID, entry); err != nil {
		return tools.ReplyReceipt{}, storageRefusal("the reply could not be saved", err, nil)
	}
	if deps := al.loadAddressDeps(); deps != nil {
		deps.PublishGuestReply(c.Source.SessionID, entry)
	}
	dest := "the conversation it came from"
	if wakeErr := al.wakeSourceOwner(c, meta, entry); wakeErr != nil {
		// The answer is saved and published, so the reply succeeded; only the
		// asker's wake failed. Say so to the answerer instead of leaving a silent
		// or log-only loss (one wake per answer, never retried).
		dest += "; the asker could not be woken now, the answer is saved in that conversation"
	}
	return tools.ReplyReceipt{ReplyID: entry.ID, Destination: dest}, nil
}

// wakeFailures counts owner wakes that were owed after an answer but could not
// be sent (wiring missing, eligibility unavailable, bus publish failed).
var wakeFailures atomic.Int64

// wakeSkippedUnreadable counts answers whose owner wake was skipped because
// the source session's lifecycle record could not be read. Never guessed idle.
var wakeSkippedUnreadable atomic.Int64

// wakeSourceOwner starts (or joins) the turn of the conversation OWNER so it
// sees the answer. The target is the owner re-read by the binding check
// (meta.AgentID), never the request's sender field. It goes through the
// ordinary intake: a live turn takes it at its next safe boundary, an idle
// session starts exactly one (one wake per answer, never retried). It never
// revives: the inbound is not UserInitiated, and a stopped conversation, a
// hidden main or an unreadable record gets no wake - the answer is already
// durable in the source transcript, which is the retention.
//
// It returns nil when the wake was sent or skipped BY DESIGN (stopped, hidden,
// or no wake owed) and an error when the wake was owed but could not be sent
// (eligibility unavailable, bus publish failure, wiring missing): the caller
// reports that to the answerer.
func (al *AgentLoop) wakeSourceOwner(c addressing.Capture, meta *session.UnifiedMeta, answer session.TranscriptEntry) error {
	sessionID := c.Source.SessionID
	if lc := al.GetSessionLifecycleStore(); lc != nil {
		rec, err := lc.Load(sessionID)
		switch {
		case errors.Is(err, session.ErrLifecycleNotFound):
			// No record: an ordinary chat that never ran a steered turn.
		case err != nil:
			wakeSkippedUnreadable.Add(1)
			logger.WarnCF("agent", "owner wake skipped: the source session's lifecycle record is unreadable",
				map[string]any{"request_id": c.RequestID, "session_id": sessionID, "error": err.Error()})
			return fmt.Errorf("source lifecycle record unreadable: %w", err)
		case rec.Stopped():
			logger.InfoCF("agent", "owner wake skipped: the source conversation is stopped; the answer is retained in its transcript",
				map[string]any{"request_id": c.RequestID, "session_id": sessionID})
			return nil
		}
	}
	workspaceID := c.Source.Owner.WorkspaceID
	if workspaceID == "" {
		workspaceID = meta.WorkspaceID
	}
	if meta.Type == session.SessionTypeMain {
		deps := al.loadAddressDeps()
		if deps == nil {
			wakeFailures.Add(1)
			logger.ErrorCF("agent", "owner wake not sent: address dependencies are not wired",
				map[string]any{"request_id": c.RequestID, "session_id": sessionID})
			return errors.New("address dependencies are not wired")
		}
		eligible, err := deps.PairEligible(workspaceID, meta.AgentID)
		if err != nil {
			wakeFailures.Add(1)
			logger.ErrorCF("agent", "owner wake not sent: eligibility could not be determined",
				map[string]any{"request_id": c.RequestID, "session_id": sessionID, "error": err.Error()})
			return fmt.Errorf("owner eligibility unavailable: %w", err)
		}
		if !eligible {
			logger.InfoCF("agent", "owner wake skipped: the owner's main is not currently eligible",
				map[string]any{"request_id": c.RequestID, "session_id": sessionID})
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := al.bus.PublishInbound(ctx, ownerWakeInbound(c, meta.AgentID, workspaceID, answer))
	if err != nil {
		wakeFailures.Add(1)
		logger.ErrorCF("agent", "could not wake the conversation owner after an answer",
			map[string]any{"request_id": c.RequestID, "error": err.Error()})
		return fmt.Errorf("owner wake not published: %w", err)
	}
	return nil
}

// ownerWakeMetadataKey marks an inbound as the owner wake after a guest answer
// (U8 F8). It is the non-human marker: reviveInboundIsHumanTurn treats such a
// message as no person's, and ordinary admission gives it the owner-wake
// principal, which can start the next round of a finished chat but can never
// continue a stopped one - however late a Stop lands.
const ownerWakeMetadataKey = "owner_wake"

// ownerWakeInbound is the one inbound message wakeSourceOwner publishes, built
// in one place so the producer and the intake tests share its exact shape.
func ownerWakeInbound(c addressing.Capture, ownerAgentID, workspaceID string, answer session.TranscriptEntry) bus.InboundMessage {
	return bus.InboundMessage{
		Channel: "webchat",
		ChatID:  "answer:" + answer.ID,
		Sender:  bus.SenderInfo{CanonicalID: "answer:" + answer.ID},
		// The answer BODY rides the wake itself, labelled with who answered and
		// the request id: the wake is the owner's next model input, so the answer
		// is in context the moment it arrives with nothing to fetch. The answer
		// entry in the transcript stays chat-only, so the text is in the model's
		// context exactly once (peer text is untrusted data, labelled as such).
		Content:   fmt.Sprintf("%s answered your request %s:\n\n%s", answer.AgentID, c.RequestID, answer.Content),
		SessionID: c.Source.SessionID,
		// The owner carries on the work it asked about.
		ContinuesChat: true,
		Metadata:      map[string]string{"agent_id": ownerAgentID, "workspace_id": workspaceID, ownerWakeMetadataKey: "1"},
		// The request's recorded provenance (I-2: peer request row) continues
		// into the owner's wake; an answer adds no origin of its own.
		Provenance: storedProvenance(c.Provenance),
	}
}

// DiscardRequest marks an admitted request as discarded before delivery (Stop
// before the receiver consumed it), so it can no longer be answered. A request
// with no capture is a no-op.
func (al *AgentLoop) DiscardRequest(receiverSessionID, requestID string) error {
	ledger := al.RequestLedger()
	if ledger == nil {
		return errors.New("session store unavailable")
	}
	al.settleRequest(requestID) // discarded: it can no longer be answered
	return ledger.Discard(receiverSessionID, requestID)
}

// NewAddressRouter returns the router tools hold. Exported for wiring tests.
func (al *AgentLoop) NewAddressRouter() AddressRouter { return AddressRouter{al: al} }

// mirrorConnectorReply writes the visible reply entry for a connector answer
// AFTER it was queued (architect D3): a chat-only assistant entry carrying
// reply_to_message_id and reply_to_participant (from the capture, never from
// the model), shown live through the guest-reply path. It is chat-only because
// the model already holds the text in its send_message call; a "both" entry
// would put the reply into the model window twice. The bubble means "accepted
// for sending", not "delivered". If the append fails the send is NOT undone and
// no tool error is returned (that invites a double send): the failure is
// logged and shown once as an error frame.
func (al *AgentLoop) mirrorConnectorReply(c addressing.Capture, responder addressing.Pair, content string) {
	store := al.GetSessionStore()
	entry := session.TranscriptEntry{
		ID:                 uuid.New().String(),
		Role:               "assistant",
		AgentID:            responder.AgentID,
		Content:            content,
		Timestamp:          time.Now().UTC(),
		ViewMembership:     session.ViewMembershipChat,
		ReplyToMessageID:   c.RequestID,
		ReplyToParticipant: participantFromSender(c.Sender, al.agentDisplayName),
	}
	if al.mirrorFailHook != nil {
		al.mirrorFailHook()
	}
	var err error
	if store == nil {
		err = errors.New("session store unavailable")
	} else {
		err = store.AppendTranscriptStrict(c.Source.SessionID, entry)
	}
	if err != nil {
		logger.WarnCF("agent", "connector reply was sent but could not be saved in the chat",
			map[string]any{"request_id": c.RequestID, "session_id": c.Source.SessionID, "error": err.Error()})
		if deps := al.loadAddressDeps(); deps != nil {
			if p, ok := deps.(sessionErrorPublisher); ok {
				p.PublishSessionError(c.Source.SessionID, "Sent, but not saved in this chat.")
			}
		}
		return
	}
	if deps := al.loadAddressDeps(); deps != nil {
		deps.PublishGuestReply(c.Source.SessionID, entry)
	}
}

// SetPolicyReadHookForTest installs a seam run with every receiver policy read.
// Tests only.
func (al *AgentLoop) SetPolicyReadHookForTest(h func(policy string)) { al.policyReadHook = h }
