package omnpkg

// kind_workspace.go — the workspace kind, export and check side (epic #1094
// landing 1, B6: D6-1 to D6-4, D6-15, B6W-01 to B6W-08). The import side
// (Plan, Write, Publish, Undo, Present, AfterCommit) is in
// kind_workspace_import.go. Owned by the workspace-kinds lane (BE4).
//
// Every byte of the install is read through the base S6 no-follow capture
// (workspaceReadMeta, kind_work_files.go): a link or special file anywhere in
// a path is refused and its target never opened (D6-4).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Bundle layout of a workspace element (D6-3).
const (
	workspacesPrefix       = "omnipus/workspaces/"
	workspaceRecordName    = "workspace.json"
	workspaceInstrName     = "AGENT.md"
	workspaceLinesName     = "delegation.json"
	workspaceElementSchema = 1
	// workspaceMetaMaxBytes is the fixed 1 MiB metadata check of D6-15
	// (workspace.json, delegation.json, kb.json).
	workspaceMetaMaxBytes = 1 << 20
	// workspaceInstrMaxBytes is the AGENT.md cap (D6-15), the landed
	// instructions limit.
	workspaceInstrMaxBytes = 262144
	workspaceNameMaxBytes  = 200
	workspaceDescMaxBytes  = 2000
)

// workspaceNotExportableTypes is the type_not_exportable row's item list
// (D6-1, contract table; no mounted folders, Q124).
var workspaceNotExportableTypes = []string{"tasks", "calendar", "media_library", "chats", "rooms", "mailboxes", "channel_bindings"}

type workspaceKind struct{}

func init() { RegisterKind(workspaceKind{}) }

func (workspaceKind) Info() KindInfo {
	return KindInfo{
		Type:         ElementTypeWorkspace,
		Schema:       workspaceElementSchema,
		Prefix:       workspacesPrefix,
		MaxFileBytes: workspaceMetaMaxBytes,
		MaxPerBundle: 0, // D6-14: several workspaces; BE2's bundle caps apply
		Order:        OrderWorkspace,
		WritePhase:   PhaseWorkspace,
		Phases:       []int{PhaseBeforeAgents, PhaseWorkspace, PhaseLast},
		PublishPhase: PhaseWorkspace,
		LabelOne:     "workspace",
		LabelMany:    "Workspaces",
		FreeTextNoun: "workspace instructions and heartbeat messages",
	}
}

// captureWorkspace reads workspace id through the no-follow metadata helper
// and maps a refusal onto workspace_not_exportable with its reason.
func captureWorkspace(h Host, id string) (workspace.ExportState, error) {
	st, err := workspace.CaptureForExport(h.Home(), id, func(rel string) ([]byte, error) {
		return workspaceReadMeta(h, rel)
	})
	if err == nil {
		return st, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, workspace.ErrInvalidWorkspaceID) {
		return st, err
	}
	reason := WorkspaceReasonRecordUnreadable
	file := "workspaces/" + id + ".json"
	switch {
	case errors.Is(err, workspace.ErrInstructionsTooLarge):
		reason, file = WorkspaceReasonInstructionsTooLarge, "workspaces/"+id+"/AGENT.md"
	case errors.Is(err, workspace.ErrInstructionsUnreadable):
		reason, file = WorkspaceReasonInstructionsUnreadable, "workspaces/"+id+"/AGENT.md"
	case errors.Is(err, workspace.ErrDelegationUnreadable):
		reason, file = WorkspaceReasonDelegationUnreadable, "entities/delegation/"+id+".json"
	}
	// A link in place of a state file is that file's own unreadable reason
	// (CA ruling): the reader's refusal stays wrapped for the log.
	pe := newErr(CodeWorkspaceNotExportable, "reason", reason, "file", file, "workspace_id", id)
	return st, fmt.Errorf("%w: %w", pe, err)
}

