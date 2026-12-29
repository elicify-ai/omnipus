// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package secretrequest owns the value-free secret-card lifecycle. Values
// exist only during Submit and in the encrypted credential store thereafter.
package secretrequest

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/childenv"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/google/uuid"
)

const MaxPending = 64
const MaxTerminalPerSession = 32

// Record is internal session metadata. It NEVER holds a submitted value.
type Record struct {
	Card          gen.SessionStateSecretRequest `json:"card"`
	Input         Input                         `json:"input"`
	Recipients    []credentials.CardRecipient   `json:"recipients"`
	Owner         string                        `json:"owner"`
	ChatID        string                        `json:"chat_id"`
	ReasonCode    string                        `json:"reason_code,omitempty"`
	ResumeStopped bool                          `json:"resume_stopped,omitempty"`
	// ProgramName is the display name of a program card's program when the
	// card was raised, for its continuation text (FR-051).
	ProgramName string `json:"program_name,omitempty"`
	// RaisedFromOrigin is the provenance of the turn that raised the card,
	// as its origin strings; the continuation after submit resumes with it.
	// Empty means unresolved (fail closed). Server-side only: never on Card.
	RaisedFromOrigin []string `json:"raised_from_origin,omitempty"`
	ModelNoteTold    bool     `json:"model_note_told,omitempty"`
	ModelNoteOnly    bool     `json:"model_note_only,omitempty"` // aged out of card history, still owed to the model
}

// Options supplies live dependencies; reload never leaves a stale config or
// credential store captured on an executable tool.
type Options struct {
	Sessions    *session.UnifiedStore
	Config      func() *config.Config
	Credentials func() (*credentials.Store, error)
	// RecoveryCredentials reports ErrRecoveryStoreAbsent for a fresh install;
	// boot reconciliation must not create credentials or a key just to sweep.
	RecoveryCredentials func() (*credentials.Store, error)
	Stopped             func(string) (bool, error)
	// StopChat names the chat whose stop mark is asked beside that of a card's
	// own session: the root chat the card stands in or, for a card of a task's
	// run that stands in another chat, the run's own chat. Nil means the root.
	StopChat func(owner, root string) string
	// AttendedTaskChat names the person's chat for an attended task run.
	AttendedTaskChat func(sessionID string) string
	Resume           func(Record) error
	Audit            func(Record, string)
	// PublishProgram stores a program card's token through the Programs
	// service, which commits it with the card receipt and starts the account
	// check (FR-051). It returns the generation the commit created. When it
	// is nil the token is committed to the store directly, with no check.
	PublishProgram func(programID, value string, receipt *credentials.CardReceipt) (int64, error)
}

// Registry serializes admission, Stop, submit and recovery. Session metadata
// is durable; the encrypted store receipt is the submission commit fact.
type Registry struct {
	mu        sync.Mutex
	opts      Options
	entries   map[string]Record
	sink      func(Record)
	inFlight  map[string]bool
	initErr   error
	recovered bool
	// receiptRetry holds receipts of terminal requests that retention already
	// removed from published session state but whose encrypted-store receipt
	// cleanup failed (request id -> session id). It is retried on later state
	// operations; a restart retries it through the full-inventory orphan sweep.
	receiptRetry map[string]string
	// vetoPending holds submitted requests whose explicit-Stop veto is set in
	// memory but whose publication failed (request id -> true). The next Stop
	// retries the publication instead of treating the cached flag as durable
	// (gate r1 SFH T2-SF-08).
	vetoPending map[string]bool
	// signIns are the open sign-in cards by request id. signInPause holds, for
	// a chat whose last one ended without an answer, how it ended: no further
	// card there until the person has written.
	signIns     map[string]*SignInCard
	signInPause map[string]SignInEnd
	closing     bool     // Omnipus is shutting down
	interrupted []string // the cards that a restart ended
}

func NewRegistry(opts Options) *Registry {
	return &Registry{opts: opts, entries: make(map[string]Record), inFlight: make(map[string]bool),
		receiptRetry: make(map[string]string), vetoPending: make(map[string]bool),
		signIns: make(map[string]*SignInCard), signInPause: make(map[string]SignInEnd)}
}

func (r *Registry) SetSink(sink func(Record)) {
	r.mu.Lock()
	r.sink = sink
	r.mu.Unlock()
}

