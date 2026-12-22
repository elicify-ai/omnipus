// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// packages_host_read_test.go — epic #1094 landing 1, base S4 (omnpkg.Host):
// the read side of the gateway Host that export kinds use. kind_skill.go and
// kind_connector.go read an agent's stored record through
// Host.AgentRecord, so a not_built answer fails every agent export, and an
// IsBuiltinSkill that is always false would export a built-in skill.
//
// Oracle: the Host contract in pkg/omnpkg/host.go (Home is $OMNIPUS_HOME;
// RunningConfig is the running config, never config.json; AgentRecord as
// ExportSource.AgentRecord; AgentHomeDir the stored agent's home folder;
// IsBuiltinSkill a skill shipped with Omnipus) and the landed export rules
// in rest_packages_export.go (packageExportSource), which the Host must
// answer exactly as, not as a copy.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

func requireAgentNotFound(t *testing.T, err error, id string) {
	t.Helper()
	var pe *omnpkg.PackageError
	require.True(t, errors.As(err, &pe), "want a PackageError, got %T %v", err, err)
	require.Equal(t, packageCodeAgentNotFound, pe.Code, "id %q", id)
}

func TestPackageHostReadSide(t *testing.T) {
	t.Run("home_is_the_data_directory", func(t *testing.T) {
		api := packageAPI(t)
		h := api.newPackageHost("", nil)
		require.NotEmpty(t, api.homePath, "fixture")
		require.Equal(t, api.homePath, h.Home())
	})

	t.Run("running_config_is_the_live_config", func(t *testing.T) {
		api := packageAPI(t)
		h := api.newPackageHost("", nil)
		got := h.RunningConfig()
		require.NotNil(t, got)
		require.Same(t, api.agentLoop.GetConfig(), got, "the running config object, not a reload of config.json")
	})

	t.Run("agent_record_is_the_stored_record", func(t *testing.T) {
		api := packageAPI(t)
		agent := config.AgentConfig{ID: "host-read-writer", Name: "Writer", Type: "custom"}
		seedListedAgent(t, api, agent)
		h := api.newPackageHost("", nil)
		raw, err := h.AgentRecord(agent.ID)
		require.NoError(t, err)
		want, err := (&packageExportSource{a: api}).AgentRecord(agent.ID)
		require.NoError(t, err)
		require.JSONEq(t, string(want), string(raw), "the Host answers as the export source")
		var got config.AgentConfig
		require.NoError(t, json.Unmarshal(raw, &got))
		require.Equal(t, agent.ID, got.ID)
		require.Equal(t, "Writer", got.Name)
	})

	t.Run("agent_record_unknown_or_bad_id_is_agent_not_found", func(t *testing.T) {
		api := packageAPI(t)
		h := api.newPackageHost("", nil)
		for _, id := range []string{"no-such-agent", "../escape", ""} {
			raw, err := h.AgentRecord(id)
			require.Nil(t, raw)
			requireAgentNotFound(t, err, id)
		}
	})

	t.Run("agent_home_dir_is_under_agents", func(t *testing.T) {
		api := packageAPI(t)
		t.Setenv(config.EnvHome, api.homePath) // oracle: CA87 + lead: resolver and fixture share this installation home.
		h := api.newPackageHost("", nil)
		dir, err := h.AgentHomeDir("host-read-writer")
		require.NoError(t, err)
		require.Equal(t, filepath.Join(api.homePath, "agents", "host-read-writer"), dir)
		for _, id := range []string{"../escape", "a/b", ""} {
			dir, err := h.AgentHomeDir(id)
			require.Empty(t, dir)
			requireAgentNotFound(t, err, id)
		}
	})

	t.Run("builtin_skill_is_a_shipped_skill", func(t *testing.T) {
		h := &packageHost{}
		names := skills.DefaultSkillNames()
		require.NotEmpty(t, names, "fixture: the binary ships built-in skills")
		for _, name := range names {
			require.True(t, h.IsBuiltinSkill(name), "shipped skill %q", name)
		}
		require.True(t, h.IsBuiltinSkill(strings.ToUpper(names[0])), "the skill key is case-insensitive (skills.SkillKey)")
		require.False(t, h.IsBuiltinSkill("my-own-notes-skill"), "a person's skill is not built in")
		require.False(t, h.IsBuiltinSkill(""), "no slug is not built in")
	})
}
