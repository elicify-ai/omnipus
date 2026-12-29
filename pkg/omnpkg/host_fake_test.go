package omnpkg_test

// host_fake_test.go — a fake omnpkg.Host for kind tests (epic #1094 landing
// 1, base spec Part 5 INTERFACE DONE item 6). Until BASE DONE the lanes build
// and test their kinds directly against it, without the real loops. BE1 owns
// this file; a lane that needs another fake service asks BE1.
//
// It is a recording double with in-memory private files. Home and the CA154
// TempDir scratch root use real t.TempDir folders, so pipeline rename is real.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// fakeTargets is a map-backed omnpkg.TargetLookup.
type fakeTargets map[string]string

func (f fakeTargets) TargetOf(ref string) (string, bool) {
	id, ok := f[ref]
	return id, ok
}

// fakeWorkspaces is a recording omnpkg.WorkspaceAccess.
type fakeWorkspaces struct {
	mu            sync.Mutex
	Deleted       []string // ids passed to DeleteWorkspace
	Created       []string // ids passed to WorkspaceCreated
	DeleteErr     error
	DeleteOutcome omnpkg.WorkspaceDeleteOutcome
	MemberErr     map[string]error // agent id → TeamMemberCheck answer
	Workers       map[string]bool  // agent id → IsWorkerAgent
	DepthCeiling  int
	DelegationErr error

	Manifests [][]string          // cleanup manifest of each DeleteWorkspace call
	Guards    []*omnpkg.UndoGuard // guard of each DeleteWorkspace call (nil under automatic)
	Revisions map[string]string   // workspace id → live combined revision (JoinWorkspaceTeam)
	Joined    []string            // "<workspace>/<agent>" of each successful join
}

func (f *fakeWorkspaces) TeamMemberCheck(agentID string) error { return f.MemberErr[agentID] }

func (f *fakeWorkspaces) IsWorkerAgent(agentID string) bool { return f.Workers[agentID] }

func (f *fakeWorkspaces) DelegationDepthCeiling() int { return f.DepthCeiling }

// ValidateDelegation keeps the lines whose two ends are in team.
func (f *fakeWorkspaces) ValidateDelegation(team map[string]bool, edges []workspace.DelegationEdge) ([]workspace.DelegationEdge, error) {
	if f.DelegationErr != nil {
		return nil, f.DelegationErr
	}
	var kept []workspace.DelegationEdge
	for _, e := range edges {
		if team[e.FromAgent] && team[e.ToAgent] {
			kept = append(kept, e)
		}
	}
	return kept, nil
}

func (f *fakeWorkspaces) DeleteWorkspace(_ context.Context, id, _ string, manifest []string, guard *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Deleted = append(f.Deleted, id)
	f.Manifests = append(f.Manifests, append([]string(nil), manifest...))
	f.Guards = append(f.Guards, guard)
	return f.DeleteOutcome, f.DeleteErr
}

// JoinWorkspaceTeam compares prevRevision with Revisions[workspaceID]; a
// mismatch is target_changed with nothing written; a join returns the next
// revision ("<prev>+<agent>").
func (f *fakeWorkspaces) JoinWorkspaceTeam(_ context.Context, workspaceID, agentID, prevRevision string) (omnpkg.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Revisions == nil {
		f.Revisions = map[string]string{}
	}
	if f.Revisions[workspaceID] != prevRevision {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone},
			&omnpkg.PackageError{Code: omnpkg.CodeTargetChanged, Detail: map[string]string{"target": workspaceID}}
	}
	next := prevRevision + "+" + agentID
	f.Revisions[workspaceID] = next
	f.Joined = append(f.Joined, workspaceID+"/"+agentID)
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone, Revision: next}, nil
}

func (f *fakeWorkspaces) WorkspaceCreated(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Created = append(f.Created, id)
	return nil
}

func (f *fakeWorkspaces) WorkspaceFootprint(_ context.Context, _ string, _ []string) (omnpkg.UndoParts, error) {
	// This double records no footprint; preserve nil's no-baseline meaning.
	return omnpkg.UndoParts(nil), nil
}

// fakeHost is omnpkg.Host for kind tests.
type fakeHost struct {
	mu sync.Mutex

	HomeDir string
	// ConfigFile is the chosen config file; "" is config.json in HomeDir.
	ConfigFile  string
	ActorName   string
	Config      *config.Config
	Credentials []string
	// CredentialsInUse are the names CredentialInUse reports as referenced.
	CredentialsInUse []string
	Records          map[string][]byte // agent id → record JSON
	HomeDirs         map[string]string // agent id → home folder
	BuiltinSkill     map[string]bool
	CoreAgents       map[string]bool
	RunCtx           *omnpkg.RunContext
	WS               *fakeWorkspaces

	// ConfigPersistence is what UpdateConfig reports after fn succeeded
	// (default done); ConfigRevision the revision it returns.
	ConfigPersistence omnpkg.Persistence
	ConfigRevision    string

	// Recorded calls.
	ConfigUpdates      int
	ReconcileCalls     int
	DeletedCredentials []string
	RemovedGrants      []string
	Checkpoints        []omnpkg.JournalItem
	CheckpointErr      error
}

var _ omnpkg.Host = (*fakeHost)(nil)

// newFakeHost returns a fake Host with an empty config, a temporary home and
// an empty run.
func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	return &fakeHost{
		HomeDir:      t.TempDir(),
		Config:       &config.Config{},
		Records:      map[string][]byte{},
		HomeDirs:     map[string]string{},
		BuiltinSkill: map[string]bool{},
		CoreAgents:   map[string]bool{},
		RunCtx:       &omnpkg.RunContext{Targets: fakeTargets{}, Private: newFakePrivate(t)},
		WS:           &fakeWorkspaces{},

		ConfigPersistence: omnpkg.PersistenceDone,
		ConfigRevision:    "cfg-1",
	}
}

