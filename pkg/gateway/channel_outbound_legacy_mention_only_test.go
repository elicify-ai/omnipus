package gateway

// RED for #2183 A2/A3: a Discord connection whose config.json carries the
// legacy flat mention_only key must still accept adding an outgoing
// recipient, and the documented disable/enable recovery must clear the
// saved_live_mismatch refusal.
//
// Oracles (none read off the implementation):
//   - GitHub issue #2183, symptom 2: adding a recipient is refused with 409
//     saved_live_mismatch ("An earlier change to this connection did not
//     finish applying") although nothing is half-applied.
//   - docs/troubleshooting.md, row "An earlier change to this connection did
//     not finish applying": that refusal means the saved and running settings
//     differ BECAUSE an earlier change was not applied, and its recovery is
//     "any successful save of this connection, or disable and enable it". A
//     file unchanged since load is not an unapplied write; disable/enable must
//     therefore clear the refusal.
//   - decisions/2026-12-10-ca-2183-discord-save-fix.md item 1: one shared
//     conversion for load and compare. Item 3: removing the flat key is
//     recorded debt — the save must not rewrite the legacy keys either.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/stretchr/testify/require"
)

// writeRawLegacyMentionOnlyFile rewrites the discord instance of the seeded
// config.json RAW — a plain json round-trip written with os.WriteFile, no
// cfgfile.Save — into the legacy shape the founder's live file carries
// (issue #2183): the flat "mention_only": true next to an empty
// "group_trigger". cfgfile.Save would serialise the already-converted typed
// struct, which is exactly why the existing t32 rows never see this file.
func writeRawLegacyMentionOnlyFile(t *testing.T, f *wu6Fixture, id string) {
	t.Helper()
	raw, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	channelsMap, ok := doc["channels"].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries channels")
	inst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries the discord instance")
	inst["mention_only"] = true
	inst["group_trigger"] = map[string]any{}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.f1277.configPath, out, 0600))

	// Instrument: the legacy shape is really on disk.
	var reread map[string]any
	raw, err = os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &reread))
	channelsMap, ok = reread["channels"].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries channels")
	diskInst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries the discord instance")
	require.Equal(t, true, diskInst["mention_only"], "instrument: legacy flat key on disk")
	require.Equal(t, map[string]any{}, diskInst["group_trigger"], "instrument: empty group_trigger object on disk")
}

// reloadThroughRealLoader swaps the live configuration for a real loader run
// over the raw file — the load path a gateway reload takes.
func reloadThroughRealLoader(t *testing.T, f *wu6Fixture) {
	t.Helper()
	require.NoError(t, f.api.refreshConfigAndRewireServices(f.f1277.configPath),
		"instrument: the running copy reloads from disk through the real loader")
}

// requireLegacyRunningState asserts the fixture preconditions the refusal
// oracle needs: the running copy is the real loader's converted form and a
// running adapter confirms added ids.
func requireLegacyRunningState(t *testing.T, f *wu6Fixture, adapter *t13Adapter) {
	t.Helper()
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"instrument: the running copy carries the loader's legacy conversion")
	require.True(t, live.MentionOnly,
		"instrument: the flat key is preserved in the running copy")
	read := t14Read(t, f, "discord")
	require.Equal(t, "running", string(read.Availability.State),
		"instrument: the registered adapter survived the reload and the connection is running")
	require.NotNil(t, adapter, "instrument: the running adapter is the resolve source")
}

