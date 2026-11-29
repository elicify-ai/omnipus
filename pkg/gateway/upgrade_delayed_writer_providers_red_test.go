package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group F3: the provider rows (the (f5), (f6) and (f8) bullets of the
// row), through the system agent's real tools on the gateway's own wiring.
// Spec: NM-01 (line 412); the configure_provider row of the named-operations
// table (line 423; the spec's markdown marks are left out of the quotation: "for
// every row of providers whose provider value (trimmed, as the load compares it)
// equals the tool's provider name: set api_key_ref and/or api_base when the call
// gives them. Every other member of every row stays as stored, unknown members
// and stored spelling included. No row with that name: append one row {provider,
// model: <name>, …the given members}"); "Defaults are written only by the
// operation that changes them" (line 431); "What still needs a refusal" (line 433).
//
// The review findings the row names, and what they mean here (the shapes are the
// review's own, ondemand-upgrade-review-4/5/6 under /workspace/logs/skills-tools-1519f/grill):
//   - R4-01: the load trims the provider fields of a row in memory, so a typed
//     view and the stored spelling differ; a save that compared the two refused
//     every retry. (f5) stores a row with surrounding spaces and calls the tool
//     once.
//   - R6-03: a file without providers loads the default list in memory;
//     configure_provider changes every row of one provider and has no row
//     selector. (f6) and (f5) cover both.
//   - R5-01: stored rows [A + unknown x, B + unknown y], the caller's list [B, A]:
//     a delete-and-reinsert save loses a member. "A raw-list permutation should
//     preserve both."
//   - R6-01, with the same stored rows: the caller's list [B, B] (A edited to equal
//     B, the original B kept) must give [B+x, B+y], not [B+y, B+x] ("the hidden
//     payloads change owners/positions"); [B] (A edited to B and the original B
//     removed) loses x or y whatever a save keeps; [C, B] (A removed, an unrelated
//     C inserted) must not attach A's x to the new C.
//
// Rows:
//   - instrument rows: the raw-row reader sees a spelling difference (a
//     byte-for-byte claim could fail); a start of a file without providers writes
//     none and the load fills the default list in memory (the premise of both (f6)
//     rows on that file);
//   - (f5) a provider with two model rows, the second stored with surrounding spaces
//     on provider, model and api_base and an unknown member: one configure_provider
//     call succeeds, both rows get the endpoint, every other stored member and the
//     stored spelling stay, the other provider's row stays, no other key changes;
//   - (f6) a file without providers: configure_provider writes the default list (the
//     rows the load filled in, read from the live config) with that one change;
//     a set_config of an unrelated key on the same file writes no providers; a file
//     with providers: []: configure_provider writes exactly one row; a provider that
//     is not stored is appended as one row and every stored row stays byte for byte;
//   - (f8) the four shapes through set_config providers with a list the stored
//     unknown members cannot be placed in: a refusal (the spec's providers sentence,
//     the file byte-identical) or a save that keeps every member where the review
//     says it belongs; and the same shapes through the real configure_provider: an
//     edit that makes two rows of one provider equal (one call), a reorder, a
//     removal plus an addition, and an edit plus a removal by another writer parked
//     inside the config writer lock (each seen waiting by the barrier). The edit
//     plus removal has two outcomes, both of the spec's disjunction: when the
//     removed row had the same endpoint the provider's revision token is unchanged
//     and the tool saves, keeping the remaining row's own member; when the removed
//     row had another endpoint the token changes, the revision check the spec keeps
//     inside the change (line 429) refuses, nothing of the tool is saved and the
//     live config holds the stored view (line 435).
//
// Source of the expected values. The spec sentences above and the review shapes
// are the oracles. For the default list the spec says (line 431) that "the load
// fills in the default providers in memory" when the file has no providers key,
// that "configure_provider on a file without the key writes the default list with
// its one change" and that an explicitly stored [] "stays empty when loaded"; the
// oracle of the first (f6) row is therefore the typed rows the load holds before
// the call, marshaled, with the one change. The raw spelling reader is proven by
// its instrument row.
//
// Mutations for CHECK (the author ran none):
//  1. configureProviderRows matches rows by comparing a typed copy loaded before the
//     lock with its edited copy (or by matching old and new rows): (f5), the
//     removal rows and (f8) turn red, x and y change owners;
//  2. configure_provider writes the live typed list instead of editing the stored
//     rows: the spelling and unknown members of (f5) are lost, (f6)'s byte-for-byte
//     row changes;
//  3. the provider name compared without trimming: row two of (f5) is not changed;
//  4. configure_provider starts from an empty list when the key is absent: (f6)
//     writes one row, not the default list;
//  5. set_config writes providers while changing an unrelated key (the load's
//     defaults saved): (f6)'s second row names them;
//  6. an explicit [] treated as absent: (f6)'s third row writes the whole list;
//  7. a new provider inserted first or the stored rows rewritten: (f6)'s fourth row;
//  8. set_config saves a changed providers list by position or by equal rows: the
//     (f8) shapes are accepted and the saved members change owner or vanish;
//  9. the revision comparison skipped inside the change: the refusal row's tool
//     saves instead of refusing (the row requires the refusal).
//
// Expected GREEN on arrival (the named operations exist): a conformance guard,
// not a RED test. Its proof of failability is the instrument rows and the mutation
// list above. Reuses dwxStart, dwxSet, dwxRefused, dwxRefusal and dwxAnswered of
// group F2 (the spec's literal refusal sentences live there once).

const (
	dwyProviders = "providers"
	dwyUnknown   = "dwy_unknown"
	// dwyThirdBase is the endpoint of the provider another writer adds in (f8).
	dwyThirdBase = "http://127.0.0.1:1234"
)

func dwyProviderRowsGroup(t *testing.T) {
	t.Run("instrument_the_raw_row_reader_sees_spelling", dwyInstrumentRawRows)
	t.Run("instrument_a_start_without_providers_writes_none_and_loads_the_defaults", dwyInstrumentDefaults)
	t.Run("f5_two_model_rows_one_with_spaces_and_an_unknown_member", dwyRowTwoModelRows)
	t.Run("f6_no_providers_key_configure_provider_writes_the_default_list_with_one_change", dwyRowNoProvidersConfigure)
	t.Run("f6_no_providers_key_an_unrelated_set_config_writes_no_providers", dwyRowNoProvidersSetConfig)
	t.Run("f6_an_empty_providers_list_gets_exactly_one_row", dwyRowEmptyProviders)
	t.Run("f6_a_new_provider_is_appended_and_every_stored_row_stays_byte_for_byte", dwyRowNewProvider)
	t.Run("f8_set_config_providers_list_shapes", dwyRowListShapes)
	t.Run("f8_configure_provider_edit_that_makes_two_rows_equal", dwyRowEditMakesEqual)
	t.Run("f8_configure_provider_after_another_writer_reordered", dwyRowReorder)
	t.Run("f8_configure_provider_after_another_writer_removed_one_row_and_added_another", dwyRowRemoveAndAdd)
	t.Run("f8_configure_provider_after_another_writer_removed_a_same_endpoint_row_of_the_same_provider", dwyRowRemoveSameEndpointRow)
	t.Run("f8_configure_provider_refused_after_another_writer_removed_a_row_that_changes_the_provider", dwyRowRemoveChangesTheProvider)
}

// ---------------------------------------------------------------------------
// Fixtures.

// dwyUnknownX and dwyUnknownY are the stored unknown members of dwsConfig()'s two
// provider rows, as the document decodes them.
func dwyUnknownX() map[string]any { return map[string]any{"kept": "x", "n": float64(1)} }
func dwyUnknownY() []any          { return []any{float64(1), float64(2), float64(3)} }

// dwyNoProviders stores no providers key (nor the old model_list).
func dwyNoProviders(doc map[string]any) { upgradefix.Delete(doc, dwyProviders) }

// dwyEmptyProviders stores an explicit empty list.
func dwyEmptyProviders(doc map[string]any) { upgradefix.Set(doc, []any{}, dwyProviders) }

// dwyTwoModelRows is (f5)'s file: provider ollama with two model rows, the second
// stored with surrounding spaces (provider, model and api_base) and an unknown
// member, and provider vllm with its unknown member as dwsConfig() stores it.
func dwyTwoModelRows(doc map[string]any) {
	upgradefix.Set(doc, []any{
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsEndpointA, "dws_unknown_x": dwyUnknownX()},
		map[string]any{
			"provider": "  ollama ", "model": " llama3-b ", "api_base": " " + dwsEndpointA + " ",
			dwyUnknown: map[string]any{"kept": "y2", "n": float64(2)},
		},
		map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB, "dws_unknown_y": dwyUnknownY()},
	}, dwyProviders)
}

