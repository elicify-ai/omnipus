// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_import.go: POST /api/v1/packages/import, the provisional
// preview (epic #1094 S1a T-5; spec revision 7 FR-006, FR-008, FR-020–FR-023,
// FR-033, FR-040, FR-044), plus the package-to-create-input mapping the
// upload dry run and the apply share (FR-034).

package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentmutation"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// packageFileInStaging is the uploaded package's file name inside its staging
// folder (omnpkg.StageUpload writes it; apply hashes it for the audit entry).
const packageFileInStaging = omnpkg.StagedPackageName

// handlePackageImport is POST /api/v1/packages/import (FR-020, FR-021). The
// whole body is copied into the reserved staging folder first, then decoded
// and checked; nothing outside the staging folder and the audit log changes
// (FR-023).
func (a *restAPI) handlePackageImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	actor := a.packageActor(r)
	reg := a.packageRegistry()
	unfinished := reg.Sweep()
	stagingID, err := reg.Reserve()
	if err != nil {
		a.refuseUpload(w, actor, "", err)
		return
	}
	prev, err := a.stageUpload(r, stagingID, unfinished)
	if err != nil {
		if relErr := reg.Release(stagingID); relErr != nil {
			slog.Warn("packages: release refused upload's staging", "staging_id", stagingID, "error", relErr)
		}
		// The staging root itself goes when it is empty (a refused upload keeps
		// no staging folder). os.Remove refuses a non-empty folder.
		_ = os.Remove(a.packageStagingBase())
		a.refuseUpload(w, actor, stagingID, err)
		return
	}
	writeJSON(w, http.StatusCreated, prev)
}

// refuseUpload writes the refusal and its audit entry. An audit failure goes
// to the gateway log and never changes the refusal (FR-040).
func (a *restAPI) refuseUpload(w http.ResponseWriter, actor, stagingID string, err error) {
	var pe *omnpkg.PackageError
	if errors.As(err, &pe) {
		if auditErr := a.packageAudit("upload", actor, "", map[string]string{
			"outcome": "refused", "code": pe.Code, "staging_id": stagingID,
		}); auditErr != nil {
			slog.Error("packages: audit of an upload refusal failed", "code", pe.Code, "error", auditErr)
		}
	}
	writePackageErr(w, "upload", err)
}

// stageUpload stages the body (omnpkg.StageUpload: cap and disk reservation
// before the first byte, copy, the package-operation slot, extraction and
// every format check; large files LJ-13, DLJ-6), runs the element checks
// and the create-rule dry run, marks the staging ready and builds the
// preview.
func (a *restAPI) stageUpload(r *http.Request, stagingID string, unfinished []omnpkg.UnfinishedImport) (*gen.PackageImportPreview, error) {
	reg := a.packageRegistry()
	dir, err := reg.Dir(stagingID)
	if err != nil {
		return nil, err
	}
	if _, err = omnpkg.StageUpload(r.Context(), r.Body, dir,
		omnpkg.StageOptions{ContentLength: r.ContentLength, Ledger: a.packageLedger()}); err != nil {
		return nil, err
	}
	m, els, payload, err := readStagedPackage(filepath.Join(dir, packageFileInStaging))
	if err != nil {
		return nil, err
	}
	if len(els) == 0 {
		return a.stageUploadWithoutAgents(r, stagingID, unfinished)
	}
	renames, kindWarnings, err := a.uploadPreviewRenames(r, dir, m)
	if err != nil {
		return nil, err
	}
	// This first preview shows Add as new without planning the other kinds, so
	// what that mode leaves out of built-in agents' memories is named here,
	// with the check and the words of the plan that follows.
	host := a.newPackageHost(a.packageActor(r), nil)
	kindWarnings = append(kindWarnings, warningsFromEngine(omnpkg.BuiltInMemoryNewWarnings(host, m))...)
	plans, err := a.planPackageAgents(els, payload, true, renames)
	if err != nil {
		return nil, err
	}
	if err := reg.MarkReady(stagingID); err != nil {
		return nil, err
	}
	snaps := make(map[string]packagePreviewSnapshot, len(plans))
	for i, plan := range plans {
		snaps[els[i].SourceID] = previewSnapshotOf(plan)
	}
	a.rememberPreview(stagingID, snaps)
	return buildPackagePreview(m, stagingID, els, plans, kindWarnings, unfinished)
}

