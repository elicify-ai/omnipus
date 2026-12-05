package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group F2: set_config as a named operation (the (f3a) and (f7)
// bullets of the row). Spec: NM-01 (line 412); the set_config row of the
// named-operations table (revision 11, with revision 12's step 4): today's
// dotSet runs on a typed copy of the document read inside the writer lock, O and
// N are the JSON of the subtree at the key from the typed copy before and after,
// the raw subtree is rebuilt member by member (equal in O and N: keep the raw
// form, or stay absent; changed: write N, a list whole; in O but not in N:
// remove; in neither: keep as stored), the rebuilt document is decoded afresh and
// the value at the key must equal N; "What still needs a refusal" (a changed
// list whose stored elements hold a member nothing decodes, or a failed step 4,
// is refused with the two literal sentences); "Defaults are written only by the
// operation that changes them"; and the literal (f3a) and (f7) bullets of row 72.
//
// Every row runs the real set_config tool of the gateway's own registry
// (wireSystemTools on a real start of a data folder, as group F1 does), so the
// tool runs on the production dependencies. Nothing is mocked. Each row starts
// its own settled folder (dwsStart), so no row leans on another.
//
// Shapes read from the spec text:
//   - "= null keeps the stored subtree byte-identical" is asserted on the exact
//     bytes the file holds for the member (dwxRaw), and on no leaf anywhere
//     changing. What the TOOL answers to a null is not specified and is not
//     asserted: the answer goes into the failure message and into the test log. The object write of the
//     first row proves that the path reaches the writer, so a tool that refused
//     every null would not make the null rows vacuous for the mutations below.
//   - "`= {"future_option": null}` changes nothing" is the whole file being
//     byte-identical (the settled file is in the writer's own form, so a save that
//     changes no value writes nothing).
//   - R9-01: the spec cites TestConfigSet_NullPreservesChannelAdmission in
//     parentheses; no test of that name exists in the repository (grep over every
//     *_test.go). The row is written from the spec's sentence: a channel stored
//     with allow_from [""] still holds [""] after set_config
//     channels.slack.allow_from = null, and a real message from any sender is
//     refused; a missing allow_from (every sender allowed) is the control. The
//     admission check is the production one: channels.NewBaseChannel with the allow
//     list config.InstanceToSlack gives (what the Slack adapter passes), and
//     BaseChannel.HandleMessage, read through the bus.
//   - "clears it exactly as today's tool does" (gateway.preview_enabled = null):
//     today's tool leaves a nil pointer, which the config omits. The row asserts no
//     stored member, the other gateway members kept and the live config's default.
//     A first write of true proves the key reaches the writer.
//   - W10-01 (revision 12): stored duckduckgo without max_results; the load gives 5.
//     The object write and the leaf write both succeed, max_results stays absent,
//     only enabled changes, and the live config still holds 5.
//   - W10-02: a stored provider row holding only the known empty "api_base": ""
//     does not hide anything; the same list change that is refused beside an unknown
//     member succeeds there.
//   - "a replacement providers list with a null element is accepted or refused
//     exactly as today's dotSet and checks decide, and when accepted the stored list
//     decodes to N". Today's checks are not reachable from a test, so the row asserts
//     the two outcomes: refused (an error answer, the file byte-identical) or
//     accepted (the stored list, decoded by the load's decoder, has the JSON N has).
//     N is computed by dwxToday, which repeats today's dotSet on a typed copy
//     (marshal, put the value at the key, marshal, unmarshal back into the copy),
//     and an instrument row proves the helper is no mirror: it gives the spec's own
//     partial-object merge (R7-02: {"enabled": false} keeps max_results 7).
//   - The step-4 mismatch: a Telegram channel stored with allow_from "a b" and
//     set_config channels.telegram.type = "whatsapp": N still holds ["a","b"], the rebuild
//     keeps the stored text, the fresh decode splits it as WhatsApp does (["a b"]),
//     so the write is refused and the file stays byte-identical. The spec allows
//     another guard's refusal instead ("if another guard already refuses this type
//     change, the test asserts that refusal instead and names it"). The only other
//     guard known to the author is the load's own rule that an instance key names
//     its type ("telegram" or "telegram.<slug>"): a channel stored under the key
//     "telegram" cannot become a whatsapp channel without a new key, so every type
//     change is refused by that rule at the fresh decode. The row therefore accepts
//     exactly the two refusals the spec names (the step-4 sentences for the key, or
//     the instance-key refusal), requires the file byte-identical and the live
//     channel unchanged, and logs which one answered (Q-TYPE-GUARD: the spec's
//     concrete step-4 example cannot be reached through a type change).
//
// The tool's text is read from the answer's error.message and compared to the
// spec's sentences, copied literally (dwxRefusal).
//
// Mutations for CHECK (listed, not run by the author):
//  1. set_config writes N whole at the key (no raw rebuild): the unknown member of
//     the object rows is lost, the defaults row gains a max_results, the Telegram
//     text is rewritten as a list;
//  2. set_config sets the raw value at the key without the typed dotSet: the object
//     row loses max_results, the null rows replace the subtree with null, the
//     admission row stores null instead of [""], the preview row stores null;
//  3. null treated as "remove the member": the null row loses the subtree, the
//     admission row opens the channel to every sender;
//  4. step 4 skipped: the type change is saved;
//  5. step 4 comparing the rebuilt raw subtree with N directly instead of decoding
//     the whole copy afresh: the leaf write of the defaults row is refused;
//  6. the unknown-member rule removed: the providers rows beside an unknown member
//     are saved and lose it;
//  7. the unknown-member rule counting every raw member absent from O (a known empty
//     "api_base": "" among them): the control of the providers row is refused.
//
// Expected GREEN on arrival (the named operation exists): a conformance guard, not
// a RED test. Its proof of failability is the two instrument rows and the mutation
// list above.

const (
	dwxDuckKey   = "tools.web.duckduckgo"
	dwxUnknown   = "dwx_unknown"
	dwxSlackID   = "slack"
	dwxTelegram  = "telegram"
	dwxSenderID  = "U0REALSENDER"
	dwxOldBase   = "http://127.0.0.1:8"
	dwxNewBase   = "http://127.0.0.1:9"
	dwxProviders = "providers"
)

func dwxSetConfigGroup(t *testing.T) {
	t.Run("instrument_admission_refuses_an_empty_entry_and_admits_a_missing_list", dwxInstrumentAdmission)
	t.Run("instrument_today_helper_gives_the_spec_merge", dwxInstrumentToday)
	t.Run("f3a_object_and_null_values_of_a_subtree", dwxRowSubtree)
	t.Run("f3a_null_preserves_channel_admission", dwxRowAdmission)
	t.Run("f3a_null_clears_a_pointer_setting", dwxRowPreview)
	t.Run("f3a_a_default_the_load_filled_in_is_not_written", dwxRowDefaults)
	t.Run("f3a_providers_beside_an_unknown_member_and_beside_a_known_empty_one", dwxRowProvidersUnknown)
	t.Run("f3a_a_null_element_in_a_replacement_providers_list", dwxRowProvidersNullElement)
	t.Run("f3a_a_stored_text_allow_from_stays_raw", dwxRowTelegramRaw)
	t.Run("f3a_a_type_change_that_splits_the_text_differently_is_refused", dwxRowTelegramType)
	t.Run("f7_providers_replaced_as_given_or_refused_untouched", dwxRowProvidersReplace)
}

// ---------------------------------------------------------------------------
// Fixtures and helpers.

// dwxHome is a data folder holding user content and dwsConfig() with the row's
// edit applied to the parsed document.
func dwxHome(t *testing.T, edit func(doc map[string]any)) *upgradefix.Home {
	t.Helper()
	h := nsSeedUserContent(t)
	doc := upgradefix.ParseObject(t, "current-shape config", []byte(dwsConfig()))
	if edit != nil {
		edit(doc)
	}
	h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, doc))
	return h
}