// dwySameProviderRows is (f8)'s file for the real configure_provider: two rows of
// ONE provider with the same model and different endpoints (load balancing: the
// load allows several rows with the same provider and model), each with its own
// unknown member, and a third provider's row.
func dwySameProviderRows(doc map[string]any) {
	upgradefix.Set(doc, []any{
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsEndpointA, "dws_unknown_x": dwyUnknownX()},
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsNewEndpointB, "dws_unknown_y": dwyUnknownY()},
		map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB, dwyUnknown: "z"},
	}, dwyProviders)
}

// dwySameEndpointRows is (f8)'s file for the removal that leaves the provider's
// revision token alone: two model rows of ONE provider at the same endpoint, each
// with its own unknown member, and a third provider's row.
func dwySameEndpointRows(doc map[string]any) {
	upgradefix.Set(doc, []any{
		map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsEndpointA, "dws_unknown_x": dwyUnknownX()},
		map[string]any{"provider": "ollama", "model": "llama3-b", "api_base": dwsEndpointA, "dws_unknown_y": dwyUnknownY()},
		map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB, dwyUnknown: "z"},
	}, dwyProviders)
}

// dwyThirdRow is the provider row another writer adds in (f8).
func dwyThirdRow() map[string]any {
	return map[string]any{"provider": "lmstudio", "model": "m1", "api_base": dwyThirdBase}
}

// ---------------------------------------------------------------------------
// Helpers.

// dwyNames lists the provider names of the typed rows, in order.
func dwyNames(rows []*config.ModelConfig) []string {
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		if r != nil {
			names = append(names, r.Provider)
		}
	}
	return names
}

// dwyRowsAsDocument is the JSON form of typed provider rows, as a decoded document holds them.
func dwyRowsAsDocument(t *testing.T, rows []*config.ModelConfig) []map[string]any {
	t.Helper()
	data, err := json.Marshal(rows)
	require.NoError(t, err, "marshal the typed rows")
	var out []map[string]any
	require.NoError(t, json.Unmarshal(data, &out), "decode the marshaled rows")
	return out
}