// stageUploadWithoutAgents is the preview of a staged bundle with zero agents
// and items of other kinds (base spec I36, DBASE-3, CA ruling 230 option A).
// The agents-only will_add list would be empty, so the preview is the mode
// New replan of the bundle: every item row, needs_target_workspace and the
// plan_digest, planned exactly as the apply in mode New plans it. It writes
// nothing (the replan plans as a preview), then marks the staging ready.
func (a *restAPI) stageUploadWithoutAgents(r *http.Request, stagingID string, unfinished []omnpkg.UnfinishedImport) (*gen.PackageImportPreview, error) {
	run := &packageApplyRun{a: a, stagingID: stagingID, actor: a.packageActor(r),
		mode: string(gen.PackageImportApplyRequestModeNew), ctx: r.Context(), replan: true}
	defer run.close()
	if err := run.prepare(nil, nil); err != nil {
		return nil, err
	}
	prev, err := run.replanPreview(unfinished)
	if err != nil {
		return nil, err
	}
	if err := a.packageRegistry().MarkReady(stagingID); err != nil {
		return nil, err
	}
	a.rememberPreview(stagingID, map[string]packagePreviewSnapshot{})
	return prev, nil
}

// uploadPreviewRenames is the skill part of the base S7 rename map the
// upload preview maps its agents with: the skill kind planned as a preview
// (nothing written, no agent IDs, no mode, so every skill row adds), as the
// apply in mode new plans it. An agent then names a bundled skill by the slug
// the import allocates for it, never the person's own skill of the same name
// (spec-b3 B3S-16, CA ruling 179 item 3). Only the skill kind runs: for every
// other kind the upload stays the check and agent dry run it was (their rows
// come with the replan). A bundle with no skill element plans nothing. The
// skill kind's plan warnings (skill_renamed, B3T-08, CA ruling 187) are
// returned for the preview.
func (a *restAPI) uploadPreviewRenames(r *http.Request, dir string, m *omnpkg.Manifest) (omnpkg.ImportRenames, []packageWarning, error) {
	var kinds []omnpkg.ItemKind
	for _, k := range packageImportKinds() {
		if k.Info().Type == omnpkg.ElementTypeSkill {
			kinds = append(kinds, k)
		}
	}
	hasSkill := false
	for _, el := range m.Elements {
		hasSkill = hasSkill || el.Type == omnpkg.ElementTypeSkill
	}
	if len(kinds) == 0 || !hasSkill {
		return omnpkg.ImportRenames{}, nil, nil
	}
	_, src, err := openStagedPayload(dir)
	if err != nil {
		return omnpkg.ImportRenames{}, nil, err
	}
	k, err := a.planKindsOf(r.Context(), kinds, a.packageActor(r), omnpkg.RunOpPreview, "", "", nil, nil, m, src, true)
	if cerr := src.Close(); cerr != nil {
		err = errors.Join(err, fmt.Errorf("close staged payload: %w", cerr))
	}
	if err != nil {
		return omnpkg.ImportRenames{}, nil, err
	}
	return omnpkg.ImportRenames{Skills: k.plan.Renames.Skills}, k.planWarnings(), nil
}

