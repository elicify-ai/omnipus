package omnpkg

// plan.go — the export review ("plan", epic #1094 slice B1; spec
// docs/internal/specs/export-import-b1-spec.md "PackageExportPlan fields",
// "left_out rules for one agent", "disclosures").
//
// The review runs the same selection, capture, cleaning and refusals as
// ExportToFile (ResolveSelection, runExportCapture) for every scope without
// building the bundle (landing 1 base S5, B7). It writes nothing and never
// carries a removed value: names only.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PlanTTL is how long a review stays readable: exactly 30 minutes from
// created_at (spec Scope Boundaries; held while now < expires_at).
const PlanTTL = 30 * time.Minute

// PlanDisclosureFreeText is the one disclosure B1 always carries (ADR D-E4
// layer 3): free text travels as written.
const (
	PlanDisclosureFreeText     = "free_text_copied"
	PlanDisclosureFreeTextMsg  = "Text you wrote (prompts and instructions) is copied exactly as it is. If you pasted a password or key into it, it goes with the bundle."
	PlanScopeAgents            = "agents"
	PlanElementAgent           = "agent"
	PlanKindMain               = "main"
	PlanKindWorker             = "worker"
	PlanKindExternalWorker     = "external_worker"
	LeftOutTypeSession         = "session"
	LeftOutTypeTeam            = "team"
	LeftOutTypeSkill           = "skill"
	LeftOutTypeConnector       = "connector"
	LeftOutTypeAgentSetting    = "agent_setting"
	LeftOutReasonTypeNotExport = "type_not_exportable"
	LeftOutReasonHostPath      = "host_path"
	LeftOutReasonSecretValue   = "secret_value"
	LeftOutReasonNotCarried    = "not_carried"
	LeftOutReasonNotRestored   = "not_restored"

	// Landing 1 (CA ruling on B6, 3 Dec 2026; contract PackageExportPlan
	// left_out text).
	LeftOutTypeWorkspaceData       = "workspace_data"
	LeftOutReasonMemberUnaccounted = "member_unaccounted"
	LeftOutReasonBuiltinAgent      = "builtin_agent"
	LeftOutReasonVersionHistory    = "version_history"
	LeftOutReasonLink              = "link"
	LeftOutReasonSpecialFile       = "special_file"
)

// Left-out messages (spec "left_out rules for one agent"; exact text).
const (
	leftOutMsgSession   = "This agent's chats are not included."
	leftOutMsgTeam      = "Team membership and delegation lines are not included. On import the agent joins the workspace you choose, with no delegation lines."
	leftOutMsgSkill     = "Skills are not included. The agent keeps their names; the other install uses a skill with the same name if it has one."
	leftOutMsgConnector = "Connector names travel inside the agent's settings, but no connector settings or secrets are included, and the assignments are not restored on import. Assign connectors again after import."
	leftOutMsgHostPath  = "The program path is not included. The other install uses its own setting for this tool."
	leftOutMsgEnvValues = "Environment override values are not included. Enter them again after import."
	leftOutMsgCLIArgs   = "Extra command-line arguments are not included. Enter them again after import."
)

// Bundle-wide left-out messages for a bundle of several agents (slice B2; the
// one-agent texts above stay for one agent).
const (
	leftOutMsgSessionMany = "The agents' chats are not included."
	leftOutMsgTeamMany    = "Team membership and delegation lines are not included. On import the agents join the workspace you choose, with no delegation lines between them."
)

// LeftOutItem is one "left out" row: what does not travel and why. Values are
// never carried — names only (spec left_out rules table).
//
// SourceID names the agent a per-agent row is about (skill, connector,
// agent_setting); bundle-wide rows carry none (B2A-02).
type LeftOutItem struct {
	Type     string   `json:"type"`
	Reason   string   `json:"reason"`
	Message  string   `json:"message"`
	Items    []string `json:"items,omitempty"`
	SourceID string   `json:"source_id,omitempty"`
	// Ref is the ref of the item a per-item row is about (landing 1 base).
	Ref string `json:"ref,omitempty"`
}

// PlanDisclosure is one disclosure row. Items and Refs name what a kind's
// disclosure is about (landing 1 base); names and refs only.
type PlanDisclosure struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Items   []string `json:"items,omitempty"`
	Refs    []string `json:"refs,omitempty"`
}

