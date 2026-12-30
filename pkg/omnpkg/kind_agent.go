package omnpkg

// kind_agent.go — the agent kind, for Replace and Merge only (epic #1094 B8:
// spec D8-2, D8-3, B8R-08a to B8R-08d, B8R-12a; CA rulings 155 and 156).
// An added agent stays on the landed path (new_agent_ids, AgentBaselines):
// this kind plans no item for an add row. A replaced or merged agent is one
// journal item per phase: phase 20 writes the record (Replace) or the added
// assignments (Merge) after its before-image; phase 40 joins the workspace
// it would join as an added agent. Write is in kind_agent_write.go, Undo and
// the person-undo footprint in kind_agent_undo.go.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// AgentAccess is the agent store and the agent services a kind calls (CA
// rulings 155 Q3, 156). The store methods have the agentstore signatures and
// the gateway passes them straight through; AgentFootprint is the gateway's
// existing agent footprint (packageAgentParts), ToolPolicies the install's
// real two-layer resolver and its known tool names, MapAgent the import
// mapping (MapAgentForImport with the install as ImportTarget).
type AgentAccess interface {
	ReadRaw(id string) (agentstore.RawState, error)
	MutateStateWithAgentMD(id, expectedRevision string, mutate func(*config.AgentConfig) error, soul, agentMD *string) (agentstore.MutationResult, error)
	AddAssignments(id, expectedRevision string, skills map[string]string, mcp []string) (agentstore.MutationResult, error)
	RestoreExact(id, expectedRevision string, img agentstore.RawState, beforeWrite func(file string, live agentstore.RawState) error) (agentstore.MutationResult, error)
	AgentFootprint(id string) (UndoParts, error)
	ToolPolicies() (effective func(map[string]config.ToolPolicy, string) string, tools []string)
	MapAgent(raw []byte, sourceID string, renames ImportRenames) (*AgentPlan, error)
}

// OrderAgent is the agent kind's order: agents plan first (CA ruling 151
// Q7), so every later kind sees a replaced agent's existing ID as its target.
const OrderAgent = 0

const agentKindLabel = "Agents"

type agentKind struct{}

func init() { RegisterKind(agentKind{}) }

func (agentKind) Info() KindInfo {
	return KindInfo{
		Type: ElementTypeAgent, Schema: AgentSchemaVersion, Order: OrderAgent,
		WritePhase: PhaseAgentsPending, Phases: []int{PhaseAgentsPending, PhaseAgentsJoined},
		PublishPhase: PhaseAgentsJoined, LabelOne: "agent", LabelMany: agentKindLabel,
	}
}

// The export side of agents is the landed path (collectAgentFiles): the kind
// offers nothing, so registering it changes no catalog, closure or capture.

func (agentKind) Catalog(Host) ([]CatalogItem, error)                   { return nil, nil }
func (agentKind) Dependencies(Host, []ElementRef) ([]ElementRef, error) { return nil, nil }
func (agentKind) Owned(Host, ElementRef, []string) ([]ElementRef, error) {
	return nil, nil
}

func (agentKind) Collect(context.Context, Host, []ElementRef) (KindCapture, error) {
	return KindCapture{}, nil
}

// Check is the landed reader's (agent records are checked by the reader's
// own agent rules): nothing more here.
func (agentKind) Check(ManifestElement, *Manifest, PayloadSource) error { return nil }

// agentBundleFile is the package path of one file of bundle agent sourceID.
func agentBundleFile(sourceID, name string) string { return AgentsPrefix + sourceID + "/" + name }

// readAgentBundleRecord reads the bundle record of sourceID, at most the
// agent file cap.
func readAgentBundleRecord(payload PayloadSource, sourceID string) ([]byte, error) {
	return readCapped(payload, agentBundleFile(sourceID, AgentRecordName), MaxAgentFileBytes, true)
}

// agentRowKind is the agent kind word of a row (as the landed agent row).
func agentRowKind(a config.AgentConfig) string {
	switch {
	case a.IsExternalCLIWorker():
		return PlanKindExternalWorker
	case a.IsWorker():
		return PlanKindWorker
	}
	return PlanKindMain
}

// agentMatch is the zero/one/many rule of D8-2 and D8-3 for one agent.
type agentMatch struct {
	action  string
	target  string
	name    string
	choices []ItemTargetChoice
}