// planPackageAgents plans every agent element of a bundle in manifest order
// (B2A-11): each name is allocated against the live names and the names
// already given to the earlier agents of the same bundle (B1's suffix rule).
// The first refusal is returned and nothing is written. renames is the
// merged rename map of the bundle's other kinds (base S7), applied to
// every agent record; ImportRenames{} when there is none.
func (a *restAPI) planPackageAgents(els []omnpkg.ManifestElement, payload map[string][]byte, preview bool, renames omnpkg.ImportRenames) ([]*packageAgentPlan, error) {
	taken := a.liveAgentNames()
	plans := make([]*packageAgentPlan, 0, len(els))
	for _, el := range els {
		plan, err := a.planPackageAgent(el, payload, taken, preview, renames)
		if err != nil {
			return nil, err
		}
		taken = append(taken, plan.Name)
		plans = append(plans, plan)
	}
	return plans, nil
}

// readStagedPackage reads a staged package (path is its package.omnpkg; the
// upload unpacked and checked it, large files DLJ-6, A5): the manifest, the
// element checks (omnpkg.ValidateElements) over the agent files read through
// the checked DiskPayloadSource, and the agent elements in manifest order (0
// to 50, slice B2), selected by type (FR-006: an unknown element may come
// first). Zero agents is legal when the bundle carries items of other kinds
// (base spec I36, DBASE-3; the format checks refuse a bundle with no
// supported element as no_supported_element). Files of other elements stay
// in the staging folder.
func readStagedPackage(path string) (*omnpkg.Manifest, []omnpkg.ManifestElement, map[string][]byte, error) {
	m, src, err := openStagedPayload(filepath.Dir(path))
	if err != nil {
		return nil, nil, nil, err
	}
	defer src.Close()
	payload, err := stagedAgentFiles(m, src)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := omnpkg.ValidateElements(m, payload); err != nil {
		return nil, nil, nil, err
	}
	return m, omnpkg.AgentElements(m), payload, nil
}

// readStagedPackageAll reads a staged package like readStagedPackage (the
// same manifest read, agent file reads and element checks) for the kinds
// loop: every element in manifest order, of every kind, with no agent-count
// check, the agent files, and the open checked payload source. The caller
// closes src when err is nil; on an error src is nil and already closed.
// The agent elements are omnpkg.AgentElements(m).
func readStagedPackageAll(path string) (*omnpkg.Manifest, []omnpkg.ManifestElement, map[string][]byte, *omnpkg.DiskPayloadSource, error) {
	m, src, err := openStagedPayload(filepath.Dir(path))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	payload, err := stagedAgentFiles(m, src)
	if err == nil {
		err = omnpkg.ValidateElements(m, payload)
	}
	if err != nil {
		if cerr := src.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close staged payload: %w", cerr))
		}
		return nil, nil, nil, nil, err
	}
	return m, m.Elements, payload, src, nil
}

// packageAgentPlan is one package agent mapped and built by the shared create
// rules, not yet persisted.
type packageAgentPlan struct {
	Name     string // the final (possibly suffixed) name
	Create   agentCreatePlan
	AgentMD  string
	Warnings []packageWarning
	// TargetChoices and NotTargetNotes are the row facts of an added agent
	// in mode Replace or Merge (CA ruling 159 Q5, B8R-08b): the candidates
	// when there are several, and why each same-name agent is not a target.
	TargetChoices  []omnpkg.ItemTargetChoice
	NotTargetNotes []string
}

