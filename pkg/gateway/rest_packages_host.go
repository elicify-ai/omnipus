// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_host.go — the gateway's one implementation of omnpkg.Host
// (epic #1094 landing 1, base S4; Chief Architect ruling F2): the services a
// kind of bundle item may use, for requests and at boot for start-up
// recovery. It names no kind.
//
// The read side (Home, RunningConfig, AgentRecord, AgentHomeDir,
// IsBuiltinSkill, IsCoreAgent) is built; a write method that is not built
// yet answers not_built (errPackageNotBuilt).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// errPackageNotBuilt is the answer of a Host method that is not built yet.
var errPackageNotBuilt = &omnpkg.PackageError{Code: omnpkg.CodeNotBuilt}

// packageHost is omnpkg.Host over named deps: the running gateway's
// (newPackageHost, runtimeDeps) or the boot deps (newBootPackageHost). actor
// is the audit actor of the request ("" at boot).
type packageHost struct {
	d     packageHostDeps
	actor string
	run   *omnpkg.RunContext
	// checkpoint persists the import journal with the loop's current items
	// (S8 W2); set by the apply's loop, nil outside an apply.
	checkpoint func() error
	// onWorkspaceDeleteWarning sends live Undo warnings back to the person.
	onWorkspaceDeleteWarning func(string)
	// chain is the apply's workspace revision chain (CA ruling 164), set by
	// the apply's loop; nil outside an apply.
	chain packageWorkspaceChain
	// credsMu guards credsDeleted: every name a done DeleteCredentials made
	// absent, for the undo audit (CA ruling 114).
	credsMu      sync.Mutex
	credsDeleted map[string]bool
	// grantSkip is set only by a person undo, live and at start-up recovery
	// (CA ruling 226): the agents it decided to remove and approved.
	// RemoveSkillGrants leaves their records alone; grantSkipped are the
	// skill slugs whose grants were removed with that skip, for the undo's
	// second pass after the agent pass. nil outside a person undo.
	grantSkip    map[string]bool
	grantMu      sync.Mutex
	grantSkipped []string
	// agentsWritten is set when this Host wrote a stored agent record: a
	// grant removed, a record put back or changed (CA ruling 229). The undo
	// then reloads the gateway once, so the live agent list shows the
	// records as stored.
	agentsWritten atomic.Bool
}

// markAgentsWritten records that a stored agent record was (or may have
// been) written through this Host. Safe on a nil Host.
func (h *packageHost) markAgentsWritten() {
	if h != nil {
		h.agentsWritten.Store(true)
	}
}

// rememberSkippedGrant records slug for the second pass (once).
func (h *packageHost) rememberSkippedGrant(slug string) {
	h.grantMu.Lock()
	defer h.grantMu.Unlock()
	if !slices.Contains(h.grantSkipped, slug) {
		h.grantSkipped = append(h.grantSkipped, slug)
	}
}

// removeSkippedGrants is the person undo's second pass (CA ruling 226 point
// 3): every skill whose grants RemoveSkillGrants removed with the skip list
// loses its grant once more, from every stored agent, so an agent the undo
// kept holds no grant to a removed skill. It returns the slugs whose removal
// failed, each with its error logged at Error; a removed agent is simply no
// longer there.
func (h *packageHost) removeSkippedGrants() []string {
	h.grantMu.Lock()
	slugs := slices.Clone(h.grantSkipped)
	h.grantMu.Unlock()
	var failed []string
	for _, slug := range slugs {
		editor := newDeleteGrantEditor(h.deps().home)
		err := editor.RemoveGrant(slug)
		if len(editor.agentsChanged(slug)) > 0 {
			h.markAgentsWritten()
		}
		if err != nil {
			logsafeError("packages: undo could not remove a removed skill's grant from a kept agent",
				"skill", slug, "error", err)
			failed = append(failed, slug)
		}
	}
	return failed
}

var _ omnpkg.Host = (*packageHost)(nil)

// newPackageHost is the one way a request builds its Host over the running
// gateway: actor is the audit actor ("" when none), run the facts of the
// request (nil when the caller has none).
func (a *restAPI) newPackageHost(actor string, run *omnpkg.RunContext) *packageHost {
	return &packageHost{d: runtimeDeps(a), actor: actor, run: run}
}

// deps is the Host's named deps (runtime or boot).
func (h *packageHost) deps() packageHostDeps {
	return h.d
}

