package gateway

// rest_packages_undo.go — "Undo this import" (epic #1094 landing 1; spec B8
// B8R-22, D8-11, B8R-30; founder Q128, Q139 A and Q2 A; CA rulings 70 and
// 77): POST /api/v1/packages/import/{staging_id}/undo, no body and no
// password, behind sign-in and the cross-site check like every package
// route. The import's kind items go through the engine's person undo (base
// U2: decide, persist with rolling_back, act under the guard); the agents
// stay on the gateway's own path (CA point 4) with the same decide, guard
// and marks. A partial undo is stored as rolled_back with policy person and
// at least one kept item (CA ruling 77); there is no other journal state.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

const (
	packageUndoSuffix = "/undo"
)

// packageUndoMu serializes imports and person-initiated undos in this gateway
// process. An import holds it through automatic rollback. A competing apply
// or undo answers 409 import_in_progress instead of waiting.
var packageUndoMu sync.Mutex

// recordUndoBaseline writes every agent's undo baseline (U2g for the agents)
// into the journal (agent_baselines, CA ruling 125) after the commit and the
// imported main chats, before the apply answer. An agent whose parts cannot
// be read gets no parts and a failed write leaves the journal without them:
// Undo then keeps that agent (final_state_not_recorded), so the failure is
// never a silent removal.
func (p *packageApplyRun) recordUndoBaseline() {
	rows := make([]omnpkg.AgentBaseline, 0, len(p.agents))
	for _, g := range p.agents {
		row := omnpkg.AgentBaseline{NewID: g.id(), SourceID: g.sourceID, Name: g.plan.Name}
		parts, err := p.a.packageAgentParts(g.id())
		if err != nil {
			slog.Warn("packages: agent undo baseline not taken; Undo will keep this agent",
				"staging_id", p.stagingID, "agent_id", g.id(), "error", err)
		} else {
			row.Parts = parts
		}
		rows = append(rows, row)
	}
	j, err := omnpkg.ReadJournal(p.stagingDir)
	if err == nil {
		j.AgentBaselines = rows
		err = omnpkg.WriteJournal(p.stagingDir, j)
	}
	if err != nil {
		slog.Warn("packages: agent undo baseline not written; Undo will keep the agents",
			"staging_id", p.stagingID, "error", err)
	}
}

// agentBaselines is the journal's agent baselines by new ID; an agent
// without one is kept by Undo.
func agentBaselines(j omnpkg.JournalFile) map[string]omnpkg.AgentBaseline {
	out := make(map[string]omnpkg.AgentBaseline, len(j.AgentBaselines))
	for _, row := range j.AgentBaselines {
		out[row.NewID] = row
	}
	return out
}

// packageAgentPart names one footprint part of an agent.
func packageAgentPart(id, key string) string { return omnpkg.AgentUndoPart(id, key) }

// packageAgentParts is an agent's footprint parts (U2b, U2f): its revision
// (record, SOUL.md and AGENT.md) and each session that belongs to it alone,
// which the delete cascade would remove, with its last change. A session
// started or continued later is a change, so the agent is kept.
func (a *restAPI) packageAgentParts(id string) (omnpkg.UndoParts, error) {
	return agentUndoParts(a.homePath, a.deleteCascadeStore(), id, false)
}

// agentUndoParts is packageAgentParts over home and the shared session store,
// for the live undo and start-up recovery alike. It takes no agent store lock
// (PeekRevision), so it runs inside the one-hold removal (removeAgentGuarded).
// absentOK leaves the revision part out for a missing record instead of
// failing (the one-hold removal: the check then decides, CA ruling 198).
// SOUL.md and AGENT.md are parts of their own (agent:<id>/SOUL.md,
// agent:<id>/AGENT.md: the hash of the file, left out when it is missing;
// spec-base U2f, B8R-08d), so with the record gone each file left is still
// checked against its approved hash before the hold removes it (CA ruling
// 203).
func agentUndoParts(home string, store systools.AgentSessionStore, id string, absentOK bool) (omnpkg.UndoParts, error) {
	parts := omnpkg.UndoParts{}
	rev, err := agentstore.New(home).PeekRevision(id)
	switch {
	case err == nil:
		parts[packageAgentPart(id, "revision")] = rev
	case !absentOK || !errors.Is(err, entity.ErrNotFound):
		return nil, fmt.Errorf("read the agent revision: %w", err)
	}
	for _, name := range []string{omnpkg.AgentSoulName, omnpkg.AgentInstructionsNm} {
		h, hashErr := fileHash(filepath.Join(home, "agents", id, name))
		switch {
		case hashErr == nil:
			parts[packageAgentPart(id, name)] = h
		case !errors.Is(hashErr, fs.ErrNotExist):
			return nil, fmt.Errorf("read the agent %s: %w", name, hashErr)
		}
	}
	if store == nil {
		return nil, errors.New("session store unavailable")
	}
	metas, err := store.ListSessionsFiltered(func(m *session.UnifiedMeta) bool { return slices.Contains(m.AgentIDs, id) })
	if err != nil {
		return nil, fmt.Errorf("list the agent's sessions: %w", err)
	}
	for _, m := range metas {
		if len(m.AgentIDs) != 1 {
			continue // a shared session is never deleted by the cascade
		}
		parts[packageAgentPart(id, "session:"+m.ID)] = agentSessionPartValue(m)
	}
	return parts, nil
}

