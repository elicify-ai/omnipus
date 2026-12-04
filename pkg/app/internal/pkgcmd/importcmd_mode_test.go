package pkgcmd

// importcmd_mode_test.go — epic #1094 landing 1, `omnipus import --mode
// replace|merge` (spec B8R-29, founder Q138 B and Q2 A, CA rulings 16, 69
// and 71). Replace and Merge only with an explicit --mode; the CLI re-plans
// the staged upload (POST /packages/import/{staging_id}/preview with
// {mode, decisions: []}), prints the mode, the targets and the overwrites
// even with --yes, and applies with the plan_digest. No terminal and no
// --yes stops before the apply call; a per-item choice stops even with
// --yes; an unknown outcome is never retried; exit 0, 1 or 2.
//
// Developer tests written with the code (CLI build), to be replaced or
// adopted by the test author.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fixturePlanDigest = "pd-3f0c1d2e"

// replanGateway is the fake gateway plus the re-plan route.
type replanGateway struct {
	*fakeGateway
	mu      sync.Mutex
	status  int
	body    string
	replans []capturedRequest
}

func newReplanGateway(t *testing.T) *replanGateway {
	t.Helper()
	g := &replanGateway{fakeGateway: newFakeGateway(t), status: http.StatusOK}
	mux, ok := g.handler.(*http.ServeMux)
	require.True(t, ok)
	mux.HandleFunc("POST /api/v1/packages/import/{staging_id}/preview", func(w http.ResponseWriter, r *http.Request) {
		g.record(&g.replans, r)
		g.mu.Lock()
		status, body := g.status, g.body
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	g.withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research"}).
		servePreview(previewBody(t, nil))
	return g
}

func (g *replanGateway) serveReplan(status int, body string) *replanGateway {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status, g.body = status, body
	return g
}

func (g *replanGateway) replanCount() int {
	g.fakeGateway.mu.Lock()
	defer g.fakeGateway.mu.Unlock()
	return len(g.replans)
}

// applyCount counts only apply calls (the re-plan has its own route).
func (g *replanGateway) applyCount() int { return g.counts().applies }

// replanBody is the re-planned PackageImportPreview with items and digest.
func replanBody(t *testing.T, mode, digest string, rows ...map[string]any) string {
	t.Helper()
	var p map[string]any
	require.NoError(t, json.Unmarshal([]byte(previewBody(t, nil)), &p))
	p["mode"] = mode
	if digest != "" {
		p["plan_digest"] = digest
	}
	p["items"] = rows
	return string(mustJSON(t, p))
}

func replaceRow() map[string]any {
	return map[string]any{
		"ref": "skill:notes", "kind": "skill", "kind_label": "Skills", "source_id": "notes", "name": "notes",
		"action": "replace", "target_id": "sk-1", "target_name": "notes (yours)",
		"overwrites": []string{"SKILL.md", "scripts/run.sh"}, "overwrite_count": 5,
	}
}

func addRow() map[string]any {
	return map[string]any{
		"ref": "agent:" + fixtureAgentID, "kind": "agent", "kind_label": "Agents", "source_id": fixtureAgentID,
		"name": "Writer", "action": "add",
	}
}

func okApply(t *testing.T) []applyReply {
	return []applyReply{{status: http.StatusOK, body: resultBody(t, "Writer", fixtureResearchWorkspaceID, "live", nil)}}
}

func modeFile(t *testing.T) string {
	t.Helper()
	return writeFixtureFile(t, t.TempDir(), "writer.omnpkg", buildPackage(t, pkgFixture{}))
}

func jsonBody(t *testing.T, c capturedRequest) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(c.body, &m), "body %s", c.body)
	return m
}

func TestImportCLI_ModeOnlyExplicit(t *testing.T) {
	t.Run("no --mode: new, no re-plan, no digest", func(t *testing.T) {
		g := newReplanGateway(t)
		g.scriptApply(okApply(t), false)
		_, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes")
		require.Equal(t, 0, exitCodeOf(t, err))
		require.Zero(t, g.replanCount(), "never re-planned without an explicit mode")
		body := jsonBody(t, g.last(g.applies))
		assert.Equal(t, "new", body["mode"])
		assert.NotContains(t, body, "plan_digest")
	})
	for _, mode := range []string{"replace", "merge"} {
		t.Run("--mode "+mode+": re-plan with no decisions, apply with the digest", func(t *testing.T) {
			g := newReplanGateway(t)
			g.serveReplan(http.StatusOK, replanBody(t, mode, fixturePlanDigest, addRow()))
			g.scriptApply(okApply(t), false)
			_, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", mode)
			require.Equal(t, 0, exitCodeOf(t, err))
			require.Equal(t, 1, g.replanCount())
			rp := g.last(g.replans)
			assert.Equal(t, "/api/v1/packages/import/"+fixtureStagingID+"/preview", rp.path)
			assert.JSONEq(t, `{"mode":"`+mode+`","decisions":[]}`, string(rp.body))
			body := jsonBody(t, g.last(g.applies))
			assert.Equal(t, mode, body["mode"])
			assert.Equal(t, fixturePlanDigest, body["plan_digest"])
			assert.NotContains(t, body, "decisions", "the CLI sends no per-item decisions")
			for _, c := range append(g.applies, g.replans...) {
				assert.Empty(t, c.header.Get("X-Reauth-Token"), "no password token (founder Q2 A)")
			}
		})
	}
	t.Run("an unknown --mode is a usage error before any upload", func(t *testing.T) {
		g := newReplanGateway(t)
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "Replace ")
		require.Equal(t, exitUsage, exitCodeOf(t, err))
		assert.Contains(t, stderr, "--mode")
		assert.Zero(t, g.counts().uploads)
	})
}

