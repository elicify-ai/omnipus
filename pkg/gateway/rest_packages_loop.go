// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_loop.go — epic #1094 landing 1, base S9: the non-agent part of
// an import over every registered kind (omnpkg.Kinds()). The agents keep the
// landed B2 path in rest_packages_apply.go (phases 20 and 40); this file plans
// the kinds (allocation steps 2, 3 and 5), writes their journal items through
// omnpkg.ImportLoop and undoes them. It names no kind.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Import phases (S9 phase table).
const (
	packagePhaseBeforeAgents = 10 // skill, connector, work_files, knowledge
	packagePhasePending      = 20 // agents pending, then the owned kinds
	packagePhaseWorkspace    = 30 // workspace instructions and record
	packagePhaseJoin         = 40 // agents joined and published
	packagePhaseLast         = 60 // team settings, delegation lines, other joins (J7)
)

// kindPlanResult is one kind's plan for preview (BE2's preview rows) and apply.
type kindPlanResult struct {
	Kind string
	Plan omnpkg.KindPlan
	Rows []gen.PackageItemRow
}

// packageKinds is the kind part of one import run: the merged plan, the
// host the kinds see and, at apply, the loop over the journal items.
type packageKinds struct {
	plan    *omnpkg.ImportPlan
	host    *packageHost
	loop    *omnpkg.ImportLoop
	private *omnpkg.DirStore
}

// planWarnings is every kind's plan warnings in kind order (B3T-08, CA
// ruling 187); nil without kind plans.
func (k *packageKinds) planWarnings() []packageWarning {
	if k == nil || k.plan == nil {
		return nil
	}
	var out []packageWarning
	for _, kp := range k.plan.Kinds {
		out = append(out, warningsFromEngine(kp.Plan.Warnings)...)
	}
	return out
}

// planPackageKinds runs every registered kind's Plan over the bundle's
// elements (S9 allocation steps 2, 3 and 5) for the preview: no agent IDs are
// minted, so a kind sees only the targets of the kinds planned before it. It
// writes nothing. The agents are mapped with the returned renames.
func (a *restAPI) planPackageKinds(ctx context.Context, actor string, m *omnpkg.Manifest, src omnpkg.PayloadSource, preview bool) (omnpkg.ImportRenames, []kindPlanResult, error) {
	op := omnpkg.RunOpApply
	if preview {
		op = omnpkg.RunOpPreview
	}
	k, err := a.planKindsWith(ctx, actor, op, "", "", nil, m, src, preview)
	if err != nil {
		return omnpkg.ImportRenames{}, nil, err
	}
	out := make([]kindPlanResult, 0, len(k.plan.Kinds))
	for _, kp := range k.plan.Kinds {
		rows := make([]gen.PackageItemRow, 0, len(kp.Plan.Rows))
		for _, r := range kp.Plan.Rows {
			rows = append(rows, packageItemRowWire(r))
		}
		out = append(out, kindPlanResult{Kind: kp.Type, Plan: kp.Plan, Rows: rows})
	}
	return k.plan.Renames, out, nil
}

// planKindsWith plans the kinds with agents (bundle ref → new ID) already in
// the target lookup (S9 step 1). A bundle with no element of a registered
// kind plans nothing and opens nothing (J6). Otherwise the run's private
// folder (I23, never nil) is stagingDir's private/ for an apply, and a
// temporary folder removed after planning when stagingDir is "" (preview).
func (a *restAPI) planKindsWith(ctx context.Context, actor, op, mode, stagingDir string, agents map[string]string, m *omnpkg.Manifest, src omnpkg.PayloadSource, preview bool) (*packageKinds, error) {
	return a.planKindsDecided(ctx, actor, op, mode, stagingDir, agents, nil, m, src, preview)
}

// planKindsDecided is planKindsWith with the person's decisions by bundle
// ref (RunContext.Decisions, after omnpkg.CheckDecisions): each kind applies
// its per-row candidate rules to them during Plan (CA ruling 147).
func (a *restAPI) planKindsDecided(ctx context.Context, actor, op, mode, stagingDir string, agents map[string]string,
	decisions map[string]omnpkg.Decision, m *omnpkg.Manifest, src omnpkg.PayloadSource, preview bool,
) (*packageKinds, error) {
	return a.planKindsOf(ctx, packageImportKinds(), actor, op, mode, stagingDir, agents, decisions, m, src, preview)
}