// agentSessionPartValue is the footprint value of one session of an agent:
// its last change.
func agentSessionPartValue(m *session.UnifiedMeta) string {
	return m.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

// sessionsUnchangedSince returns the session check of the guarded cascade:
// every session of agent id alone that the cascade is about to stop and
// delete must be one the footprint check read (checked), with the same last
// change. A session continued or started after the check is a
// *omnpkg.PartChangedError (ErrChangedSinceApproval): nothing is deleted and
// the agent is kept (CA ruling 197).
func sessionsUnchangedSince(id string, checked *omnpkg.UndoParts) func([]*session.UnifiedMeta) error {
	return func(metas []*session.UnifiedMeta) error {
		for _, m := range metas {
			if len(m.AgentIDs) != 1 {
				continue // a shared session is never deleted by the cascade
			}
			p := packageAgentPart(id, "session:"+m.ID)
			if want, ok := (*checked)[p]; !ok || want != agentSessionPartValue(m) {
				return &omnpkg.PartChangedError{Part: p}
			}
		}
		return nil
	}
}

// packageUndoStagingID extracts and validates the staging ID of an undo path.
func packageUndoStagingID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, packageApplyPrefix)
	if !ok {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, packageUndoSuffix)
	if !ok {
		return "", false
	}
	if _, err := uuid.Parse(id); err != nil || strings.ContainsAny(id, `/\.`) {
		return "", false
	}
	return id, true
}

// packageUndoAgent is one agent of the import and the undo's decision on it.
type packageUndoAgent struct {
	base     omnpkg.AgentBaseline
	approved omnpkg.UndoParts // the parts the decide pass saw (decided undo)
	kept     string           // an omnpkg.UndoKept* reason; "" while decided undo
	holds    string           // holds_changed_item: the kept item it holds
}

func (g *packageUndoAgent) ref() string {
	if g.base.SourceID == "" {
		return omnpkg.ElementTypeAgent + ":" + g.base.NewID
	}
	return packageAgentRef(g.base.SourceID)
}

// packageUndoRun is one person undo of one import.
type packageUndoRun struct {
	a     *restAPI
	ctx   context.Context
	id    string // the requested staging ID
	dir   string
	actor string
	j     omnpkg.JournalFile
	host  *packageHost
	priv  *omnpkg.DirStore
	loop  *omnpkg.ImportLoop
	// agents in manifest order (the journal's list).
	agents []*packageUndoAgent
	// Records gone, including agents whose later file cleanup failed.
	deletedAgentIDs []string
	// Display rows are captured before an inverse can remove their owners.
	labels map[string]gen.PackageItemRow
	// the outcome
	removed    []gen.PackageItemRow
	leftovers  []string
	failedStep string
	failedRef  string
	agentID    string
	errs       []error
	stopped    bool
	warnings   []packageWarning
}

// handlePackageImportUndo is POST /api/v1/packages/import/{staging_id}/undo
// (B8R-22). Answers: 200 PackageImportUndoResult; 404 import_not_found
// (unknown, expired at committed_at + UndoWindow, or not a committed
// import); 409 import_in_progress (an apply or an undo runs, or this
// import's undo is unfinished); 409 import_already_undone; 500
// import_rollback_incomplete. Every outcome writes one audit entry.
func (a *restAPI) handlePackageImportUndo(w http.ResponseWriter, r *http.Request) {
	u := &packageUndoRun{a: a, ctx: r.Context(), actor: a.packageActor(r)}
	id, ok := packageUndoStagingID(r.URL.Path)
	u.id = id
	if !ok {
		u.id = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, packageApplyPrefix), packageUndoSuffix)
		u.refuse(w, packageErr(omnpkg.CodeImportNotFound))
		return
	}
	if !packageUndoMu.TryLock() {
		u.refuse(w, packageErr(omnpkg.CodeImportInProgress))
		return
	}
	defer packageUndoMu.Unlock()
	busy, err := a.packageApplyRunning()
	if err != nil {
		u.refuse(w, err)
		return
	}
	if busy {
		u.refuse(w, packageErr(omnpkg.CodeImportInProgress))
		return
	}
	if err := u.load(); err != nil {
		u.refuse(w, err)
		return
	}
	defer u.close()
	u.captureLabels()
	if err := u.decide(); err != nil {
		u.refuse(w, err)
		return
	}
	// W7: the decisions are durable with rolling_back before anything is
	// removed. When that write fails nothing was removed.
	if err := u.writeIntent(); err != nil {
		u.answerNotStarted(w, err)
		return
	}
	u.act()
	u.answer(w)
}

// packageApplyRunning reports an apply running on any staging (B8R-22: the
// apply and the undo share one exclusion).
func (a *restAPI) packageApplyRunning() (bool, error) {
	reg := a.packageRegistry()
	entries, err := os.ReadDir(a.packageStagingBase())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("list the stagings: %w", err)
	}
	for _, de := range entries {
		if st, serr := reg.State(de.Name()); serr == nil && st == omnpkg.StagingApplying {
			return true, nil
		}
	}
	return false, nil
}

// load reads the journal and maps it onto the undo's refusals.
func (u *packageUndoRun) load() error {
	u.dir = filepath.Join(u.a.packageStagingBase(), u.id)
	j, err := omnpkg.ReadJournal(u.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return packageErr(omnpkg.CodeImportNotFound)
	}
	if err != nil {
		return err
	}
	if j.CommittedAt == nil || !packageNow().Before(j.CommittedAt.UTC().Add(omnpkg.UndoWindow)) {
		return packageErr(omnpkg.CodeImportNotFound) // Q139 A: closed at undo_until
	}
	person := j.UndoPolicy == omnpkg.UndoPerson
	switch {
	case j.State == omnpkg.JournalCommitted || j.State == omnpkg.JournalDone:
	case person && j.State == omnpkg.JournalRolledBack:
		return packageErr(omnpkg.CodeImportAlreadyUndone)
	case person && (j.State == omnpkg.JournalRollingBack || j.State == omnpkg.JournalRollbackIncomplete):
		return packageErr(omnpkg.CodeImportInProgress) // unfinished: start-up recovery continues it
	default:
		return packageErr(omnpkg.CodeImportNotFound)
	}
	u.j = j
	return nil
}