// ExportPlanElement is one reviewed element (one per agent, B2A-02).
type ExportPlanElement struct {
	Type     string          `json:"type"`
	SourceID string          `json:"source_id"`
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`
	Files    []PlanFileEntry `json:"files"`
	Bytes    int64           `json:"bytes"`
}

// PlanFileEntry is one reviewed file with its size.
type PlanFileEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ExportPlan is the review the plan routes store and return (spec field
// table). It holds only what its response shows: no bundle bytes. The
// gateway maps it onto the generated wire type gen.PackageExportPlan.
type ExportPlan struct {
	PlanID       string              `json:"plan_id"`
	CreatedAt    time.Time           `json:"created_at"`
	ExpiresAt    time.Time           `json:"expires_at"`
	Scope        string              `json:"scope"`
	Elements     []ExportPlanElement `json:"elements"`
	LeftOut      []LeftOutItem       `json:"left_out"`
	NeedsSecrets []NeedsSecret       `json:"needs_secrets"`
	Disclosures  []PlanDisclosure    `json:"disclosures"`
	FileName     string              `json:"file_name"`
	// Items is every reviewed item of every kind (action export), in the
	// contract's row form (PackageExportPlan.items), in the resolved order.
	Items PlanItems `json:"items,omitempty"`
	// CaptureDigest is the shape digest of the capture this review was built
	// from (never on the wire). The export compares its own capture with it,
	// so what the review shows and what its digest covers are one reading.
	CaptureDigest string `json:"-"`
}

// SizeEstimateBytes is the review's size_estimate_bytes (CA ruling A, 4 Dec):
// the sum of Bytes over Items only; left-out and excluded items are not in
// Items, and no archive or manifest overhead is added.
func (p *ExportPlan) SizeEstimateBytes() int64 {
	var total int64
	for _, r := range p.Items {
		total += r.Bytes
	}
	return total
}

// PlanItems is the review's items: engine rows written to JSON with the
// contract's PackageItemRow field names, so the strict mapping onto the
// generated wire type keeps working.
type PlanItems []ItemRow

// planItemJSON is one PackageItemRow as JSON (optional fields omitted when
// empty, as the gateway's own row mapping does).
type planItemJSON struct {
	Ref           string           `json:"ref"`
	Kind          string           `json:"kind"`
	KindLabel     string           `json:"kind_label"`
	SourceID      string           `json:"source_id"`
	Name          string           `json:"name"`
	Action        string           `json:"action"`
	AgentKind     string           `json:"agent_kind,omitempty"`
	Owner         string           `json:"owner,omitempty"`
	ProposedName  string           `json:"proposed_name,omitempty"`
	FinalName     string           `json:"final_name,omitempty"`
	Renamed       bool             `json:"renamed,omitempty"`
	NewID         string           `json:"new_id,omitempty"`
	WorkspaceID   string           `json:"workspace_id,omitempty"`
	TargetID      string           `json:"target_id,omitempty"`
	TargetName    string           `json:"target_name,omitempty"`
	TargetChoices []planChoiceJSON `json:"target_choices,omitempty"`
	Bytes         int64            `json:"bytes,omitempty"`
	Files         []PlanFileEntry  `json:"files,omitempty"`
	FileCount     int              `json:"file_count,omitempty"`
	Counts        map[string]int   `json:"counts,omitempty"`
	Details       []string         `json:"details,omitempty"`
	RequiredBy    []string         `json:"required_by,omitempty"`
	Requires      []string         `json:"requires,omitempty"`
	SecretNames   []string         `json:"secret_names,omitempty"`
	AddressCheck  bool             `json:"address_check,omitempty"`
	OpenTarget    string           `json:"open_target,omitempty"`
	ExcludeEffect string           `json:"exclude_effect,omitempty"`
}

type planChoiceJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MarshalJSON writes the rows in the contract's row form.
func (items PlanItems) MarshalJSON() ([]byte, error) {
	out := make([]planItemJSON, 0, len(items))
	for _, r := range items {
		row := planItemJSON{Ref: r.Ref, Kind: r.Kind, KindLabel: r.KindLabel, SourceID: r.SourceID, Name: r.Name,
			Action: r.Action, AgentKind: r.AgentKind, Owner: r.Owner, ProposedName: r.ProposedName,
			FinalName: r.FinalName, Renamed: r.Renamed, NewID: r.NewID, WorkspaceID: r.WorkspaceID,
			TargetID: r.TargetID, TargetName: r.TargetName, Bytes: r.Bytes, Files: r.Files, FileCount: r.FileCount,
			Counts: r.Counts, Details: r.Details, RequiredBy: r.RequiredBy, Requires: r.Requires,
			SecretNames: r.SecretNames, AddressCheck: r.AddressCheck, OpenTarget: r.OpenTarget,
			ExcludeEffect: r.ExcludeEffect}
		for _, c := range r.TargetChoices {
			row.TargetChoices = append(row.TargetChoices, planChoiceJSON(c))
		}
		out = append(out, row)
	}
	return json.Marshal(out)
}

// PlanCanarySeam is nil in production. A test sets it to plant a value into a
// built plan, proving the canary scanner would see a leak (positive control).
// BuildExportPlan applies it to the built plan right before returning it.
var PlanCanarySeam func(plan *ExportPlan)

// BuildExportPlan is the export review on the export's own selection and
// capture (landing 1 base S5, B7): ResolveSelection for every scope (agents,
// pick, workspace, everything; roots, exclude, types), then the same capture,
// cleaning and refusals as ExportToFile (runExportCapture), without building
// the bundle. elements stays the agents only; items is every reviewed item of
// every kind in the resolved order (agents first, then kinds by display
// order, owned parts right after their owner), each with its own row from its
// kind; left_out, needs_secrets and disclosures are the capture's. Nothing is
// written: the review's captures keep sizes and hashes, never content past
// the memory rule (reviewSizeStore). now fixes created_at and the file name's
// date. h is the request's Host; the review runs under its own run context.
func BuildExportPlan(h Host, src ExportSource, sel Selection, now time.Time) (*ExportPlan, error) {
	rh := reviewHost{Host: h, src: src, run: &RunContext{Op: RunOpReview, Private: reviewSizeStore{}}}
	c, rs, end, err := runExportCapture(context.Background(), rh, reviewSource{src}, sel, "", RunOpReview, captureLedger{})
	if err != nil {
		return nil, err
	}
	plan, err := planFromCapture(c, rs, now)
	if err == nil {
		plan.CaptureDigest = ShapeDigest(exportShape(c))
	}
	if eerr := end(); err == nil {
		err = eerr
	}
	if err != nil {
		return nil, err
	}
	if PlanCanarySeam != nil {
		PlanCanarySeam(plan)
	}
	return plan, nil
}

// planFromCapture builds the review from one export capture.
func planFromCapture(c *exportCapture, rs *ResolvedSelection, now time.Time) (*ExportPlan, error) {
	planID, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("omnpkg: generate plan ID: %w", err)
	}
	created := now.UTC()
	elements := make([]ExportPlanElement, 0, len(c.agentIDs))
	agentRows := make([]ItemRow, 0, len(c.agentIDs))
	for _, be := range c.elements {
		if be.Element.Type != ElementTypeAgent {
			continue
		}
		el := ExportPlanElement{
			Type: PlanElementAgent, SourceID: be.Element.SourceID, Name: be.Element.Name,
			Kind: c.agentKinds[be.Element.SourceID], Files: make([]PlanFileEntry, 0, len(be.Files)),
		}
		for _, f := range be.Files {
			el.Files = append(el.Files, PlanFileEntry{Path: f.Path, Size: f.Size})
			el.Bytes += f.Size
		}
		elements = append(elements, el)
		agentRows = append(agentRows, ItemRow{
			Ref: ElementTypeAgent + ":" + el.SourceID, Kind: ElementTypeAgent, KindLabel: planAgentKindLabel,
			SourceID: el.SourceID, Name: el.Name, Action: RowActionExport, AgentKind: el.Kind,
			Bytes: el.Bytes, FileCount: len(el.Files), Requires: slices.Clone(c.agentRequires[ElementTypeAgent+":"+el.SourceID]),
		})
	}
	items := reviewItems(append(agentRows, c.rows...), rs.Items)
	names := make([]string, 0, len(items))
	allAgents := true
	for _, r := range items {
		if r.Owner != "" {
			continue
		}
		names = append(names, r.Name)
		allAgents = allAgents && r.Kind == ElementTypeAgent
	}
	if len(names) == 0 {
		// Only memories of built-in agents: they name the file.
		allAgents = false
		for _, r := range items {
			names = append(names, r.Name)
		}
	}
	disclosures := append([]PlanDisclosure{{Code: PlanDisclosureFreeText, Message: PlanDisclosureFreeTextMsg}}, c.disclosures...)
	needs := c.needs
	if needs == nil {
		needs = []NeedsSecret{}
	}
	leftOut := c.leftOut
	if leftOut == nil {
		leftOut = []LeftOutItem{}
	}
	return &ExportPlan{
		PlanID:       planID.String(),
		CreatedAt:    created,
		ExpiresAt:    created.Add(PlanTTL),
		Scope:        rs.Scope,
		Elements:     elements,
		LeftOut:      leftOut,
		NeedsSecrets: needs,
		Disclosures:  disclosures,
		FileName:     BundleFileNameFor(names, allAgents, created),
		Items:        items,
	}, nil
}

// planAgentKindLabel is the group heading of the review's agent rows.
const planAgentKindLabel = "Agents"

// reviewItems puts the review rows into the resolved item order (agents in
// B2 order, kinds by display order, owned parts right after their owner) and
// gives each the refs of the chosen items that pulled it in (required_by)
// when its kind wrote none. A row whose ref is not a resolved item keeps its
// capture order after the items.
func reviewItems(rows []ItemRow, items []ResolvedItem) PlanItems {
	pos := make(map[string]int, len(items))
	for i, it := range items {
		pos[refText(it.Ref)] = i
	}
	at := func(r ItemRow) int {
		if p, ok := pos[r.Ref]; ok {
			return p
		}
		return len(items)
	}
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(a, b ItemRow) int { return at(a) - at(b) })
	for i := range out {
		if p := at(out[i]); p < len(items) && len(out[i].RequiredBy) == 0 && len(items[p].RequiredBy) > 0 {
			out[i].RequiredBy = slices.Clone(items[p].RequiredBy)
		}
	}
	return PlanItems(out)
}

// reviewHost is the request's Host under the review's own run context: the
// review's captures never share a run (or its private store) with another
// request. Agent records come from the export source the review captures
// from (Host.AgentRecord is documented as ExportSource.AgentRecord), so the
// skill and connector dependency steps read the same agent the capture reads.
type reviewHost struct {
	Host
	src ExportSource
	run *RunContext
}

func (h reviewHost) Run() *RunContext { return h.run }

func (h reviewHost) AgentRecord(id string) ([]byte, error) { return h.src.AgentRecord(id) }

// reviewSource is the export source seen by the review's capture. It carries
// only the ExportSource methods, so an AgentLocker source is read without
// taking the agent's entity lock: the lock creates a sidecar file, and the
// review writes nothing under the data folder (as the review before S5).
type reviewSource struct{ ExportSource }

// reviewSizeStore is the review run's private store: a capture over the
// memory rule is counted and hashed while it is read and then dropped, so the
// review writes nothing (FR-006). Nothing is ever read back: the review uses
// sizes and hashes only, and Open refuses.
type reviewSizeStore struct{}

func (reviewSizeStore) Create(string) (io.WriteCloser, error) { return discardCloser{}, nil }
func (reviewSizeStore) Open(name string) (io.ReadCloser, error) {
	return nil, fmt.Errorf("omnpkg: the review keeps no file content (%s)", name)
}
func (reviewSizeStore) Remove(string) error           { return nil }
func (reviewSizeStore) List(string) ([]string, error) { return nil, nil }

// TempDir refuses: the review writes nothing under the data folder.
func (reviewSizeStore) TempDir(prefix string) (string, error) {
	return "", fmt.Errorf("omnpkg: the review keeps no folder (%s)", prefix)
}

type discardCloser struct{}

func (discardCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardCloser) Close() error                { return nil }

// includeOptionRows is the ONE fixed table of the include options (the
// request's types values) for the bundle-wide "not exported" rows (CA
// rulings 43 (c) and 44): the row type used when no registered kind has the
// option, and the plain label of its generic text. It names no kind (F2):
// a registered kind's own type and label replace these.
var includeOptionRows = []struct{ option, rowType, label string }{
	{IncludeMemory, "agent_memory", "Memory"},
	{IncludeFiles, "work_files", "Work files"},
	{IncludeKnowledge, "knowledge", "Knowledge"},
}

// notIncludedMsg is the generic text of an owned type that is not exported.
func notIncludedMsg(label string) string { return "Not included in this export: " + label + "." }

// ownedTypeRows gives the "not exported" rows of one include option from the
// kind registry: each registered owned kind with the option gives one row
// with its own type and label unless the option is ticked; with no
// registered kind, one generic row typed from includeOptionRows.
func ownedTypeRows(option, rowType, label string, types []string) []LeftOutItem {
	ticked := slices.Contains(types, option)
	var rows []LeftOutItem
	registered := false
	for _, k := range Kinds() {
		info := k.Info()
		if info.IncludeOption != option || len(info.OwnerTypes) == 0 {
			continue
		}
		registered = true
		if !ticked {
			rows = append(rows, LeftOutItem{Type: info.Type, Reason: LeftOutReasonTypeNotExport, Message: notIncludedMsg(info.LabelMany)})
		}
	}
	if !registered {
		rows = append(rows, LeftOutItem{Type: rowType, Reason: LeftOutReasonTypeNotExport, Message: notIncludedMsg(label)})
	}
	return rows
}

// bundleLeftOut builds the bundle's left_out rows: the bundle-wide rows first
// (no source_id): the first include option's rows, session, the other
// include options' rows, team (contract order agent_memory, session,
// work_files, team; the one-agent texts for one agent, the plural texts for
// several), then each agent's own rows in bundle order with its source_id.
// types are the request's effective include options.
func bundleLeftOut(agents []bundleAgent, types []string) ([]LeftOutItem, error) {
	rows := bundleWideLeftOut(len(agents), types)
	for _, a := range agents {
		own, err := planLeftOut(a.exportedAgent)
		if err != nil {
			return nil, fmt.Errorf("omnpkg: agent %s: %w", a.id, err)
		}
		for i := range own {
			own[i].SourceID = a.id
		}
		rows = append(rows, own...)
	}
	return rows, nil
}

// bundleWideLeftOut builds the bundle-wide left_out rows (no source_id) of a
// bundle of n agents in bundleLeftOut's order; ExportToFile follows them with
// the per-agent rows it computed while each agent was captured.
func bundleWideLeftOut(n int, types []string) []LeftOutItem {
	session, team := leftOutMsgSession, leftOutMsgTeam
	if n > 1 {
		session, team = leftOutMsgSessionMany, leftOutMsgTeamMany
	}
	var rows []LeftOutItem
	for i, o := range includeOptionRows {
		rows = append(rows, ownedTypeRows(o.option, o.rowType, o.label, types)...)
		if i == 0 {
			rows = append(rows, LeftOutItem{Type: LeftOutTypeSession, Reason: LeftOutReasonTypeNotExport, Message: session})
		}
	}
	return append(rows, LeftOutItem{Type: LeftOutTypeTeam, Reason: LeftOutReasonNotCarried, Message: team})
}

// BundleFileName is the download name of a bundle (B2A-05; the export's
// Content-Disposition and the review's file_name share it): B1's rule for one
// agent, omnipus-<N>-agents-<YYYY-MM-DD>.omnpkg with the UTC date for several.
func BundleFileName(names []string, now time.Time) string {
	if len(names) == 1 {
		return DownloadFileName(names[0])
	}
	return fmt.Sprintf("omnipus-%d-agents-%s.omnpkg", len(names), now.UTC().Format("2006-01-02"))
}

// BundleFileNameFor is the review's file name for a selection of top-level
// items of any kind (R-B7-8): one item keeps its own safe name; several
// agents and nothing else keep B2's omnipus-<N>-agents-<date>.omnpkg; any
// other selection of several is omnipus-<N>-items-<YYYY-MM-DD>.omnpkg with
// the UTC date. names are the top-level items' display names; allAgents
// says every one of them is an agent.
func BundleFileNameFor(names []string, allAgents bool, now time.Time) string {
	if len(names) == 1 || allAgents {
		return BundleFileName(names, now)
	}
	return fmt.Sprintf("omnipus-%d-items-%s.omnpkg", len(names), now.UTC().Format("2006-01-02"))
}

// planRecordView is the part of a stored record the left_out rules read:
// skill and connector names (which travel) and which executor runtime
// settings are set (which do not). Runtime values are decoded only to test
// for presence and never leave planLeftOut.
type planRecordView struct {
	Skills []string `json:"skills"`
	Tools  *struct {
		MCP *struct {
			Servers []struct {
				ID string `json:"id"`
			} `json:"servers"`
		} `json:"mcp"`
	} `json:"tools"`
	Subagents *struct {
		Executor *struct {
			CLIPath string          `json:"cli_path"`
			CLIArgs json.RawMessage `json:"cli_args"`
		} `json:"executor"`
	} `json:"subagents"`
}

// planLeftOut builds one agent's own left_out rows (skill, connector,
// agent_setting) in the spec table's order. A row whose condition is false is
// absent; items carry names only. The bundle-wide rows come from
// bundleLeftOut.
func planLeftOut(agent *exportedAgent) ([]LeftOutItem, error) {
	var v planRecordView
	if err := json.Unmarshal(agent.stored, &v); err != nil {
		return nil, fmt.Errorf("stored record is not valid JSON: %w", err)
	}
	var rows []LeftOutItem
	if skills := nonBlank(v.Skills); len(skills) > 0 {
		rows = append(rows, LeftOutItem{Type: LeftOutTypeSkill, Reason: LeftOutReasonTypeNotExport,
			Message: leftOutMsgSkill, Items: skills})
	}
	var connectors []string
	if v.Tools != nil && v.Tools.MCP != nil {
		for _, s := range v.Tools.MCP.Servers {
			connectors = append(connectors, s.ID)
		}
	}
	if connectors = nonBlank(connectors); len(connectors) > 0 {
		rows = append(rows, LeftOutItem{Type: LeftOutTypeConnector, Reason: LeftOutReasonNotRestored,
			Message: leftOutMsgConnector, Items: connectors})
	}
	if agent.kind != PlanKindExternalWorker || v.Subagents == nil || v.Subagents.Executor == nil {
		return rows, nil
	}
	exec := v.Subagents.Executor
	if strings.TrimSpace(exec.CLIPath) != "" {
		rows = append(rows, LeftOutItem{Type: LeftOutTypeAgentSetting, Reason: LeftOutReasonHostPath,
			Message: leftOutMsgHostPath})
	}
	if len(agent.envNames) > 0 {
		rows = append(rows, LeftOutItem{Type: LeftOutTypeAgentSetting, Reason: LeftOutReasonSecretValue,
			Message: leftOutMsgEnvValues, Items: append([]string(nil), agent.envNames...)})
	}
	if cliArgsSet(exec.CLIArgs) {
		rows = append(rows, LeftOutItem{Type: LeftOutTypeAgentSetting, Reason: LeftOutReasonSecretValue,
			Message: leftOutMsgCLIArgs})
	}
	return rows, nil
}

// cliArgsSet reports a stored cli_args value that is present and not empty
// (a non-blank string, or any other non-null JSON value).
func cliArgsSet(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s) != ""
	}
	return true
}

// nonBlank returns names without blank entries, keeping their stored order.
func nonBlank(names []string) []string {
	var out []string
	for _, n := range names {
		if strings.TrimSpace(n) != "" {
			out = append(out, n)
		}
	}
	return out
}

// DownloadFileName is the safe download name of an agent's bundle (S1a
// FR-010; the export's Content-Disposition and the review's file_name share
// it): letters, digits, space, dot, dash and underscore are kept, anything
// else becomes an underscore; an empty result is "agent".
func DownloadFileName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == ' ', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	base := strings.Trim(b.String(), ". ")
	if base == "" {
		base = "agent"
	}
	return base + ".omnpkg"
}
