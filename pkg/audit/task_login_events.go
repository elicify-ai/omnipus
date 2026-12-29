// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package audit

// A person approves website logins for the runs of a task nobody watches.
// Each login added or removed by a save writes one entry. Entry.User is the
// person who saved; Entry.AgentID is set instead when an agent's tool changed
// the task. Details: {task_id, reference, site, label}, never the user name
// or the password.
const (
	// EventTaskLoginApproved: a person approved a website login for a task.
	EventTaskLoginApproved = "task_login_approved"
	// EventTaskLoginRemoved: an approval ended, because a person took it away
	// or the task got another agent.
	EventTaskLoginRemoved = "task_login_removed"
)