func (u *packageUndoRun) close() {
	if u.priv != nil {
		if err := u.priv.Close(); err != nil {
			slog.Warn("packages: close the import's private folder", "staging_id", u.id, "error", err)
		}
		u.priv = nil
	}
}

// decide is the decide pass (U2): the kind items through the engine, the
// agents against their baseline, then containment of the agents that hold
// a kept item. It writes nothing.
func (u *packageUndoRun) decide() error {
	plan := &omnpkg.ImportPlan{}
	run := &omnpkg.RunContext{Op: omnpkg.RunOpUndo, Mode: u.j.Mode, Targets: plan, UndoPolicy: omnpkg.UndoPerson}
	u.host = u.a.newPackageHost(u.actor, run)
	u.host.onWorkspaceDeleteWarning = func(message string) {
		u.warnings = append(u.warnings, packageWarning{Code: packageCodePreviewStopUnconfirmed, Message: message})
	}
	if len(u.j.Items) > 0 {
		priv, err := omnpkg.OpenDirStore(filepath.Join(u.dir, omnpkg.StagingPrivateDir))
		if err != nil {
			return fmt.Errorf("open the import's private folder: %w", err)
		}
		u.priv, run.Private = priv, priv
	}
	u.host.checkpoint = func() error { return u.writeJournal(omnpkg.JournalRollingBack, u.loop.UndoMarks()) }
	u.loop = omnpkg.NewImportLoop(u.host, packageImportKinds(), nil, u.j.Items,
		func([]omnpkg.JournalItem) error { return u.writeJournal(omnpkg.JournalRollingBack, u.loop.UndoMarks()) })
	u.loop.SetUndoMarks(u.j.UndoMarks, func(m omnpkg.UndoMarks) error { return u.writeJournal(omnpkg.JournalRollingBack, m) })
	for _, it := range u.j.Items {
		plan.SetTarget(it.Ref, it.Target)
	}
	// Containment needs the import's agents before it decides (CA ruling
	// 186 item 2): an agent on a kept workspace's core team is kept.
	u.loop.SetUndoAgents(undoAgentRefs(u.j))
	for _, err := range u.loop.DecidePerson(u.ctx) {
		// The item is kept (changed_since_import); the cause is only logged.
		slog.Warn("packages: undo check failed; the item is kept", "staging_id", u.id, "error", err)
	}
	bases := agentBaselines(u.j)
	for _, id := range u.j.IDs() {
		base, ok := bases[id]
		if !ok {
			base = omnpkg.AgentBaseline{NewID: id}
		}
		g := &packageUndoAgent{base: base}
		g.base.Name = cmp.Or(g.base.Name, u.labels[g.ref()].Name, "Agent")
		u.agents = append(u.agents, g)
		if base.SourceID != "" {
			plan.SetTarget(g.ref(), id)
			u.loop.SetTarget(g.ref(), id)
		}
		u.decideAgent(g)
	}
	u.keepOwnedAgents()
	// CA ruling 226: the kind pass's skill removal leaves the agents this
	// undo decided to remove and approved alone; they lose the grant with
	// their record (secondGrantPass covers any that end up kept).
	skip := map[string]bool{}
	for _, g := range u.agents {
		if g.kept == "" && g.approved != nil {
			skip[g.base.NewID] = true
		}
	}
	u.host.grantSkip = skip
	return nil
}

// undoAgentRefs maps each agent of the journal by its bundle ref (g.ref():
// agent:<source id>, or agent:<new id> without a source ID) to its ID on
// this install, for SetUndoAgents.
func undoAgentRefs(j omnpkg.JournalFile) map[string]string {
	bases := agentBaselines(j)
	out := make(map[string]string, len(j.IDs()))
	for _, id := range j.IDs() {
		base, ok := bases[id]
		if !ok {
			base = omnpkg.AgentBaseline{NewID: id}
		}
		g := &packageUndoAgent{base: base}
		out[g.ref()] = id
	}
	return out
}

// keepOwnedAgents keeps every agent still undecided that the loop keeps as
// an owner (KeptOwners). Its holds is the kept workspace whose core team it
// sits on (KeptOwnerHolds, CA ruling 186 item 2), otherwise the kept item it
// owns.
func (u *packageUndoRun) keepOwnedAgents() {
	owners, teamHolds := u.loop.KeptOwners(), u.loop.KeptOwnerHolds()
	for _, g := range u.agents {
		reason, ok := owners[g.ref()]
		if !ok || g.kept != "" {
			continue
		}
		holds := teamHolds[g.ref()]
		if holds == "" {
			holds = u.heldBy(g.ref())
		}
		g.kept, g.approved, g.holds = reason, nil, holds
	}
}

// decideAgent compares an agent's live parts with its baseline (U2, U2g).
func (u *packageUndoRun) decideAgent(g *packageUndoAgent) {
	if g.base.Parts == nil {
		g.kept = omnpkg.UndoKeptFinalStateMissing
		return
	}
	live, err := u.a.packageAgentParts(g.base.NewID)
	if err != nil {
		slog.Warn("packages: undo check of an agent failed; the agent is kept", "staging_id", u.id,
			"agent_id", g.base.NewID, "error", err)
		g.kept = omnpkg.UndoKeptChangedSinceImport
		return
	}
	if len(live) > omnpkg.MaxUndoPartsPerItem {
		g.kept = omnpkg.UndoKeptTooManyParts
		return
	}
	if omnpkg.CheckUndoParts(g.base.Parts, nil, live, nil) != nil {
		g.kept = omnpkg.UndoKeptChangedSinceImport
		return
	}
	g.approved = live
}

