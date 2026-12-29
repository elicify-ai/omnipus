// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_recovery.go: start-up recovery of unfinished imports (epic
// #1094 S1a T-5; spec revision 7 FR-062, "Start-up recovery"). It runs once
// at gateway start before the first roster load (gateway.go, before
// seedAndPersistAgentRoster), so nothing has loaded a half-imported agent.
// The decisions are omnpkg.RecoverImports'; this file is its store edge.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// bootRecoverImports runs start-up recovery on home. It never fails boot
// (FR-062): every failure is logged, the staging keeps its journal, and the
// next upload warns unfinished_import_found (FR-044). auditWrite is where the
// one audit entry per recovered import goes; nil opens the data folder's
// audit log for the run when cfg.Sandbox.AuditLog is on, and writes nothing
// when it is off.
//
// An agent an unfinished multi-agent import already published is removed
// through the one shared session store of home (agent.SharedSessionStoreFor),
// opened on first need before the roster and HTTP (B2A-16; Chief Architect
// ruling option (a)).
//
// The undo of an item that may be live runs through one boot Host per
// journal (newBootPackageHost, CA rulings 110, 116) over cfg, the boot
// config object, which its config writer changes together with config.json.
// opts name the config file (default home/config.json) and the credential
// store (default none).
func bootRecoverImports(ctx context.Context, home string, cfg *config.Config,
	auditWrite packageRecoveryAuditWrite, opts ...bootRecoveryOption,
) {
	deps := packageHostDeps{
		home:       home,
		configPath: filepath.Join(home, "config.json"),
		config:     func() *config.Config { return cfg },
	}
	for _, opt := range opts {
		opt(&deps)
	}
	deps.configWriter = bootConfigWriter(deps.configPath, cfg)
	recoverImportsWith(ctx, 1, home, cfg, deps, auditWrite, func() (systools.AgentSessionStore, error) {
		store, err := agent.SharedSessionStoreFor(cfg)
		if err != nil {
			return nil, err
		}
		return store, nil
	})
}

// bootRecoveryOption names a boot store of bootRecoverImports.
type bootRecoveryOption func(*packageHostDeps)

// withBootConfigPath names the config file the boot config was loaded from.
func withBootConfigPath(path string) bootRecoveryOption {
	return func(d *packageHostDeps) { d.configPath = path }
}

// withBootCredentials names the unlocked boot credential store.
func withBootCredentials(store *credentials.Store) bootRecoveryOption {
	return func(d *packageHostDeps) { d.creds = store }
}

// recoverImportsWith is bootRecoverImports with the recovery pass (1 before
// the roster, 2 before the listener; CA ruling 119), the Host deps of the
// undo (without journal folder and run, which HostFor adds per journal) and
// the session store the removal of a published agent uses.
func recoverImportsWith(ctx context.Context, pass int, home string, cfg *config.Config,
	hostDeps packageHostDeps, auditWrite packageRecoveryAuditWrite,
	sessions func() (systools.AgentSessionStore, error),
) (removedAgents []string, agentsWritten bool) {
	ops := &packageRecoveryOps{pass: pass, home: home, cfg: cfg, hostDeps: hostDeps, auditWrite: auditWrite, sessions: sessions}
	defer ops.close()
	rep := omnpkg.RecoverImports(ctx, filepath.Join(home, "backups", ".staging"), ops)
	for _, err := range rep.Errors {
		slog.Error("packages: start-up recovery step failed; it runs again at the next start", "pass", pass, "error", err)
	}
	// WARN when recovery finished or rolled back an import: the shipped
	// gateway.log_level is warn, and an operator must see that an interrupted
	// import was settled. Anything less stays at INFO.
	level := slog.LevelInfo
	if len(rep.Finished)+len(rep.RolledBack) > 0 {
		level = slog.LevelWarn
	}
	if n := len(rep.Finished) + len(rep.RolledBack) + len(rep.OrphansRemoved) + len(rep.Failed); n > 0 {
		slog.Log(ctx, level, "packages: start-up recovery", "pass", pass, "finished", rep.Finished, "rolled_back", rep.RolledBack,
			"orphans_removed", rep.OrphansRemoved, "failed", rep.Failed)
	}
	// CA ruling 229: any stored agent record a Host of this pass wrote (a
	// grant removed, a record put back).
	for _, h := range ops.hosts {
		if h.agentsWritten.Load() {
			agentsWritten = true
		}
	}
	return ops.removed, agentsWritten
}

