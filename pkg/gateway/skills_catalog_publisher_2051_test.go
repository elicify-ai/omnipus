package gateway

// #2051 round 4 (diagnosis DIAGNOSIS-round4.md, V4b-1 and V4b-2). Oracle: the
// Chief Architect ruling of 6 Dec 2026 08:58Z (Discord #cross-team), quoted:
//   call 1: "add an optional `owner_handle` to SkillInstallRequest. Allowed
//     only with `slug`; sent with `upload_id` → 400. ... The server uses the
//     existing publisher-scoped download ... The review stores the publisher,
//     and Install with `review_id` must name the same one (same "source
//     differs → 409" rule the contract already has for slug). A name with
//     several publishers gets 409 with a plain reason. Other catalog failures
//     get 502 with a catalog reason. The disk text stays only for real local
//     failures."
//   call 2: "Install and copy: metadata must be a map; `display_name` and
//     `category` must be strings when present; any other value is allowed.
//     ... the review runs the same install check before it answers 200, so
//     Install is never offered for a package it will refuse."
// The 409 text after a source mismatch is the contract's, quoted from
// SkillInstallRequest.review_id: "The skill changed after review. Review it
// again."
//
// Harness: the real REST handlers and the real ClawHub registry client,
// pointed at a ClawHub twin that answers like the live catalog did on
// 6 Dec 2026 (gateway log, validator machine, lines 129727-129742): 409
// AMBIGUOUS_SKILL_SLUG for summarize-pro without a publisher, the package with
// ownerHandle. Packages carry a catalog checksum, so they are verified and
// no trust step is involved.

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

const catalogStaleText = "The skill changed after review. Review it again."

// sheets-writer 1.0.8's frontmatter shape (public ClawHub package), the emoji
// value replaced by plain text.
const sheetsWriter2051MD = "---\nname: sheets-writer\ndescription: Use when the user wants to append rows to a configured sheet.\nversion: 1.0.8\n" +
	`metadata: {"openclaw":{"homepage":"https://porteden.com","requires":{"bins":["porteden"]},"primaryEnv":"PE_API_KEY","install":[{"id":"brew","kind":"brew","bins":["porteden"]}]}}` +
	"\n---\n\n# sheets-writer\n\nBody.\n"

type catalogTwin2051 struct {
	mu        sync.Mutex
	owners    []string // ownerHandle of every download request
	packages  map[string][]byte
	ambiguous map[string]bool
}

func zip2051(t *testing.T, skillMD string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("SKILL.md")
	require.NoError(t, err)
	_, err = f.Write([]byte(skillMD))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func newCatalogTwin2051(t *testing.T) (*catalogTwin2051, string) {
	t.Helper()
	tw := &catalogTwin2051{
		packages: map[string][]byte{
			"summarize-pro": zip2051(t, "---\nname: summarize-pro\ndescription: Use when the user asks for a summary.\n---\n\nBody.\n"),
			"sheets-writer": zip2051(t, sheetsWriter2051MD),
			"bad-category":  zip2051(t, "---\nname: bad-category\ndescription: Use when testing a bad category.\nmetadata:\n  category: 1\n---\n\nBody.\n"),
		},
		ambiguous: map[string]bool{"summarize-pro": true},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := r.URL.Query().Get("ownerHandle")
		var slug string
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/skills/"):
			slug = strings.TrimPrefix(r.URL.Path, "/api/v1/skills/")
		case r.URL.Path == "/api/v1/download":
			slug = r.URL.Query().Get("slug")
			tw.mu.Lock()
			tw.owners = append(tw.owners, owner)
			tw.mu.Unlock()
		}
		pkg, known := tw.packages[slug]
		if !known {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Skill not found"}`))
			return
		}
		if tw.ambiguous[slug] && owner == "" {
			w.WriteHeader(http.StatusConflict)
			if r.URL.Path == "/api/v1/download" {
				_, _ = w.Write([]byte(`Ambiguous skill slug "` + slug + `". Retry with ownerHandle.`))
			} else {
				_, _ = w.Write([]byte(`{"code":"AMBIGUOUS_SKILL_SLUG","matches":["mkpareek0315","seanford"]}`))
			}
			return
		}
		if r.URL.Path == "/api/v1/download" {
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(pkg)
			return
		}
		sum := sha256.Sum256(pkg)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug":          slug,
			"latestVersion": map[string]any{"version": "1.0.8", "sha256": hex.EncodeToString(sum[:])},
		})
	}))
	t.Cleanup(srv.Close)
	return tw, srv.URL
}