// planPackageAgent maps the element's record for this install (FR-033) and
// builds it with the shared create function (FR-034), naming it against
// existing (FR-032). It writes nothing. Every create-rule refusal is 422
// element_not_creatable naming the field. At preview, exhausted name suffixes
// are not a refusal (the error table places 409 name_suffix_exhausted at
// apply): the preview proposes the source name and apply decides. The
// record is mapped with renames (base S7).
func (a *restAPI) planPackageAgent(el omnpkg.ManifestElement, payload map[string][]byte, existing []string, preview bool, renames omnpkg.ImportRenames) (*packageAgentPlan, error) {
	// Only the files the agent element itself declares are read: a file
	// another (skipped) element owns can never become this agent's record,
	// prompt or instructions (FR-006).
	payload = elementPayload(el, payload)
	raw := payload[packageAgentPath(el.SourceID, omnpkg.AgentRecordName)]
	// Sign-off C-2: the REST raw-body effort rule on the record bytes, so a
	// JSON null or an over-long value is refused, not silently dropped. Every
	// letter-case spelling is checked, as the typed decode reads any (#1952).
	if msg, field := effortRecordRefusal(raw); msg != "" {
		return nil, notCreatable(field, msg)
	}
	if err := refuseExternalUnsupportedFields(raw, el.SourceID); err != nil {
		return nil, err
	}
	// Landing 1 base S7: the merged rename map of every kind's plan; empty
	// until the kinds' plans run (base logic), which gives B2's result.
	mapped, err := omnpkg.MapAgentForImport(raw, el.SourceID, packageImportTarget{a: a}, renames)
	if err != nil {
		return nil, err
	}
	var rec config.AgentConfig
	if err = json.Unmarshal(mapped.Record, &rec); err != nil {
		return nil, packageErr(omnpkg.CodeInvalidElement, "element", el.SourceID, "reason", "agent.json has a field of the wrong type")
	}
	// The same rule on the record create will store (#1952): the mapping
	// works on the typed interpretation, so this repeats the verdict above;
	// it stays so that no mapping change can hand create an unchecked record.
	if err = refuseExternalUnsupported(rec); err != nil {
		return nil, err
	}
	name, err := omnpkg.ResolveImportName(rec.Name, existing)
	if preview && omnpkg.CodeOf(err) == omnpkg.CodeNameSuffixExhausted {
		name, err = strings.TrimSpace(rec.Name), nil
	}
	if err != nil {
		return nil, err
	}
	// An external worker has no native prompt (ValidateElements refuses a
	// SOUL.md in its element), so the blank-prompt rule is native-only.
	soul := string(payload[packageAgentPath(el.SourceID, omnpkg.AgentSoulName)])
	if !rec.IsExternalCLIWorker() && strings.TrimSpace(soul) == "" {
		return nil, &omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable, Field: "soul",
			Detail: map[string]string{"reason": "the prompt is empty"}}
	}
	in := packageCreateInput(&rec, name, soul)
	in.ImportSkills = importSkillSlugs(renames)
	built, refusal := a.buildAgentCreate(in)
	if refusal != nil {
		return nil, notCreatable(refusal.Field, refusal.Msg)
	}
	if err := applyImportToolFields(&built, rec.Voice, rec.MemoryEnabled, rec.ContextWindowOverride); err != nil {
		field := ""
		var fe *agentmutation.FieldError
		if errors.As(err, &fe) && len(fe.Fields) > 0 {
			field = fe.Fields[0]
		}
		return nil, notCreatable(field, err.Error())
	}
	return &packageAgentPlan{
		Name:     name,
		Create:   built,
		AgentMD:  string(payload[packageAgentPath(el.SourceID, omnpkg.AgentInstructionsNm)]),
		Warnings: warningsFromEngine(mapped.Warnings),
	}, nil
}

// importSkillSlugs are the final slugs of the bundle's own skills (the
// values of the base S7 rename map: an added skill's allocated slug, a
// replaced or merged skill's target). The import's skill phase installs them
// before its agents are created (execute: phase 10, then createPending), so
// the create's skill check accepts them (spec-b3 B3S-16, CA ruling 179
// item 3). nil when the bundle has no skills.
func importSkillSlugs(renames omnpkg.ImportRenames) map[string]bool {
	if len(renames.Skills) == 0 {
		return nil
	}
	out := make(map[string]bool, len(renames.Skills))
	for _, final := range renames.Skills {
		if final != "" {
			out[final] = true
		}
	}
	return out
}

// elementPayload is the view of payload restricted to the files el declares.
func elementPayload(el omnpkg.ManifestElement, payload map[string][]byte) map[string][]byte {
	owned := make(map[string][]byte, len(el.Files))
	for _, f := range el.Files {
		if body, ok := payload[f]; ok {
			owned[f] = body
		}
	}
	return owned
}