func TestPutChannelOutbound_LegacyMentionOnlyFile_AddTargetSaves(t *testing.T) {
	f, adapter := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)
	requireLegacyRunningState(t, f, adapter)

	read := t14Read(t, f, "discord")
	rec := t14Put(t, f, "discord", "agent_may_start", []string{"discord:111"}, read.Revision)
	require.Equal(t, http.StatusOK, rec.Code,
		"adding a recipient to a connection whose file is unchanged since load must save: %s", rec.Body.String())
	var written gen.ChannelOutboundWriteResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &written))
	require.Equal(t, []string{"discord:111"}, written.Outbound.Targets, "the added recipient is the stored list")

	doc := readOutboundConfigChannelsFile(t, f)
	inst, ok := doc["discord"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries the discord instance")
	stored, ok := inst["outbound"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries outbound")
	require.Equal(t, map[string]any{"policy": "agent_may_start", "targets": []any{"discord:111"}}, stored,
		"the added recipient is persisted")

	// Decision item 3: the flat key's removal is recorded debt, not part of
	// the fix — the save must leave the legacy keys exactly as the file had.
	require.Equal(t, true, inst["mention_only"], "the flat legacy key stays on disk")
	require.Equal(t, map[string]any{}, inst["group_trigger"], "group_trigger stays as the file had it")
}

func TestPutChannelOutbound_SavedLiveMismatch_ClearedByDisableEnable(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	// The documented recovery (docs/troubleshooting.md, saved_live_mismatch
	// row): "any successful save of this connection, or disable and enable it".
	disable := t14Request(t, f, http.MethodPut, "/api/v1/channels/discord/disable", "", true)
	require.Equal(t, http.StatusOK, disable.Code, "instrument: disable applies: %s", disable.Body.String())
	enable := t14Request(t, f, http.MethodPut, "/api/v1/channels/discord/enable", "", true)
	require.Equal(t, http.StatusOK, enable.Code, "instrument: enable applies: %s", enable.Body.String())

	// The enable's reload re-runs the loader: the running copy is converted
	// again while the file still carries the legacy shape.
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.Enabled, "instrument: the connection is enabled again")
	require.True(t, live.GroupTrigger.MentionOnly,
		"instrument: the running copy is the loader's converted form after disable/enable")

	// The fixture's running connection, exactly as t32Fixture supplies it
	// (production restarts the real adapter on enable; the fake supplies the
	// running state and the id look-up here).
	restarted := &t13Adapter{BaseChannel: channels.NewBaseChannel("discord", nil, f.bus, nil)}
	restarted.SetRunning(true)
	f.svc.ChannelManager.RegisterChannel("discord", restarted)
	f.svc.ChannelManager.SetPolicySource(f.al.GetConfig)
	requireLegacyRunningState(t, f, restarted)

	read := t14Read(t, f, "discord")
	rec := t14Put(t, f, "discord", "agent_may_start", []string{"discord:111"}, read.Revision)
	require.Equal(t, http.StatusOK, rec.Code,
		"the documented disable-and-enable recovery must clear the saved_live_mismatch refusal: %s", rec.Body.String())

	doc := readOutboundConfigChannelsFile(t, f)
	inst, ok := doc["discord"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries the discord instance")
	stored, ok := inst["outbound"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries outbound")
	require.Equal(t, map[string]any{"policy": "agent_may_start", "targets": []any{"discord:111"}}, stored,
		"the recipient the recovery unblocked is persisted")
}

// writeRawOmittedTypeLegacyMentionOnlyFile rewrites the discord instance RAW
// into the omitted-type legacy shape (CHECK #2183 F1): the object carries no
// "type" key at all — under the ADR-029 key grammar the entry is a Discord
// connection because of its key — with the flat "mention_only": true beside an
// empty "group_trigger". Same raw-write rule as the typed helper above: no
// cfgfile.Save, a plain json round-trip written with os.WriteFile.
func writeRawOmittedTypeLegacyMentionOnlyFile(t *testing.T, f *wu6Fixture, id string) {
	t.Helper()
	raw, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	channelsMap, ok := doc["channels"].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries channels")
	inst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries the discord instance")
	delete(inst, "type")
	inst["mention_only"] = true
	inst["group_trigger"] = map[string]any{}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.f1277.configPath, out, 0600))

	// Instrument: the omitted-type legacy shape is really on disk.
	var reread map[string]any
	raw, err = os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &reread))
	channelsMap, ok = reread["channels"].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries channels")
	diskInst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries the discord instance")
	_, hasType := diskInst["type"]
	require.False(t, hasType, "instrument: the object carries no type key")
	require.Equal(t, true, diskInst["mention_only"], "instrument: legacy flat key on disk")
	require.Equal(t, map[string]any{}, diskInst["group_trigger"], "instrument: empty group_trigger object on disk")
}

// The omitted-type recipient-save path (CHECK #2183 F1): an entry under the
// key "discord" with NO type field, flat mention_only true and an empty
// group_trigger is a supported, loadable Discord connection (ADR-029 key
// grammar; the loader backfills the type). A file in that shape that nobody
// has changed since load must accept adding an outgoing recipient
// (docs/troubleshooting.md, saved_live_mismatch row; decisions/2026-12-10-
// ca-2183-discord-save-fix.md item 1). RED on 268c29c02: the saved canonical
// view skips the conversion (no explicit type) while the loaded canonical view
// applies it, so the unchanged file still reads as an unapplied change.
//
// Relied-on real half-applied-change refusal controls, unchanged and named:
// pkg/gateway/channel_outbound_divergence_spec_test.go::
// TestT32_S28_PermissionSetCasesNeverTransferOrSilentlyExtendAGrant,
// ::TestT32_S28F_SuccessfulRefreshMakesThePreviouslyRefusedExtensionAvailable
// (a real divergence still refuses with 409), and
// ::TestT32_CanonicalCorrespondence_BulkOmittedTypeIsNotASavedLiveMismatch
// (an omitted type alone is no divergence). Removing or relaxing the 409
// guard to turn this test green is not the fix.
func TestPutChannelOutbound_OmittedTypeLegacyMentionOnly_AddTargetSaves(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	// Instruments that hold today: the loader accepts the key-derived entry
	// as discord, and a running adapter confirms added ids.
	live := f.al.GetConfig().Channels["discord"]
	require.Equal(t, "discord", live.Type,
		"instrument: the loader itself accepts the entry as discord (ADR-029 backfill)")
	read := t14Read(t, f, "discord")
	require.Equal(t, "running", string(read.Availability.State),
		"instrument: the registered adapter survived the reload and the connection is running")

	rec := t14Put(t, f, "discord", "agent_may_start", []string{"discord:111"}, read.Revision)
	require.Equal(t, http.StatusOK, rec.Code,
		"adding a recipient on an unchanged omitted-type file must save: %s", rec.Body.String())
	var written gen.ChannelOutboundWriteResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &written))
	require.Equal(t, []string{"discord:111"}, written.Outbound.Targets, "the added recipient is the stored list")

	doc := readOutboundConfigChannelsFile(t, f)
	inst, ok := doc["discord"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries the discord instance")
	stored, ok := inst["outbound"].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries outbound")
	require.Equal(t, map[string]any{"policy": "agent_may_start", "targets": []any{"discord:111"}}, stored,
		"the added recipient is persisted")
	_, hasType := inst["type"]
	require.False(t, hasType, "the save must not invent a type key")
	require.Equal(t, true, inst["mention_only"], "the flat legacy key stays on disk")
	require.Equal(t, map[string]any{}, inst["group_trigger"], "group_trigger stays as the file had it")

	// The decided meaning after the fix (see the pkg/config sibling test for
	// the oracle): the running copy of a key-derived discord entry carries the
	// converted setting, and the flat key stays (decision item 3's debt).
	require.True(t, live.GroupTrigger.MentionOnly,
		"the running copy converts the flat setting of a key-derived discord entry")
	require.True(t, live.MentionOnly, "the flat key is preserved in the running copy")
}