// SetProgramPublisher binds the Programs service that stores a program card's
// token and starts its account check (FR-051).
func (r *Registry) SetProgramPublisher(publish func(programID, value string, receipt *credentials.CardReceipt) (int64, error)) {
	r.mu.Lock()
	r.opts.PublishProgram = publish
	r.mu.Unlock()
}

// RequestError is a value-free HTTP refusal. State is supplied for a 409 so a
// client never guesses whether a request was submitted.
type RequestError struct {
	Status  int
	Message string
	State   *gen.SecretRequestState
}

func (e *RequestError) Error() string { return e.Message }

func failure(status int, text string) error { return &RequestError{Status: status, Message: text} }

func (r *Registry) conflict(rec Record, text string) error {
	state := State(rec)
	return &RequestError{Status: http.StatusConflict, Message: text, State: &state}
}

// Create is called only from the authenticated turn context, not from REST.
// The server derives agent, account, workspace and root session itself.
// raisedFrom is the raising turn's provenance as origin strings, stored as
// Record.RaisedFromOrigin; none leaves the continuation unresolved.
func (r *Registry) Create(ctx context.Context, sessionID, agentID, chatID, originLabel string, in Input, raisedFrom ...string) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.createLocked(ctx, sessionID, agentID, chatID, originLabel, in, raisedFrom...)
}