// heldBy is the ref of a kept item that owner holds (holds_changed_item).
func (u *packageUndoRun) heldBy(owner string) string {
	for _, it := range u.loop.Items() {
		if it.Owner == owner && it.Ref != owner && it.State == omnpkg.ItemStateKept {
			return it.Ref
		}
	}
	return ""
}

// journalItems are the engine's items plus one kept item per kept agent
// (CA ruling 77: a partial undo is rolled_back with at least one kept item).
func (u *packageUndoRun) journalItems() []omnpkg.JournalItem {
	items := u.loop.Items()
	for _, g := range u.agents {
		if g.kept == "" {
			continue
		}
		items = append(items, omnpkg.JournalItem{Ref: g.ref(), Kind: omnpkg.ElementTypeAgent, Target: g.base.NewID,
			Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStateKept, KeptReason: g.kept})
	}
	return items
}

// writeJournal writes the journal with state, policy person, the items with
// their decisions and the marks (W7, U2f), keeping every other field.
func (u *packageUndoRun) writeJournal(state omnpkg.JournalState, marks omnpkg.UndoMarks) error {
	j := u.j
	j.State, j.UndoPolicy, j.Items = state, omnpkg.UndoPerson, u.journalItems()
	j.UndoMarks = nil
	if len(marks) > 0 {
		j.UndoMarks = marks
	}
	return omnpkg.WriteJournal(u.dir, j)
}

// writeIntent is W7's rolling_back write with the decisions, retried once
// when it fails (D8-15). No reverse step runs before it succeeded.
func (u *packageUndoRun) writeIntent() error {
	err := u.writeJournal(omnpkg.JournalRollingBack, nil)
	if err == nil {
		return nil
	}
	slog.Warn("packages: rolling_back journal of an undo not written; retrying once", "staging_id", u.id, "error", err)
	if again := u.writeJournal(omnpkg.JournalRollingBack, nil); again != nil {
		return errors.Join(err, again)
	}
	return nil
}

// act is the act pass, newest first: the kind items through the engine,
// then the agents in reverse manifest order. A failed mark or checkpoint
// write stops it (rollback_incomplete).
func (u *packageUndoRun) act() {
	for _, err := range u.loop.UndoPerson(u.ctx) {
		var ue *omnpkg.ItemUndoError
		if errors.As(err, &ue) {
			u.fail(ue.Item.Kind, ue.Item.Ref, "", err, omnpkg.ItemLeftover(ue))
			continue
		}
		// A failed mark or checkpoint write: the act pass stopped.
		u.stopped = true
		u.errs = append(u.errs, err)
	}
	// The kind pass can keep more owners (a workspace kept while it ran):
	// an agent on its core team stays (CA ruling 186 item 2).
	u.keepOwnedAgents()
	for i := len(u.agents) - 1; i >= 0 && !u.stopped; i-- {
		if g := u.agents[i]; g.kept == "" {
			u.undoAgent(g)
		}
	}
	u.secondGrantPass()
	u.reloadAfterUndo()
}

// secondGrantPass is CA ruling 226 point 3 for the live undo: once every
// agent was settled, the skills the kind pass removed with the skip list
// lose their grant from every stored agent, so a kept agent holds no grant
// to a removed skill. It runs only when the undo is complete: an unfinished
// one is continued by start-up recovery, which runs its own second pass when
// it settles, and a write here would move the revision of an agent still to
// be removed. A failure is one answer warning (skill_grant_not_removed).
func (u *packageUndoRun) secondGrantPass() {
	if u.stopped || len(u.errs) > 0 {
		return
	}
	if failed := u.host.removeSkippedGrants(); len(failed) > 0 {
		u.warnings = append(u.warnings, packageWarning{Code: packageCodeSkillGrantNotRemoved,
			Message: packageUndoSkillGrantMessage, Items: failed})
	}
}

// reloadAfterUndo is CA rulings 223 and 229 for the live undo: after an undo
// that wrote any stored agent record (an agent removed, an agent put back or
// changed, or a skill grant removed from any agent) the gateway reloads once
// for the whole undo, so the live agent list shows the records as stored.
// For removed agents it first runs the normal delete's steps (rest_agents.go,
// deleteAgent): each removed agent's allowances end and the roster check is
// told the shrink is intended. A failed or unconfirmed reload is logged at
// Error and is the answer's one reload_failed warning (CA rulings 225, 229),
// never a different status; what the undo stored stays.
func (u *packageUndoRun) reloadAfterUndo() {
	ids := u.deletedAgentIDs
	if len(ids) == 0 && !u.host.agentsWritten.Load() {
		return
	}
	if msg := reloadAfterAgentsChanged(u.a, ids); msg != "" {
		logsafeError("packages: undo changed agents but the gateway reload did not activate", "staging_id", u.id,
			"agent_ids", ids, "message", msg)
		u.warnings = append(u.warnings, packageWarning{Code: packageCodeReloadFailed, Message: msg})
	}
}