// refuseExternalUnsupportedFields is FR-047 (amended): an external worker's
// record is checked with create_agent's runtime rule
// (agentmutation.ValidateFields) on the raw record, before mapping, so the
// verdict does not depend on which skills or connectors this install has.
// The fields are listed in a fixed order; the first refused one is named.
// tools.builtin.policies is not checked: the mapping replaces it with the
// target's worker seed. A native record passes unchecked.
//
// The kind and the fields are read with the same typed decode the created
// record goes through (config.AgentConfig, which accepts any letter case of
// a field name), so a spelling such as "Type" or "Kind" cannot make the
// check see a native record while the create sees an external one.
func refuseExternalUnsupportedFields(raw []byte, sourceID string) error {
	var rec config.AgentConfig
	if err := json.Unmarshal(raw, &rec); err != nil {
		return packageErr(omnpkg.CodeInvalidElement, "element", sourceID, "reason", "agent.json has a field of the wrong type")
	}
	return refuseExternalUnsupported(rec)
}

// refuseExternalUnsupported applies the FR-047 rule to one decoded record.
func refuseExternalUnsupported(rec config.AgentConfig) error {
	if !rec.IsExternalCLIWorker() {
		return nil
	}
	var supplied []string
	add := func(present bool, field string) {
		if present {
			supplied = append(supplied, field)
		}
	}
	add(len(rec.Skills) > 0, "skills")
	add(len(rec.FallbackModels) > 0, "fallback_models")
	add(rec.ModelParams != nil, "model_params")
	add(rec.ReasoningEffort != "", "reasoning_effort")
	add(rec.Tools != nil && len(rec.Tools.MCP.Servers) > 0, "mcp_servers")
	add(rec.Voice != "", "voice")
	add(rec.MemoryEnabled != nil, "memory_enabled")
	add(rec.ContextWindowOverride != nil, "context_window_override")
	if len(supplied) == 0 {
		return nil
	}
	err := agentmutation.ValidateFields(rec, supplied)
	if err == nil {
		return nil
	}
	field := ""
	var fe *agentmutation.FieldError
	if errors.As(err, &fe) && len(fe.Fields) > 0 {
		field = fe.Fields[0]
	}
	return notCreatable(field, err.Error())
}

func notCreatable(field, reason string) *omnpkg.PackageError {
	return &omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable, Field: field,
		Detail: map[string]string{"reason": reason}}
}

func packageAgentPath(sourceID, file string) string {
	return omnpkg.AgentsPrefix + sourceID + "/" + file
}