// matchAgent applies the per-row candidate rules (D8-3, CA ruling 147) to
// the targets matchAgentTargets found, as matchWorkspace does: mode new, an
// Add as new decision or no candidate adds; one candidate takes the mode's
// action; several need a decision naming one of them; a target_id that is
// not a candidate is refused, also with no candidates.
func matchAgent(run *RunContext, ref string, targets []config.AgentConfig) (agentMatch, error) {
	m := agentMatch{action: ItemActionAdd}
	cands := make([]ItemTargetChoice, 0, len(targets))
	for _, a := range targets {
		cands = append(cands, ItemTargetChoice{ID: a.ID, Name: a.Name})
	}
	if len(cands) > 1 {
		m.choices = cands
	}
	mode := run.Mode
	if mode != ItemActionReplace && mode != ItemActionMerge {
		return m, nil
	}
	d, decided := run.Decisions[ref]
	if decided && d.Action == ItemActionAdd {
		return m, nil
	}
	if decided && d.Action != "" && d.Action != mode {
		return m, newErr(CodeTargetNotAllowed, "ref", ref, "target_id", d.TargetID, "reason", "action_not_in_mode")
	}
	var pick *ItemTargetChoice
	switch {
	case decided && d.TargetID != "":
		for i := range cands {
			if cands[i].ID == d.TargetID {
				pick = &cands[i]
			}
		}
		if pick == nil {
			return m, newErr(CodeTargetNotAllowed, "ref", ref, "target_id", d.TargetID, "reason", "not_a_candidate")
		}
	case len(cands) == 0:
		return m, nil
	case len(cands) == 1:
		pick = &cands[0]
	default:
		return m, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonNoPick)
	}
	m.action, m.target, m.name = mode, pick.ID, pick.Name
	return m, nil
}

// agentNotTargetDetails is one row line per live agent with the bundle
// agent's name that is not a target, saying why (B8R-08b), in the order of
// live.
func agentNotTargetDetails(live []config.AgentConfig, notTarget map[string]string) []string {
	if len(notTarget) == 0 {
		return nil
	}
	var out []string
	for _, a := range live {
		reason, ok := notTarget[a.ID]
		if !ok {
			continue
		}
		name := a.Name
		if name == "" {
			name = "The existing agent"
		}
		switch reason {
		case agentNotTargetBuiltIn:
			out = append(out, name+" is a built-in agent and is never updated by an import")
		case agentNotTargetTypeMismatch:
			out = append(out, name+" is another type of agent, so it is not updated")
		case agentNotTargetExecutorMismatch:
			out = append(out, name+" runs in another way, so it is not updated")
		}
	}
	return out
}

// AgentAddRowFacts is what an added agent's row shows in mode Replace or
// Merge (CA ruling 159 Q5, B8R-08b): every candidate as TargetChoices when
// there are several, whatever the row's decision, and one line per agent
// with the same name that is not a target, saying why. raw is the bundle
// agent record. The gateway adds them to the landed add row.
func AgentAddRowFacts(raw []byte, sourceID string, live []config.AgentConfig) ([]ItemTargetChoice, []string, error) {
	bundle, _, err := decodeAgentRecord(raw, sourceID)
	if err != nil {
		return nil, nil, err
	}
	targets, notTarget := matchAgentTargets(bundle, live)
	var choices []ItemTargetChoice
	if len(targets) > 1 {
		for _, a := range targets {
			choices = append(choices, ItemTargetChoice{ID: a.ID, Name: a.Name})
		}
	}
	return choices, agentNotTargetDetails(live, notTarget), nil
}

// DropBundleJoinedAgentJoins removes, after every kind has planned, the
// agent kind's phase-40 join of every replaced or merged agent that a
// bundle workspace names (plan.JoinTargets; CA rulings 155 Q5 and 161 QA):
// that workspace's team line joins it, through the workspace kind's
// TargetLookup, as for an added agent. Only an agent no bundle workspace
// names keeps its join of the destination workspace, so two agents of one
// bundle never land in different workspaces. The caller runs it once, right
// after PlanKindsInto and before the journal is written.
func DropBundleJoinedAgentJoins(plan *ImportPlan) {
	if plan == nil || len(plan.JoinTargets) == 0 {
		return
	}
	keep := func(items []JournalItem) []JournalItem {
		out := make([]JournalItem, 0, len(items))
		for _, it := range items {
			if _, named := plan.JoinTargets[it.Ref]; named && it.Kind == ElementTypeAgent && it.Phase == PhaseAgentsJoined {
				continue
			}
			out = append(out, it)
		}
		return out
	}
	plan.Items = keep(plan.Items)
	for i := range plan.Kinds {
		if plan.Kinds[i].Type == ElementTypeAgent {
			plan.Kinds[i].Plan.Items = keep(plan.Kinds[i].Plan.Items)
		}
	}
}