func (r *Registry) createLocked(ctx context.Context, sessionID, agentID, chatID, originLabel string, in Input, raisedFrom ...string) (Record, error) {
	if r.initErr != nil {
		return Record{}, errors.New("secret requests are unavailable: saved state could not be read")
	}
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	if in.Variable != "" {
		// A malformed or protected name is refused with its rule before any
		// session or pending-card state is consulted (US-7 AS-5).
		if err := childenv.CheckPrivateVariableName(in.Variable); err != nil {
			return Record{}, err
		}
	}
	if r.opts.Sessions == nil || r.opts.Config == nil {
		return Record{}, errors.New("secret request service is unavailable")
	}
	if cleanupErr := r.reconcilePendingLocked(); cleanupErr != nil {
		return Record{}, errors.New("secret request state could not be reconciled")
	}
	meta, err := r.opts.Sessions.GetMeta(sessionID)
	if err != nil || meta.AgentID != agentID {
		return Record{}, errors.New("secret request session is unavailable")
	}
	ancestry, err := r.opts.Sessions.ResolveInteractionContext(sessionID)
	if err != nil {
		return Record{}, errors.New("secret request root session could not be resolved")
	}
	ownLoginChat := in.Website != "" && r.loginCardInOwnTaskChat(sessionID, ancestry)
	if parentAsks(sessionID, ancestry) && in.SignInSite == "" && !ownLoginChat {
		return Record{}, errors.New("ask your parent to request a secret")
	}
	if ancestry.RootType != session.SessionTypeChat && ancestry.RootType != session.SessionTypeMain {
		return Record{}, errNoWebChat
	}
	cfg := r.opts.Config()
	name := agentName(cfg, agentID)
	if name == "" || len([]rune(name)) > 128 {
		return Record{}, errors.New("acting agent is unavailable or has an invalid display name")
	}
	if len([]rune(in.Purpose)) == 0 || len([]rune(in.Purpose)) > 500 || !utf8.ValidString(in.Purpose) {
		return Record{}, errors.New("purpose must contain 1–500 characters")
	}
	pending := 0
	for _, existing := range r.entries {
		if existing.Card.State != "pending" {
			continue
		}
		pending++
		if existing.Card.SessionId == sessionID {
			return Record{}, errCardPending
		}
	}
	if pending >= MaxPending {
		return Record{}, errors.New("too many pending secret requests")
	}
	if r.opts.Stopped != nil {
		stopped, stopErr := r.opts.Stopped(sessionID)
		if stopErr != nil || stopped {
			return Record{}, errors.New("secret request session is stopped or unavailable")
		}
	}
	if in, err = r.privateOwnerPairLocked(cfg, agentID, ancestry.WorkspaceID, in); err != nil {
		return Record{}, err
	}
	recipients, fields, display, err := ResolveRecipient(cfg, in)
	if err != nil {
		return Record{}, err
	}
	if in.Variable != "" || in.Website != "" {
		display.Lines = DisplayLines(cfg, r.home(), recipients[0])
	}
	if in.SignInSite != "" {
		display.Lines = append(display.Lines, signInAgentLine(name, r.home(), ancestry.WorkspaceID))
	} else if len(fields) == 0 {
		return Record{}, errors.New("a secure card needs at least one field")
	}
	if len(display.Lines) < 1 || len(display.Lines) > 8 {
		return Record{}, errors.New("recipient cannot be shown on a secure card")
	}
	for _, line := range display.Lines {
		if !utf8.ValidString(line) || len([]rune(line)) < 1 || len([]rune(line)) > 500 {
			return Record{}, errors.New("recipient is too long to show safely on a secure card")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec := Record{Input: in, Recipients: recipients, Owner: ancestry.Owner, ChatID: chatID, Card: gen.SessionStateSecretRequest{
		RequestId: uuid.NewString(), SessionId: sessionID, ActingAgentId: agentID, ActingAgentName: name,
		Purpose: in.Purpose, Fields: fields, Recipient: display, State: "pending", UpdatedAt: now,
	}}
	if len(raisedFrom) > 0 {
		rec.RaisedFromOrigin = append([]string(nil), raisedFrom...)
	}
	if in.Program != "" {
		if entry, found, lerr := programs.Lookup(cfg, in.Program); lerr == nil && found {
			rec.ProgramName = entry.DisplayName
		}
	}
	if ancestry.RootSessionID != sessionID && !ownLoginChat {
		rec.Card.RootSessionId = &ancestry.RootSessionID
	}
	if ancestry.WorkspaceID != "" {
		rec.Card.WorkspaceId = &ancestry.WorkspaceID
	}
	if in.Variable != "" {
		rec.Card.Owner = &struct {
			AgentId     string `json:"agent_id"`
			WorkspaceId string `json:"workspace_id"`
		}{AgentId: in.AgentID, WorkspaceId: in.WorkspaceID}
	}
	if originLabel != "" {
		if runes := []rune(originLabel); len(runes) > 200 {
			originLabel = string(runes[:200])
		}
		rec.Card.OriginLabel = &originLabel
	}
	r.entries[rec.Card.RequestId] = rec
	if err := r.persistLocked(sessionID); err != nil {
		delete(r.entries, rec.Card.RequestId)
		logStorageFault("state_publication", rec.Card.RequestId, sessionID, err, repairSessionStorage)
		return Record{}, &storageFaultError{message: "secret request could not be saved; " + repairSessionStorage, cause: err}
	}
	r.notifyLocked(rec, "requested")
	return cloneRecord(rec), nil
}

// parentAsks reports whether sessionID is a helper that can't raise a card for a
// secret itself: only in a chat with Omnipus may a helper do that.
func parentAsks(sessionID string, chat session.InteractionContext) bool {
	return chat.RootSessionID != sessionID && chat.RootAgentID != "omnipus"
}

// loginCardInOwnTaskChat separates the card's display chat from the main chat
// that vouches for its owner. Only a task directly attached to its own main
// chat, with a person answering in the run's chat, gets this placement.
func (r *Registry) loginCardInOwnTaskChat(sessionID string, chat session.InteractionContext) bool {
	if chat.RootType != session.SessionTypeMain || r.opts.AttendedTaskChat == nil {
		return false
	}
	meta, err := r.opts.Sessions.GetMeta(sessionID)
	if err != nil || meta.Type != session.SessionTypeTask || meta.ParentSessionID != chat.RootSessionID || meta.AgentID != chat.RootAgentID {
		return false
	}
	mainID, err := session.MainSessionID(meta.WorkspaceID, meta.AgentID)
	return err == nil && mainID == chat.RootSessionID && r.opts.AttendedTaskChat(sessionID) == sessionID
}

// ParentAsks reports whether a login request would be refused as a helper's ask.
func (r *Registry) ParentAsks(sessionID string) (bool, error) {
	if r.opts.Sessions == nil {
		return false, errors.New("secret request service is unavailable")
	}
	chat, err := r.opts.Sessions.ResolveInteractionContext(sessionID)
	return err == nil && parentAsks(sessionID, chat) && !r.loginCardInOwnTaskChat(sessionID, chat), err
}

func agentName(cfg *config.Config, id string) string {
	if cfg == nil {
		return ""
	}
	for _, agent := range cfg.Agents.List {
		if agent.ID == id {
			return agent.Name
		}
	}
	return ""
}

// Get checks ownership and current session existence before revealing state.
func (r *Registry) Get(id, owner string) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.getLocked(id, owner)
}

func (r *Registry) getLocked(id, owner string) (Record, error) {
	if r.initErr != nil {
		return Record{}, failure(http.StatusServiceUnavailable, msgStateUnavailable)
	}
	r.retryReceiptMaintenanceLocked()
	if err := r.reconcilePendingLocked(); err != nil {
		return Record{}, failure(http.StatusServiceUnavailable, msgStateUnreconciled)
	}
	rec, ok := r.entries[id]
	if !ok || rec.ModelNoteOnly || (rec.Owner != "" && rec.Owner != owner) {
		return Record{}, failure(http.StatusNotFound, "secret request not found")
	}
	if _, err := r.opts.Sessions.GetMeta(rec.Card.SessionId); err != nil {
		return Record{}, failure(http.StatusNotFound, "secret request not found")
	}
	return cloneRecord(rec), nil
}

// Submit performs every trust check before touching the encrypted store.
func (r *Registry) Submit(id, owner string, input gen.SecretSubmitRequest) (Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, err := r.getLocked(id, owner)
	if err != nil {
		return Record{}, err
	}
	if rec.Card.State != "pending" {
		return rec, r.conflict(rec, "secret request is not pending")
	}
	if checkErr := r.checkRecipientLocked(rec); checkErr != nil {
		return r.refuseLocked(rec, checkErr.Error())
	}
	if card := r.signIns[id]; card != nil {
		return r.answerSignInLocked(card, rec, input)
	}
	if input.Cancel != nil && bool(*input.Cancel) && input.Values == nil {
		return r.finishLocked(rec, "cancelled")
	}
	if input.Cancel != nil || input.Values == nil || len(*input.Values) != len(rec.Card.Fields) {
		r.auditRefusalLocked(rec, "invalid_payload")
		return rec, failure(http.StatusBadRequest, "submit exactly the requested fields, or cancel")
	}
	// Only a website login and a private variable belong to a workspace.
	if slices.ContainsFunc(rec.Recipients, func(c credentials.CardRecipient) bool {
		return c.WorkspaceID != "" && !workspace.Exists(r.home(), c.WorkspaceID)
	}) {
		r.auditRefusalLocked(rec, "workspace_gone")
		return rec, failure(http.StatusBadRequest, "The workspace of this card no longer exists, so nothing was saved.")
	}
	if programID, ok := ProgramID(rec); ok {
		return r.submitProgramLocked(rec, programID, (*input.Values)[rec.Card.Fields[0].Key])
	}
	values, err := cardValues(rec, *input.Values)
	if err != nil {
		r.auditRefusalLocked(rec, "invalid_value_shape")
		return rec, err
	}
	if r.opts.Credentials == nil {
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	store, err := r.opts.Credentials()
	if err == nil && store == nil {
		err = errors.New("secret store is unavailable")
	}
	if err != nil {
		logStorageFault("store_open", id, rec.Card.SessionId, err, repairCredentialStore)
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	receipt, err := store.CommitCard(id, rec.Card.SessionId, values, time.Now())
	if err != nil && !errors.Is(err, credentials.ErrCardAlreadySubmitted) {
		logStorageFault("credential_commit", id, rec.Card.SessionId, err, repairCredentialStore)
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	return r.completeSubmitLocked(rec, receipt)
}

// submitProgramLocked stores a program card's token under the program token
// rules (FR-051, S-99): the value is checked like a pasted token, then
// committed with the card receipt, which records the program generation.
func (r *Registry) submitProgramLocked(rec Record, programID, raw string) (Record, error) {
	id := rec.Card.RequestId
	value, err := programs.ValidateTokenValue(raw)
	if err != nil {
		r.auditRefusalLocked(rec, "invalid_value_shape")
		return rec, failure(http.StatusBadRequest, err.Error())
	}
	receipt := &credentials.CardReceipt{RequestID: id, SessionID: rec.Card.SessionId,
		References: []string{programs.TokenReference(programID)}, SubmittedAt: time.Now().UTC()}
	var store *credentials.Store
	if r.opts.Credentials != nil {
		store, err = r.opts.Credentials()
		if err == nil && store == nil {
			err = errors.New("secret store is unavailable")
		}
	} else {
		err = errors.New("secret store is unavailable")
	}
	if err != nil {
		logStorageFault("store_open", id, rec.Card.SessionId, err, repairCredentialStore)
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	if r.opts.PublishProgram != nil {
		_, err = r.opts.PublishProgram(programID, value, receipt)
	} else {
		_, err = programs.CommitCardToken(store, programID, value, receipt)
	}
	switch {
	case err == nil, errors.Is(err, credentials.ErrCardAlreadySubmitted):
	case errors.Is(err, credentials.ErrStoreBusy), errors.Is(err, programs.ErrStoreBusy):
		return rec, failure(http.StatusServiceUnavailable, programs.MsgStoreBusy)
	default:
		logStorageFault("credential_commit", id, rec.Card.SessionId, err, repairCredentialStore)
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	// The committed receipt is the fact, also when an earlier attempt already
	// committed this request.
	stored, exists, rerr := store.CardReceipt(id)
	if rerr != nil || !exists || stored.ProgramGeneration < 1 {
		if rerr == nil {
			rerr = errors.New("program card receipt is missing after commit")
		}
		logStorageFault("credential_commit", id, rec.Card.SessionId, rerr, repairCredentialStore)
		return rec, failure(http.StatusInternalServerError, msgValuesNotSaved)
	}
	return r.completeSubmitLocked(rec, stored)
}

// completeSubmitLocked publishes a committed submission and admits its
// continuation.
func (r *Registry) completeSubmitLocked(rec Record, receipt credentials.CardReceipt) (Record, error) {
	id := rec.Card.RequestId
	// Nothing beyond this point may claim the request is pending. A failed
	// metadata write is repairable from the receipt, not a failed submit.
	rec.Card.State, rec.Card.ReferenceNames = "submitted", receipt.References
	rec.Card.UpdatedAt = receipt.SubmittedAt.Format(time.RFC3339Nano)
	if receipt.ProgramGeneration > 0 {
		generation := receipt.ProgramGeneration
		rec.Card.ProgramGeneration = &generation
	}
	r.entries[id] = rec
	persistErr := r.persistLocked(rec.Card.SessionId)
	if persistErr != nil {
		logStorageFault("state_publication", id, rec.Card.SessionId, persistErr, repairSessionStorage)
	}
	r.notifyLocked(rec, "submitted")
	resumeErr := r.ensureDeliveryLocked(rec)
	rec = r.entries[id]
	if resumeErr != nil {
		logStorageFault("continuation_dispatch", id, rec.Card.SessionId, resumeErr, "reopen this chat to retry the saved continuation")
	}
	if persistErr != nil || resumeErr != nil {
		return cloneRecord(rec), &RequestError{Status: http.StatusServiceUnavailable, Message: msgSavedUnconfirmed, State: statePointer(rec)}
	}
	return cloneRecord(rec), nil
}

func (r *Registry) checkRecipientLocked(rec Record) error {
	ancestry, ancestryErr := r.opts.Sessions.ResolveInteractionContext(rec.Card.SessionId)
	root := rec.Card.SessionId
	if rec.Card.RootSessionId != nil {
		root = *rec.Card.RootSessionId
	} else if ancestryErr == nil && isWebsiteLogin(rec) && ancestry.RootAgentID == rec.Card.ActingAgentId &&
		r.loginCardInOwnTaskChat(root, ancestry) {
		root = ancestry.RootSessionID
	}
	workspace := ""
	if rec.Card.WorkspaceId != nil {
		workspace = *rec.Card.WorkspaceId
	}
	if ancestryErr != nil || ancestry.RootSessionID != root || ancestry.WorkspaceID != workspace || ancestry.Owner != rec.Owner {
		return errors.New("secret request session or account binding changed; request a new card")
	}
	if agentName(r.opts.Config(), rec.Card.ActingAgentId) == "" {
		return errors.New("acting agent is unavailable")
	}
	if r.opts.Stopped != nil {
		stopped, err := r.opts.Stopped(rec.Card.SessionId)
		if err != nil || stopped {
			return errors.New("session is stopped or unavailable")
		}
		if rec.Card.RootSessionId != nil {
			stopped, err = r.opts.Stopped(r.stopChat(rec))
			if err != nil || stopped {
				return errors.New("root session is stopped or unavailable")
			}
		}
	}
	current, _, _, err := ResolveRecipient(r.opts.Config(), rec.Input)
	if err != nil || !reflect.DeepEqual(current, rec.Recipients) {
		return errors.New("secret recipient changed; request a new card")
	}
	return nil
}

// stopChat is the chat whose stop mark counts for rec beside that of its own
// session. rec has a root session.
func (r *Registry) stopChat(rec Record) string {
	root := *rec.Card.RootSessionId
	if r.opts.StopChat == nil || root == rec.Card.SessionId {
		return root
	}
	return r.opts.StopChat(rec.Card.SessionId, root)
}

func (r *Registry) refuseLocked(rec Record, reason string) (Record, error) {
	state := "refused"
	rec.ReasonCode = "recipient_changed"
	if strings.Contains(reason, "acting agent") {
		rec.ReasonCode = "acting_agent_unavailable"
	}
	if strings.Contains(reason, "binding changed") {
		rec.ReasonCode = "session_binding_changed"
	}
	if strings.Contains(reason, "stopped") {
		state = "stopped"
		rec.ReasonCode = "session_stopped"
	}
	updated, err := r.finishLocked(rec, state)
	if err != nil {
		return rec, err
	}
	return updated, r.conflict(updated, reason)
}

func (r *Registry) finishLocked(rec Record, state string) (Record, error) {
	if card := r.signIns[rec.Card.RequestId]; card != nil {
		r.endSignInLocked(card, SignInStopped, state, rec.ReasonCode)
		return cloneRecord(card.final), nil
	}
	previous := r.entries[rec.Card.RequestId]
	rec.Card.State, rec.Card.UpdatedAt = state, time.Now().UTC().Format(time.RFC3339Nano)
	r.entries[rec.Card.RequestId] = rec
	if err := r.persistLocked(rec.Card.SessionId); err != nil {
		r.entries[rec.Card.RequestId] = previous
		logStorageFault("state_publication", rec.Card.RequestId, rec.Card.SessionId, err, repairSessionStorage)
		return previous, failure(http.StatusInternalServerError, "secret request state could not be saved; "+repairSessionStorage)
	}
	r.notifyLocked(rec, state)
	return cloneRecord(rec), nil
}

func (r *Registry) notifyLocked(rec Record, event string) {
	if r.opts.Audit != nil {
		r.opts.Audit(cloneRecord(rec), event)
	}
	if r.sink != nil {
		r.sink(cloneRecord(rec))
	}
}

func State(rec Record) gen.SecretRequestState {
	at, _ := time.Parse(time.RFC3339Nano, rec.Card.UpdatedAt)
	state := gen.SecretRequestState{RequestId: rec.Card.RequestId, State: gen.SecretRequestStateState(rec.Card.State), UpdatedAt: at}
	if rec.Card.State == "submitted" && !IsSignInStep(rec) {
		refs := append([]string{}, rec.Card.ReferenceNames...)
		state.ReferenceNames = &refs
	}
	return state
}
func statePointer(rec Record) *gen.SecretRequestState { state := State(rec); return &state }

func cloneRecord(rec Record) Record {
	cloned := rec
	cloned.Card.Fields = append([]gen.SecretRequestField{}, rec.Card.Fields...) // never null on the wire
	cloned.Card.ReferenceNames = append([]string(nil), rec.Card.ReferenceNames...)
	cloned.Card.Recipient.Lines = append([]string(nil), rec.Card.Recipient.Lines...)
	cloned.RaisedFromOrigin = append([]string(nil), rec.RaisedFromOrigin...)
	cloned.Recipients = append([]credentials.CardRecipient(nil), rec.Recipients...)
	for i := range cloned.Recipients {
		cloned.Recipients[i].Args = append([]string(nil), rec.Recipients[i].Args...)
	}
	if rec.Card.Owner != nil {
		owner := *rec.Card.Owner
		cloned.Card.Owner = &owner
	}
	if rec.Card.RootSessionId != nil {
		id := *rec.Card.RootSessionId
		cloned.Card.RootSessionId = &id
	}
	if rec.Card.WorkspaceId != nil {
		id := *rec.Card.WorkspaceId
		cloned.Card.WorkspaceId = &id
	}
	if rec.Card.OriginLabel != nil {
		label := *rec.Card.OriginLabel
		cloned.Card.OriginLabel = &label
	}
	if rec.Card.ProgramGeneration != nil {
		generation := *rec.Card.ProgramGeneration
		cloned.Card.ProgramGeneration = &generation
	}
	if rec.Card.Recipient.ProgramId != nil {
		programID := *rec.Card.Recipient.ProgramId
		cloned.Card.Recipient.ProgramId = &programID
	}
	return cloned
}
