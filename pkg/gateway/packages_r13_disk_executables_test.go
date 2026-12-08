package gateway

// D3-3/D3-6, CA51, and the explicit DiskPayload M3/M4/M5 gap brief.
// Real signed-in upload, staged manifest and DiskPayloadSource; no stub payload.

import (
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// The existing b8ExtendedBundle does not serialize Element.Executable. This
// new input-only builder preserves that literal field and format-3 refs;
// it does not change any old helper or choose expected production output.
func r13ExecutableBundle(t *testing.T, extra ...b8BundleElement) []byte {
	t.Helper()
	parts, doc := b2GatewayPartsFor(t, []string{specSourceID}, []string{"Executable test writer"}, 3)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	for _, el := range elements {
		el["ref"] = fmt.Sprintf("%s:%s", el["type"], el["source_id"])
	}
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok)
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	for _, addition := range extra {
		paths := make([]string, 0, len(addition.Files))
		for path := range addition.Files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		size := 0
		for _, path := range paths {
			body := addition.Files[path]
			parts = append(parts, tarPart{name: path, body: body})
			files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
			size += len(body)
		}
		el := addition.Element
		row := map[string]any{
			"type": el.Type, "schema": 1, "source_id": el.SourceID, "name": el.Name,
			"ref": el.Type + ":" + el.SourceID, "files": paths, "bytes": size,
		}
		if len(el.Executable) > 0 {
			row["executable"] = append([]string(nil), el.Executable...)
		}
		elements = append(elements, row)
		counts[el.Type]++
	}
	doc["elements"] = elements
	return b2GatewayRender(t, parts, doc)
}

func r13ExecutableSkill(slug string, executable []string) b8BundleElement {
	base := "omnipus/skills/" + slug + "/"
	return b8BundleElement{
		Element: omnpkg.ManifestElement{Type: "skill", SourceID: slug, Name: slug, Executable: executable},
		Files: map[string][]byte{
			base + "SKILL.md": []byte("---\nname: " + slug + "\ndescription: Provides synthetic executable-list test files.\n---\n# Test skill\n"),
			base + "a.sh":     []byte("#!/bin/sh\nprintf 'synthetic a\\n'\n"),
			base + "m.sh":     []byte("#!/bin/sh\nprintf 'synthetic m\\n'\n"),
			base + "z.sh":     []byte("#!/bin/sh\nprintf 'synthetic z\\n'\n"),
		},
	}
}

func TestR13Gateway_DiskExecutableListsKeepElementIdentityAndOrder(t *testing.T) {
	const a = "omnipus/skills/r13-tool-a/"
	const b = "omnipus/skills/r13-tool-b/"
	// Three reverse-ordered entries, rather than a two-key map whose
	// enumeration could accidentally already be sorted in the M3 mutant.
	unsorted := []string{a + "z.sh", a + "m.sh", a + "a.sh"}
	f := newB8GatewayFixture(t, false)
	b8UploadBundle(t, f, r13ExecutableBundle(t,
		r13ExecutableSkill("r13-tool-a", unsorted),
		r13ExecutableSkill("r13-tool-b", []string{b + "z.sh", b + "a.sh"}),
		r13ExecutableSkill("r13-plain", nil)))
	manifest, payload, err := openStagedPayload(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, payload.Close()) })
	found := 0
	for _, el := range manifest.Elements {
		if el.Type == "skill" && el.SourceID == "r13-tool-a" {
			found++
			require.Equal(t, unsorted, el.Executable, "instrument: the uploaded manifest really preserves the unsorted input")
		}
	}
	require.Equal(t, 1, found)
	for _, tc := range []struct {
		name, typ, id string
		want          []string
		known         bool
	}{
		{"unknown_element", "skill", "absent", nil, false},
		{"known_empty", "skill", "r13-plain", []string{}, true},
		{"sorted_first_skill", "skill", "r13-tool-a", []string{a + "a.sh", a + "m.sh", a + "z.sh"}, true},
		{"separate_second_skill", "skill", "r13-tool-b", []string{b + "a.sh", b + "z.sh"}, true},
		{"wrong_element_type", "agent", "r13-tool-a", nil, false},
		{"source_id_case_is_exact", "skill", "R13-tool-a", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, known := payload.Executables(tc.typ, tc.id)
			require.Equal(t, tc.known, known, "known is keyed by BOTH manifest element type and source id")
			require.Equal(t, tc.want, got, "exact sorted own list; nil unknown differs from known non-nil empty")
		})
	}
}
