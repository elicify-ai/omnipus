package gateway

// RED for #2169 (WP-2 of stream 1963; test author lane, fix authored later by
// a different model — this file pins the oracle, never the implementation).
//
// Oracle (issue #2169's own Done-when, never the code): an uploaded skill
// whose SKILL.md declares a top-level `version: 2.3.4` must have the install
// review carry 2.3.4; a SKILL.md without a version line keeps the documented
// 0.0.0 fallback (docs/skills.md:188 — "The version shows in the install
// review"). The review ANSWER is the surface both the card and the answer
// show: SkillInstallReview.version ("Version of the staged skill as declared
// by its source", contracts SkillInstallReview.yaml).
//
// Release state this fails against (map stream-1963 WP-2, read at
// cebd684781a35): on the upload path StageUploadedSkill returns no
// InstallResult, so the review is built with installedSkillVersion(nil) =
// "0.0.0" (pkg/gateway/rest_skills_review.go:200, installedSkillVersion at
// pkg/gateway/rest_skills.go:638-643) and the declared version is never read.
// First red run: /workspace/logs/1963/red-wp2-v1.log.
//
// The zip/flat-root shape follows skills_uat2_zip_install_test.go: SKILL.md at
// the zip root (a wrapped folder is the uploader's 400 refusal, out of scope
// here). The shared frontmatter parser already treats `version` as a known
// string key (pkg/skills/loader.go frontmatterFields), so the staged SKILL.md
// below is a valid skill, not a staging refusal.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uploadReviewVersion stages an upload through the install review exactly the
// way the screen does (store upload -> POST /skills/install/review) and
// returns the `version` field of the SkillInstallReview answer.
func uploadReviewVersion(t *testing.T, fileName, skillMD string) string {
	t.Helper()
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	data := uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: skillMD}})
	ref := uat2StoreUpload(t, api, fileName, data)
	w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
	require.Equal(t, http.StatusOK, w.Code, "the uploaded skill opens an install review; body: %s", w.Body.String())
	var review struct {
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &review),
		"the review answer is the SkillInstallReview object: %s", w.Body.String())
	return review.Version
}

// #2169 Done-when 1: uploading a SKILL.md that declares version: 2.3.4 gives
// a review whose answer carries 2.3.4 (not 0.0.0).
func TestUploadInstallReview_CarriesDeclaredVersion(t *testing.T) {
	md := "---\nname: versioned-skill\ndescription: Use when a version review test needs a skill.\nversion: 2.3.4\n---\n\nBody.\n"
	got := uploadReviewVersion(t, "versioned-skill.zip", md)
	assert.Equal(t, "2.3.4", got,
		"#2169: the install review must carry the version the SKILL.md declares, not %q", got)
}

// #2169 Done-when 2: a SKILL.md without a version line keeps the documented
// 0.0.0 fallback. This half already holds on release and pins it so the fix
// cannot drop the fallback while adding the declared version.
func TestUploadInstallReview_WithoutVersionLine_KeepsZeroFallback(t *testing.T) {
	md := "---\nname: plain-skill\ndescription: Use when a version fallback test needs a skill.\n---\n\nBody.\n"
	got := uploadReviewVersion(t, "plain-skill.zip", md)
	assert.Equal(t, "0.0.0", got,
		"#2169: without a declared version the review keeps the 0.0.0 fallback")
}