// dwxStart is a settled start of dwxHome with the system tools wired.
func dwxStart(t *testing.T, edit func(doc map[string]any)) *dwsFixture {
	t.Helper()
	return dwsStart(t, dwxHome(t, edit), true)
}

// dwxSet is the real set_config tool. A panic inside it is reported as this
// row's failure, with its stack, instead of ending the package's run. Every
// call logs what it wrote and what the tool answered (cut to 400 characters), so
// a green row's log still shows the answers the row did not assert.
func dwxSet(t *testing.T, fx *dwsFixture, key string, value any) *tools.ToolResult {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			require.FailNowf(t, "set_config panicked", "set_config %s panicked: %v\n%s", key, r, debug.Stack())
		}
	}()
	res := fx.tool("set_config").Execute(context.Background(), map[string]any{"key": key, "value": value})
	written, _ := json.Marshal(value)
	answer := res.ForLLM
	if len(answer) > 400 {
		answer = answer[:400] + "..."
	}
	t.Logf("set_config %s = %.200s -> error=%v answer=%s", key, written, res.IsError, answer)
	return res
}

// dwxAnswered renders a tool's answer for a failure message.
func dwxAnswered(res *tools.ToolResult) string {
	return fmt.Sprintf("the tool answered (error=%v): %s", res.IsError, res.ForLLM)
}

