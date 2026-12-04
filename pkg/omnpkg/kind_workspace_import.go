package omnpkg

// kind_workspace_import.go — the workspace kind, import side (epic #1094
// landing 1, B6: D6-5 to D6-14, B6W-10 to B6W-19, B6R-01 to B6R-05). Owned by
// the workspace-kinds lane (BE4). This file holds the Plan: matching (Replace
// and Merge, never the default workspace), the name allocator, the members,
// settings and lines as they will be written here, and the items of phases
// 10, 30 and 60. Write, Undo and Present follow in the next commits of the
// lane; until then they answer not_built.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Warning codes of the workspace plan (D6-7 to D6-9, contract table).
const (
	WarnMemberNotAvailable     = "member_not_available"
	WarnMemberNotAllowed       = "member_not_allowed"
	WarnMemberUnaccounted      = "member_unaccounted"
	WarnHeartbeatsOff          = "heartbeats_off"
	WarnDelegationDepthLowered = "delegation_depth_lowered"
)

const (
	workspaceKindLabel   = "Workspace settings"
	workspaceNameSuffix  = " (imported"
	workspaceSuffixLimit = 99
)

// normWorkspaceName is the match and collision key of a workspace name
// (B8 W-01, D6-6): trimmed, lower case.
func normWorkspaceName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ResolveWorkspaceName allocates the name of a new workspace (D6-6): the
// bundle name (trimmed) when no existing name has the same key, else
// "<name> (imported)", "(imported 2)" … "(imported 99)", the base cut at a
// UTF-8 boundary so the result is at most 200 bytes. existing holds every
// workspace name of this install (any status) and the names this plan
// already gave. After 99: name_suffix_exhausted with type workspace.
func ResolveWorkspaceName(name string, existing []string) (string, bool, error) {
	base := strings.TrimSpace(name)
	if base == "" || len(base) > workspaceNameMaxBytes {
		return "", false, newErr(CodeInvalidElement, "reason", "field", "detail", "name")
	}
	taken := make(map[string]bool, len(existing))
	for _, n := range existing {
		taken[normWorkspaceName(n)] = true
	}
	if !taken[normWorkspaceName(base)] {
		return base, false, nil
	}
	for n := 1; n <= workspaceSuffixLimit; n++ {
		suffix := workspaceNameSuffix + ")"
		if n > 1 {
			suffix = workspaceNameSuffix + " " + strconv.Itoa(n) + ")"
		}
		cand := cutUTF8(base, workspaceNameMaxBytes-len(suffix)) + suffix
		if !taken[normWorkspaceName(cand)] {
			return cand, true, nil
		}
	}
	return "", false, newErr(CodeNameSuffixExhausted, "type", ElementTypeWorkspace)
}

// cutUTF8 returns the longest prefix of s of at most limit bytes that ends
// on a rune boundary.
func cutUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// wsBundle is one workspace element read from the bundle.
type wsBundle struct {
	el    ManifestElement
	ref   string
	rec   workspace.ExportRecord
	instr string
	lines []workspace.DelegationEdge
}

func readWorkspaceBundle(el ManifestElement, payload PayloadSource) (wsBundle, error) {
	b := wsBundle{el: el, ref: el.Ref}
	if b.ref == "" {
		b.ref = ElementTypeWorkspace + ":" + el.SourceID
	}
	base := workspacesPrefix + el.SourceID + "/"
	raw, err := readCapped(payload, base+workspaceRecordName, workspaceMetaMaxBytes, true)
	if err != nil {
		return b, err
	}
	if b.rec, err = workspace.DecodeExportRecord(raw); err != nil {
		return b, invalidElement(el, "record", "malformed")
	}
	instr, err := readCapped(payload, base+workspaceInstrName, workspaceInstrMaxBytes, false)
	if err != nil {
		return b, err
	}
	b.instr = string(instr)
	linesRaw, err := readCapped(payload, base+workspaceLinesName, workspaceMetaMaxBytes, true)
	if err != nil {
		return b, err
	}
	if b.lines, err = decodeLines(linesRaw); err != nil {
		return b, invalidElement(el, "delegation", "malformed")
	}
	return b, nil
}

// wsTeam is a bundle workspace's team as it will be written here (D6-7 to
// D6-9): target IDs, settings with heartbeats off, remapped and validated
// lines, and what was left out.
type wsTeam struct {
	members  []string // target IDs in core_team order: kept built-ins and bundled agents
	joiners  []string // bundle refs of the bundled agents ("agent:<source>")
	builtins []string // kept built-in IDs
	configs  map[string]workspace.MemberConfig
	lines    []workspace.DelegationEdge
	dropped  int // lines left out because an end is not a member
	warnings []Warning
	hbOff    []string // source IDs whose heartbeat arrives off
}

