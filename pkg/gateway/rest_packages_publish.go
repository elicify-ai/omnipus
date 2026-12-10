// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_publish.go: what an apply does after the commit point (epic
// #1094 S1a T-5; spec revision 7 FR-036, FR-036a, FR-036b, FR-040, FR-041):
// P1 live publish by reload, P2 agent_created, P3 the main chat of a Main,
// P4 audit. Every failure after the committing journal (W8) is a warning;
// the stored agent is kept and the answer never says "nothing imported".

package gateway

import (
	"context"
	"fmt"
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
//
// With kind items (base S8 W8, CA ruling 169 correction 2) the journal says
// committing, synced, before committed: that write is the success boundary.
// A failed committing write is a step failure before it, so the whole import
// is undone and answered as failed. A failed committed write after it keeps
// the import (K5: recovery completes a committing journal whose items are
// all Present) and stays a warning. The kinds' later checkpoints (the U2g
// baseline) carry the boundary state, never started again.
func (p *packageApplyRun) afterCommit(w http.ResponseWriter) {
	if len(p.kinds.items()) > 0 {
		if err := p.journal(omnpkg.JournalCommitting); err != nil {
			p.undo(w, fmt.Errorf("write committing journal: %w", err), packageNoAgentFailed, nil)
			return
		}
		p.jstate = omnpkg.JournalCommitting
	}
	committedAt := packageNow().UTC()
	p.committedAt = &committedAt
	if err := p.journal(omnpkg.JournalCommitted); err != nil {
		// Start-up recovery keeps the import: a journal with items says
		// committing (K5); an agents-only journal is closed when every agent
		// is published, even when it still says started (B2A-16).
		slog.Warn("packages: write committed journal", "staging_id", p.stagingID, "error", err)
	} else if p.jstate == omnpkg.JournalCommitting {
		p.jstate = omnpkg.JournalCommitted
	}
	if p.crashAt(w, "committed") || p.crashAt(w, "P1") {
		p.close()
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
		Mode:       gen.PackageImportResultMode(p.mode), // the requested mode (new, replace or merge)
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
	// The kinds' steps after the reload read their private folder, so the
	// folder and the payload close only after them (before FinishApply).
	p.finishKinds()
	p.close()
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
	if p.a.packageAuditOff() {
		// Audit off is said, never silent (founder Q2 A,
		// /workspace/omnipus-coordination/decisions/2026-12-04-founder-nine-topics-and-export-q1-q2.md;
		// CA ruling 70). audit_failed is only for a failed write: never both.
		p.warnings = append(p.warnings, packageWarning{Code: packageCodeAuditOff, Message: packageAuditOffMessage})
	} else if err := p.a.packageAudit("import", p.actor, strings.Join(p.ids(), ","), fields); err != nil { // P4
		slog.Error("packages: audit of a committed import failed", "staging_id", p.stagingID, "error", err)
		p.warnings = append(p.warnings, packageWarning{
			Code:    packageCodeAuditFailed,
			Message: "The import is complete, but the audit log could not be written.",
		})
	}
	if err := p.journal(omnpkg.JournalDone); err != nil {
		slog.Warn("packages: write done journal", "staging_id", p.stagingID, "error", err)
	}
	// U2g for the agents, for every import (CA ruling 125): after the main
	// chats and the done journal, before the answer, into the journal's
	// agent_baselines (p.journal rebuilds the journal, so this step comes
	// after its last write). The journal items' own baseline is the loop's
	// (packageKinds.baseline, TakeBaseline), taken only when there are items.
	p.recordUndoBaseline()
	if err := p.a.packageRegistry().FinishApply(p.stagingID); err != nil {
		slog.Warn("packages: delete finished staging", "staging_id", p.stagingID, "error", err)
	}
	p.a.forgetPreview(p.stagingID)
	p.fillResult(&res)
	writeJSON(w, http.StatusOK, res)
}

const (
	// packageCodeAuditOff: no audit logger is available (audit logging off,
	// or a degraded default-on construction), so the import was not
	// audited (CA ruling 70).
	packageCodeAuditOff = "audit_off"
	// packageAuditOffMessage is a placeholder until the frontend voice check
	// gives the wording (CA ruling 70).
	packageAuditOffMessage = "Auditing is off on this install, so this import was not written to the audit log."
)

// packageAuditOff reports that package operations write no audit entry
// because no audit logger is available (FR-040); the test seam AuditWrite
// counts as a logger.
func (a *restAPI) packageAuditOff() bool {
	return packageT5.AuditWrite == nil && a.packageAuditLogger() == nil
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
	items := make([]gen.PackageItemRow, 0, len(p.rows))
	for _, r := range p.rows {
		items = append(items, packageItemRowWire(r))
	}
	res.Items = &items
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

// finishKinds runs the kinds' steps after the commit point (S9): every
// AfterCommit, then the result rows (CA ruling 67), before the answer. An
// error is a warning, never an undo; its cause goes to the log. The rows are
// the agents in manifest order, then the kinds' rows, owned rows right after
// their owner (PackageImportResult.items).
func (p *packageApplyRun) finishKinds() {
	ctx := context.WithoutCancel(p.ctx) // committed: a gone client stops nothing
	acWarnings, acCauses := p.kinds.afterCommit(ctx)
	baseCauses := p.kinds.baseline(ctx) // after AfterCommit, before the answer (U2g)
	kindRows, resWarnings, resCauses := p.kinds.results(ctx)
	for _, err := range append(append(acCauses, baseCauses...), resCauses...) {
		logsafeWarn("packages: a kind step after the commit point failed", "staging_id", p.stagingID, "error", err)
	}
	p.warnings = append(p.warnings, warningsFromEngine(acWarnings)...)
	p.warnings = append(p.warnings, warningsFromEngine(resWarnings)...)
	rows := make([]omnpkg.ItemRow, 0, len(p.agents)+len(kindRows))
	for _, g := range p.agents {
		rows = append(rows, packageAgentRow(g.el, g.plan, g.id(), g.workspaceID))
	}
	p.rows = packageResultOrder(append(rows, kindRows...))
}

// packageResultOrder keeps the rows' order and moves every owned row right
// after its owner (nested owners included); a row whose owner is not listed
// stays where it is.
func packageResultOrder(rows []omnpkg.ItemRow) []omnpkg.ItemRow {
	listed := make(map[string]bool, len(rows))
	for _, r := range rows {
		listed[r.Ref] = true
	}
	children := map[string][]omnpkg.ItemRow{}
	var roots []omnpkg.ItemRow
	for _, r := range rows {
		if r.Owner != "" && r.Owner != r.Ref && listed[r.Owner] {
			children[r.Owner] = append(children[r.Owner], r)
			continue
		}
		roots = append(roots, r)
	}
	out := make([]omnpkg.ItemRow, 0, len(rows))
	var emit func(r omnpkg.ItemRow)
	emit = func(r omnpkg.ItemRow) {
		out = append(out, r)
		kids := children[r.Ref]
		delete(children, r.Ref) // each owner's rows once, whatever the nesting
		for _, c := range kids {
			emit(c)
		}
	}
	for _, r := range roots {
		emit(r)
	}
	for _, r := range rows { // an ownership cycle: never drop a row
		if kids, ok := children[r.Owner]; ok {
			delete(children, r.Owner)
			out = append(out, kids...)
		}
	}
	return out
}
