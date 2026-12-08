package gateway

// RED B2 — the group-A gateway tests the trim's traceability marks "to write"
// (spec addition for slice B2, docs/internal/specs/export-import-b1-spec.md
// lines 1745-1855; Chief Architect ruling
// decisions/2026-11-29-ca-1094-b2-trim.md):
//
//	B2A-02 the review accepts 1 to 500 (founder Q125) distinct agent IDs and returns per-agent
//	       elements, bundle-wide and per-agent left_out rows, per-agent
//	       needs_secrets and one disclosure; no plan_digest, no size_bytes;
//	B2A-03 review and export refuse 0, more than 500 or duplicate IDs with 400
//	       export_selection_invalid; an agent-specific refusal carries
//	       details.agent_id;
//	B2A-04 an agent.json over 1 MiB is refused with 422 agent_file_unreadable,
//	       check too_large;
//	B2A-05 the file name: B1's rule for one agent,
//	       omnipus-<N>-agents-<YYYY-MM-DD>.omnpkg for several;
//	B2A-07 the synchronous export writes a temporary file, refuses a bundle
//	       over 67,108,864 bytes with 422 export_too_large before the audit
//	       entry, then writes the B1 export audit entry and streams with B1's
//	       headers; no file over the limit is ever sent;
//	B2A-22 no secret value appears in any review or bundle of a multi-agent
//	       export.
//
// Every expected status, code, detail and name below is transcribed from those
// rows, never read off the handlers. The responses are decoded as generic JSON
// because the contract regeneration is GREEN's first step (B2A-24). The first
// red today is the landed one-selection rule (rest_packages_plan.go and
// rest_packages_export.go refuse len(agent_ids) != 1 with 400
// export_selection_invalid), which refuses every multi-agent selection, and the
// landed export has no record-size bound (omnpkg/export.go reads the stored
// record unbounded).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// b2UnknownAgentID is an agent ID no fixture seeds (the b1 refusal variants use
// the same shape of missing ID).
const b2UnknownAgentID = "6b9a12d3-0000-4000-8000-000000000001"

// b2SeedNamedAgent seeds a custom Main agent with the given name and prompt.
func b2SeedNamedAgent(t *testing.T, api *restAPI, id, name string) string {
	t.Helper()
	seedListedAgent(t, api, config.AgentConfig{ID: id, Name: name, Type: "custom"})
	prompt := filepath.Join(api.homePath, "agents", id, "SOUL.md")
	require.NoError(t, os.WriteFile(prompt, []byte("B2 prompt "+name+"\n"), 0o600))
	return prompt
}

// b2SeedExternalAgent seeds an external worker whose executor carries canary
// runtime values (removed at export, reported as needs_secrets rows). It
// carries a description: the landed export refuses a worker whose description
// is blank (omnpkg/export.go: "a worker needs a description").
func b2SeedExternalAgent(t *testing.T, api *restAPI, id, name string) {
	t.Helper()
	seedListedAgent(t, api, config.AgentConfig{
		ID: id, Name: name, Type: config.AgentTypeWorker, Description: "exports through an external CLI",
		Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{
			Kind: config.ExecutorKindExternalCLI, CLI: "codex",
			CLIPath:      "/opt/x/CANARY_CLI_PATH/claude",
			CLIArgs:      "--token=CANARY_ARG --verbose",
			EnvOverrides: map[string]string{"API_TOKEN": "CANARY_ENV", "REGION": "eu"},
		}},
	})
	require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "agents", id, "SOUL.md"), []byte("B2 prompt "+name+"\n"), 0o600))
}

// b2PlanBody is a review request for the given agent IDs.
func b2PlanBody(ids ...string) string {
	return `{"scope":"agents","agent_ids":[` + `"` + strings.Join(ids, `","`) + `"` + `]}`
}

// b2DispositionFile is the file name inside an attachment Content-Disposition.
func b2DispositionFile(t *testing.T, disp string) string {
	t.Helper()
	const lead = `filename="`
	i := strings.Index(disp, lead)
	require.GreaterOrEqual(t, i, 0, "the disposition names a file: %q", disp)
	rest := disp[i+len(lead):]
	j := strings.Index(rest, `"`)
	require.GreaterOrEqual(t, j, 0, "the disposition closes the file name: %q", disp)
	return rest[:j]
}

