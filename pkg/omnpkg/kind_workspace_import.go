package omnpkg

// kind_workspace_import.go — the workspace kind, import side (epic #1094
// landing 1, B6: D6-5 to D6-14, B6W-10 to B6W-19, B6R-01 to B6R-05). Owned by
// the workspace-kinds lane (BE4). This file holds the Plan: matching (Replace
// and Merge, never the default workspace), the name allocator, the members,
// settings and lines as they will be written here, and the items of phases
// 10, 30 and 60; Write of the three phases with the Replace and Merge
// before-images, and Present. Undo is in kind_workspace_import_undo.go.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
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
	// addWarning keeps the IDs in Items (for machines) and names the
	// members by display name in the text (CA ruling 196 item 2).
	addWarning := func(code string, items []string) {
		if len(items) == 0 {
			return
		}
		var names []string
		omnipus := false
		for _, src := range items {
			if code == WarnMemberNotAllowed && coreagent.CoreAgentID(src) == coreagent.IDOmnipus {
				omnipus = true
				continue
			}
			names = append(names, memberName(h, payload, src, builtin[src]))
		}
		t.warnings = append(t.warnings, Warning{Code: code, ElementSourceID: b.el.SourceID, Ref: b.ref, Items: items,
			Message: workspaceWarningMessage(code, names, omnipus)})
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
		t.warnings = append(t.warnings, Warning{Code: WarnDelegationDepthLowered, ElementSourceID: b.el.SourceID, Ref: b.ref, Items: []string{strconv.Itoa(ceiling)},
			Message: delegationDepthMessage(ceiling)})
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
	// CA ruling 147: a target_id that is not a candidate is refused, also
	// when there are no candidates; only a row without one adds.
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

// wsBundleOf reads the bundle workspace an item names.
func wsBundleOf(it *JournalItem, payload PayloadSource) (wsBundle, error) {
	src, ok := strings.CutPrefix(it.Ref, ElementTypeWorkspace+":")
	if !ok || src == "" {
		return wsBundle{}, fmt.Errorf("omnpkg: %s: not a workspace ref", it.Ref)
	}
	return readWorkspaceBundle(ManifestElement{Type: ElementTypeWorkspace, SourceID: src, Ref: it.Ref}, payload)
}

// wsRefuse ends a step that wrote nothing: the item is refused and the step
// fails with target_changed (the whole import is undone, CA ruling 1).
func wsRefuse(h Host, it *JournalItem, reason string) error {
	it.State = ItemStateRefused
	refusal := newErr(CodeTargetChanged, "target", it.Target, "reason", reason)
	if err := h.Checkpoint(it); err != nil {
		return errors.Join(refusal, err)
	}
	return refusal
}

// Write runs the item's phase step (D6-10, B6R-02, B6R-03). The settings
// and the team are derived again from the bundle and must equal what the
// plan showed (Fingerprint), so the import writes what the person saw.
func (workspaceKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ok, _ := SafeFileName(it.Target); !ok {
		return fmt.Errorf("omnpkg: %s: unsafe workspace id %q", it.Ref, it.Target)
	}
	if it.Phase == PhaseBeforeAgents {
		return writeWorkspaceFolder(h, it)
	}
	b, err := wsBundleOf(it, payload)
	if err != nil {
		return err
	}
	team, err := resolveTeam(h, b, payload)
	if err != nil {
		return err
	}
	switch it.Phase {
	case PhaseWorkspace:
		return writeWorkspaceSettings(h, it, b, team)
	case PhaseLast:
		if wsTeamFingerprint(team) != it.Fingerprint {
			return wsRefuse(h, it, "team_not_planned")
		}
		return writeWorkspaceTeam(h, it, team)
	}
	return fmt.Errorf("omnpkg: %s: no workspace step in phase %d", it.Ref, it.Phase)
}

// writeWorkspaceFolder is the phase-10 item of a new workspace (D6-10,
// B6W-12): the exclusive creation of workspaces/<new>/; an existing folder
// is a step failure (the minted ID is never shared). No lock: nothing can
// reach the folder of a minted ID (P1).
func writeWorkspaceFolder(h Host, it *JournalItem) error {
	if it.Action != ItemActionAdd {
		return fmt.Errorf("omnpkg: %s: phase 10 is only for a new workspace", it.Ref)
	}
	dir := workspace.WorkspaceDir(h.Home(), it.Target)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return fmt.Errorf("omnpkg: %s: workspaces folder: %w", it.Ref, err)
	}
	it.State = ItemStateApplying
	if err := h.Checkpoint(it); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("omnpkg: %s: reserve workspace folder: %w", it.Ref, err)
	}
	it.State = ItemStateWritten
	return h.Checkpoint(it)
}