// WarnAgentSkillsDropped adds to the agent kind's plan, for every replaced or
// merged agent, the skill_dropped warning that names its skills found neither
// in the bundle nor on this install, as an added agent's mapping lists them.
// It maps each record as Write will, so the caller runs it after every kind
// has planned and h.Run().Renames holds the merged renames: before that, a
// skill the bundle brings would look missing.
func WarnAgentSkillsDropped(h Host, plan *ImportPlan, payload PayloadSource) error {
	if plan == nil {
		return nil
	}
	for i := range plan.Kinds {
		kp := &plan.Kinds[i]
		if kp.Type != ElementTypeAgent {
			continue
		}
		for j := range kp.Plan.Items {
			it := &kp.Plan.Items[j]
			if it.Phase != PhaseAgentsPending {
				continue
			}
			src, err := agentSourceID(it)
			if err != nil {
				return err
			}
			raw, err := readAgentBundleRecord(payload, src)
			if err != nil {
				return err
			}
			agents := h.Agents()
			if agents == nil {
				return fmt.Errorf("omnpkg: %s: no agent access", it.Ref)
			}
			mapped, err := agents.MapAgent(raw, src, h.Run().Renames)
			if err != nil {
				return err
			}
			for _, w := range mapped.Warnings {
				if w.Code == WarnSkillDropped {
					kp.Plan.Warnings = append(kp.Plan.Warnings, w)
				}
			}
		}
	}
	return nil
}

// agentReceiptsName names the ReceiptLog of one phase item of ref.
func agentReceiptsName(ref string, phase int) string {
	return workReceiptsName(ElementTypeAgent, ref+"@"+strconv.Itoa(phase))
}

// agentBundleFingerprint is the pre-minted fingerprint of a replace or merge
// item: the bundle files it reads (record, SOUL.md, AGENT.md).
func agentBundleFingerprint(payload PayloadSource, sourceID string) (string, error) {
	h := sha256.New()
	for _, name := range []string{AgentRecordName, AgentSoulName, AgentInstructionsNm} {
		b, err := readCapped(payload, agentBundleFile(sourceID, name), MaxAgentFileBytes, name == AgentRecordName)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(b)
		fmt.Fprintf(h, "%s:%t:%s\n", name, b != nil, hex.EncodeToString(sum[:]))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Plan plans every bundle agent the mode replaces or merges into (D8-2,
// D8-3, B8R-08b): matched by nameKey against the live custom agents with the
// same type and executor kind, decided by the per-row rules. An agent that
// is added plans nothing here (the landed path plans it). A matched agent
// gets a row with its target and choices and two items: phase 20 with the
// target's current revision (the digest's target_revision) and phase 40 for
// the join. Plan writes nothing.
func (agentKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, _ bool) (KindPlan, error) {
	var kp KindPlan
	run := h.Run()
	if run.Mode != ItemActionReplace && run.Mode != ItemActionMerge {
		return kp, nil
	}
	var live []config.AgentConfig
	if cfg := h.RunningConfig(); cfg != nil {
		live = cfg.Agents.List
	}
	picked := map[string]string{}
	for _, el := range els {
		if el.Type != ElementTypeAgent {
			continue
		}
		ref := el.Ref
		if ref == "" {
			ref = elementRef(el)
		}
		raw, err := readAgentBundleRecord(payload, el.SourceID)
		if err != nil {
			return KindPlan{}, err
		}
		bundle, _, err := decodeAgentRecord(raw, el.SourceID)
		if err != nil {
			return KindPlan{}, err
		}
		targets, notTarget := matchAgentTargets(bundle, live)
		m, err := matchAgent(run, ref, targets)
		if err != nil {
			return KindPlan{}, err
		}
		if m.target == "" {
			continue
		}
		if prev, dup := picked[m.target]; dup {
			return KindPlan{}, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonPickedTwice, "other_ref", prev)
		}
		picked[m.target] = ref
		agents := h.Agents()
		if agents == nil {
			return KindPlan{}, fmt.Errorf("omnpkg: %s: no agent access", ref)
		}
		st, err := agents.ReadRaw(m.target)
		if err != nil {
			return KindPlan{}, fmt.Errorf("omnpkg: read agent %s: %w", m.target, err)
		}
		fp, err := agentBundleFingerprint(payload, el.SourceID)
		if err != nil {
			return KindPlan{}, err
		}
		row := ItemRow{
			Ref: ref, Kind: ElementTypeAgent, KindLabel: agentKindLabel, SourceID: el.SourceID, Name: el.Name,
			Action: m.action, AgentKind: agentRowKind(bundle), OpenTarget: "agent", TargetID: m.target,
			TargetName: m.name, TargetChoices: m.choices, Bytes: el.Bytes,
		}
		if m.action == ItemActionReplace {
			row.Details = append(row.Details, "Settings, prompt and instructions replaced; name kept")
		}
		row.Details = append(row.Details, agentNotTargetDetails(live, notTarget)...)
		base := JournalItem{Ref: ref, Kind: ElementTypeAgent, Target: m.target, Action: m.action, State: ItemStatePlanned,
			Fingerprint: fp}
		p20, p40 := base, base
		p20.Phase, p20.Receipts, p20.TargetRevision = PhaseAgentsPending, agentReceiptsName(ref, PhaseAgentsPending), st.Revision
		p40.Phase, p40.Receipts = PhaseAgentsJoined, agentReceiptsName(ref, PhaseAgentsJoined)
		kp.Items = append(kp.Items, p20, p40)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}