// planKindsOf is planKindsDecided over the given kinds only (a subset of the
// import kinds, in their order).
func (a *restAPI) planKindsOf(ctx context.Context, kinds []omnpkg.ItemKind, actor, op, mode, stagingDir string, agents map[string]string,
	decisions map[string]omnpkg.Decision, m *omnpkg.Manifest, src omnpkg.PayloadSource, preview bool,
) (*packageKinds, error) {
	plan := &omnpkg.ImportPlan{}
	for ref, id := range agents {
		plan.SetTarget(ref, id)
	}
	run := &omnpkg.RunContext{Op: op, Mode: mode, Decisions: decisions, Targets: plan, UndoPolicy: omnpkg.UndoAutomatic}
	host := a.newPackageHost(actor, run)
	k := &packageKinds{plan: plan, host: host}
	if !hasKindElements(m, mode) {
		return k, nil
	}
	dir := filepath.Join(stagingDir, omnpkg.StagingPrivateDir)
	if stagingDir == "" {
		tmp, err := os.MkdirTemp("", "omnipus-import-plan-")
		if err != nil {
			return nil, fmt.Errorf("make the preview's private folder: %w", err)
		}
		defer func() {
			if err := os.RemoveAll(tmp); err != nil {
				slog.Warn("packages: remove the preview's private folder", "error", err)
			}
		}()
		dir = tmp
	}
	priv, err := omnpkg.OpenDirStore(dir)
	if err != nil {
		return nil, fmt.Errorf("open the import's private folder: %w", err)
	}
	run.Private, k.private = priv, priv
	if stagingDir == "" {
		defer k.close()
	}
	if err := omnpkg.PlanKindsInto(ctx, host, plan, kinds, m.Elements, src, preview); err != nil {
		k.close()
		return nil, err
	}
	// CA ruling 156 H3: the merged renames, after every kind has planned;
	// the agent kind maps a replaced or merged record with them at Write.
	run.Renames = plan.Renames
	// CA ruling 161 QA: a replaced or merged agent a bundle workspace names
	// joins through that workspace's team line, never also the destination.
	omnpkg.DropBundleJoinedAgentJoins(plan)
	if err := omnpkg.WarnAgentSkillsDropped(host, plan, src); err != nil {
		k.close()
		return nil, err
	}
	return k, nil
}

// hasKindElements reports an element of an import kind in the bundle. An
// agent counts only in modes replace and merge, the only modes the agent
// kind plans in (CA ruling 155 Q3): a bundle of agents only imported as new
// stays the landed B2 import and opens nothing (J6).
func hasKindElements(m *omnpkg.Manifest, mode string) bool {
	types := map[string]bool{}
	for _, k := range packageImportKinds() {
		types[k.Info().Type] = true
	}
	if mode != omnpkg.ItemActionReplace && mode != omnpkg.ItemActionMerge {
		delete(types, omnpkg.ElementTypeAgent)
	}
	for _, el := range m.Elements {
		if types[el.Type] {
			return true
		}
	}
	return false
}

// close releases the private folder.
func (k *packageKinds) close() {
	if k == nil || k.private == nil {
		return
	}
	if err := k.private.Close(); err != nil {
		slog.Warn("packages: close the import's private folder", "error", err)
	}
	k.private = nil
}

// packageAgentRef is an agent's bundle ref (base S2).
func packageAgentRef(sourceID string) string { return omnpkg.ElementTypeAgent + ":" + sourceID }

// packageAgentKindLabel is the group heading of agent rows (PackageItemRow
// kind_label, plural like "Skills").
const packageAgentKindLabel = "Agents"

// packageAgentRow is the one agent row of the import preview and the import
// result (lead ruling (A), 4 Dec 2026: BE2's preview calls it, no second
// builder). An agent is always added as new. newID "" builds the preview row
// (proposed_name, bytes); otherwise the result row (final_name, new_id and
// the workspace the agent joined).
func packageAgentRow(el omnpkg.ManifestElement, plan *packageAgentPlan, newID, workspaceID string) omnpkg.ItemRow {
	agent := plan.Create.Agent
	kind := omnpkg.PlanKindMain
	switch {
	case agent.IsExternalCLIWorker():
		kind = omnpkg.PlanKindExternalWorker
	case agent.IsWorker():
		kind = omnpkg.PlanKindWorker
	}
	row := omnpkg.ItemRow{Ref: packageAgentRef(el.SourceID), Kind: omnpkg.ElementTypeAgent, KindLabel: packageAgentKindLabel,
		SourceID: el.SourceID, Name: el.Name, Action: omnpkg.RowActionAdd, AgentKind: kind, OpenTarget: "agent",
		Renamed: plan.Name != el.Name, TargetChoices: plan.TargetChoices, Details: plan.NotTargetNotes}
	if newID == "" {
		row.ProposedName, row.Bytes = plan.Name, el.Bytes
		return row
	}
	row.FinalName, row.NewID, row.WorkspaceID = plan.Name, newID, workspaceID
	return row
}

