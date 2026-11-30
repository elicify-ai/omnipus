package skills

// Issue #1573 (RED): every ZIP-staging fault of an authorized upload must come
// back as a typed ErrUploadRefused with a safe reason — the rule broken plus the
// offending entry name, never file content — so installSkill can answer a 4xx
// refusal (contracts/openapi.yaml POST /skills/install → 400BadRequest) instead
// of mapping the raw extractor error to 502 "could not stage skill".
//
// Oracle: /workspace/logs/skills-1573/issue-1573.md ("typed 4xx refusals with
// safe reason text (rule plus entry name, never content) and a refused audit
// entry"; cases: path traversal entry, oversize, symlink entry, malformed zip,
// too many files) and the /skills/install contract. The audit-entry and HTTP
// facets are pinned at the gateway level (rest_skills_upload_refusals_1573_test.go);
// this file pins the staging classification contract itself.
//
// The zip *limits* (entry count, per-entry and total bytes) are enforced and
// boundary-pinned in pkg/utils/zip_test.go; the defect under test is only the
// error classification of their rejections.
//
// Failability: at 072f09d2a all five cases return the raw extractor error
// (not errors.Is ErrUploadRefused), so installSkill answers 502. Existing
// upload_test.go tests pin only rejection + staging cleanup, not the type.

import (
	"archive/zip"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refusal1573PerEntryLimit is the per-entry expanded-bytes ceiling the
// extractor enforces (pkg/utils/zip.go::maxZipEntryBytes, 5 MiB, unexported, at
// this commit). It only SIZES the case-2 input; the expected outcome comes from
// the oracle, never from this number. If the ceiling moves, this input moves
// with it (test-side reconciliation, same author).
const refusal1573PerEntryLimit = 5 * 1024 * 1024

// Content markers planted inside entry bodies / the malformed file / the symlink
// target. A refusal reason is "the rule broken plus the entry name, never file
// content" (issue #1573), so no reason may echo them.
const (
	refusal1573TraversalPayload = "1573-traversal-content-secret"
	refusal1573OversizeMarker   = "1573-oversize-content-secret"
	refusal1573SymlinkTarget    = "/etc/1573-symlink-content-secret"
	refusal1573BrokenMagic      = "1573-malformed-content-secret"
)

type refusal1573Case struct {
	name     string
	fileName string // upload file name; the slug derives from its base
	build    func(t *testing.T, path string)
	// entryName is the offending entry whose name the reason must carry;
	// empty when no single entry applies (malformed zip, entry-count rule).
	entryName string
	// ruleWords is the minimal vocabulary any honest reason for this rule
	// uses. The contract does not fix the wording, so the assertion accepts
	// any of these; it still fails a reason that names neither (the oracle's
	// "the rule broken" half).
	ruleWords []string
	// contentMarkers must never appear in a refusal reason.
	contentMarkers []string
}

func refusal1573Cases() []refusal1573Case {
	return []refusal1573Case{
		{
			name:     "path traversal entry",
			fileName: "1573-trav.zip",
			build: func(t *testing.T, path string) {
				refusal1573WriteZip(t, path, []refusal1573ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: validFor("1573-trav")},
					{name: "../1573-escape.txt", mode: 0o644, body: refusal1573TraversalPayload},
				})
			},
			entryName:      "../1573-escape.txt",
			ruleWords:      []string{"path", "unsafe", "escape", "traversal", "outside"},
			contentMarkers: []string{refusal1573TraversalPayload},
		},
		{
			name:     "oversized entry",
			fileName: "1573-big.zip",
			build: func(t *testing.T, path string) {
				body := strings.Repeat("x", refusal1573PerEntryLimit+1-len(refusal1573OversizeMarker)) + refusal1573OversizeMarker
				refusal1573WriteZip(t, path, []refusal1573ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: validFor("1573-big")},
					{name: "1573-big.bin", mode: 0o644, body: body},
				})
			},
			entryName:      "1573-big.bin",
			ruleWords:      []string{"large", "size", "bytes", "exceed", "limit"},
			contentMarkers: []string{refusal1573OversizeMarker},
		},
		{
			name:     "symlink entry",
			fileName: "1573-sym.zip",
			build: func(t *testing.T, path string) {
				refusal1573WriteZip(t, path, []refusal1573ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: validFor("1573-sym")},
					{name: "1573-sym", mode: fs.ModeSymlink | 0o777, body: refusal1573SymlinkTarget},
				})
			},
			entryName:      "1573-sym",
			ruleWords:      []string{"symlink", "symbolic", "link"},
			contentMarkers: []string{refusal1573SymlinkTarget},
		},
		{
			name:     "malformed zip",
			fileName: "1573-broken.zip",
			build: func(t *testing.T, path string) {
				require.NoError(t, os.WriteFile(path, []byte(refusal1573BrokenMagic+" — not a zip archive at all"), 0o600))
			},
			entryName:      "",
			ruleWords:      []string{"zip", "invalid", "archive", "read"},
			contentMarkers: []string{refusal1573BrokenMagic},
		},
		{
			name:     "too many entries",
			fileName: "1573-many.zip",
			build: func(t *testing.T, path string) {
				entries := make([]refusal1573ZipEntry, 0, MaxUploadedSkillArchiveEntries+1)
				entries = append(entries, refusal1573ZipEntry{name: "SKILL.md", mode: 0o644, body: validFor("1573-many")})
				for i := 1; i <= MaxUploadedSkillArchiveEntries; i++ {
					entries = append(entries, refusal1573ZipEntry{name: fmt.Sprintf("assets/%04d.txt", i), mode: 0o644, body: "x"})
				}
				refusal1573WriteZip(t, path, entries)
			},
			entryName: "",
			ruleWords: []string{"entries", "entry", "many", "limit", "files"},
		},
	}
}

