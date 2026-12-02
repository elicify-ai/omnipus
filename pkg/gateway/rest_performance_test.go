// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// TestGetPerformance_ZeroConfig_SchemaValid is a regression test for the UAT
// finding that GET /api/v1/performance returned max_parallel_agents:0 on a
// fresh install (unconfigured), violating the PerformanceSettings contract's
// `minimum: 1` and tripping the SPA's zod edge-validation. The handler must
// surface the resolved effective value when the on-disk value is the
// "unset" zero.
//
// RE-DERIVED for FR-069. The previous assertions were `>= 2` on both integers
// (and the comment claimed a contract minimum of 2, which was already stale —
// PerformanceSettings.yaml has always said `minimum: 1`). Those assertions
// would still pass today against the physical backstop, WHILE the field's
// meaning changed underneath them from "the memory-sized default" to "an
// OS-thread bound that is not a capacity claim". A test that cannot tell those
// apart is not testing this handler.
//
// The load-bearing new assertion is max_parallel_agents_configured=false: it is
// the only thing on the wire distinguishing an unconfigured host from one where
// an operator explicitly typed the same number, and the SPA renders a
// completely different panel on it.
func TestGetPerformance_ZeroConfig_SchemaValid(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/performance", nil)
	w := httptest.NewRecorder()
	api.HandlePerformance(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/performance: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp gen.PerformanceSettings
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	// Contract: both integers carry `minimum: 1`, so the internal 0 sentinel
	// must never reach the wire.
	if resp.MaxParallelAgents == nil || *resp.MaxParallelAgents < 1 {
		t.Fatalf("max_parallel_agents must be >= 1 (contract minimum) even when unconfigured; got %v", resp.MaxParallelAgents)
	}
	if resp.EffectiveMaxParallelAgents == nil || *resp.EffectiveMaxParallelAgents < 1 {
		t.Fatalf("effective_max_parallel_agents must be >= 1; got %v", resp.EffectiveMaxParallelAgents)
	}

	// FR-069: nothing is configured on this fresh-install fixture, so the flag
	// must say so. Without it the SPA cannot tell the backstop from a real
	// setting, and renders 2000 to the operator as a recommendation.
	if resp.MaxParallelAgentsConfigured == nil {
		t.Fatal("max_parallel_agents_configured is absent from the response — it is required in responses; the SPA cannot distinguish an unconfigured host from a configured one without it")
	}
	if *resp.MaxParallelAgentsConfigured {
		t.Fatalf("max_parallel_agents_configured = true on a fresh install with nothing configured; want false (effective_max_parallel_agents = %v is the physical OS-thread backstop, not a capacity the system is recommending)", *resp.EffectiveMaxParallelAgents)
	}
}

// TestGetPerformance_ExplicitConfig_ReportsConfigured is the other direction,
// and it is what stops the assertion above from being satisfied by a handler
// that hardcodes false. An explicitly configured value must report
// configured=true and echo the operator's own number.
func TestGetPerformance_ExplicitConfig_ReportsConfigured(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	cfgJSON := []byte(`{"version":1,"agents":{"defaults":{}},"providers":[],"performance":{"max_parallel_agents":7}}`)
	require.NoError(t, os.WriteFile(api.homePath+"/config.json", cfgJSON, 0o600))
	require.NoError(t, api.refreshConfigAndRewireServices(api.configPath()))
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")

	r := httptest.NewRequest(http.MethodGet, "/api/v1/performance", nil)
	w := httptest.NewRecorder()
	api.HandlePerformance(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/performance: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp gen.PerformanceSettings
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.MaxParallelAgentsConfigured == nil || !*resp.MaxParallelAgentsConfigured {
		t.Fatalf("max_parallel_agents_configured = %v on a host with performance.max_parallel_agents=7; want true", resp.MaxParallelAgentsConfigured)
	}
	if resp.EffectiveMaxParallelAgents == nil || *resp.EffectiveMaxParallelAgents != 7 {
		t.Fatalf("effective_max_parallel_agents = %v, want 7 (the operator's own value, honored as configured)", resp.EffectiveMaxParallelAgents)
	}
	if resp.MaxParallelAgents == nil || *resp.MaxParallelAgents != 7 {
		t.Fatalf("max_parallel_agents = %v, want 7", resp.MaxParallelAgents)
	}
}

// RETIRED with the "Load tools on demand" switch (skills-tools-redesign-spec.md,
// C-22 row 2: `tools_on_demand` leaves PerformanceSettings and
// PerformanceSettingsUpdate, and `rest_performance.go` "stops reading, writing and
// reporting it"; C-22 row 4: `TestSettingsAgentWriteParity` loses the same row;
// ST-Q4 B). Three cases here tested only that removed surface, so they are deleted
// rather than rewritten — each names where its invariant now lives:
//
//   - TestGetPerformance_ToolsOnDemand_AlwaysPresent (GET always carried the field
//     and mirrored cfg.Tools.Manifest.Compressed): the spec now says the opposite,
//     pinned by TestGetPerformance_DoesNotReportToolsOnDemand in
//     performance_tools_on_demand_red_test.go.
//   - TestPutPerformance_ToolsOnDemand_False_ThenGet (PUT wrote the field and the
//     GET echoed it): a request still carrying it now gets the schema's 400, pinned
//     by TestPerformancePut_RejectsToolsOnDemand in the same file.
//   - TestPutPerformance_PartialUpdate_ToolsOnDemandOnly_LeavesParallelAgentsUnchanged
//     (a tools_on_demand-only PUT left max_parallel_agents alone): such a PUT is now
//     a 400. The invariant it protected — a PUT of one field leaves
//     max_parallel_agents alone — is still pinned below by
//     TestPutPerformance_PartialUpdate_GoalMaxRoundsOnly_LeavesOtherFieldsUnchanged.

// TestGetPerformance_GoalMaxRounds_DefaultTwenty is GOAL-FR-024/FR-045's
// backend-half regression: a fresh install with nothing configured must
// still surface goal_max_rounds (schema: "Always present in responses"),
// resolved to config.DefaultGoalMaxRounds (20) via
// cfg.Planning.EffectiveGoalMaxRounds() — never a bare zero.
func TestGetPerformance_GoalMaxRounds_DefaultTwenty(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/performance", nil)
	w := httptest.NewRecorder()
	api.HandlePerformance(w, r)
	require.Equal(t, http.StatusOK, w.Code, "GET must return 200; body=%s", w.Body.String())

	var resp gen.PerformanceSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.GoalMaxRounds, "goal_max_rounds must always be present in the response (GOAL-FR-045)")
	assert.EqualValues(t, 20, *resp.GoalMaxRounds,
		"goal_max_rounds must default to 20 (GOAL-FR-024) on a fresh install with nothing configured")
}

// TestPutPerformance_GoalMaxRounds_PersistsThenGet verifies the write-then-
// read round trip end to end through the real REST handler: PUT a new
// goal_max_rounds, confirm the PUT response reflects it, then confirm a
// SEPARATE GET request reflects the persisted value — proving it actually
// reached pkg/config's planning.goal_max_rounds on disk rather than being
// echoed back from the request body alone.
func TestPutPerformance_GoalMaxRounds_PersistsThenGet(t *testing.T) {
	api := newTestRestAPIWithHome(t)

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/performance",
		strings.NewReader(`{"goal_max_rounds":35}`))
	putReq.Header.Set("Content-Type", "application/json")
	putReq = withReAuthAdmin(t, api, putReq)
	putW := httptest.NewRecorder()
	api.HandlePerformance(putW, putReq)
	require.Equal(t, http.StatusOK, putW.Code, "PUT must return 200; body=%s", putW.Body.String())

	var putResp gen.PerformanceSettings
	require.NoError(t, json.Unmarshal(putW.Body.Bytes(), &putResp))
	require.NotNil(t, putResp.GoalMaxRounds, "goal_max_rounds must be in the PUT response")
	assert.EqualValues(t, 35, *putResp.GoalMaxRounds, "PUT response must reflect the written value (35)")

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/performance", nil)
	getW := httptest.NewRecorder()
	api.HandlePerformance(getW, getReq)
	require.Equal(t, http.StatusOK, getW.Code, "GET must return 200; body=%s", getW.Body.String())

	var getResp gen.PerformanceSettings
	require.NoError(t, json.Unmarshal(getW.Body.Bytes(), &getResp))
	require.NotNil(t, getResp.GoalMaxRounds, "goal_max_rounds must be in the GET response")
	assert.EqualValues(t, 35, *getResp.GoalMaxRounds,
		"GET after PUT must reflect the persisted value (35), not the pre-PUT default of 20")

	// The single global value must also drive EffectiveGoalMaxRounds() for
	// any in-memory caller (GOAL-FR-024/D-D: one budget, governs task and
	// chat goals identically) — not just the wire echo.
	liveCfg := api.agentLoop.GetConfig()
	assert.Equal(t, 35, liveCfg.Planning.EffectiveGoalMaxRounds(),
		"cfg.Planning.EffectiveGoalMaxRounds() must be 35 after PUT")
}

