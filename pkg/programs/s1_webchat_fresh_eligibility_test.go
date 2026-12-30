package programs

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/stretchr/testify/require"
)

func TestS1ProgramsWebChat_FreshEligibility(t *testing.T) {
	for _, source := range []string{"DefaultConfig", "missing_config_file"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			cfg := config.DefaultConfig()
			if source == "missing_config_file" {
				var err error
				cfg, err = config.LoadConfig(filepath.Join(home, "config.json"))
				require.NoError(t, err)
			}
			for _, row := range []struct {
				name string
				json string
			}{
				{"web", `"web"`},
				{"legacy_independent", `["independent"]`},
				{"legacy_web_and_independent", `["web","independent"]`},
			} {
				t.Run(row.name, func(t *testing.T) {
					var origin joborigin.Value
					require.NoError(t, json.Unmarshal([]byte(row.json), &origin))
					require.Equal(t, joborigin.Web, origin)
					allowed, notice := originEligibility(cfg, origin)
					require.True(t, allowed)
					require.Empty(t, notice)
				})
			}
		})
	}
}

func TestS1ProgramsWebChat_EligibilityControls(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg := config.DefaultConfig()
	cfg.Channels["telegram"] = config.ChannelInstanceConfig{}
	allowed, notice := originEligibility(cfg, joborigin.Connector("telegram"))
	require.False(t, allowed, "an untouched connector remains off")
	require.Contains(t, notice, "programs are off for work that came from telegram.")
}

func TestProgramTurnEligibility(t *testing.T) {
	cfg := &config.Config{Channels: map[string]config.ChannelInstanceConfig{"telegram": {}}}
	telegram := joborigin.Connector("telegram")
	t.Run("S39_connector_default_off_withheld_naming_it", func(t *testing.T) {
		allowed, notice := originEligibility(cfg, telegram)
		require.False(t, allowed)
		require.Contains(t, notice, "programs are off for work that came from telegram.")
	})
	t.Run("S40_channel_switched_on_eligible", func(t *testing.T) {
		cfg.Channels["telegram"] = config.ChannelInstanceConfig{ProgramsAllowed: true}
		t.Cleanup(func() { cfg.Channels["telegram"] = config.ChannelInstanceConfig{} })
		allowed, notice := originEligibility(cfg, telegram)
		require.True(t, allowed)
		require.Empty(t, notice)
	})
	t.Run("S41_web_eligible", func(t *testing.T) {
		allowed, notice := originEligibility(cfg, joborigin.Web)
		require.True(t, allowed)
		require.Empty(t, notice)
	})
	t.Run("S44_settings_are_consulted_per_evaluation", func(t *testing.T) {
		cfg.Channels["telegram"] = config.ChannelInstanceConfig{ProgramsAllowed: true}
		allowed, notice := originEligibility(cfg, telegram)
		require.True(t, allowed)
		require.Empty(t, notice)
		cfg.Channels["telegram"] = config.ChannelInstanceConfig{}
		allowed, notice = originEligibility(cfg, telegram)
		require.False(t, allowed)
		require.Contains(t, notice, "programs are off for work that came from telegram.")
	})
	t.Run("damaged_origin_is_ineligible_with_the_recovery_note", func(t *testing.T) {
		cfg.Channels["telegram"] = config.ChannelInstanceConfig{ProgramsAllowed: true}
		allowed, notice := originEligibility(cfg, joborigin.Damaged)
		require.False(t, allowed)
		require.Equal(t, "Omnipus couldn't read who started this job, so this command ran without your logins. Start it again with a new message.", notice)
	})
}
