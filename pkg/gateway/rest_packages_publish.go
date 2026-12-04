// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_publish.go: what an apply does after the commit point (epic
// #1094 S1a T-5; spec revision 7 FR-036, FR-036a, FR-036b, FR-040, FR-041):
// P1 live publish by reload, P2 agent_created, P3 the main chat of a Main,
// P4 audit. Every failure here is a warning; the stored agent is kept and
// the answer never says "nothing imported".

package gateway

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	packageActivationPendingMessage = "The agent is stored, but the gateway has not confirmed that it is live yet. " +
		"Restart the gateway, or wait and check the agent list, before chatting with it."
	packageWorkerDelegationMessage = "This agent is a worker: it is not a chat partner. It is reached by delegation " +
		"once you draw a delegation line to it from a Main agent in the Team graph."
)

// afterCommit runs P1–P4 once for the whole import (B2A-12): one reload, then
// agent_created and the main chat per agent, one package_import audit entry
// carrying agent_count, the journal and staging finished, and 200 with the
// created rows in manifest order.
func (p *packageApplyRun) afterCommit(w http.ResponseWriter) {
	p.close()
	committedAt := packageNow().UTC()
	p.committedAt = &committedAt
	if err := p.journal(omnpkg.JournalCommitted); err != nil {
		// Start-up recovery closes an import whose every agent is published
		// even when the journal still says started (B2A-16).
		slog.Warn("packages: write committed journal", "staging_id", p.stagingID, "error", err)
	}
	if p.crashAt(w, "committed") || p.crashAt(w, "P1") {
		return
	}
	for _, g := range p.agents {
		if g.notDurable {
			p.warnings = append(p.warnings, packageWarning{
				Code: packageCodePublishNotDurable, ElementSourceID: g.sourceID,
				Message: "The agent is imported, but the data folder could not confirm the write to disk; a power cut now could undo it.",
			})
		}
	}
	undoUntil := committedAt.Add(omnpkg.UndoWindow)
	res := gen.PackageImportResult{
		Activation: gen.PackageImportResultActivationActive,
		Mode:       gen.PackageImportResultMode(gen.PackageImportApplyRequestModeNew),
		UndoUntil:  &undoUntil,
	}
	if p.publishLive() {
		for _, g := range p.agents {
			p.a.emitAgentCreated(g.id()) // P2, only after a confirmed reload
			p.ensureImportedMain(g)      // P3
		}
	} else {
		res.Activation = gen.PackageImportResultActivationPending
		msg := packageActivationPendingMessage
		res.ActivationMessage = &msg
	}
	// The worker note is about the one agent of a one-agent import; a bundle's
	// result names its agents and kinds itself.
	if len(p.agents) == 1 && !p.agents[0].plan.Create.Agent.IsChatTarget() && res.ActivationMessage == nil {
		msg := packageWorkerDelegationMessage
		res.ActivationMessage = &msg
	}
	fields := map[string]string{
		"outcome": "success", "package_sha256": p.packageSHA, "staging_id": p.stagingID,
		"workspace_id": p.workspaceID, "activation": string(res.Activation),
		"agent_count": strconv.Itoa(len(p.agents)), "mode": p.mode, "items": strings.Join(p.items(), ","),
	}
	if len(p.agents) == 1 {
		fields["source_id"] = p.agents[0].sourceID
	}
	for _, g := range p.agents {
		if g.notDurable {
			fields["note"] = "published, directory sync failed"
		}
	}
	if err := p.a.packageAudit("import", p.actor, strings.Join(p.ids(), ","), fields); err != nil { // P4
		slog.Error("packages: audit of a committed import failed", "staging_id", p.stagingID, "error", err)
		p.warnings = append(p.warnings, packageWarning{
			Code:    packageCodeAuditFailed,
			Message: "The import is complete, but the audit log could not be written.",
		})
	}
	if err := p.journal(omnpkg.JournalDone); err != nil {
		slog.Warn("packages: write done journal", "staging_id", p.stagingID, "error", err)
	}
	if err := p.a.packageRegistry().FinishApply(p.stagingID); err != nil {
		slog.Warn("packages: delete finished staging", "staging_id", p.stagingID, "error", err)
	}
	p.a.forgetPreview(p.stagingID)
	p.fillResult(&res)
	writeJSON(w, http.StatusOK, res)
}

