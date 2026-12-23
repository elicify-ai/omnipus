package config_test

// RED for #2183 A1: the saved/running compare form must agree with the loader
// on a Discord connection whose file carries the legacy flat mention_only key.
//
// Oracles (none read off the implementation):
//   - docs/troubleshooting.md, row "An earlier change to this connection did
//     not finish applying": the saved_live_mismatch refusal means the saved
//     and running settings differ because an earlier change was NOT applied.
//     A file that nobody has changed since it was loaded is not an unapplied
//     write, so its saved and loaded forms must compare equal in
//     config.CanonicalChannelInstance — the exact form pkg/gateway's
//     canonicalInstanceBytes compares (pkg/gateway/rest_channels_outbound.go).
//   - decisions/2026-12-10-ca-2183-discord-save-fix.md, item 1: one shared
//     conversion for load and compare; the loader converts flat mention_only
//     into group_trigger.mention_only, so the loaded form's canonical view
//     carries GroupTrigger.MentionOnly == true, and (decision item 3) the
//     flat key itself is preserved for now — its removal is recorded debt.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// decodeSavedChannelsDoc mirrors the saved side of the compare
// (pkg/gateway::decodeChannelsDoc): a plain json decode of the channels
// section of the raw document, with no load-time conversion.
func decodeSavedChannelsDoc(t *testing.T, raw []byte) *config.Config {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	section := map[string]any{}
	for key, value := range doc {
		if strings.EqualFold(key, "channels") {
			section[key] = value
		}
	}
	rawSection, err := json.Marshal(section)
	require.NoError(t, err)
	var cfg config.Config
	require.NoError(t, json.Unmarshal(rawSection, &cfg))
	return &cfg
}

// canonicalJSON returns one instance's compare form, exactly the bytes
// pkg/gateway::canonicalInstanceBytes puts side by side.
func canonicalJSON(t *testing.T, key string, inst config.ChannelInstanceConfig) string {
	t.Helper()
	canonical, known := config.CanonicalChannelInstance(key, inst)
	require.True(t, known, "instrument: discord is a supported channel type")
	raw, err := json.Marshal(canonical)
	require.NoError(t, err)
	return string(raw)
}

// writeDiscordConfigFile writes a minimal raw config.json carrying one Discord
// instance in the exact JSON the caller states. No typed helper writes it.
func writeDiscordConfigFile(t *testing.T, instance string) string {
	t.Helper()
	document := fmt.Sprintf(`{
  "version": %d,
  "channels": {
    "discord": %s
  }
}`, config.CurrentVersion, instance)
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))
	return path
}

func TestCanonicalChannelInstance_LegacyDiscordMentionOnlyMatchesLoadedConfig(t *testing.T) {
	t.Run("legacy flat mention_only file compares equal to its loaded form", func(t *testing.T) {
		path := writeDiscordConfigFile(t, `{
      "type": "discord",
      "enabled": true,
      "token_ref": "QA_A1_DISCORD_TOKEN",
      "mention_only": true,
      "group_trigger": {}
    }`)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		loaded, err := config.LoadConfig(path)
		require.NoError(t, err)
		loadedInst, ok := loaded.Channels["discord"]
		require.True(t, ok, "instrument: the loader keeps the discord instance")

		// Loader semantics (decision item 1): flat mention_only converts into
		// group_trigger.mention_only in the running copy, and the flat key
		// itself stays (its removal is decision item 3's recorded debt).
		require.True(t, loadedInst.GroupTrigger.MentionOnly,
			"the loader converts flat mention_only into group_trigger.mention_only")
		require.True(t, loadedInst.MentionOnly,
			"the legacy flat key is preserved in the running copy, not removed")

		saved := decodeSavedChannelsDoc(t, raw)
		savedInst, ok := saved.Channels["discord"]
		require.True(t, ok, "instrument: the saved side decodes the discord instance")

		// The oracle: a file unchanged since load must compare equal in the
		// compare form. RED today — the loaded canonical view carries
		// group_trigger.mention_only, the saved canonical view does not.
		require.Equal(t, canonicalJSON(t, "discord", loadedInst), canonicalJSON(t, "discord", savedInst),
			"a discord file unchanged since load must compare equal in CanonicalChannelInstance")
	})

	t.Run("control: flat mention_only false compares equal", func(t *testing.T) {
		// The control case: without the legacy flag the two forms already
		// agree, so the legacy subtest is not red for a trivial reason.
		path := writeDiscordConfigFile(t, `{
      "type": "discord",
      "enabled": true,
      "token_ref": "QA_A1_DISCORD_TOKEN",
      "mention_only": false,
      "group_trigger": {}
    }`)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		loaded, err := config.LoadConfig(path)
		require.NoError(t, err)
		loadedInst, ok := loaded.Channels["discord"]
		require.True(t, ok, "instrument: the loader keeps the discord instance")

		saved := decodeSavedChannelsDoc(t, raw)
		savedInst, ok := saved.Channels["discord"]
		require.True(t, ok, "instrument: the saved side decodes the discord instance")

		require.Equal(t, canonicalJSON(t, "discord", loadedInst), canonicalJSON(t, "discord", savedInst),
			"a discord file without the legacy flag compares equal in CanonicalChannelInstance")
	})

	t.Run("control: already nested group_trigger file compares equal", func(t *testing.T) {
		// A file already in the converted form must stay equal — the shared
		// conversion must not disturb files the current panel writes.
		path := writeDiscordConfigFile(t, `{
      "type": "discord",
      "enabled": true,
      "token_ref": "QA_A1_DISCORD_TOKEN",
      "group_trigger": {"mention_only": true}
    }`)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		loaded, err := config.LoadConfig(path)
		require.NoError(t, err)
		loadedInst, ok := loaded.Channels["discord"]
		require.True(t, ok, "instrument: the loader keeps the discord instance")
		require.True(t, loadedInst.GroupTrigger.MentionOnly,
			"instrument: the nested form loads as group_trigger.mention_only")

		saved := decodeSavedChannelsDoc(t, raw)
		savedInst, ok := saved.Channels["discord"]
		require.True(t, ok, "instrument: the saved side decodes the discord instance")

		require.Equal(t, canonicalJSON(t, "discord", loadedInst), canonicalJSON(t, "discord", savedInst),
			"a discord file already in the nested form compares equal in CanonicalChannelInstance")
	})
}