// TestPutPerformance_PartialUpdate_GoalMaxRoundsOnly_LeavesOtherFieldsUnchanged
// pins that a PUT touching only goal_max_rounds does not clobber
// max_parallel_agents. (Its first PUT used to set tools_on_demand as well and its
// last assertion pinned that switch; both left with the switch — C-22 row 2. The
// retired-keys invariant lives in
// TestPutPerformance_PartialUpdate_MaxParallelAgentsOnly_TouchesOnlyItsKeyAndDropsRetiredKeys.)
func TestPutPerformance_PartialUpdate_GoalMaxRoundsOnly_LeavesOtherFieldsUnchanged(t *testing.T) {
	api := newTestRestAPIWithHome(t)

	req1 := httptest.NewRequest(http.MethodPut, "/api/v1/performance",
		strings.NewReader(`{"max_parallel_agents":6}`))
	req1.Header.Set("Content-Type", "application/json")
	req1 = withReAuthAdmin(t, api, req1)
	w1 := httptest.NewRecorder()
	api.HandlePerformance(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code, "first PUT must return 200; body=%s", w1.Body.String())

	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/performance",
		strings.NewReader(`{"goal_max_rounds":12}`))
	req2.Header.Set("Content-Type", "application/json")
	req2 = withReAuthAdmin(t, api, req2)
	w2 := httptest.NewRecorder()
	api.HandlePerformance(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code, "second PUT must return 200; body=%s", w2.Body.String())

	var resp2 gen.PerformanceSettings
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp2))
	require.NotNil(t, resp2.GoalMaxRounds, "goal_max_rounds must be in the PUT response")
	assert.EqualValues(t, 12, *resp2.GoalMaxRounds, "goal_max_rounds must be 12 after the goal_max_rounds-only PUT")

	liveCfg := api.agentLoop.GetConfig()
	assert.Equal(t, 6, liveCfg.Performance.MaxParallelAgents,
		"max_parallel_agents must be unchanged after a goal_max_rounds-only PUT")
}