// listWorkspacesForExport lists the readable workspaces through the no-follow
// capture, for the catalogs of the owned kinds.
func listWorkspacesForExport(h Host) ([]workspace.ExportSummary, error) {
	listing, err := workspace.ListForExport(
		func(rel string) ([]fs.DirEntry, error) { return workspaceListDir(h, rel) },
		func(rel string) ([]byte, error) { return workspaceReadMeta(h, rel) },
	)
	return listing.Workspaces, err
}

// Catalog lists every workspace; one whose state cannot be read is listed as
// not exportable with its reason, never hidden (B6W-01).
func (workspaceKind) Catalog(h Host) ([]CatalogItem, error) {
	listing, err := workspace.ListForExport(
		func(rel string) ([]fs.DirEntry, error) { return workspaceListDir(h, rel) },
		func(rel string) ([]byte, error) { return workspaceReadMeta(h, rel) },
	)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogItem, 0, len(listing.Workspaces)+len(listing.Unreadable))
	for _, s := range listing.Workspaces {
		item := CatalogItem{
			Ref: ElementTypeWorkspace + ":" + s.ID, Kind: ElementTypeWorkspace, ID: s.ID, Name: s.Name,
			Exportable:    true,
			ExcludeEffect: "The workspace is not included; its agents travel only if chosen.",
		}
		st, cerr := captureWorkspace(h, s.ID)
		if cerr != nil {
			item.Exportable = false
			item.Reason = notExportableReason(cerr)
		} else {
			for _, m := range customMembers(h, st.Workspace.CoreTeam) {
				item.Requires = append(item.Requires, ElementTypeAgent+":"+m)
			}
		}
		out = append(out, item)
	}
	for _, id := range listing.Unreadable {
		out = append(out, CatalogItem{
			Ref: ElementTypeWorkspace + ":" + id, Kind: ElementTypeWorkspace, ID: id, Name: id,
			Reason: workspaceCatalogReasons[WorkspaceReasonRecordUnreadable],
		})
	}
	return out, nil
}

// workspaceCatalogReasons are the plain sentences a catalog row shows for a
// workspace that cannot be exported (contract: a catalog reason is plain
// English and shown as-is; B6 UI text "Refusals").
var workspaceCatalogReasons = map[string]string{
	WorkspaceReasonInstructionsTooLarge:   "The workspace instructions are larger than 256 KB. Shorten them, then try again.",
	WorkspaceReasonInstructionsUnreadable: "The workspace instructions could not be read, so it can't be exported now.",
	WorkspaceReasonRecordUnreadable:       "The settings of this workspace could not be read, so it can't be exported now.",
	WorkspaceReasonDelegationUnreadable:   "The delegation lines of this workspace could not be read, so it can't be exported now.",
}

// workspaceUnreadableReason is the sentence for any other capture failure.
const workspaceUnreadableReason = "This workspace could not be read, so it can't be exported now."

// notExportableReason maps a capture error onto its catalog sentence.
func notExportableReason(err error) string {
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Detail["reason"] == "" {
		return workspaceUnreadableReason
	}
	if s, ok := workspaceCatalogReasons[pe.Detail["reason"]]; ok {
		return s
	}
	return workspaceUnreadableReason
}

