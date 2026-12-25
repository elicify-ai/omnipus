package gateway

// RED for #2183 — the settings screen versus the legacy flat
// mention_only key. The screen now reads and writes only
// group_trigger.mention_only, so a Discord connection whose config.json
// carries the old flat "mention_only": true is shown as OFF while the bot
// behaves ON, and saving it OFF cannot turn the setting off (the loader
// converts the surviving flat key back to ON).
//
// The intended server-side behaviour (#2183):
//   1. getChannelConfig answers, for a discord entry, the EFFECTIVE value
//      under group_trigger.mention_only and leaves the old flat key out of
//      the answer; the same for the answer of Configure.
//   2. configureChannel removes the old key from the saved entry when the
//      request carries group_trigger; a request without group_trigger leaves
//      it alone.
//   3. The loader and the saved-vs-running compare stay as they are; nothing
//      rewrites files at start.
//
// Oracles (none read off the implementation):
//   - The intended behaviour above (#2183).
//   - A file that carries both keys is shown as the loader makes of it: the
//     shown value is ON if either of the two is true, exactly like the
//     loader (#2183).
//   - docs/connectors.md, "Mention only": the bot answers a group only when
//     mentioned. The effective state of the setting is what the bot does.
//   - pkg/channels/base.go::BaseChannel.ShouldRespondInGroup is the runtime
//     reader: it reads group_trigger.mention_only only. The flat key has no
//     runtime reader, so the loader's conversion is the only path by which a
//     legacy file's setting takes effect — "effective" therefore means the
//     loader-converted value (decisions/2026-12-10-ca-2183-discord-save-fix.md,
//     item 1: one shared conversion for load and compare).
//   - Issue #2183: users must be able to see and change the setting the bot
//     actually follows.
//
// Every case runs twice, typed and omitted-type: the entry with no "type"
// key under the map key "discord" is the same connection by the ADR-029 key
// grammar, and the intended behaviour does not distinguish them.
//
// RED on 61dc52bd2: each test fails at its first intended-behaviour
// assertion — the answers still carry the flat key and no effective nested
// value (item 1), and a group_trigger-carrying save still leaves the flat key
// on disk so the reload turns the setting back ON (item 2). The
// no-group_trigger request's disk halves pass today and must keep passing
// after the change (the "leaves it alone" half of item 2); its answer halves
// fail (item 1 is not implemented).

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// tLegacyConfigGet issues GET /api/v1/channels/{id} through the production
// route table (bearer auth; the fixture runs with dev-mode bypass off) and
// decodes the answer, which the handler writes as the channel config object.
func tLegacyConfigGet(t *testing.T, f *wu6Fixture, id string) map[string]any {
	t.Helper()
	rec := t14Request(t, f, http.MethodGet, "/api/v1/channels/"+id, "", true)
	require.Equal(t, http.StatusOK, rec.Code, "instrument: the config GET answers: %s", rec.Body.String())
	var answer map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer), "instrument: the config GET answers a JSON object")
	return answer
}

// tLegacyConfigure issues PUT /api/v1/channels/{id}/configure with a raw JSON
// body and decodes the response. The config keys travel in the response's
// additional properties (gen.ChannelConfigureResponse).
func tLegacyConfigure(t *testing.T, f *wu6Fixture, id, body string) gen.ChannelConfigureResponse {
	t.Helper()
	rec := t14Request(t, f, http.MethodPut, "/api/v1/channels/"+id+"/configure", body, true)
	require.Equal(t, http.StatusOK, rec.Code, "instrument: the configure save applies: %s", rec.Body.String())
	var out gen.ChannelConfigureResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), "instrument: the configure answer decodes")
	return out
}