// TestPutPerformance_PartialUpdate_MaxParallelAgentsOnly_TouchesOnlyItsKeyAndDropsRetiredKeys
// replaces ..._LeavesStoredManifestKeyInPlace (bae047208). The old test pinned
// that `tools.manifest.compressed` stays in config.json after a Limits PUT,
// citing "stored values stay in place, ignored" (spec C-6 / D7 wording that no
// longer exists — a grep for "stay in place" finds nothing). Spec lines 206
// and 209 now say the opposite: the retired tool-loading keys are old-shape
// values the C-19 conversion "removes ... in the same write that stores the
// levels" (line 206), and "The old keys are removed from `config.json` in the
// same write" (line 209; Dataset D7 row 17, C-19 step B at line 471). The
// conversion's named sites are every config load and the start of every other
// config.json write (line 471), so this test follows the seed through both:
// the load that opens the test (refreshConfigAndRewireServices) converts the
// file first, and the Limits PUT must not re-serve the keys afterwards.
//
// The test's real promise is unchanged and kept: a partial update touches only
// max_parallel_agents — the new value lands in the file and every other stored
// setting survives it — while the retired keys are gone after the write.
func TestPutPerformance_PartialUpdate_MaxParallelAgentsOnly_TouchesOnlyItsKeyAndDropsRetiredKeys(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	cfgJSON := []byte(`{"version":1,` +
		`"agents":{"defaults":{"max_tool_iterations":150}},` +
		`"providers":[],` +
		`"tools":{"manifest":{"compressed":false,"preview_all_lazy":true},` +
		`"mcp":{"servers":{"fs":{"deferred":true}}}}}`)
	require.NoError(t, os.WriteFile(api.configPath(), cfgJSON, 0o600))
	// Instrument proof: the detector sees the seeded keys in the bytes on
	// disk, so the absence assertions below could not pass vacuously.
	retiredInFile(t, api, true, "the seeded file before any load")

	// The load is the conversion's first named site (spec line 471: "in every
	// config load before the file is decoded"): opening the test on the
	// old-shape seed converts the file before any PUT runs, so the retired
	// keys are already gone by the time the PUT executes.
	require.NoError(t, api.refreshConfigAndRewireServices(api.configPath()))

	req := httptest.NewRequest(http.MethodPut, "/api/v1/performance",
		strings.NewReader(`{"max_parallel_agents":8}`))
	req.Header.Set("Content-Type", "application/json")
	req = withReAuthAdmin(t, api, req)
	w := httptest.NewRecorder()
	api.HandlePerformance(w, req)
	require.Equal(t, http.StatusOK, w.Code, "PUT must return 200; body=%s", w.Body.String())

	var resp gen.PerformanceSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.MaxParallelAgents, "max_parallel_agents must be in PUT response")
	assert.EqualValues(t, 8, *resp.MaxParallelAgents, "max_parallel_agents must be 8 after the PUT")

	// The partial update landed in the file, and ONLY its key changed: the
	// unrelated stored setting survives untouched, and the retired keys are
	// still gone — the write stores the Limits value and carries no retired
	// key with it (spec lines 206 and 209; the removed wording this test
	// once cited pinned the opposite).
	data, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	var saved map[string]any
	require.NoError(t, json.Unmarshal(data, &saved), "written config.json must decode: %s", data)
	performance, _ := saved["performance"].(map[string]any)
	require.NotNil(t, performance, "the Limits PUT must store the performance section: %s", data)
	assert.EqualValues(t, 8, performance["max_parallel_agents"],
		"the PUT must land max_parallel_agents in config.json; saved: %s", data)
	defaults, _ := saved["agents"].(map[string]any)["defaults"].(map[string]any)
	require.NotNil(t, defaults, "the PUT must keep the agents section: %s", data)
	assert.EqualValues(t, 150, defaults["max_tool_iterations"],
		"a max_parallel_agents-only PUT must leave an unrelated stored setting in place; saved: %s", data)
	retiredInFile(t, api, false, "the retired keys after the Limits PUT")
}