// reloadAfterAgentsChanged reloads the gateway once after an undo wrote
// stored agent records, the removed ids among them. For removed agents it
// runs the normal delete's steps first (EndAgentAllowances each,
// forgetRosterBaseline). It returns "" when the reload confirmed; otherwise,
// when agents were removed, the normal delete's activation message for that
// outcome (CA ruling 225), else packageUndoReloadFailedMessage (CA ruling
// 229).
func reloadAfterAgentsChanged(a *restAPI, ids []string) string {
	for _, id := range ids {
		a.agentLoop.EndAgentAllowances(id)
	}
	if len(ids) > 0 {
		forgetRosterBaseline(a.homePath)
	}
	confirmed, err := a.triggerReloadAndWaitOutcome()
	switch {
	case err != nil:
		logsafeError("packages: reload after an undo changed agents failed", "agent_ids", ids, "error", err)
		if len(ids) == 0 {
			return packageUndoReloadFailedMessage
		}
		return agentDeleteActivationFailedMessage
	case !confirmed:
		if len(ids) == 0 {
			return packageUndoReloadFailedMessage
		}
		return agentDeleteActivationUnconfirmedMessage
	}
	return ""
}

func (u *packageUndoRun) fail(step, ref, agentID string, err error, leftovers ...string) {
	if u.failedStep == "" {
		u.failedStep, u.failedRef, u.agentID = step, ref, agentID
	}
	u.leftovers = append(u.leftovers, leftovers...)
	u.errs = append(u.errs, err)
}

// undoAgent removes one agent decided undo under its guard (U2a): its live
// parts are checked against what was approved, every part is marked absent
// (synced) and only then the landed delete cascade runs with the approved
// revision, which refuses before any destructive step when the record moved.
func (u *packageUndoRun) undoAgent(g *packageUndoAgent) {
	id := g.base.NewID
	guard := u.loop.Guard(g.approved)
	if u.ownsItems(g.ref()) {
		err := u.loop.CleanOwner(u.ctx, omnpkg.ElementRef{Type: omnpkg.ElementTypeAgent, ID: g.base.SourceID}, id, guard)
		if u.settleAgent(g, err) {
			return
		}
	}
	// U2a in one hold of the agent store lock: read the live parts, check
	// them, write the marks, run the cascade and remove the record
	// (removeAgentGuarded, CA ruling 197).
	stop := func(sessionID string) string { return u.a.stopBeforeDeleteFor(u.ctx, sessionID, u.actor) }
	err := removeAgentGuarded(u.a.homePath, u.a.deleteCascadeStore(), stop, id,
		g.approved[packageAgentPart(id, "revision")], omnpkg.AgentRemovalCheck(id, g.approved, guard),
		systools.WebsiteLoginCleanup(u.a.credStore, u.a.homePath, u.a.packageAuditLogger(), u.actor, ""))
	switch {
	case errors.Is(err, omnpkg.ErrUndoMarksNotWritten):
		u.stopped = true
		u.fail(packageUndoStepRemove, g.ref(), id, err)
		return
	case errors.Is(err, omnpkg.ErrChangedSinceApproval) || errors.Is(err, agentstore.ErrRevisionConflict):
		if !errors.Is(err, omnpkg.ErrChangedSinceApproval) {
			// The record's revision moved before the check ran.
			err = &omnpkg.PartChangedError{Part: packageAgentPart(id, "revision")}
		}
		u.settleAgent(g, err)
		return
	case errors.Is(err, errImportedFilesLeft):
		u.deletedAgentIDs = append(u.deletedAgentIDs, id)
		u.fail(packageUndoStepRemove, g.ref(), id, fmt.Errorf("remove agent %s: %w", id, err), omnpkg.LeftoverAgentFolder)
		return
	case err != nil:
		u.fail(packageUndoStepRemove, g.ref(), id, fmt.Errorf("remove agent %s: %w", id, err), omnpkg.LeftoverAgentRecord)
		return
	}
	u.deletedAgentIDs = append(u.deletedAgentIDs, id)
	u.removed = append(u.removed, packageRemovedAgentRow(g.ref(), g.base.SourceID, g.base.Name, id))
}

func packageRemovedAgentRow(ref, sourceID, name, id string) gen.PackageItemRow {
	return gen.PackageItemRow{Ref: ref, Kind: omnpkg.ElementTypeAgent, KindLabel: packageAgentKindLabel,
		SourceId: sourceID, Name: name, NewId: &id, Action: gen.PackageItemRowActionRemoved}
}

// settleAgent applies a guard outcome on an agent: a late change keeps it
// (changed_during_undo), persisted before anything else is removed; any
// other error is a failed removal. It reports that the agent is done with.
func (u *packageUndoRun) settleAgent(g *packageUndoAgent, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, omnpkg.ErrChangedSinceApproval):
		u.logChangedPart(g, err)
		g.kept, g.approved = omnpkg.UndoKeptChangedDuringUndo, nil
		if werr := u.writeJournal(omnpkg.JournalRollingBack, u.loop.UndoMarks()); werr != nil {
			u.stopped = true
			u.fail(packageUndoStepRemove, g.ref(), g.base.NewID, werr)
		}
	default:
		u.fail(packageUndoStepRemove, g.ref(), g.base.NewID, err, omnpkg.LeftoverAgentRecord)
	}
	return true
}