// wsBeforeName names the before-image of a phase item: one private file.
func wsBeforeName(it *JournalItem) string { return wsReceiptsName(it.Ref, it.Phase) + ".before" }

// writeWorkspaceBefore writes the exact bytes of the target (record,
// delegation store, instructions) as the item's before-image (base W3,
// B6R-02) while the caller holds LockID(target). An image named in the
// item (a resumed step) is kept; a file left by a crash before its name was
// checkpointed is replaced, as the step has not written anything yet.
func writeWorkspaceBefore(h Host, it *JournalItem) error {
	if it.Before != "" {
		return nil
	}
	raw, err := workspace.ReadRawLocked(h.Home(), it.Target)
	if err != nil {
		return fmt.Errorf("omnpkg: %s: read before-image: %w", it.Ref, err)
	}
	name := wsBeforeName(it)
	p := h.Run().Private
	if p == nil {
		return errReceiptsUnnamed
	}
	if err := p.Remove(name); err != nil {
		return fmt.Errorf("omnpkg: %s: before-image: %w", it.Ref, err)
	}
	if err := writePrivateJSON(p, name, raw); err != nil {
		return fmt.Errorf("omnpkg: %s: write before-image: %w", it.Ref, err)
	}
	it.Before = name
	return nil
}

// writeWorkspaceSettings is the phase-30 item (D6-10, B6W-13, B6R-02, B8
// W-02, W-06), in one LockID hold: a new workspace gets its instructions,
// then its record (core team = kept built-ins with their settings,
// heartbeats off; no lines); Replace writes the before-image, then
// description, status and instructions (name kept); Merge only checks. The
// combined revision afterwards is chain link 1 (D6-11), kept as
// WrittenFingerprint.
func writeWorkspaceSettings(h Host, it *JournalItem, b wsBundle, team wsTeam) error {
	home := h.Home()
	unlock := workspace.LockID(it.Target)
	defer unlock()
	switch it.Action {
	case ItemActionAdd:
		if workspace.Exists(home, it.Target) {
			return fmt.Errorf("omnpkg: %s: a record with the new ID %s exists", it.Ref, it.Target)
		}
		all, err := installWorkspaces(home)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(all))
		for _, w := range all {
			names = append(names, w.Name)
		}
		name, _, err := ResolveWorkspaceName(b.rec.Name, names)
		if err != nil {
			return err
		}
		if wsSettingsFingerprint(name, b.rec.Description, b.rec.Status, b.instr) != it.Fingerprint {
			return wsRefuse(h, it, "name_changed")
		}
		it.State = ItemStateApplying
		if err := h.Checkpoint(it); err != nil {
			return err
		}
		if err := workspace.WriteInstructions(home, it.Target, b.instr); err != nil {
			return err
		}
		now := time.Now().UTC().Format(time.RFC3339)
		rec := workspace.Workspace{
			ID: it.Target, Name: name, Description: b.rec.Description, Status: b.rec.Status,
			CoreTeam: append([]string(nil), team.builtins...), Owner: h.Actor(),
			CreatedAt: now, UpdatedAt: now,
		}
		for _, id := range team.builtins {
			if mc, ok := team.configs[id]; ok {
				if rec.MemberConfigs == nil {
					rec.MemberConfigs = map[string]workspace.MemberConfig{}
				}
				rec.MemberConfigs[id] = mc
			}
		}
		if err := workspace.SaveRecord(home, rec); err != nil {
			return err
		}
	case ItemActionReplace, ItemActionMerge:
		st, err := workspace.ReadImportStateLocked(home, it.Target)
		if err != nil || st.Combined != it.TargetRevision {
			return wsRefuse(h, it, "target_changed")
		}
		if wsSettingsFingerprint(st.Workspace.Name, b.rec.Description, b.rec.Status, b.instr) != it.Fingerprint {
			return wsRefuse(h, it, "target_changed")
		}
		if it.Action == ItemActionMerge {
			it.WrittenFingerprint, it.State = st.Combined, ItemStateUnchanged
			return h.Checkpoint(it)
		}
		if err := writeWorkspaceBefore(h, it); err != nil {
			return err
		}
		it.State = ItemStateApplying
		if err := h.Checkpoint(it); err != nil {
			return err
		}
		w := st.Workspace
		w.Description, w.Status = b.rec.Description, b.rec.Status
		w.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := workspace.WriteInstructions(home, it.Target, b.instr); err != nil {
			return err
		}
		if err := workspace.SaveRecord(home, w); err != nil {
			return err
		}
	default:
		return fmt.Errorf("omnpkg: %s: unknown action %q", it.Ref, it.Action)
	}
	after, err := workspace.ReadImportStateLocked(home, it.Target)
	if err != nil {
		return err
	}
	it.WrittenFingerprint, it.State = after.Combined, ItemStateWritten
	return h.Checkpoint(it)
}

