package config

// FR-009 / S-41 / S-42: expectations come from the spec and the Chief
// Architect's 2026-11-29 web-default ruling. No config migration is requested.
import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS1ProgramsWebChat_DefaultConfig(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg := DefaultConfig()
	require.True(t, cfg.Programs.WebChatAllowed, "FR-009/S-41: a fresh config's never-changed web-chat setting must be ON")
}

func TestS1ProgramsWebChat_FreshFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	path := filepath.Join(home, "config.json")
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "instrument: use the actual missing-file fresh-install path")
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	require.True(t, cfg.Programs.WebChatAllowed, "FR-009/S-41: LoadConfig of a genuine fresh install must allow web chat")
}

func TestS1ProgramsWebChat_OmittedProgramsBlock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	path := filepath.Join(home, "config.json")
	// Chief Architect, 2026-11-29 web-default ruling, Shape item 1: an
	// existing current-schema file with no programs block inherits ON from
	// DefaultConfig, exactly like a fresh install. This is default overlay,
	// NOT a migration, upgrade backfill or an override of an explicit off.
	raw := []byte(fmt.Sprintf(`{"version":%d,"gateway":{"port":5000}}`, CurrentVersion))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	var before map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &before))
	require.NotContains(t, before, "programs", "instrument: the setting truly is absent, not a supplied true")
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	require.True(t, cfg.Programs.WebChatAllowed, "FR-009/S-41 and CA ruling: absent programs inherits web on")
}

func TestS1ProgramsWebChat_SaveOffRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	path := filepath.Join(home, "config.json")
	cfg := DefaultConfig()
	// Establish an actual persisted on -> off sequence, not two fresh
	// zero-value structs that would conceal a serialization omission.
	cfg.Programs.WebChatAllowed = true
	require.NoError(t, saveConfigForTest(path, cfg))
	on, err := LoadConfig(path)
	require.NoError(t, err)
	require.True(t, on.Programs.WebChatAllowed, "instrument: saved on is readable")
	on.Programs.WebChatAllowed = false
	require.NoError(t, saveConfigForTest(path, on))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	var section map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(doc["programs"], &section))
	// This exact key/value assertion catches omitempty TODAY, even though
	// today's wrong default=false would make reload-alone falsely green.
	value, present := section["web_chat_allowed"]
	assert.True(t, present, "S-42: saved off must include the web_chat_allowed key; omitempty loses the person's choice")
	assert.Equal(t, json.RawMessage(`false`), value, "S-42: saved off must be an explicit false, never an omitted key")
	after, err := LoadConfig(path)
	require.NoError(t, err)
	assert.False(t, after.Programs.WebChatAllowed, "S-42/S-123: saved off must remain off after restart, even with the correct on default")
}

func TestS1ProgramsWebChat_ExplicitFalseControl(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	path := filepath.Join(home, "config.json")
	raw := []byte(fmt.Sprintf(`{"version":%d,"programs":{"web_chat_allowed":false}}`, CurrentVersion))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	require.False(t, cfg.Programs.WebChatAllowed, "S-42/S-123: default on must not overwrite the person's explicit false")
}
