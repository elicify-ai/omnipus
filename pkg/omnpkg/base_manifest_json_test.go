package omnpkg_test

// base_manifest_json_test.go — base S-01 (epic #1094 landing 1): every
// format 3 element carries requires, [] when empty; format 1 and 2 elements
// never write it (TestB2WriterFormatAndOrder).

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestBaseManifestRequiresJSON(t *testing.T) {
	keys := func(t *testing.T, el omnpkg.ManifestElement) map[string]json.RawMessage {
		t.Helper()
		b, err := json.Marshal(el)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &m))
		return m
	}
	base := omnpkg.ManifestElement{Type: "skill", Schema: 1, SourceID: "notes", Name: "Notes", Files: []string{}}

	t.Run("format3_empty_requires_written_as_empty_list", func(t *testing.T) {
		el := base
		el.Ref = "skill:notes"
		m := keys(t, el)
		require.Contains(t, m, "requires")
		require.JSONEq(t, `[]`, string(m["requires"]))
		require.Equal(t, `"skill:notes"`, string(m["ref"]))
	})
	t.Run("format3_requires_kept", func(t *testing.T) {
		el := base
		el.Ref = "agent:a"
		el.Requires = []string{"skill:notes"}
		require.JSONEq(t, `["skill:notes"]`, string(keys(t, el)["requires"]))
	})
	t.Run("format2_element_has_no_requires", func(t *testing.T) {
		m := keys(t, base)
		require.NotContains(t, m, "requires")
		require.NotContains(t, m, "ref")
	})
	t.Run("round_trip", func(t *testing.T) {
		el := base
		el.Ref = "skill:notes"
		el.Requires = []string{"agent:a"}
		b, err := json.Marshal(el)
		require.NoError(t, err)
		var back omnpkg.ManifestElement
		require.NoError(t, json.Unmarshal(b, &back))
		require.Equal(t, el, back)
	})
}