// requireEffectiveMentionOnlyAnswer asserts the ruled answer shape on one
// config map (the GET answer directly, or the Configure response's
// additional properties): the effective value sits under
// group_trigger.mention_only and the old flat key is out of the answer.
func requireEffectiveMentionOnlyAnswer(t *testing.T, answer map[string]any, want bool, where string) {
	t.Helper()
	nested, ok := answer["group_trigger"].(map[string]any)
	require.True(t, ok, "%s: the answer carries a group_trigger object", where)
	require.Equal(t, want, nested["mention_only"],
		"%s: the answer shows the effective setting under group_trigger.mention_only", where)
	_, hasFlat := answer["mention_only"]
	require.False(t, hasFlat,
		"%s: the old flat mention_only key is out of the answer", where)
}

// tLegacyDiskEntry returns one channel's entry as it is persisted in
// config.json right now (the raw disk shape, not a loaded view).
func tLegacyDiskEntry(t *testing.T, f *wu6Fixture, id string) map[string]any {
	t.Helper()
	doc := readOutboundConfigChannelsFile(t, f)
	inst, ok := doc[id].(map[string]any)
	require.True(t, ok, "instrument: the persisted config carries the %s instance", id)
	return inst
}

// Case 1 (typed): a file with the old flat mention_only true — the GET that
// hydrates the settings screen shows the effective ON under
// group_trigger.mention_only, the flat key is out of the answer, and the GET
// does not rewrite the file (#2183: no rewrite at start).
func TestGetChannelConfig_FlatLegacyMentionOnly_AnswersEffectiveSetting(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	answer := tLegacyConfigGet(t, f, "discord")
	requireEffectiveMentionOnlyAnswer(t, answer, true, "GET answers the effective setting")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after),
		"a config read must not rewrite the file (#2183: no rewrite at start)")
}

// Case 1 (omitted type): the same GET for the entry that carries no "type"
// key — under the ADR-029 key grammar the same Discord connection, the same
// answer shape.
func TestGetChannelConfig_OmittedTypeLegacyMentionOnly_AnswersEffectiveSetting(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	answer := tLegacyConfigGet(t, f, "discord")
	requireEffectiveMentionOnlyAnswer(t, answer, true, "GET answers the effective setting")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after),
		"a config read must not rewrite the file (#2183: no rewrite at start)")
}

// Case 2 (typed): saving the switch OFF through the Configure route (the
// request the fixed screen sends: group_trigger.mention_only false) drops the
// old flat key from the saved entry, and the setting stays off across a
// reload — today the surviving flat key turns it back ON, so the setting can
// no longer be turned off in the app.
func TestConfigureChannel_FlatLegacyMentionOnly_SaveOffDropsOldKeyAndStaysOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key from the saved entry")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "the saved entry stores the off value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly,
		"the setting stays off after a reload — the saved file must not carry the flat key any more")
}

// Case 2 (omitted type): the same save-off on the entry without a type key.
func TestConfigureChannel_OmittedTypeLegacyMentionOnly_SaveOffDropsOldKeyAndStaysOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key from the saved entry")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "the saved entry stores the off value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly,
		"the setting stays off after a reload — the saved file must not carry the flat key any more")
}

// Case 3 (typed): an untouched save — the screen hydrates the effective ON
// and sends group_trigger.mention_only true back. The save drops the old flat
// key — what matters is the group_trigger carrier, not the value (#2183) — and
// the setting stays on.
func TestConfigureChannel_FlatLegacyMentionOnly_UntouchedOnSaveDropsOldKey(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":true}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "a group_trigger-carrying save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, true, nested["mention_only"], "the saved entry stores the on value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly, "the setting stays on after the save and a reload")
}

// Case 3 (omitted type): the same untouched save on the entry without a type key.
func TestConfigureChannel_OmittedTypeLegacyMentionOnly_UntouchedOnSaveDropsOldKey(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":true}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "a group_trigger-carrying save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, true, nested["mention_only"], "the saved entry stores the on value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly, "the setting stays on after the save and a reload")
}

