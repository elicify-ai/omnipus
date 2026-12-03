package gateway

// BASE-T21 — canaries in every new surface (spec-base.md BASE-20, dataset
// DBASE-5). Oracle: DBASE-5 — the B1 D6 rows are scanned in `items` (plan,
// preview, result, undone), the catalog, journal items, audit fields and the
// gateway log; the positive control plants a canary in an agent NAME and it
// IS found in `items` (the instrument works both directions, as the landed
// b2RequireNoD6 demands).
//
// The D6 dataset and scanner are the landed helpers (b2PlantD6 / b2D6Hits /
// b2RequireNoD6); this file extends their surfaces, it does not weaken them.

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestBaseCanariesAbsentFromEveryNewSurface(t *testing.T) {
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "BaseCanary", "")

	dataset := b2PlantD6(t, api.homePath, 1)

	// The gateway log is captured by swapping the default slog handler for
	// the duration of the flow (test-side only).
	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))

	// review
	got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, http.StatusCreated, got.Code, "body=%s", got.Body)

	// import preview and result
	raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, []string{"gizmo:t1"})
	up := baseUploadRaw(t, api, raw)
	require.Equal(t, http.StatusOK, up.Code, "body=%s", up.Body)
	var preview map[string]any
	require.NoError(t, json.Unmarshal(up.Body, &preview))
	stagingID := preview["staging_id"].(string)
	applied := callPackageApply(t, api, stagingID, applyBody("new", ws))
	require.Equal(t, http.StatusOK, applied.Code, "body=%s", applied.Body)

	// undone details: a second import whose publication fails rolls back and
	// answers removed_items.
	staging2 := baseStagedUpload(t, api, raw)
	packageT5.PublishRename = func(from, to string) error { return errors.New("base canary: publication fails") }
	undone := callPackageApply(t, api, staging2, applyBody("new", ws))
	require.Equal(t, http.StatusInternalServerError, undone.Code, "body=%s", undone.Body)
	packageT5.PublishRename = nil

	// journal items: a crashed import stops with its journal on disk
	// (CrashAt = "membership" is the landed mid-apply fault).
	packageT5.CrashAt = "membership"
	staging3 := baseStagedUpload(t, api, raw)
	crashed := callPackageApply(t, api, staging3, applyBody("new", ws))
	require.NotEqual(t, http.StatusOK, crashed.Code, "the crash stopped the import")
	packageT5.CrashAt = ""
	journalRaw, err := os.ReadFile(b2JournalPath(api.homePath, staging3))
	require.NoError(t, err, "the crashed import's journal is on disk")

	// audit fields: the package operations' audit entries under system/.
	auditRaw, err := os.ReadFile(filepath.Join(api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err, "the audit log exists (the harness wires it)")

	// catalog
	cat := callCatalog(t, api)
	require.Equal(t, http.StatusOK, cat.Code, "body=%s", cat.Body)

	slog.SetDefault(prevLogger)

	// the audit surface must actually carry this import's audit entries (else
	// the scan is blind): the crashed apply's entry names its staging id
	require.Contains(t, string(auditRaw), staging3, "the audit surface holds the package operations' entries")

	surfaces := map[string][]byte{
		"plan.items":     got.Body,
		"preview.items":  up.Body,
		"result.items":   applied.Body,
		"undone.details": undone.Body,
		"journal.items":  journalRaw,
		"audit.fields":   auditRaw,
		"catalog":        cat.Body,
		"gateway log":    logBuf.Bytes(),
	}
	order := make([]string, 0, len(surfaces))
	for _, label := range []string{"plan.items", "preview.items", "result.items", "undone.details", "journal.items", "audit.fields", "catalog", "gateway log"} {
		order = append(order, label)
	}
	b2RequireNoD6(t, dataset, surfaces, order)
}

// TestBaseCanaryInItemsPositiveControl plants a canary in an agent NAME: the
// name travels (names are what rows carry), so `items` must show it — the
// scanner is proven to see the new surfaces.
func TestBaseCanaryInItemsPositiveControl(t *testing.T) {
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)

	const canaryID = "canary_positive_control"
	seedAgentEntities(t, api.homePath, []config.AgentConfig{
		{ID: canaryID, Name: "CANARY-POSITIVE-CONTROL", Type: "custom",
			Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"}},
	})

	got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["`+canaryID+`"]}`)
	require.Equal(t, http.StatusCreated, got.Code, "body=%s", got.Body)
	require.True(t, strings.Contains(string(got.Body), "CANARY-POSITIVE-CONTROL"),
		"the canary name is in the plan answer (names travel by design)")
	hits := b2D6Hits(string(got.Body), []string{"CANARY-POSITIVE-CONTROL"})
	require.NotEmpty(t, hits, "DBASE-5 positive control: a canary in an agent name IS found in items")
}

// baseStagedUpload uploads without applying and returns the staging id.
func baseStagedUpload(t *testing.T, api *restAPI, raw []byte) string {
	t.Helper()
	up := baseUploadRaw(t, api, raw)
	require.Equal(t, http.StatusOK, up.Code, "body=%s", up.Body)
	var preview map[string]any
	require.NoError(t, json.Unmarshal(up.Body, &preview))
	return preview["staging_id"].(string)
}