// packageCreateInput maps a mapped package record onto the shared create
// input (Field mapping, Import column). Voice, memory_enabled and
// context_window_override are applied afterwards (FR-047).
func packageCreateInput(rec *config.AgentConfig, name, soul string) agentCreateInput {
	in := agentCreateInput{WireType: string(gen.AgentTypeMain), Name: name, Soul: soul}
	switch {
	case rec.IsExternalCLIWorker():
		// Subagent (External): only the CLI travels. The mapping already
		// removed the program path, environment overrides and CLI arguments
		// (Field mapping executor rows), so the create sets none of them.
		in.WireType = string(gen.AgentTypeSubagent3p)
		in.Executor = &executorRequestInput{Cli: rec.Subagents.Executor.CLI}
	case rec.Type == config.AgentTypeWorker:
		in.WireType = string(gen.AgentTypeSubagent)
	}
	desc := rec.Description
	in.Description = &desc
	if rec.Model != nil && rec.Model.Primary != "" {
		primary, provider := rec.Model.Primary, rec.Model.Provider
		in.Model, in.Provider = &primary, &provider
	}
	if rec.Color != "" {
		c := gen.AgentColor(rec.Color)
		in.Color = &c
	}
	if rec.Figure != "" {
		f := gen.AgentFigure(rec.Figure)
		in.Figure = &f
	}
	if rec.Role != "" {
		r := gen.AgentRole(rec.Role)
		in.Role = &r
	}
	if len(rec.Skills) > 0 {
		skills := append([]string(nil), rec.Skills...)
		in.Skills = &skills
	}
	if len(rec.FallbackModels) > 0 {
		fbs := make([]gen.FallbackModel, 0, len(rec.FallbackModels))
		for _, fb := range rec.FallbackModels {
			entry := gen.FallbackModel{Model: fb.Model}
			if fb.Provider != "" {
				p := fb.Provider
				entry.Provider = &p
			}
			if fb.ReasoningEffort != "" {
				e := fb.ReasoningEffort
				entry.ReasoningEffort = &e
			}
			fbs = append(fbs, entry)
		}
		in.FallbackModels = &fbs
	}
	if rec.ReasoningEffort != "" {
		e := rec.ReasoningEffort
		in.ReasoningEffort = &e
	}
	if rec.ModelParams != nil {
		in.ModelParams = &agentModelParamsInput{Temperature: rec.ModelParams.Temperature, MaxTokens: rec.ModelParams.MaxTokens}
	}
	// An external worker gets the target's worker seed, as REST create and
	// create_agent give it: its packaged policies are never an input. This is
	// decided on the typed record, so no spelling or duplicate of the policy
	// keys can reach the create (architect ruling 4B, security finding F2).
	if !rec.IsExternalCLIWorker() && rec.Tools != nil && len(rec.Tools.Builtin.Policies) > 0 {
		policies := make(map[string]string, len(rec.Tools.Builtin.Policies))
		for k, v := range rec.Tools.Builtin.Policies {
			policies[k] = string(v)
		}
		in.ToolsCfg = &agentCreateToolsCfgInput{BuiltinPolicies: policies}
	}
	// Per-skill values of the skills the import keeps (Skills & Tools C-21
	// row: a package Skill ask or deny arrives here translated by the
	// mapping); a value for a skill not kept has no skill to apply to.
	if !rec.IsExternalCLIWorker() && rec.Tools != nil && rec.Tools.Skills != nil && len(rec.Skills) > 0 {
		kept := make(map[string]struct{}, len(rec.Skills))
		for _, slug := range rec.Skills {
			kept[config.NormalizeSkillKey(slug)] = struct{}{}
		}
		for k, v := range rec.Tools.Skills.Policies {
			key := config.NormalizeSkillKey(k)
			if _, ok := kept[key]; !ok {
				continue
			}
			if in.SkillPolicies == nil {
				in.SkillPolicies = map[string]config.ToolPolicy{}
			}
			in.SkillPolicies[key] = v
		}
	}
	if rec.MaxToolIterations > 0 {
		n := rec.MaxToolIterations
		in.MaxToolIterations = &n
	}
	return in
}

// liveAgentNames lists the names on the live roster (the name-clash set, D6).
func (a *restAPI) liveAgentNames() []string {
	list := a.agentLoop.GetConfig().Agents.List
	names := make([]string, 0, len(list))
	for _, ac := range list {
		names = append(names, ac.Name)
	}
	return names
}