// dwxMessage is the message of a tool's error answer (the whole answer text when
// it is not an error object).
func dwxMessage(res *tools.ToolResult) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(res.ForLLM), &body); err == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	return res.ForLLM
}

// dwxRefusal is the spec's text of a refused set_config save ("What still needs
// a refusal"): the first sentence, then for a key under providers the second
// sentence the spec gives for providers, otherwise the generic one.
func dwxRefusal(key string) string {
	second := "Change " + key + " in config.json while Omnipus is stopped."
	if key == dwxProviders || strings.HasPrefix(key, dwxProviders+".") {
		second = "Use configure_provider to change one provider, or edit config.json while Omnipus is stopped."
	}
	return "Not saved: some saved settings in " + key + " can't be carried over by this change, so saving it would delete or change them. " + second
}

// dwxRaw returns the exact bytes the file holds for the member at path.
func dwxRaw(t *testing.T, stored []byte, path ...string) string {
	t.Helper()
	cur := json.RawMessage(stored)
	for _, step := range path {
		var object map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(cur, &object), "the stored bytes before %q are an object", step)
		next, ok := object[step]
		require.True(t, ok, "the stored file holds %s", strings.Join(path, "."))
		cur = next
	}
	return string(cur)
}

// dwxSlackInstance is a disabled Slack channel instance; allowFrom is stored
// only when given.
func dwxSlackInstance(allowFrom ...any) map[string]any {
	inst := map[string]any{"type": "slack", "enabled": false}
	if len(allowFrom) > 0 {
		inst["allow_from"] = allowFrom[0]
	}
	return inst
}

// dwxAdmits reports whether a message from a real sender, delivered to the Slack
// channel built from the instance the load decodes out of the stored bytes, is
// accepted: the production allow-list check (BaseChannel.HandleMessage), read
// through the bus.
func dwxAdmits(t *testing.T, stored []byte, instance string) bool {
	t.Helper()
	cfg, err := config.DecodeDocument(dwDecode(t, stored))
	require.NoError(t, err, "decode the stored document")
	inst, ok := cfg.Channels[instance]
	require.True(t, ok, "the stored document holds the channel %s", instance)
	return dwxAdmitsInstance(t, inst)
}

func dwxAdmitsInstance(t *testing.T, inst config.ChannelInstanceConfig) bool {
	t.Helper()
	sc := config.InstanceToSlack(inst)
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	base := channels.NewBaseChannel("slack", sc, mb, sc.AllowFrom)
	sender := bus.SenderInfo{Platform: "slack", PlatformID: dwxSenderID, CanonicalID: "slack:" + dwxSenderID, Username: "someone"}
	peer := bus.Peer{Kind: bus.PeerDirect, ID: dwxSenderID}
	require.NoError(t, base.HandleMessage(context.Background(), peer, "m1", sender.PlatformID, "C0CHAT", "hello", nil, nil, sender),
		"the channel handles a message from a real sender")
	select {
	case msg := <-mb.InboundChan():
		return msg.Sender.PlatformID == dwxSenderID
	default:
		return false
	}
}

// dwxToday is the JSON of the typed value at a one-segment key after today's
// dotSet: the document decoded the way the load decodes it, marshaled to a
// generic map, the value put at the key, marshaled, and unmarshaled back into
// the typed copy (encoding/json merges an object into the existing struct and
// reuses the existing slice elements).
func dwxToday(t *testing.T, doc map[string]any, key string, value any) string {
	t.Helper()
	typed, err := config.DecodeDocument(doc)
	require.NoError(t, err, "decode the document")
	data, err := json.Marshal(typed)
	require.NoError(t, err)
	var tree map[string]any
	require.NoError(t, json.Unmarshal(data, &tree))
	tree[key] = value
	data, err = json.Marshal(tree)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, typed), "today's dotSet unmarshals into the typed copy")
	return dwxTypedMember(t, typed, key)
}

// dwxTypedMember is the canonical JSON of the member a typed config marshals at key.
func dwxTypedMember(t *testing.T, cfg *config.Config, key string) string {
	t.Helper()
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	var tree map[string]any
	require.NoError(t, json.Unmarshal(data, &tree))
	out, err := json.Marshal(tree[key])
	require.NoError(t, err)
	return string(out)
}

// dwxKnownProviders stores two provider rows that hold only members the type knows;
// the first holds the known empty "api_base": "" (W10-02).
func dwxKnownProviders(doc map[string]any) {
	upgradefix.Set(doc, []any{
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": ""},
		map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB},
	}, dwxProviders)
}

// dwxProviderList is the replacement list the providers rows write: provider A
// with the new endpoint and provider B as stored.
func dwxProviderList() []any {
	return []any{
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsNewEndpointA},
		map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB},
	}
}