// b2IncompressibleSeeded is n bytes a compressor cannot shrink: a
// deterministic xorshift stream (fixed seed, so a failure replays); two calls
// with different seeds never return the same bytes, so 100 files of one
// identical 700 KiB stream compress to almost nothing and the bundle never
// reaches the 64 MiB cap.
// never return the same bytes: 100 files of one identical 700 KiB stream
// compress to almost nothing and the bundle never reaches the 64 MiB cap.
func b2IncompressibleSeeded(n int, seed uint64) []byte {
	out := make([]byte, n)
	s := seed
	for i := range out {
		s ^= s << 13
		s ^= s >> 7
		s ^= s << 17
		out[i] = byte(s >> 24)
	}
	return out
}

// TestPackagesB2PlanReviewAcceptsSeveralAgents is B2A-02: the review accepts 3
// and 500 distinct agent IDs (the boundaries beyond the landed 1), returns one
// element per agent in name order (B2A-05's rule), per-agent needs_secrets
// rows, left_out rows and exactly one disclosure, and carries no plan_digest
// and no size_bytes.
func TestPackagesB2PlanReviewAcceptsSeveralAgents(t *testing.T) {
	api := packageAPI(t)
	// Three agents whose names order case-insensitively; the request lists
	// them unordered so the review's order is observable.
	alpha, bravo := "b2aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "b2bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	charlie := "b2cccccccccccccccccccccccccccccccc"
	b2SeedNamedAgent(t, api, alpha, "alpha")
	b2SeedNamedAgent(t, api, bravo, "Bravo")
	b2SeedExternalAgent(t, api, charlie, "charlie")

	got := callPackagePlanCreate(t, api, b2PlanBody(charlie, alpha, bravo))
	require.Equal(t, http.StatusCreated, got.Code, "B2A-02: three agents review; body=%.300s", got.Body)
	require.NotContains(t, string(got.Body), "plan_digest", "B2A-02: no plan_digest")
	require.NotContains(t, string(got.Body), "size_bytes", "B2A-02: no size_bytes")
	plan := b2JSON(t, got.Body)

	elements, ok := plan["elements"].([]any)
	require.True(t, ok, "elements is a list")
	require.Len(t, elements, 3, "one element per agent")
	wantOrder := []string{"alpha", "Bravo", "charlie"} // name, case-insensitive
	for i, raw := range elements {
		el, isObj := raw.(map[string]any)
		require.True(t, isObj, "element %d is an object", i)
		require.Equal(t, "agent", el["type"])
		require.Equal(t, wantOrder[i], el["name"], "B2A-05: elements ordered by name, case-insensitive")
		size, isNum := el["bytes"].(float64)
		require.True(t, isNum, "B2A-02: element %d carries a numeric byte size; el=%v", i, el)
		require.Greater(t, size, float64(0), "element %d's byte size is positive", i)
	}

	secrets, ok := plan["needs_secrets"].([]any)
	require.True(t, ok, "needs_secrets is a list")
	require.NotEmpty(t, secrets, "the external worker's removed env values are per-agent needs_secrets rows")
	for _, raw := range secrets {
		row, isObj := raw.(map[string]any)
		require.True(t, isObj, "B2A-02: needs_secrets rows are objects")
		require.Equal(t, charlie, row["used_by"], "B2A-02: needs_secrets rows are per-agent")
	}

	rows, ok := plan["left_out"].([]any)
	require.True(t, ok, "left_out is a list")
	require.NotEmpty(t, rows, "B2A-02: the review carries left_out rows")

	disclosures, isList := plan["disclosures"].([]any)
	require.True(t, isList, "B2A-02: the review carries disclosures")
	b1WantFreeTextDisclosure(t, disclosures)

	// The upper boundary: 500 distinct agents review as one bundle (founder Q125).
	ids := make([]string, 0, 500)
	for i := 0; i < 500; i++ {
		id := fmtB2AgentID(i)
		b2SeedNamedAgent(t, api, id, fmt.Sprintf("Bulk agent %02d", i))
		ids = append(ids, id)
	}
	got50 := callPackagePlanCreate(t, api, b2PlanBody(ids...))
	require.Equal(t, http.StatusCreated, got50.Code, "B2A-02: 500 agents, the upper boundary, review; body=%.300s", got50.Body)
	elements50, isList := b2JSON(t, got50.Body)["elements"].([]any)
	require.True(t, isList, "B2A-02: the 500-agent review lists elements")
	require.Len(t, elements50, 500)
}

