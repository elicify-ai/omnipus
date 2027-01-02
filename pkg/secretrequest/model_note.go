package secretrequest

import (
	"sort"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// ModelNote is a value-free snapshot for one authenticated chat input. Its
// acknowledgement identifies only the terminal records in this exact snapshot.
type ModelNote struct {
	Text    string
	scope   modelNoteScope
	endings []string
}

type modelNoteScope struct{ sessionID, agentID, owner string }

func (s modelNoteScope) matches(rec Record) bool {
	return s.sessionID != "" && s.agentID != "" && s.owner != "" &&
		rec.Card.SessionId == s.sessionID && rec.Card.ActingAgentId == s.agentID && rec.Owner == s.owner && !IsSignInStep(rec)
}

// ModelNoteForChat is deliberately narrower than the UI snapshot: a root
// chat's agent must not learn about a helper's card, or an ownerless card.
func (r *Registry) ModelNoteForChat(sessionID, agentID, owner string) (ModelNote, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.initErr != nil {
		// The gateway logs failed recovery at startup. Do not report partial
		// card state or let it block an ordinary chat message.
		return ModelNote{}, nil
	}
	scope := modelNoteScope{sessionID, agentID, owner}
	var records []Record
	for _, rec := range r.entries {
		if scope.matches(rec) && !rec.ModelNoteTold && modelNoteStatus(rec.Card.State) != "" {
			records = append(records, rec)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Card.UpdatedAt == records[j].Card.UpdatedAt {
			return records[i].Card.RequestId < records[j].Card.RequestId
		}
		return records[i].Card.UpdatedAt < records[j].Card.UpdatedAt
	})
	note := ModelNote{scope: scope}
	var lines []string
	for _, rec := range records {
		lines = append(lines, "Note from Omnipus: "+modelNoteCard(rec)+" "+modelNoteStatus(rec.Card.State))
		if rec.Card.State != "pending" {
			note.endings = append(note.endings, rec.Card.RequestId)
		}
	}
	note.Text = strings.Join(lines, "\n")
	return note, nil
}

// AcknowledgeModelNote marks only the endings included in the request that
// produced the final answer. A failed write restores their unread state.
func (r *Registry) AcknowledgeModelNote(note ModelNote) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var previous []Record
	for _, id := range note.endings {
		rec := r.entries[id]
		if note.scope.matches(rec) && unreadModelEnding(rec) {
			previous = append(previous, rec)
			rec.ModelNoteTold = true
			r.entries[id] = rec
		}
	}
	if len(previous) == 0 {
		return nil
	}
	if err := r.persistLocked(note.scope.sessionID); err != nil {
		for _, rec := range previous {
			r.entries[rec.Card.RequestId] = rec
		}
		return &storageFaultError{message: "The secure card update could not be marked as read; " + repairSessionStorage, cause: err}
	}
	return nil
}

func unreadModelEnding(rec Record) bool {
	return rec.Owner != "" && !IsSignInStep(rec) && !rec.ModelNoteTold &&
		rec.Card.State != "pending" && modelNoteStatus(rec.Card.State) != ""
}

// modelNoteOnlyRecord keeps just what is needed to tell the model later.
func modelNoteOnlyRecord(rec Record) Record {
	saved := Record{Owner: rec.Owner, ModelNoteOnly: true, Card: gen.SessionStateSecretRequest{
		RequestId: rec.Card.RequestId, SessionId: rec.Card.SessionId, ActingAgentId: rec.Card.ActingAgentId,
		State: rec.Card.State, UpdatedAt: rec.Card.UpdatedAt, Recipient: gen.SecretRecipientDisplay{Kind: rec.Card.Recipient.Kind},
	}}
	if isWebsiteLogin(rec) {
		saved.Recipients = []credentials.CardRecipient{{Kind: credentials.KindWebsiteLogin, Site: rec.Recipients[0].Site}}
	}
	return saved
}

func modelNoteStatus(state string) string {
	switch state {
	case "pending":
		return "is still open."
	case "cancelled":
		return "was cancelled by the person. Nothing was stored."
	case "stopped":
		return "was closed when the session was stopped. Nothing was stored."
	case "interrupted":
		return "was closed when Omnipus restarted. Nothing was stored."
	case "refused":
		return "was closed because Omnipus could not accept it. Nothing was stored."
	case "expired":
		return "expired. Nothing was stored."
	default: // submitted and unknown states are not non-submit endings
		return ""
	}
}

func modelNoteCard(rec Record) string {
	if isWebsiteLogin(rec) {
		if site, err := credentials.WebsiteOf(rec.Recipients[0].Site); err == nil {
			return "the login card for " + site
		}
		return "the website login card"
	}
	switch rec.Card.Recipient.Kind {
	case "provider_key":
		return "the secure card for an API key"
	case "mcp_env":
		return "the secure card for a tool server credential"
	case "channel_credential":
		return "the secure card for a channel credential"
	case credentials.KindAgentPrivate:
		return "the secure card for a private variable"
	case credentials.KindProgram:
		return "the secure card for a program token"
	default:
		return "the secure card"
	}
}