// Case 4 (typed): a Configure request that carries NO group_trigger (the
// leave-alone half of #2183) must not touch the old key — and its answer
// still shows the effective setting (the same for the answer of
// Configure). The disk halves hold today and must keep holding after the fix;
// the answer halves fail until the change lands.
func TestConfigureChannel_FlatLegacyMentionOnly_NoGroupTriggerRequestLeavesOldKey(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"allow_from":["discord:98"]}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	require.Equal(t, true, inst["mention_only"],
		"a request without group_trigger leaves the old key exactly as the file had it")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Empty(t, nested, "a request without group_trigger leaves group_trigger untouched")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"the effective setting stays on: the untouched flat key still converts on load")
}

// Case 4 (omitted type): the same no-group_trigger request on the entry
// without a type key.
func TestConfigureChannel_OmittedTypeLegacyMentionOnly_NoGroupTriggerRequestLeavesOldKey(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"allow_from":["discord:98"]}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	require.Equal(t, true, inst["mention_only"],
		"a request without group_trigger leaves the old key exactly as the file had it")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Empty(t, nested, "a request without group_trigger leaves group_trigger untouched")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"the effective setting stays on: the untouched flat key still converts on load")
}

// Case 5 (typed): an old browser tab still sends the flat key — the
// Configure request carries BOTH mention_only and group_trigger. The save
// stores the group_trigger value and drops the flat key anyway, so the
// setting is off after a reload (a surviving flat key would turn it back on
// at load).
func TestConfigureChannel_FlatLegacyMentionOnly_BothKeysSaveDropsOldKey(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"mention_only":true,"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key even when the request also carries it")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "the saved entry stores the off value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly,
		"the setting stays off after a reload — the flat key the old tab sent must not survive the save")
}

// writeRawConflictingMentionOnlyShape rewrites one channel instance RAW into
// the both-keys shape: the legacy flat "mention_only": true beside a
// group_trigger that already says mention_only false — the two keys
// disagree, and the loader resolves the disagreement by turning the setting
// ON. Same raw-write rule as the sibling helpers: a plain json round-trip
// with os.WriteFile, no cfgfile.Save. omitType deletes the "type" key so the
// entry is discord only by its map key (ADR-029 key grammar).
func writeRawConflictingMentionOnlyShape(t *testing.T, f *wu6Fixture, id string, omitType bool) {
	t.Helper()
	raw, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	channelsMap, ok := doc["channels"].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries channels")
	inst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: seeded config carries the discord instance")
	if omitType {
		delete(inst, "type")
	}
	inst["mention_only"] = true
	inst["group_trigger"] = map[string]any{"mention_only": false}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.f1277.configPath, out, 0600))

	// Instrument: the both-keys shape is really on disk.
	var reread map[string]any
	raw, err = os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &reread))
	channelsMap, ok = reread["channels"].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries channels")
	diskInst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries the discord instance")
	require.Equal(t, true, diskInst["mention_only"], "instrument: flat key true on disk")
	nested, ok := diskInst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: group_trigger object on disk")
	require.Equal(t, false, nested["mention_only"], "instrument: nested value false on disk")
	if omitType {
		_, hasType := diskInst["type"]
		require.False(t, hasType, "instrument: the object carries no type key")
	}
}

// writeRawConflictingMentionOnlyFile is the both-keys shape with the type key kept.
func writeRawConflictingMentionOnlyFile(t *testing.T, f *wu6Fixture, id string) {
	t.Helper()
	writeRawConflictingMentionOnlyShape(t, f, id, false)
}

// writeRawOmittedTypeConflictingMentionOnlyFile is the both-keys shape with
// no type key.
func writeRawOmittedTypeConflictingMentionOnlyFile(t *testing.T, f *wu6Fixture, id string) {
	t.Helper()
	writeRawConflictingMentionOnlyShape(t, f, id, true)
}

// Case 6 (typed): a file where BOTH keys exist and disagree — the legacy flat
// mention_only true beside a group_trigger that says false. The loader turns
// the setting ON (the flat true wins while the nested value is false), so the
// shown value must be ON too: ON if either of the two is true, exactly like
// the loader. A screen that shows the nested value alone shows OFF while the
// bot behaves ON.
func TestGetChannelConfig_BothMentionOnlyKeys_AnswersAsTheLoaderTreatsIt(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"instrument: the loader itself treats this file as ON")

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	answer := tLegacyConfigGet(t, f, "discord")
	requireEffectiveMentionOnlyAnswer(t, answer, true, "GET answers the effective setting")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after),
		"a config read must not rewrite the file (no rewrite at start)")
}