// recoverImportsBeforeRoster runs start-up recovery on this gateway's home
// (FR-062). It returns an error only when ctx is already done; a recovery
// failure never aborts boot.
func (a *restAPI) recoverImportsBeforeRoster(ctx context.Context) error {
	return a.recoverImportsPass(ctx, 1)
}

// recoverImportsBeforeListener is start-up recovery pass 2 (CA rulings 115
// and 119; spec-b6 RQ2, BASE J3): once, after the gateway services and the
// REST API exist and before the HTTP listener accepts a request, the same
// recovery runs again with the running gateway, over every journal still
// unfinished after pass 1. A step that answered ErrNeedsRunningGateway at
// boot (a workspace delete, for example) can run now; a journal that fails
// again stays rollback_incomplete for the next start. There is no third
// pass. It never fails boot.
func (a *restAPI) recoverImportsBeforeListener(ctx context.Context) {
	if err := a.recoverImportsPass(ctx, 2); err != nil {
		slog.Warn("packages: start-up recovery pass 2 did not run", "error", err)
	}
}

// recoverImportsPass runs one start-up recovery pass on this gateway's home
// with the running gateway's Host deps. It returns an error only when ctx is
// already done.
func (a *restAPI) recoverImportsPass(ctx context.Context, pass int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	removed, agentsWritten := recoverImportsWith(ctx, pass, a.homePath, a.agentLoop.GetConfig(), runtimeDeps(a), func(agentID string, fields map[string]any) error {
		return a.packageAuditDetails("recovery", "", agentID, fields)
	}, func() (systools.AgentSessionStore, error) {
		if store := a.deleteCascadeStore(); store != nil {
			return store, nil
		}
		return nil, errors.New("no live session store")
	})
	// CA rulings 223 and 229: pass 2 runs after the first roster load, so
	// agent records it removed or wrote are stale in memory; the gateway
	// reloads once for the pass (after the normal delete's steps for removed
	// agents). Pass 1 runs before the roster, which then loads from disk.
	// The audit entries are already written (lead 07:50Z, no reorder): a
	// failed or unconfirmed reload is logged at Error.
	if pass == 2 && (len(removed) > 0 || agentsWritten) {
		if msg := reloadAfterAgentsChanged(a, removed); msg != "" {
			logsafeError("packages: start-up recovery changed agents but the gateway reload did not activate",
				"pass", pass, "agent_ids", removed, "message", msg)
		}
	}
	return nil
}

// bootImportsThenRoster is the boot order FR-062 requires: recovery, then the
// first roster load. The returned names are the recorded order.
func (a *restAPI) bootImportsThenRoster(ctx context.Context) ([]string, error) {
	if err := a.recoverImportsBeforeRoster(ctx); err != nil {
		return nil, err
	}
	return []string{"recover-imports", "roster"}, nil
}

// packageRecoveryOps is omnpkg.RecoveryOps over the agent store, the shared
// workspace join/leave and the audit log.
type packageRecoveryOps struct {
	// pass is the start-up recovery pass: 1 before the roster, 2 before the
	// listener (CA ruling 119).
	pass int
	home string
	cfg  *config.Config
	// hostDeps are the deps of the Host HostFor builds per journal.
	hostDeps packageHostDeps
	// hosts are the Hosts HostFor built, by staging ID, for the
	// credentials_deleted field of the audit entry (CA ruling 114).
	hosts      map[string]*packageHost
	auditWrite packageRecoveryAuditWrite
	logger     *audit.Logger // opened on first use when auditWrite is nil and audit is on
	// sessions returns the one shared session store, for removing an agent an
	// unfinished import already published (B2A-16).
	sessions func() (systools.AgentSessionStore, error)
	// removed are the agents this pass removed (RemoveAgentGuarded,
	// RemovePublished), for the reload of pass 2 (CA ruling 223).
	removed []string
}

var (
	_ omnpkg.RecoveryHosts       = (*packageRecoveryOps)(nil)
	_ omnpkg.AgentGuardedRemover = (*packageRecoveryOps)(nil)
)