// dwyRawRows returns the exact bytes the file holds for every providers row
// (insignificant whitespace between tokens removed, nothing else): surrounding
// spaces, escapes and number spellings are kept.
func dwyRawRows(t *testing.T, stored []byte) []string {
	t.Helper()
	var doc struct {
		Providers []json.RawMessage `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(stored, &doc), "the stored file is a JSON object")
	rows := make([]string, 0, len(doc.Providers))
	for _, raw := range doc.Providers {
		var compact bytes.Buffer
		require.NoError(t, json.Compact(&compact, raw), "compact a stored row")
		rows = append(rows, compact.String())
	}
	return rows
}

// dwyConfigureArgs is the call of the real configure_provider with the revision
// list_providers gives for the name ("absent" for a name that is not stored),
// read before anything is parked.
func dwyConfigureArgs(t *testing.T, fx *dwsFixture, name, base string) map[string]any {
	t.Helper()
	list := dwsListProviders(t, fx, name)
	require.Len(t, list, 1, "list_providers answers for the one name %s", name)
	return map[string]any{"name": name, "api_base": base, "expected_revision": list[0].Revision}
}

// dwyConfigure is one call of the real configure_provider. A panic inside it is
// reported as this row's failure, with its stack; every call logs the answer
// (cut to 300 characters).
func dwyConfigure(t *testing.T, fx *dwsFixture, name, base string) *tools.ToolResult {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			require.FailNowf(t, "configure_provider panicked", "configure_provider %s panicked: %v\n%s", name, r, debug.Stack())
		}
	}()
	args := dwyConfigureArgs(t, fx, name, base)
	res := fx.tool("configure_provider").Execute(context.Background(), args)
	answer := res.ForLLM
	if len(answer) > 300 {
		answer = answer[:300] + "..."
	}
	t.Logf("configure_provider %s api_base=%s (revision %v) -> error=%v answer=%s", name, base, args["expected_revision"], res.IsError, answer)
	return res
}

// dwyRace runs the real configure_provider behind another writer that is parked
// inside the config.json writer lock: the other writer is seen parked at its
// write, the tool is started, seen waiting for the lock by the stack barrier, and
// nothing is replaced while the first writer is parked. It returns the stored
// bytes from before, the tool run, the parker and the other writer's run; the
// caller finishes both with dwyFinishSaved or dwyFinishRefused.
func dwyRace(t *testing.T, fx *dwsFixture, otherName string, other func(m map[string]any) error, args map[string]any) (stored []byte, tr *dwsToolRun, pk *dwParker, direct *dwRun) {
	t.Helper()
	stored = dwFileBytes(t, fx.cfgPath)
	pk = dwParkFirstWrite(t, fx.cfgPath)
	direct = pk.Track(dwGo(dwsDirect(fx.cfgPath, other)))
	dwWaitWriteParked(t, pk, direct, "the other writer ("+otherName+")")
	tr = dwsStartTool(fx, pk, "configure_provider", args)
	dwWaitLockWaiter(t, "configure_provider", tr.run, tr.outcome, dwConfigFrame, dwsToolFrame)
	dwsHeldBack(t, fx, pk, stored, tr.run, "the other writer", "configure_provider")
	return stored, tr, pk, direct
}

// dwyFinishSaved releases the parked writer. Both end without an error and
// replace the file once each, the tool last: its write is the file that stays.
// It returns the two writes in commit order.
func dwyFinishSaved(t *testing.T, fx *dwsFixture, pk *dwParker, direct *dwRun, tr *dwsToolRun) [][]byte {
	t.Helper()
	dwsFinish(t, pk, direct, tr.run, "the other writer", "configure_provider")
	writes := pk.Writes()
	require.Len(t, writes, 2, "two replaces of config.json in all, the other writer's and the tool's. %s", tr.outcome())
	require.True(t, bytes.Equal(writes[1], dwFileBytes(t, fx.cfgPath)), "the tool's write is the file that stays")
	return writes
}

// dwyFinishRefused releases the parked writer. It ends without an error, the tool
// answers an error and replaces nothing: the other writer's write is the one
// replace there was and the file that stays. It returns that one write.
func dwyFinishRefused(t *testing.T, fx *dwsFixture, pk *dwParker, direct *dwRun, tr *dwsToolRun) [][]byte {
	t.Helper()
	pk.Release()
	direct.wait(t, "the other writer")
	tr.run.wait(t, "configure_provider")
	require.NoError(t, direct.err, "the other writer must end without an error")
	require.Error(t, tr.run.err, "configure_provider is refused. %s", tr.outcome())
	t.Logf("the refusal: %s", tr.outcome())
	writes := pk.Writes()
	require.Len(t, writes, 1, "one replace of config.json in all, the other writer's: the refused tool replaced nothing. %s", tr.outcome())
	require.True(t, bytes.Equal(writes[0], dwFileBytes(t, fx.cfgPath)), "the other writer's write is the file that stays")
	return writes
}

// dwyRowsOf returns the provider rows of a list a writer saved, for the in-lock changes below.
func dwyRowsOf(m map[string]any) ([]any, error) {
	rows, ok := m[dwyProviders].([]any)
	if !ok {
		return nil, fmt.Errorf("fixture: the stored document has no providers list")
	}
	return rows, nil
}

// dwySwapFirstTwo is another writer's change that reorders the stored rows.
func dwySwapFirstTwo(m map[string]any) error {
	rows, err := dwyRowsOf(m)
	if err != nil || len(rows) < 2 {
		return fmt.Errorf("fixture: need two stored rows: %v", err)
	}
	rows[0], rows[1] = rows[1], rows[0]
	return nil
}

// dwyReplaceFirstWithThird is another writer's change that removes the first
// stored row and adds the third provider's row at the end.
func dwyReplaceFirstWithThird(m map[string]any) error {
	rows, err := dwyRowsOf(m)
	if err != nil || len(rows) < 2 {
		return fmt.Errorf("fixture: need two stored rows: %v", err)
	}
	m[dwyProviders] = append(append([]any{}, rows[1:]...), dwyThirdRow())
	return nil
}

// dwyRemoveSecond is another writer's change that removes the second stored row.
func dwyRemoveSecond(m map[string]any) error {
	rows, err := dwyRowsOf(m)
	if err != nil || len(rows) < 3 {
		return fmt.Errorf("fixture: need three stored rows: %v", err)
	}
	m[dwyProviders] = append(append([]any{}, rows[:1]...), rows[2:]...)
	return nil
}

// dwyHasMember reports whether any row holds the member.
func dwyHasMember(rows []map[string]any, member string) bool {
	for _, row := range rows {
		if _, ok := row[member]; ok {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Instrument rows.

// Instrument: the raw-row reader keeps surrounding spaces, an escape and a number's
// spelling, so a byte-for-byte comparison of rows could fail when a save
// normalises a row (trims a field, rewrites an escape or a number).
func dwyInstrumentRawRows(t *testing.T) {
	stored := []byte(`{"providers": [ {"provider": "  a ", "model": "é",  "n": 1.50}, {"provider": "b"} ]}`)
	rows := dwyRawRows(t, stored)
	require.Len(t, rows, 2, "instrument: the reader finds both rows")
	assert.Equal(t, `{"provider":"  a ","model":"é","n":1.50}`, rows[0],
		"instrument: the reader keeps the surrounding spaces, the escape and the number as stored")
	assert.Equal(t, `{"provider":"b"}`, rows[1], "instrument: the second row")
	trimmed := dwyRawRows(t, []byte(`{"providers": [{"provider": "a", "model": "é", "n": 1.5}]}`))
	assert.NotEqual(t, rows[0], trimmed[0], "instrument: a trimmed, unescaped, renumbered row is a different raw row")
}

// Instrument: a start of a file that stores no providers key writes none (the
// spec: "No other operation, no load and no other save writes default values"),
// and the load fills the default list in memory, so "the default list with that
// one change" has something to compare with and the rows below are not vacuous.
func dwyInstrumentDefaults(t *testing.T) {
	h := dwxHome(t, dwyNoProviders)
	nsGuardProcess(t)
	cfgPath := h.Path(upgradefix.ConfigRel)
	nsBoot(t, h.Dir).stop() // the first start: it completes the global skill levels, nothing about providers
	first := dwReadDoc(t, cfgPath)
	_, stored := dwAt(first, dwyProviders)
	assert.False(t, stored, "no load writes default values: the first start of a file without providers stored a providers list")
	_, oldName := dwAt(first, "model_list")
	assert.False(t, oldName, "the first start stored the old name of the list")

	st := nsBoot(t, h.Dir)
	live := st.rc.agentLoop.GetConfig().Providers
	names := dwyNames(live)
	assert.Greater(t, len(live), 2, "the load fills in the default list in memory; it holds more than two rows")
	assert.Contains(t, names, "ollama", "the default list holds an ollama row")
	assert.Contains(t, names, "vllm", "the default list holds a vllm row")
	count := 0
	for _, name := range names {
		if name == "ollama" {
			count++
		}
	}
	assert.Equal(t, 1, count, "the default list holds exactly one ollama row, so the one change is one row")
}

// ---------------------------------------------------------------------------
// Row (f5): two model rows of one provider, one stored with spaces and an unknown member.

func dwyRowTwoModelRows(t *testing.T) {
	const why = "row 72 (f5): configure_provider for a provider with two model rows, one stored with surrounding spaces and an unknown member"
	fx := dwxStart(t, dwyTwoModelRows)
	storedBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, before)
	require.Len(t, rowsBefore, 3, "fixture (instrument): three stored rows")
	require.Equal(t, "  ollama ", rowsBefore[1]["provider"], "fixture (instrument): the second row is stored with surrounding spaces on provider")
	require.Equal(t, " llama3-b ", rowsBefore[1]["model"], "fixture (instrument): and on model")
	live := fx.st.rc.agentLoop.GetConfig().Providers
	require.Equal(t, []string{"ollama", "ollama", "vllm"}, dwyNames(live),
		"fixture (instrument): the load trims the provider field, so the typed view holds two ollama rows while the file keeps the spaces (R4-01)")
	require.Equal(t, "llama3-b", live[1].Model, "fixture (instrument): the load trims the model too, the file does not")

	res := dwyConfigure(t, fx, "ollama", dwsNewEndpointA) // one call: "on the first try"
	require.False(t, res.IsError, "%s: the tool saves on the first try. %s", why, dwxAnswered(res))

	after := dwReadDoc(t, fx.cfgPath)
	rows := dwsProviders(t, after)
	require.Len(t, rows, 3, "%s: all three rows are stored. %s", why, dwxAnswered(res))
	assert.Equal(t, dwsNewEndpointA, rows[0]["api_base"], "%s: the first row changes", why)
	assert.Equal(t, dwsNewEndpointA, rows[1]["api_base"], "%s: the second row changes too, whatever its stored spelling", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[0], "api_base"), "%s: every other member of the first row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[1], "api_base"), "%s: every other member of the second row stays as stored", why)
	assert.Equal(t, "  ollama ", rows[1]["provider"], "%s: the stored spelling of provider stays, spaces included", why)
	assert.Equal(t, " llama3-b ", rows[1]["model"], "%s: the stored spelling of model stays, spaces included", why)
	assert.Equal(t, map[string]any{"kept": "y2", "n": float64(2)}, rows[1][dwyUnknown], "%s: the second row's unknown member stays", why)
	assert.Equal(t, dwyUnknownX(), rows[0]["dws_unknown_x"], "%s: the first row's unknown member stays", why)
	assert.Empty(t, dwsDiff(rowsBefore[2], rows[2]), "%s: the other provider's row stays as stored", why)
	assert.Empty(t, dwsDiff(before, after, dwyProviders), "%s: no other key changed", why)

	liveAfter := fx.st.rc.agentLoop.GetConfig().Providers
	require.Len(t, liveAfter, 3, "%s: the live config holds three rows", why)
	assert.Equal(t, []string{dwsNewEndpointA, dwsNewEndpointA, dwsEndpointB},
		[]string{liveAfter[0].APIBase, liveAfter[1].APIBase, liveAfter[2].APIBase}, "%s: the live rows hold the stored endpoints", why)
}

// ---------------------------------------------------------------------------
// Row (f6): no providers key, an empty list, a new provider.

func dwyRowNoProvidersConfigure(t *testing.T) {
	const why = "row 72 (f6): configure_provider on a file without providers"
	fx := dwxStart(t, dwyNoProviders)
	before := dwReadDoc(t, fx.cfgPath)
	_, stored := dwAt(before, dwyProviders)
	require.False(t, stored, "fixture (instrument): the file stores no providers key")
	liveBefore := fx.st.rc.agentLoop.GetConfig().Providers
	require.Greater(t, len(liveBefore), 2, "fixture (instrument): the load filled in the default list in memory")
	want := dwyRowsAsDocument(t, liveBefore)
	changed := 0
	for _, row := range want {
		if row["provider"] == "ollama" {
			row["api_base"] = dwsNewEndpointA
			changed++
		}
	}
	require.Equal(t, 1, changed, "fixture (instrument): the default list holds exactly one ollama row")

	res := dwyConfigure(t, fx, "ollama", dwsNewEndpointA)
	require.False(t, res.IsError, "%s: configure_provider answers: %s", why, dwxAnswered(res))

	after := dwReadDoc(t, fx.cfgPath)
	rows := dwsProviders(t, after)
	require.Len(t, rows, len(want), "%s: the stored list is the default list, row for row. %s", why, dwxAnswered(res))
	for i := range want {
		assert.Equal(t, want[i], rows[i], "%s: row %d is the default row, with the one change on the ollama row", why, i)
	}
	assert.Empty(t, dwsDiff(before, after, dwyProviders), "%s: no other key changed", why)
	liveAfter := fx.st.rc.agentLoop.GetConfig().Providers
	assert.Len(t, liveAfter, len(want), "%s: the live config holds the stored list", why)
	assert.Equal(t, dwsNewEndpointA, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig())["ollama"], "%s: the live ollama row holds the change", why)
}

func dwyRowNoProvidersSetConfig(t *testing.T) {
	const why = "row 72 (f6): set_config of an unrelated key on a file without providers"
	fx := dwxStart(t, dwyNoProviders)
	before := dwReadDoc(t, fx.cfgPath)
	liveCount := len(fx.st.rc.agentLoop.GetConfig().Providers)
	require.Greater(t, liveCount, 2, "fixture (instrument): the load filled in the default list in memory")

	res := dwxSet(t, fx, dwsMaxResultsKey, float64(11))
	require.False(t, res.IsError, "%s: set_config answers: %s", why, dwxAnswered(res))

	after := dwReadDoc(t, fx.cfgPath)
	assert.Equal(t, "11", dwsMaxResults(after), "%s: the key is saved", why)
	_, providers := dwAt(after, dwyProviders)
	assert.False(t, providers, "%s: no providers list is written", why)
	_, oldName := dwAt(after, "model_list")
	assert.False(t, oldName, "%s: no model_list is written", why)
	assert.Empty(t, dwsDiff(before, after, dwsMaxResultsKey), "%s: no other key changed", why)
	live := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, 11, live.Tools.Web.DuckDuckGo.MaxResults, "%s: the live config holds the saved key", why)
	assert.Len(t, live.Providers, liveCount, "%s: the live config still holds the default list the load fills in", why)
}

func dwyRowEmptyProviders(t *testing.T) {
	const why = "row 72 (f6, revision 9, N7-01): configure_provider on a file with providers: []"
	fx := dwxStart(t, dwyEmptyProviders)
	before := dwReadDoc(t, fx.cfgPath)
	raw, stored := dwAt(before, dwyProviders)
	require.True(t, stored, "fixture (instrument): the file stores the providers key")
	require.Equal(t, []any{}, raw, "fixture (instrument): the stored list is empty")
	// Spec line 431: "An explicitly stored empty list [] stays empty when loaded,
	// so configure_provider appends only its one row there".
	require.Empty(t, fx.st.rc.agentLoop.GetConfig().Providers,
		"fixture (instrument): an explicitly stored empty list stays empty when loaded (spec line 431)")
	t.Logf("instrument: list_providers says %q for ollama before the call", dwsListProviders(t, fx, "ollama")[0].Revision)

	res := dwyConfigure(t, fx, "ollama", dwsNewEndpointA)
	require.False(t, res.IsError, "%s: configure_provider answers: %s", why, dwxAnswered(res))

	after := dwReadDoc(t, fx.cfgPath)
	rows := dwsProviders(t, after)
	require.Len(t, rows, 1, "%s: exactly one row is written. %s", why, dwxAnswered(res))
	assert.Equal(t, map[string]any{"provider": "ollama", "model": "ollama", "api_base": dwsNewEndpointA}, rows[0],
		"%s: the row is {provider, model: <name>, the given members}", why)
	assert.Empty(t, dwsDiff(before, after, dwyProviders), "%s: no other key changed", why)
	live := fx.st.rc.agentLoop.GetConfig().Providers
	require.Len(t, live, 1, "%s: the live config holds the one row", why)
	assert.Equal(t, dwsNewEndpointA, live[0].APIBase, "%s: and its endpoint", why)
}

func dwyRowNewProvider(t *testing.T) {
	const why = "row 72 (f6): configure_provider for a provider that is not stored"
	fx := dwxStart(t, nil) // dwsConfig(): ollama and vllm, each with an unknown member
	storedBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, storedBytes)
	rawBefore := dwyRawRows(t, storedBytes)
	require.Len(t, rawBefore, 2, "fixture (instrument): two stored rows")
	require.Equal(t, "absent", dwsListProviders(t, fx, "lmstudio")[0].Revision, "fixture (instrument): lmstudio is not stored")

	res := dwyConfigure(t, fx, "lmstudio", dwsNewEndpointA)
	require.False(t, res.IsError, "%s: configure_provider answers: %s", why, dwxAnswered(res))

	afterBytes := dwFileBytes(t, fx.cfgPath)
	rawAfter := dwyRawRows(t, afterBytes)
	require.Len(t, rawAfter, 3, "%s: one row is appended. %s", why, dwxAnswered(res))
	assert.Equal(t, rawBefore[0], rawAfter[0], "%s: the first stored row is byte for byte as it was", why)
	assert.Equal(t, rawBefore[1], rawAfter[1], "%s: the second stored row is byte for byte as it was", why)
	after := dwDecode(t, afterBytes)
	rows := dwsProviders(t, after)
	assert.Equal(t, map[string]any{"provider": "lmstudio", "model": "lmstudio", "api_base": dwsNewEndpointA}, rows[2],
		"%s: the appended row is {provider, model: <name>, the given members}", why)
	assert.Empty(t, dwsDiff(before, after, dwyProviders), "%s: no other key changed", why)
	live := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, dwsNewEndpointA, dwsLiveEndpoints(live)["lmstudio"], "%s: the live config holds the new row", why)
	assert.Equal(t, dwsEndpointA, dwsLiveEndpoints(live)["ollama"], "%s: and the other rows as stored", why)
}

// ---------------------------------------------------------------------------
// Row (f8), through set_config providers: the four list shapes.

// dwyShape is one caller list over the stored rows [A + x, B + y] and what a SAVE
// of it must hold. The (f8) bullet reads "every stored member of every row that
// the operation did not name is still there afterwards, or the save was refused":
// savedIs states the first alternative, a refusal is the second. savedIs is nil
// where no save can keep what the caller meant, so only a refusal is right.
type dwyShape struct {
	name    string
	list    []any
	savedIs func(t *testing.T, rows []map[string]any, why string)
}

func dwyShapeA() map[string]any {
	return map[string]any{"provider": "ollama", "model": "llama3", "api_base": dwsEndpointA}
}

func dwyShapeB() map[string]any {
	return map[string]any{"provider": "vllm", "model": "qwen", "api_base": dwsEndpointB}
}

func dwyRowListShapes(t *testing.T) {
	shapes := []dwyShape{
		{
			// R5-01: "A raw-list permutation should preserve both."
			name: "a_reorder",
			list: []any{dwyShapeB(), dwyShapeA()},
			savedIs: func(t *testing.T, rows []map[string]any, why string) {
				require.Len(t, rows, 2, "%s: both rows are stored", why)
				assert.Equal(t, "vllm", rows[0]["provider"], "%s: B is first", why)
				assert.Equal(t, dwyUnknownY(), rows[0]["dws_unknown_y"], "%s: B keeps y", why)
				assert.Equal(t, "ollama", rows[1]["provider"], "%s: A is second", why)
				assert.Equal(t, dwyUnknownX(), rows[1]["dws_unknown_x"], "%s: A keeps x", why)
			},
		},
		{
			// R6-01: A edited to equal B, the original B kept: [B+x, B+y], not [B+y, B+x].
			name: "an_edit_that_makes_a_equal_b",
			list: []any{dwyShapeB(), dwyShapeB()},
			savedIs: func(t *testing.T, rows []map[string]any, why string) {
				require.Len(t, rows, 2, "%s: both rows are stored", why)
				assert.Equal(t, dwyUnknownX(), rows[0]["dws_unknown_x"], "%s: the edited row keeps x", why)
				assert.Equal(t, dwyUnknownY(), rows[1]["dws_unknown_y"], "%s: the kept row keeps y", why)
			},
		},
		{
			// R6-01: A edited to B and the original B removed: x or y is lost whatever the save keeps.
			name:    "an_edit_plus_a_removal",
			list:    []any{dwyShapeB()},
			savedIs: nil,
		},
		{
			// R6-01: A removed and an unrelated C inserted: A's x must not be attached to C.
			name: "a_removal_plus_an_addition",
			list: []any{dwyThirdRow(), dwyShapeB()},
			savedIs: func(t *testing.T, rows []map[string]any, why string) {
				require.Len(t, rows, 2, "%s: both rows are stored", why)
				assert.Equal(t, dwyUnknownY(), rows[1]["dws_unknown_y"], "%s: B keeps y", why)
				assert.Equal(t, dwyThirdRow(), rows[0], "%s: the new row holds what the caller gave and no member of the removed row", why)
			},
		},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) { dwyRunShape(t, shape) })
	}
}

func dwyRunShape(t *testing.T, c dwyShape) {
	const why = "row 72 (f8): set_config providers with a list of this shape while the stored rows hold unknown members"
	fx := dwxStart(t, nil) // dwsConfig(): [A + dws_unknown_x, B + dws_unknown_y]
	stored := dwFileBytes(t, fx.cfgPath)
	rowsBefore := dwsProviders(t, dwDecode(t, stored))
	require.Len(t, rowsBefore, 2, "fixture (instrument): two stored rows")
	require.Contains(t, rowsBefore[0], "dws_unknown_x", "fixture (instrument): A holds its unknown member")
	require.Contains(t, rowsBefore[1], "dws_unknown_y", "fixture (instrument): B holds its unknown member")

	res := dwxSet(t, fx, dwyProviders, c.list)
	if res.IsError {
		dwxRefused(t, fx, res, dwyProviders, stored, why)
		assert.Equal(t, map[string]string{"ollama": dwsEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
			"%s: the live config holds the stored endpoints, nothing of the refused change is published", why)
		return
	}
	if c.savedIs == nil {
		assert.Fail(t, "a save of this shape cannot be right",
			"%s: the save was accepted, but no stored row can carry both unknown members of a one-row list and nothing says which row the caller meant (R6-01). %s",
			why, dwxAnswered(res))
		return
	}
	c.savedIs(t, dwsProviders(t, dwReadDoc(t, fx.cfgPath)), why)
}

// ---------------------------------------------------------------------------
// Row (f8), through the real configure_provider.

// Edit that makes two rows equal: rows A and B of one provider differ only in
// api_base; configure_provider changes every row of the provider, so afterwards
// the two rows look alike in every member the typed view shows. Each row keeps its
// own unknown member: the failure R6-01 describes is that "the hidden payloads
// change owners/positions, rather than [B+x,B+y]" (review 6; the review's markdown
// marks are left out).
func dwyRowEditMakesEqual(t *testing.T) {
	const why = "row 72 (f8): configure_provider edits two rows of one provider so that they become equal"
	fx := dwxStart(t, dwySameProviderRows)
	storedBytes := dwFileBytes(t, fx.cfgPath)
	before := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, before)
	require.Len(t, rowsBefore, 3, "fixture (instrument): three stored rows")

	res := dwyConfigure(t, fx, "ollama", dwsNewEndpointB) // B's own endpoint
	require.False(t, res.IsError, "%s: configure_provider answers: %s", why, dwxAnswered(res))

	after := dwReadDoc(t, fx.cfgPath)
	rows := dwsProviders(t, after)
	require.Len(t, rows, 3, "%s: all three rows are stored. %s", why, dwxAnswered(res))
	assert.Equal(t, dwsNewEndpointB, rows[0]["api_base"], "%s: the first row now has the second row's endpoint", why)
	assert.Equal(t, dwyUnknownX(), rows[0]["dws_unknown_x"], "%s: the first row keeps its own unknown member x", why)
	assert.Equal(t, dwyUnknownY(), rows[1]["dws_unknown_y"], "%s: the second row keeps its own unknown member y", why)
	assert.NotContains(t, rows[0], "dws_unknown_y", "%s: y did not move to the first row", why)
	assert.NotContains(t, rows[1], "dws_unknown_x", "%s: x did not move to the second row", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[0], "api_base"), "%s: every other member of the first row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[1]), "%s: the second row stays exactly as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[2], rows[2]), "%s: the other provider's row stays as stored", why)
	assert.Empty(t, dwsDiff(before, after, dwyProviders), "%s: no other key changed", why)
}

// Reorder: another writer swaps the stored rows [A+x, B+y] to [B+y, A+x] while the
// tool, started before the swap was saved, changes A's endpoint.
func dwyRowReorder(t *testing.T) {
	const why = "row 72 (f8): configure_provider A after another writer reordered the rows"
	fx := dwxStart(t, nil)
	args := dwyConfigureArgs(t, fx, "ollama", dwsNewEndpointA)
	storedBytes, tr, pk, direct := dwyRace(t, fx, "a reorder of the two provider rows", dwySwapFirstTwo, args)
	writes := dwyFinishSaved(t, fx, pk, direct, tr)
	before := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, before)
	require.Len(t, rowsBefore, 2, "fixture (instrument): two stored rows")
	firstRows := dwsProviders(t, dwDecode(t, writes[0]))
	require.Equal(t, "vllm", firstRows[0]["provider"], "instrument: the first write is the other writer's reorder")
	require.Equal(t, dwsEndpointA, firstRows[1]["api_base"], "instrument: the first write does not hold the tool's change")

	final := dwDecode(t, writes[1])
	rows := dwsProviders(t, final)
	require.Len(t, rows, 2, "%s: both rows are stored. %s", why, tr.outcome())
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[0]), "%s: B is first, as the other writer saved it, and exactly as stored", why)
	assert.Equal(t, dwsNewEndpointA, rows[1]["api_base"], "%s: A, now second, has the tool's change", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[1], "api_base"), "%s: A keeps every other member, x included", why)
	assert.Empty(t, dwsDiff(before, final, dwyProviders), "%s: no other key changed", why)
	live := fx.st.rc.agentLoop.GetConfig().Providers
	assert.Equal(t, []string{"vllm", "ollama"}, dwyNames(live), "%s: the live config holds the stored order", why)
}

// Removal plus addition: another writer removes A and adds an unrelated C while
// the tool changes B's endpoint: A's x must not be attached to C.
func dwyRowRemoveAndAdd(t *testing.T) {
	const why = "row 72 (f8): configure_provider B after another writer removed A and added C"
	fx := dwxStart(t, nil)
	args := dwyConfigureArgs(t, fx, "vllm", dwsNewEndpointB)
	storedBytes, tr, pk, direct := dwyRace(t, fx, "removes the first provider row and adds a third", dwyReplaceFirstWithThird, args)
	writes := dwyFinishSaved(t, fx, pk, direct, tr)
	before := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, before)
	firstRows := dwsProviders(t, dwDecode(t, writes[0]))
	require.Len(t, firstRows, 2, "instrument: the first write is the other writer's removal plus addition")
	require.Equal(t, "lmstudio", firstRows[1]["provider"], "instrument: the first write holds the added row")

	final := dwDecode(t, writes[1])
	rows := dwsProviders(t, final)
	require.Len(t, rows, 2, "%s: two rows are stored. %s", why, tr.outcome())
	assert.Equal(t, dwsNewEndpointB, rows[0]["api_base"], "%s: B has the tool's change", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[0], "api_base"), "%s: B keeps every other member, y included", why)
	assert.Equal(t, dwyThirdRow(), rows[1], "%s: C is exactly what the other writer saved", why)
	assert.False(t, dwyHasMember(rows, "dws_unknown_x"), "%s: the removed row's unknown member is not attached to any row", why)
	assert.Empty(t, dwsDiff(before, final, dwyProviders), "%s: no other key changed", why)
	assert.Equal(t, map[string]string{"vllm": dwsNewEndpointB, "lmstudio": dwyThirdBase}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
		"%s: the live config holds both changes", why)
}

// Edit plus removal, the shape that leaves the provider's revision token alone:
// another writer removes the second model row of a provider whose rows share one
// endpoint while the tool edits that provider's endpoint. providerRevision
// (pkg/sysagent/tools/shared_revision.go) keeps one projection of each distinct
// row, so the removal does not change the token the tool read first and the tool
// saves: the remaining row has the new endpoint and its own unknown member, and
// the removed row's member is attached to no row.
func dwyRowRemoveSameEndpointRow(t *testing.T) {
	const why = "row 72 (f8): configure_provider A after another writer removed the second model row of the same provider and endpoint"
	fx := dwxStart(t, dwySameEndpointRows)
	args := dwyConfigureArgs(t, fx, "ollama", dwsNewEndpointA)
	storedBytes, tr, pk, direct := dwyRace(t, fx, "removes the second model row of the same provider", dwyRemoveSecond, args)
	writes := dwyFinishSaved(t, fx, pk, direct, tr)
	before := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, before)
	require.Len(t, rowsBefore, 3, "fixture (instrument): three stored rows")
	firstRows := dwsProviders(t, dwDecode(t, writes[0]))
	require.Len(t, firstRows, 2, "instrument: the first write is the other writer's removal")

	final := dwDecode(t, writes[1])
	rows := dwsProviders(t, final)
	require.Len(t, rows, 2, "%s: two rows are stored. %s", why, tr.outcome())
	assert.Equal(t, dwsNewEndpointA, rows[0]["api_base"], "%s: the remaining ollama row has the tool's change", why)
	assert.Equal(t, dwyUnknownX(), rows[0]["dws_unknown_x"], "%s: and keeps its own unknown member", why)
	assert.False(t, dwyHasMember(rows, "dws_unknown_y"), "%s: the removed row's unknown member is not attached to any row", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[0], "api_base"), "%s: every other member of the remaining row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[2], rows[1]), "%s: the other provider's row stays as stored", why)
	assert.Empty(t, dwsDiff(before, final, dwyProviders), "%s: no other key changed", why)
	assert.Equal(t, map[string]string{"ollama": dwsNewEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
		"%s: the live config holds the stored rows", why)
}

// Edit plus removal, the shape that changes the provider: another writer removes
// the second row of a provider whose rows have different endpoints while the tool
// edits that provider. The removal changes the provider's revision token (it hashes
// every distinct row), the shared-resource revision check that the spec keeps inside
// change (line 429) fails, and the tool is refused: the spec's own "or the save was
// refused" of (f8). Nothing of the tool is saved, the other writer's change stays,
// no member moves to another row, and the live config holds the stored view
// (line 435), not the three rows it held before the other writer saved.
func dwyRowRemoveChangesTheProvider(t *testing.T) {
	const why = "row 72 (f8): configure_provider A after another writer removed a row of the same provider that had another endpoint"
	fx := dwxStart(t, dwySameProviderRows)
	args := dwyConfigureArgs(t, fx, "ollama", dwsNewEndpointA)
	liveBefore := fx.st.rc.agentLoop.GetConfig().Providers
	require.Len(t, liveBefore, 3, "fixture (instrument): the live config holds the three stored rows before the other writer saves")
	storedBytes, tr, pk, direct := dwyRace(t, fx, "removes the second row of the same provider", dwyRemoveSecond, args)
	writes := dwyFinishRefused(t, fx, pk, direct, tr)
	before := dwDecode(t, storedBytes)
	require.Len(t, dwsProviders(t, before), 3, "fixture (instrument): three stored rows")

	stored := dwDecode(t, writes[0])
	rows := dwsProviders(t, stored)
	require.Len(t, rows, 2, "instrument: the one write is the other writer's removal")
	assert.Equal(t, dwsEndpointA, rows[0]["api_base"], "%s: the remaining row keeps its stored endpoint: nothing of the refused tool was saved", why)
	assert.Equal(t, dwyUnknownX(), rows[0]["dws_unknown_x"], "%s: and its own unknown member", why)
	assert.False(t, dwyHasMember(rows, "dws_unknown_y"), "%s: the removed row's unknown member is not attached to any row", why)
	assert.Empty(t, dwsDiff(before, stored, dwyProviders), "%s: no other key changed", why)
	live := fx.st.rc.agentLoop.GetConfig().Providers
	assert.Equal(t, []string{"ollama", "vllm"}, dwyNames(live), "%s: the live config holds the stored view (line 435), not the rows it held before the other writer saved", why)
	assert.Equal(t, map[string]string{"ollama": dwsEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
		"%s: and its endpoints", why)
}