// writeWorkspaceTeam is the last item (D6-10, D6-11, D6-14, B6W-15,
// B6R-03, B8 W-03), in one LockID hold: compare the last chain revision
// (TargetRevision, filled by the loop: request R5), then for a new
// workspace write all members, settings and the remapped lines as the
// whole graph; for an existing one write the before-image and add only
// the missing members (with their settings) and lines, one done receipt
// each. The combined revision afterwards is the final chain revision.
func writeWorkspaceTeam(h Host, it *JournalItem, team wsTeam) error {
	home := h.Home()
	unlock := workspace.LockID(it.Target)
	defer unlock()
	st, err := workspace.ReadImportStateLocked(home, it.Target)
	if err != nil || it.TargetRevision == "" || st.Combined != it.TargetRevision {
		return wsRefuse(h, it, "team_changed")
	}
	w := st.Workspace
	members := append([]string(nil), w.CoreTeam...)
	var added []string
	for _, id := range team.members {
		if !slices.Contains(members, id) {
			members = append(members, id)
			added = append(added, "member:"+id)
		}
	}
	configs := maps.Clone(w.MemberConfigs)
	if configs == nil {
		configs = map[string]workspace.MemberConfig{}
	}
	lines := team.lines
	if it.Action == ItemActionAdd {
		maps.Copy(configs, team.configs)
	} else {
		for _, id := range team.members {
			if mc, ok := team.configs[id]; ok && !slices.Contains(w.CoreTeam, id) {
				configs[id] = mc
			}
		}
		lines = append([]workspace.DelegationEdge(nil), st.Delegation...)
		for _, e := range team.lines {
			if !slices.ContainsFunc(lines, func(x workspace.DelegationEdge) bool { return x.FromAgent == e.FromAgent && x.ToAgent == e.ToAgent }) {
				lines = append(lines, e)
				added = append(added, "line:"+e.FromAgent+">"+e.ToAgent)
			}
		}
		if len(added) == 0 {
			it.WrittenFingerprint, it.State = st.Combined, ItemStateUnchanged
			return h.Checkpoint(it)
		}
	}
	if err = workspace.ValidateMemberConfigs(members, configs, h.Workspaces().IsWorkerAgent); err != nil {
		return newErr(CodeInvalidElement, "ref", it.Ref, "reason", "member_configs")
	}
	teamSet := map[string]bool{}
	for _, id := range members {
		teamSet[id] = true
	}
	kept, err := h.Workspaces().ValidateDelegation(teamSet, lines)
	if err != nil || len(kept) != len(lines) {
		return newErr(CodeInvalidElement, "ref", it.Ref, "reason", "delegation")
	}
	rl := h.Run().Receipts(it)
	if it.Action != ItemActionAdd {
		if err = writeWorkspaceBefore(h, it); err != nil {
			return err
		}
		if err = rl.Plan(added); err != nil {
			return err
		}
	}
	it.State = ItemStateApplying
	if err = h.Checkpoint(it); err != nil {
		return err
	}
	w.CoreTeam = members
	w.MemberConfigs = configs
	if len(configs) == 0 {
		w.MemberConfigs = nil
	}
	w.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err = workspace.SaveRecord(home, w); err != nil {
		return err
	}
	if err = workspace.SaveDelegation(home, it.Target, kept); err != nil {
		return err
	}
	if it.Action != ItemActionAdd {
		for chunk := range slices.Chunk(added, MaxReceiptChunkEntries) {
			if err = rl.Done(chunk); err != nil {
				return err
			}
		}
	}
	after, err := workspace.ReadImportStateLocked(home, it.Target)
	if err != nil {
		return err
	}
	it.WrittenFingerprint, it.State = after.Combined, ItemStateWritten
	return h.Checkpoint(it)
}