func (tw *catalogTwin2051) downloadOwners() []string {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	return append([]string(nil), tw.owners...)
}

func newCatalogAPI2051(t *testing.T) (*restAPI, *catalogTwin2051) {
	t.Helper()
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	tw, url := newCatalogTwin2051(t)
	api.skillRegistry = skills.NewClawHubRegistry(skills.ClawHubConfig{Enabled: true, BaseURL: url})
	return api, tw
}

type errBody2051 struct {
	Error string  `json:"error"`
	Code  *string `json:"code"`
}

func decodeErr2051(t *testing.T, w *httptest.ResponseRecorder) errBody2051 {
	t.Helper()
	var e errBody2051
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &e), "error body: %s", w.Body.String())
	return e
}

func reviewID2051(t *testing.T, w *httptest.ResponseRecorder) gen.SkillInstallReview {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, "review must answer 200, body: %s", w.Body.String())
	var rv gen.SkillInstallReview
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rv))
	require.NotEmpty(t, rv.ReviewId)
	return rv
}

// Call 1: a catalog row with its publisher reaches review (spec US-7 AS4,
// FR-042), through the publisher-scoped download.
func TestCatalog2051_ReviewWithPublisherStages(t *testing.T) {
	api, tw := newCatalogAPI2051(t)
	w := uat2PostSkills(t, api, "/api/v1/skills/install/review",
		map[string]any{"slug": "summarize-pro", "owner_handle": "mkpareek0315"})
	rv := reviewID2051(t, w)
	assert.Equal(t, "summarize-pro", rv.Name)
	assert.Equal(t, []string{"mkpareek0315"}, tw.downloadOwners(), "the download named exactly the publisher the screen sent")
}

// Call 1: without a publisher, a name several publishers use is 409 with a
// plain reason, never the disk text; the server does not pick a publisher.
func TestCatalog2051_AmbiguousNameIs409NotDisk(t *testing.T) {
	for _, path := range []string{"/api/v1/skills/install/review", "/api/v1/skills/install"} {
		t.Run(path, func(t *testing.T) {
			api, tw := newCatalogAPI2051(t)
			w := uat2PostSkills(t, api, path, map[string]any{"slug": "summarize-pro"})
			require.Equal(t, http.StatusConflict, w.Code, "body: %s", w.Body.String())
			e := decodeErr2051(t, w)
			require.NotNil(t, e.Code)
			assert.Equal(t, "SKILL_PUBLISHER_AMBIGUOUS", *e.Code)
			assert.Contains(t, e.Error, `"summarize-pro"`, "the reason names the skill")
			assert.Contains(t, e.Error, "Several publishers")
			assert.NotContains(t, strings.ToLower(e.Error), "disk", "never the storage text for a catalog answer")
			for _, o := range tw.downloadOwners() {
				assert.Empty(t, o, "the server never picks a publisher on its own")
			}
		})
	}
}

// Call 1: another catalog failure is 502 with the catalog's reason, never the
// disk text.
func TestCatalog2051_OtherCatalogFailureIs502WithReason(t *testing.T) {
	api, _ := newCatalogAPI2051(t)
	w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"slug": "no-such-skill"})
	require.Equal(t, http.StatusBadGateway, w.Code, "body: %s", w.Body.String())
	e := decodeErr2051(t, w)
	require.NotNil(t, e.Code)
	assert.Equal(t, "SKILL_CATALOG_FAILED", *e.Code)
	assert.Contains(t, e.Error, `"Skill not found"`, "the catalog's own words are quoted")
	assert.NotContains(t, strings.ToLower(e.Error), "disk")
}