// publishLive is P1: the one reload that lists the agents, confirmed or not.
func (p *packageApplyRun) publishLive() bool {
	var confirmed bool
	var err error
	if packageT5.Reload != nil {
		confirmed, err = packageT5.Reload()
	} else {
		confirmed, err = p.a.triggerReloadAndWaitOutcome()
	}
	if err != nil || !confirmed {
		slog.Warn("packages: live publish of the imported agents not confirmed",
			"agent_ids", p.ids(), "timeout", packageT5.ReloadTimeout, "error", err)
		return false
	}
	return true
}

// ensureImportedMain is P3 (FR-036a) for one agent: the imported Main's main
// chat in its workspace only, when mainSessionPairEligible allows it.
// Eligibility is read from the stored plan agent and the workspace on disk. A
// failure is the warning main_chat_pending.
func (p *packageApplyRun) ensureImportedMain(g *packageApplyAgent) {
	agent := g.plan.Create.Agent
	ws, err := readWorkspaceFile(p.a.homePath, g.workspaceID)
	if err != nil {
		p.mainChatPending(g, err)
		return
	}
	eligibility := &config.Config{Agents: config.AgentsConfig{List: []config.AgentConfig{agent}}}
	if !mainSessionPairEligible(eligibility, ws, agent.ID) {
		return
	}
	if packageT5.EnsureMain != nil {
		err = packageT5.EnsureMain(agent.ID, g.workspaceID)
	} else {
		_, err = p.a.ensureMainSession(g.workspaceID, agent.ID, p.actor)
	}
	if err != nil {
		p.mainChatPending(g, err)
	}
}

func (p *packageApplyRun) mainChatPending(g *packageApplyAgent, err error) {
	slog.Warn("packages: main chat for the imported agent not created", "agent_id", g.id(), "error", err)
	p.warnings = append(p.warnings, packageWarning{
		Code: packageCodeMainChatPending, ElementSourceID: g.sourceID,
		Message: "The main chat is created when you open the agent.",
	})
}

// fillResult puts created[] (one row per agent, manifest order), warnings[]
// and needs_secrets[] on the generated result; a secret's used_by is the
// created element's new ID (FR-041).
func (p *packageApplyRun) fillResult(res *gen.PackageImportResult) {
	secrets := 0
	for _, g := range p.agents {
		secrets += len(g.needsSecrets)
	}
	res.NeedsSecrets = resized(res.NeedsSecrets, secrets)
	res.Created = resized(res.Created, len(p.agents))
	n := 0
	for i, g := range p.agents {
		for _, s := range g.needsSecrets {
			res.NeedsSecrets[n].Name, res.NeedsSecrets[n].UsedBy, res.NeedsSecrets[n].Kind = s.Name, g.id(), s.Kind
			n++
		}
		res.Created[i].Type = omnpkg.ElementTypeAgent
		res.Created[i].SourceId = g.sourceID
		res.Created[i].NewId = g.id()
		res.Created[i].Name = g.plan.Name
		res.Created[i].WorkspaceId = g.workspaceID
	}
	res.Warnings = resized(res.Warnings, len(p.warnings))
	for i, wn := range p.warnings {
		res.Warnings[i].Code, res.Warnings[i].Message = wn.Code, wn.Message
		if wn.ElementSourceID != "" {
			sid := wn.ElementSourceID
			res.Warnings[i].ElementSourceId = &sid
		}
		if len(wn.Items) > 0 {
			items := append([]string(nil), wn.Items...)
			res.Warnings[i].Items = &items
		}
	}
}
