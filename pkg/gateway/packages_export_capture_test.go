// packages_export_capture_test.go: packageExportSource.CaptureAgent (epic
// #1094 large files LJ-05, DLJ-3; CA ruling 43 (b)): the export reads each
// agent under agentstore.Store.CaptureForExport's entity lock.

package gateway

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestPackageExportSourceCaptureAgent(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, agentstore.New(home).Create("x1", &config.AgentConfig{ID: "x1", Name: "Xavier"}))
	src := &packageExportSource{a: &restAPI{homePath: home}}

	t.Run("read_runs_once_under_the_lock_and_can_read_the_record", func(t *testing.T) {
		calls := 0
		updated := make(chan error, 1)
		err := src.CaptureAgent("x1", func() error {
			calls++
			raw, err := src.AgentRecord("x1") // lock-free Get: no second lock
			require.NoError(t, err)
			require.Contains(t, string(raw), "Xavier")
			go func() {
				_, uerr := agentstore.New(home).Update("x1", func(a *config.AgentConfig) error {
					a.Name = "Changed"
					return nil
				})
				updated <- uerr
			}()
			select {
			case uerr := <-updated:
				t.Fatalf("a store write finished while the export held the lock (err %v)", uerr)
			case <-time.After(200 * time.Millisecond):
			}
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, 1, calls)
		select {
		case uerr := <-updated:
			require.NoError(t, uerr, "the write goes ahead once the lock is released")
		case <-time.After(10 * time.Second):
			t.Fatal("the store write never finished after the lock was released")
		}
	})

	t.Run("read_error_is_returned_unchanged", func(t *testing.T) {
		sentinel := errors.New("capture failed")
		err := src.CaptureAgent("x1", func() error { return sentinel })
		require.Same(t, sentinel, err)
	})

	for _, id := range []string{"missing", "../x1", ""} {
		t.Run("agent_not_found_"+id, func(t *testing.T) {
			called := false
			err := src.CaptureAgent(id, func() error { called = true; return nil })
			require.False(t, called, "read never runs for a bad or missing agent")
			var pe *omnpkg.PackageError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, packageCodeAgentNotFound, pe.Code)
			require.Equal(t, id, pe.Detail["agent_id"])
		})
	}
}
