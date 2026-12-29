// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package task

import (
	"slices"
	"time"
)

// MaxApprovedLogins is how many website logins a person can approve for one
// task: maxItems of approved_logins and approved_login_references in the
// contract. A reader of the contract refuses a longer list, and with it every
// answer that holds the task.
const MaxApprovedLogins = 20

// ApprovedLogin is one website login a person approved for a task's
// unattended runs. It names exactly one stored version; whether that version
// is still the current one is worked out on read, never stored here.
type ApprovedLogin struct {
	Reference  string    `json:"reference"`
	Site       string    `json:"site"`
	Label      string    `json:"label"`
	ApprovedAt time.Time `json:"approved_at"`
}

// LoginApprovals is a replacement list of approved logins, or logins to add,
// together with the agent the logins were checked against.
type LoginApprovals struct {
	AgentID string
	Logins  []ApprovedLogin
	// Add keeps the approvals the task has and adds Logins. An earlier version
	// of the same login goes.
	Add bool
}

// ErrLoginNotUsable refuses a login that is not a current one of the task's
// agent in the task's workspace. Nothing was saved.
var ErrLoginNotUsable = verrf(ErrValidation, "The login you chose was replaced or deleted, "+
	"or does not belong to this agent and workspace. Nothing was saved. Choose again.")

// ErrTooManyLogins refuses more logins than one task can have. Nothing was saved.
var ErrTooManyLogins = verrf(ErrValidation,
	"At most %d website logins can be approved for one task. Nothing was saved.", MaxApprovedLogins)

// applyAgentAndLogins sets the task's agent and its approved logins. Approvals
// belong to the agent they were given for: another agent ends all of them, by
// whatever way the change arrives. A login that stays approved keeps the date
// of its first approval.
func (su *storeUpdateLocked) applyAgentAndLogins() error {
	if agentID := su.patch.AgentID; agentID != nil && *agentID != su.t.AgentID {
		su.t.AgentID = *agentID
		su.t.ApprovedLogins = nil
	}
	approvals := su.patch.ApprovedLogins
	if approvals == nil {
		return nil
	}
	// The logins were checked before this lock was taken. If the task got
	// another agent since, they are not that agent's logins.
	if approvals.AgentID != su.t.AgentID {
		return ErrLoginNotUsable
	}
	approvedAt := make(map[string]time.Time, len(su.t.ApprovedLogins))
	for _, login := range su.t.ApprovedLogins {
		approvedAt[login.Reference] = login.ApprovedAt
	}
	logins := append([]ApprovedLogin(nil), approvals.Logins...)
	if approvals.Add {
		kept := slices.DeleteFunc(slices.Clone(su.t.ApprovedLogins), func(old ApprovedLogin) bool {
			return slices.ContainsFunc(logins, func(login ApprovedLogin) bool {
				return login.Reference == old.Reference || login.Site == old.Site && login.Label == old.Label
			})
		})
		if logins = append(kept, logins...); len(logins) > MaxApprovedLogins {
			return ErrTooManyLogins
		}
	}
	for i := range logins {
		if at, kept := approvedAt[logins[i].Reference]; kept {
			logins[i].ApprovedAt = at
		}
	}
	su.t.ApprovedLogins = logins
	return nil
}
