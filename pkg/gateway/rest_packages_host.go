// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host.go — the gateway's one implementation of omnpkg.Host
// (epic #1094 landing 1, base S4; Chief Architect ruling F2): the services a
// kind of bundle item may use, for requests and at boot for start-up
// recovery. It names no kind.
//
// The read side (Home, RunningConfig, AgentRecord, AgentHomeDir,
// IsBuiltinSkill, IsCoreAgent) is built; the write side answers not_built
// until the base logic commit.

import (
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// errPackageNotBuilt is the answer of a Host method that is not built yet.
var errPackageNotBuilt = &omnpkg.PackageError{Code: omnpkg.CodeNotBuilt}

// packageHost is omnpkg.Host over the running gateway. actor is the audit
// actor of the request ("" at boot).
type packageHost struct {
	a     *restAPI
	actor string
	run   *omnpkg.RunContext
	// checkpoint persists the import journal with the loop's current items
	// (S8 W2); set by the apply's loop, nil outside an apply.
	checkpoint func() error
}

var _ omnpkg.Host = (*packageHost)(nil)

// Home is the gateway's data directory ($OMNIPUS_HOME).
func (h *packageHost) Home() string  { return h.a.homePath }
func (h *packageHost) Actor() string { return h.actor }

// RunningConfig is the agent loop's live config object; it never reads
// config.json (ADR D-E4 layer 1).
func (h *packageHost) RunningConfig() *config.Config { return h.a.agentLoop.GetConfig() }

func (h *packageHost) UpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNotBuilt
}

func (h *packageHost) ReconcileMCP() error { return errPackageNotBuilt }

func (h *packageHost) CredentialNames() ([]string, error) { return nil, errPackageNotBuilt }

func (h *packageHost) DeleteCredentials(names []string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNotBuilt
}

// CredentialInUse answers in use with not_built until BE3 wires it to
// credentials.ReferencedNames (ruling 51 G1): an unbuilt check never frees a
// credential.
func (h *packageHost) CredentialInUse(name string) (bool, error) { return true, errPackageNotBuilt }

// AgentRecord and AgentHomeDir are the landed export rules: they delegate to
// packageExportSource, never a copy (a bad or unknown ID is agent_not_found).
func (h *packageHost) AgentRecord(id string) ([]byte, error) {
	return (&packageExportSource{a: h.a}).AgentRecord(id)
}

func (h *packageHost) AgentHomeDir(id string) (string, error) {
	return (&packageExportSource{a: h.a}).AgentHomeDir(id)
}

// IsBuiltinSkill reports a skill shipped in this binary (skills.IsBuiltin,
// case-insensitive by skill key).
func (h *packageHost) IsBuiltinSkill(slug string) bool { return skills.IsBuiltin(slug) }

// IsCoreAgent is the landed export rule (B6 r4 RQ1): it delegates to
// packageExportSource.IsCoreAgent, never a copy.
func (h *packageHost) IsCoreAgent(id string) bool {
	return (&packageExportSource{a: h.a}).IsCoreAgent(id)
}

func (h *packageHost) RemoveSkillGrants(slug string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNotBuilt
}

// Run returns the facts of this request; never nil (r3 I1). Interface
// commit: an empty run.
func (h *packageHost) Run() *omnpkg.RunContext {
	if h.run == nil {
		return &omnpkg.RunContext{}
	}
	return h.run
}

// Checkpoint persists the journal with the current state of every item of
// the run, it included: a kind's Write changes its own item in place, so the
// journal the loop writes already carries it (S8 W2). Outside an apply it
// answers not_built.
func (h *packageHost) Checkpoint(it *omnpkg.JournalItem) error {
	if h.checkpoint == nil {
		return errPackageNotBuilt
	}
	return h.checkpoint()
}

// Workspaces returns the workspace services (rest_packages_host_workspace.go).
func (h *packageHost) Workspaces() omnpkg.WorkspaceAccess {
	return &packageWorkspaceAccess{a: h.a, actor: h.actor}
}