// agentItems is the set of bundle agent refs the agent kind planned (Replace
// or Merge into an existing agent); nil when it planned none.
func (k *packageKinds) agentItems() map[string]bool {
	if k == nil || k.plan == nil {
		return nil
	}
	var out map[string]bool
	for _, it := range k.plan.Items {
		if it.Kind == omnpkg.ElementTypeAgent {
			if out == nil {
				out = map[string]bool{}
			}
			out[it.Ref] = true
		}
	}
	return out
}

// joinsDestination reports that the agent kind planned a phase-40 join of
// the destination workspace: a replaced or merged agent no bundle workspace
// names (CA ruling 161 QA).
func (k *packageKinds) joinsDestination() bool {
	if k == nil || k.plan == nil {
		return false
	}
	for _, it := range k.plan.Items {
		if it.Kind == omnpkg.ElementTypeAgent && it.Phase == omnpkg.PhaseAgentsJoined {
			return true
		}
	}
	return false
}

// setDestination gives the agent kind the import's destination workspace,
// the value the journal records as workspace_id (CA ruling 159 Q2): a
// replaced or merged agent no bundle workspace names joins it in phase 40
// (CA ruling 161 QA). "" in a replan, which writes nothing.
func (k *packageKinds) setDestination(workspaceID string) {
	if k == nil || k.host == nil {
		return
	}
	k.host.Run().DestinationWorkspaceID = workspaceID
}

// lastChainRevision is the import loop's last link of workspaceID's
// revision chain (CA ruling 164): ok is false when the import writes no
// bundle workspace onto workspaceID (no chain: the join compares nothing),
// and also for a bundle of agents only or before the loop starts.
func (k *packageKinds) lastChainRevision(workspaceID string) (rev string, ok bool) {
	if k == nil || k.loop == nil {
		return "", false
	}
	return k.loop.LastChainRevision(workspaceID)
}

// recordChainRevision hands the loop the next link of workspaceID's chain,
// the combined revision a chained join returned; phase 60 then compares
// with it. Nothing is recorded without a loop or without a revision.
func (k *packageKinds) recordChainRevision(workspaceID, rev string) {
	if k == nil || k.loop == nil || rev == "" {
		return
	}
	k.loop.RecordChainRevision(workspaceID, rev)
}

// empty reports a bundle whose only elements are agents (J6: everything runs
// as B2 does, and the journal stays the B2 journal).
func (k *packageKinds) empty() bool { return k == nil || len(k.plan.Items) == 0 }

// start makes the loop over the planned items; checkpoint persists the
// journal with the loop's current items (W2). Every agent's new ID is a
// target, so an owned item gets its OwnerTarget before Write (B6 R4).
func (k *packageKinds) start(src omnpkg.PayloadSource, agents map[string]string, checkpoint func() error) {
	k.loop = omnpkg.NewImportLoop(k.host, packageImportKinds(), src, k.plan.Items, func([]omnpkg.JournalItem) error { return checkpoint() })
	for ref, id := range agents {
		k.loop.SetTarget(ref, id)
	}
	k.host.checkpoint = checkpoint
	// CA ruling 164 condition 2: the agent kind's phase-40 join into the
	// destination goes on the same chain (rest_packages_host_agents.go).
	k.host.chain = k
}

// items is the journal's item list (nil when the bundle has agents only).
func (k *packageKinds) items() []omnpkg.JournalItem {
	if k.empty() || k.loop == nil {
		return nil
	}
	return k.loop.Items()
}

// runPhase runs the kinds' part of phase; nothing for an agents-only bundle.
func (k *packageKinds) runPhase(ctx context.Context, phase int) error {
	if k.empty() {
		return nil
	}
	return k.loop.RunPhase(ctx, phase)
}

// afterCommit runs the kinds' AfterCommit (warnings and their causes; none
// for an agents-only bundle).
func (k *packageKinds) afterCommit(ctx context.Context) ([]omnpkg.Warning, []error) {
	if k.empty() || k.loop == nil {
		return nil, nil
	}
	return k.loop.AfterCommit(ctx)
}

// baseline records the owners' footprint parts after AfterCommit, before
// the answer (U2g); an error leaves that owner without a baseline, which
// person undo keeps.
func (k *packageKinds) baseline(ctx context.Context) []error {
	if k.empty() || k.loop == nil {
		return nil
	}
	return k.loop.TakeBaseline(ctx)
}

// results is the result rows of the kinds' items, in preview order (CA
// ruling 67), with the warnings and causes of the reporters.
func (k *packageKinds) results(ctx context.Context) ([]omnpkg.ItemRow, []omnpkg.Warning, []error) {
	if k.empty() || k.loop == nil {
		return nil, nil, nil
	}
	return k.loop.Results(ctx, k.plan.Rows)
}