// Call 1: owner_handle is allowed only with slug.
func TestCatalog2051_OwnerWithUploadIs400(t *testing.T) {
	api, tw := newCatalogAPI2051(t)
	for _, path := range []string{"/api/v1/skills/install/review", "/api/v1/skills/install"} {
		w := uat2PostSkills(t, api, path, map[string]any{"upload_id": "ref-1", "owner_handle": "mkpareek0315"})
		require.Equal(t, http.StatusBadRequest, w.Code, "%s body: %s", path, w.Body.String())
		assert.Contains(t, decodeErr2051(t, w).Error, "owner_handle applies only to slug installs")
	}
	assert.Empty(t, tw.downloadOwners(), "nothing was downloaded")
}

// Call 1: the review stores the publisher; Install with review_id must name
// the same one (source differs → 409, the review stays usable), and with the
// same one it installs.
func TestCatalog2051_InstallMustNameReviewedPublisher(t *testing.T) {
	api, _ := newCatalogAPI2051(t)
	rv := reviewID2051(t, uat2PostSkills(t, api, "/api/v1/skills/install/review",
		map[string]any{"slug": "summarize-pro", "owner_handle": "mkpareek0315"}))

	for _, body := range []map[string]any{
		{"slug": "summarize-pro", "review_id": rv.ReviewId, "owner_handle": "seanford"},
		{"slug": "summarize-pro", "review_id": rv.ReviewId},
	} {
		w := uat2PostSkills(t, api, "/api/v1/skills/install", body)
		require.Equal(t, http.StatusConflict, w.Code, "body %v answered: %s", body, w.Body.String())
		assert.Equal(t, catalogStaleText, decodeErr2051(t, w).Error)
		_, statErr := os.Stat(filepath.Join(api.homePath, "skills", "summarize-pro"))
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "nothing installed after a source mismatch")
	}

	w := uat2PostSkills(t, api, "/api/v1/skills/install",
		map[string]any{"slug": "summarize-pro", "review_id": rv.ReviewId, "owner_handle": "mkpareek0315", "category": "business"})
	require.Equal(t, http.StatusOK, w.Code, "same publisher installs, body: %s", w.Body.String())
	var sk gen.Skill
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &sk))
	assert.Equal(t, "summarize-pro", sk.Name)
	assert.Equal(t, gen.SkillCategory("business"), sk.Category)
}

// Call 2 (V4b-1, ST-16): a catalog package with nested metadata is reviewed
// and installs with a category.
func TestCatalog2051_NestedMetadataPackageInstalls(t *testing.T) {
	api, _ := newCatalogAPI2051(t)
	rv := reviewID2051(t, uat2PostSkills(t, api, "/api/v1/skills/install/review",
		map[string]any{"slug": "sheets-writer", "owner_handle": "porteden"}))
	w := uat2PostSkills(t, api, "/api/v1/skills/install",
		map[string]any{"slug": "sheets-writer", "review_id": rv.ReviewId, "owner_handle": "porteden", "category": "business"})
	require.Equal(t, http.StatusOK, w.Code, "nested metadata must install (ruling call 2), body: %s", w.Body.String())
	var sk gen.Skill
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &sk))
	assert.Equal(t, gen.SkillCategory("business"), sk.Category)
	got, err := os.ReadFile(filepath.Join(api.homePath, "skills", "sheets-writer", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(got), `"openclaw"`)
}

// Call 2: the review runs the install check before it answers 200 — a
// package the install would refuse is refused at review, with the install's
// code, and no review is recorded.
func TestCatalog2051_ReviewRunsInstallCheck(t *testing.T) {
	api, _ := newCatalogAPI2051(t)
	w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"slug": "bad-category"})
	require.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
	e := decodeErr2051(t, w)
	require.NotNil(t, e.Code)
	assert.Equal(t, "SAVE_CHECK_FAILED", *e.Code)
	assert.Contains(t, e.Error, "metadata.category")
	api.installReviews.mu.Lock()
	n := len(api.installReviews.byID)
	api.installReviews.mu.Unlock()
	assert.Zero(t, n, "no review is recorded for a package Install would refuse")
	staged, _ := os.ReadDir(filepath.Join(api.homePath, "skills", ".staging"))
	assert.Empty(t, staged, "the staged copy is removed")
}
