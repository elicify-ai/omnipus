//go:build goolm && stdjson

package gateway

// Q92 / CodeQL #3324 (gate report row: codeql-report-2.md #3324,
// go/path-injection). C-13's review (spec lines 319-324, route row 715) used
// to inspect the installed target with os.Stat
// (rest_skills_review.go::stageInstallReview), which follows links: a
// dangling skills/<slug> link answered 200 with replaces_existing:false and a
// live one reached a later refusal or 500. The fix inspects the folder and
// its SKILL.md entry with Lstat only (skills.InstalledInstructionEntry): a
// linked skill folder is refused with the write-path rule's existing
// SAVE_CHECK_FAILED refusal, and a SKILL.md link that does not resolve to a
// regular file captured with the skill is refused with the existing
// SKILL_INSTRUCTION_UNRESOLVED observation refusal — before anything outside
// the skills root is touched. A link that resolves inside the skill stays
// accepted (spec line 578: a symlink inside a skill folder is judged at its
// target by the existing resolution).
//
// RED at a93a84fdc (the os.Stat sink), GREEN at 11f09beb5 and every later
// head of this landing. Mutation guards: refusing every link (live and
// dangling alike) kills the inside-resolving case; restoring the following
// Stat kills the dangling refusals; touching the target for any read would
// show up as the planted sentinel bytes or listing changing.
import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// q92Sentinel is planted in every target outside the skills root. The request
// must never change it: nothing a link points to is read into a write path or
// touched. (Reads are excluded structurally: the refusal text is identical
// for a live and a dangling target, so the answer cannot depend on anything
// at the far end of the link.)
const q92Sentinel = "Q92-OUTSIDE-TARGET-SENTINEL-3D"

func q92PostInstallReview(t *testing.T, api *restAPI) *httptest.ResponseRecorder {
	t.Helper()
	upload := newNativeReviewUpload(t, api, reviewWeatherR1, "")
	return postNativeReviewRequest(api, "/api/v1/skills/install/review", nativeReviewRequestBytes(t, upload.request))
}

func q92DecodeErrorResponse(t *testing.T, w *httptest.ResponseRecorder) gen.ErrorResponse {
	t.Helper()
	var resp gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body=%s", w.Body.String())
	return resp
}

func TestInstallReview_LinkedInstalledTargetIsInspectedWithoutFollowing(t *testing.T) {
	t.Run("a linked skill folder is refused SAVE_CHECK_FAILED, live and dangling target alike", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			planted bool
		}{{"live", true}, {"dangling", false}} {
			t.Run(tc.name, func(t *testing.T) {
				api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
				outside := filepath.Join(t.TempDir(), "q92-outside-target")
				require.NoError(t, os.MkdirAll(outside, 0o700))
				sentinel := filepath.Join(outside, "SKILL.md")
				require.NoError(t, os.WriteFile(sentinel, []byte(q92Sentinel), 0o600))
				root := filepath.Join(api.homePath, "skills")
				require.NoError(t, os.MkdirAll(root, 0o700))
				// The installed folder itself is the link; the link text is
				// identical in both cases.
				require.NoError(t, os.Symlink(outside, filepath.Join(root, "weather")))
				if !tc.planted {
					require.NoError(t, os.Remove(sentinel))
				}

				w := q92PostInstallReview(t, api)

				// Never 200 with replaces_existing:false: the review refuses
				// outright with the write-path rule's existing refusal
				// (refusalText wraps the SAVE_CHECK_FAILED reason; the code
				// is 400 per the closed refusal-class mapping).
				require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
				resp := q92DecodeErrorResponse(t, w)
				require.NotNil(t, resp.Code)
				assert.Equal(t, "SAVE_CHECK_FAILED", *resp.Code)
				assert.Equal(t,
					"the change to 'weather' was not saved: 'weather' is a symlink; a skill write never goes through a link",
					resp.Error)

				// Nothing a link points to is touched: the outside target
				// keeps exactly its planted state (empty for the dangling
				// case, the sentinel bytes for the live one).
				entries, err := os.ReadDir(outside)
				require.NoError(t, err)
				assert.Len(t, entries, func() int {
					if tc.planted {
						return 1
					}
					return 0
				}(), "the outside target was not touched")
				if tc.planted {
					got, readErr := os.ReadFile(sentinel)
					require.NoError(t, readErr)
					assert.Equal(t, q92Sentinel, string(got), "outside target bytes untouched")
				}
			})
		}
	})

	t.Run("b SKILL.md link outside the skill is refused SKILL_INSTRUCTION_UNRESOLVED, live and dangling", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			planted bool
		}{{"live", true}, {"dangling", false}} {
			t.Run(tc.name, func(t *testing.T) {
				api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
				root := filepath.Join(api.homePath, "skills")
				dir := filepath.Join(root, "weather")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				target := filepath.Join(t.TempDir(), "q92-outside-instruction.md")
				require.NoError(t, os.WriteFile(target, []byte(q92Sentinel), 0o600))
				require.NoError(t, os.Symlink(target, filepath.Join(dir, "SKILL.md")))
				if !tc.planted {
					require.NoError(t, os.Remove(target))
				}

				w := q92PostInstallReview(t, api)

				// Never 200 with replaces_existing:false: the observation's
				// existing refusal (an absolute target is never a regular
				// file captured with the skill), 400 in the closed
				// refusal-class mapping.
				require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
				resp := q92DecodeErrorResponse(t, w)
				require.NotNil(t, resp.Code)
				assert.Equal(t, "SKILL_INSTRUCTION_UNRESOLVED", *resp.Code)
				assert.Equal(t, fmt.Sprintf(
					"skill 'weather' cannot be served: its instruction file is a symlink to '%s', which is not a regular file captured with the skill (outside the skill, Omnipus control metadata, or missing or not a plain file); fix the instruction file outside Omnipus and try again",
					target), resp.Error)

				if tc.planted {
					got, err := os.ReadFile(target)
					require.NoError(t, err)
					assert.Equal(t, q92Sentinel, string(got), "outside target bytes untouched")
				}
			})
		}
	})

	t.Run("c SKILL.md link resolving inside the skill stays accepted", func(t *testing.T) {
		api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
		root := filepath.Join(api.homePath, "skills")
		dir := filepath.Join(root, "weather")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "instruction.md"), []byte(reviewWeatherR1), 0o600))
		require.NoError(t, os.Symlink("instruction.md", filepath.Join(dir, "SKILL.md")))

		w := q92PostInstallReview(t, api)

		require.Equal(t, http.StatusOK, w.Code, "a linked instruction whose target is a regular file captured with the skill is judged at its target and accepted: %s", w.Body.String())
		var review gen.SkillInstallReview
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &review))
		require.NotEmpty(t, review.ReviewId, "a real review operation id")
		assert.Equal(t, "weather", review.Name)
		// Contract row (spec line 324): replaces_existing reports the
		// installed instruction entry the staged copy would replace — and
		// that entry exists here, link and all.
		assert.True(t, review.ReplacesExisting)
	})
}