// wrote reports that a kind started a side effect (J1 no longer applies).
func (k *packageKinds) wrote() bool { return !k.empty() && k.loop != nil && k.loop.Wrote() }

// undo undoes the kind items of the selected phases, newest first (J2),
// continuing past failures: an *omnpkg.ItemUndoError per failed item, a plain
// error per failed journal write after an undone item.
func (k *packageKinds) undo(ctx context.Context, sel func(phase int) bool) []error {
	if k.empty() || k.loop == nil {
		return nil
	}
	return k.loop.Undo(ctx, sel)
}

// unverified is every unverified_addition entry the undo listed (CA rulings
// 78, 123); nil without kind items.
func (k *packageKinds) unverified() []string {
	if k.empty() || k.loop == nil {
		return nil
	}
	return k.loop.UnverifiedAdditions()
}

// joinTarget is the workspace agent sourceID joins in phase 40: the kind
// plans' join target (a workspace of the bundle), otherwise def.
func (k *packageKinds) joinTarget(sourceID, def string) string {
	if k == nil {
		return def
	}
	if ws, ok := k.plan.JoinTargets[packageAgentRef(sourceID)]; ok && ws != "" {
		return ws
	}
	return def
}

// packageTargetChoicesMax is the most target_choices one wire row carries
// (spec-b8 D8-1, "target_choices (at most 20)").
const packageTargetChoicesMax = 20

// packageItemRowWire is the generated row of an omnpkg row (contract
// PackageItemRow); optional fields are set only when they carry a value.
func packageItemRowWire(r omnpkg.ItemRow) gen.PackageItemRow {
	out := gen.PackageItemRow{Ref: r.Ref, Kind: r.Kind, KindLabel: r.KindLabel, SourceId: r.SourceID, Name: r.Name,
		Action: gen.PackageItemRowAction(r.Action)}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	strs := func(s []string) *[]string {
		if len(s) == 0 {
			return nil
		}
		c := append([]string(nil), s...)
		return &c
	}
	if r.AgentKind != "" {
		ak := gen.PackageItemRowAgentKind(r.AgentKind)
		out.AgentKind = &ak
	}
	if r.OpenTarget != "" {
		ot := gen.PackageItemRowOpenTarget(r.OpenTarget)
		out.OpenTarget = &ot
	}
	out.Owner, out.ProposedName, out.FinalName = str(r.Owner), str(r.ProposedName), str(r.FinalName)
	out.NewId, out.WorkspaceId, out.TargetId, out.TargetName = str(r.NewID), str(r.WorkspaceID), str(r.TargetID), str(r.TargetName)
	out.ExcludeEffect = str(r.ExcludeEffect)
	out.Details, out.RequiredBy, out.Requires, out.SecretNames = strs(r.Details), strs(r.RequiredBy), strs(r.Requires), strs(r.SecretNames)
	// CA rulings 66 and 107: both copied exactly (the producer caps the
	// list at 50); no list means no disclosure, so both are omitted.
	if out.Overwrites = strs(r.Overwrites); out.Overwrites != nil {
		n := r.OverwriteCount
		out.OverwriteCount = &n
	}
	if r.Renamed {
		v := true
		out.Renamed = &v
	}
	if r.AddressCheck {
		v := true
		out.AddressCheck = &v
	}
	if r.Bytes != 0 {
		v := r.Bytes
		out.Bytes = &v
	}
	if r.FileCount != 0 {
		v := r.FileCount
		out.FileCount = &v
	}
	if len(r.Counts) > 0 {
		c := make(map[string]int, len(r.Counts))
		for key, n := range r.Counts {
			c[key] = n
		}
		out.Counts = &c
	}
	if len(r.Files) > 0 {
		files := make([]struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		}, len(r.Files))
		for i, f := range r.Files {
			files[i].Path, files[i].Size = f.Path, f.Size
		}
		out.Files = &files
	}
	if len(r.TargetChoices) > 0 {
		// D8-1 (spec-b8 B8-S-37, CA ruling 162): a row lists at most
		// packageTargetChoicesMax choices, the first ones in the kind's
		// order. The plan keeps every candidate, so a target picked beyond
		// the shown ones stays valid.
		shown := r.TargetChoices[:min(len(r.TargetChoices), packageTargetChoicesMax)]
		choices := make([]struct {
			Id   string `json:"id"`
			Name string `json:"name"`
		}, len(shown))
		for i, c := range shown {
			choices[i].Id, choices[i].Name = c.ID, c.Name
		}
		out.TargetChoices = &choices
	}
	return out
}