// dwxRefused asserts that a save was refused with the spec's sentences for key
// and left the file byte-identical.
func dwxRefused(t *testing.T, fx *dwsFixture, res *tools.ToolResult, key string, stored []byte, why string) {
	t.Helper()
	require.True(t, res.IsError, "%s: the save is refused. %s", why, dwxAnswered(res))
	assert.Equal(t, dwxRefusal(key), dwxMessage(res), "%s: the refusal says what the spec says for %s", why, key)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "%s: the file is byte-identical after the refusal", why)
}

// ---------------------------------------------------------------------------
// Instrument rows.

// Instrument: the admission helper can say both answers. An empty entry in the
// list refuses a real sender; a missing list (every sender allowed) admits one;
// a list that names the sender admits it. Without this the admission row could
// be green because the helper refuses everything.
func dwxInstrumentAdmission(t *testing.T) {
	build := func(allow ...any) []byte {
		doc := upgradefix.ParseObject(t, "current-shape config", []byte(dwsConfig()))
		upgradefix.Set(doc, dwxSlackInstance(allow...), "channels", dwxSlackID)
		return []byte(upgradefix.Marshal(t, doc))
	}
	assert.False(t, dwxAdmits(t, build([]any{""}), dwxSlackID), `instrument: allow_from [""] refuses a real sender`)
	assert.True(t, dwxAdmits(t, build(), dwxSlackID), "instrument: a missing allow_from admits every sender (the spec's control)")
	assert.True(t, dwxAdmits(t, build([]any{"slack:" + dwxSenderID}), dwxSlackID), "instrument: a list naming the sender admits it")
	assert.False(t, dwxAdmits(t, build([]any{"slack:U0SOMEONEELSE"}), dwxSlackID), "instrument: a list naming another sender refuses this one")
}

// Instrument: dwxToday is not a mirror that agrees with everything: for an
// object written over a stored subtree it gives the spec's own partial-object
// merge (R7-02: {"enabled": false} keeps max_results 7), and a null into an int
// member changes nothing.
func dwxInstrumentToday(t *testing.T) {
	doc := upgradefix.ParseObject(t, "current-shape config", []byte(dwsConfig()))
	object := map[string]any{"web": map[string]any{"duckduckgo": map[string]any{"enabled": false}}}
	var subtree map[string]any
	require.NoError(t, json.Unmarshal([]byte(dwxToday(t, doc, "tools", object)), &subtree))
	enabled, _ := dwAt(map[string]any{"tools": subtree}, "tools", "web", "duckduckgo", "enabled")
	maxResults, _ := dwAt(map[string]any{"tools": subtree}, "tools", "web", "duckduckgo", "max_results")
	assert.Equal(t, false, enabled, "instrument: the written member is set")
	assert.Equal(t, float64(7), maxResults, "instrument: the member the object does not name keeps the stored 7 (R7-02)")
	nullMember := map[string]any{"web": map[string]any{"duckduckgo": map[string]any{"max_results": nil}}}
	var nullSubtree map[string]any
	require.NoError(t, json.Unmarshal([]byte(dwxToday(t, doc, "tools", nullMember)), &nullSubtree))
	maxResults, _ = dwAt(map[string]any{"tools": nullSubtree}, "tools", "web", "duckduckgo", "max_results")
	assert.Equal(t, float64(7), maxResults, "instrument: a null into an int member changes nothing")
}

// ---------------------------------------------------------------------------
// (f3a) the subtree shapes of tools.web.duckduckgo.

type dwxSubtreeCase struct {
	name      string
	value     any  // written at tools.web.duckduckgo
	enabled   bool // the stored and the live enabled afterwards
	unchanged bool // the file is byte-identical afterwards
}

func dwxRowSubtree(t *testing.T) {
	for _, c := range []dwxSubtreeCase{
		{name: "an_object_with_one_member_keeps_the_others_R7_02", value: map[string]any{"enabled": false}, enabled: false},
		{name: "null_keeps_the_stored_subtree_byte_identical_R8_01", value: nil, enabled: true, unchanged: true},
		{name: "an_object_with_a_null_member_keeps_that_member", value: map[string]any{"enabled": false, "max_results": nil}, enabled: false},
		{name: "an_object_with_a_member_nothing_knows_changes_nothing", value: map[string]any{"future_option": nil}, enabled: true, unchanged: true},
	} {
		t.Run(c.name, func(t *testing.T) { dwxRunSubtree(t, c) })
	}
}