// Home is the gateway's data directory ($OMNIPUS_HOME).
func (h *packageHost) Home() string  { return h.deps().home }
func (h *packageHost) Actor() string { return h.actor }

// ConfigPath is the file the config writer of this Host writes.
func (h *packageHost) ConfigPath() string { return h.deps().configPath }

// RunningConfig is the running config object (the agent loop's, or at boot
// the boot config); it never reads config.json (ADR D-E4 layer 1).
func (h *packageHost) RunningConfig() *config.Config { return h.deps().runningConfig() }

// UpdateConfig changes the config through the deps' one config writer: the
// gateway's (packageUpdateConfig) or at boot bootConfigWriter. The undo of an
// added connector calls it after taking the connector out of the stored agent
// records, so those count as written.
func (h *packageHost) UpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	w := h.deps().configWriter
	if w == nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errors.New("update config: no config writer")
	}
	h.markAgentsWritten()
	return w(fn)
}

// packageUpdateConfig is the running gateway's config writer for the Host
// (safeUpdateConfigJSON under configMu). fn changes a typed copy decoded
// from config.json; only the keys fn changed are written back into the raw
// file, so every other key (stored secrets included) stays byte for byte
// as it was. Persistence (I29, B4 R8): done when saved, even when the
// in-memory refresh after the save failed (that error is returned too);
// none when fn or any step before the write failed; unknown when the write
// itself failed and config.json no longer has its old bytes.
func (a *restAPI) packageUpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	var before []byte
	beforeWrite := false
	err := a.safeUpdateConfigJSON(func(raw map[string]any) error {
		b, rerr := os.ReadFile(a.configPath())
		if rerr != nil {
			beforeWrite = true
			return fmt.Errorf("read config: %w", rerr)
		}
		before = b
		if perr := patchConfigTyped(raw, fn); perr != nil {
			beforeWrite = true
			return perr
		}
		return nil
	})
	var refresh *configRefreshError
	switch {
	case err == nil:
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
	case errors.As(err, &refresh):
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, err
	case beforeWrite || before == nil:
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	// The refusal checks or the atomic write failed: compare the file.
	if now, rerr := os.ReadFile(a.configPath()); rerr == nil && bytes.Equal(now, before) {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceUnknown}, err
}

// patchConfigTyped runs fn on a typed copy of the raw config.json map and
// writes back into raw only the keys whose JSON value fn changed (nested
// objects key by key; any other value whole; a key fn removed is
// deleted). Secret fields marshal as a placeholder on both sides, so fn
// cannot write one through this path, and an unchanged one is never
// touched.
func patchConfigTyped(raw map[string]any, fn func(*config.Config) error) error {
	src, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	var cfg config.Config
	if err = json.Unmarshal(src, &cfg); err != nil {
		return fmt.Errorf("decode config: %w", err)
	}
	before, err := packageConfigMap(&cfg)
	if err != nil {
		return err
	}
	if err = fn(&cfg); err != nil {
		return err
	}
	after, err := packageConfigMap(&cfg)
	if err != nil {
		return err
	}
	patchConfigMap(raw, before, after)
	return nil
}

func packageConfigMap(cfg *config.Config) (map[string]any, error) {
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode typed config: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("decode typed config: %w", err)
	}
	return m, nil
}

// patchConfigMap applies the difference between before and after to raw.
func patchConfigMap(raw, before, after map[string]any) {
	for k, av := range after {
		bv, had := before[k]
		if had && reflect.DeepEqual(av, bv) {
			continue
		}
		am, aok := av.(map[string]any)
		bm, bok := bv.(map[string]any)
		rm, rok := raw[k].(map[string]any)
		if had && aok && bok && rok {
			patchConfigMap(rm, bm, am)
			continue
		}
		raw[k] = av
	}
	for k := range before {
		if _, kept := after[k]; !kept {
			delete(raw, k)
		}
	}
}

// packageMCPReconcileTimeout bounds one ReconcileMCP pass; the REST MCP
// routes use the same 20 seconds for their live reconcile.
//
// Test seam, production value is 20 s (CA ruling 120 addendum): only tests
// assign it, each restores it with t.Cleanup, and none of them runs in
// parallel.
var packageMCPReconcileTimeout = 20 * time.Second

