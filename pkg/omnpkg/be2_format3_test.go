package omnpkg_test

import (
	"bytes"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// be2V3Bundle is a valid format 3 two-agent bundle (refs, empty requires)
// built by the test, never by the engine; patch edits its manifest document.
func be2V3Bundle(t *testing.T, patch func(els []map[string]any)) []byte {
	t.Helper()
	parts, doc := b2ArchiveParts(t, 2, 3)
	els, ok := doc["elements"].([]map[string]any)
	require.True(t, ok, "fixture elements shape")
	for _, el := range els {
		id, isStr := el["source_id"].(string)
		require.True(t, isStr, "fixture source_id shape")
		el["ref"] = "agent:" + id
		el["requires"] = []any{}
	}
	if patch != nil {
		patch(els)
	}
	return b2RenderArchive(t, parts, doc)
}

// TestBE2ReaderAcceptsFormat3: base BASE-01 (S-02, S-03) and BASE-02 (S-04)
// through the public reader: a valid format 3 bundle verifies and reads its
// refs; a format 3 element without its ref is manifest_mismatch ref_mismatch.
func TestBE2ReaderAcceptsFormat3(t *testing.T) {
	_, err := omnpkg.Verify(bytes.NewReader(be2V3Bundle(t, nil)))
	require.NoError(t, err, "BASE-01: readers accept format 3")
	m, _, err := omnpkg.ReadPackage(bytes.NewReader(be2V3Bundle(t, nil)))
	require.NoError(t, err)
	require.Equal(t, 3, m.FormatVersion)
	for _, el := range m.Elements {
		require.Equal(t, "agent:"+el.SourceID, el.Ref)
	}
	_, err = omnpkg.Verify(bytes.NewReader(be2V3Bundle(t, func(els []map[string]any) { delete(els[1], "ref") })))
	b2WantError(t, err, "manifest_mismatch", map[string]string{"reason": "ref_mismatch", "element": "agent:b2-agent-01"})
}
