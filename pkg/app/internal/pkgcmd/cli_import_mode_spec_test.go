//go:build goolm && stdjson

package pkgcmd

// Independent CLI oracles: spec-b8-replace-merge-undo.md B8R-29/B8-S-39;
// spec-base.md S14 and schema rows 565-566; CA rulings 69/71 (4 Dec 2026).
// D10's apply refusal comes from export-import-s1-spec.md row 14 and its
// error table (apply, 422 import_mode_not_available), not a replan refusal.
// BE1's importcmd_mode_test.go is deliberately not changed or used as an oracle.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These are independently chosen fixture values, not production constants.
// Distinct upload/replan digests catch applying the upload's old New plan.
const (
	cliImportModeStage        = "cli-mode-stage"
	cliImportModeUploadPath   = "/api/v1/packages/import"
	cliImportModePreviewPath  = cliImportModeUploadPath + "/" + cliImportModeStage + "/preview"
	cliImportModeApplyPath    = cliImportModeUploadPath + "/" + cliImportModeStage + "/apply"
	cliImportModeUploadDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cliImportModePlanDigest   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// cliImportModeOutput permits a real HTTP handler to capture the output that
// existed when apply arrived; no sleeps or post-result ordering proxy.
type cliImportModeOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *cliImportModeOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *cliImportModeOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// The only double is the HTTP process edge. All import command logic, flag
// parsing, consent, rendering, request encoding and error mapping remain real.
// Exact paths are dispatched separately: a preview cannot consume an apply reply.
type cliImportModeGateway struct {
	srv           *httptest.Server
	upload        string
	previewStatus int
	preview       string
	applyStatus   int
	apply         string
	dropApply     bool
	stdout        *cliImportModeOutput
	mu            sync.Mutex
	requests      []capturedRequest
	beforeApply   string
}

func cliImportModeServer(t *testing.T, mode string) *cliImportModeGateway {
	t.Helper()
	g := &cliImportModeGateway{
		upload:        cliImportModePreview(t, "new", cliImportModeUploadDigest, nil),
		previewStatus: http.StatusOK,
		preview:       cliImportModePreview(t, mode, cliImportModePlanDigest, cliImportModeRows(mode)),
		applyStatus:   http.StatusOK,
		apply:         resultBody(t, "Writer", fixtureResearchWorkspaceID, "active", nil),
		stdout:        &cliImportModeOutput{},
	}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("HTTP fixture could not read %s: %v", r.URL.Path, err)
			http.Error(w, "fixture could not read request", http.StatusBadRequest)
			return
		}
		g.mu.Lock()
		g.requests = append(g.requests, capturedRequest{method: r.Method, path: r.URL.Path, body: body, header: r.Header.Clone()})
		if r.URL.Path == cliImportModeApplyPath {
			g.beforeApply = g.stdout.String()
		}
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/workspaces":
			_, err = io.WriteString(w, `[{"id":"`+fixtureResearchWorkspaceID+`","name":"Research","status":"active"}]`)
		case "POST " + cliImportModeUploadPath:
			w.WriteHeader(http.StatusCreated)
			_, err = io.WriteString(w, g.upload)
		case "POST " + cliImportModePreviewPath:
			w.WriteHeader(g.previewStatus)
			_, err = io.WriteString(w, g.preview)
		case "POST " + cliImportModeApplyPath:
			if g.dropApply {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(g.applyStatus)
			_, err = io.WriteString(w, g.apply)
		default:
			http.Error(w, "unexpected CLI request", http.StatusNotFound)
			t.Errorf("unexpected CLI request: %s %s", r.Method, r.URL.Path)
		}
		if err != nil {
			t.Errorf("HTTP fixture could not answer %s: %v", r.URL.Path, err)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func cliImportModePreview(t *testing.T, mode, digest string, rows []map[string]any) string {
	t.Helper()
	var p map[string]any
	require.NoError(t, json.Unmarshal([]byte(previewBody(t, nil)), &p))
	p["staging_id"], p["mode"], p["items"] = cliImportModeStage, mode, rows
	if digest != "" {
		p["plan_digest"] = digest
	}
	return string(mustJSON(t, p))
}

func cliImportModeRows(mode string) []map[string]any {
	rows := []map[string]any{
		{"ref": "agent:" + fixtureAgentID, "kind": "agent", "kind_label": "Agents", "source_id": fixtureAgentID,
			"name": "Writer", "action": "add"},
		{"ref": "skill:notebook", "kind": "skill", "kind_label": "Skills", "source_id": "notebook",
			"name": "Notebook", "action": mode, "target_id": "skill-local", "target_name": "Local notes",
			"details": []string{"Kept your copy of: private.txt"}},
	}
	if mode == "replace" {
		// B8's referenced CLI docs example: two listed files out of five,
		// so the undisplayed count is 5 - 2 = 3. Merge overwrites nothing.
		rows[1]["overwrites"] = []string{"SKILL.md", "scripts/run.sh"}
		rows[1]["overwrite_count"] = 5
	}
	return rows
}

func cliImportModeRun(t *testing.T, g *cliImportModeGateway, in io.Reader, flags ...string) (string, string, error) {
	t.Helper()
	file := defaultImportSetup(t, t.TempDir())
	root := &cobra.Command{Use: "omnipus"}
	root.AddCommand(NewImportCommand(Options{GatewayURL: g.srv.URL, Token: "cli-mode-fixture-token"}))
	var stderr bytes.Buffer
	root.SetOut(g.stdout)
	root.SetErr(&stderr)
	root.SetIn(in)
	root.SetArgs(append([]string{"import", file}, flags...))
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	err := root.ExecuteContext(ctx)
	return g.stdout.String(), stderr.String(), err
}

func cliImportModeRequests(t *testing.T, g *cliImportModeGateway, paths ...string) []capturedRequest {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	var got []string
	var packageRequests []capturedRequest
	for _, r := range g.requests {
		assert.Equal(t, "Bearer cli-mode-fixture-token", r.header.Get("Authorization"), "ruling 69: --yes does not remove authentication")
		assert.Empty(t, r.header.Get("X-Reauth-Token"), "B8R-29: no password token")
		if r.method == http.MethodGet && r.path == "/api/v1/workspaces" {
			// FR-051 permits the result's workspace-name lookup, not reauth.
			continue
		}
		got = append(got, r.path)
		packageRequests = append(packageRequests, r)
		assert.Equal(t, http.MethodPost, r.method, "B8R-29: package operations use POST")
		if r.path != cliImportModeUploadPath {
			var body map[string]any
			require.NoError(t, json.Unmarshal(r.body, &body), "package plan/apply body must be valid JSON")
			assert.NotContains(t, body, "password", "B8R-29: no password body")
		}
	}
	// Whole mutation request list excludes /auth/reauth and automatic retries.
	require.Equal(t, paths, got, "B8R-29/ruling 69: exact package request sequence")
	return packageRequests
}

func cliImportModeConsequences(t *testing.T, out, mode string) {
	t.Helper()
	// B8R-29/ruling 69 specify facts, not a byte-for-byte layout. The docs
	// referenced at B8 line 671 give the mode label and the truncated-list example.
	assert.Contains(t, out, "Mode: "+mode, "requested mode must be visible")
	var targetRows []string
	var addRows []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Notebook") {
			targetRows = append(targetRows, line)
		}
		if strings.Contains(line, "Writer") && strings.Contains(line, "add as new") {
			addRows = append(addRows, line)
		}
	}
	require.Len(t, targetRows, 1, "one plan row names the item, not just its distinct target")
	assert.Len(t, addRows, 1, "the Writer row must say it is added as new")
	for _, fact := range []string{"Notebook", "Local notes", mode} {
		assert.Contains(t, targetRows[0], fact, "row must name its source, action and target: %s", fact)
	}
	assert.Contains(t, out, "Kept your copy of: private.txt", "the server's keep consequence must be visible")
	if mode == "replace" {
		for _, fact := range []string{"SKILL.md", "scripts/run.sh", "and 3 more"} {
			assert.Contains(t, targetRows[0], fact, "overwrite consequence missing from its row: %s", fact)
		}
	}
}