func dwxRunSubtree(t *testing.T, c dwxSubtreeCase) {
	why := "row 72 (f3a): set_config " + dwxDuckKey + " with the value " + c.name
	fx := dwxStart(t, func(doc map[string]any) {
		upgradefix.Set(doc, map[string]any{"kept": []any{float64(1), float64(2)}}, "tools", "web", "duckduckgo", dwxUnknown)
	})
	beforeBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, beforeBytes)
	require.Equal(t, "7", dwsMaxResults(before), "fixture (instrument): the stored max_results is 7")
	subtreeBefore := dwxRaw(t, beforeBytes, "tools", "web", "duckduckgo")

	res := dwxSet(t, fx, dwxDuckKey, c.value)
	answered := dwxAnswered(res)

	afterBytes := dwFileBytes(t, fx.cfgPath)
	after := dwDecode(t, afterBytes)
	enabled, _ := dwAt(after, "tools", "web", "duckduckgo", "enabled")
	assert.Equal(t, c.enabled, enabled, "%s: enabled afterwards. %s", why, answered)
	assert.Equal(t, "7", dwsMaxResults(after), "%s: max_results 7 stays (a null or a member the value does not name never erases it). %s", why, answered)
	unknown, _ := dwAt(after, "tools", "web", "duckduckgo", dwxUnknown)
	assert.Equal(t, map[string]any{"kept": []any{float64(1), float64(2)}}, unknown,
		"%s: the stored unknown member under duckduckgo stays. %s", why, answered)
	assert.Empty(t, dwsDiff(before, after, dwxDuckKey+".enabled"), "%s: no other leaf changed. %s", why, answered)
	if c.unchanged {
		assert.Equal(t, subtreeBefore, dwxRaw(t, afterBytes, "tools", "web", "duckduckgo"),
			"%s: the stored subtree is byte-identical. %s", why, answered)
		assert.True(t, bytes.Equal(beforeBytes, afterBytes), "%s: the file is byte-identical, nothing changed. %s", why, answered)
	}

	live := fx.st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo
	assert.Equal(t, c.enabled, live.Enabled, "%s: the live config holds enabled %v. %s", why, c.enabled, answered)
	assert.Equal(t, 7, live.MaxResults, "%s: the live config holds max_results 7. %s", why, answered)
}

// ---------------------------------------------------------------------------
// (f3a) R9-01: a null keeps the channel's admission list.

func dwxRowAdmission(t *testing.T) {
	const why = "row 72 (f3a, R9-01): channels.slack.allow_from = null on a channel stored with allow_from [\"\"]"
	key := "channels." + dwxSlackID + ".allow_from"
	fx := dwxStart(t, func(doc map[string]any) {
		upgradefix.Set(doc, dwxSlackInstance([]any{""}), "channels", dwxSlackID)
	})
	beforeBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, beforeBytes)
	stored, _ := dwAt(before, "channels", dwxSlackID, "allow_from")
	require.Equal(t, []any{""}, stored, "fixture (instrument): the channel is stored with allow_from [\"\"]")
	require.False(t, dwxAdmits(t, beforeBytes, dwxSlackID), "fixture (instrument): the stored channel refuses a real sender")
	require.False(t, dwxAdmitsInstance(t, fx.st.rc.agentLoop.GetConfig().Channels[dwxSlackID]),
		"fixture (instrument): the live config refuses a real sender too")

	res := dwxSet(t, fx, key, nil)
	answered := dwxAnswered(res)

	afterBytes := dwFileBytes(t, fx.cfgPath)
	after := dwDecode(t, afterBytes)
	got, present := dwAt(after, "channels", dwxSlackID, "allow_from")
	require.True(t, present, "%s: allow_from is still stored (a missing list lets every sender in). %s", why, answered)
	assert.Equal(t, []any{""}, got, "%s: allow_from is stored as [\"\"]. %s", why, answered)
	assert.False(t, dwxAdmits(t, afterBytes, dwxSlackID),
		"%s: a real message from any sender is refused by the channel the stored file gives. %s", why, answered)
	assert.False(t, dwxAdmitsInstance(t, fx.st.rc.agentLoop.GetConfig().Channels[dwxSlackID]),
		"%s: and by the channel the live config gives. %s", why, answered)
	assert.Empty(t, dwsDiff(before, after), "%s: nothing else changed. %s", why, answered)
}

// ---------------------------------------------------------------------------
// (f3a) gateway.preview_enabled (a *bool) set to null clears it.