type refusal1573ZipEntry struct {
	name string
	mode fs.FileMode
	body string
}

// refusal1573WriteZip builds the archive at path from the ordered entries, in
// the test's own temp dir (no files from outside the repo, no network).
func refusal1573WriteZip(t *testing.T, path string, entries []refusal1573ZipEntry) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		w, createErr := zw.CreateHeader(h)
		require.NoError(t, createErr)
		_, writeErr := w.Write([]byte(e.body))
		require.NoError(t, writeErr)
	}
	require.NoError(t, zw.Close())
}

func TestStageUploadedSkill1573_BadZipUploadsAreTypedRefusals(t *testing.T) {
	for _, tc := range refusal1573Cases() {
		t.Run(tc.name, func(t *testing.T) {
			stagingRoot := t.TempDir()
			upload := filepath.Join(t.TempDir(), tc.fileName)
			tc.build(t, upload)

			_, _, err := StageUploadedSkill(upload, stagingRoot)
			require.Error(t, err, "the bad upload must be refused")

			// The refusal must be TYPED so installSkill maps it to a 4xx
			// answer (issue #1573: today the raw error reaches the 502 path).
			assert.ErrorIs(t, err, ErrUploadRefused,
				"the staging fault must be a typed refusal (ErrUploadRefused), not a raw extractor error; got %q", err)

			// Safe reason: the rule broken plus the entry name, never content.
			reason := err.Error()
			require.NotEmpty(t, reason)
			if tc.entryName != "" {
				assert.Contains(t, reason, tc.entryName,
					"the refusal reason must name the offending entry (issue #1573)")
			}
			assert.True(t, refusal1573MentionsAny(reason, tc.ruleWords),
				"the refusal reason must name the broken rule (any of %v); got %q", tc.ruleWords, reason)
			for _, marker := range tc.contentMarkers {
				assert.NotContains(t, reason, marker,
					"the refusal reason must never carry file content (issue #1573)")
			}

			// Nothing is staged or left on disk.
			left, readErr := os.ReadDir(stagingRoot)
			require.NoError(t, readErr)
			assert.Empty(t, left, "a refused upload leaves nothing staged")
		})
	}
}

// refusal1573MentionsAny reports whether s carries any of the words
// (case-insensitive), the wording-tolerant form of "the reason names the rule".
func refusal1573MentionsAny(s string, words []string) bool {
	lower := strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// TestStageUploadedSkill1573_ValidZipStillStages is the instrument control: the
// same builder with a valid flat zip stages normally, so the five refusals
// above fail for the classification reason, not because the test's zips are
// broken. Expected values come from the upload contract itself (a valid zip
// stages under its file-name slug with SKILL.md at its root).
func TestStageUploadedSkill1573_ValidZipStillStages(t *testing.T) {
	stagingRoot := t.TempDir()
	upload := filepath.Join(t.TempDir(), "1573-ok.zip")
	refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: validFor("1573-ok")},
		{name: "reference/a.md", mode: 0o644, body: "ref\n"},
	})

	slug, stagedDir, err := StageUploadedSkill(upload, stagingRoot)
	require.NoError(t, err)
	assert.Equal(t, "1573-ok", slug)
	staged, readErr := os.ReadFile(filepath.Join(stagedDir, "SKILL.md"))
	require.NoError(t, readErr)
	assert.Equal(t, validFor("1573-ok"), string(staged))
}
