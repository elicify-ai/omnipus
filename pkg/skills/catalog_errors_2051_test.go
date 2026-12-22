package skills

// #2051 round 4, V4b-2 and the review-time install check. Oracle: the Chief
// Architect ruling of 6 Dec 2026 08:58Z, quoted:
//   call 1: "A name with several publishers gets 409 with a plain reason.
//            Other catalog failures get 502 with a catalog reason. The disk
//            text stays only for real local failures."
//   call 2: "the review runs the same install check before it answers 200,
//            so Install is never offered for a package it will refuse."
// The registry side of call 1 is that a catalog failure is told apart from a
// local one (typed), with the error text callers already print unchanged.
//
// The ClawHub twin answers like the live catalog did on 6 Dec 2026 (gateway
// log, validator machine, lines 129727-129742): 409 AMBIGUOUS_SKILL_SLUG for a
// bare slug several publishers use, and the package for (slug, ownerHandle).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ambiguousClawHubTwin(t *testing.T, zipBuf []byte) *httptest.Server {
	t.Helper()
	sum := sha256.Sum256(zipBuf)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := r.URL.Query().Get("ownerHandle")
		switch r.URL.Path {
		case "/api/v1/skills/summarize-pro":
			if owner == "" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":"AMBIGUOUS_SKILL_SLUG","message":"Ambiguous skill slug","matches":["mkpareek0315","seanford"]}`))
				return
			}
			_ = json.NewEncoder(w).Encode(clawhubSkillResponse{
				Slug:          "summarize-pro",
				LatestVersion: &clawhubVersionInfo{Version: "1.0.0", SHA256: hex.EncodeToString(sum[:])},
			})
		case "/api/v1/download":
			// Like the live catalog: an unknown slug is a 404, the
			// ambiguity answer is only for summarize-pro.
			if r.URL.Query().Get("slug") != "summarize-pro" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"Skill not found"}`))
				return
			}
			if owner == "" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`Ambiguous skill slug "summarize-pro". Retry with ownerHandle.`))
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBuf)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Skill not found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func summarizeProZip(t *testing.T) []byte {
	return createTestZip(t, map[string]string{
		"SKILL.md": "---\nname: summarize-pro\ndescription: Use when the user asks for a summary.\n---\n\nBody.\n",
	})
}

// A bare slug that several publishers use is ErrAmbiguousSlug (typed), and
// the printed text is the catalog's own answer, unchanged.
func TestCatalog2051_AmbiguousSlugIsTyped(t *testing.T) {
	srv := ambiguousClawHubTwin(t, summarizeProZip(t))
	reg := newTestRegistry(srv.URL, "")

	_, err := reg.DownloadAndInstall(context.Background(), "summarize-pro", "", filepath.Join(t.TempDir(), "s"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrAmbiguousSlug), "want ErrAmbiguousSlug, got %v", err)
	assert.False(t, errors.Is(err, ErrCatalogFailed), "ambiguity is its own kind")
	assert.Contains(t, err.Error(), "HTTP 409", "the text the install_skill tool prints is unchanged")
	var ce *CatalogError
	require.True(t, errors.As(err, &ce))
	assert.True(t, ce.Answered)
}

// The same slug with its publisher downloads (the publisher-scoped path).
func TestCatalog2051_OwnerScopedDownloadSucceeds(t *testing.T) {
	srv := ambiguousClawHubTwin(t, summarizeProZip(t))
	reg := newTestRegistry(srv.URL, "")
	target := filepath.Join(t.TempDir(), "s")

	res, err := reg.DownloadAndInstallForOwner(context.Background(), "summarize-pro", "mkpareek0315", "", target)
	require.NoError(t, err)
	assert.True(t, res.Verified, "the owner-scoped metadata carried the checksum")
	_, statErr := os.Stat(filepath.Join(target, "SKILL.md"))
	require.NoError(t, statErr)
}

// Another catalog error answer is ErrCatalogFailed with the catalog's own
// message; an unreachable catalog is ErrCatalogFailed and not answered.
func TestCatalog2051_OtherCatalogFailuresAreTyped(t *testing.T) {
	srv := ambiguousClawHubTwin(t, summarizeProZip(t))
	reg := newTestRegistry(srv.URL, "")

	_, err := reg.DownloadAndInstall(context.Background(), "no-such-skill", "", filepath.Join(t.TempDir(), "s"))
	require.Error(t, err)
	var ce *CatalogError
	require.True(t, errors.As(err, &ce), "a 404 answer is a catalog failure, got %T %v", err, err)
	assert.True(t, errors.Is(err, ErrCatalogFailed))
	assert.True(t, ce.Answered)
	assert.Equal(t, "Skill not found", ce.Message, "the catalog's own words, from its JSON error field")

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	_, err = newTestRegistry(closedURL, "").DownloadAndInstall(context.Background(), "x", "", filepath.Join(t.TempDir(), "s"))
	require.Error(t, err)
	require.True(t, errors.As(err, &ce), "an unreachable catalog is a catalog failure, got %T %v", err, err)
	assert.True(t, errors.Is(err, ErrCatalogFailed))
	assert.False(t, ce.Answered, "the catalog was not reached")
	assert.NotEmpty(t, ce.Message, "the connection failure's reason is kept")
}

// A package over the download limit is a catalog failure; a checksum
// mismatch is ErrCatalogChecksum with today's text.
func TestCatalog2051_TooLargeAndChecksum(t *testing.T) {
	zipBuf := summarizeProZip(t)
	srv := ambiguousClawHubTwin(t, zipBuf)
	small := NewClawHubRegistry(ClawHubConfig{Enabled: true, BaseURL: srv.URL, MaxZipSize: 10})
	_, err := small.DownloadAndInstallForOwner(context.Background(), "summarize-pro", "mkpareek0315", "", filepath.Join(t.TempDir(), "s"))
	require.Error(t, err)
	var ce *CatalogError
	require.True(t, errors.As(err, &ce), "got %T %v", err, err)
	assert.True(t, ce.TooLarge)
	assert.True(t, errors.Is(err, ErrCatalogFailed))

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/download" {
			_, _ = w.Write(zipBuf)
			return
		}
		_ = json.NewEncoder(w).Encode(clawhubSkillResponse{Slug: "summarize-pro",
			LatestVersion: &clawhubVersionInfo{Version: "1.0.0", SHA256: "00"}})
	}))
	t.Cleanup(bad.Close)
	_, err = newTestRegistry(bad.URL, "").DownloadAndInstall(context.Background(), "summarize-pro", "", filepath.Join(t.TempDir(), "s"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrCatalogChecksum), "got %v", err)
	assert.Contains(t, err.Error(), "hash verification failed", "today's text is kept")
}

// A local failure (the target cannot be written) is not a catalog failure.
func TestCatalog2051_LocalFailureIsNotCatalog(t *testing.T) {
	srv := ambiguousClawHubTwin(t, summarizeProZip(t))
	reg := newTestRegistry(srv.URL, "")
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))

	_, err := reg.DownloadAndInstallForOwner(context.Background(), "summarize-pro", "mkpareek0315", "", filepath.Join(blocker, "s"))
	require.Error(t, err)
	var ce *CatalogError
	assert.False(t, errors.As(err, &ce), "an extraction into an unwritable place is local, got %v", err)
}

// CheckStagedInstall answers exactly what the install would: nested metadata
// passes, a non-string category is SAVE_CHECK_FAILED with the install's text,
// a nested dot-path is refused, and nothing is written into the staged folder.
func TestCatalog2051_CheckStagedInstallMatchesInstall(t *testing.T) {
	ok := stageSkillMD(t, sheetsWriterMD(nestedOpenclawMetadata))
	require.NoError(t, CheckStagedInstall("sheets-writer", ok))
	entries, err := os.ReadDir(ok)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the check writes nothing into the staged folder")
	parent, err := os.ReadDir(filepath.Dir(ok))
	require.NoError(t, err)
	assert.Len(t, parent, 1, "the check's scratch beside the staged folder is removed")

	bad := stageSkillMD(t, sheetsWriterMD("metadata:\n  category: 1"))
	checkErr := CheckStagedInstall("sheets-writer", bad)
	require.Error(t, checkErr)
	assert.True(t, errors.Is(checkErr, ErrSaveCheckFailed), "got %v", checkErr)
	installErr := installStaged(t.TempDir(), "sheets-writer", bad)
	require.Error(t, installErr)
	var c1, c2 *ChangeError
	require.True(t, errors.As(checkErr, &c1))
	require.True(t, errors.As(installErr, &c2))
	assert.Equal(t, c2.Text, c1.Text, "the review answers the install's own refusal text")

	dotted := stageSkillMD(t, sheetsWriterMD(""))
	require.NoError(t, os.MkdirAll(filepath.Join(dotted, "a", ".hidden"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dotted, "a", ".hidden", "x.md"), []byte("x"), 0o644))
	dotErr := CheckStagedInstall("sheets-writer", dotted)
	require.Error(t, dotErr)
	assert.True(t, errors.Is(dotErr, ErrSaveCheckFailed), "got %v", dotErr)
}