// Case 6 (omitted type): the same both-keys file with no type key.
func TestGetChannelConfig_OmittedTypeBothMentionOnlyKeys_AnswersAsTheLoaderTreatsIt(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"instrument: the loader itself treats this file as ON")

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	answer := tLegacyConfigGet(t, f, "discord")
	requireEffectiveMentionOnlyAnswer(t, answer, true, "GET answers the effective setting")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after),
		"a config read must not rewrite the file (no rewrite at start)")
}

// Case 7 (typed): the both-keys file, then a Configure request that carries
// NO group_trigger. The answer must show ON (the loader's view), while the
// save leaves both keys exactly as the file had them.
func TestConfigureChannel_BothMentionOnlyKeys_NoGroupTriggerRequestAnswersOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"allow_from":["discord:98"]}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	require.Equal(t, true, inst["mention_only"],
		"a request without group_trigger leaves the old key exactly as the file had it")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"],
		"a request without group_trigger leaves group_trigger exactly as the file had it")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"the effective setting stays on: the loader turns the surviving flat key back on")
}

// Case 7 (omitted type): the same request on the both-keys file with no type key.
func TestConfigureChannel_OmittedTypeBothMentionOnlyKeys_NoGroupTriggerRequestAnswersOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"allow_from":["discord:98"]}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	require.Equal(t, true, inst["mention_only"],
		"a request without group_trigger leaves the old key exactly as the file had it")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"],
		"a request without group_trigger leaves group_trigger exactly as the file had it")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"the effective setting stays on: the loader turns the surviving flat key back on")
}

// Case 8 (typed): the both-keys file, then a save OFF (the request the fixed
// screen sends: group_trigger.mention_only false). The save drops the old
// flat key and the setting stays off after a reload — this is the guard half:
// with the save-side drop in place it is expected green, and it must stay
// green when the shown-value rule changes.
func TestConfigureChannel_BothMentionOnlyKeys_SaveOffDropsOldKeyAndStaysOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "the saved entry stores the off value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly,
		"the setting stays off after a reload — no flat key survives the save")
}

// Case 8 (omitted type): the same save-off on the both-keys file with no type key.
func TestConfigureChannel_OmittedTypeBothMentionOnlyKeys_SaveOffDropsOldKeyAndStaysOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawOmittedTypeConflictingMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "the saved entry stores the off value nested")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly,
		"the setting stays off after a reload — no flat key survives the save")
}

// writeRawFlatTrueNestedFalseWithPrefixesFile rewrites the discord instance
// RAW into the shape an old screen and a prefix restriction together produce:
// the flat mention_only true beside a group_trigger that says mention_only
// false and carries a prefixes list. Plain json round-trip with os.WriteFile,
// no cfgfile.Save.
func writeRawFlatTrueNestedFalseWithPrefixesFile(t *testing.T, f *wu6Fixture, id string) {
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
	inst["group_trigger"] = map[string]any{"mention_only": false, "prefixes": []any{"/ask"}}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.f1277.configPath, out, 0600))

	// Instrument: the shape is really on disk.
	var reread map[string]any
	raw, err = os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &reread))
	channelsMap, ok = reread["channels"].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries channels")
	diskInst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries the discord instance")
	require.Equal(t, true, diskInst["mention_only"], "instrument: flat key true on disk")
	nested, ok := diskInst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: group_trigger object on disk")
	require.Equal(t, false, nested["mention_only"], "instrument: nested value false on disk")
	require.Equal(t, []any{"/ask"}, nested["prefixes"], "instrument: prefix list on disk")
}