// Present answers whether the item's own fields are in place (D6-13, base
// I5, W9): phase 10 the folder; phase 30 the settings and instructions the
// step wrote (Merge: the target exists); the last item the final chain
// revision.
func (workspaceKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	home := h.Home()
	if ok, _ := SafeFileName(it.Target); !ok {
		return false, nil
	}
	switch it.Phase {
	case PhaseBeforeAgents:
		fi, err := os.Stat(workspace.WorkspaceDir(home, it.Target))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return fi.IsDir(), nil
	case PhaseWorkspace, PhaseLast:
		st, err := workspace.ReadImportState(home, it.Target)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if it.Phase == PhaseLast {
			return it.WrittenFingerprint != "" && st.Combined == it.WrittenFingerprint, nil
		}
		if it.Action == ItemActionMerge {
			return true, nil
		}
		return st.Workspace.ID == it.Target &&
			wsSettingsFingerprint(st.Workspace.Name, st.Workspace.Description, st.Workspace.Status, st.Instructions) == it.Fingerprint, nil
	}
	return false, fmt.Errorf("omnpkg: %s: no workspace step in phase %d", it.Ref, it.Phase)
}

// Publish is a no-op: Write publishes (B6 kind table).
func (workspaceKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// AfterCommit prepares a new workspace once its final team is in place.
// This puts its initial main chats in the Undo baseline, before any user read.
func (workspaceKind) AfterCommit(ctx context.Context, h Host, it JournalItem) error {
	if it.Action != ItemActionAdd || it.Phase != PhaseLast {
		return nil
	}
	return h.Workspaces().WorkspaceCreated(ctx, it.Target)
}

// workspaceWarningMessage is the plain text of a workspace member warning
// (CA rulings 191 item 1 and 196 item 2; texts of spec-b6 "Warnings"): it
// names the team members by display name (memberName); the warning's items
// keep their IDs for machines. Omnipus left out as not allowed gets its own
// sentence (spec-b6: "Omnipus is a member only of your default workspace.").
func workspaceWarningMessage(code string, names []string, omnipus bool) string {
	list := nameList(names)
	verb, they, their := "are", "they are", "their"
	if len(names) == 1 {
		verb, they, their = "is", "it is", "its"
	}
	switch code {
	case WarnMemberNotAvailable:
		return list + " " + verb + " not on this install, so " + they + " left out with " + their + " delegation lines."
	case WarnMemberNotAllowed:
		var out []string
		if omnipus {
			out = append(out, "Omnipus is a member only of your default workspace.")
		}
		if len(names) > 0 {
			out = append(out, list+" can't be a member of this workspace, so "+they+" left out with "+their+
				" delegation lines.")
		}
		return strings.Join(out, " ")
	case WarnMemberUnaccounted:
		return list + " " + verb + " not part of this import, so " + they + " left out with " + their + " delegation lines."
	case WarnHeartbeatsOff:
		return "Heartbeats are off for " + list + ". Turn them on in the Team panel."
	}
	return ""
}

// delegationDepthMessage is the text of delegation_depth_lowered (spec-b6
// "Warnings"), with "1 step" or "N steps".
func delegationDepthMessage(ceiling int) string {
	steps := strconv.Itoa(ceiling) + " steps"
	if ceiling == 1 {
		steps = "1 step"
	}
	return "Some delegation lines go deeper than this install allows, so they now stop after " + steps + "."
}

// maxWarningNames is how many names a member warning text lists; the rest
// are counted ("and 3 more").
const maxWarningNames = 5

// nameList joins names for a sentence: "A", "A and B", "A, B and C", and
// past maxWarningNames "A, B, C, D, E and 3 more".
func nameList(names []string) string {
	if len(names) > maxWarningNames {
		return strings.Join(names[:maxWarningNames], ", ") + " and " + strconv.Itoa(len(names)-maxWarningNames) + " more"
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// memberName is the display name of core_team member src for a warning
// text: a built-in by its name in this install's agent list, else by its
// shipped name; another member by the name in its bundled agent record;
// the ID when no name is found.
func memberName(h Host, payload PayloadSource, src string, builtin bool) string {
	if builtin {
		if cfg := h.RunningConfig(); cfg != nil {
			for i := range cfg.Agents.List {
				if cfg.Agents.List[i].ID == src && strings.TrimSpace(cfg.Agents.List[i].Name) != "" {
					return cfg.Agents.List[i].Name
				}
			}
		}
		if ca := coreagent.ByID(coreagent.CoreAgentID(src)); ca != nil && ca.Name != "" {
			return ca.Name
		}
		return src
	}
	if payload != nil {
		if raw, err := readCapped(payload, agentRecordPath(src), workspaceMetaMaxBytes, false); err == nil && len(raw) > 0 {
			var rec struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &rec) == nil && strings.TrimSpace(rec.Name) != "" {
				return rec.Name
			}
		}
	}
	return src
}