// resolveTeam maps the bundle team onto this install (D6-7): a bundled
// agent takes its planned new ID; a claimed built-in is kept only when it is
// a built-in here, registered, not a system agent and allowed on a team
// (Omnipus never: an imported workspace is never the default one); any
// other core_team ID is left out (member_unaccounted). A claim of an ID that
// is not a built-in here refuses the element (builtin_claim).
func resolveTeam(h Host, b wsBundle, payload PayloadSource) (wsTeam, error) {
	var t wsTeam
	run := h.Run()
	builtin := map[string]bool{}
	for _, id := range b.rec.BuiltinMembers {
		builtin[id] = true
	}
	idMap := map[string]string{}
	bundled := map[string]bool{}
	var notAvail, notAllowed, unaccounted []string
	for _, src := range b.rec.CoreTeam {
		if builtin[src] {
			if !h.IsCoreAgent(src) {
				return t, newErr(CodeInvalidElement, "reason", InvalidReasonBuiltinClaim, "ref", b.ref, "agent", src)
			}
			switch builtinAllowed(h, src) {
			case "":
				idMap[src] = src
				t.builtins = append(t.builtins, src)
				t.members = append(t.members, src)
			case WarnMemberNotAvailable:
				notAvail = append(notAvail, src)
			default:
				notAllowed = append(notAllowed, src)
			}
			continue
		}
		ref := ElementTypeAgent + ":" + src
		id, ok := "", false
		if run.Targets != nil {
			id, ok = run.Targets.TargetOf(ref)
		}
		if !ok || id == "" {
			unaccounted = append(unaccounted, src)
			continue
		}
		idMap[src] = id
		bundled[src] = true
		t.joiners = append(t.joiners, ref)
		t.members = append(t.members, id)
	}
	addWarning := func(code string, items []string) {
		if len(items) > 0 {
			t.warnings = append(t.warnings, Warning{Code: code, ElementSourceID: b.el.SourceID, Ref: b.ref, Items: items})
		}
	}
	addWarning(WarnMemberNotAvailable, notAvail)
	addWarning(WarnMemberNotAllowed, notAllowed)
	addWarning(WarnMemberUnaccounted, unaccounted)

	// D6-9: settings of kept members, heartbeats off, validated with worker
	// answers from the bundled records (bundled) and this install (built-in).
	srcOf := map[string]string{}
	t.configs = map[string]workspace.MemberConfig{}
	for src, mc := range b.rec.MemberConfigs {
		id, ok := idMap[src]
		if !ok {
			continue
		}
		srcOf[id] = src
		if mc.Heartbeat != nil && mc.Heartbeat.Enabled {
			hb := *mc.Heartbeat
			hb.Enabled = false
			mc.Heartbeat = &hb
			t.hbOff = append(t.hbOff, src)
		}
		t.configs[id] = mc
	}
	sort.Strings(t.hbOff)
	addWarning(WarnHeartbeatsOff, t.hbOff)
	bundleWorker := bundleIsWorker(payload, bundled)
	isWorker := func(id string) bool {
		if src, ok := srcOf[id]; ok && bundled[src] {
			return bundleWorker(src)
		}
		for src, tid := range idMap {
			if tid == id && bundled[src] {
				return bundleWorker(src)
			}
		}
		return h.Workspaces().IsWorkerAgent(id)
	}
	if err := workspace.ValidateMemberConfigs(t.members, t.configs, isWorker); err != nil {
		return t, invalidElement(b.el, "member_configs", err.Error())
	}

	// D6-8: lines remapped; a line with a dropped end is dropped; a depth
	// over this install's ceiling is lowered to it; then the gateway's own
	// line check against the team.
	ceiling := h.Workspaces().DelegationDepthCeiling()
	lowered := false
	var lines []workspace.DelegationEdge
	for _, e := range b.lines {
		from, okF := idMap[e.FromAgent]
		to, okT := idMap[e.ToAgent]
		if !okF || !okT {
			t.dropped++
			continue
		}
		e.FromAgent, e.ToAgent = from, to
		if e.Depth != nil && ceiling > 0 && *e.Depth > ceiling {
			d := ceiling
			e.Depth = &d
			lowered = true
		}
		lines = append(lines, e)
	}
	if lowered {
		t.warnings = append(t.warnings, Warning{Code: WarnDelegationDepthLowered, ElementSourceID: b.el.SourceID, Ref: b.ref, Items: []string{strconv.Itoa(ceiling)}})
	}
	team := map[string]bool{}
	for _, id := range t.members {
		team[id] = true
	}
	kept, err := h.Workspaces().ValidateDelegation(team, lines)
	if err != nil {
		return t, invalidElement(b.el, "delegation", err.Error())
	}
	t.dropped += len(lines) - len(kept)
	t.lines = kept
	return t, nil
}