// ReconcileMCP runs one live reconcile of the running MCP manager against
// the running config (AgentLoop.ReconcileMCP, as the REST MCP routes do
// after their config write): servers configured and enabled are connected
// and their tools registered, the others are disconnected and their tools
// removed. A server that fails to connect is not an error of the pass; it
// shows as that server's live status. The error is the pass's own failure
// (timeout, discovery misconfiguration).
//
// At boot (no mcp in the deps), and on a gateway with no running agent
// loop, it does nothing and returns nil (CA rulings 103 point 4, 110, 113,
// 115): no MCP server runs, and MCP starts later from the config the
// recovery left (AgentLoop.Run).
func (h *packageHost) ReconcileMCP() error {
	reconcile := h.deps().mcp
	if reconcile == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), packageMCPReconcileTimeout)
	defer cancel()
	if err := reconcile(ctx); err != nil {
		return fmt.Errorf("reconcile mcp: %w", err)
	}
	return nil
}

// errPackageNoCredentialStore answers a credential method when the gateway
// runs without a credential store.
var errPackageNoCredentialStore = errors.New("package host: no credential store")

// CredentialNames lists the names in the running credential store
// (Store.List), never a value. The result is a set; its order is not
// promised (CA ruling 113).
func (h *packageHost) CredentialNames() ([]string, error) {
	store := h.deps().creds
	if store == nil {
		return nil, errPackageNoCredentialStore
	}
	names, err := store.List()
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	return names, nil
}

// DeleteCredentials makes the named credentials absent from the running
// credential store, one Store.Delete per distinct name (CA ruling 113): a
// name already missing counts as removed, a name that the stored settings
// still use stays and is no error (the settings are locked from that check to
// the last deletion), a repeated name is handled once,
// an empty list writes nothing and answers none. Done when every named
// credential is absent afterwards, even if this call removed none. A
// program-owned name stops the call with the store's ProgramOwnedError, as
// any other store error does: none when nothing was removed before it,
// unknown when some names were already removed (partial batch, not ruled;
// the caller treats anything but done as left for all names).
func (h *packageHost) DeleteCredentials(names []string) (omnpkg.WriteResult, error) {
	if len(names) == 0 {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, nil
	}
	store := h.deps().creds
	if store == nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, errPackageNoCredentialStore
	}
	if api := h.deps().api; api != nil {
		api.configMu.Lock()
		defer api.configMu.Unlock()
	}
	used, err := mcp.StoredSecretNames(h.deps().configPath)
	if err != nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, fmt.Errorf("find out which credentials are still used: %w", err)
	}
	seen := make(map[string]bool, len(names))
	removed := 0
	for _, name := range names {
		if seen[name] || slices.Contains(used, name) {
			continue
		}
		seen[name] = true
		err = store.Delete(name)
		var missing *credentials.NotFoundError
		switch {
		case err == nil:
			removed++
		case errors.As(err, &missing):
			// Already absent: counts as removed (CA ruling 113).
		default:
			persistence := omnpkg.PersistenceNone
			if removed > 0 {
				persistence = omnpkg.PersistenceUnknown
			}
			return omnpkg.WriteResult{Persistence: persistence}, fmt.Errorf("delete credential %q: %w", name, err)
		}
	}
	h.credsMu.Lock()
	if h.credsDeleted == nil {
		h.credsDeleted = make(map[string]bool, len(seen))
	}
	for name := range seen {
		h.credsDeleted[name] = true
	}
	h.credsMu.Unlock()
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}

// credentialsDeleted is the audit value of every name a done
// DeleteCredentials of this Host made absent: sorted and comma-joined, ""
// when none (CA ruling 114; the caller then omits the field). Names only,
// never a value.
func (h *packageHost) credentialsDeleted() string {
	if h == nil {
		return ""
	}
	h.credsMu.Lock()
	defer h.credsMu.Unlock()
	names := make([]string, 0, len(h.credsDeleted))
	for name := range h.credsDeleted {
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, ",")
}

// CredentialInUse reports whether the running config references name
// (credentials.ReferencedNames, the names-only walk shared with
// pkg/credentials; CA ruling 51 G1, ruling 106): it never touches the store
// and never resolves a value. On any error it answers in use with the
// error, so a failed check never frees a credential.
func (h *packageHost) CredentialInUse(name string) (bool, error) {
	cfg := h.deps().runningConfig()
	if cfg == nil {
		return true, errors.New("credential in use: no running config")
	}
	names, err := credentials.ReferencedNames(cfg)
	if err != nil {
		return true, fmt.Errorf("credential in use: %w", err)
	}
	return slices.Contains(names, name), nil
}