// Guard: a prefix restriction saved beside the setting in group_trigger
// survives both answers and the disk. GET answers the effective value and
// keeps the prefixes; a save that carries no group_trigger leaves the whole
// nested object, and its answer keeps the prefixes too. A presentation that
// rebuilt the nested object with only mention_only, or a save that replaced
// it with a partial one, would silently drop the restriction and the bot
// would answer unprefixed messages.
func TestGroupTriggerPrefixesSurviveGetAndConfigureAnswers(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawFlatTrueNestedFalseWithPrefixesFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly,
		"instrument: the loader turns this file ON")
	require.Equal(t, []string{"/ask"}, live.GroupTrigger.Prefixes,
		"instrument: the loader keeps the prefix restriction")

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	answer := tLegacyConfigGet(t, f, "discord")
	requireEffectiveMentionOnlyAnswer(t, answer, true, "GET answers the effective setting")
	nested, ok := answer["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the GET answer carries group_trigger")
	require.Equal(t, []any{"/ask"}, nested["prefixes"], "GET keeps the saved prefix restriction")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after),
		"a config read must not rewrite the file (no rewrite at start)")

	resp := tLegacyConfigure(t, f, "discord", `{"allow_from":["discord:98"]}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, true, "the Configure answer")
	nestedAnswer, ok := resp.AdditionalProperties["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the Configure answer carries group_trigger")
	require.Equal(t, []any{"/ask"}, nestedAnswer["prefixes"], "the Configure answer keeps the saved prefix restriction")

	inst := tLegacyDiskEntry(t, f, "discord")
	nestedDisk, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "instrument: the saved entry carries group_trigger")
	require.Equal(t, true, inst["mention_only"],
		"a request without group_trigger leaves the old key as the file had it")
	require.Equal(t, false, nestedDisk["mention_only"],
		"a request without group_trigger leaves the nested value as the file had it")
	require.Equal(t, []any{"/ask"}, nestedDisk["prefixes"], "the save keeps the prefix restriction on disk")

	reloadThroughRealLoader(t, f)
	live = f.al.GetConfig().Channels["discord"]
	require.Equal(t, []string{"/ask"}, live.GroupTrigger.Prefixes, "the prefix restriction survives a reload")
}

// requireSavedMentionOnlyOn checks the saved Discord entry after a
// group_trigger save that did not name mention_only: the old flat key is
// gone and mention-only is on, including after a reload.
func requireSavedMentionOnlyOn(t *testing.T, f *wu6Fixture) map[string]any {
	t.Helper()
	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "the saved entry carries group_trigger")
	require.Equal(t, true, nested["mention_only"], "mention-only stays on in the saved entry")
	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.True(t, live.GroupTrigger.MentionOnly, "mention-only stays on after a reload")
	return nested
}

// A prefixes-only group_trigger must not turn mention-only off when the
// stored flat key is what makes the setting on.
func TestConfigureChannel_FlatLegacyMentionOnly_PrefixesRequestKeepsMentionOnlyOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":{"prefixes":["!"]}}`)
	nested := requireSavedMentionOnlyOn(t, f)
	require.Equal(t, []any{"!"}, nested["prefixes"], "the saved entry keeps the prefixes from the request")
}

// An empty group_trigger object must not turn mention-only off either.
func TestConfigureChannel_FlatLegacyMentionOnly_EmptyGroupTriggerKeepsMentionOnlyOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":{}}`)
	requireSavedMentionOnlyOn(t, f)
}

// A null group_trigger must not turn mention-only off. The saved entry
// carries an object with mention-only on.
func TestConfigureChannel_FlatLegacyMentionOnly_NullGroupTriggerKeepsMentionOnlyOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":null}`)
	requireSavedMentionOnlyOn(t, f)
}

// Guard: an explicit group_trigger.mention_only false still turns the
// setting off and drops the old flat key.
func TestConfigureChannel_FlatLegacyMentionOnly_ExplicitOffStillTurnsMentionOnlyOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	resp := tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":false}}`)
	requireEffectiveMentionOnlyAnswer(t, resp.AdditionalProperties, false, "the Configure answer")

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "the saved entry carries group_trigger")
	require.Equal(t, false, nested["mention_only"], "an explicit false turns mention-only off")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly, "mention-only stays off after a reload")
}