// builtinAllowed answers "" when the built-in id may be a member of an
// imported workspace here, else the warning code (D6-7).
func builtinAllowed(h Host, id string) string {
	cfg := h.RunningConfig()
	var ac *config.AgentConfig
	if cfg != nil {
		for i := range cfg.Agents.List {
			if cfg.Agents.List[i].ID == id {
				ac = &cfg.Agents.List[i]
				break
			}
		}
	}
	if ac == nil {
		return WarnMemberNotAvailable
	}
	cid := coreagent.CoreAgentID(id)
	if cid == coreagent.IDOmnipus || coreagent.ExcludedFromWorkspaceTeams(cid) || ac.IsSystem() {
		return WarnMemberNotAllowed
	}
	if err := h.Workspaces().TeamMemberCheck(id); err != nil {
		return WarnMemberNotAllowed
	}
	return ""
}

// wsMatch is the zero/one/many rule of B8 D8-2 and D8-3 for one workspace.
type wsMatch struct {
	action  string
	target  string
	name    string // the target's name (replace, merge)
	choices []ItemTargetChoice
}

// matchWorkspace matches by trimmed lower-case name against every workspace
// except the default one (D8-1, base J9): mode new (or no candidate, or an
// Add as new decision) adds; one candidate takes the mode's action; several
// need a decision naming one of them.
func matchWorkspace(run *RunContext, ref, name string, all []workspace.Workspace) (wsMatch, error) {
	m := wsMatch{action: ItemActionAdd}
	var cands []ItemTargetChoice
	for _, w := range all {
		if !w.IsDefault && normWorkspaceName(w.Name) == normWorkspaceName(name) {
			cands = append(cands, ItemTargetChoice{ID: w.ID, Name: w.Name})
		}
	}
	if len(cands) > 1 {
		m.choices = cands
	}
	mode := run.Mode
	if (mode != ItemActionReplace && mode != ItemActionMerge) || len(cands) == 0 {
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
	case len(cands) == 1:
		pick = &cands[0]
	default:
		return m, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonNoPick)
	}
	m.action, m.target, m.name = mode, pick.ID, pick.Name
	return m, nil
}

// installWorkspaces reads every workspace record of this install.
func installWorkspaces(home string) ([]workspace.Workspace, error) {
	ids, err := workspace.ListWorkspaceIDs(home)
	if err != nil {
		return nil, err
	}
	out := make([]workspace.Workspace, 0, len(ids))
	for _, id := range ids {
		w, err := workspace.LoadRecord(home, id)
		if err != nil {
			return nil, fmt.Errorf("omnpkg: read workspace %s: %w", id, err)
		}
		out = append(out, w)
	}
	return out, nil
}

// wsSettingsFingerprint is the phase-30 item's pre-minted fingerprint: the
// settings and instructions it will write (r3 I3).
func wsSettingsFingerprint(name, description, status, instr string) string {
	return wsHash(struct {
		Name, Description, Status, Instructions string
	}{name, description, status, instr})
}

// wsTeamFingerprint is the phase-60 item's pre-minted fingerprint: the team,
// settings and lines it will write.
func wsTeamFingerprint(t wsTeam) string {
	return wsHash(struct {
		Members []string
		Configs map[string]workspace.MemberConfig
		Lines   []workspace.DelegationEdge
	}{t.members, t.configs, t.lines})
}

func wsHash(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err) // plain strings, maps and slices only
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// wsReceiptsName names the ReceiptLog of one phase item of ref.
func wsReceiptsName(ref string, phase int) string {
	return workReceiptsName(ElementTypeWorkspace, ref+"@"+strconv.Itoa(phase))
}