// logChangedPart logs which part kept agent g during the undo (CA ruling 224
// point 1): the part the guard named, the hash the decision approved and the
// live one ("absent" when the part is gone, "unreadable" when the parts could
// not be read). Hashes and timestamps only, never content.
func (u *packageUndoRun) logChangedPart(g *packageUndoAgent, err error) {
	var changed *omnpkg.PartChangedError
	part := ""
	if errors.As(err, &changed) {
		part = changed.Part
	}
	approved, ok := g.approved[part]
	if !ok {
		approved = "absent"
	}
	live := "unreadable"
	if parts, perr := agentUndoParts(u.a.homePath, u.a.deleteCascadeStore(), g.base.NewID, true); perr == nil {
		live = "absent"
		if v, found := parts[part]; found {
			live = v
		}
	}
	logsafeWarn("packages: undo keeps an agent: a part changed during the undo", "staging_id", u.id,
		"agent_id", g.base.NewID, "part", part, "approved", approved, "live", live)
}

func (u *packageUndoRun) ownsItems(ref string) bool {
	for _, it := range u.loop.Items() {
		if it.Owner == ref && it.Ref != ref {
			return true
		}
	}
	return false
}

// removeAgentGuarded is omnpkg.AgentGuardedRemover's contract for the live
// undo and start-up recovery (spec-base U2a; CA rulings 196 item 3, 197): in
// ONE hold of the agent store lock (systools.RunAgentDeleteCascadeGuarded,
// agentstore.DeleteStateGuarded) it compares the record with the approved
// revision, reads the live parts (agentUndoParts, no agent store lock), calls
// check (CheckAgentUndo and the marks), runs the delete cascade with the
// shared session store and stop, and removes the record. Nothing is removed
// when the revision moved (agentstore.ErrRevisionConflict) or check refused
// (its error unchanged: ErrChangedSinceApproval, ErrUndoMarksNotWritten). The
// cascade compares the sessions it is about to delete with those check read
// (sessionsUnchangedSince); a session continued meanwhile keeps the agent.
// A missing record removes nothing by itself (CA ruling 198): check still
// runs on the other parts, so an absence this undo did not mark keeps the
// agent and its files (changed_during_undo); one it marked (own progress)
// lets the cleanup of the unchanged parts run, and the agent counts as
// removed because it is gone. SOUL.md and AGENT.md are checked parts and go
// in the same hold (DeleteStateGuarded), with or without the record; an
// edited one refuses and stays with its bytes (CA ruling 203). The agent
// counts as removed only when the removal left no part: a failed removal is
// an error. removeImportedFiles then only clears the emptied folder, outside
// the hold, when nothing refused; files a person added stay.
// Lock order: see RunAgentDeleteCascadeGuarded.
func removeAgentGuarded(home string, sessions systools.AgentSessionStore, stop func(sessionID string) string,
	id, revision string, check func(live omnpkg.UndoParts) error, more ...systools.AgentCleanup,
) error {
	if sessions == nil {
		return errors.New("session store unavailable")
	}
	var checked omnpkg.UndoParts
	res := systools.RunAgentDeleteCascadeGuarded(home, id, revision, sessions, stop, func() error {
		live, err := agentUndoParts(home, sessions, id, true)
		if err != nil {
			return fmt.Errorf("read agent %s: %w", id, err)
		}
		checked = live
		return check(live)
	}, sessionsUnchangedSince(id, &checked), more...)
	if res.CleanupFailed {
		return fmt.Errorf("delete cascade cleanup failed: %s", strings.Join(res.Warnings, "; "))
	}
	if res.DeletionErr != nil && res.Deletion.ErrorStage == agentstore.ErrorStageBeforeDelete {
		// check or the session comparison refused inside the hold: nothing
		// was removed, also when the record was already missing (CA ruling
		// 198: an absence this undo did not mark keeps the import's files).
		return res.DeletionErr
	}
	if res.DeletionErr != nil && !errors.Is(res.DeletionErr, entity.ErrNotFound) {
		// A revision refusal (nothing removed) or a failed removal of the
		// record, SOUL.md or AGENT.md: the agent is not removed while a part
		// of it is left (CA ruling 203); the journal keeps the rest for the
		// next start, whose guard accepts the parts already marked.
		return res.DeletionErr
	}
	if err := removeImportedFiles(home, id); err != nil {
		return fmt.Errorf("%w: %w", errImportedFilesLeft, err)
	}
	return nil
}

// rows builds the answer's removed and kept rows: the kind items (newest
// first, one row per ref) and the agents. One finished phase cannot make a
// ref removed while another phase was kept or still needs undo.
func (u *packageUndoRun) rows() (removed []gen.PackageItemRow, kept []packageKeptRow) {
	items := u.loop.Items()
	notRemoved := make(map[string]bool)
	for _, it := range items {
		switch it.State {
		case omnpkg.ItemStateKept, omnpkg.ItemStateApplying, omnpkg.ItemStateWritten, omnpkg.ItemStatePublished:
			notRemoved[it.Ref] = true
		}
	}
	seen := map[string]bool{}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		finished := it.State == omnpkg.ItemStateUndone && !notRemoved[it.Ref]
		if seen[it.Ref] || (!finished && it.State != omnpkg.ItemStateKept) {
			continue
		}
		seen[it.Ref] = true
		row := u.undoDisplayRow(it)
		if it.State == omnpkg.ItemStateKept {
			kept = append(kept, packageKeptRow{ref: it.Ref, kind: it.Kind, name: row.Name, target: it.Target, reason: it.KeptReason,
				holds: u.heldBy(it.Ref)})
			continue
		}
		removed = append(removed, row)
	}
	removed = append(removed, u.removed...)
	for _, g := range u.agents {
		if g.kept != "" {
			kept = append(kept, packageKeptRow{ref: g.ref(), kind: omnpkg.ElementTypeAgent, name: g.base.Name,
				target: g.base.NewID, reason: g.kept, holds: g.holds})
		}
	}
	if removed == nil {
		removed = []gen.PackageItemRow{}
	}
	return removed, kept
}