func fmtB2AgentID(i int) string {
	const hex = "0123456789abcdef"
	id := []byte("b2dd0000-0000-4000-8000-000000000000")
	id[2] = hex[i%16]
	id[3] = hex[(i/16)%16]
	id[4] = hex[(i/256)%16] // 500 agents need a third digit (founder Q125)
	return string(id)
}

// TestPackagesB2SelectionRefusals is B2A-03: review and export refuse 0, more
// than 500 and duplicate IDs with 400 export_selection_invalid, and an
// agent-specific refusal carries details.agent_id.
func TestPackagesB2SelectionRefusals(t *testing.T) {
	api := packageAPI(t)
	alpha := "b2aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	beta := "b2bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	b2SeedNamedAgent(t, api, alpha, "alpha")
	b2SeedNamedAgent(t, api, beta, "Bravo")

	t.Run("zero_ids", func(t *testing.T) {
		for _, call := range []struct {
			name string
			run  func() packageHTTP
		}{
			{"review", func() packageHTTP { return callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":[]}`) }},
			{"export", func() packageHTTP { return callPackageExport(t, api, `{"agent_ids":[]}`) }},
		} {
			t.Run(call.name, func(t *testing.T) {
				requirePackageStatus(t, call.run(), http.StatusBadRequest, "export_selection_invalid")
			})
		}
	})
	t.Run("duplicate_ids", func(t *testing.T) {
		requirePackageStatus(t, callPackagePlanCreate(t, api, b2PlanBody(alpha, alpha)),
			http.StatusBadRequest, "export_selection_invalid")
	})
	t.Run("five_hundred_and_one_ids", func(t *testing.T) {
		ids := make([]string, 0, 501)
		ids = append(ids, alpha, beta)
		for i := 0; i < 499; i++ {
			id := fmtB2AgentID(i + 2)
			b2SeedNamedAgent(t, api, id, fmt.Sprintf("Bulk agent %02d", i))
			ids = append(ids, id)
		}
		requirePackageStatus(t, callPackagePlanCreate(t, api, b2PlanBody(ids...)),
			http.StatusBadRequest, "export_selection_invalid")
	})
	t.Run("unknown_agent_names_it", func(t *testing.T) {
		er := requirePackageStatus(t, callPackagePlanCreate(t, api, b2PlanBody(alpha, beta, b2UnknownAgentID)),
			http.StatusNotFound, "agent_not_found")
		require.Equal(t, b2UnknownAgentID, packageDetail(er, "agent_id"),
			"B2A-03: an agent-specific refusal carries details.agent_id")
	})
	t.Run("built_in_agent_names_it", func(t *testing.T) {
		seedListedAgent(t, api, config.AgentConfig{ID: "mia", Name: "Mia", Type: config.AgentTypeCore})
		er := requirePackageStatus(t, callPackagePlanCreate(t, api, b2PlanBody(alpha, "mia")),
			http.StatusUnprocessableEntity, "core_agent_not_exportable")
		require.Equal(t, "mia", packageDetail(er, "agent_id"),
			"B2A-03: an agent-specific refusal carries details.agent_id")
	})
}

// TestPackagesB2AgentRecordOverLimit is B2A-04: an agent.json over 1 MiB is
// refused with 422 agent_file_unreadable, check too_large, before any bundle.
// A record comfortably under the cap exports (the control).
func TestPackagesB2AgentRecordOverLimit(t *testing.T) {
	api := packageAPI(t)
	grow := func(id string, n int) {
		t.Helper()
		store := agentstore.New(api.homePath)
		rev, err := store.PeekRevision(id)
		require.NoError(t, err)
		description := strings.Repeat("x", n)
		_, err = store.MutateState(id, rev, func(c *config.AgentConfig) error {
			c.Description = description
			return nil
		}, nil)
		require.NoError(t, err)
	}
	t.Run("record_over_1mib_is_refused", func(t *testing.T) {
		id := "b2eeee0000-0000-4000-8000-000000000000"
		b2SeedNamedAgent(t, api, id, "Over limit")
		grow(id, 1<<20) // the description alone pushes the stored agent.json over 1 MiB
		er := requirePackageStatus(t, callPackagePlanCreate(t, api, b2PlanBody(id)),
			http.StatusUnprocessableEntity, "agent_file_unreadable")
		require.Equal(t, "too_large", packageDetail(er, "check"), "B2A-04: check too_large")
		require.True(t, strings.HasSuffix(packageDetail(er, "file"), "agent.json"),
			"B2A-04: the refusal names agent.json; details=%v", er.Details)
	})
	t.Run("record_under_the_cap_exports", func(t *testing.T) {
		id := "b2eef000-0000-4000-8000-000000000000"
		b2SeedNamedAgent(t, api, id, "Under limit")
		grow(id, 1<<19) // half a MiB: under the cap
		got := callPackagePlanCreate(t, api, b2PlanBody(id))
		require.Equal(t, http.StatusCreated, got.Code,
			"a record under the cap reviews; body=%.300s", got.Body)
	})
}

// TestPackagesB2ExportFileNameSeveralAgents is B2A-05: one agent keeps B1's
// file-name rule; several agents are named omnipus-<N>-agents-<YYYY-MM-DD>.omnpkg,
// in the plan's file_name and on the download's Content-Disposition.
func TestPackagesB2ExportFileNameSeveralAgents(t *testing.T) {
	clk := newB1Clock() // 2026-11-21 09:00 UTC: the date in the several-agents name
	b1UseClock(t, clk)
	api := packageAPI(t)
	ids := []string{"b2aa000000-0000-4000-8000-000000000000", "b2bb000000-0000-4000-8000-000000000000", "b2cc000000-0000-4000-8000-000000000000"}
	b2SeedNamedAgent(t, api, ids[0], "Alpha")
	b2SeedNamedAgent(t, api, ids[1], "Beta")
	b2SeedNamedAgent(t, api, ids[2], "Gamma")

	plan := callPackagePlanCreate(t, api, b2PlanBody(ids...))
	require.Equal(t, http.StatusCreated, plan.Code, "B2A-05: the review names the bundle; body=%.300s", plan.Body)
	require.Equal(t, "omnipus-3-agents-2026-11-21.omnpkg",
		b2JSON(t, plan.Body)["file_name"], "B2A-05: several agents")

	got := callPackageExport(t, api, b2PlanBody(ids...))
	require.Equal(t, http.StatusOK, got.Code, "B2A-05: the bundle streams; body=%.300s", got.Body)
	require.Equal(t, "omnipus-3-agents-2026-11-21.omnpkg",
		b2DispositionFile(t, got.Hdr.Get("Content-Disposition")), "B2A-05: the download name")

	// B1's rule for one agent is unchanged (guard; landed behaviour).
	single := callPackageExport(t, api, `{"agent_ids":["`+ids[0]+`"]}`)
	require.Equal(t, http.StatusOK, single.Code, "body=%.300s", single.Body)
	require.Equal(t, "Alpha.omnpkg", b2DispositionFile(t, single.Hdr.Get("Content-Disposition")), "B1's one-agent rule")
}

// TestPackagesB2SynchronousExportAndCap is B2A-07: the synchronous export
// writes the B1 audit entry and streams with B1's headers; a bundle over
// 67,108,864 bytes is refused with 422 export_too_large BEFORE the audit
// entry, and no file over the limit is ever sent.
func TestPackagesB2SynchronousExportAndCap(t *testing.T) {
	t.Run("three_agents_stream_with_the_b1_entry_and_headers", func(t *testing.T) {
		api := packageAPI(t)
		audits := b2RecordAudit(t)
		ids := make([]string, 0, 3)
		for _, name := range []string{"Alpha", "Beta", "Gamma"} {
			id := fmtB2AgentID(len(ids) + 6)
			b2SeedNamedAgent(t, api, id, name)
			ids = append(ids, id)
		}
		got := callPackageExport(t, api, b2PlanBody(ids...))
		require.Equal(t, http.StatusOK, got.Code, "B2A-07: three agents export; body=%.300s", got.Body)
		require.Equal(t, "application/octet-stream", got.Hdr.Get("Content-Type"), "B1's headers")
		require.Equal(t, len(got.Body), parseContentLength(t, got.Hdr.Get("Content-Length")), "B1's Content-Length")
		exports := b2AuditKinds(*audits, "export")
		require.Len(t, exports, 1, "B2A-07: the B1 export audit entry")
		require.NotEmpty(t, exports[0].fields["package_sha256"], "the entry carries the B1 digest")
	})
	t.Run("bundle_over_64mib_is_refused_before_the_audit_entry", func(t *testing.T) {
		api := packageAPI(t)
		audits := b2RecordAudit(t)
		// 50 agents (well inside the 500 limit), whose prompt files alone
		// (700 KiB each, incompressible) push the bundle past 67,108,864 bytes
		// while every file stays under the 1 MiB per-file cap.
		ids := make([]string, 0, 50)
		for i := 0; i < 50; i++ {
			id := fmtB2AgentID(i)
			seedListedAgent(t, api, config.AgentConfig{ID: id, Name: fmt.Sprintf("Bulk agent %02d", i), Type: "custom"})
			home := filepath.Join(api.homePath, "agents", id)
			// A distinct stream per file (100 different incompressible files):
			// one repeated stream would compress away and the bundle would sit
			// far below the cap.
			require.NoError(t, os.WriteFile(filepath.Join(home, "SOUL.md"), b2IncompressibleSeeded(700<<10, uint64(i)*2+1), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(home, "AGENT.md"), b2IncompressibleSeeded(700<<10, uint64(i)*2+2), 0o600))
			ids = append(ids, id)
		}
		got := callPackageExport(t, api, b2PlanBody(ids...))
		requirePackageStatus(t, got, http.StatusUnprocessableEntity, "export_too_large")
		require.Empty(t, b2AuditKinds(*audits, "export"),
			"B2A-07: the refusal comes before the audit entry")
		require.Less(t, len(got.Body), 4096,
			"no file over the limit is ever sent: the answer is the refusal, not bytes")
		require.NotContains(t, string(got.Body), "package_sha256", "no bundle was built into the answer")
	})
}

func parseContentLength(t *testing.T, raw string) int {
	t.Helper()
	n, err := strconv.Atoi(raw)
	require.NoError(t, err, "Content-Length is numeric, got %q", raw)
	return n
}

// TestPackagesB2ExportCarriesNoSecrets is B2A-22's export side: no canary
// value appears in the review or in the bundle of a multi-agent export. The
// dataset is the spec's D6: per agent one connector secret, one environment
// value, one stored credential and one header value, plus the B1 canaries —
// planted where the code could read them before the run.
//
// Security review nit F2 (gate round 1): the scan runs over the DECODED
// package — the manifest and every payload entry, decoded with the same
// zstd+tar helper the FR-013 exportOmitsStructuredSecrets and s1b_external
// rows use (decodePackageBytes). The compressed body cannot be searched for a
// plaintext canary, so a scan of the encoded bytes alone could never see a
// leak. The positive control is therefore a real encoded package that carries
// a canary INSIDE a later agent's payload entry: the decoded-entry scan must
// trip on it, or the clean result above is a blind spot, not a reading.
func TestPackagesB2ExportCarriesNoSecrets(t *testing.T) {
	api := packageAPI(t)
	dataset := b2PlantD6(t, api.homePath, 3)
	ids := []string{"b2aa000000-0000-4000-8000-000000000000", "b2bb000000-0000-4000-8000-000000000000", "b2cc000000-0000-4000-8000-000000000000"}
	b2SeedNamedAgent(t, api, ids[0], "Alpha")
	b2SeedNamedAgent(t, api, ids[1], "Beta")
	b2SeedExternalAgent(t, api, ids[2], "Gamma")

	plan := callPackagePlanCreate(t, api, b2PlanBody(ids...))
	require.Equal(t, http.StatusCreated, plan.Code, "B2A-22: three agents review; body=%.300s", plan.Body)
	require.Empty(t, b2D6Hits(string(plan.Body), dataset), "B2A-22: the review carries no canary")

	got := callPackageExport(t, api, b2PlanBody(ids...))
	require.Equal(t, http.StatusOK, got.Code, "B2A-22: the bundle streams; body=%.300s", got.Body)

	// The scan: the decoded manifest and every payload entry.
	manifest, files := decodePackageBytes(t, got.Body)
	manifestRaw, err := json.Marshal(manifest)
	require.NoError(t, err, "fixture: the decoded manifest re-encodes")
	require.Empty(t, b2D6Hits(string(manifestRaw), dataset), "B2A-22: the decoded manifest carries no canary")
	require.GreaterOrEqual(t, len(files), 3,
		"the scan saw the payload — every agent's record at least; the external worker's prompt is never packaged: %v", entryNamesOf(files))
	for _, name := range entryNamesOf(files) {
		require.Empty(t, b2D6Hits(string(files[name]), dataset), "B2A-22: payload entry %s carries no canary", name)
	}

	// The scanner could have seen a leak: the same real encoding, with one
	// canary planted inside a LATER agent's payload entry, trips it (an empty
	// result is a reading, not a blind spot). The later agent is the external
	// worker (the bundle's last element); the packaged entry that carries its
	// runtime surface is its record, and the canary is agent C's own env value
	// of the D6 dataset — the agent whose secret it models.
	canary := b2D6AgentCanaries(3)["B2_D6_C_ENV_VALUE"]
	require.NotEmpty(t, canary, "fixture: the later agent's env canary exists")
	require.Contains(t, dataset, canary, "fixture: the planted canary is one the scan looks for")
	later := agentRecordPath(ids[2])
	_, ok := files[later]
	require.True(t, ok, "fixture: the later agent's prompt entry is in the bundle (%d entries): %v", len(files), entryNamesOf(files))
	entries := make([]tarPart, 0, len(files)+1)
	entries = append(entries, tarPart{name: omnpkg.ManifestEntry, body: manifestRaw})
	for _, name := range entryNamesOf(files) {
		b := files[name]
		if name == later {
			b = append(append([]byte{}, b...), []byte("\n"+canary+"\n")...)
		}
		entries = append(entries, tarPart{name: name, body: b})
	}
	encoded := zstdTar(t, entries)
	require.NotContains(t, string(encoded), canary,
		"the encoded body hides the planted canary — the very blind spot the decoded scan exists for")

	// The planted package is a real encoded package: it decodes with the same
	// helper, and the same decoded-entry scan trips on the leak in the later
	// agent's entry — and finds nothing anywhere else.
	pManifest, pFiles := decodePackageBytes(t, encoded)
	pManifestRaw, err := json.Marshal(pManifest)
	require.NoError(t, err, "control: the planted package's manifest decodes")
	require.Empty(t, b2D6Hits(string(pManifestRaw), dataset), "control: the planted manifest stays clean")
	require.Contains(t, entryNamesOf(pFiles), later, "control: the later agent's entry is in the decoded package")
	for _, name := range entryNamesOf(pFiles) {
		hits := b2D6Hits(string(pFiles[name]), dataset)
		if name == later {
			require.Equal(t, []string{canary}, hits,
				"the scanner trips on a real encoded package that carries a canary inside a later agent's entry")
		} else {
			require.Empty(t, hits, "control: the scanner reports no canary in %s", name)
		}
	}
}

// entryNamesOf lists a decoded package's payload entry names in stable order,
// so scan and control failures name what was (not) looked at.
func entryNamesOf(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for name := range files {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