func dwxRowPreview(t *testing.T) {
	const why = "row 72 (f3a): gateway.preview_enabled"
	const key = "gateway.preview_enabled"
	fx := dwxStart(t, func(doc map[string]any) { upgradefix.Set(doc, false, "gateway", "preview_enabled") })
	before := dwReadDoc(t, fx.cfgPath)
	stored, _ := dwAt(before, "gateway", "preview_enabled")
	require.Equal(t, false, stored, "fixture (instrument): preview_enabled is stored false")
	require.False(t, fx.st.rc.agentLoop.GetConfig().IsPreviewEnabled(), "fixture (instrument): the live config has previews off")

	// The key reaches the writer: a value is stored.
	res := dwxSet(t, fx, key, true)
	require.False(t, res.IsError, "%s: a value is accepted. %s", why, dwxAnswered(res))
	mid, _ := dwAt(dwReadDoc(t, fx.cfgPath), "gateway", "preview_enabled")
	require.Equal(t, true, mid, "%s: set to true, true is stored (control)", why)

	res = dwxSet(t, fx, key, nil)
	answered := dwxAnswered(res)
	after := dwReadDoc(t, fx.cfgPath)
	_, present := dwAt(after, "gateway", "preview_enabled")
	assert.False(t, present, "%s: null clears the setting, no member is stored for it. %s", why, answered)
	host, _ := dwAt(after, "gateway", "host")
	port, _ := dwAt(after, "gateway", "port")
	assert.Equal(t, "127.0.0.1", host, "%s: the other gateway members stay. %s", why, answered)
	assert.Equal(t, float64(8123), port, "%s: the other gateway members stay. %s", why, answered)
	assert.Empty(t, dwsDiff(before, after, key), "%s: no other leaf changed. %s", why, answered)
	live := fx.st.rc.agentLoop.GetConfig()
	assert.Nil(t, live.Gateway.PreviewEnabled, "%s: the live setting is cleared. %s", why, answered)
	assert.True(t, live.IsPreviewEnabled(), "%s: a cleared setting is the default, previews on. %s", why, answered)
}

// ---------------------------------------------------------------------------
// (f3a) a default the load filled in is not written (W10-01, revision 12).

func dwxRowDefaults(t *testing.T) {
	for _, c := range []struct {
		name  string
		key   string
		value any
	}{
		{name: "an_object_write", key: dwxDuckKey, value: map[string]any{"enabled": false}},
		{name: "a_leaf_write_W10_01", key: dwxDuckKey + ".enabled", value: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			why := "row 72 (f3a): set_config " + c.key + " with duckduckgo stored without max_results"
			fx := dwxStart(t, func(doc map[string]any) {
				upgradefix.Set(doc, map[string]any{"enabled": true}, "tools", "web", "duckduckgo")
			})
			before := dwReadDoc(t, fx.cfgPath)
			require.Equal(t, "absent", dwsMaxResults(before), "fixture (instrument): max_results is not stored")
			require.Equal(t, 5, fx.st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo.MaxResults,
				"fixture (instrument): the load fills max_results in with 5")

			res := dwxSet(t, fx, c.key, c.value)
			require.False(t, res.IsError, "%s: the save succeeds. %s", why, dwxAnswered(res))
			after := dwReadDoc(t, fx.cfgPath)
			enabled, _ := dwAt(after, "tools", "web", "duckduckgo", "enabled")
			assert.Equal(t, false, enabled, "%s: enabled is false. %s", why, dwxAnswered(res))
			assert.Equal(t, "absent", dwsMaxResults(after), "%s: max_results stays absent, a default is never written. %s", why, dwxAnswered(res))
			assert.Empty(t, dwsDiff(before, after, dwxDuckKey+".enabled"), "%s: only enabled changed, nothing was added anywhere. %s", why, dwxAnswered(res))
			live := fx.st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo
			assert.False(t, live.Enabled, "%s: the live config holds enabled false", why)
			assert.Equal(t, 5, live.MaxResults, "%s: the load still gives 5", why)
		})
	}
}

// ---------------------------------------------------------------------------
// (f3a) providers: a changed list beside an unknown member is refused; beside a
// known empty member it is saved.

