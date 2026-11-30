package generated

// Epic #2034 landing 1 — T-19, spec §3.3 step 1 / §3.2 code table / FR-014 /
// OPEN-3. The same contract-test pattern as gate_r1_secrets_503_contract_test.go:
// parse contracts/openapi.yaml and pin the declared surface, because Hard
// Constraint #8 makes the contract the single source of truth for every byte
// crossing the gateway/SPA boundary.
//
// Pinned, straight from §3.3 step 1: new path /library/{workspace_id}/office-pdf
// beside the download path; get; operationId getLibraryOfficePdf (OPEN-3's
// proposed resolution — if the chief's contract edit lands the alternative
// downloadLibraryOfficePdf, reconciling this constant is test-side work owned
// by this author); tags [Library]; BearerAuth; parameters workspace_id + path
// mirroring the download operation; 200 application/pdf binary with a
// Content-Disposition attachment header; 400/401/403/404/500 as the existing
// refs; 413/415/422/503/504 as ErrorResponse (§3.3 counts 422 twice — the
// content-mismatch and the conversion-failure rows share the one status); and
// the five machine codes of §3.2's table documented on the ErrorResponse schema.
//
// RED reason: the contract is not edited — the path does not exist in
// contracts/openapi.yaml (the first assertion names exactly that). The
// verify-contracts half of T-19 (regenerated artifacts committed without
// drift) is the make target at GREEN time and is reported as deferred to
// CHECK's gate evidence, not asserted here.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const officePdfContractPath = "/library/{workspace_id}/office-pdf"
const officePdfContractOperationID = "getLibraryOfficePdf"

func TestContract_LibraryOfficePdfRoute(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(contractsDir(), "openapi.yaml"))
	require.NoError(t, err)
	var doc struct {
		Paths      map[string]map[string]any `yaml:"paths"`
		Components struct {
			Schemas   map[string]any `yaml:"schemas"`
			Responses map[string]any `yaml:"responses"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(data, &doc))

	item, ok := doc.Paths[officePdfContractPath]
	require.True(t, ok,
		"BLOCKED: %s is not in contracts/openapi.yaml — required by spec §3.3/FR-014 (RED reason: contract not edited)", officePdfContractPath)
	op, isOp := item["get"].(map[string]any)
	require.True(t, isOp, "the office-pdf path declares a get operation (§3.3)")

	t.Run("operation identity follows OPEN-3 and mirrors download", func(t *testing.T) {
		require.Equal(t, officePdfContractOperationID, op["operationId"],
			"operationId is the OPEN-3 proposed getLibraryOfficePdf")
		tags, _ := op["tags"].([]any)
		require.Contains(t, tags, "Library", "the operation carries the Library tag (§3.3)")
		security, _ := op["security"].([]any)
		require.Len(t, security, 1, "BearerAuth, exactly like the download operation (§3.3)")
		sec, _ := security[0].(map[string]any)
		require.Contains(t, sec, "BearerAuth")

		download, ok := doc.Paths["/library/{workspace_id}/download"]
		require.True(t, ok, "instrument: the download path this operation mirrors exists")
		dlOp, dlIsOp := download["get"].(map[string]any)
		require.True(t, dlIsOp, "instrument: the download operation is a mapping")

		params := contractParamShapes(t, op)
		dlParams := contractParamShapes(t, dlOp)
		require.Equal(t, dlParams, params,
			"parameters workspace_id + path mirror the download operation (§3.3)")
	})

	t.Run("responses declare the success body and every refusal status", func(t *testing.T) {
		responses, _ := op["responses"].(map[string]any)
		require.NotNil(t, responses, "the operation declares responses")

		ok200, declared := responses["200"].(map[string]any)
		require.True(t, declared, "200 is declared (§3.3)")
		content, _ := ok200["content"].(map[string]any)
		require.Contains(t, content, "application/pdf",
			"200 is a fixed application/pdf body (§3.3: binary, application/pdf)")
		headers, _ := ok200["headers"].(map[string]any)
		require.Contains(t, headers, "Content-Disposition",
			"the 200 declares its Content-Disposition attachment header (§3.1/FR-002)")

		// 400/401/403/404/500 as the existing refs, and the office refusal
		// statuses 413/415/422/503/504 — every one an ErrorResponse body.
		for _, status := range []string{"400", "401", "403", "404", "500", "413", "415", "422", "503", "504"} {
			resp, declared := responses[status]
			require.True(t, declared, "status %s is declared on the operation (§3.3)", status)
			if status == "400" || status == "401" || status == "403" || status == "404" || status == "500" {
				continue // the existing shared refs; their schema shape is already pinned elsewhere
			}
			require.Equal(t, "#/components/schemas/ErrorResponse", errorSchemaRef(t, resp, doc.Components.Responses),
				"status %s declares the ErrorResponse schema (§3.3)", status)
		}
	})

	t.Run("ErrorResponse documents the five office codes", func(t *testing.T) {
		// §3.3 step 2 puts the codes in the SCHEMA file's `code` description
		// (the established convention — the package-routes codes are
		// documented the same way). openapi.yaml's components entry for
		// ErrorResponse is only a `$ref: ./components/schemas/ErrorResponse.yaml`,
		// so the description lives beside the schema, not under this
		// document's components node.
		schemaData, err := os.ReadFile(filepath.Join(contractsDir(), "components", "schemas", "ErrorResponse.yaml"))
		require.NoError(t, err)
		var schema struct {
			Properties struct {
				Code struct {
					Description string `yaml:"description"`
				} `yaml:"code"`
			} `yaml:"properties"`
		}
		require.NoError(t, yaml.Unmarshal(schemaData, &schema))
		for _, code := range []string{
			"office_preview_not_set_up",
			"office_preview_unsupported_type",
			"office_preview_too_large",
			"office_preview_timed_out",
			"office_preview_failed",
		} {
			require.Contains(t, schema.Properties.Code.Description, code,
				"the ErrorResponse schema documents %s in its code table (§3.2 via §3.3 step 2)", code)
		}
	})
}

// contractParamShapes extracts a comparable (name, in, required) list.
func contractParamShapes(t *testing.T, op map[string]any) []string {
	t.Helper()
	raw, _ := op["parameters"].([]any)
	shapes := make([]string, 0, len(raw))
	for _, p := range raw {
		pm, ok := p.(map[string]any)
		require.True(t, ok, "a parameter is an object")
		name, _ := pm["name"].(string)
		in, _ := pm["in"].(string)
		required, _ := pm["required"].(bool)
		shapes = append(shapes, name+"|"+in+"|"+map[bool]string{true: "required", false: "optional"}[required])
	}
	return shapes
}
