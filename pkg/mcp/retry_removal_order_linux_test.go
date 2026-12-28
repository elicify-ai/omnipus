//go:build linux

package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
)

// Done exposes entry to the real folder wait without replacing its lock.
type retryObservedWaitContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *retryObservedWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestMCPRetryRemovalChecksReplacementAfterFolderWait(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	for _, tc := range []struct {
		name                string
		replacement, expire bool
	}{
		{"readded_during_wait", true, false},
		{"still_absent_after_wait", false, false},
		{"expired_absent", false, true},
		{"expired_readded", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own, err := environmentsetup.EnsureServerCache(home, tc.name)
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(own.NPM, "marker")
			if markerErr := os.WriteFile(marker, []byte("replacement-kept"), 0o600); markerErr != nil {
				t.Fatal(markerErr)
			}
			other, err := environmentsetup.EnsureServerCache(home, tc.name+"-other")
			if err != nil {
				t.Fatal(err)
			}
			otherMarker := filepath.Join(other.NPM, "marker")
			if otherMarkerErr := os.WriteFile(otherMarker, []byte("other-kept"), 0o600); otherMarkerErr != nil {
				t.Fatal(otherMarkerErr)
			}
			held, err := startsOf(home, tc.name).take(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			release := func() { once.Do(held) }
			defer release()
			var exists atomic.Bool
			var calls atomic.Int32
			entered := make(chan struct{})
			done := make(chan error, 1)
			limit := 5 * time.Second
			if tc.expire {
				limit = time.Second
			}
			base, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			ctx := &retryObservedWaitContext{Context: base, entered: entered}
			go func() {
				done <- retryRemovalCall(ctx, home, tc.name, func() bool { calls.Add(1); return exists.Load() })
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("removal never entered the actual folder wait")
			}
			select {
			case err := <-done:
				t.Fatalf("removal returned while live folder was held: %v", err)
			default:
			}
			if calls.Load() != 0 {
				t.Fatal("existence was checked before waiting for the actual folder lock")
			}
			exists.Store(tc.replacement)
			if !tc.expire {
				release()
			}
			var got error
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("removal failed to return after release/deadline")
			}
			if tc.expire && !tc.replacement {
				if !errors.Is(got, ErrServerStarting) {
					t.Errorf("expired absent removal error=%v, want ErrServerStarting", got)
				}
			} else if got != nil {
				t.Errorf("removal error=%v, want nil", got)
			}
			if calls.Load() != 1 {
				t.Errorf("existence callback called %d times, want exactly once after the wait", calls.Load())
			}
			if tc.replacement || tc.expire {
				if data, err := os.ReadFile(marker); err != nil || string(data) != "replacement-kept" {
					t.Errorf("retained installation changed: bytes=%q err=%v", data, err)
				}
			} else if _, err := os.Lstat(filepath.Dir(own.NPM)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("absent server folder was not removed: %v", err)
			}
			if data, err := os.ReadFile(otherMarker); err != nil || string(data) != "other-kept" {
				t.Errorf("other installation changed: bytes=%q err=%v", data, err)
			}
		})
	}
}

// A real registered call is held in its public admission callback. Joining it
// is independent of taking the install lock, which Permissive does not take.
func TestMCPRetryPermissiveCancellationJoinsRegisteredCall(t *testing.T) {
	if cacheModeChild(t, "permissive") {
		return
	}
	home := cacheModeFixture(t, "permissive")
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	cfg := config.MCPServerConfig{Type: "stdio", Command: filepath.Join(home, "must-not-start")}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	go func() {
		_, err := retryAdmissionCall(ctx, "held-admission", cfg, func() bool { close(entered); <-release; return false })
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("registered Retry never asked admission callback")
	}
	cancelled := make(chan error, 1)
	go func() { cancelled <- retryCancellationCall(home, "held-admission") }()
	select {
	case err := <-cancelled:
		t.Fatalf("cancellation returned before its registered call ended: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	select {
	case err := <-done:
		if !errors.Is(err, ErrServerRemoved) {
			t.Errorf("Retry error=%v, want ErrServerRemoved", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled call did not finish")
	}
	select {
	case err := <-cancelled:
		if err != nil {
			t.Errorf("joined cancellation error=%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not join the returned call")
	}
}
