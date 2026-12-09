package gateway

// The skills start-up step (skills spec r15 §8.5, S-7.13–S-7.14): §9.3
// recovery of interrupted changes, then §8.2 SyncBuiltins (the shipped
// built-ins replace the old boot-time seeding), then §8.4 retirement — inside
// loadConfigAndProvider right after seedAndPersistAgentRoster, before any
// agent is built, so the first live instance never holds a retired grant.
// The facts are kept in skillsBootReport and replayed through the real audit
// logger once it exists (initializeAgentLoop, right after NewAgentLoop wires
// it) — replayBootSkillAudit.

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/skillperm"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// skillsBootReport keeps this start's SyncReport so the audit replay at the
// wiring point can emit it (§8.5 audit-delivery rule). One-shot per start:
// the replay clears it.
var skillsBootReport skills.SyncReport

// errSkillSecretStoreMissing is the secret check's answer when the gateway
// has no credential store to read: the check cannot run, so every skill change
// is refused SECRET_CHECK_UNAVAILABLE (§7.4 fail closed).
var errSkillSecretStoreMissing = errors.New("credential store not available")

// wireSkillSecretCheck connects the skills save check (§7.4) to the gateway's
// credential store. A nil store fails closed: the provider answers an error, so
// SECRET_CHECK_UNAVAILABLE fires instead of an unchecked commit.
func wireSkillSecretCheck(store *credentials.Store) {
	if store == nil {
		skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
			return nil, errSkillSecretStoreMissing
		}
		return
	}
	skills.SecretValuesProvider = store.SensitiveNamedValues
}

// bootSkills is the start-up step (§8.5). It never stops the gateway: the
// caller logs a returned error and the step is retried at the next start.
// The report carries everything that did happen, even when an error is
// returned.
func bootSkills(cfg *config.Config, homePath string) (skills.SyncReport, error) {
	root := filepath.Join(homePath, "skills")
	var errs []error
	if err := skills.RecoverInterrupted(root, skills.SkillHistoryRoot(root)); err != nil {
		errs = append(errs, fmt.Errorf("recover interrupted skill changes: %w", err))
	}
	editor := newSkillGrantEditor(agentstore.New(homePath), cfg)
	report, err := skills.SyncBuiltins(root, editor)
	if err != nil {
		errs = append(errs, fmt.Errorf("sync built-in skills: %w", err))
	}
	if err := skills.RetireBuiltins(root, editor, &report); err != nil {
		errs = append(errs, fmt.Errorf("retire built-in skills: %w", err))
	}
	for i := range report.Retired {
		report.Retired[i].AgentsChanged = editor.agentsChanged(report.Retired[i].Slug)
	}
	if err := bindBuiltinGrants(root, agentstore.New(homePath), cfg); err != nil {
		errs = append(errs, fmt.Errorf("bind built-in skill grants: %w", err))
	}
	skillsBootReport = report
	return report, errors.Join(errs...)
}

// bindBuiltinGrants binds every unbound grant of a current built-in to the
// built-in's identity stamp, in each stored agent record and in the
// in-memory roster (UAT-1 F-5). It runs after SyncBuiltins, because the
// roster is seeded and saved before the built-ins are installed on a fresh
// home, so those first saves find no folder and leave the grants unbound
// (§5.13a: an absent name persists unbound). Only built-ins are bound here:
// their names are reserved and their stamps survive every sync, so a binding
// can never land on a skill the grant was not made for. A user-skill grant
// saved while its folder was absent stays unbound (SD-30).
func bindBuiltinGrants(root string, store *agentstore.Store, cfg *config.Config) error {
	agents, skipped, err := store.List()
	if err != nil {
		return err
	}
	var errs []error
	if len(skipped) > 0 {
		errs = append(errs, fmt.Errorf("agent records that could not be read keep unbound built-in grants: %v", skipped))
	}
	lockErr := skills.WithMutationLock(root, func() error {
		for i := range agents {
			if err := bindAgentBuiltinGrants(root, store, cfg, &agents[i]); err != nil {
				errs = append(errs, err)
			}
		}
		return nil
	})
	if lockErr != nil {
		errs = append(errs, lockErr)
	}
	return errors.Join(errs...)
}

