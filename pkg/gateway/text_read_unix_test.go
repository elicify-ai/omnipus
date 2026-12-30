//go:build unix

package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

func TestEagerSouls(t *testing.T) {
	for _, kind := range []string{"fifo", "directory"} {
		t.Run(kind, func(t *testing.T) {
			cfg := &config.Config{}
			agents := coreagent.SystemAgents()
			require.GreaterOrEqual(t, len(agents), 2)
			for _, agent := range agents {
				cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: string(agent.ID), Home: t.TempDir()})
			}
			first := filepath.Join(cfg.Agents.List[0].Home, "SOUL.md")
			if kind == "fifo" {
				require.NoError(t, unix.Mkfifo(first, 0o600))
			} else {
				require.NoError(t, os.Mkdir(first, 0o700))
			}
			done := make(chan struct{})
			go func() {
				seedSystemAgentEagerSouls(cfg)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("seeding blocked")
			}
			info, err := os.Lstat(first)
			require.NoError(t, err)
			require.Equal(t, kind == "directory", info.IsDir())
			for i, agent := range agents[1:] {
				data, err := os.ReadFile(filepath.Join(cfg.Agents.List[i+1].Home, "SOUL.md"))
				require.NoError(t, err)
				require.Equal(t, coreagent.SystemAgentDefaultSoul(agent.ID), string(data))
			}
		})
	}
}