// customMembers returns the members of team that are not built-in on this
// install (Host.IsCoreAgent, RQ1), in team order, without repeats.
func customMembers(h Host, team []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range team {
		if seen[id] || h.IsCoreAgent(id) {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// Dependencies returns the custom members of each chosen workspace as agent
// refs (B6W-01); a workspace with no custom member has none.
func (workspaceKind) Dependencies(h Host, chosen []ElementRef) ([]ElementRef, error) {
	var out []ElementRef
	seen := map[string]bool{}
	for _, ref := range chosen {
		if ref.Type != ElementTypeWorkspace {
			continue
		}
		st, err := captureWorkspace(h, ref.ID)
		if err != nil {
			return nil, err
		}
		for _, m := range customMembers(h, st.Workspace.CoreTeam) {
			if !seen[m] {
				seen[m] = true
				out = append(out, ElementRef{Type: ElementTypeAgent, ID: m})
			}
		}
	}
	return out, nil
}

// Owned: a workspace is a root kind and owns nothing itself; its parts are
// listed by the work_files and knowledge kinds.
func (workspaceKind) Owned(Host, ElementRef, []string) ([]ElementRef, error) { return nil, nil }

// memberTravels answers whether custom member id travels with the selection:
// chosen (as a root or dependency) and not excluded. Exclusion always wins.
func memberTravels(sel *ResolvedSelection) func(string) bool {
	in, out := map[string]bool{}, map[string]bool{}
	if sel != nil {
		for _, it := range sel.Items {
			if it.Ref.Type == ElementTypeAgent {
				in[it.Ref.ID] = true
			}
		}
		for _, r := range sel.Excluded {
			if r.Type == ElementTypeAgent {
				out[r.ID] = true
			}
		}
	}
	return func(id string) bool { return in[id] && !out[id] }
}

// Collect captures each workspace in one LockID hold (inside
// CaptureForExport) and writes workspace.json, AGENT.md (when not empty) and
// delegation.json. Members that do not travel are removed from the team,
// member settings, builtin_members and the lines (B6W-03).
func (workspaceKind) Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var capt KindCapture
	travels := memberTravels(h.Run().Selection)
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return KindCapture{}, err
		}
		if ref.Type != ElementTypeWorkspace {
			continue
		}
		st, err := captureWorkspace(h, ref.ID)
		if err != nil {
			return KindCapture{}, err
		}
		p := workspace.ProjectForExport(st, h.IsCoreAgent, travels)
		el, files, err := workspaceElement(h, ref.ID, st, p)
		if err != nil {
			return KindCapture{}, err
		}
		capt.Elements = append(capt.Elements, BundleElement{Element: el, Files: files})
		capt.Rows = append(capt.Rows, workspaceExportRow(el, st, p))
		capt.LeftOut = append(capt.LeftOut, workspaceLeftOut(el.Ref, st.Workspace.Name, p)...)
	}
	return capt, nil
}

func workspaceElement(h Host, id string, st workspace.ExportState, p workspace.ExportProjection) (ManifestElement, []BundleFile, error) {
	base := workspacesPrefix + id + "/"
	record, err := json.Marshal(p.Record)
	if err != nil {
		return ManifestElement{}, nil, err
	}
	lines := p.Delegation
	if lines == nil {
		lines = []workspace.DelegationEdge{}
	}
	linesJSON, err := json.Marshal(lines)
	if err != nil {
		return ManifestElement{}, nil, err
	}
	var files []BundleFile
	for _, f := range []struct {
		name string
		data []byte
	}{{workspaceRecordName, record}, {workspaceInstrName, []byte(st.Instructions)}, {workspaceLinesName, linesJSON}} {
		if f.name == workspaceInstrName && st.Instructions == "" {
			continue // D6-3: AGENT.md is absent when the instructions are empty
		}
		bf, err := workspaceCaptureBytes(h, base+f.name, f.data, 0o644)
		if err != nil {
			return ManifestElement{}, nil, err
		}
		files = append(files, bf)
	}

	el := ManifestElement{
		Type: ElementTypeWorkspace, Schema: workspaceElementSchema, SourceID: id,
		Name: st.Workspace.Name, Ref: ElementTypeWorkspace + ":" + id,
	}
	for _, f := range files {
		el.Files = append(el.Files, f.Path)
		el.Bytes += f.Size
	}
	for _, m := range p.Travelling {
		el.Requires = append(el.Requires, ElementTypeAgent+":"+m)
	}
	return el, files, nil
}