// bindAgentBuiltinGrants binds one stored agent's unbound built-in grants on
// disk and, when cfg is set, in the in-memory roster.
func bindAgentBuiltinGrants(root string, store *agentstore.Store, cfg *config.Config, a *config.AgentConfig) error {
	var names []string
	for _, name := range a.Skills {
		if !skills.IsBuiltin(name) {
			continue
		}
		if _, bound := a.SkillGrants[skills.SkillKey(name)]; bound {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	bindings, err := skills.BindGrants(root, names)
	if err != nil {
		return fmt.Errorf("agent %q: %w", a.ID, err)
	}
	added, err := store.AddSkillBindings(a.ID, bindings)
	if err != nil {
		return err
	}
	if cfg != nil && len(added) > 0 {
		addGrantsInMemory(cfg, a.ID, added)
	}
	return nil
}

// addGrantsInMemory adds bindings to the in-memory roster entry of agentID
// for keys it does not hold yet.
func addGrantsInMemory(cfg *config.Config, agentID string, added map[string]string) {
	for i := range cfg.Agents.List {
		a := &cfg.Agents.List[i]
		if a.ID != agentID {
			continue
		}
		for key, gen := range added {
			if _, bound := a.SkillGrants[key]; bound {
				continue
			}
			if a.SkillGrants == nil {
				a.SkillGrants = map[string]string{}
			}
			a.SkillGrants[key] = gen
		}
	}
}

// replayBootSkillAudit emits the boot report's facts (skill.builtin_updated,
// skill.builtin_retired, skill.builtin_retired_kept — §5.12) through the
// normal audit path. A nil logger means audit is disabled by the operator:
// nothing is emitted and nothing is counted. A failed write is counted on
// the audit-degraded counter (one per lost event) and returned; it never
// undoes what the start-up step did.
func replayBootSkillAudit(report skills.SyncReport, l *audit.Logger) error {
	if l == nil {
		return nil
	}
	now := time.Now().UTC()
	var entries []*audit.Entry
	for _, out := range report.Updated {
		entries = append(entries, &audit.Entry{
			Timestamp: now, Event: audit.EventSkillBuiltinUpdated, Decision: audit.DecisionAllow,
			Details: map[string]any{"slug": out.Slug, "old_revision": out.OldRev, "new_revision": out.NewRev},
		})
	}
	for _, out := range report.Retired {
		if out.Kept {
			entries = append(entries, &audit.Entry{
				Timestamp: now, Event: audit.EventSkillBuiltinRetiredKept, Decision: audit.DecisionAllow,
				Details: map[string]any{"slug": out.Slug},
			})
			continue
		}
		agents := out.AgentsChanged
		if agents == nil {
			agents = []string{}
		}
		entries = append(entries, &audit.Entry{
			Timestamp: now, Event: audit.EventSkillBuiltinRetired, Decision: audit.DecisionAllow,
			Details: map[string]any{"slug": out.Slug, "folder_deleted": out.FolderDeleted, "agents_changed": agents},
		})
	}
	var errs []error
	for _, entry := range entries {
		if err := l.Log(entry); err != nil {
			audit.IncSkipped("skills_boot", audit.DecisionAllow)
			slog.Error("gateway: skills start-up audit line lost", "event", entry.Event, "slug", entry.Details["slug"], "error", err)
			errs = append(errs, fmt.Errorf("%s %v: %w", entry.Event, entry.Details["slug"], err))
		}
	}
	return errors.Join(errs...)
}

// skillGrantEditor is the gateway's skills.GrantEditor (§8.2): it removes a
// name (by skill key) from every agent's grant list — in each stored record
// through agentstore.RemoveSkillGrant (which changes only that grant and
// takes no skills mutation lock, so it is safe under the lock the caller
// holds) and, when cfg is set, in the in-memory roster. It remembers which
// agents changed per name for the start-up report.
type skillGrantEditor struct {
	store *agentstore.Store
	cfg   *config.Config
	// skip names stored agents RemoveGrant leaves alone. Only a person undo
	// sets it (packageHost.grantSkip, CA ruling 226): the agents it is about
	// to remove under its guard keep the grant until their record goes, so
	// the undo never writes an agent record before checking it. nil for every
	// other caller.
	skip map[string]bool

	mu      sync.Mutex
	changed map[string]map[string]struct{}
}

func newSkillGrantEditor(store *agentstore.Store, cfg *config.Config) *skillGrantEditor {
	return &skillGrantEditor{store: store, cfg: cfg, changed: map[string]map[string]struct{}{}}
}

// newDeleteGrantEditor is the grant editor both skill-delete paths (REST
// DELETE and edit_skill action=delete) hand to the pipeline: founder Q-S3's
// best-effort removal from every stored agent record. Live in-memory agents
// keep the row until their next persist; SD-30 makes it inert meanwhile.
func newDeleteGrantEditor(homePath string) *skillGrantEditor {
	return newSkillGrantEditor(agentstore.New(homePath), nil)
}

// RemoveGrant implements skills.GrantEditor. Idempotent.
func (e *skillGrantEditor) RemoveGrant(name string) error {
	key := skills.SkillKey(name)
	agents, skipped, err := e.store.List()
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range agents {
		if e.skip[a.ID] {
			continue
		}
		changed, err := e.store.RemoveSkillGrant(a.ID, name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if changed {
			e.record(key, a.ID)
		}
	}
	if len(skipped) > 0 {
		errs = append(errs, fmt.Errorf("agent records that could not be read keep their %q grant: %v", name, skipped))
	}
	if e.cfg != nil {
		for i := range e.cfg.Agents.List {
			if removeGrantInMemory(&e.cfg.Agents.List[i], key) {
				e.record(key, e.cfg.Agents.List[i].ID)
			}
		}
	}
	return errors.Join(errs...)
}

func (e *skillGrantEditor) record(key, agentID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.changed[key] == nil {
		e.changed[key] = map[string]struct{}{}
	}
	e.changed[key][agentID] = struct{}{}
}

// agentsChanged returns the sorted ids whose grant for name was removed.
func (e *skillGrantEditor) agentsChanged(name string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	ids := make([]string, 0, len(e.changed[skills.SkillKey(name)]))
	for id := range e.changed[skills.SkillKey(name)] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// removeGrantInMemory drops key from one in-memory agent config.
func removeGrantInMemory(a *config.AgentConfig, key string) bool {
	changed := false
	kept := a.Skills[:0:0]
	for _, granted := range a.Skills {
		if skills.SkillKey(granted) == key {
			changed = true
			continue
		}
		kept = append(kept, granted)
	}
	a.Skills = kept
	if _, bound := a.SkillGrants[key]; bound {
		changed = true
		delete(a.SkillGrants, key)
	}
	return changed
}

// healSkillPolicyMaps runs the C-2 skill-map self-heal through the one
// config.json writer (after the built-in sync) and adds the healed keys to
// the in-memory config. It never stops the gateway: a failure is logged at error
// level and the heal runs again at the next start (its record of known
// built-ins is only grown after config.json is written).
func healSkillPolicyMaps(cfg *config.Config, _, configPath string) {
	policies, visibility, err := skillperm.HealConfigFile(configPath)
	if err != nil {
		logsafeError("gateway: skill permission self-heal did not finish; it runs again at the next start", "error", err)
		return
	}
	if cfg == nil {
		return
	}
	cfg.Sandbox.SkillPolicies = config.ApplyHealedSkillKeys(cfg.Sandbox.SkillPolicies, policies)
	cfg.Sandbox.SkillVisibility = config.ApplyHealedSkillKeys(cfg.Sandbox.SkillVisibility, visibility)
}