// A mention_only member whose value is JSON null is not an explicit choice.
// With the stored flat key true, the save keeps mention-only on.
func TestConfigureChannel_FlatLegacyMentionOnly_NullMentionOnlyKeepsMentionOnlyOn(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":{"mention_only":null}}`)
	requireSavedMentionOnlyOn(t, f)
}

// A mixed-case explicit false is still a choice: it turns mention-only off
// even when the stored flat key is true.
func TestConfigureChannel_FlatLegacyMentionOnly_MixedCaseExplicitOffWins(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":{"MeNtIoN_OnLy":false}}`)

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "the saved entry carries group_trigger")
	keys := foldedKeys(nested, "mention_only")
	require.NotEmpty(t, keys, "the saved entry keeps the explicit mention_only choice")
	require.Equal(t, false, nested[keys[0]], "a mixed-case explicit false turns mention-only off")

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly, "mention-only stays off after a reload")
}

// writeRawFlatMentionOnlyFalseFile stores mention_only false beside an empty
// group_trigger, the shape where the keep-on path must not apply.
func writeRawFlatMentionOnlyFalseFile(t *testing.T, f *wu6Fixture, id string) {
	t.Helper()
	writeRawLegacyMentionOnlyFile(t, f, id)
	raw, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	channelsMap, ok := doc["channels"].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries channels")
	inst, ok := channelsMap[id].(map[string]any)
	require.True(t, ok, "instrument: rewritten config carries the discord instance")
	inst["mention_only"] = false
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.f1277.configPath, out, 0600))
}

// The keep-on path applies only when the stored flat value is true. A flat
// false plus a prefixes-only save stays off.
func TestConfigureChannel_FlatMentionOnlyFalse_PrefixesRequestStaysOff(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawFlatMentionOnlyFalseFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	tLegacyConfigure(t, f, "discord", `{"group_trigger":{"prefixes":["!"]}}`)

	inst := tLegacyDiskEntry(t, f, "discord")
	_, hasFlat := inst["mention_only"]
	require.False(t, hasFlat, "the save drops the old flat key")
	nested, ok := inst["group_trigger"].(map[string]any)
	require.True(t, ok, "the saved entry carries group_trigger")
	require.Equal(t, []any{"!"}, nested["prefixes"], "the saved entry keeps the prefixes from the request")
	if value, present := nested["mention_only"]; present {
		require.Equal(t, false, value, "a flat false does not turn mention-only on")
	}

	reloadThroughRealLoader(t, f)
	live := f.al.GetConfig().Channels["discord"]
	require.False(t, live.GroupTrigger.MentionOnly, "mention-only stays off after a reload")
}

// A group_trigger that is not an object and not JSON null is a caller error.
// The save is refused the same way a typed decode failure is refused, and the
// stored file is left unchanged.
func TestConfigureChannel_FlatLegacyMentionOnly_InvalidGroupTriggerIsRefused(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	rec := t14Request(t, f, http.MethodPut, "/api/v1/channels/discord/configure", `{"group_trigger":"invalid"}`, true)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	requireWireCode(t, body, "could_not_save", "a non-object group_trigger")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after), "a refused save does not change the stored file")
}

// A mention_only value that is a string is not a boolean and not JSON null.
// The save is refused the same way a typed decode failure is refused, and the
// stored file is left unchanged.
func TestConfigureChannel_FlatLegacyMentionOnly_StringMentionOnlyIsRefused(t *testing.T) {
	f, _ := t32Fixture(t, "discord", nil)
	writeRawLegacyMentionOnlyFile(t, f, "discord")
	reloadThroughRealLoader(t, f)

	before, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)

	rec := t14Request(t, f, http.MethodPut, "/api/v1/channels/discord/configure", `{"group_trigger":{"mention_only":"false"}}`, true)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	requireWireCode(t, body, "could_not_save", "a string mention_only")

	after, err := os.ReadFile(f.f1277.configPath)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after), "a refused save does not change the stored file")
}