func dwxRowProvidersUnknown(t *testing.T) {
	t.Run("a_stored_row_with_an_unknown_member_refuses_the_change", func(t *testing.T) {
		const why = "row 72 (f3a): a changed providers list while a stored row holds an unknown member"
		fx := dwxStart(t, nil) // dwsConfig(): both rows hold an unknown member (x and y)
		stored := dwFileBytes(t, fx.cfgPath)

		res := dwxSet(t, fx, dwxProviders, dwxProviderList())
		dwxRefused(t, fx, res, dwxProviders, stored, why)
		assert.Equal(t, map[string]string{"ollama": dwsEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
			"%s: the live config holds the stored endpoints, nothing of the refused change is published", why)
	})
	t.Run("a_stored_row_with_only_the_known_empty_api_base_is_saved_W10_02", func(t *testing.T) {
		const why = "row 72 (f3a, W10-02): the same change while the stored row holds only the known empty api_base"
		fx := dwxStart(t, dwxKnownProviders)
		before := dwReadDoc(t, fx.cfgPath)
		rowsBefore := dwsProviders(t, before)
		require.Equal(t, "", rowsBefore[0]["api_base"], "fixture (instrument): the stored row holds api_base \"\"")

		res := dwxSet(t, fx, dwxProviders, dwxProviderList())
		require.False(t, res.IsError, "%s: the save succeeds. %s", why, dwxAnswered(res))
		after := dwReadDoc(t, fx.cfgPath)
		rows := dwsProviders(t, after)
		require.Len(t, rows, 2, "%s: both rows are stored. %s", why, dwxAnswered(res))
		for i, want := range dwxProviderList() {
			wantMap, ok := want.(map[string]any)
			require.True(t, ok, "%s: provider row %d is a stored map. %s", why, i, dwxAnswered(res))
			for member, value := range wantMap {
				assert.Equal(t, value, rows[i][member], "%s: row %d holds %s as given. %s", why, i, member, dwxAnswered(res))
			}
		}
		assert.Empty(t, dwsDiff(before, after, dwxProviders), "%s: no other key changed. %s", why, dwxAnswered(res))
		assert.Equal(t, map[string]string{"ollama": dwsNewEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
			"%s: the live config holds the given rows", why)
	})
}

// (f3a) a replacement providers list with a null element.
func dwxRowProvidersNullElement(t *testing.T) {
	const why = "row 72 (f3a): a replacement providers list with a null element"
	fx := dwxStart(t, dwxKnownProviders)
	beforeBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, beforeBytes)
	value := []any{nil, map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB}}
	want := dwxToday(t, before, dwxProviders, value)

	res := dwxSet(t, fx, dwxProviders, value)
	answered := dwxAnswered(res)
	afterBytes := dwFileBytes(t, fx.cfgPath)
	if res.IsError {
		assert.True(t, bytes.Equal(beforeBytes, afterBytes), "%s: a refused save leaves the file byte-identical. %s", why, answered)
		return
	}
	decoded, err := config.DecodeDocument(dwDecode(t, afterBytes))
	require.NoError(t, err, "%s: the stored document decodes. %s", why, answered)
	assert.JSONEq(t, want, dwxTypedMember(t, decoded, dwxProviders),
		"%s: an accepted save stores a list that decodes to N, what today's dotSet leaves at the key. %s", why, answered)
}

// ---------------------------------------------------------------------------
// (f3a) the Telegram text allow_from.

// dwxTelegramDoc stores one Telegram channel. The instance key must name its
// own type ("telegram", or "telegram.<slug>"): a key such as "tg" is refused by
// the load itself (U85, the first run, was my fixture using "tg"). A base_url is
// stored so that row two changes a setting that exists.
func dwxTelegramDoc(doc map[string]any) {
	upgradefix.Set(doc, map[string]any{"type": "telegram", "enabled": false, "allow_from": "a b", "base_url": dwxOldBase}, "channels", dwxTelegram)
}

// dwxStoredText is the raw text stored for the channel's allow_from.
func dwxStoredText(t *testing.T, doc map[string]any) any {
	t.Helper()
	got, present := dwAt(doc, "channels", dwxTelegram, "allow_from")
	require.True(t, present, "the channel stores allow_from")
	return got
}

func dwxRowTelegramRaw(t *testing.T) {
	t.Run("a_set_config_that_leaves_the_decoded_list_as_it_is_keeps_the_raw_text", func(t *testing.T) {
		const why = "row 72 (f3a): set_config channels.telegram.allow_from to the list the stored text decodes to"
		fx := dwxStart(t, dwxTelegramDoc)
		beforeBytes := dwFileBytes(t, fx.cfgPath)
		before := dwDecode(t, beforeBytes)
		require.Equal(t, "a b", dwxStoredText(t, before), "fixture (instrument): the text is stored as one string")
		live := fx.st.rc.agentLoop.GetConfig().Channels[dwxTelegram]
		require.Equal(t, []string{"a", "b"}, []string(live.AllowFrom), "fixture (instrument): a Telegram channel splits the text on spaces")

		res := dwxSet(t, fx, "channels."+dwxTelegram+".allow_from", []any{"a", "b"})
		require.False(t, res.IsError, "%s: the save succeeds. %s", why, dwxAnswered(res))
		after := dwReadDoc(t, fx.cfgPath)
		assert.Equal(t, "a b", dwxStoredText(t, after), "%s: the raw text is kept. %s", why, dwxAnswered(res))
		assert.Empty(t, dwsDiff(before, after), "%s: nothing changed. %s", why, dwxAnswered(res))
	})
	t.Run("a_write_of_another_member_keeps_the_raw_text", func(t *testing.T) {
		const why = "row 72 (f3a): set_config channels.telegram.base_url beside a stored text allow_from"
		fx := dwxStart(t, dwxTelegramDoc)
		before := dwReadDoc(t, fx.cfgPath)
		oldBase, _ := dwAt(before, "channels", dwxTelegram, "base_url")
		require.Equal(t, dwxOldBase, oldBase, "fixture (instrument): the channel stores a base_url")

		res := dwxSet(t, fx, "channels."+dwxTelegram+".base_url", dwxNewBase)
		require.False(t, res.IsError, "%s: the save succeeds. %s", why, dwxAnswered(res))
		after := dwReadDoc(t, fx.cfgPath)
		baseURL, _ := dwAt(after, "channels", dwxTelegram, "base_url")
		assert.Equal(t, dwxNewBase, baseURL, "%s: the written member is stored. %s", why, dwxAnswered(res))
		assert.Equal(t, "a b", dwxStoredText(t, after), "%s: the raw text is kept. %s", why, dwxAnswered(res))
		assert.Empty(t, dwsDiff(before, after, "channels."+dwxTelegram+".base_url"), "%s: no other leaf changed. %s", why, dwxAnswered(res))
	})
}