func TestImportCLI_PrintsConsequencesWithYes(t *testing.T) {
	g := newReplanGateway(t)
	g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, addRow(), replaceRow()))
	g.scriptApply(okApply(t), false)
	stdout, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
	require.Equal(t, 0, exitCodeOf(t, err))
	assert.NotContains(t, stdout, "[y/N]", "--yes asks nothing")
	for _, want := range []string{
		"Mode: replace",
		`Agents "Writer": add as new`,
		`Skills "notes": replace "notes (yours)"`,
		"overwrites SKILL.md, scripts/run.sh and 3 more",
	} {
		assert.Contains(t, stdout, want)
	}
	assert.Less(t, strings.Index(stdout, "Mode: replace"), strings.Index(stdout, "Imported "), "printed before the apply outcome")
}

func TestImportCLI_YesSkipsOnlyTheQuestion(t *testing.T) {
	t.Run("a re-plan without a digest is refused, nothing applied", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusOK, replanBody(t, "replace", "", replaceRow()))
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Contains(t, stderr, "plan_digest")
		assert.Zero(t, g.applyCount())
	})
	t.Run("a stale plan fails, not re-applied", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, replaceRow()))
		g.scriptApply([]applyReply{{status: http.StatusConflict, body: `{"code":"plan_digest_mismatch","error":"the plan changed"}`}}, false)
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Contains(t, stderr, "plan_digest_mismatch")
		assert.Equal(t, 1, g.applyCount())
	})
	t.Run("without --yes the question is asked and y applies", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusOK, replanBody(t, "merge", fixturePlanDigest, replaceRow()))
		g.scriptApply(okApply(t), false)
		stdout, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "y\n", "import", modeFile(t), "--mode", "merge")
		require.Equal(t, 0, exitCodeOf(t, err))
		assert.Contains(t, stdout, "as merge? [y/N]")
		assert.Equal(t, 1, g.applyCount())
	})
}

func TestImportCLI_NoTerminalNoYesStops(t *testing.T) {
	g := newReplanGateway(t)
	g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, replaceRow()))
	g.scriptApply(okApply(t), false)
	in, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
	require.NoError(t, err)
	_, err = in.WriteString("y\n")
	require.NoError(t, err)
	_, err = in.Seek(0, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = in.Close() })

	root := testRoot(g.fakeGateway, Options{Token: "tok"})
	var stdout, stderr strings.Builder
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetIn(in)
	root.SetArgs([]string{"import", modeFile(t), "--mode", "replace"})
	err = root.Execute()
	require.Equal(t, exitFailed, exitCodeOf(t, err))
	assert.Equal(t, 1, g.replanCount(), "the preview may run so the plan prints")
	assert.Contains(t, stdout.String(), `Skills "notes": replace "notes (yours)"`)
	assert.Contains(t, stderr.String(), "No terminal")
	assert.Zero(t, g.applyCount(), "stops before the apply call")
}

func TestImportCLI_PerItemChoiceStopsEvenWithYes(t *testing.T) {
	t.Run("target_choices in the plan", func(t *testing.T) {
		g := newReplanGateway(t)
		row := replaceRow()
		delete(row, "target_id")
		delete(row, "target_name")
		row["target_choices"] = []map[string]any{{"id": "sk-1", "name": "notes"}, {"id": "sk-2", "name": "notes (2)"}}
		g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, row))
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Contains(t, stderr, `"notes (2)"`)
		assert.Contains(t, stderr, "Import page")
		assert.Zero(t, g.applyCount())
	})
	t.Run("target_ambiguous from the re-plan", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusUnprocessableEntity, `{"code":"target_ambiguous","error":"a choice is open","details":{"ref":"skill:notes","reason":"no_pick"}}`)
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Contains(t, stderr, "skill:notes")
		assert.Contains(t, stderr, "Import page")
		assert.Zero(t, g.applyCount())
	})
}

func TestImportCLI_UnknownOutcomeNeverRetried(t *testing.T) {
	g := newReplanGateway(t)
	g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, replaceRow()))
	g.scriptApply(nil, true)
	_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
	require.Equal(t, exitFailed, exitCodeOf(t, err))
	assert.Contains(t, stderr, "may or may not have completed")
	assert.Equal(t, 1, g.applyCount(), "never retried")
}

func TestImportCLI_ExitCodes(t *testing.T) {
	t.Run("0: success, warnings printed", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, replaceRow()))
		g.scriptApply([]applyReply{{status: http.StatusOK, body: resultBody(t, "Writer", fixtureResearchWorkspaceID, "live",
			[]map[string]any{{"code": "audit_off", "message": "audit logging is off"}})}}, false)
		stdout, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "replace")
		require.Equal(t, 0, exitCodeOf(t, err))
		assert.Contains(t, stdout, "warning audit_off")
	})
	t.Run("1: a refused re-plan", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusNotFound, `{"code":"staging_not_found","error":"gone"}`)
		_, stderr, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--yes", "--mode", "merge")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Contains(t, stderr, "staging_not_found")
		assert.Zero(t, g.applyCount())
	})
	t.Run("1: cancelled at the question", func(t *testing.T) {
		g := newReplanGateway(t)
		g.serveReplan(http.StatusOK, replanBody(t, "replace", fixturePlanDigest, replaceRow()))
		_, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "n\n", "import", modeFile(t), "--mode", "replace")
		require.Equal(t, exitFailed, exitCodeOf(t, err))
		assert.Zero(t, g.applyCount())
	})
	t.Run("2: usage", func(t *testing.T) {
		g := newReplanGateway(t)
		_, _, err := runCommand(t, testRoot(g.fakeGateway, Options{Token: "tok"}), "", "import", modeFile(t), "--mode", "skip")
		require.Equal(t, exitUsage, exitCodeOf(t, err))
	})
}