func (h *fakeHost) Home() string { return h.HomeDir }
func (h *fakeHost) ConfigPath() string {
	if h.ConfigFile != "" {
		return h.ConfigFile
	}
	return filepath.Join(h.HomeDir, "config.json")
}
func (h *fakeHost) Actor() string                 { return h.ActorName }
func (h *fakeHost) RunningConfig() *config.Config { return h.Config }

func (h *fakeHost) UpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ConfigUpdates++
	if err := fn(h.Config); err != nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	res := omnpkg.WriteResult{Persistence: h.ConfigPersistence, Revision: h.ConfigRevision}
	if res.Persistence != omnpkg.PersistenceDone {
		return res, errFakeConfigNotSaved
	}
	return res, nil
}

func (h *fakeHost) ReconcileMCP() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ReconcileCalls++
	return nil
}

func (h *fakeHost) CredentialNames() ([]string, error) {
	return append([]string(nil), h.Credentials...), nil
}

func (h *fakeHost) DeleteCredentials(names []string) (omnpkg.WriteResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.DeletedCredentials = append(h.DeletedCredentials, names...)
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}

func (h *fakeHost) CredentialInUse(name string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.CredentialsInUse, name), nil
}

func (h *fakeHost) AgentRecord(id string) ([]byte, error) {
	raw, ok := h.Records[id]
	if !ok {
		return nil, &omnpkg.PackageError{Code: omnpkg.CodeAgentNotFound, Detail: map[string]string{"agent_id": id}}
	}
	return raw, nil
}

func (h *fakeHost) AgentHomeDir(id string) (string, error) {
	dir, ok := h.HomeDirs[id]
	if !ok {
		return "", &omnpkg.PackageError{Code: omnpkg.CodeAgentNotFound, Detail: map[string]string{"agent_id": id}}
	}
	return dir, nil
}

func (h *fakeHost) IsBuiltinSkill(slug string) bool { return h.BuiltinSkill[slug] }

func (h *fakeHost) IsCoreAgent(id string) bool { return h.CoreAgents[id] }

func (h *fakeHost) RemoveSkillGrants(slug string) (omnpkg.WriteResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.RemovedGrants = append(h.RemovedGrants, slug)
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}

func (h *fakeHost) Workspaces() omnpkg.WorkspaceAccess { return h.WS }

// Agent-kind integration tests provide the real agent store through their own
// Host. This base recording fake does not pretend to implement that service.
func (h *fakeHost) Agents() omnpkg.AgentAccess { return nil }

func (f *fakeWorkspaces) JoinTeam(string, string) (bool, error) { return false, nil }

func (f *fakeWorkspaces) LeaveTeam(string, string, *omnpkg.UndoGuard) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, nil
}

func (h *fakeHost) Run() *omnpkg.RunContext {
	if h.RunCtx == nil {
		return &omnpkg.RunContext{}
	}
	return h.RunCtx
}

func (h *fakeHost) Checkpoint(it *omnpkg.JournalItem) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.CheckpointErr != nil {
		return h.CheckpointErr
	}
	h.Checkpoints = append(h.Checkpoints, *it)
	return nil
}

// errFakeConfigNotSaved is UpdateConfig's error when ConfigPersistence is not
// done (none: the save was refused; unknown: the outcome is not known).
var errFakeConfigNotSaved = errors.New("fake: config not saved")

// fakePrivate is an in-memory PrivateStore with the contract's rules: Create
// fails on an existing name, Remove of a missing name is no error, List is
// sorted. CreateErr makes every Create fail (a full disk).
type fakePrivate struct {
	mu          sync.Mutex
	files       map[string][]byte
	CreateErr   error
	scratchRoot string
}

func newFakePrivate(t *testing.T) *fakePrivate {
	t.Helper()
	return &fakePrivate{files: map[string][]byte{}, scratchRoot: t.TempDir()}
}

// TempDir follows CA154: a real unique directory, never an in-memory path
// or a fallback to backups/.staging. All wrappers embedding this double inherit it.
func (p *fakePrivate) TempDir(prefix string) (string, error) {
	if p.scratchRoot == "" {
		return "", errors.New("test PrivateStore scratch root not initialized")
	}
	return os.MkdirTemp(p.scratchRoot, prefix)
}

var _ omnpkg.PrivateStore = (*fakePrivate)(nil)

type fakePrivateWriter struct {
	p    *fakePrivate
	name string
	buf  bytes.Buffer
}

func (w *fakePrivateWriter) Write(b []byte) (int, error) { return w.buf.Write(b) }

func (w *fakePrivateWriter) Close() error {
	w.p.mu.Lock()
	defer w.p.mu.Unlock()
	w.p.files[w.name] = append([]byte(nil), w.buf.Bytes()...)
	return nil
}

func (p *fakePrivate) Create(name string) (io.WriteCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.CreateErr != nil {
		return nil, p.CreateErr
	}
	if _, ok := p.files[name]; ok {
		return nil, fs.ErrExist
	}
	p.files[name] = nil // reserved: exclusive from the moment of Create
	return &fakePrivateWriter{p: p, name: name}, nil
}

func (p *fakePrivate) Open(name string) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, ok := p.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), raw...))), nil
}

func (p *fakePrivate) Remove(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.files, name)
	return nil
}

func (p *fakePrivate) List(prefix string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for n := range p.files {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// put stores raw under name directly (a file left by a crash).
func (p *fakePrivate) put(name string, raw []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.files[name] = raw
}
