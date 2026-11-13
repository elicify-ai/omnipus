// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// #1743: the poller recorded the new file timestamp BEFORE the non-blocking
// hand-off to the reload loop. While a reload runs, the loop does not read the
// channel: edit 1 waits in the one-slot buffer, edit 2 is dropped ("Previous
// config reload still in progress, skipping") and, with its timestamp already
// recorded, never offered again. The operator's last edit stayed unapplied
// until the next edit.
//
// This test plays the busy loop by not reading the channel. It uses the real
// poller clock (2 s tick + 500 ms debounce), so it takes about 10 s.
func TestConfigWatcherPoll_EditDroppedWhileReloadRunningIsOfferedAgain(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	configWith := func(binary string) []byte {
		return []byte(fmt.Sprintf(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],`+
			`"sandbox":{"command_rules":[{"action":"allow","binary":%q}]}}`, binary))
	}
	require.NoError(t, os.WriteFile(configPath, []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`), 0o600))

	configChan, stop := setupConfigWatcherPolling(configPath, home, false,
		credentials.NewStore(filepath.Join(home, "credentials.json")), nil, nil, nil)
	t.Cleanup(stop)

	// Edit 1 fills the one-slot buffer (the loop is "busy" and does not read).
	// Sizes differ per edit so a coarse-mtime filesystem still sees each change.
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, os.WriteFile(configPath, configWith("edit-one"), 0o600))
	require.Eventually(t, func() bool { return len(configChan) == 1 }, 8*time.Second, 50*time.Millisecond,
		"edit 1 must reach the hand-off buffer")

	// Edit 2 arrives while the buffer is still full: the poller drops it.
	require.NoError(t, os.WriteFile(configPath, configWith("edit-number-two"), 0o600))
	time.Sleep(4 * time.Second) // two poll ticks plus the debounce: the drop has happened

	// The running reload finishes: the loop takes the buffered edit 1.
	first := <-configChan
	require.NotNil(t, first.cfg)
	require.Equal(t, "edit-one", first.cfg.Sandbox.CommandRules[0].Binary)

	// The last edit must still be offered, with the file's current content.
	select {
	case second := <-configChan:
		require.NotNil(t, second.cfg)
		require.Equal(t, "edit-number-two", second.cfg.Sandbox.CommandRules[0].Binary,
			"the dropped last edit must be offered again with the file's current content")
	case <-time.After(8 * time.Second):
		t.Fatal("the edit dropped while a reload was running was never offered again")
	}
}

// #1743 guard: a file that fails to load stays marked as seen. It is reported
// once, not re-read and re-reported on every tick (no reload loop).
func TestConfigWatcherPoll_BrokenFileIsReportedOnceNotEveryTick(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	require.NoError(t, os.WriteFile(configPath, []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`), 0o600))

	var mu sync.Mutex
	reports := 0
	_, stop := setupConfigWatcherPolling(configPath, home, false,
		credentials.NewStore(filepath.Join(home, "credentials.json")), nil,
		func(error) { mu.Lock(); reports++; mu.Unlock() }, nil)
	t.Cleanup(stop)

	time.Sleep(50 * time.Millisecond)
	require.NoError(t, os.WriteFile(configPath, []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],`+
		`"sandbox":{"command_rules":[{"action":"Deny","binary":"rm"}]}}`), 0o600))

	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return reports >= 1 },
		8*time.Second, 50*time.Millisecond, "the broken file must be reported")
	time.Sleep(6 * time.Second) // at least two more poll ticks
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, reports, "an unchanged broken file must not be re-read and re-reported every tick")
}
