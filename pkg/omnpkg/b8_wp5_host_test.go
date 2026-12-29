package omnpkg_test

// Brief8 item7: source /workspace/wt/a-1094-wp5/.wp5-scratch/host_test.go; no original artifact removed.
// This is promotion/reconciliation, not a claim of author-observed pre-fix RED.

// Promoted WP-5 boundary host; original scratch retained. Real workspace kind and raw files; delete cascade/footprint are explicit doubles. Expected values in the
// tests come from the spec (B6 D6-12, B6R-05, B8 W-05, D8-11, CA 147).

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type b8WP5Payload map[string][]byte

func (p b8WP5Payload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}
func (p b8WP5Payload) Size(path string) (int64, bool) { raw, ok := p[path]; return int64(len(raw)), ok }
func (p b8WP5Payload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type b8WP5Targets map[string]string

func (t b8WP5Targets) TargetOf(ref string) (string, bool) { id, ok := t[ref]; return id, ok }

type b8WP5DeleteCall struct {
	id, rev  string
	manifest []string
	guard    bool
	approved omnpkg.UndoParts
}

type b8WP5FakeWS struct {
	mu        sync.Mutex
	footprint func(id string) omnpkg.UndoParts
	deleteErr error
	onDelete  func(id string) // the fake cascade
	calls     []b8WP5DeleteCall
}

func (w *b8WP5FakeWS) TeamMemberCheck(string) error { return nil }
func (w *b8WP5FakeWS) IsWorkerAgent(string) bool    { return false }
func (w *b8WP5FakeWS) DelegationDepthCeiling() int  { return 10 }
func (w *b8WP5FakeWS) ValidateDelegation(_ map[string]bool, e []workspace.DelegationEdge) ([]workspace.DelegationEdge, error) {
	return e, nil
}
func (w *b8WP5FakeWS) DeleteWorkspace(_ context.Context, id, rev string, manifest []string, g *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error) {
	w.mu.Lock()
	c := b8WP5DeleteCall{id: id, rev: rev, manifest: append([]string(nil), manifest...), guard: g != nil}
	if g != nil {
		c.approved = g.Approved
	}
	w.calls = append(w.calls, c)
	w.mu.Unlock()
	if w.deleteErr != nil {
		return omnpkg.WorkspaceDeleteOutcome{}, w.deleteErr
	}
	if g != nil {
		live := w.footprint(id)
		if err := omnpkg.CheckUndoParts(g.Approved, g.Marks, live, nil); err != nil {
			return omnpkg.WorkspaceDeleteOutcome{}, err
		}
		ends := map[string]string{}
		for p := range live {
			ends[p] = omnpkg.UndoEndAbsent
		}
		for p := range g.Approved {
			ends[p] = omnpkg.UndoEndAbsent
		}
		if err := g.Mark(ends); err != nil {
			return omnpkg.WorkspaceDeleteOutcome{}, err
		}
	}
	if w.onDelete != nil {
		w.onDelete(id)
	}
	return omnpkg.WorkspaceDeleteOutcome{}, nil
}
func (w *b8WP5FakeWS) WorkspaceFootprint(_ context.Context, id string, _ []string) (omnpkg.UndoParts, error) {
	return w.footprint(id), nil
}
func (w *b8WP5FakeWS) JoinWorkspaceTeam(context.Context, string, string, string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{}, nil
}
func (w *b8WP5FakeWS) WorkspaceCreated(context.Context, string) error { return nil }

type b8WP5Host struct {
	home   string
	cfg    *config.Config
	run    *omnpkg.RunContext
	ws     *b8WP5FakeWS
	cred   []string
	isCore map[string]bool

	mu          sync.Mutex
	checkpoints []omnpkg.JournalItem
}

func b8WP5NewHost(t *testing.T) *b8WP5Host {
	t.Helper()
	priv, err := omnpkg.OpenDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = priv.Close() })
	return &b8WP5Host{
		home: t.TempDir(),
		cfg:  &config.Config{},
		run:  &omnpkg.RunContext{Op: omnpkg.RunOpApply, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic, Private: priv, Targets: b8WP5Targets{}},
		ws:   &b8WP5FakeWS{footprint: func(string) omnpkg.UndoParts { return omnpkg.UndoParts{} }},
	}
}

func (h *b8WP5Host) Home() string                  { return h.home }
func (h *b8WP5Host) ConfigPath() string            { return filepath.Join(h.home, "config.json") }
func (h *b8WP5Host) Actor() string                 { return "alice" }
func (h *b8WP5Host) RunningConfig() *config.Config { return h.cfg }
func (h *b8WP5Host) UpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	if err := fn(h.cfg); err != nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, err
	}
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}
func (h *b8WP5Host) ReconcileMCP() error                { return nil }
func (h *b8WP5Host) CredentialNames() ([]string, error) { return h.cred, nil }
func (h *b8WP5Host) DeleteCredentials([]string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, nil
}
func (h *b8WP5Host) CredentialInUse(string) (bool, error) { return false, nil }
func (h *b8WP5Host) AgentRecord(string) ([]byte, error)   { return nil, fs.ErrNotExist }
func (h *b8WP5Host) AgentHomeDir(string) (string, error)  { return "", fs.ErrNotExist }
func (h *b8WP5Host) IsBuiltinSkill(string) bool           { return false }
func (h *b8WP5Host) IsCoreAgent(id string) bool           { return h.isCore[id] }
func (h *b8WP5Host) RemoveSkillGrants(string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, nil
}
func (h *b8WP5Host) Workspaces() omnpkg.WorkspaceAccess { return h.ws }
func (h *b8WP5Host) Run() *omnpkg.RunContext            { return h.run }
func (h *b8WP5Host) Checkpoint(it *omnpkg.JournalItem) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkpoints = append(h.checkpoints, *it)
	return nil
}

// CA159 additions: unused by these workspace-kind rows, never ownership proof.
func (h *b8WP5Host) Agents() omnpkg.AgentAccess              { return nil }
func (w *b8WP5FakeWS) JoinTeam(string, string) (bool, error) { return false, nil }
func (w *b8WP5FakeWS) LeaveTeam(string, string, *omnpkg.UndoGuard) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, nil
}