// AgentRecord and AgentHomeDir are the landed export rules: they delegate to
// packageExportSource, never a copy (a bad or unknown ID is agent_not_found).
// At boot (no running gateway) they call the same rules over the boot home
// and config (packageAgentRecordAt, packageAgentHomeDirAt; CA rulings 115,
// 117).
func (h *packageHost) AgentRecord(id string) ([]byte, error) {
	d := h.deps()
	if d.api == nil && d.config != nil {
		_, record, err := packageAgentRecordAt(d.home, id)
		return record, err
	}
	return (&packageExportSource{a: d.api}).AgentRecord(id)
}

func (h *packageHost) AgentHomeDir(id string) (string, error) {
	d := h.deps()
	if d.api == nil && d.config != nil {
		return packageAgentHomeDirAt(d.runningConfig(), id)
	}
	return (&packageExportSource{a: d.api}).AgentHomeDir(id)
}

// IsBuiltinSkill reports a skill shipped in this binary (skills.IsBuiltin,
// case-insensitive by skill key).
func (h *packageHost) IsBuiltinSkill(slug string) bool { return skills.IsBuiltin(slug) }

// IsCoreAgent is the landed export rule (B6 r4 RQ1): it delegates to
// packageExportSource.IsCoreAgent, never a copy; at boot to the same rule
// over the boot config (packageIsCoreAgentIn).
func (h *packageHost) IsCoreAgent(id string) bool {
	d := h.deps()
	if d.api == nil && d.config != nil {
		return packageIsCoreAgentIn(d.runningConfig(), id)
	}
	return (&packageExportSource{a: d.api}).IsCoreAgent(id)
}

// RemoveSkillGrants removes slug from every stored agent's grants through
// the existing skill-delete grant editor (newDeleteGrantEditor, as REST
// DELETE and edit_skill delete use it). Persistence (I29): done when at
// least one record was written and nothing failed; none when no record
// held the grant and nothing failed, or when it failed before any write;
// unknown when some records were written and others failed.
//
// Under a person undo (grantSkip set, CA ruling 226) the agents the undo is
// about to remove keep the grant until their record goes, and slug is
// remembered for the undo's second pass (removeSkippedGrants).
func (h *packageHost) RemoveSkillGrants(slug string) (omnpkg.WriteResult, error) {
	editor := newDeleteGrantEditor(h.deps().home)
	if len(h.grantSkip) > 0 {
		editor.skip = h.grantSkip
		h.rememberSkippedGrant(slug)
	}
	err := editor.RemoveGrant(slug)
	changed := len(editor.agentsChanged(slug)) > 0
	if changed {
		h.markAgentsWritten()
	}
	switch {
	case err == nil && changed:
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
	case err == nil, !changed:
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceUnknown}, err
}

// Run returns the facts of this request, or at boot the one RunContext of
// the deps; never nil (r3 I1). A request Host without a run answers an empty
// one.
func (h *packageHost) Run() *omnpkg.RunContext {
	if h.run == nil {
		return &omnpkg.RunContext{}
	}
	return h.run
}

// Checkpoint persists the journal with the current state of every item of
// the run, it included: a kind's Write changes its own item in place, so the
// journal the loop writes already carries it (S8 W2). With a journal folder
// in the deps (start-up recovery) it replaces the journal item with the same
// ref and phase by it (journalCheckpoint). Otherwise it answers not_built.
func (h *packageHost) Checkpoint(it *omnpkg.JournalItem) error {
	if h.checkpoint != nil {
		return h.checkpoint()
	}
	if dir := h.deps().journalDir; dir != "" {
		return journalCheckpoint(dir, it)
	}
	return errPackageNotBuilt
}

// Workspaces returns the workspace services (rest_packages_host_workspace.go).
func (h *packageHost) Workspaces() omnpkg.WorkspaceAccess {
	wa := &packageWorkspaceAccess{d: h.d, actor: h.actor, onDeleteWarning: h.onWorkspaceDeleteWarning}
	if h.chain != nil {
		return &packageChainedWorkspaceAccess{packageWorkspaceAccess: wa, chain: h.chain}
	}
	return wa
}