// packageUndoneItemRow is shared by automatic rollback and explicit Undo.
func packageUndoneItemRow(it omnpkg.JournalItem, planned omnpkg.ItemRow) gen.PackageItemRow {
	_, src, _ := strings.Cut(it.Ref, ":")
	action, name := gen.PackageItemRowActionRestore, planned.TargetName
	if it.Action == omnpkg.ItemActionAdd {
		action, name = gen.PackageItemRowActionRemoved, planned.ProposedName
	}
	if label, ok := omnpkg.BuiltInMemoryItemName(it); ok {
		name = label
	}
	return gen.PackageItemRow{Ref: it.Ref, Kind: it.Kind, KindLabel: planned.KindLabel, SourceId: src,
		Name: cmp.Or(strings.TrimSpace(name), planned.Name, it.Target), Action: action}
}

// packageKeptRow is one kept item before it is put on the wire (internal).
type packageKeptRow struct{ ref, kind, name, target, reason, holds string }

// answer writes the journal, the private folder, the audit entry and the
// answer of an undo that ran.
func (u *packageUndoRun) answer(w http.ResponseWriter) {
	u.close()
	removed, kept := u.rows()
	if len(u.errs) > 0 {
		u.answerIncomplete(w, removed, kept)
		return
	}
	if err := u.writeJournal(omnpkg.JournalRolledBack, u.loop.UndoMarks()); err != nil {
		// Everything decided undo is gone; the journal still says
		// rolling_back, so start-up recovery settles it and the readback
		// shows the undo as running until then.
		slog.Error("packages: write the undone journal", "staging_id", u.id, "error", err)
	}
	if len(kept) == 0 { // B8R-30: the private files go after a complete undo
		if err := os.RemoveAll(filepath.Join(u.dir, omnpkg.StagingPrivateDir)); err != nil {
			slog.Warn("packages: remove the private folder after the undo; the sweep retries", "staging_id", u.id, "error", err)
		}
	}
	outcome := "undone"
	if len(kept) > 0 {
		outcome = "partly_undone"
	}
	u.audit(outcome, removed, kept, nil)
	res := gen.PackageImportUndoResult{StagingId: u.id, RemovedItems: removed}
	res.KeptItems = resized(res.KeptItems, len(kept))
	for i, k := range kept {
		res.KeptItems[i].Ref, res.KeptItems[i].Kind, res.KeptItems[i].Name = k.ref, k.kind, k.name
		res.KeptItems[i].Reason = gen.PackageImportUndoResultKeptItemsReason(k.reason)
		if k.holds != "" {
			holds := k.holds
			res.KeptItems[i].Holds = &holds
		}
		if k.target != "" {
			target := k.target
			res.KeptItems[i].TargetId = &target
		}
	}
	if len(u.warnings) > 0 {
		list := resizedElems(res.Warnings, len(u.warnings))
		for i, wn := range u.warnings {
			list[i].Code, list[i].Message = wn.Code, wn.Message
			if len(wn.Items) > 0 { // skill_grant_not_removed names its skills (CA 226)
				items := slices.Clone(wn.Items)
				list[i].Items = &items
			}
		}
		res.Warnings = &list
	}
	// CA rulings 78, 80: the files the undo kept because it cannot prove the
	// import made them, capped at 50, with their full number.
	if all := u.loop.UnverifiedAdditions(); len(all) > 0 {
		listed, count := omnpkg.ListLeftovers(all)
		res.Leftovers, res.LeftoverCount = &listed, &count
	}
	writeJSON(w, http.StatusOK, res)
}

// resizedElems is resized for an optional (pointer) generated slice.
func resizedElems[S ~[]E, E any](_ *S, n int) S { return make(S, n) }

// answerIncomplete is 500 import_rollback_incomplete: the journal says
// rollback_incomplete and start-up recovery retries (R-B8-1). Leftovers are
// names, never values or error text (B8R-30).
func (u *packageUndoRun) answerIncomplete(w http.ResponseWriter, removed []gen.PackageItemRow, kept []packageKeptRow) {
	logsafeError("packages: import undo incomplete", "staging_id", u.id, "agent_id", u.agentID,
		"failed_step", u.failedStep, "leftovers", u.leftovers, "errors", errors.Join(u.errs...))
	if err := u.writeJournal(omnpkg.JournalRollbackIncomplete, u.loop.UndoMarks()); err != nil {
		slog.Error("packages: write the rollback_incomplete journal", "staging_id", u.id, "error", err)
	}
	u.audit("rollback_incomplete", removed, kept, nil)
	// CA ruling 133: what could not be removed first, then the unverified
	// entries (which never made this incomplete); capped at 50 with the full
	// number of both (ruling 80).
	leftovers, count := omnpkg.ListLeftovers(append(append([]string{}, u.leftovers...), u.loop.UnverifiedAdditions()...))
	details := gen.PackageImportUndoneDetails{StagingId: u.id, Leftovers: &leftovers, LeftoverCount: &count, RemovedItems: &removed}
	if u.failedStep != "" {
		details.FailedStep = &u.failedStep
	}
	if u.agentID != "" {
		details.AgentId = &u.agentID
	}
	if u.failedRef != "" {
		details.FailedRef = &u.failedRef
	}
	if u.stopped {
		// A failed mark or checkpoint write stopped the act pass before the
		// next removal: start-up recovery continues the undo (U2a step 2).
		deferred := true
		details.Deferred = &deferred
	}
	pe := packageErr(omnpkg.CodeImportRollbackIncomplete)
	for _, warning := range u.warnings {
		if warning.Code == packageCodePreviewStopUnconfirmed {
			// The incomplete envelope already carries a reason, not the
			// success envelope's warning list. Keep the preview warning visible.
			pe = packageErr(omnpkg.CodeImportRollbackIncomplete, "reason", warning.Message)
			break
		}
	}
	writePackageError(w, pe, packageUndoneDetails(details))
}

