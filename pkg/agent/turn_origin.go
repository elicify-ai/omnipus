// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// requestSenderAgentMetadataKey names the agent that sent a peer request on
// the request's owner wake, so the receiving turn's origin is that peer.
const requestSenderAgentMetadataKey = "request_sender_agent"

// inputOrigin is who one consumed input came from (omnipus-system-agent §6.18).
type inputOrigin struct {
	channelPerson string // display name of a channel person
	connection    string // the connection (channel instance) it arrived on
	peerAgentID   string // the agent that sent a peer request
	gatewayUser   string // the signed-in person who sent it (bus.InboundMessage.GatewayUserID)
	channel       string // the inbound message's channel, for an error reply (#2181 2(b))
	chatID        string // the inbound message's chat, for an error reply (#2181 2(b))
	// Also travels with queued web input into the request that consumes it.
	secretCardWriter secretCardWriter
	// approval retains the ranked room-aware approval provenance alongside
	// the channel provenance used by secret policy. Private, never wire data.
	approval     approvalOrigin
	provenance   joborigin.Value
	webPerson    bool
	cardResume   bool
	helperReport bool
	ownerNotice  bool // non-human notice delivered on the ordinary owner-wake route
}

// inboundInputOrigin derives an input's origin from the inbound message. A
// message from a channel adapter carries its instance (bus.InboundMessage
// .InstanceID, set only by the adapters' single publication point); a peer
// request's owner wake carries the sending agent.
func inboundInputOrigin(msg bus.InboundMessage) inputOrigin {
	o := inputOrigin{
		provenance:   msg.Provenance,
		webPerson:    msg.WebPersonMessage,
		cardResume:   msg.CardResume || inboundMetadata(msg, secretResumeMetadataKey) != "",
		helperReport: msg.HelperReport,
		ownerNotice: !msg.UserInitiated && msg.Metadata[ownerWakeMetadataKey] != "" && (msg.Metadata[connectorReplyRefusalMetadataKey] != "" ||
			msg.Metadata[requestReminderMetadataKey] != "" || msg.Metadata[workspaceSetupOfferMetadataKey] != ""),
		gatewayUser: strings.TrimSpace(msg.GatewayUserID),
		channel:     msg.Channel,
		chatID:      msg.ChatID,
	}
	if msg.Channel == "webchat" && msg.OperatorPrompt {
		o.secretCardWriter = secretCardWriter{owner: msg.GatewayUserID, present: true}
	}
	if conn := strings.TrimSpace(msg.InstanceID); conn != "" {
		o.connection = conn
		o.channelPerson = firstNonBlank(msg.Sender.DisplayName, msg.Sender.Username, msg.Sender.CanonicalID, msg.Peer.ID)
		if o.channelPerson == "" {
			o.channelPerson = "a person"
		}
	}
	if msg.Metadata != nil {
		o.peerAgentID = strings.TrimSpace(msg.Metadata[requestSenderAgentMetadataKey])
	}
	return o
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// recordInto adds this input to a turn's origin.
func (o inputOrigin) recordInto(al *AgentLoop, origin *tools.TurnOrigin) {
	if o.channelPerson != "" {
		origin.AddChannelPerson(o.channelPerson, o.connection)
	}
	if o.peerAgentID != "" {
		name := al.agentDisplayName(addressing.Pair{AgentID: o.peerAgentID})
		if name == "" {
			name = o.peerAgentID
		}
		origin.AddPeer(name)
	}
}

func keepsLaunchOrigin(opts *processOptions) bool {
	return opts.SteeredSessionID != "" || (opts.executionDisposition != nil && opts.executionDisposition.helperOrigin != nil)
}

// recordTurnInputs starts a job or continues the same admission from saved
// inputs. A wake without its own origin uses the conversation's last job.
func (al *AgentLoop) recordTurnInputs(ts *turnState) {
	opts := &ts.opts
	own, queued := opts.InputOrigin, opts.ConsumedInputOrigins
	if d := opts.executionDisposition; d != nil && d.helperOrigin != nil && !own.cardResume {
		own.provenance = *d.helperOrigin
	}
	keepsLaunch := keepsLaunchOrigin(opts)
	if own.provenance == "" && !own.cardResume && !own.helperReport && !keepsLaunch {
		switch {
		case opts.systemWake || own.ownerNotice || (opts.executionDisposition != nil && len(queued) > 0):
			own.provenance = al.wakeProvenance(ts.transcriptSessionID).OrWeb()
		case opts.UserMessage == "" && len(queued) > 0:
			own, queued = queued[0], queued[1:]
		}
	}
	own.recordInto(al, ts.origin)
	for _, input := range queued {
		input.recordInto(al, ts.origin)
		if input.webPerson && !keepsLaunch {
			own.provenance = joborigin.Web
		}
	}
	al.setJobOrigin(ts, own.provenance)
}

// recordConsumedInputOrigins adds the origins of steering inputs the running
// turn on scope is consuming, so a channel person's message read mid-turn
// makes that turn channel-triggered (§6.18: "any input"). A delegate
// instruction consumed mid-turn by a steered turn also applies its writer's
// current job origin: the turn's commands from here on run under it (the
// record itself was already replaced when the instruction was accepted, so
// the next turn reads it from there).
func (al *AgentLoop) recordConsumedInputOrigins(scope string, items []steeringQueueItem) {
	v, ok := al.activeTurnStates.Load(scope)
	if !ok {
		return
	}
	ts, ok := v.(*turnState)
	if !ok || ts == nil {
		return
	}
	web := false
	for _, item := range items {
		item.origin.recordInto(al, ts.origin)
		web = web || item.origin.webPerson
		if item.leadInstruction && item.origin.provenance != "" && keepsLaunchOrigin(&ts.opts) &&
			ts.origin.Provenance() != item.origin.provenance {
			al.setJobOrigin(ts, item.origin.provenance)
		}
	}
	if web && !keepsLaunchOrigin(&ts.opts) && ts.origin.Provenance() != joborigin.Web {
		al.setJobOrigin(ts, joborigin.Web)
	}
}

// approvalFor preserves a captured room-aware origin, or derives the matching
// channel/peer approval label for an input admitted through the inbound path.
func (o inputOrigin) approvalFor(al *AgentLoop) approvalOrigin {
	if o.approval.Label != "" || o.approval.none || o.approval.mixed || o.approval.RoomRef != nil {
		return o.approval
	}
	origin := tools.NewTurnOrigin()
	o.recordInto(al, origin)
	// An input with no label (a message typed in the agent's own chat, a
	// task) is still an input: merging it drops a group reference (D23). It
	// ranks as web, so a later peer or channel label still applies (§6.18).
	label := origin.Label()
	class := originWeb
	switch {
	case origin.ChannelTriggered():
		class = originChannel
	case label != "":
		class = originPeer
	}
	return approvalOrigin{Label: label, Class: class}
}
