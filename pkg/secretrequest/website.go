// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// website.go — the website login card: a person enters user name and password
// for one website, for the one agent that asked, in its workspace.

const (
	// defaultLoginLabel names a login the agent asked for without a name.
	defaultLoginLabel   = "Main account"
	maxLoginLabelRunes  = 40
	maxWebsiteRunes     = 300
	maxLoginUsername    = 200
	loginUsernameField  = "username"
	loginPasswordField  = "password"
	websiteLoginPrefix  = "website_login_"
	websiteLoginDigests = 6 // bytes of the digest in the reference name
)

// websiteOwnerPair makes the agent that asks the owner of the login, in the
// workspace of its chat. Nobody asks for a login on behalf of another agent.
func websiteOwnerPair(actingAgentID, sessionWorkspaceID string, in Input) (Input, error) {
	if in.WorkspaceID != "" || in.AgentID != "" {
		return in, errors.New("a website login belongs to the agent that asks for it; leave out workspace_id and agent_id")
	}
	if sessionWorkspaceID == "" {
		return in, errors.New("a website login belongs to one agent in one workspace; this chat has no workspace")
	}
	in.WorkspaceID, in.AgentID = sessionWorkspaceID, actingAgentID
	return in, nil
}

// resolveWebsite is the website recipient: one login, entered as user name
// and password. The user name is shown while it is typed; it is not a secret.
func resolveWebsite(in Input) ([]credentials.CardRecipient, []gen.SecretRequestField, gen.SecretRecipientDisplay, error) {
	refuse := func(err error) ([]credentials.CardRecipient, []gen.SecretRequestField, gen.SecretRecipientDisplay, error) {
		return nil, nil, gen.SecretRecipientDisplay{}, err
	}
	site, err := credentials.WebsiteOf(in.Website)
	if err != nil || utf8.RuneCountInString(site) > maxWebsiteRunes {
		return refuse(errors.New("website is " + credentials.ErrNotAWebsite.Error()))
	}
	label := strings.TrimSpace(in.LoginLabel)
	if label == "" {
		label = defaultLoginLabel
	}
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > maxLoginLabelRunes || strings.ContainsFunc(label, unicode.IsControl) {
		return refuse(errors.New("login_label must be 1 to 40 characters on one line"))
	}
	if in.WorkspaceID == "" || in.AgentID == "" {
		return refuse(errors.New("a website login belongs to one agent in one workspace; ask from that agent's chat in the workspace"))
	}
	recipient := credentials.CardRecipient{
		Kind: credentials.KindWebsiteLogin, WorkspaceID: in.WorkspaceID, AgentID: in.AgentID,
		Site: site, Label: label, Field: loginPasswordField,
	}
	plain := true
	fields := []gen.SecretRequestField{
		{Key: loginUsernameField, Label: "User name", Plain: &plain},
		{Key: loginPasswordField, Label: "Password"},
	}
	return []credentials.CardRecipient{recipient}, fields,
		gen.SecretRecipientDisplay{Kind: recipient.Kind, Lines: recipientLines(recipient)}, nil
}

// websiteLines are the card's three lines for a website login.
func websiteLines(agent, workspace string, r credentials.CardRecipient) []string {
	return []string{"Site: " + r.Site, "Agent: " + agent + ", workspace " + workspace, "Name: " + r.Label}
}

// websiteReferenceBase is the version family of one login: a new login for
// the same agent, workspace, site and name is its next version.
func websiteReferenceBase(r credentials.CardRecipient) string {
	h := sha256.Sum256([]byte(r.WorkspaceID + "\x00" + r.AgentID + "\x00" + r.Site + "\x00" + r.Label))
	return websiteLoginPrefix + hex.EncodeToString(h[:websiteLoginDigests])
}

// isWebsiteLogin reports whether the card asks for a website login.
func isWebsiteLogin(rec Record) bool {
	return len(rec.Recipients) == 1 && rec.Recipients[0].Kind == credentials.KindWebsiteLogin
}

// cardValues checks the submitted values and turns them into what the store
// commits. The error answers the person and never contains a value.
func cardValues(rec Record, submitted map[string]string) ([]credentials.CardValue, error) {
	secretFields, username := rec.Card.Fields, ""
	if isWebsiteLogin(rec) {
		username = submitted[loginUsernameField]
		if n := utf8.RuneCountInString(username); n < 1 || n > maxLoginUsername || !utf8.ValidString(username) || strings.ContainsFunc(username, unicode.IsControl) {
			return nil, failure(http.StatusBadRequest, "the user name must be 1–200 characters on one line")
		}
		secretFields = secretFields[1:]
	}
	values := make([]credentials.CardValue, 0, len(secretFields))
	for i, field := range secretFields {
		value, ok := submitted[field.Key]
		if !ok || len(value) < 4 || len(value) > 16384 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return nil, failure(http.StatusBadRequest, "each requested value must be 4–16384 UTF-8 bytes without NUL")
		}
		values = append(values, credentials.CardValue{BaseName: ReferenceBase(rec.Recipients[i]), Recipient: rec.Recipients[i], Value: value, Username: username})
	}
	return values, nil
}

// websiteEntry fills the listing of one website login.
func websiteEntry(entry *gen.SecretNameEntry, item credentials.CardInventoryEntry) {
	to := item.Secret.Recipient
	entry.Owner = &struct {
		AgentId     string `json:"agent_id"`
		WorkspaceId string `json:"workspace_id"`
	}{AgentId: to.AgentID, WorkspaceId: to.WorkspaceID}
	site, label := to.Site, to.Label
	entry.Site, entry.Label = &site, &label
	if username := item.Secret.Username; username != "" {
		entry.Username = &username
	}
	entry.State = gen.SecretNameEntryStateSuperseded
	if item.Selected {
		entry.State = gen.SecretNameEntryStateSelected
	}
}

// websiteDisplayLines are the card's lines with the names people see.
func websiteDisplayLines(cfg *config.Config, home string, r credentials.CardRecipient) []string {
	agent := agentName(cfg, r.AgentID)
	if agent == "" {
		agent = r.AgentID
	}
	return websiteLines(agent, workspaceTitle(home, r.WorkspaceID), r)
}