// B8R-29 (247), B8-S-39 (333), ruling 69: --yes skips only consent.
func TestCLIImportMode_ExplicitModesBindReplannedDigestAndPrintConsequencesWithYes(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			stdout, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", mode, "--yes")
			require.NoError(t, err, "confirmed import must succeed: %s", stderr)
			reqs := cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
			assert.JSONEq(t, `{"mode":"`+mode+`","decisions":[]}`, string(reqs[1].body), "B8R-29: replan has no per-item choices")
			body := applyBody(t, reqs[2].body)
			assert.Equal(t, mode, body["mode"], "apply retains the explicitly requested mode")
			assert.Equal(t, cliImportModePlanDigest, body["plan_digest"], "apply binds the replan, not the upload's different digest")
			assert.NotContains(t, stdout, "[y/N]", "--yes skips the question")
			cliImportModeConsequences(t, g.beforeApply, mode)
			assert.NotContains(t, stdout+stderr, "cli-mode-fixture-token", "approved CLI addendum section 4: never print the bearer")
		})
	}
}

// B8R-29/ruling 69: neither a collision nor preview metadata picks a mode.
func TestCLIImportMode_DefaultNewIsNeverInferredFromPreview(t *testing.T) {
	for _, suggestion := range []string{"replace", "merge"} {
		t.Run(suggestion, func(t *testing.T) {
			g := cliImportModeServer(t, suggestion)
			g.upload = cliImportModePreview(t, suggestion, cliImportModeUploadDigest, cliImportModeRows(suggestion))
			_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--yes")
			require.NoError(t, err, "default New must succeed: %s", stderr)
			// Whether New also replans or carries a digest is not specified.
			g.mu.Lock()
			requests := append([]capturedRequest(nil), g.requests...)
			g.mu.Unlock()
			applies := 0
			for _, r := range requests {
				if r.path == cliImportModeApplyPath {
					applies++
					assert.Equal(t, "new", applyBody(t, r.body)["mode"], "only the explicit flag can select Replace/Merge")
				}
			}
			assert.Equal(t, 1, applies, "New is applied exactly once")
		})
	}
}