// Plan plans each bundle workspace (D6-5 to D6-10, B6W-10, B6W-11, B6R-01):
// a new workspace gets a minted ID and items for phases 10 (folder), 30
// (instructions and record) and 60 (team settings and lines); a matched
// workspace (Replace or Merge) gets items for phases 30 and 60 with its
// combined revision. Agents of a bundled team join the first workspace that
// lists them in bundle order (D6-14). Plan writes nothing.
func (workspaceKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, _ bool) (KindPlan, error) {
	var kp KindPlan
	run := h.Run()
	all, err := installWorkspaces(h.Home())
	if err != nil {
		return KindPlan{}, err
	}
	names := make([]string, 0, len(all))
	for _, w := range all {
		names = append(names, w.Name)
	}
	picked := map[string]string{}
	kp.JoinTargets = map[string]string{}
	for _, el := range els {
		if el.Type != ElementTypeWorkspace {
			continue
		}
		b, err := readWorkspaceBundle(el, payload)
		if err != nil {
			return KindPlan{}, err
		}
		team, err := resolveTeam(h, b, payload)
		if err != nil {
			return KindPlan{}, err
		}
		m, err := matchWorkspace(run, b.ref, b.rec.Name, all)
		if err != nil {
			return KindPlan{}, err
		}
		if m.target != "" {
			if prev, dup := picked[m.target]; dup {
				return KindPlan{}, newErr(CodeTargetAmbiguous, "ref", b.ref, "reason", TargetReasonPickedTwice, "other_ref", prev)
			}
			picked[m.target] = b.ref
		}
		row := ItemRow{
			Ref: b.ref, Kind: ElementTypeWorkspace, KindLabel: workspaceKindLabel, SourceID: el.SourceID,
			Name: b.rec.Name, Action: m.action, OpenTarget: "workspace", TargetChoices: m.choices,
			Requires: append([]string(nil), team.joiners...),
			Counts: map[string]int{
				"members": len(team.members), "builtin_members": len(team.builtins),
				"delegation_lines": len(team.lines), "heartbeats_off": len(team.hbOff),
			},
		}
		if team.dropped > 0 {
			row.Details = append(row.Details, strconv.Itoa(team.dropped)+" delegation lines left out")
		}
		if len(team.builtins) > 0 {
			row.Details = append(row.Details, "Built-in members kept: "+strings.Join(team.builtins, ", "))
		}
		var items []JournalItem
		switch m.action {
		case ItemActionAdd:
			final, renamed, err := ResolveWorkspaceName(b.rec.Name, names)
			if err != nil {
				return KindPlan{}, err
			}
			names = append(names, final)
			id := ulid.Make().String()
			row.ProposedName, row.Renamed, row.NewID, row.WorkspaceID = final, renamed, id, id
			base := JournalItem{Ref: b.ref, Kind: ElementTypeWorkspace, Target: id, Action: ItemActionAdd, State: ItemStatePlanned, Identity: id}
			p10, p30, p60 := base, base, base
			p10.Phase = PhaseBeforeAgents
			p30.Phase, p30.Receipts = PhaseWorkspace, wsReceiptsName(b.ref, PhaseWorkspace)
			p30.Fingerprint = wsSettingsFingerprint(final, b.rec.Description, b.rec.Status, b.instr)
			p60.Phase, p60.Receipts = PhaseLast, wsReceiptsName(b.ref, PhaseLast)
			p60.Fingerprint = wsTeamFingerprint(team)
			items = []JournalItem{p10, p30, p60}
		default:
			st, err := workspace.ReadImportState(h.Home(), m.target)
			if err != nil {
				return KindPlan{}, fmt.Errorf("omnpkg: read workspace %s: %w", m.target, err)
			}
			row.TargetID, row.TargetName, row.WorkspaceID = m.target, m.name, m.target
			if m.action == ItemActionReplace {
				row.Details = append(row.Details, "Settings and instructions replaced")
			}
			base := JournalItem{Ref: b.ref, Kind: ElementTypeWorkspace, Target: m.target, Action: m.action, State: ItemStatePlanned, TargetRevision: st.Combined}
			p30, p60 := base, base
			p30.Phase, p30.Receipts = PhaseWorkspace, wsReceiptsName(b.ref, PhaseWorkspace)
			p30.Fingerprint = wsSettingsFingerprint(m.name, b.rec.Description, b.rec.Status, b.instr)
			p60.Phase, p60.Receipts = PhaseLast, wsReceiptsName(b.ref, PhaseLast)
			p60.Fingerprint = wsTeamFingerprint(team)
			items = []JournalItem{p30, p60}
		}
		for _, ref := range team.joiners {
			if _, ok := kp.JoinTargets[ref]; !ok {
				kp.JoinTargets[ref] = items[0].Target
			}
		}
		kp.Items = append(kp.Items, items...)
		kp.Rows = append(kp.Rows, row)
		kp.Warnings = append(kp.Warnings, team.warnings...)
	}
	return kp, nil
}

func (workspaceKind) Write(context.Context, Host, *JournalItem, PayloadSource) error {
	return newErr(CodeNotBuilt)
}

// Publish is a no-op: Write publishes (B6 kind table).
func (workspaceKind) Publish(context.Context, Host, *JournalItem) error { return nil }

func (workspaceKind) Undo(context.Context, Host, JournalItem) error { return newErr(CodeNotBuilt) }

func (workspaceKind) Present(context.Context, Host, JournalItem) (bool, error) {
	return false, newErr(CodeNotBuilt)
}