func workspaceExportRow(el ManifestElement, st workspace.ExportState, p workspace.ExportProjection) ItemRow {
	heartbeatsOn := 0
	for _, mc := range p.Record.MemberConfigs {
		if mc.Heartbeat != nil && mc.Heartbeat.Enabled {
			heartbeatsOn++
		}
	}
	row := ItemRow{
		Ref: el.Ref, Kind: ElementTypeWorkspace, KindLabel: "Workspaces", SourceID: el.SourceID,
		Name: el.Name, Action: RowActionExport, Bytes: el.Bytes, FileCount: len(el.Files),
		Requires: el.Requires,
		Counts: map[string]int{
			"members":          len(p.Travelling),
			"builtin_members":  len(p.Record.BuiltinMembers),
			"delegation_lines": len(p.Delegation),
		},
		OpenTarget: "workspace",
	}
	if heartbeatsOn > 0 {
		row.Details = append(row.Details, "Heartbeats on for "+strconv.Itoa(heartbeatsOn)+" members.")
	}
	if n := len(st.Instructions); n > 0 {
		row.Details = append(row.Details, "Instructions: "+strconv.Itoa(n)+" bytes.")
	}
	if p.DroppedEdges > 0 {
		row.Details = append(row.Details, strconv.Itoa(p.DroppedEdges)+" delegation lines left out with the members not included.")
	}
	return row
}

func workspaceLeftOut(ref, name string, p workspace.ExportProjection) []LeftOutItem {
	var rows []LeftOutItem
	if len(p.Builtins) > 0 {
		rows = append(rows, LeftOutItem{
			Type: ElementTypeWorkspace, Reason: LeftOutReasonBuiltinAgent, Ref: ref,
			Message: "Built-in agents are not copied: " + strings.Join(p.Builtins, ", ") + ".",
			Items:   append([]string(nil), p.Builtins...),
		})
	}
	rows = append(rows, LeftOutItem{
		Type: LeftOutTypeWorkspaceData, Reason: LeftOutReasonTypeNotExport, Ref: ref,
		Message: "Not included from " + name + ": tasks, calendar entries, uploaded chat files, chats, rooms, mail and channel connections.",
		Items:   append([]string(nil), workspaceNotExportableTypes...),
	})
	return rows
}

// Check applies the Host-free rules of B6W-08 to one workspace element.
func (workspaceKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if el.Schema > workspaceElementSchema {
		return newErr(CodeElementSchemaTooNew, "type", el.Type, "schema", strconv.Itoa(el.Schema))
	}
	base := workspacesPrefix + el.SourceID + "/"
	allowed := map[string]bool{base + workspaceRecordName: true, base + workspaceInstrName: true, base + workspaceLinesName: true}
	for _, f := range el.Files {
		if !allowed[f] {
			return invalidElement(el, "path", f)
		}
	}
	raw, err := readCapped(payload, base+workspaceRecordName, workspaceMetaMaxBytes, true)
	if err != nil {
		return err
	}
	rec, err := workspace.DecodeExportRecord(raw)
	if err != nil {
		var fe *workspace.ExportRecordFieldError
		if errors.As(err, &fe) {
			return invalidElement(el, "field", fe.Field)
		}
		return invalidElement(el, "record", "malformed")
	}
	if n := len(strings.TrimSpace(rec.Name)); n == 0 || len(rec.Name) > workspaceNameMaxBytes {
		return invalidElement(el, "field", "name")
	}
	if len(rec.Description) > workspaceDescMaxBytes {
		return invalidElement(el, "field", "description")
	}
	bundled := bundledAgents(m)
	if err = checkBuiltinMembers(el, rec); err != nil {
		return err
	}
	if err = workspace.ValidateMemberConfigs(rec.CoreTeam, rec.MemberConfigs, bundleIsWorker(payload, bundled)); err != nil {
		return invalidElement(el, "member_configs", err.Error())
	}
	if _, ok := payload.Size(base + workspaceInstrName); ok {
		if _, err = readCapped(payload, base+workspaceInstrName, workspaceInstrMaxBytes, false); err != nil {
			return err
		}
	}
	linesRaw, err := readCapped(payload, base+workspaceLinesName, workspaceMetaMaxBytes, true)
	if err != nil {
		return err
	}
	lines, err := decodeLines(linesRaw)
	if err != nil {
		return invalidElement(el, "delegation", "malformed")
	}
	for _, e := range lines {
		if err := e.ValidateShape(); err != nil {
			return invalidElement(el, "delegation", err.Error())
		}
	}
	if node := workspace.DelegationCycleNode(lines); node != "" {
		pe := newErr(CodeInvalidElement, "reason", InvalidReasonDelegationCycle, "ref", el.Ref, "agent", node)
		return pe
	}
	return nil
}

