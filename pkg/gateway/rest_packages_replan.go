// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_replan.go: POST /api/v1/packages/import/{staging_id}/preview
// (replanPackageImport; epic #1094 landing 1, B8R-01, B8R-03, B8R-03a, D8-3
// to D8-5, CA rulings 146 and 147) and the plan digest the apply compares
// (B8R-03, D8-4). The replan plans the staged bundle in a mode with the
// person's decisions exactly as the apply will plan it and returns every row
// with its action and target fields and the plan_digest. It writes nothing
// and writes no audit entry (B8-S-33). Any signed-in person may replan a
// staged import (CA ruling 146): the route has the import routes' auth.

package gateway

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const packageReplanSuffix = "/preview"

// packageDecisionActionMsg answers a decision whose action is not one of the
// contract's words (PackageImportDecision.action).
const packageDecisionActionMsg = `every decision needs a ref and an action of "add", "replace" or "merge"`

// packageReasonNotACandidate is details.reason of target_not_allowed for a
// target_id that is not a candidate of its row (D8-3; the kinds raise it
// with the same word).
const packageReasonNotACandidate = "not_a_candidate"

// handlePackageImportReplan is POST …/import/{staging_id}/preview, run as
// the replan long operation (LJ-37 table). The decisions check runs before
// planning (CA ruling 147); the per-row rules are the kinds' (and the agent
// rows', packageAgentDecisions) during planning. 404 staging_not_found for an
// unknown, expired or used staging; 409 staging_busy while it is received,
// applied or kept for clean-up.
func (a *restAPI) handlePackageImportReplan(w http.ResponseWriter, r *http.Request) {
	stagingID, ok := packageImportSubStagingID(r.URL.Path, packageReplanSuffix)
	if !ok {
		writePackageError(w, packageErr(omnpkg.CodeStagingNotFound), nil)
		return
	}
	var req gen.PackageImportPlanRequest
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
	reg := a.packageRegistry()
	// The registry's own clean-up first (as at upload), so an expired
	// staging is gone and answers staging_not_found like at apply.
	reg.Sweep()
	if err := packageReplanReady(reg, stagingID); err != nil {
		writePackageErr(w, "replan", err)
		return
	}
	run := &packageApplyRun{a: a, stagingID: stagingID, actor: a.packageActor(r), mode: string(req.Mode),
		ctx: r.Context(), replan: true}
	defer run.close()
	if err := run.prepare(nil, decisions); err != nil {
		// A staging applied, cancelled or expired while it was read answers
		// as such, not as the read error it caused.
		if serr := packageReplanReady(reg, stagingID); serr != nil {
			err = serr
		}
		writePackageErr(w, "replan", err)
		return
	}
	prev, err := run.replanPreview()
	if err != nil {
		writePackageErr(w, "replan", err)
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

// packageReplanReady answers whether staging id can be replanned: ready
// (nil), being received, applied or kept for clean-up (staging_busy), or
// anything else (staging_not_found).
func packageReplanReady(reg *omnpkg.StagingRegistry, id string) error {
	state, err := reg.State(id)
	if err != nil {
		return err
	}
	switch state {
	case omnpkg.StagingReady:
		return nil
	case omnpkg.StagingReceiving, omnpkg.StagingApplying, omnpkg.StagingNeedsCleanup:
		return packageErr(omnpkg.CodeStagingBusy)
	default:
		return packageErr(omnpkg.CodeStagingNotFound)
	}
}

// packageDecisions copies the wire decisions into omnpkg's (CA ruling 147
// Q2). ok is false when an action is not one of the contract's words.
func packageDecisions(wire *[]gen.PackageImportDecision) ([]omnpkg.Decision, bool) {
	if wire == nil {
		return nil, true
	}
	out := make([]omnpkg.Decision, 0, len(*wire))
	for _, d := range *wire {
		if !d.Action.Valid() {
			return nil, false
		}
		dec := omnpkg.Decision{Ref: d.Ref, Action: string(d.Action)}
		if d.TargetId != nil {
			dec.TargetID = *d.TargetId
		}
		out = append(out, dec)
	}
	return out, true
}

// packageAgentDecisions applies the per-row candidate rules of CA ruling 147
// Q3 to the agent rows of decided (the result of omnpkg.CheckDecisions). An
// agent row has no Replace or Merge candidate in this build: agent matching
// is not wired yet (B8R-08b, work package WP-4b). So, as for any row with
// zero candidates, a replace or merge without target_id becomes add, and a
// target_id is refused 422 target_not_allowed not_a_candidate. Rows of
// other kinds are left to the kinds.
func packageAgentDecisions(els []omnpkg.ManifestElement, decided map[string]omnpkg.Decision) (map[string]omnpkg.Decision, error) {
	for _, el := range els {
		ref := packageAgentRef(el.SourceID)
		d, ok := decided[ref]
		if !ok || d.Action == omnpkg.ItemActionAdd {
			continue
		}
		if d.TargetID != "" {
			return nil, packageErr(omnpkg.CodeTargetNotAllowed, "ref", ref, "target_id", d.TargetID,
				"reason", packageReasonNotACandidate)
		}
		decided[ref] = omnpkg.Decision{Ref: ref, Action: omnpkg.ItemActionAdd}
	}
	return decided, nil
}

// planRows are the plan's rows in the preview order (PackageImportPreview
// items): the agents in manifest order, then the kinds' rows, owned rows
// right after their owner.
func (p *packageApplyRun) planRows() []omnpkg.ItemRow {
	rows := make([]omnpkg.ItemRow, 0, len(p.agents))
	for _, g := range p.agents {
		rows = append(rows, packageAgentRow(g.el, g.plan, "", ""))
	}
	if p.kinds != nil && p.kinds.plan != nil {
		rows = append(rows, p.kinds.plan.Rows...)
	}
	return packageResultOrder(rows)
}

// planDigest is the plan_digest of this run's plan (D8-5, CA rulings 145
// item 1 and 147 Q4): one row per element the apply acts on (an agent or a
// kind row whose action is add, replace or merge; owned parts included),
// add rows with empty target_id and target_revision, and for a replace or
// merge row the target and the previewed TargetRevision (the first expected
// revision of an entity written in several phases: its earliest phase's
// item).
func (p *packageApplyRun) planDigest() string {
	rows := make([]omnpkg.PlanDigestRow, 0, len(p.agents))
	for _, g := range p.agents {
		rows = append(rows, omnpkg.PlanDigestRow{Ref: packageAgentRef(g.sourceID), Action: omnpkg.ItemActionAdd,
			ProposedName: g.plan.Name})
	}
	if p.kinds != nil && p.kinds.plan != nil {
		revision := map[string]string{}
		phase := map[string]int{}
		for _, it := range p.kinds.plan.Items {
			if at, seen := phase[it.Ref]; !seen || it.Phase < at {
				phase[it.Ref], revision[it.Ref] = it.Phase, it.TargetRevision
			}
		}
		listed := map[string]bool{}
		for _, r := range p.kinds.plan.Rows {
			if listed[r.Ref] || !packageDigestAction(r.Action) {
				continue
			}
			listed[r.Ref] = true
			row := omnpkg.PlanDigestRow{Ref: r.Ref, Action: r.Action, ProposedName: r.ProposedName}
			if r.Action != omnpkg.ItemActionAdd {
				row.TargetID, row.TargetRevision = r.TargetID, revision[r.Ref]
			}
			rows = append(rows, row)
		}
	}
	return omnpkg.PlanDigest(p.packageSHA, p.mode, rows)
}

// packageDigestAction reports a row action the apply acts on.
func packageDigestAction(action string) bool {
	switch action {
	case omnpkg.ItemActionAdd, omnpkg.ItemActionReplace, omnpkg.ItemActionMerge:
		return true
	}
	return false
}

// needsPlanDigest is the contract's apply rule ("Required by the server for
// replace and merge (400 plan_digest_required when absent); checked when sent
// with new") and D8-4's consent per row: a resolved row, one the person can
// decide (no owner), that is replace or merge also needs it. An owned part
// follows its owner and is not resolved on its own: an owned work-files row
// merges into an existing owner workspace even in mode new
// (omnpkg planWorkItem), and counting it would refuse plain mode-new
// imports (open CA question on D8-4).
func (p *packageApplyRun) needsPlanDigest() bool {
	if p.mode != string(gen.PackageImportApplyRequestModeNew) {
		return true
	}
	for _, r := range p.planRows() {
		if r.Owner == "" && (r.Action == omnpkg.ItemActionReplace || r.Action == omnpkg.ItemActionMerge) {
			return true
		}
	}
	return false
}

// packageDecisionElements gives omnpkg.CheckDecisions every manifest element
// with its row Ref: an element written without a Ref (an agent element) gets
// type + ":" + source_id, the rule the kinds use for their rows
// (omnpkg readWorkspaceBundle, packageAgentRef).
func packageDecisionElements(els []omnpkg.ManifestElement) []omnpkg.ManifestElement {
	out := make([]omnpkg.ManifestElement, len(els))
	copy(out, els)
	for i := range out {
		if out[i].Ref == "" {
			out[i].Ref = out[i].Type + ":" + out[i].SourceID
		}
	}
	return out
}

// checkPlanDigest compares the plan_digest an apply sent with the plan
// prepare just made, before the first write (B8R-03, D8-4, D8-5): absent
// where needed → 400 plan_digest_required; sent and different (in any
// mode) → 409 plan_digest_mismatch. An empty string counts as absent.
func (p *packageApplyRun) checkPlanDigest(sent *string) error {
	if sent == nil || *sent == "" {
		if p.needsPlanDigest() {
			return packageErr(omnpkg.CodePlanDigestRequired)
		}
		return nil
	}
	if *sent != p.planDigest() {
		return packageErr(omnpkg.CodePlanDigestMismatch)
	}
	return nil
}

// replanPreview is the answer of a replan (PackageImportPreview): the
// upload preview's fields for the same agents, plus the mode, every row with
// its action and target fields (items), whether a destination workspace is
// needed and the plan_digest.
func (p *packageApplyRun) replanPreview() (*gen.PackageImportPreview, error) {
	els := make([]omnpkg.ManifestElement, 0, len(p.agents))
	plans := make([]*packageAgentPlan, 0, len(p.agents))
	needsWorkspace := false
	for _, g := range p.agents {
		els, plans = append(els, g.el), append(plans, g.plan)
		if g.workspaceID == "" {
			needsWorkspace = true // no bundled workspace takes it in
		}
	}
	prev, err := buildPackagePreview(p.manifest, p.stagingID, els, plans, nil)
	if err != nil {
		return nil, err
	}
	// The staging expires StagingReadyTTL after it became ready. The
	// registry does not expose that time; the staged package was written
	// before the upload became ready, so its time plus the TTL is never
	// later than the real expiry.
	info, err := os.Stat(filepath.Join(p.stagingDir, packageFileInStaging))
	if err != nil {
		return nil, fmt.Errorf("read the staged package's time: %w", err)
	}
	prev.ExpiresAt = info.ModTime().Add(omnpkg.StagingReadyTTL).UTC()
	mode := gen.PackageImportPreviewMode(p.mode)
	prev.Mode = &mode
	rows := p.planRows()
	items := make([]gen.PackageItemRow, 0, len(rows))
	for _, r := range rows {
		items = append(items, packageItemRowWire(r))
	}
	prev.Items = &items
	prev.NeedsTargetWorkspace = &needsWorkspace
	digest := p.planDigest()
	prev.PlanDigest = &digest
	return prev, nil
}