// answerNotStarted answers a rolling_back write that failed twice: nothing
// was removed (D8-15). The journal as it was read is written back, so the
// person can press Undo again; when even that fails and the journal on disk
// says rolling_back, start-up recovery finishes the undo (L-R, deferred).
func (u *packageUndoRun) answerNotStarted(w http.ResponseWriter, err error) {
	u.close()
	slog.Error("packages: rolling_back journal of an undo not written", "staging_id", u.id, "error", err)
	// The unfinished undo names its failed step in the answer and the audit
	// (CA ruling 84, b949d70): the undo-intent journal write.
	u.failedStep = packageUndoStepIntent
	details := gen.PackageImportUndoneDetails{StagingId: u.id, FailedStep: &u.failedStep}
	extra := map[string]string{"intent": "not_written"}
	if rerr := omnpkg.WriteJournal(u.dir, u.j); rerr != nil {
		slog.Error("packages: put the journal back after a failed undo intent", "staging_id", u.id, "error", rerr)
		if j, jerr := omnpkg.ReadJournal(u.dir); jerr == nil && j.State == omnpkg.JournalRollingBack {
			deferred := true
			details.Deferred, extra = &deferred, map[string]string{"deferred": "true"}
		}
	}
	u.audit("rollback_incomplete", nil, nil, extra)
	writePackageError(w, packageErr(omnpkg.CodeImportRollbackIncomplete), packageUndoneDetails(details))
}

// refuse answers an undo that changed nothing, with its audit entry.
func (u *packageUndoRun) refuse(w http.ResponseWriter, err error) {
	u.audit("refused", nil, nil, map[string]string{"code": packageAuditReason(err)})
	writePackageErr(w, "undo", err)
}

// audit writes the one package_import entry of this undo (B8R-22): the actor,
// the requested staging ID, the outcome and the refs removed and kept; no
// name, path, value or error text (B8R-30). Audit off or a failed write is
// said in the answer's warnings (CA ruling 70), never both.
func (u *packageUndoRun) audit(outcome string, removed []gen.PackageItemRow, kept []packageKeptRow, extra map[string]string) {
	fields := map[string]string{"request": "undo", "outcome": outcome, "staging_id": u.id,
		"removed_count": strconv.Itoa(len(removed)), "kept_count": strconv.Itoa(len(kept))}
	refs, ids := make([]string, 0, len(removed)), make([]string, 0, len(removed))
	for _, r := range removed {
		refs = append(refs, r.Ref)
		if r.NewId != nil {
			ids = append(ids, *r.NewId)
		}
	}
	if len(refs) > 0 {
		fields["removed"] = strings.Join(refs, ",")
	}
	if len(kept) > 0 {
		keptRefs := make([]string, 0, len(kept))
		for _, k := range kept {
			keptRefs = append(keptRefs, k.ref+"="+k.reason)
		}
		fields["kept"] = strings.Join(keptRefs, ",")
	}
	if u.failedStep != "" {
		fields["failed_step"] = u.failedStep
	}
	// CA ruling 114: the names of the credentials this undo deleted, sorted
	// and comma-joined; no key when none (names only, never values).
	if names := u.host.credentialsDeleted(); names != "" {
		fields["credentials_deleted"] = names
	}
	for k, v := range extra {
		fields[k] = v
	}
	if u.a.packageAuditOff() {
		u.warnings = append(u.warnings, packageWarning{Code: packageCodeAuditOff, Message: packageUndoAuditOffMessage})
		return
	}
	if err := u.a.packageAudit("import", u.actor, strings.Join(ids, ","), fields); err != nil {
		slog.Error("packages: audit of an import undo failed", "staging_id", u.id, "error", err)
		u.warnings = append(u.warnings, packageWarning{Code: packageCodeAuditFailed, Message: packageUndoAuditFailedMessage})
	}
}

const (
	// The audit warnings of the Undo answer (CA ruling 70); placeholders
	// until the frontend voice check gives the wording, as for the apply.
	packageUndoAuditOffMessage    = "Auditing is off on this install, so this undo was not written to the audit log."
	packageUndoAuditFailedMessage = "The undo is complete, but the audit log could not be written."

	// packageCodeReloadFailed is the undo answer's warning when the gateway
	// reload after removing agents failed or was not confirmed (CA ruling
	// 225); its message is the normal delete's activation message.
	packageCodeReloadFailed = "reload_failed"

	packageCodePreviewStopUnconfirmed = "workspace_preview_stop_unconfirmed"
	// packageUndoReloadFailedMessage is the reload_failed message when the
	// undo removed no agent but wrote agent records (CA ruling 229).
	packageUndoReloadFailedMessage = "The undo finished, but Omnipus could not refresh its agent list. Restart Omnipus to see the final state."
	// packageCodeSkillGrantNotRemoved is the undo answer's warning when the
	// second grant pass failed (CA ruling 226 point 3); Items are the skills.
	packageCodeSkillGrantNotRemoved = "skill_grant_not_removed"
	packageUndoSkillGrantMessage    = "The undo removed these skills, but an agent it kept may still list them. Remove them from that agent's skills."
)

// packageUndoStepIntent is details.failed_step when the undo-intent
// (rolling_back) journal write failed and nothing was removed.
const packageUndoStepIntent = "intent"