// buildPackagePreview fills the generated preview (FR-021): one will_add row
// per agent in manifest order with its proposed name (B2A-11), the
// manifest's needs_secrets (source IDs) and every element of a type this
// install does not import as skipped (FR-006). The first warning says when
// something was left out as the file was made (LeftOutAtExportWarnings).
func buildPackagePreview(m *omnpkg.Manifest, stagingID string, els []omnpkg.ManifestElement, plans []*packageAgentPlan,
	kindWarnings []packageWarning, unfinished []omnpkg.UnfinishedImport,
) (*gen.PackageImportPreview, error) {
	prev := &gen.PackageImportPreview{StagingId: stagingID, ExpiresAt: packageNow().Add(omnpkg.StagingReadyTTL).UTC()}
	rawManifest, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	if err := json.Unmarshal(rawManifest, &prev.Manifest); err != nil {
		return nil, fmt.Errorf("decode manifest into the preview: %w", err)
	}
	if prev.Manifest.NeedsSecrets == nil {
		prev.Manifest.NeedsSecrets = resized(prev.Manifest.NeedsSecrets, 0)
	}
	prev.NeedsSecrets = resized(prev.NeedsSecrets, len(m.NeedsSecrets))
	for i, s := range m.NeedsSecrets {
		prev.NeedsSecrets[i].Name, prev.NeedsSecrets[i].UsedBy, prev.NeedsSecrets[i].Kind = s.Name, s.UsedBy, s.Kind
	}
	skipped := omnpkg.SkippedElements(m)
	prev.SkippedElements = resized(prev.SkippedElements, len(skipped))
	for i, sk := range skipped {
		prev.SkippedElements[i].Type, prev.SkippedElements[i].SourceId = sk.Type, sk.SourceID
		if sk.Name != "" {
			name := sk.Name
			prev.SkippedElements[i].Name = &name
		}
	}
	prev.WillAdd = resized(prev.WillAdd, len(els))
	warnings := appendWarningsOnce(warningsFromEngine(omnpkg.LeftOutAtExportWarnings(m)), kindWarnings...)
	for i, el := range els {
		prev.WillAdd[i].Type = omnpkg.ElementTypeAgent
		prev.WillAdd[i].SourceId = el.SourceID
		prev.WillAdd[i].SourceName = el.Name
		prev.WillAdd[i].ProposedName = plans[i].Name
		prev.WillAdd[i].Renamed = plans[i].Name != strings.TrimSpace(el.Name)
		warnings = appendWarningsOnce(warnings, plans[i].Warnings...)
	}
	for _, u := range unfinished {
		warnings = append(warnings, packageWarning{
			Code:    packageCodeUnfinishedImport,
			Message: "An earlier import did not finish; restart the gateway to finish its clean-up.",
			Items:   append(append([]string(nil), u.AgentIDs...), u.StagingID),
		})
	}
	prev.Warnings = resized(prev.Warnings, len(warnings))
	for i, wn := range warnings {
		prev.Warnings[i].Code, prev.Warnings[i].Message = wn.Code, wn.Message
		if wn.ElementSourceID != "" {
			id := wn.ElementSourceID
			prev.Warnings[i].ElementSourceId = &id
		}
		if len(wn.Items) > 0 {
			items := append([]string(nil), wn.Items...)
			prev.Warnings[i].Items = &items
		}
		if wn.Ref != "" {
			ref := wn.Ref
			prev.Warnings[i].Ref = &ref
		}
	}
	return prev, nil
}

// packageImportTarget is the engine's lookup edge into this install (D5).
type packageImportTarget struct{ a *restAPI }

func (t packageImportTarget) InstalledSkill(slug string) bool {
	_, ok := t.a.installedSkillIDs()[slug]
	return ok
}

func (t packageImportTarget) KnownTool(name string) bool {
	_, ok := buildKnownBuiltinToolNames()[name]
	return ok
}

func (t packageImportTarget) AlwaysAskTool(name string) bool { return tools.IsAlwaysAsk(name) }

func (t packageImportTarget) ProviderConfigured(name string) bool {
	return providerConfigured(t.a.agentLoop.GetConfig(), name)
}

func (t packageImportTarget) GlobalMaxToolIterations() int {
	return t.a.agentLoop.GetConfig().Agents.Defaults.EffectiveGlobalMaxToolIterations().Value
}

// SeedToolPolicies is the create seed for the record's stored type: the Main
// seed, restricted for a worker (the same seed buildToolConfig starts from).
func (t packageImportTarget) SeedToolPolicies(agentType string) map[string]string {
	seed := coreagent.NewCustomAgentToolsCfg()
	if config.AgentType(agentType) == config.AgentTypeWorker {
		coreagent.RestrictForWorkerTier(seed)
	}
	out := make(map[string]string, len(seed.Builtin.Policies))
	for k, v := range seed.Builtin.Policies {
		out[k] = string(v)
	}
	return out
}
