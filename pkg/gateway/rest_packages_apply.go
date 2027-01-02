// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_apply.go: POST /api/v1/packages/import/{staging_id}/apply
// (epic #1094 S1a T-5; spec revision 7 FR-030–FR-041, FR-049, "Rollback
// contract"). New mode only. The agent is written as a pending record (E4),
// joined and published under one workspace lock (E8, E9, the commit rename),
// then published live (P1–P4). A failure before the commit point is undone
// (C1 inside the helper's lock hold, then C2, always).

package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/thirdpartycli"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// fileSHA256 is the hex SHA-256 of the file at path.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open staged package: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash staged package: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// errPackageCrashSeam marks an apply stopped by the crash seam (tests only).
var errPackageCrashSeam = errors.New("apply stopped at the crash seam")

const (
	packageApplyPrefix = "/api/v1/packages/import/"
	packageApplySuffix = "/apply"
)

// handlePackageImportApply is POST /api/v1/packages/import/{staging_id}/apply
// (FR-030, FR-037). The staging ID is the path segment between "import/" and
// "/apply"; it must be a staging UUID, so a traversal ID never reaches the disk.
func (a *restAPI) handlePackageImportApply(w http.ResponseWriter, r *http.Request) {
	// B1 dispatch by addressed resource (spec FR-010): the bare
	// /api/v1/packages/import/{id} is the cancel resource and accepts DELETE
	// only; …/{id}/<more> is the apply resource and accepts POST only. Any
	// other method on either shape answers 405.
	rest, _ := strings.CutPrefix(r.URL.Path, packageApplyPrefix)
	if !strings.Contains(rest, "/") {
		// Landing 1 base (I33): GET is the readback getPackageImport
		// (rest_packages_state.go).
		if r.Method == http.MethodGet {
			a.handlePackageImportGet(w, rest)
			return
		}
		if r.Method != http.MethodDelete {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.handlePackageImportCancel(w, r)
		return
	}
	// Landing 1 base (BASE-19, r3 I15): POST …/{id}/preview is the replan
	// (replanPackageImport, B8R-01, rest_packages_replan.go). Other methods
	// keep the landed answers below.
	// Founder Q128: POST …/{id}/undo is "Undo this import" (undoPackageImport,
	// rest_packages_undo.go, B8R-22).
	if id, sub, _ := strings.Cut(rest, "/"); id != "" && sub == "undo" && r.Method == http.MethodPost {
		withLongOpRoute(longOpUndo, a.handlePackageImportUndo)(w, r)
		return
	}
	if id, sub, _ := strings.Cut(rest, "/"); id != "" && sub == "preview" && r.Method == http.MethodPost {
		withLongOpRoute(longOpReplan, a.handlePackageImportReplan)(w, r)
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	withLongOpRoute(longOpApply, a.applyPackageImport)(w, r)
}

// applyPackageImport is POST /api/v1/packages/import/{id}/apply after the
// dispatch, run as the apply long operation (LJ-37).
func (a *restAPI) applyPackageImport(w http.ResponseWriter, r *http.Request) {
	stagingID, ok := packageApplyStagingID(r.URL.Path)
	if !ok {
		writePackageError(w, packageErr(omnpkg.CodeStagingNotFound), nil)
		return
	}
	var req gen.PackageImportApplyRequest
	if tooLarge, err := decodePackageJSON(r, &req); err != nil {
		if tooLarge {
			jsonErr(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		jsonErrField(w, http.StatusBadRequest, "invalid JSON body: "+err.Error(), "mode")
		return
	}
	if !req.Mode.Valid() {
		jsonErrField(w, http.StatusBadRequest, `mode is required and must be "new", "replace" or "merge"`, "mode")
		return
	}
	decisions, ok := packageDecisions(req.Decisions)
	if !ok {
		jsonErrField(w, http.StatusBadRequest, packageDecisionActionMsg, "decisions")
		return
	}
	actor, mode := a.packageActor(r), string(req.Mode)
	if !packageUndoMu.TryLock() {
		err := packageErr(omnpkg.CodeImportInProgress)
		a.auditApplyRefused(actor, stagingID, mode, nil, err)
		writePackageErr(w, "apply", err)
		return
	}
	defer packageUndoMu.Unlock()
	if err := a.packageRegistry().BeginApply(stagingID); err != nil {
		a.auditApplyRefused(actor, stagingID, mode, nil, err)
		writePackageErr(w, "apply", err)
		return
	}
	run := &packageApplyRun{a: a, stagingID: stagingID, actor: actor, mode: mode, ctx: r.Context(),
		jstate: omnpkg.JournalStarted}
	defer run.close()
	// The decisions check (D8-3) runs inside prepare before planning; the
	// digest (D8-4, D8-5) is compared with the plan prepare made, before
	// the first write. Every refusal here leaves the staging ready.
	err := run.prepare(req.WorkspaceId, decisions)
	if err == nil {
		err = run.checkPlanDigest(req.PlanDigest)
	}
	if err == nil {
		err = run.refuseNothingToImport()
	}
	if err != nil {
		run.close()
		a.abortPackageApply(stagingID)
		// Refused before any write: nothing was touched, so the entry
		// names no items (CA ruling 178 D1, ruling 175 line 21).
		a.auditApplyRefused(actor, stagingID, mode, nil, err)
		writePackageErr(w, "apply", err)
		return
	}
	run.execute(w)
}

// refuseNothingToImport refuses an import whose plan is empty because all the
// file holds are memories of built-in agents this import leaves out: it would
// end as a success that added nothing. The staging stays ready, so the person
// can choose another way to import the same file.
func (p *packageApplyRun) refuseNothingToImport() error {
	if len(p.agents) > 0 || !p.kinds.empty() || p.kinds == nil {
		return nil
	}
	for _, kp := range p.kinds.plan.Kinds {
		if pe := omnpkg.BuiltInMemoryOnlyRefusal(kp.Plan.Warnings); pe != nil {
			return pe
		}
	}
	return nil
}

// auditApplyRefused writes the one package_import entry of an apply refused
// before anything was kept (security review condition 2): the actor, the
// staging ID as the operation, the mode, the items when a write was
// attempted (CA ruling 178 D1: a refusal before any write names none) and
// the refusal's error code as the result. It carries no error message, path
// or value. With audit logging off it writes nothing.
func (a *restAPI) auditApplyRefused(actor, stagingID, mode string, items []string, err error) {
	fields := map[string]string{"outcome": "refused", "staging_id": stagingID, "mode": mode,
		"reason": packageAuditReason(err)}
	if len(items) > 0 {
		fields["items"] = strings.Join(items, ",")
	}
	if aerr := a.packageAudit("import", actor, "", fields); aerr != nil {
		slog.Error("packages: audit of a refused import failed", "staging_id", stagingID, "error", aerr)
	}
}

// packageAuditReason is the error code a refusal answers with, or
// internal_error for an uncoded failure (a 500 without a code).
func packageAuditReason(err error) string {
	var pe *omnpkg.PackageError
	if errors.As(err, &pe) && pe.Code != "" {
		return pe.Code
	}
	return "internal_error"
}

// packageApplyStagingID extracts and validates the staging ID of an apply path.
func packageApplyStagingID(path string) (string, bool) {
	return packageImportSubStagingID(path, packageApplySuffix)
}

// packageImportSubStagingID extracts and validates the staging ID of
// /api/v1/packages/import/{staging_id}<suffix>.
func packageImportSubStagingID(path, suffix string) (string, bool) {
	rest, ok := strings.CutPrefix(path, packageApplyPrefix)
	if !ok {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, suffix)
	if !ok {
		return "", false
	}
	if _, err := uuid.Parse(id); err != nil || strings.ContainsAny(id, `/\.`) {
		return "", false
	}
	return id, true
}

// abortPackageApply returns an applying staging to ready after a refusal that
// wrote nothing (Staging lifecycle "End"; the expiry clock is unchanged).
func (a *restAPI) abortPackageApply(stagingID string) {
	if err := a.packageRegistry().AbortApply(stagingID); err != nil {
		slog.Warn("packages: return staging to ready", "staging_id", stagingID, "error", err)
	}
}

// packageApplyRun is one New-mode apply of 1 to 50 agents (slice B2).
type packageApplyRun struct {
	a           *restAPI
	stagingID   string
	stagingDir  string
	actor       string
	mode        string // the requested mode (the audit entries)
	ctx         context.Context
	workspaceID string
	packageSHA  string // hex SHA-256 of the staged package (the success audit)
	// agents are the bundle's agents in manifest order (B2A-11, B2A-12).
	agents   []*packageApplyAgent
	warnings []packageWarning
	// committedAt is the commit time (UTC), set with the committed journal
	// write; nil before. undo_until is committedAt plus omnpkg.UndoWindow.
	committedAt *time.Time
	// kinds is the non-agent part of the bundle (base S9); empty for a bundle
	// of agents only (J6). src is the staged payload the kinds read from.
	kinds *packageKinds
	src   *omnpkg.DiskPayloadSource
	// jstate is the journal state a kind checkpoint writes: started forward,
	// rolling_back once the undo is decided (W7).
	jstate omnpkg.JournalState
	// agentsStarted is set when the first agent step (E2/E4) is attempted;
	// a failure before it has no agent to undo.
	agentsStarted bool
	// rows are the result rows (agents, then the kinds), set after the
	// commit point by finishKinds.
	rows []omnpkg.ItemRow
	// replan marks a run that only plans (POST …/preview, B8R-01): prepare
	// plans as a preview into a temporary private folder, resolves no
	// workspace and the run never executes. manifest is the staged manifest
	// prepare read; decisions the person's choices after the decisions check
	// and the agent rows' candidate rule (RunContext.Decisions).
	replan    bool
	manifest  *omnpkg.Manifest
	decisions map[string]omnpkg.Decision
}

// close releases the kinds' private folder and the staged payload. It runs
// before the staging is retired or returned (no open handle under a folder
// that is removed, also on Windows), when every kind step has run, and again
// when the request ends (a no-op then).
func (p *packageApplyRun) close() {
	p.kinds.close()
	if p.src != nil {
		if err := p.src.Close(); err != nil {
			slog.Warn("packages: close the staged payload", "staging_id", p.stagingID, "error", err)
		}
		p.src = nil
	}
}

// packageApplyAgent is one agent of an apply and how far the apply got with it.
type packageApplyAgent struct {
	sourceID string
	el       omnpkg.ManifestElement // its manifest element (the result row, packageAgentRow)
	plan     *packageAgentPlan
	// needsSecrets are the manifest's needs_secrets rows of this element
	// (used_by = source ID); the result rewrites used_by to the new ID.
	needsSecrets []omnpkg.NeedsSecret
	published    bool // its commit rename happened (it is visible on disk)
	notDurable   bool
	// workspaceID is the workspace it joins in phase 40: its join target
	// from the plans of the kinds, otherwise the workspace of the apply (S9).
	workspaceID string
}

func (g *packageApplyAgent) id() string { return g.plan.Create.Agent.ID }

// importedProgramWarning is FR-043: an imported external worker whose CLI has
// no program path set in this install's Settings → Third-party agents gets
// the existing cannot-run text verbatim. The package never supplies the
// program (Field mapping row cli_path).
func (a *restAPI) importedProgramWarning(agent config.AgentConfig, sourceID string) (packageWarning, bool) {
	if !agent.IsExternalCLIWorker() {
		return packageWarning{}, false
	}
	cli := agent.Subagents.Executor.CLI
	if strings.TrimSpace(a.agentLoop.GetConfig().Sandbox.ThirdPartyCLI(cli).Path) != "" {
		return packageWarning{}, false
	}
	return packageWarning{Code: packageCodeProgramNotSet, ElementSourceID: sourceID,
		Message: thirdpartycli.NoPathText(cli)}, true
}

// ids are the new agent IDs in manifest order (the journal's list, B2A-15).
func (p *packageApplyRun) ids() []string {
	out := make([]string, 0, len(p.agents))
	for _, g := range p.agents {
		out = append(out, g.id())
	}
	return out
}

// agentSources maps each new agent ID to its bundle source ID for the
// journal (CA ruling 95); nil when the import has no agent.
func (p *packageApplyRun) agentSources() map[string]string {
	if len(p.agents) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.agents))
	for _, g := range p.agents {
		out[g.id()] = g.sourceID
	}
	return out
}

// items are the bundle's item refs (base S2) for the audit entries: the
// agents in manifest order, "agent:<source id>", then every other kind's
// items once each, in plan order.
func (p *packageApplyRun) items() []string {
	out := make([]string, 0, len(p.agents))
	for _, g := range p.agents {
		out = append(out, packageAgentRef(g.sourceID))
	}
	if !p.kinds.empty() {
		seen := map[string]bool{}
		for _, it := range p.kinds.plan.Items {
			if !seen[it.Ref] {
				seen[it.Ref] = true
				out = append(out, it.Ref)
			}
		}
	}
	return out
}

// agentTargets maps every agent's bundle ref to its new ID (S9 step 1).
func (p *packageApplyRun) agentTargets() map[string]string {
	out := make(map[string]string, len(p.agents))
	for _, g := range p.agents {
		out[packageAgentRef(g.sourceID)] = g.id()
	}
	return out
}

// prepare re-runs every check on the current state before the first write
// (provisional preview, FR-030): the package, the workspace, every agent's
// name and create rules (B2A-11: names allocated against the live names and
// the earlier names in the bundle, name_suffix_exhausted before any write)
// and fresh new IDs. It writes nothing; any error leaves the staging ready.
// decisions is the person's list (PackageImportDecision): the request-level
// check (D8-3, CA ruling 147) runs on it before anything is planned. A
// replan (p.replan) plans the same way as a preview and resolves no
// workspace.
func (p *packageApplyRun) prepare(workspaceID *string, decisions []omnpkg.Decision) error {
	dir, err := p.a.packageRegistry().Dir(p.stagingID)
	if err != nil {
		return err
	}
	p.stagingDir = dir
	path := filepath.Join(dir, packageFileInStaging)
	// Every element and the open payload, which the kinds read until the
	// apply ends (close); els are the agents, in manifest order.
	m, _, payload, src, err := readStagedPackageAll(path)
	if err != nil {
		return err
	}
	p.src, p.manifest = src, m
	els := omnpkg.AgentElements(m)
	// The per-row candidate rules of the agent rows are the agent kind's
	// (CA rulings 147, 155 Q3), as for every other kind.
	if p.decisions, err = omnpkg.CheckDecisions(p.mode, m.Elements, decisions); err != nil {
		return err
	}
	if p.packageSHA, err = fileSHA256(path); err != nil {
		return err
	}
	// No default workspace is only a refusal when something of the file has
	// to join it (needsTargetWorkspace, checked once the plan is known).
	var noDefault error
	if !p.replan {
		p.workspaceID, err = p.a.packageTargetWorkspace(workspaceID)
		if omnpkg.CodeOf(err) == packageCodeDefaultWSMissing {
			noDefault, err = err, nil
		}
		if err != nil {
			return err
		}
	}
	// S9 step 1: a new ID is never a live ID, a source ID of the bundle or an
	// ID given to an earlier agent of the same apply.
	taken := map[string]bool{}
	for _, el := range els {
		taken[el.SourceID] = true
	}
	for _, ac := range p.a.agentLoop.GetConfig().Agents.List {
		taken[ac.ID] = true
	}
	ids := make([]string, len(els))
	agentTargets := make(map[string]string, len(els))
	for i, el := range els {
		id, idErr := omnpkg.FreshAgentID(taken)
		if idErr != nil {
			return idErr
		}
		taken[id] = true
		ids[i] = id
		agentTargets[packageAgentRef(el.SourceID)] = id
	}
	// S9 steps 2, 3 and 5: every other kind plans with the agents' IDs in
	// the target lookup; step 4 maps the agents with the merged renames.
	// A replan plans like the upload preview (op preview, a temporary
	// private folder, no receipt written) with the same minted IDs in the
	// target lookup, so its rows are those the apply will plan.
	var renames omnpkg.ImportRenames
	if hasKindElements(m, p.mode) {
		op, kindsDir := omnpkg.RunOpApply, dir
		if p.replan {
			op, kindsDir = omnpkg.RunOpPreview, ""
		}
		if p.kinds, err = p.a.planKindsDecided(p.ctx, p.actor, op, p.mode, kindsDir, agentTargets, p.decisions, m, src, p.replan); err != nil {
			return err
		}
		renames = p.kinds.plan.Renames
		// The kinds' plan warnings (skill_renamed, B3T-08, CA ruling 187)
		// come first, as in the preview and the replan answer.
		p.warnings = appendWarningsOnce(p.warnings, p.kinds.planWarnings()...)
	}
	// An agent the agent kind replaces or merges into is its item (target:
	// the existing agent); only the others take the landed add path.
	kindAgents := p.kinds.agentItems()
	added := make([]omnpkg.ManifestElement, 0, len(els))
	addedIDs := make([]string, 0, len(els))
	for i, el := range els {
		if !kindAgents[packageAgentRef(el.SourceID)] {
			added, addedIDs = append(added, el), append(addedIDs, ids[i])
		}
	}
	els, ids = added, addedIDs
	p.kinds.setDestination(p.workspaceID)
	plans, err := p.a.planPackageAgents(els, payload, p.replan, renames)
	if err != nil {
		return err
	}
	if err := p.addAgentRowFacts(els, payload, plans); err != nil {
		return err
	}
	for i, el := range els {
		g := &packageApplyAgent{sourceID: el.SourceID, el: el, plan: plans[i]}
		for _, s := range m.NeedsSecrets {
			// The result names the created element (FR-041); a row about an
			// element that is not created (a skipped one) has no such ID.
			if s.UsedBy == el.SourceID {
				g.needsSecrets = append(g.needsSecrets, s)
			}
		}
		p.warnings = appendWarningsOnce(p.warnings, g.plan.Warnings...)
		if w, ok := p.a.importedProgramWarning(g.plan.Create.Agent, el.SourceID); ok {
			p.warnings = append(p.warnings, w)
		}
		if snap, ok := p.a.previewSnapshot(p.stagingID, el.SourceID); ok && !p.replan {
			p.warnings = append(p.warnings, changedSincePreview(el.SourceID, snap, previewSnapshotOf(g.plan))...)
		}
		g.plan.Create.Agent.ID = ids[i]
		g.workspaceID = p.kinds.joinTarget(el.SourceID, p.workspaceID)
		p.agents = append(p.agents, g)
	}
	if noDefault != nil && p.needsTargetWorkspace() {
		return noDefault
	}
	return nil
}

// needsTargetWorkspace reports that an agent of the plan has no workspace to
// join: no bundled workspace takes it in and no destination is known.
func (p *packageApplyRun) needsTargetWorkspace() bool {
	for _, g := range p.agents {
		if g.workspaceID == "" {
			return true
		}
	}
	// A replaced or merged agent that no workspace of the file names joins
	// the destination workspace.
	return p.kinds.joinsDestination() && p.kinds.host.Run().DestinationWorkspaceID == ""
}

// addAgentRowFacts puts on every added agent's row, in every mode, the
// candidates it could have updated when there are two or more, whatever its
// decision (CA rulings 159 Q5, 161 QB, 162). In mode New the list is
// information only: New still accepts only add, and an add with a target
// stays 422 not_a_candidate (CheckDecisions). Only in mode Replace or Merge
// does the row also get one line per agent with the same name that is not a
// target, saying why (B8R-08b). The live agents come from the request
// Host's running config; an agents-only bundle in mode New opens no import
// kinds (hasKindElements), so the run builds that Host itself.
func (p *packageApplyRun) addAgentRowFacts(els []omnpkg.ManifestElement, payload map[string][]byte, plans []*packageAgentPlan) error {
	host := p.a.newPackageHost(p.actor, nil)
	if p.kinds != nil && p.kinds.host != nil {
		host = p.kinds.host
	}
	var live []config.AgentConfig
	if cfg := host.RunningConfig(); cfg != nil {
		live = cfg.Agents.List
	}
	notes := p.mode == omnpkg.ItemActionReplace || p.mode == omnpkg.ItemActionMerge
	for i, el := range els {
		raw := elementPayload(el, payload)[packageAgentPath(el.SourceID, omnpkg.AgentRecordName)]
		choices, notTarget, err := omnpkg.AgentAddRowFacts(raw, el.SourceID, live)
		if err != nil {
			return err
		}
		plans[i].TargetChoices = choices
		if notes {
			plans[i].NotTargetNotes = notTarget
		}
	}
	return nil
}

// packageTargetWorkspace resolves the destination: the named workspace (404
// when unknown) or the default one (409 when there is none), FR-035.
func (a *restAPI) packageTargetWorkspace(id *string) (string, error) {
	if id != nil && *id != "" {
		if _, err := readWorkspaceFile(a.homePath, *id); err != nil {
			if errors.Is(err, errWorkspaceNotFound) {
				return "", packageErr(packageCodeWorkspaceNotFound, "workspace_id", *id)
			}
			return "", err
		}
		return *id, nil
	}
	list, err := listWorkspaceFiles(a.homePath)
	if err != nil {
		return "", fmt.Errorf("list workspaces: %w", err)
	}
	for _, ws := range list {
		if ws.IsDefault {
			return ws.ID, nil
		}
	}
	return "", packageErr(packageCodeDefaultWSMissing)
}

// changedSincePreview lists what differs between the preview and apply
// (FR-041, FR-042, Dataset D14): the name, then each skill installed or
// removed and each provider that became configured or lost its key since the
// preview, one changed_since_preview warning per difference.
func changedSincePreview(sourceID string, was, now packagePreviewSnapshot) []packageWarning {
	var out []packageWarning
	add := func(item, msg string) {
		out = append(out, packageWarning{Code: packageCodeChangedSincePreview, ElementSourceID: sourceID,
			Message: msg, Items: []string{item}})
	}
	if was.Name != now.Name {
		add("name", fmt.Sprintf("The name changed since the preview: %q is now taken, so the agent is named %q.", was.Name, now.Name))
	}
	for _, slug := range onlyIn(now.DroppedSkills, was.DroppedSkills) {
		add(slug, fmt.Sprintf("The skill %q was removed since the preview, so it is left out.", slug))
	}
	for _, slug := range onlyIn(was.DroppedSkills, now.DroppedSkills) {
		add(slug, fmt.Sprintf("The skill %q was installed since the preview, so it is kept.", slug))
	}
	for _, id := range onlyIn(was.UnconfiguredProviders, now.UnconfiguredProviders) {
		add(id, fmt.Sprintf("The provider %q was configured since the preview.", id))
	}
	for _, id := range onlyIn(now.UnconfiguredProviders, was.UnconfiguredProviders) {
		add(id, fmt.Sprintf("The provider %q is no longer configured since the preview.", id))
	}
	return out
}

// onlyIn returns the members of a that are not in b, in a's order.
func onlyIn(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// journal writes the import journal: the ordered list of new agent IDs and
// the workspace, no secret and no file content (B2A-15). Once the import is
// committed every write carries its commit time (committed_at).
func (p *packageApplyRun) journal(state omnpkg.JournalState) error {
	return omnpkg.WriteJournal(p.stagingDir, p.importJournal(state))
}

func (p *packageApplyRun) importJournal(state omnpkg.JournalState) omnpkg.JournalFile {
	j := omnpkg.NewImportJournal(state, p.stagingID, p.workspaceID, p.ids())
	j.AgentSources = p.agentSources()
	if len(p.agents) > 0 {
		j.AgentWorkspaces = make(map[string]string, len(p.agents))
		for _, g := range p.agents {
			j.AgentWorkspaces[g.id()] = g.workspaceID
		}
	}
	j.CommittedAt = p.committedAt
	if items := p.kinds.items(); len(items) > 0 {
		// Base S8: a bundle with other kinds writes the version-2 journal
		// with every item and its state; agents only keeps B2's (J6).
		j.Version, j.Mode, j.Items, j.UndoPolicy = omnpkg.JournalVersionItems, p.mode, items, omnpkg.UndoAutomatic
	}
	return j
}

// execute runs the apply and writes the answer (B2A-12, base S9): the
// journal before the first write; phase 10 (the kinds before the agents);
// every pending agent, then phases 20 and 30 of the kinds; each agent joined
// and published one at a time with the journal written again before each
// publication; then phases 40 and 60 of the kinds. The end of phase 60 is the
// commit point. A failure before it undoes the whole import (B2A-18, J2).
func (p *packageApplyRun) execute(w http.ResponseWriter) {
	if !p.kinds.empty() {
		p.kinds.start(p.src, p.agentTargets(), func() error { return p.journal(p.jstate) })
	}
	if err := p.journal(omnpkg.JournalStarted); err != nil { // E1
		_ = os.Remove(filepath.Join(p.stagingDir, omnpkg.JournalName))
		p.a.abortPackageApply(p.stagingID)
		err = fmt.Errorf("write import journal: %w", err)
		p.a.auditApplyRefused(p.actor, p.stagingID, p.mode, p.items(), err)
		writePackageErr(w, "apply", err)
		return
	}
	if p.crashAt(w, "E1") {
		return
	}
	if err := p.kinds.runPhase(p.ctx, packagePhaseBeforeAgents); err != nil {
		if omnpkg.IsFirstItemRefusal(err) {
			p.refuseFirst(w, err) // J1
			return
		}
		p.undo(w, err, packageNoAgentFailed, nil)
		return
	}
	p.agentsStarted = true
	for i, g := range p.agents { // E2 + E4 for every agent
		err := p.createPending(g)
		if err == nil {
			continue
		}
		var refusal *requestRefusalError
		var gaps *toolPolicyCoverageGapError
		if i == 0 && !p.kinds.wrote() && (errors.As(err, &refusal) || errors.As(err, &gaps)) {
			// B2A-13: the first agent refused before any write: nothing is
			// kept, no journal either, and the staging stays usable.
			p.refuseFirst(w, notCreatable(refusalField(refusal), err.Error()))
			return
		}
		p.undo(w, err, i, nil)
		return
	}
	if p.crashAt(w, "E4") {
		return
	}
	for _, phase := range []int{packagePhasePending, packagePhaseWorkspace} {
		if err := p.kinds.runPhase(p.ctx, phase); err != nil {
			p.undo(w, err, packageNoAgentFailed, nil)
			return
		}
	}
	if packageT5.CrashAt == "membership" {
		p.undo(w, errors.New("fault before the join (crash seam)"), 0, nil) // D7 rows 2, 6, 18
		return
	}
	for i, g := range p.agents {
		if err := p.journal(omnpkg.JournalStarted); err != nil { // B2A-15: again before each publication
			p.undo(w, fmt.Errorf("write import journal before publication %d: %w", i+1, err), i, nil)
			return
		}
		leave, crashed, err := p.joinAndPublish(g) // E8, E9, commit rename
		if crashed != "" {
			p.stopAtCrash(w, crashed)
			return
		}
		if err != nil {
			p.undo(w, err, i, &leave)
			return
		}
	}
	for _, phase := range []int{packagePhaseJoin, packagePhaseLast} {
		if err := p.kinds.runPhase(p.ctx, phase); err != nil {
			p.undo(w, err, packageNoAgentFailed, nil)
			return
		}
	}
	p.afterCommit(w)
}

// packageNoAgentFailed is the failed index of undo when the failing step is
// not an agent step (a kind item).
const packageNoAgentFailed = -1

// refuseFirst answers a refusal before anything was written (B2A-13 for the
// first agent, J1 for the first kind item): no journal is kept, the staging
// stays usable and one refused audit entry names the items.
func (p *packageApplyRun) refuseFirst(w http.ResponseWriter, err error) {
	p.close()
	_ = os.Remove(filepath.Join(p.stagingDir, omnpkg.JournalName))
	p.a.abortPackageApply(p.stagingID)
	p.a.auditApplyRefused(p.actor, p.stagingID, p.mode, p.items(), err)
	writePackageErr(w, "apply", err)
}

func refusalField(r *requestRefusalError) string {
	if r == nil {
		return ""
	}
	return r.field
}

// crashAt stops the apply at step as a crash would: no compensation, the
// staging kept for start-up recovery. Only the crash seam reaches it.
func (p *packageApplyRun) crashAt(w http.ResponseWriter, step string) bool {
	if packageT5.CrashAt != step {
		return false
	}
	p.stopAtCrash(w, step)
	return true
}

func (p *packageApplyRun) stopAtCrash(w http.ResponseWriter, step string) {
	if err := p.a.packageRegistry().NeedsCleanup(p.stagingID); err != nil {
		slog.Warn("packages: crash seam: mark staging", "staging_id", p.stagingID, "error", err)
	}
	jsonErr(w, http.StatusInternalServerError, errPackageCrashSeam.Error()+": "+step)
}

// packageCrash is the panic value of a crash seam inside the join helper's
// lock hold ("after-membership", "self-row", "rename"). Unwinding releases the
// helper's lock through its defer but skips its C1, as a crash would (spec
// N2); joinAndPublish recovers it. Only the crash seam (nil in production)
// raises it.
type packageCrash struct{ step string }

func crashInsideHelper(step string) {
	if packageT5.CrashAt == step {
		panic(packageCrash{step: step})
	}
}

// createPending is E2 + E4 for one agent: the coverage check and the D10
// re-check under configMu, then CreatePendingState. config.json is never
// written (FR-034).
func (p *packageApplyRun) createPending(g *packageApplyAgent) error {
	c := &g.plan.Create
	err := p.a.withToolPolicyCoverageCheck(
		func(cfg *config.Config) { cfg.Agents.List = append(cfg.Agents.List, c.Agent) },
		func() error {
			if err := p.a.recheckAgentMaxToolIterationsLocked(c); err != nil {
				return err
			}
			agent := c.Agent
			if _, err := agentstore.New(p.a.homePath).CreatePendingState(agent.ID, &agent, c.Soul, g.plan.AgentMD); err != nil {
				return fmt.Errorf("create pending agent: %w", err)
			}
			return nil
		})
	if err != nil {
		return err
	}
	switch packageT5.CreatePendingFault {
	case "soul":
		return errors.New("create pending agent: SOUL.md replace failed (fault seam)")
	case "agentmd":
		return errors.New("create pending agent: AGENT.md replace failed (fault seam)")
	}
	return nil
}

// joinAndPublish is the one lock hold of mechanism step 2 for one agent: join
// W, seed the self-row, sync the workspace and delegation directories, then
// publish. On failure the helper has already run C1 under the same hold.
// crashed names the crash seam step that stopped it (no C1 ran); it is empty
// in production.
func (p *packageApplyRun) joinAndPublish(g *packageApplyAgent) (leave systools.LeaveResult, crashed string, err error) {
	defer func() {
		if r := recover(); r != nil {
			c, ok := r.(packageCrash)
			if !ok {
				panic(r)
			}
			crashed = c.step
		}
	}()
	cfg := p.a.agentLoop.GetConfig()
	opts := systools.WorkspaceMembershipOptions{
		Home:             p.a.homePath,
		SelfEdgeExcluded: cfg.SelfEdgeExcludeAgentIDSet,
		DepthCeiling:     func() int { return delegationDepthCeiling(cfg) },
		SaveDelegation:   packageT5.SaveDelegation,
		WriteWorkspace:   packageT5.WriteWorkspace,
		AfterMembershipWrite: func(wsID, agentID string) {
			if packageT5.AfterMembershipWrite != nil {
				packageT5.AfterMembershipWrite(wsID, agentID)
			}
			crashInsideHelper("after-membership")
		},
	}
	id := g.id()
	// CA ruling 164: a join into a workspace a bundle workspace writes is a
	// link of that workspace's revision chain. The chained helper compares
	// the last link inside its own lock hold (nothing joined on a
	// difference) and returns the next one, which phase 60 compares with.
	// Any other workspace: prev "" compares nothing, as before.
	prev, chained := p.kinds.lastChainRevision(g.workspaceID)
	rev, leave, err := systools.JoinWorkspaceTeamAndPublishChained(opts, g.workspaceID, id, prev, func() error {
		crashInsideHelper("self-row") // the helper seeds the self-row before publish
		delegationPath, pathErr := workspace.DelegationStorePath(p.a.homePath, g.workspaceID)
		if pathErr != nil {
			return pathErr
		}
		// The prompt folder (SOUL.md, AGENT.md) and its entry in agents/ are
		// made durable before the commit rename: a failure here is an import
		// failure and is undone, never a published agent without its prompt.
		agentsDir := filepath.Join(p.a.homePath, "agents")
		for _, dir := range []string{
			filepath.Join(agentsDir, id), agentsDir,
			filepath.Join(p.a.homePath, "workspaces"), filepath.Dir(delegationPath),
		} {
			if syncErr := syncPackageDir(dir); syncErr != nil {
				return fmt.Errorf("sync before publish: %w", syncErr)
			}
		}
		store := agentstore.New(p.a.homePath)
		if packageT5.PublishRename != nil {
			from := filepath.Join(store.Dir(), id+".pending")
			if renameErr := packageT5.PublishRename(from, filepath.Join(store.Dir(), id+".json")); renameErr != nil {
				return fmt.Errorf("publish pending agent: rename: %w", renameErr)
			}
		}
		pubErr := store.PublishPending(id)
		if errors.Is(pubErr, agentstore.ErrPublishNotDurable) {
			// Chief ruling 1: the rename happened, so the agent is visible.
			// Report it as a warning; an undo removes it like any published agent.
			g.notDurable = true
			slog.Warn("packages: imported agent published, but the directory sync failed", "agent_id", id, "error", pubErr)
			pubErr = nil
		}
		if pubErr == nil {
			g.published = true
			crashInsideHelper("rename") // published; the journal still says started
		}
		return pubErr
	})
	if chained && err == nil {
		p.kinds.recordChainRevision(g.workspaceID, rev)
	}
	return leave, "", packageChainRefusal(g.workspaceID, err)
}

// discardPending is S1a's C2 for one agent (or the DiscardPending seam).
func (p *packageApplyRun) discardPending(id string) error {
	if packageT5.DiscardPending != nil {
		return packageT5.DiscardPending(id)
	}
	return agentstore.New(p.a.homePath).DiscardPending(id)
}

// packageUndoStepRemove is details.failed_step when removing an agent the
// import had already published failed (C1 and C2 are S1a's steps).
const packageUndoStepRemove = "remove"

// packageUndo is the outcome of undoing an import.
type packageUndo struct {
	removed    []gen.PackageImportRemovedAgent // published agents removed, manifest order
	agentRows  []gen.PackageItemRow            // fully removed published agents, newest first
	leftovers  []string
	failedStep string
	agentID    string // the agent of the first failed step
	errs       []error
	// causeRef is the bundle ref of the item whose apply step failed, and
	// failedRef the ref of the kind item whose undo failed first (base K8).
	// Both stay empty for a bundle of agents only (J6).
	causeRef  string
	failedRef string
	// cause is the failure that started the undo. A kind step refused by its
	// compare (target_changed, D8-6 E2, B8R-07) makes a complete undo answer
	// 409 target_changed with the undone details.
	cause error
}

// undoneReason is details.reason of an undo of an import with kinds
// (PackageImportUndoneDetails): the reason of a target_changed cause
// (changed_since_preview when the kind says so, else target_changed),
// step_failed for any other cause.
func (u *packageUndo) undoneReason() string {
	var pe *omnpkg.PackageError
	if !errors.As(u.cause, &pe) || pe.Code != omnpkg.CodeTargetChanged {
		return omnpkg.UndoneReasonStepFailed
	}
	if pe.Detail["reason"] == omnpkg.UndoneReasonChangedSincePreview {
		return omnpkg.UndoneReasonChangedSincePreview
	}
	return omnpkg.UndoneReasonTargetChanged
}

func (u *packageUndo) fail(step, agentID string, err error, leftovers ...string) {
	if u.failedStep == "" {
		u.failedStep, u.agentID = step, agentID
	}
	u.leftovers = append(u.leftovers, leftovers...)
	u.errs = append(u.errs, err)
}

// undo answers a failure before the commit point by undoing the whole import
// (B2A-18), in reverse manifest order and continuing past failures: the
// failing agent (index failed) through S1a's compensation (C1 already ran
// inside the join helper and leave is its outcome, nil when the join was not
// reached; C2 always), every other agent not published through S1a's discard,
// and every published agent through the landed delete cascade with its
// current revision. It answers 500 import_rolled_back or
// import_rollback_incomplete (B2A-19) naming the agents removed with their
// work (B2A-21) and writes one package_import audit entry with the same IDs
// and counts.
//
// With other kinds (base S9, J2) the kind items are undone around the agents,
// newest first: phases 60 and 40, then the owned items of phase 20 before
// their owners, then the agents, then phase 30 and phase 10. The decision is
// journaled as rolling_back before the first reverse step (W7); when that
// write fails nothing is undone now and start-up recovery does it (L-R).
func (p *packageApplyRun) undo(w http.ResponseWriter, cause error, failed int, leave *systools.LeaveResult) {
	logsafeError("packages: import failed before the commit point; undoing it",
		"staging_id", p.stagingID, "agent_ids", p.ids(), "error", cause)
	u := &packageUndo{cause: cause}
	if !p.kinds.empty() {
		u.causeRef = p.failedRef(failed)
		p.jstate = omnpkg.JournalRollingBack
		if err := p.journal(omnpkg.JournalRollingBack); err != nil {
			p.answerDeferred(w, u, err)
			return
		}
	}
	p.undoKinds(u, func(phase int) bool { return phase >= packagePhaseJoin })
	p.undoKinds(u, func(phase int) bool { return phase == packagePhasePending })
	if p.agentsStarted {
		p.undoAgents(u, failed, leave)
	}
	p.undoKinds(u, func(phase int) bool { return phase < packagePhaseJoin && phase != packagePhasePending })
	p.answerUndo(w, u)
}

// failedRef is the bundle ref of the failed step: the agent at index failed,
// otherwise the kind item whose Write or Publish failed.
func (p *packageApplyRun) failedRef(failed int) string {
	if failed >= 0 && failed < len(p.agents) {
		return packageAgentRef(p.agents[failed].sourceID)
	}
	if it, ok := p.kinds.loop.Failed(); ok {
		return it.Ref
	}
	return ""
}

// undoKinds undoes the selected phases of the kind items. A failed item is
// a leftover named by omnpkg.ItemLeftover, with its kind as the failed step
// and its ref as failed_ref (base K8). A failed journal write after an undone item is
// logged: the final journal write carries every state again.
func (p *packageApplyRun) undoKinds(u *packageUndo, sel func(phase int) bool) {
	for _, err := range p.kinds.undo(p.ctx, sel) {
		var ue *omnpkg.ItemUndoError
		if !errors.As(err, &ue) {
			slog.Error("packages: journal write during the undo failed", "staging_id", p.stagingID, "error", err)
			continue
		}
		if u.failedStep == "" {
			u.failedRef = ue.Item.Ref
		}
		u.fail(ue.Item.Kind, "", err, omnpkg.ItemLeftover(ue))
	}
}

// undoAgents is the landed B2 agent undo (B2A-18), in reverse manifest order.
func (p *packageApplyRun) undoAgents(u *packageUndo, failed int, leave *systools.LeaveResult) {
	removed := make([]*gen.PackageImportRemovedAgent, len(p.agents))
	for i := len(p.agents) - 1; i >= 0; i-- {
		g := p.agents[i]
		switch {
		case g.published:
			row, ok, err := p.removePublished(g)
			if ok {
				removed[i] = &row
			}
			if err != nil {
				u.fail(packageUndoStepRemove, g.id(), fmt.Errorf("remove agent %s: %w", g.id(), err), omnpkg.LeftoverAgentRecord)
			} else if ok {
				u.agentRows = append(u.agentRows, packageRemovedAgentRow(packageAgentRef(g.sourceID), g.sourceID, row.Name, row.NewId))
			}
			if err == nil || errors.Is(err, errImportedFilesLeft) {
				// The agent's record is gone, with or without its files. The
				// normal delete's step for what a removed agent may have left
				// running (allowances, preview servers).
				p.a.agentLoop.EndAgentAllowances(g.id())
			}
		case i == failed:
			p.compensate(u, g, leave)
		default:
			if err := p.discardPending(g.id()); err != nil {
				u.fail(omnpkg.StepC2, g.id(), fmt.Errorf("discard pending agent %s: %w", g.id(), err), omnpkg.DiscardLeftovers(err)...)
			}
		}
	}
	for _, row := range removed {
		if row != nil {
			u.removed = append(u.removed, *row)
		}
	}
}

// answerDeferred is L-R: the rolling_back journal could not be written, so
// no undo step ran; the staging waits for start-up recovery, which undoes
// the import. 500 import_rollback_incomplete with deferred.
func (p *packageApplyRun) answerDeferred(w http.ResponseWriter, u *packageUndo, err error) {
	p.close()
	slog.Error("packages: rolling_back journal not written; the next start undoes the import",
		"staging_id", p.stagingID, "error", err)
	fields := map[string]string{"outcome": "rollback_incomplete", "staging_id": p.stagingID,
		"workspace_id": p.workspaceID, "agent_count": strconv.Itoa(len(p.agents)), "mode": p.mode,
		"items": strings.Join(p.items(), ","), "deferred": "true"}
	if aerr := p.a.packageAudit("import", p.actor, strings.Join(p.ids(), ","), fields); aerr != nil {
		slog.Error("packages: audit of a deferred undo failed", "staging_id", p.stagingID, "error", aerr)
	}
	if nerr := p.a.packageRegistry().NeedsCleanup(p.stagingID); nerr != nil {
		slog.Warn("packages: mark staging needs-cleanup", "staging_id", p.stagingID, "error", nerr)
	}
	deferred, reason := true, u.undoneReason()
	details := gen.PackageImportUndoneDetails{StagingId: p.stagingID, Deferred: &deferred, Reason: &reason}
	if u.causeRef != "" {
		details.FailedRef = &u.causeRef
	}
	writePackageError(w, packageErr(omnpkg.CodeImportRollbackIncomplete), packageUndoneDetails(details))
}

// compensate is S1a's rollback of the agent whose step failed: C1 from the
// join helper's outcome, then C2 (revision 7).
func (p *packageApplyRun) compensate(u *packageUndo, g *packageApplyAgent, leave *systools.LeaveResult) {
	plan := omnpkg.RollbackPlan{DiscardPendingRecord: func() error { return p.discardPending(g.id()) }}
	if leave != nil {
		plan.MembershipAttempted = leave.MembershipRemoved || leave.FailedStage != ""
		c1Err := fmt.Errorf("leave failed at %s", leave.FailedStage)
		switch leave.FailedStage {
		case systools.LeaveStageReadWorkspace, systools.LeaveStageWriteMembership:
			plan.RemoveMembership = func() error { return c1Err }
		case systools.LeaveStageReadDelegation, systools.LeaveStageSaveDelegation:
			plan.RemoveEdges = func() error { return c1Err }
		}
	}
	res := omnpkg.RunRollback(plan)
	if !res.Complete {
		u.fail(res.FailedStep, g.id(), errors.Join(res.Errors...), res.Leftovers...)
	}
}

// removePublished removes one agent this import had already published
// through the landed cascade (B2A-18) and reports the cascade's counts. When
// the removal fails after the cascade already did work (for example a cleanup
// failure after its chats were deleted, FR-037: the record stays), the row
// still comes back with the error, so the answer and the audit entry name the
// work that is gone (B2A-21); ok is false when there is no such work to name.
func (p *packageApplyRun) removePublished(g *packageApplyAgent) (row gen.PackageImportRemovedAgent, ok bool, err error) {
	ctx := p.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := removeImportedAgent(p.a.homePath, g.id(), p.a.deleteCascadeStore(), func(sessionID string) string {
		return p.a.stopBeforeDeleteFor(ctx, sessionID, p.actor)
	}, systools.WebsiteLoginCleanup(p.a.credStore, p.a.homePath, p.a.packageAuditLogger(), p.actor, ""))
	row = gen.PackageImportRemovedAgent{
		NewId: g.id(), Name: g.plan.Name,
		SessionsDeleted: res.SessionsDeleted, SessionsKeptShared: res.SessionsPreservedShared,
		TasksUnassigned: res.TasksUnassigned, WorkspacesUpdated: res.WorkspacesUpdated,
		DelegationLinesRemoved: res.EdgesRemoved,
	}
	if err != nil {
		didWork := res.SessionsDeleted+res.SessionsPreservedShared+res.TasksUnassigned+
			res.WorkspacesUpdated+res.EdgesRemoved > 0
		return row, didWork, err
	}
	return row, true, nil
}

// rollbackItemRows reports completed inverses, newest first. A ref may span
// several phases: do not claim it was undone if a phase was kept or still
// needs undo. Standalone agents were published before the kind joins.
func (p *packageApplyRun) rollbackItemRows(u *packageUndo) []gen.PackageItemRow {
	if p.kinds.empty() || p.kinds.loop == nil {
		return u.agentRows
	}
	items := p.kinds.loop.ItemsNewestFirst()
	seen := make(map[string]bool)
	for _, it := range items {
		switch it.State {
		case omnpkg.ItemStateKept, omnpkg.ItemStateApplying, omnpkg.ItemStateWritten, omnpkg.ItemStatePublished:
			seen[it.Ref] = true
		}
	}
	labels := make(map[string]omnpkg.ItemRow, len(p.kinds.plan.Rows))
	for _, row := range p.kinds.plan.Rows {
		labels[row.Ref] = row
	}
	var rows []gen.PackageItemRow
	join := 0
	for _, it := range items {
		if it.State != omnpkg.ItemStateUndone || seen[it.Ref] {
			continue
		}
		seen[it.Ref] = true
		rows = append(rows, packageUndoneItemRow(it, labels[it.Ref]))
		if it.Phase >= packagePhaseJoin {
			join++
		}
	}
	return slices.Insert(rows, join, u.agentRows...)
}

// answerUndo writes the undo's audit entry, journal and answer.
func (p *packageApplyRun) answerUndo(w http.ResponseWriter, u *packageUndo) {
	p.close()
	complete := len(u.errs) == 0
	fields := map[string]string{"outcome": "rolled_back", "staging_id": p.stagingID, "workspace_id": p.workspaceID,
		"agent_count": strconv.Itoa(len(p.agents)), "mode": p.mode, "items": strings.Join(p.items(), ",")}
	if !complete {
		fields["outcome"], fields["failed_step"] = "rollback_incomplete", u.failedStep
	}
	work, err := packageAuditWork(u.removed)
	if err != nil {
		slog.Error("packages: encode the removed agents for the audit entry", "staging_id", p.stagingID, "error", err)
	} else {
		fields["removed_with_work"] = work
	}
	if p.kinds != nil {
		// CA ruling 114: the credentials the undo deleted, names only.
		if names := p.kinds.host.credentialsDeleted(); names != "" {
			fields["credentials_deleted"] = names
		}
	}
	if err := p.a.packageAudit("import", p.actor, strings.Join(p.ids(), ","), fields); err != nil {
		slog.Error("packages: audit of an undone import failed", "staging_id", p.stagingID, "error", err)
	}
	removed := u.removed
	if removed == nil {
		removed = []gen.PackageImportRemovedAgent{}
	}
	details := gen.PackageImportUndoneDetails{StagingId: p.stagingID, RemovedWithWork: &removed}
	if items := p.rollbackItemRows(u); len(items) > 0 {
		details.RemovedItems = &items
	}
	if !p.kinds.empty() {
		reason := u.undoneReason()
		details.Reason = &reason
		ref := u.causeRef
		if !complete && u.failedRef != "" {
			ref = u.failedRef
		}
		if ref != "" {
			details.FailedRef = &ref
		}
	}
	reg := p.a.packageRegistry()
	if complete {
		// CA rulings 78, 80: a complete rollback names the files it kept
		// because it cannot prove the import made them; they never make it
		// incomplete.
		if all := p.kinds.unverified(); len(all) > 0 {
			listed, count := omnpkg.ListLeftovers(all)
			details.Leftovers, details.LeftoverCount = &listed, &count
		}
		if err := p.journal(omnpkg.JournalRolledBack); err != nil {
			slog.Warn("packages: write rolled_back journal", "staging_id", p.stagingID, "error", err)
		}
		if err := reg.FinishApply(p.stagingID); err != nil {
			slog.Warn("packages: retire rolled-back staging", "staging_id", p.stagingID, "error", err)
		}
		p.a.forgetPreview(p.stagingID)
		// B8R-07: a step refused by its compare wrote nothing and everything
		// before it is undone: 409 target_changed with details.target and the
		// undone details; any other cause is import_rolled_back.
		var changed *omnpkg.PackageError
		if errors.As(u.cause, &changed) && changed.Code == omnpkg.CodeTargetChanged {
			writePackageError(w, changed, packageUndoneDetails(details))
			return
		}
		writePackageError(w, packageErr(omnpkg.CodeImportRolledBack), packageUndoneDetails(details))
		return
	}
	slog.Error("packages: import undo incomplete", "staging_id", p.stagingID, "agent_id", u.agentID,
		"failed_step", u.failedStep, "leftovers", u.leftovers, "errors", errors.Join(u.errs...))
	if err := p.journal(omnpkg.JournalRollbackIncomplete); err != nil {
		slog.Warn("packages: write rollback_incomplete journal", "staging_id", p.stagingID, "error", err)
	}
	if err := reg.NeedsCleanup(p.stagingID); err != nil {
		slog.Warn("packages: mark staging needs-cleanup", "staging_id", p.stagingID, "error", err)
	}
	// CA ruling 133: what could not be removed first, then the unverified
	// entries (which never made this incomplete); capped at 50 with the full
	// number of both (ruling 80).
	leftovers, count := omnpkg.ListLeftovers(append(append([]string{}, u.leftovers...), p.kinds.unverified()...))
	step, agentID := u.failedStep, u.agentID
	details.Leftovers, details.LeftoverCount, details.FailedStep = &leftovers, &count, &step
	if agentID != "" {
		details.AgentId = &agentID
	}
	writePackageError(w, packageErr(omnpkg.CodeImportRollbackIncomplete), packageUndoneDetails(details))
}

// packageUndoneDetails is the generated undone details as the generic details
// map writePackageError merges (B2A-19, B2A-21; contract
// PackageImportUndoneDetails).
func packageUndoneDetails(d gen.PackageImportUndoneDetails) map[string]any {
	out := map[string]any{"staging_id": d.StagingId}
	if d.RemovedWithWork != nil {
		out["removed_with_work"] = *d.RemovedWithWork
	}
	if d.RemovedItems != nil {
		out["removed_items"] = *d.RemovedItems
	}
	if d.Leftovers != nil {
		out["leftovers"] = *d.Leftovers
	}
	if d.LeftoverCount != nil {
		out["leftover_count"] = *d.LeftoverCount
	}
	if d.FailedStep != nil {
		out["failed_step"] = *d.FailedStep
	}
	if d.AgentId != nil {
		out["agent_id"] = *d.AgentId
	}
	if d.FailedRef != nil {
		out["failed_ref"] = *d.FailedRef
	}
	if d.Reason != nil {
		out["reason"] = *d.Reason
	}
	if d.Deferred != nil {
		out["deferred"] = *d.Deferred
	}
	return out
}

// packageAuditWork is the removed_with_work audit field: the removed agents'
// IDs and the cascade's counts as a JSON array, no name and no content
// (B2A-21).
func packageAuditWork(rows []gen.PackageImportRemovedAgent) (string, error) {
	type auditRow struct { // not-wire-format: one audit log detail field, written to the audit file and never sent to the SPA
		NewID                  string `json:"new_id"`
		SessionsDeleted        int    `json:"sessions_deleted"`
		SessionsKeptShared     int    `json:"sessions_kept_shared"`
		TasksUnassigned        int    `json:"tasks_unassigned"`
		WorkspacesUpdated      int    `json:"workspaces_updated"`
		DelegationLinesRemoved int    `json:"delegation_lines_removed"`
	}
	out := make([]auditRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, auditRow{NewID: r.NewId, SessionsDeleted: r.SessionsDeleted,
			SessionsKeptShared: r.SessionsKeptShared, TasksUnassigned: r.TasksUnassigned,
			WorkspacesUpdated: r.WorkspacesUpdated, DelegationLinesRemoved: r.DelegationLinesRemoved})
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

// removeImportedAgent removes an agent an import published, through the
// landed RunAgentDeleteCascade unchanged with the agent's current revision
// (B2A-18: a changed or used agent is removed anyway, with its work; a
// revision that moves while it runs is read again). A record a person already
// deleted counts as removed: the cascade still clears what refers to the
// agent. Then the import's own files go (AGENT.md; SOUL.md if the record
// delete left it) and the folder when it is empty: files a person put there
// stay with the folder (the normal delete keeps them).
func removeImportedAgent(home, id string, sessions systools.AgentSessionStore, stop func(string) string, more ...systools.AgentCleanup) (systools.AgentDeleteCascadeResult, error) {
	store := agentstore.New(home)
	var res systools.AgentDeleteCascadeResult
	const attempts = 3
	for attempt := 1; ; attempt++ {
		rev, err := store.PeekRevision(id)
		missing := errors.Is(err, entity.ErrNotFound)
		if err != nil && !missing {
			return res, fmt.Errorf("read the agent revision: %w", err)
		}
		res = systools.RunAgentDeleteCascade(home, id, rev, sessions, stop, more...)
		if res.CleanupFailed {
			return res, fmt.Errorf("delete cascade cleanup failed: %s", strings.Join(res.Warnings, "; "))
		}
		if res.DeletionErr == nil {
			break
		}
		if errors.Is(res.DeletionErr, agentstore.ErrRevisionConflict) && attempt < attempts {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(store.Dir(), id+".json")); errors.Is(statErr, os.ErrNotExist) {
			break // the record is gone: removed
		}
		return res, fmt.Errorf("delete the agent record: %w", res.DeletionErr)
	}
	if err := removeImportedFiles(home, id); err != nil {
		return res, fmt.Errorf("%w: %w", errImportedFilesLeft, err)
	}
	return res, nil
}

// errImportedFilesLeft marks an error of removeImportedAgent that came after
// the agent's record was removed: the agent is gone, some of its imported
// files are not.
var errImportedFilesLeft = errors.New("the agent's record is removed, its imported files are not")

// removeImportedFiles removes the import's own files of a removed agent and
// its folder when nothing else is left in it.
func removeImportedFiles(home, id string) error {
	if err := agentstore.ValidateAgentID(id); err != nil {
		return err
	}
	dir := filepath.Join(home, "agents", id)
	for _, name := range []string{omnpkg.AgentInstructionsNm, omnpkg.AgentSoulName} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", name, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the agent folder: %w", err)
	}
	if len(entries) > 0 {
		return nil
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the empty agent folder: %w", err)
	}
	return nil
}