// B8R-29/ruling 71: a real non-terminal containing y cannot supply consent.
func TestCLIImportMode_NonTerminalWithoutYesNeverApplies(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			in, err := os.CreateTemp(t.TempDir(), "affirmative-input-")
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, in.Close()) })
			_, err = in.WriteString("y\n")
			require.NoError(t, err)
			_, err = in.Seek(0, io.SeekStart)
			require.NoError(t, err)
			info, err := in.Stat()
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular(), "instrument: affirmative input is a regular file, not a terminal")
			stdout, _, runErr := cliImportModeRun(t, g, in, "--mode", mode)
			assert.Equal(t, 1, exitCodeOf(t, runErr), "ruling 69: non-terminal refusal exits 1")
			// Ruling 71 allows the preview, not the apply. No exact preview count
			// is imposed here; if a plan prints, its consequences must be true.
			g.mu.Lock()
			requests := append([]capturedRequest(nil), g.requests...)
			g.mu.Unlock()
			for _, r := range requests {
				assert.NotEqual(t, cliImportModeApplyPath, r.path, "a non-terminal affirmative answer must never apply")
			}
			assert.Contains(t, stdout, "Import cancelled", "S1 non-interactive scenario: cancellation is visible")
		})
	}
}

// B8R-29/S-39: no automatic choice, including when a later row needs one.
func TestCLIImportMode_TargetChoicesRequireImportPageEvenWithYes(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			rows := cliImportModeRows(mode)
			delete(rows[1], "target_id")
			delete(rows[1], "target_name")
			rows[1]["target_choices"] = []map[string]any{{"id": "notes-1", "name": "Notebook first"}, {"id": "notes-2", "name": "Notebook second"}}
			g.preview = cliImportModePreview(t, mode, cliImportModePlanDigest, rows)
			_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", mode, "--yes")
			assert.Equal(t, 1, exitCodeOf(t, err), "per-item choice is a refusal, not success")
			cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath)
			for _, fact := range []string{"Notebook", "Notebook first", "notes-1", "Notebook second", "notes-2", "Import page"} {
				assert.Contains(t, stderr, fact, "B8R-29: list every choice and the way forward")
			}
		})
	}
}

// B8R-29 and base replan answers (580): server-side ambiguity also stops.
func TestCLIImportMode_TargetAmbiguousRequiresImportPageEvenWithYes(t *testing.T) {
	g := cliImportModeServer(t, "replace")
	g.previewStatus = http.StatusUnprocessableEntity
	g.preview = `{"code":"target_ambiguous","error":"choose an existing item","details":{"ref":"skill:notebook","reason":"no_pick"}}`
	_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", "replace", "--yes")
	assert.Equal(t, 1, exitCodeOf(t, err), "ruling 69: ambiguity fails even with --yes")
	cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath)
	for _, fact := range []string{"skill:notebook", "Import page"} {
		assert.Contains(t, stderr, fact, "ambiguity must identify the item and direct the owner to Import")
	}
}

