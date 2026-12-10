package agentstore_test

// LJT-05 (agent part), spec-large-files-jobs.md LJ-05 / DLJ-3: an export
// capture of one agent runs under the same entity lock that ReadState,
// Update and Delete take, so a store edit waits until the capture is done.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
)

const ljLockWait = 5 * time.Second

func ljStoreWithAgent(t *testing.T, id string) *agentstore.Store {
	t.Helper()
	s := agentstore.New(t.TempDir())
	if err := s.Create(id, &config.AgentConfig{Name: "Writer"}); err != nil {
		t.Fatalf("Create %s: %v", id, err)
	}
	return s
}

// TestLJCaptureForExport_HoldsEntityLock proves the lock: an Update started
// while the capture runs does not finish until the capture returns.
func TestLJCaptureForExport_HoldsEntityLock(t *testing.T) {
	s := ljStoreWithAgent(t, "writer")

	inside := make(chan struct{})
	release := make(chan struct{})
	updated := make(chan error, 1)

	captureDone := make(chan error, 1)
	go func() {
		captureDone <- s.CaptureForExport("writer", func(recordPath string) error {
			close(inside)
			<-release
			return nil
		})
	}()

	select {
	case <-inside:
	case <-time.After(ljLockWait):
		t.Fatal("capture callback never ran")
	}
	go func() {
		_, err := s.Update("writer", func(c *config.AgentConfig) error { c.Name = "Renamed"; return nil })
		updated <- err
	}()

	// While the capture holds the lock, the update must not complete.
	select {
	case err := <-updated:
		t.Fatalf("Update finished while the capture held the entity lock (err=%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-captureDone; err != nil {
		t.Fatalf("CaptureForExport: %v", err)
	}
	select {
	case err := <-updated:
		if err != nil {
			t.Fatalf("Update after capture: %v", err)
		}
	case <-time.After(ljLockWait):
		t.Fatal("Update never finished after the capture released the lock")
	}
}

// TestLJCaptureForExport_PassesRecordPathAndError proves read sees the
// agent's stored record and that a coded error from read reaches the caller
// unchanged (errors.Is / errors.As keep working).
func TestLJCaptureForExport_PassesRecordPathAndError(t *testing.T) {
	s := ljStoreWithAgent(t, "writer")
	var seen string
	err := s.CaptureForExport("writer", func(recordPath string) error {
		seen = recordPath
		return nil
	})
	if err != nil {
		t.Fatalf("CaptureForExport: %v", err)
	}
	if want := filepath.Join(s.Dir(), "writer.json"); seen != want {
		t.Fatalf("record path = %q, want %q", seen, want)
	}
	if _, statErr := os.Stat(seen); statErr != nil {
		t.Fatalf("record path does not exist: %v", statErr)
	}

	sentinel := errors.New("capture refused")
	err = s.CaptureForExport("writer", func(string) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("read error not passed through: %v", err)
	}
}

// TestLJCaptureForExport_Refusals: a bad ID and a missing agent are refused
// without calling read; a nil read is refused.
func TestLJCaptureForExport_Refusals(t *testing.T) {
	s := ljStoreWithAgent(t, "writer")
	called := false
	read := func(string) error { called = true; return nil }

	err := s.CaptureForExport("../escape", read)
	if !errors.Is(err, agentstore.ErrInvalidAgentID) {
		t.Fatalf("bad ID: want ErrInvalidAgentID, got %v", err)
	}
	err = s.CaptureForExport("ghost", read)
	if !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("missing agent: want entity.ErrNotFound, got %v", err)
	}
	if called {
		t.Fatal("read was called for a refused capture")
	}
	if err = s.CaptureForExport("writer", nil); err == nil {
		t.Fatal("nil read was accepted")
	}
}
