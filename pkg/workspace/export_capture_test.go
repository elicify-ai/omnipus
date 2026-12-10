// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// errTestLink is what the test reader answers for a link in any component.
var errTestLink = errors.New("test reader: link refused")

// b6Reader stands in for BE2's no-follow metadata helper: it refuses a link
// or non-regular file in any component of rel without opening it, and
// records every path it was asked for.
type b6Reader struct {
	home  string
	mu    sync.Mutex
	asked []string
}

func (r *b6Reader) read(rel string) ([]byte, error) {
	r.mu.Lock()
	r.asked = append(r.asked, rel)
	r.mu.Unlock()
	cur := r.home
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s: %w", rel, errTestLink)
		}
		if i == len(parts)-1 && !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", rel)
		}
	}
	return os.ReadFile(cur)
}

func (r *b6Reader) list(rel string) ([]fs.DirEntry, error) {
	return os.ReadDir(filepath.Join(r.home, filepath.FromSlash(rel)))
}

func (r *b6Reader) paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string(nil), r.asked...)
	sort.Strings(out)
	return out
}

func capture(t *testing.T, home, id string) (ExportState, error) {
	t.Helper()
	r := &b6Reader{home: home}
	return CaptureForExport(home, id, r.read)
}

// b6Fixture writes one workspace with a record, two edges and instructions
// through the package's own writers, and returns what it wrote.
func b6Fixture(t *testing.T, home, id string) (Workspace, []DelegationEdge, string) {
	t.Helper()
	depth := 2
	w := Workspace{
		ID: id, Name: "Acme", Description: "client work", Status: "active",
		CoreTeam: []string{"lead", "writer", "jim"},
		Owner:    "CANARY_OWNER", CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-02T00:00:00Z",
	}
	edges := []DelegationEdge{
		{FromAgent: "lead", ToAgent: "writer", Depth: &depth},
		{FromAgent: "lead", ToAgent: "jim", Modes: []DelegationMode{ModeTask}},
	}
	if err := SaveRecord(home, w); err != nil {
		t.Fatalf("SaveRecord: %v", err)
	}
	if err := SaveDelegation(home, id, edges); err != nil {
		t.Fatalf("SaveDelegation: %v", err)
	}
	instr := "# Acme\nWriters draft, the lead checks."
	if err := WriteInstructions(home, id, instr); err != nil {
		t.Fatalf("WriteInstructions: %v", err)
	}
	return w, edges, instr
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestB6CaptureForExport_ReadsRecordEdgesInstructionsAndRevisions(t *testing.T) {
	home := t.TempDir()
	w, edges, instr := b6Fixture(t, home, "ws1")

	got, err := capture(t, home, "ws1")
	if err != nil {
		t.Fatalf("CaptureForExport: %v", err)
	}
	if got.Workspace.Name != "Acme" || got.Workspace.Owner != "CANARY_OWNER" ||
		strings.Join(got.Workspace.CoreTeam, ",") != "lead,writer,jim" {
		t.Fatalf("record not captured as stored: %+v", got.Workspace)
	}
	if len(got.Delegation) != 2 || got.Delegation[0].ToAgent != "writer" || *got.Delegation[0].Depth != 2 ||
		got.Delegation[1].Modes[0] != ModeTask {
		t.Fatalf("edges not captured as stored: %+v", got.Delegation)
	}
	if got.Instructions != instr {
		t.Fatalf("instructions = %q, want %q", got.Instructions, instr)
	}
	// Oracle: the instructions revision is the SHA-256 of the bytes written.
	if got.InstructionsRevision != sha(instr) {
		t.Fatalf("instructions revision = %q, want sha256 of the written bytes", got.InstructionsRevision)
	}
	// Oracle: the state revision ignores updated_at, so a different
	// updated_at on the same record and edges must give the same revision.
	w.UpdatedAt = "1999-01-01T00:00:00Z"
	want, err := RevisionForState(w, edges)
	if err != nil {
		t.Fatal(err)
	}
	if got.StateRevision != want {
		t.Fatalf("state revision = %q, want %q", got.StateRevision, want)
	}
}

func TestB6CaptureForExport_NoInstructionsIsEmptyNotError(t *testing.T) {
	home := t.TempDir()
	b6Fixture(t, home, "ws1")
	if err := WriteInstructions(home, "ws1", ""); err != nil {
		t.Fatal(err)
	}
	got, err := capture(t, home, "ws1")
	if err != nil {
		t.Fatalf("CaptureForExport: %v", err)
	}
	if got.Instructions != "" || got.InstructionsRevision != sha("") {
		t.Fatalf("got %q / %q, want empty instructions with the empty revision", got.Instructions, got.InstructionsRevision)
	}
}

func TestB6CaptureForExport_Refusals(t *testing.T) {
	t.Run("missing workspace is not-exist", func(t *testing.T) {
		_, err := capture(t, t.TempDir(), "nope")
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want os.ErrNotExist", err)
		}
	})
	t.Run("unsafe id", func(t *testing.T) {
		_, err := capture(t, t.TempDir(), "../x")
		if !errors.Is(err, ErrInvalidWorkspaceID) {
			t.Fatalf("err = %v, want ErrInvalidWorkspaceID", err)
		}
	})
	t.Run("malformed record", func(t *testing.T) {
		home := t.TempDir()
		b6Fixture(t, home, "ws1")
		if err := os.WriteFile(filepath.Join(home, "workspaces", "ws1.json"), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := capture(t, home, "ws1")
		if !errors.Is(err, ErrRecordUnreadable) {
			t.Fatalf("err = %v, want ErrRecordUnreadable", err)
		}
	})
	t.Run("malformed delegation store", func(t *testing.T) {
		home := t.TempDir()
		b6Fixture(t, home, "ws1")
		p, _ := DelegationStorePath(home, "ws1")
		if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := capture(t, home, "ws1")
		if !errors.Is(err, ErrDelegationUnreadable) {
			t.Fatalf("err = %v, want ErrDelegationUnreadable", err)
		}
	})
	t.Run("instructions one byte over 256 KiB", func(t *testing.T) {
		home := t.TempDir()
		b6Fixture(t, home, "ws1")
		big := strings.Repeat("a", 262145)
		if err := os.WriteFile(filepath.Join(home, "workspaces", "ws1", "AGENT.md"), []byte(big), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := capture(t, home, "ws1")
		if !errors.Is(err, ErrInstructionsTooLarge) {
			t.Fatalf("err = %v, want ErrInstructionsTooLarge", err)
		}
	})
	t.Run("instructions exactly 256 KiB is accepted", func(t *testing.T) {
		home := t.TempDir()
		b6Fixture(t, home, "ws1")
		atCap := strings.Repeat("a", 262144)
		if err := os.WriteFile(filepath.Join(home, "workspaces", "ws1", "AGENT.md"), []byte(atCap), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := capture(t, home, "ws1")
		if err != nil || len(got.Instructions) != 262144 {
			t.Fatalf("err = %v, len = %d; want the full 262144 bytes", err, len(got.Instructions))
		}
	})
	t.Run("instructions that are a link are refused, target never read", func(t *testing.T) {
		home := t.TempDir()
		b6Fixture(t, home, "ws1")
		secret := filepath.Join(home, "credentials.json")
		if err := os.WriteFile(secret, []byte("CANARY_VAULT"), 0o600); err != nil {
			t.Fatal(err)
		}
		agentMD := filepath.Join(home, "workspaces", "ws1", "AGENT.md")
		if err := os.Remove(agentMD); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, agentMD); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		got, err := capture(t, home, "ws1")
		if !errors.Is(err, ErrInstructionsUnreadable) {
			t.Fatalf("err = %v, want ErrInstructionsUnreadable", err)
		}
		if !errors.Is(err, errTestLink) {
			t.Fatalf("err = %v: the reader's own reason (link) is lost; the export refusal classifies by it", err)
		}
		if strings.Contains(got.Instructions, "CANARY_VAULT") {
			t.Fatal("link target content leaked into the capture")
		}
	})
}

// P3 / B6-S-03: a writer that takes LockID (as every writer of the record,
// edges and AGENT.md does) cannot change anything while the capture holds the
// lock, so the capture carries the state from before the write.
func TestB6CaptureForExport_OneLockHoldIsCoherent(t *testing.T) {
	home := t.TempDir()
	_, _, before := b6Fixture(t, home, "ws1")

	inside := make(chan struct{})
	release := make(chan struct{})
	captureHeldHook = func() {
		close(inside)
		<-release
	}
	t.Cleanup(func() { captureHeldHook = nil })

	type result struct {
		c   ExportState
		err error
	}
	capDone := make(chan result, 1)
	go func() {
		c, err := capture(t, home, "ws1")
		capDone <- result{c, err}
	}()
	select {
	case <-inside:
	case r := <-capDone:
		t.Fatalf("capture returned without ever holding its lock hook (err=%v)", r.err)
	case <-time.After(10 * time.Second):
		t.Fatal("capture never reached its lock hold")
	}

	writerDone := make(chan error, 1)
	go func() {
		unlock := LockID("ws1")
		defer unlock()
		if err := WriteInstructions(home, "ws1", "changed during capture"); err != nil {
			writerDone <- err
			return
		}
		writerDone <- SaveDelegation(home, "ws1", nil)
	}()

	select {
	case err := <-writerDone:
		t.Fatalf("writer finished while the capture held the lock (err=%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)

	r := <-capDone
	if r.err != nil {
		t.Fatalf("CaptureForExport: %v", r.err)
	}
	if err := <-writerDone; err != nil {
		t.Fatalf("writer: %v", err)
	}
	if r.c.Instructions != before || len(r.c.Delegation) != 2 {
		t.Fatalf("capture is not the pre-write state: instructions %q, %d edges", r.c.Instructions, len(r.c.Delegation))
	}
}

func TestB6ListForExport_DefaultFirstThenByName(t *testing.T) {
	home := t.TempDir()
	for _, w := range []Workspace{
		{ID: "c", Name: "beta", Status: "archived"},
		{ID: "a", Name: "Alpha", Status: "active"},
		{ID: "d", Name: "Zulu", Status: "active", IsDefault: true},
		{ID: "b", Name: "alpha", Status: "active"},
	} {
		if err := SaveRecord(home, w); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "workspaces", "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := listForExport(home)
	if err != nil {
		t.Fatalf("ListForExport: %v", err)
	}
	ids := make([]string, 0, len(got.Workspaces))
	for _, s := range got.Workspaces {
		ids = append(ids, s.ID)
	}
	// Default first; then names case-insensitively, ties by ID.
	if strings.Join(ids, ",") != "d,a,b,c" {
		t.Fatalf("order = %v, want d,a,b,c", ids)
	}
	if !got.Workspaces[0].IsDefault || got.Workspaces[3].Status != "archived" {
		t.Fatalf("summaries lost fields: %+v", got.Workspaces)
	}
	if len(got.Unreadable) != 1 || got.Unreadable[0] != "bad" {
		t.Fatalf("unreadable = %v, want [bad]", got.Unreadable)
	}
}

func TestB6ListForExport_NoWorkspacesDir(t *testing.T) {
	got, err := listForExport(t.TempDir())
	if err != nil || len(got.Workspaces) != 0 || len(got.Unreadable) != 0 {
		t.Fatalf("got %+v, %v; want empty, nil", got, err)
	}
}

func listForExport(home string) (ExportListing, error) {
	r := &b6Reader{home: home}
	return ListForExport(r.list, r.read)
}

// D6-4 (a): the capture reads exactly the three state files through read and
// nothing else (it has no opener of its own).
func TestB6CaptureForExport_ReadsOnlyTheThreeFilesThroughRead(t *testing.T) {
	home := t.TempDir()
	b6Fixture(t, home, "ws1")
	r := &b6Reader{home: home}
	if _, err := CaptureForExport(home, "ws1", r.read); err != nil {
		t.Fatalf("CaptureForExport: %v", err)
	}
	want := []string{"entities/delegation/ws1.json", "workspaces/ws1.json", "workspaces/ws1/AGENT.md"}
	if got := r.paths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths read = %v, want %v", got, want)
	}
}

// D6-4 (a): the decode must not drift from the landed loaders. On ordinary
// fixtures the capture equals ReadStateLocked field for field.
func TestB6CaptureForExport_EqualsReadStateLocked(t *testing.T) {
	cases := map[string]func(t *testing.T, home string){
		"full fixture": func(t *testing.T, home string) { b6Fixture(t, home, "ws1") },
		"no delegation store and empty status": func(t *testing.T, home string) {
			raw := `{"id":"ws1","name":"Bare","core_team":["a"],"member_configs":{"a":{"hidden_from_sidebar":true,"heartbeat":{"enabled":true,"interval_minutes":30,"body":"hi"}}}}`
			if err := os.MkdirAll(filepath.Join(home, "workspaces"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "workspaces", "ws1.json"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"store with a repeated pair and a bad edge": func(t *testing.T, home string) {
			b6Fixture(t, home, "ws1")
			p, _ := DelegationStorePath(home, "ws1")
			raw := `{"workspace_id":"ws1","delegation":[{"from_agent":"lead","to_agent":"writer"},{"from_agent":"lead","to_agent":"writer"},{"from_agent":"","to_agent":"jim"},{"from_agent":"lead","to_agent":"jim"}]}`
			if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setup(t, home)
			got, err := capture(t, home, "ws1")
			if err != nil {
				t.Fatalf("CaptureForExport: %v", err)
			}
			unlock := LockID("ws1")
			want, err := ReadStateLocked(home, "ws1")
			unlock()
			if err != nil {
				t.Fatalf("ReadStateLocked: %v", err)
			}
			if !reflect.DeepEqual(got.Workspace, want.Workspace) {
				t.Fatalf("record differs:\n got %+v\nwant %+v", got.Workspace, want.Workspace)
			}
			if !reflect.DeepEqual(got.Delegation, want.Delegation) {
				t.Fatalf("edges differ:\n got %+v\nwant %+v", got.Delegation, want.Delegation)
			}
			if got.StateRevision != want.Revision {
				t.Fatalf("revision %q, want %q", got.StateRevision, want.Revision)
			}
		})
	}
}

// D6-4 (a): a linked record or delegation store is refused with the reader's
// error kept, and the link target never reaches the capture.
func TestB6CaptureForExport_LinkedRecordAndStoreRefused(t *testing.T) {
	for _, which := range []string{"record", "store"} {
		t.Run(which, func(t *testing.T) {
			home := t.TempDir()
			b6Fixture(t, home, "ws1")
			secret := filepath.Join(home, "secret.json")
			if err := os.WriteFile(secret, []byte(`{"workspace_id":"ws1","name":"CANARY_VAULT"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(home, "workspaces", "ws1.json")
			wantErr := ErrRecordUnreadable
			if which == "store" {
				target, _ = DelegationStorePath(home, "ws1")
				wantErr = ErrDelegationUnreadable
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(secret, target); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			got, err := capture(t, home, "ws1")
			if !errors.Is(err, wantErr) || !errors.Is(err, errTestLink) {
				t.Fatalf("err = %v, want %v wrapping the link refusal", err, wantErr)
			}
			if strings.Contains(got.Workspace.Name, "CANARY") {
				t.Fatal("link target leaked")
			}
		})
	}
}

func TestB6CaptureForExport_StoreNamingAnotherWorkspaceIsUnreadable(t *testing.T) {
	home := t.TempDir()
	b6Fixture(t, home, "ws1")
	p, _ := DelegationStorePath(home, "ws1")
	if err := os.WriteFile(p, []byte(`{"workspace_id":"other","delegation":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := capture(t, home, "ws1"); !errors.Is(err, ErrDelegationUnreadable) {
		t.Fatalf("err = %v, want ErrDelegationUnreadable", err)
	}
}

func TestB6CaptureForExport_NeedsHomeAndReader(t *testing.T) {
	if _, err := CaptureForExport("", "ws1", (&b6Reader{}).read); err == nil {
		t.Fatal("empty home accepted")
	}
	if _, err := CaptureForExport(t.TempDir(), "ws1", nil); err == nil {
		t.Fatal("nil reader accepted")
	}
}

func TestB6ListForExport_LinkedRecordIsUnreadable(t *testing.T) {
	home := t.TempDir()
	if err := SaveRecord(home, Workspace{ID: "a", Name: "A", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, "secret.json")
	if err := os.WriteFile(secret, []byte(`{"name":"CANARY"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(home, "workspaces", "l.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err := listForExport(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Workspaces) != 1 || got.Workspaces[0].ID != "a" || !reflect.DeepEqual(got.Unreadable, []string{"l"}) {
		t.Fatalf("got %+v, want only a readable and l unreadable", got)
	}
}
