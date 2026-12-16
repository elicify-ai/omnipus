// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Fixtures kept from the deleted office-pdf route tests (#2054 Stage 3): the
// minimal .docx builder, the Library fixture and the shared-service swap are
// still used by the Library source-read and render-platform tests.

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

// officePdfData is the D-1 style minimal valid OOXML .docx: a zip whose
// [Content_Types].xml declares the WordprocessingML main type.
func officePdfData(t *testing.T, marker string) []byte {
	t.Helper()
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + marker + `</w:t></w:r></w:p></w:body></w:document>`,
	}
	return officePdfZip(t, files)
}

// officePdfZip builds a real zip archive from the named files, in sorted name
// order (deterministic bytes).
func officePdfZip(t *testing.T, files map[string]string) []byte {
	return officePdfZipMethod(t, files, zip.Deflate)
}

// officePdfZipMethod is officePdfZip with the per-entry storage method made
// explicit.
func officePdfZipMethod(t *testing.T, files map[string]string, method uint16) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		h := &zip.FileHeader{Name: name, Method: method}
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		_, err = w.Write([]byte(files[name]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

type officePdfFixture struct {
	api  *restAPI
	wsID string
}

func newOfficePdfFixture(t *testing.T) *officePdfFixture {
	t.Helper()
	api, id := buildLibraryTestAPI(t)
	require.NoError(t, os.MkdirAll(workDir(api, id), 0o700))
	return &officePdfFixture{api: api, wsID: id}
}

func (f *officePdfFixture) seed(t *testing.T, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(workDir(f.api, f.wsID), filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(t, os.WriteFile(full, data, 0o600))
}

func officePdfUseShared(t *testing.T, svc *preview.Service) {
	t.Helper()
	previous := preview.Shared()
	preview.SetShared(svc)
	t.Cleanup(func() { preview.SetShared(previous) })
}

// trustedRendererFixture registers the PDF renderer fixture as an operator
// registered component under home at root and drops one unhashed file next to
// it, as the removed Office fixture did. It returns that file's path.
func trustedRendererFixture(t *testing.T, home, root string) string {
	t.Helper()
	officepreview.RegisteredRendererFixture(t, home, root, true)
	dependency := filepath.Join(root, "unhashed-resource.txt")
	require.NoError(t, os.WriteFile(dependency, []byte("original resource"), 0o600))
	return dependency
}