func invalidElement(el ManifestElement, reason, detail string) *PackageError {
	return newErr(CodeInvalidElement, "reason", reason, "ref", el.Ref, "detail", detail)
}

// checkBuiltinMembers: builtin_members is sorted, unique and inside core_team
// (D6-2). Whether a claimed built-in is one on the target is Plan's (D6-7),
// and so is a member that is neither bundled nor claimed (member_unaccounted).
func checkBuiltinMembers(el ManifestElement, rec workspace.ExportRecord) error {
	team := map[string]bool{}
	for _, id := range rec.CoreTeam {
		team[id] = true
	}
	builtin := map[string]bool{}
	for i, id := range rec.BuiltinMembers {
		if i > 0 && rec.BuiltinMembers[i-1] >= id {
			return invalidElement(el, "builtin_members", "not sorted and unique")
		}
		if !team[id] {
			return invalidElement(el, "builtin_members", id)
		}
		builtin[id] = true
	}
	// A core_team ID that is neither bundled nor claimed built-in is not a
	// refusal: Plan leaves it out with the row member_unaccounted (CA ruling).
	return nil
}

func bundledAgents(m *Manifest) map[string]bool {
	out := map[string]bool{}
	if m == nil {
		return out
	}
	for _, e := range m.Elements {
		if e.Type == ElementTypeAgent {
			out[e.SourceID] = true
		}
	}
	return out
}

// bundleIsWorker answers worker from the bundled agent records only (D6-9);
// an unreadable record answers false and is refused by the agent's own check.
func bundleIsWorker(payload PayloadSource, bundled map[string]bool) func(string) bool {
	return func(id string) bool {
		if !bundled[id] {
			return false
		}
		raw, err := readCapped(payload, agentRecordPath(id), workspaceMetaMaxBytes, true)
		if err != nil {
			return false
		}
		var rec struct {
			Type string `json:"type"`
		}
		return json.Unmarshal(raw, &rec) == nil && rec.Type == string(config.AgentTypeWorker)
	}
}

// decodeLines decodes delegation.json strictly (an array of lines).
func decodeLines(raw []byte) ([]workspace.DelegationEdge, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var lines []workspace.DelegationEdge
	if err := dec.Decode(&lines); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing data")
	}
	return lines, nil
}

// readCapped reads path from payload to its end (so the payload's own size
// and SHA-256 check runs), refusing more than limit bytes. A missing file is
// an invalid element when required.
func readCapped(payload PayloadSource, path string, limit int64, required bool) ([]byte, error) {
	if size, ok := payload.Size(path); ok && size > limit {
		return nil, newErr(CodeInvalidElement, "reason", "too_large", "file", path, "limit", strconv.FormatInt(limit, 10))
	}
	rc, err := payload.Open(path)
	if err != nil {
		if !required {
			return nil, nil
		}
		return nil, newErr(CodeInvalidElement, "reason", "missing_file", "file", path)
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, newErr(CodeInvalidElement, "reason", "too_large", "file", path, "limit", strconv.FormatInt(limit, 10))
	}
	return raw, nil
}
