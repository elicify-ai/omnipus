// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// TestSandboxStart_AllowedFolderKeepsMode covers #2343 and #2338 through the
// start step itself and through what Settings announces for the next restart:
// saving an allowed folder never changes the mode, in Docker and outside it.
// Without a mode that is Enforce; a mode from the saved setting (where
// OMNIPUS_SANDBOX_MODE lands too) or from --sandbox decides.
func TestSandboxStart_AllowedFolderKeepsMode(t *testing.T) {
	folder := t.TempDir()
	modes := []struct {
		name  string
		cli   string
		saved config.SandboxMode
		want  sandbox.Mode
	}{
		{"no mode", "", "", sandbox.ModeEnforce},
		{"saved permissive", "", config.SandboxModePermissive, sandbox.ModePermissive},
		{"saved off", "", config.SandboxModeOff, sandbox.ModeOff},
		{"flag permissive", "permissive", "", sandbox.ModePermissive},
	}
	for _, place := range []struct{ name, inDocker string }{{"docker", "1"}, {"outside docker", ""}} {
		for _, paths := range [][]string{nil, {folder}} {
			for _, m := range modes {
				name := place.name + "/" + m.name + "/no folder"
				if paths != nil {
					name = place.name + "/" + m.name + "/allowed folder"
				}
				t.Run(name, func(t *testing.T) {
					// sandboxModeAfterRestart reads the process environment.
					t.Setenv("OMNIPUS_IN_DOCKER", place.inDocker)
					cfg := &config.Config{}
					cfg.Sandbox.Mode = m.saved
					cfg.Sandbox.AllowedPaths = paths

					result, err := applySandbox(SandboxApplyOptions{
						CLIMode:  m.cli,
						Cfg:      cfg,
						HomePath: t.TempDir(),
						Backend:  sandbox.NewFallbackBackend(),
						GetEnv:   envWith(map[string]string{"OMNIPUS_IN_DOCKER": place.inDocker}),
					})
					if err != nil {
						t.Fatalf("applySandbox: %v", err)
					}
					if result.Mode != m.want {
						t.Errorf("start: got mode %q, want %q", result.Mode, m.want)
					}

					api := &restAPI{sandboxResult: result}
					after, ok := api.sandboxModeAfterRestart(cfg)
					if !ok || after != string(m.want) {
						t.Errorf("after a restart: got mode %q (known=%v), want %q", after, ok, m.want)
					}
				})
			}
		}
	}
}