// RemoveAgentGuarded is omnpkg.AgentGuardedRemover for start-up recovery of a
// person undo (CA rulings 196 item 3, 197): the live undo's one-hold removal
// (removeAgentGuarded) with the shared session store. No session runs before
// the roster, so none is stopped.
func (o *packageRecoveryOps) RemoveAgentGuarded(agentID, revision string, check func(live omnpkg.UndoParts) error) error {
	if err := agentstore.ValidateAgentID(agentID); err != nil {
		return err
	}
	if o.sessions == nil {
		return errors.New("no session store for removing an agent under the undo guard")
	}
	store, err := o.sessions()
	if err != nil {
		return fmt.Errorf("open the shared session store: %w", err)
	}
	if err = removeAgentGuarded(o.home, store, nil, agentID, revision, check, o.loginCleanup()); err != nil {
		return err
	}
	o.removed = append(o.removed, agentID)
	return nil
}

// HostFor is the Host for the undo of the journal in dir (CA ruling 116):
// the Host deps of o with dir as the journal folder and one new RunContext.
func (o *packageRecoveryOps) HostFor(dir string) omnpkg.Host {
	deps := o.hostDeps
	deps.journalDir = dir
	deps.run = &omnpkg.RunContext{}
	h := newBootPackageHost(deps)
	// A journal this cannot read gets no skip list: the grant pass then runs
	// as before the ruling, and RecoverImports reports the unreadable journal.
	if j, err := omnpkg.ReadJournal(dir); err == nil && j.UndoPolicy == omnpkg.UndoPerson {
		h.grantSkip, h.grantSkipped = recoveryGrantSkip(j)
	}
	if o.hosts == nil {
		o.hosts = map[string]*packageHost{}
	}
	o.hosts[filepath.Base(dir)] = h
	return h
}

// recoveryGrantSkip is CA ruling 226 for start-up recovery of a person
// undo: the agents recovery will try to remove under the guard (the ones
// personAgentStep approves: a baseline with parts, no kept agent item and no
// kept item it owns) are skipped by the skill removal's grant pass, and the
// skills the undo already removed (undone adds; their grant pass ran before
// the interruption) join the second pass that Audit runs when the undo is
// settled.
func recoveryGrantSkip(j omnpkg.JournalFile) (skip map[string]bool, removedSkills []string) {
	skip = map[string]bool{}
	for _, base := range j.AgentBaselines {
		if base.Parts == nil || recoveryAgentKept(j, base) {
			continue
		}
		skip[base.NewID] = true
	}
	for _, it := range j.Items {
		if it.Kind == omnpkg.ElementTypeSkill && it.Action == omnpkg.ItemActionAdd && it.State == omnpkg.ItemStateUndone {
			removedSkills = append(removedSkills, it.Target)
		}
	}
	return skip, removedSkills
}

// recoveryAgentKept reports that the journal already keeps agent base: a
// kept agent item for it, or a kept item its ref owns (holds_changed_item).
// The ref is personAgentRef's: agent:<source id>, else agent:<new id>.
func recoveryAgentKept(j omnpkg.JournalFile, base omnpkg.AgentBaseline) bool {
	src := j.AgentSources[base.NewID]
	if src == "" {
		src = base.SourceID
	}
	if src == "" {
		src = base.NewID
	}
	ref := omnpkg.ElementTypeAgent + ":" + src
	for _, it := range j.Items {
		if it.State != omnpkg.ItemStateKept {
			continue
		}
		if (it.Kind == omnpkg.ElementTypeAgent && it.Target == base.NewID) || (it.Owner == ref && it.Ref != ref) {
			return true
		}
	}
	return false
}

func (o *packageRecoveryOps) store() *agentstore.Store { return agentstore.New(o.home) }

func (o *packageRecoveryOps) membership() systools.WorkspaceMembershipOptions {
	cfg := o.cfg
	return systools.WorkspaceMembershipOptions{
		Home: o.home,
		SelfEdgeExcluded: func() map[string]bool {
			if cfg == nil {
				return nil
			}
			return cfg.SelfEdgeExcludeAgentIDSet()
		},
		DepthCeiling: func() int { return delegationDepthCeiling(cfg) },
	}
}