func dwxRowTelegramType(t *testing.T) {
	const why = "row 72 (f3a): set_config channels.telegram.type = whatsapp beside a stored text allow_from \"a b\""
	key := "channels." + dwxTelegram + ".type"
	fx := dwxStart(t, dwxTelegramDoc)
	stored := dwFileBytes(t, fx.cfgPath)

	res := dwxSet(t, fx, key, "whatsapp")
	answered := dwxAnswered(res)
	require.True(t, res.IsError, "%s: the save is refused. %s", why, answered)
	message := dwxMessage(res)
	stepFour := message == dwxRefusal(key)
	instanceKey := strings.Contains(message, "invalid instance key") && strings.Contains(message, `type="whatsapp"`)
	assert.True(t, stepFour || instanceKey,
		"%s: the refusal is the spec's step-4 sentence for the key, or the load's own instance-key refusal naming the new type. %s", why, answered)
	t.Logf("%s: answered by the step-4 sentence=%v, by the instance-key rule=%v: %s", why, stepFour, instanceKey, message)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "%s: the file is byte-identical after the refusal. %s", why, answered)
	live := fx.st.rc.agentLoop.GetConfig().Channels[dwxTelegram]
	assert.Equal(t, "telegram", live.Type, "%s: the live channel is still a Telegram channel, nothing of the refused change is published", why)
	assert.Equal(t, []string{"a", "b"}, []string(live.AllowFrom), "%s: and still splits the text on spaces", why)
}

// ---------------------------------------------------------------------------
// (f7) set_config providers: replaced as given, or refused untouched.

func dwxRowProvidersReplace(t *testing.T) {
	given := []any{
		map[string]any{"provider": "lmstudio", "model": "m1", "api_base": "http://127.0.0.1:1234"},
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsNewEndpointA},
	}
	t.Run("a_stored_unknown_member_refuses_the_replacement_untouched", func(t *testing.T) {
		const why = "row 72 (f7): set_config providers while a stored row holds an unknown member"
		fx := dwxStart(t, nil)
		stored := dwFileBytes(t, fx.cfgPath)

		res := dwxSet(t, fx, dwxProviders, given)
		dwxRefused(t, fx, res, dwxProviders, stored, why)
	})
	t.Run("with_no_unknown_member_the_list_is_replaced_as_given", func(t *testing.T) {
		const why = "row 72 (f7): set_config providers while no stored row holds an unknown member"
		fx := dwxStart(t, dwxKnownProviders)
		before := dwReadDoc(t, fx.cfgPath)

		res := dwxSet(t, fx, dwxProviders, given)
		require.False(t, res.IsError, "%s: the save succeeds. %s", why, dwxAnswered(res))
		after := dwReadDoc(t, fx.cfgPath)
		rows := dwsProviders(t, after)
		require.Len(t, rows, len(given), "%s: the stored list has the given length. %s", why, dwxAnswered(res))
		for i, want := range given {
			wantMap, ok := want.(map[string]any)
			require.True(t, ok, "%s: stored row %d is a map. %s", why, i, dwxAnswered(res))
			for member, value := range wantMap {
				assert.Equal(t, value, rows[i][member], "%s: row %d holds %s as given. %s", why, i, member, dwxAnswered(res))
			}
		}
		assert.Empty(t, dwsDiff(before, after, dwxProviders), "%s: no other key changed. %s", why, dwxAnswered(res))
		assert.Equal(t, map[string]string{"lmstudio": "http://127.0.0.1:1234", "ollama": dwsNewEndpointA},
			dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()), "%s: the live config holds the given rows", why)
	})
}