// retiredInFile asserts whether the seeded retired tool-loading leaves
// (tools.manifest.compressed, tools.manifest.preview_all_lazy, any server's
// deferred) are present in the stored config.json, under any case variant of
// the TOP-LEVEL tools section (the leaf spellings are matched as seeded; the
// fully case-insensitive walk lives in pkg/config's round-26 RED test).
// want=true (the seed, pre-conversion) fails when the keys are already gone;
// want=false fails naming the survivors.
func retiredInFile(t *testing.T, api *restAPI, want bool, when string) {
	t.Helper()
	data, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc), "config.json must decode as one JSON object: %s", data)
	var survivors []string
	for topKey, v := range doc {
		if !strings.EqualFold(topKey, "tools") {
			continue
		}
		section, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if manifest, ok := section["manifest"].(map[string]any); ok {
			for _, k := range []string{"compressed", "preview_all_lazy"} {
				if _, present := manifest[k]; present {
					survivors = append(survivors, topKey+".manifest."+k)
				}
			}
		}
		if mcp, ok := section["mcp"].(map[string]any); ok {
			if servers, ok := mcp["servers"].(map[string]any); ok {
				for id, sv := range servers {
					server, ok := sv.(map[string]any)
					if !ok {
						continue
					}
					if _, present := server["deferred"]; present {
						survivors = append(survivors, topKey+".mcp.servers."+id+".deferred")
					}
				}
			}
		}
	}
	if want {
		require.NotEmpty(t, survivors,
			"fixture expectation, %s: the seed must hold retired keys so the conversion's absence would be visible; found none in: %s", when, data)
		return
	}
	require.Empty(t, survivors,
		"%s: the retired tool-loading keys must be gone from config.json (spec lines 206 and 209: removed in the same write that stores the levels; Dataset D7 row 17; C-19 step B at line 471); still present: %v", when, survivors)
}