func (o *packageRecoveryOps) Published(agentID string) (bool, error) {
	if err := agentstore.ValidateAgentID(agentID); err != nil {
		return false, err
	}
	_, err := os.Stat(filepath.Join(o.store().Dir(), agentID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (o *packageRecoveryOps) Leave(wsID, agentID string) error {
	if packageT5.RecoveryLeave != nil {
		return packageT5.RecoveryLeave(wsID, agentID)
	}
	_, err := systools.LeaveWorkspaceTeam(o.membership(), wsID, agentID)
	return err
}

func (o *packageRecoveryOps) Join(wsID, agentID string) error {
	joined, err := systools.JoinWorkspaceTeam(o.membership(), wsID, agentID)
	if err != nil {
		return err
	}
	if !joined {
		return fmt.Errorf("agent %s is not a member of workspace %s after the re-join", agentID, wsID)
	}
	return nil
}

func (o *packageRecoveryOps) DiscardPending(agentID string) error {
	return o.store().DiscardPending(agentID)
}

// UnpublishAndDiscard turns the published record back into a pending one and
// discards it (FR-062: a committed import that cannot be re-joined). Safe
// only before the first roster load, which is the only time recovery runs.
func (o *packageRecoveryOps) UnpublishAndDiscard(agentID string) error {
	if err := agentstore.ValidateAgentID(agentID); err != nil {
		return err
	}
	dir := o.store().Dir()
	if err := os.Rename(filepath.Join(dir, agentID+".json"), filepath.Join(dir, agentID+".pending")); err != nil {
		return fmt.Errorf("unpublish %s: %w", agentID, err)
	}
	return o.store().DiscardPending(agentID)
}

// RemovePublished is omnpkg.PublishedRemover: an agent an unfinished
// multi-agent import already published is removed through the landed delete
// cascade with the shared session store (its chats, task assignments, team
// entries and delegation lines go with it), then the import's own files
// (B2A-16, B2A-18). No session runs before the roster, so none is stopped.
func (o *packageRecoveryOps) RemovePublished(agentID string) error {
	if err := agentstore.ValidateAgentID(agentID); err != nil {
		return err
	}
	if o.sessions == nil {
		return errors.New("no session store for removing a published agent")
	}
	store, err := o.sessions()
	if err != nil {
		return fmt.Errorf("open the shared session store: %w", err)
	}
	if _, err = removeImportedAgent(o.home, agentID, store, nil, o.loginCleanup()); err != nil {
		return err
	}
	o.removed = append(o.removed, agentID)
	return nil
}

// RemoveImportedFiles is omnpkg.ImportedFilesRemover: an agent an unfinished
// multi-agent import published and whose record is already deleted again
// loses only the import's own files, and its folder when that is then empty,
// by the live undo's rule (removeImportedFiles): files a person put there stay.
func (o *packageRecoveryOps) RemoveImportedFiles(agentID string) error {
	return removeImportedFiles(o.home, agentID)
}

func (o *packageRecoveryOps) PendingIDs() ([]string, error) {
	entries, err := os.ReadDir(o.store().Dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".pending"); ok && !e.IsDir() && agentstore.ValidateAgentID(id) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Audit writes the one recovery audit entry (J3) with the named leftovers
// in details.leftovers, capped by ListLeftovers, and their full number in
// details.leftover_count (CA rulings 105, 109, 80). No leftovers add
// neither key.
//
// A person undo settled as rolled_back first runs its second grant pass (CA
// ruling 226 point 3, removeSkippedGrants); a skill whose grant could not be
// removed is one more leftover, skill_grant:<slug> (logged at Error). An
// unsettled journal skips it: the next start continues the undo, and a write
// now would move the revision of an agent still to be removed.
func (o *packageRecoveryOps) Audit(outcome, agentID, stagingID, message string, leftovers []string) {
	if h := o.hosts[stagingID]; h != nil && outcome == string(omnpkg.JournalRolledBack) {
		for _, slug := range h.removeSkippedGrants() {
			leftovers = append(leftovers, packageLeftoverSkillGrant+slug)
		}
	}
	listed, count := omnpkg.ListLeftovers(leftovers)
	err := o.writeAudit(agentID, outcome, stagingID, message, listed, count)
	if err != nil {
		slog.Error("packages: audit of a recovered import failed", "agent_id", agentID, "staging_id", stagingID, "error", err)
	}
}

// packageLeftoverSkillGrant prefixes the recovery leftover of a removed
// skill whose grant a kept agent may still hold (CA ruling 80 code-prefix
// form): skill_grant:<slug>.
const packageLeftoverSkillGrant = "skill_grant:"

// packageRecoveryAuditWrite writes one recovery audit entry for agentID
// with the given details (outcome, staging_id, message, and the leftovers
// when there are any).
type packageRecoveryAuditWrite func(agentID string, fields map[string]any) error

func (o *packageRecoveryOps) writeAudit(agentID, outcome, stagingID, message string, listed []string, count int) error {
	fields := map[string]any{"outcome": outcome, "staging_id": stagingID, "message": message}
	if count > 0 {
		fields["leftovers"], fields["leftover_count"] = append([]string{}, listed...), count
	}
	// J3: the audit entry of a failed recovery names how many items the
	// journal holds (item_count). Only a failed journal is written with
	// rollback_incomplete or committed; it stays in its staging folder, so
	// its items are read back from there. An agents-only journal adds none.
	if outcome == string(omnpkg.JournalRollbackIncomplete) || outcome == string(omnpkg.JournalCommitted) {
		if n := o.journalItemCount(stagingID); n > 0 {
			fields["item_count"] = n
		}
	}
	// CA ruling 119: an entry written by pass 2 says so.
	if o.pass == 2 {
		fields["pass"] = 2
	}
	// CA ruling 114: the credentials this recovery's undo deleted, names only.
	if names := o.hosts[stagingID].credentialsDeleted(); names != "" {
		fields["credentials_deleted"] = names
	}
	if o.auditWrite != nil {
		return o.auditWrite(agentID, fields)
	}
	if packageT5.AuditWrite != nil {
		seam := map[string]any{"outcome": outcome, "staging_id": stagingID}
		if count > 0 {
			seam["leftovers"], seam["leftover_count"] = fields["leftovers"], count
		}
		strs, err := packageAuditStrings(seam)
		if err != nil {
			return err
		}
		return packageT5.AuditWrite("recovery", strs)
	}
	lg, err := o.auditLogger()
	if err != nil {
		return err
	}
	if lg == nil {
		slog.Info("packages: audit entry not written: audit log is off", "operation", "recovery")
		return nil
	}
	return writePackageAuditDetails(lg, "recovery", "", agentID, fields)
}

// auditLogger opens the audit log on first use. It is nil while audit logging
// is off.
func (o *packageRecoveryOps) auditLogger() (*audit.Logger, error) {
	if o.cfg == nil || !o.cfg.Sandbox.AuditLog {
		return nil, nil //nolint:nilnil // audit logging is off, see above
	}
	if o.logger == nil {
		l, err := audit.NewLogger(audit.LoggerConfig{
			Dir: filepath.Join(o.home, "system"), RedactEnabled: true, AuditLogRequested: true, RetentionDays: 90,
		})
		if err != nil {
			return nil, fmt.Errorf("open audit log: %w", err)
		}
		o.logger = l
	}
	return o.logger, nil
}

// loginCleanup is the clean-up of an agent's website logins. No person ends
// their approvals here. Without an audit log it cleans up all the same.
func (o *packageRecoveryOps) loginCleanup() systools.AgentCleanup {
	lg, err := o.auditLogger()
	if err != nil {
		slog.Error("packages: approvals of website logins that end now get no audit entry", "error", err)
	}
	return systools.WebsiteLoginCleanup(o.hostDeps.creds, o.home, lg, "", "")
}

// journalItemCount is the number of items in the journal of stagingID, read
// from its staging folder; 0 when the journal cannot be read (logged, the
// audit entry is still written without item_count).
func (o *packageRecoveryOps) journalItemCount(stagingID string) int {
	j, err := omnpkg.ReadJournal(filepath.Join(o.home, "backups", ".staging", stagingID))
	if err != nil {
		slog.Warn("packages: recovery audit without item_count: journal not readable",
			"staging_id", stagingID, "error", err)
		return 0
	}
	return len(j.Items)
}

func (o *packageRecoveryOps) close() {
	if o.logger == nil {
		return
	}
	if err := o.logger.Close(); err != nil {
		slog.Warn("packages: close start-up recovery audit log", "error", err)
	}
}
