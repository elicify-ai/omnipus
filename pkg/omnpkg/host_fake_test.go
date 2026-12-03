package omnpkg_test

// host_fake_test.go — a fake omnpkg.Host for kind tests (epic #1094 landing
// 1, base spec Part 5 INTERFACE DONE item 6). Until BASE DONE the lanes build
// and test their kinds directly against it, without the real loops. BE1 owns
// this file; a lane that needs another fake service asks BE1.
//
// It is a plain in-memory double: every field is set by the test, every call
// is recorded, nothing touches the disk except Home (a t.TempDir()).

import (
	"context"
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

func (f *fakeWorkspaces) DeleteWorkspace(_ context.Context, id, _ string) (omnpkg.WorkspaceDeleteOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Deleted = append(f.Deleted, id)
	return f.DeleteOutcome, f.DeleteErr
}

func (f *fakeWorkspaces) WorkspaceCreated(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Created = append(f.Created, id)
	return nil
}

// fakeHost is omnpkg.Host for kind tests.
type fakeHost struct {
	mu sync.Mutex

	HomeDir      string
	ActorName    string
	Config       *config.Config
	Credentials  []string
	Records      map[string][]byte // agent id → record JSON
	HomeDirs     map[string]string // agent id → home folder
	BuiltinSkill map[string]bool
	CoreAgents   map[string]bool
	RunCtx       *omnpkg.RunContext
	WS           *fakeWorkspaces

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
		RunCtx:       &omnpkg.RunContext{Targets: fakeTargets{}},
		WS:           &fakeWorkspaces{},
	}
}

func (h *fakeHost) Home() string                  { return h.HomeDir }
func (h *fakeHost) Actor() string                 { return h.ActorName }
func (h *fakeHost) RunningConfig() *config.Config { return h.Config }

func (h *fakeHost) UpdateConfig(fn func(*config.Config) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ConfigUpdates++
	return fn(h.Config)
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

func (h *fakeHost) DeleteCredentials(names []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.DeletedCredentials = append(h.DeletedCredentials, names...)
	return nil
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

func (h *fakeHost) RemoveSkillGrants(slug string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.RemovedGrants = append(h.RemovedGrants, slug)
	return nil
}

func (h *fakeHost) Workspaces() omnpkg.WorkspaceAccess { return h.WS }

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