// Ruling 69: a stale plan is not silently replanned and reapplied.
func TestCLIImportMode_StaleDigestIsRefusedWithoutRetry(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			g.applyStatus = http.StatusConflict
			g.apply = `{"code":"plan_digest_mismatch","error":"the plan changed"}`
			_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", mode, "--yes")
			assert.Equal(t, 1, exitCodeOf(t, err), "a stale plan is a refusal")
			reqs := cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
			assert.Equal(t, cliImportModePlanDigest, applyBody(t, reqs[2].body)["plan_digest"])
			assert.Contains(t, stderr, "plan_digest_mismatch", "surface the server's stale-plan code")
		})
	}
}

// Ruling 69/S1 lost-connection scenario: an uncertain apply is never resent.
func TestCLIImportMode_UnknownApplyOutcomeIsNeverRetried(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			g.dropApply = true
			_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", mode, "--yes")
			assert.Equal(t, 1, exitCodeOf(t, err), "unknown outcome must not report success")
			cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
			assert.Contains(t, stderr, "may or may not have completed", "unknown outcome is not claimed to be a refusal or rollback")
			assert.Contains(t, stderr, cliImportModeStage, "the owner can identify the uncertain import")
		})
	}
}

// S1 error table line 586 + D10 row 14 line 1480. A successful replan is
// deliberately followed by an APPLY refusal; this does not assert that a
// completed Replace implementation must always refuse the mode.
func TestCLIImportMode_D10Row14ApplyRefusalReachesTheUser(t *testing.T) {
	g := cliImportModeServer(t, "replace")
	g.applyStatus = http.StatusUnprocessableEntity
	g.apply = `{"code":"import_mode_not_available","error":"only new mode is available"}`
	_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", "replace", "--yes")
	assert.Equal(t, 1, exitCodeOf(t, err), "D10 row 14: a gateway apply refusal exits 1")
	reqs := cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
	assert.Equal(t, "replace", applyBody(t, reqs[2].body)["mode"], "D10 row 14 must reach apply with the requested mode")
	assert.Equal(t, cliImportModePlanDigest, applyBody(t, reqs[2].body)["plan_digest"], "B8R-29: the refusal is reached after a valid replan")
	assert.Contains(t, stderr, "error:", "S1 CLI refusal scenario uses an error line")
	assert.Contains(t, stderr, "import_mode_not_available", "D10 row 14: the apply error code reaches the owner")
}

// Base replan answers (580)/ruling 69: --yes cannot ignore a refused replan.
func TestCLIImportMode_ReplanRefusalNeverReachesApply(t *testing.T) {
	g := cliImportModeServer(t, "merge")
	g.previewStatus = http.StatusNotFound
	g.preview = `{"code":"staging_not_found","error":"the staged upload is gone"}`
	_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", "merge", "--yes")
	assert.Equal(t, 1, exitCodeOf(t, err), "a replan refusal exits 1")
	cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath)
	assert.Contains(t, stderr, "staging_not_found", "surface the specific replan refusal")
}

// Ruling 69/S1 exit codes (602): an out-of-enum flag value is usage, not
// success/refusal. The relative order of flag validation and upload is not pinned.
func TestCLIImportMode_UnsupportedModeIsAUsageError(t *testing.T) {
	g := cliImportModeServer(t, "new")
	_, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", "skip", "--yes")
	assert.Equal(t, 2, exitCodeOf(t, err), "ruling 69: unsupported mode is a usage error")
	assert.Contains(t, stderr, "error:", "S1 CLI usage scenario specifies an error line")
}

// Rulings 69/70: a successful import with audit disabled stays exit 0 and
// prints audit_off; --yes never suppresses warnings.
func TestCLIImportMode_SuccessWithWarningStillPrintsTheWarning(t *testing.T) {
	g := cliImportModeServer(t, "replace")
	g.apply = resultBody(t, "Writer", fixtureResearchWorkspaceID, "active", []map[string]any{{"code": "audit_off", "message": "audit logging is off"}})
	stdout, stderr, err := cliImportModeRun(t, g, strings.NewReader(""), "--mode", "replace", "--yes")
	require.NoError(t, err, "ruling 69: warnings do not change success: %s", stderr)
	cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
	assert.Contains(t, stdout, "audit_off", "ruling 70: disabled auditing is visible on the CLI")
}
