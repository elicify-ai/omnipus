package gateway

// BASE-T15 (Go side) — frozen error codes: status and details (spec-base.md
// BASE-15, Part 2.4). Oracle: the 2.4 table — every frozen code with its
// status; name_suffix_exhausted stays 409. The page texts are the TS side's
// subject (src/lib/api/__tests__/base-package-codes.test.ts).
//
// packageStatus is the landed status mapper; the test pins it forward, it
// does not derive expectations from it.

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseFrozenCodeStatuses(t *testing.T) {
	cases := []struct {
		code   string
		detail map[string]string
		want   int
	}{
		// 2.4, in table order.
		{"export_selection_invalid", map[string]string{"reason": "no_roots"}, http.StatusBadRequest},
		{"skill_not_found", map[string]string{"skill": "notes"}, http.StatusNotFound},
		{"connector_not_found", map[string]string{"connector": "github"}, http.StatusNotFound},
		{"skill_not_exportable", map[string]string{"skill": "notes", "file": "f", "reason": "link"}, http.StatusUnprocessableEntity},
		{"too_many_connectors", map[string]string{"count": "9", "limit": "8"}, http.StatusUnprocessableEntity},
		{"export_too_large", map[string]string{"limit": "size", "count": "1", "limit_bytes": "1"}, http.StatusUnprocessableEntity},
		{"invalid_element", map[string]string{"element_type": "gizmo", "element": "g1", "file": "f"}, http.StatusUnprocessableEntity},
		{"element_not_creatable", map[string]string{"type": "gizmo", "element": "g1"}, http.StatusUnprocessableEntity},
		{"manifest_mismatch", map[string]string{"reason": "ref_mismatch", "element": "x"}, http.StatusUnprocessableEntity},
		{"element_type_not_supported", map[string]string{"type": "gizmo", "element": "g1"}, http.StatusUnprocessableEntity},
		{"name_suffix_exhausted", map[string]string{"type": "gizmo", "name": "notes"}, http.StatusConflict}, // K7: stays 409 (landed)
		{"target_ambiguous", map[string]string{"ref": "agent:x"}, http.StatusUnprocessableEntity},           // B8
		{"plan_digest_mismatch", nil, http.StatusConflict},                                                  // B8
		// r3 I17/I19 additions to the frozen table.
		{"plan_stale", nil, http.StatusConflict},
		{"payload_changed", map[string]string{"file": "agents/a/main.txt"}, http.StatusUnprocessableEntity},
		{"plan_digest_required", nil, http.StatusBadRequest},
		{"target_not_allowed", map[string]string{"ref": "agent:x", "target_id": "t1"}, http.StatusUnprocessableEntity},
		{"target_changed", map[string]string{"target": "t1"}, http.StatusConflict},
	}
	for _, c := range cases {
		pe := &omnpkg.PackageError{Code: c.code, Detail: c.detail}
		require.Equal(t, c.want, packageStatus(pe), "%s must answer %d (Part 2.4)", c.code, c.want)
	}
}

func TestBaseNewCodesAreFrozenNames(t *testing.T) {
	// The frozen names are the wire codes; the engine's constants must carry
	// exactly these strings (2.4). Asserted through the engine's constants,
	// so a constant rename or a code string drift is loud.
	byString := map[string]string{
		"skill_not_found":          omnpkg.CodeSkillNotFound,
		"connector_not_found":      omnpkg.CodeConnectorNotFound,
		"skill_not_exportable":     omnpkg.CodeSkillNotExportable,
		"too_many_connectors":      omnpkg.CodeTooManyConnectors,
		"target_ambiguous":         omnpkg.CodeTargetAmbiguous,
		"plan_digest_mismatch":     omnpkg.CodePlanDigestMismatch,
		"not_built":                omnpkg.CodeNotBuilt,
		"name_suffix_exhausted":    omnpkg.CodeNameSuffixExhausted,
		"export_selection_invalid": omnpkg.CodeExportSelectionInvalid,
		// r3 I17/I19: the five new codes, frozen now. Constant names follow
		// BE1's errors.go (flagged in the lane report as a rebase fix if the
		// names differ).
		"plan_stale":           omnpkg.CodePlanStale,
		"payload_changed":      omnpkg.CodePayloadChanged,
		"plan_digest_required": omnpkg.CodePlanDigestRequired,
		"target_not_allowed":   omnpkg.CodeTargetNotAllowed,
		"target_changed":       omnpkg.CodeTargetChanged,
	}
	for want, got := range byString {
		require.Equal(t, want, got, "the frozen code string of 2.4 must not drift")
	}
}
