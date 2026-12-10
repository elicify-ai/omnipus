//go:build goolm && stdjson

package pkgcmd

// B8T-34 / B8R-29 / B8-S-39 / CA160; Brief8 item10. These are command
// tests with an external HTTP double, not end-to-end gateway/planner proof.
// Expected wire bodies, exits, output and ordering were derived in
// authorB8a-report7-case-plan-1.md before these assertions. No paid calls.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// A server-issued digest, deliberately different from a digest the command
// might make itself. B8R-29 requires echoing this exact value, not recomputing.
const b8CLIPlanDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const b8CLITargetID = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

func b8CLIValue[T any](v T) *T { return &v }

func b8CLIPlan(t *testing.T, mode string) gen.PackageImportPreview {
	t.Helper()
	var p gen.PackageImportPreview
	require.NoError(t, json.Unmarshal([]byte(previewBody(t, nil)), &p))
	p.Mode = b8CLIValue(gen.PackageImportPreviewMode(mode))
	p.PlanDigest = b8CLIValue(b8CLIPlanDigest)
	owner := "agent:" + fixtureAgentID
	// The fake server's extra rows exercise generic rendering, not bundle
	// resolution. In particular CA160's overwrite wording travels in Details.
	p.Items = &[]gen.PackageItemRow{
		{Kind: "agent", KindLabel: "Agents", Ref: owner, SourceId: fixtureAgentID,
			Name: "Writer", Action: gen.PackageItemRowAction(mode),
			TargetId: b8CLIValue(b8CLITargetID), TargetName: b8CLIValue("Existing Writer"),
			Details: &[]string{"Overwrites SOUL.md.", "Keeps existing chats."}},
		{Kind: "agent_memory", KindLabel: "Memory", Ref: "agent_memory:" + fixtureAgentID,
			SourceId: fixtureAgentID, Owner: &owner, Name: "Writer memory", Action: gen.PackageItemRowActionMerge,
			TargetId: b8CLIValue("room-writer"), TargetName: b8CLIValue("Writer memory"),
			Details: &[]string{"Adds only missing notes."}},
		{Kind: "skill", KindLabel: "Skills", Ref: "skill:fresh", SourceId: "fresh",
			Name: "Fresh", Action: gen.PackageItemRowActionAdd, ProposedName: b8CLIValue("Fresh-imported")},
		{Kind: "connector", KindLabel: "MCP servers", Ref: "connector:search", SourceId: "search",
			Name: "Search", Action: gen.PackageItemRowActionAdd},
	}
	return p
}

func b8CLIApplyReply(t *testing.T, mode string) applyReply {
	t.Helper()
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal([]byte(resultBody(t, "Writer", fixtureResearchWorkspaceID, "active", nil)), &result))
	result.Mode = gen.PackageImportResultMode(mode)
	if mode != "new" {
		result.Created = result.Created[:0] // no new owner for a replaced/merged agent
		result.Items = b8CLIPlan(t, mode).Items
	}
	return applyReply{status: http.StatusOK, body: string(mustJSON(t, result))}
}

func b8CLIFixture(t *testing.T, mode string) (*fakeGateway, string) {
	t.Helper()
	f := newFakeGateway(t).
		withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
		servePreview(previewBody(t, nil)).
		scriptReplan(applyReply{status: http.StatusOK, body: string(mustJSON(t, b8CLIPlan(t, mode)))}).
		scriptApply([]applyReply{b8CLIApplyReply(t, mode)}, false)
	return f, defaultImportSetup(t, t.TempDir())
}

func b8CLIAssertCalls(t *testing.T, f *fakeGateway, want ...string) {
	t.Helper()
	calls := f.requests()
	got := make([]string, 0, len(calls))
	for _, call := range calls {
		got = append(got, call.method+" "+call.path)
		// The operator's existing gateway bearer credential is not a new
		// password or reauth token. B8R-29 forbids the latter, not this auth.
		require.Equal(t, "Bearer tok", call.header.Get("Authorization"))
		require.Empty(t, call.header.Get("X-Reauth-Token"), "no new reauth token on any request")
	}
	require.Equal(t, want, got, "complete request order, including any unexpected /auth/reauth call")
	require.Empty(t, f.unexpected, "unknown calls cannot hide outside the endpoint counters")
}

func b8CLIAssertReplan(t *testing.T, f *fakeGateway, mode string) {
	t.Helper()
	require.Len(t, f.uploads, 1)
	require.Len(t, f.replans, 1, "a real distinct replan request, not the broad old Apply fake")
	require.JSONEq(t, fmt.Sprintf(`{"mode":%q,"decisions":[]}`, mode), string(f.last(f.replans).body),
		"exact body excludes passwords, tokens and implicit per-item choices")
	require.Equal(t, "application/json", f.last(f.replans).header.Get("Content-Type"))
}

// b8CLIReplaceMergeFlow is also the expressly named replacement of D10 row14.
func b8CLIReplaceMergeFlow(t *testing.T, mode string) {
	t.Helper()
	f, file := b8CLIFixture(t, mode)
	stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "",
		"import", file, "--workspace", "Research", "--yes", "--mode", mode)
	require.Equal(t, 0, exitCodeOf(t, err), "stderr=%s", stderr)
	require.Empty(t, stderr)
	b8CLIAssertCalls(t, f, "GET /api/v1/workspaces", "POST /api/v1/packages/import",
		"POST /api/v1/packages/import/"+fixtureStagingID+"/preview",
		"POST /api/v1/packages/import/"+fixtureStagingID+"/apply")
	b8CLIAssertReplan(t, f, mode)
	require.Len(t, f.applies, 1)
	require.JSONEq(t, fmt.Sprintf(`{"mode":%q,"decisions":[],"plan_digest":%q,"workspace_id":%q}`,
		mode, b8CLIPlanDigest, fixtureResearchWorkspaceID), string(f.last(f.applies).body))
	require.Contains(t, stdout, "Plan (mode "+mode+"):\n")
	require.Contains(t, stdout, fmt.Sprintf("  agent \"Writer\": %s \"Existing Writer\" (%s)\n", mode, b8CLITargetID))
	require.Contains(t, stdout, "      Overwrites SOUL.md.\n      Keeps existing chats.\n")
	require.Contains(t, stdout, "    agent_memory \"Writer memory\": merge \"Writer memory\" (room-writer)\n        Adds only missing notes.\n")
	require.Contains(t, stdout, "  skill \"Fresh\": add as new, named \"Fresh-imported\"\n")
	require.Contains(t, stdout, "  connector \"Search\": add as new\n")
	require.NotContains(t, stdout, "[y/N]", "--yes suppresses only the prompt, never the plan")
	require.NotContains(t, stdout+stderr, "password")
}

func TestB8CLI_InvalidModeBeforeFileAndGateway(t *testing.T) {
	for _, tc := range []struct{ name, mode string }{
		{"empty", ""}, {"unknown", "discard"}, {"wrong_case", "REPLACE"}, {"space", " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeGateway(t)
			missing := filepath.Join(t.TempDir(), "not-created.omnpkg")
			stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "",
				"import", missing, "--yes", "--mode", tc.mode)
			require.Equal(t, 2, exitCodeOf(t, err))
			require.Equal(t, fmt.Sprintf("error: --mode %q is not a mode; use new, replace or merge\n", tc.mode), stderr)
			require.Empty(t, stdout)
			require.Empty(t, f.requests(), "invalid mode refuses before any network call")
			require.NotContains(t, stderr, "cannot read", "the nonexistent input must not be opened first")
		})
	}
}

func TestB8CLI_NewHasNoReplanOrPlanFields(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		for _, workspace := range []bool{false, true} {
			t.Run(fmt.Sprintf("explicit_%t_workspace_%t", explicit, workspace), func(t *testing.T) {
				f, file := b8CLIFixture(t, "new")
				args := []string{"import", file, "--yes"}
				wantBody := `{"mode":"new"}`
				wantCalls := []string{"POST /api/v1/packages/import", "POST /api/v1/packages/import/" + fixtureStagingID + "/apply", "GET /api/v1/workspaces"}
				if explicit {
					args = append(args, "--mode", "new")
				}
				if workspace {
					args = append(args, "--workspace", "Research")
					wantBody = fmt.Sprintf(`{"mode":"new","workspace_id":%q}`, fixtureResearchWorkspaceID)
					wantCalls = []string{"GET /api/v1/workspaces", "POST /api/v1/packages/import", "POST /api/v1/packages/import/" + fixtureStagingID + "/apply"}
				}
				stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "", args...)
				require.Equal(t, 0, exitCodeOf(t, err), "stderr=%s", stderr)
				require.Empty(t, stderr)
				b8CLIAssertCalls(t, f, wantCalls...)
				require.Empty(t, f.replans)
				require.Len(t, f.applies, 1)
				require.JSONEq(t, wantBody, string(f.last(f.applies).body), "new sends neither digest nor decisions")
				require.Contains(t, stdout, fmt.Sprintf("Imported \"Writer\" as %s into workspace \"Research\"", fixtureNewID))
				require.NotContains(t, stdout, "Plan (mode")
			})
		}
	}
}

func TestB8CLI_ReplaceAndMergeWithYesPrintPlanAndApplyExactDigest(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) { b8CLIReplaceMergeFlow(t, mode) })
	}
}

// The injected reader is a typed answer, NOT evidence of a real terminal.
// The separate os.File row below exercises the nonterminal guard itself.
func TestB8CLI_PlanAndOverwritesPrecedeConfirmation(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, tc := range []struct {
			name, answer string
			apply        bool
		}{
			{"yes", "y\n", true}, {"no", "n\n", false}, {"eof", "", false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				f, file := b8CLIFixture(t, mode)
				stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), tc.answer,
					"import", file, "--mode", mode)
				planAt := strings.Index(stdout, "Plan (mode "+mode+"):\n")
				targetAt := strings.Index(stdout, "  agent \"Writer\": "+mode+" \"Existing Writer\"")
				overwriteAt := strings.Index(stdout, "Overwrites SOUL.md.")
				promptAt := strings.Index(stdout, "Import 1 agent as "+mode+"? [y/N] ")
				require.GreaterOrEqual(t, planAt, 0)
				require.Greater(t, targetAt, planAt)
				require.Greater(t, overwriteAt, targetAt)
				require.Greater(t, promptAt, overwriteAt, "the choice follows the plan and overwrite disclosure")
				require.Empty(t, stderr)
				b8CLIAssertReplan(t, f, mode)
				wantCalls := []string{"POST /api/v1/packages/import", "POST /api/v1/packages/import/" + fixtureStagingID + "/preview"}
				if tc.apply {
					require.Equal(t, 0, exitCodeOf(t, err))
					require.Len(t, f.applies, 1)
					require.JSONEq(t, fmt.Sprintf(`{"mode":%q,"decisions":[],"plan_digest":%q}`, mode, b8CLIPlanDigest), string(f.last(f.applies).body))
					wantCalls = append(wantCalls, "POST /api/v1/packages/import/"+fixtureStagingID+"/apply")
				} else {
					require.Equal(t, 1, exitCodeOf(t, err))
					require.Contains(t, stdout, "Import cancelled.\n")
					require.Empty(t, f.applies, "decline and EOF never apply")
				}
				b8CLIAssertCalls(t, f, wantCalls...)
			})
		}
	}
}

func TestB8CLI_NonterminalAffirmativeFileStopsBeforeApply(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f, file := b8CLIFixture(t, mode)
			stdinPath := filepath.Join(t.TempDir(), "stdin-affirmative.txt")
			require.NoError(t, os.WriteFile(stdinPath, []byte("y\n"), 0o600))
			stdin, err := os.Open(stdinPath)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stdin.Close()) })
			info, err := stdin.Stat()
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular(), "control: an actual regular file, not a terminal or strings.Reader")
			cmd := importCmd(f, Options{Token: "tok"})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetIn(stdin)
			cmd.SetArgs([]string{"import", file, "--mode", mode})
			ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
			defer cancel()
			runErr := cmd.ExecuteContext(ctx)
			require.Equal(t, 1, exitCodeOf(t, runErr), "even an affirmative file must not import")
			require.Equal(t, "No terminal to confirm on; pass --yes to import without the prompt.\n", stderr.String())
			require.Contains(t, stdout.String(), "Plan (mode "+mode+"):\n")
			require.Contains(t, stdout.String(), "Import cancelled.\n")
			require.NotContains(t, stdout.String(), "[y/N]")
			b8CLIAssertReplan(t, f, mode) // CA160: replan is permitted before the stop
			require.Empty(t, f.applies)
			b8CLIAssertCalls(t, f, "POST /api/v1/packages/import", "POST /api/v1/packages/import/"+fixtureStagingID+"/preview")
		})
	}
}

func TestB8CLI_TargetChoicesStopEvenWithYes(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, yes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/yes_%t", mode, yes), func(t *testing.T) {
				f, file := b8CLIFixture(t, mode)
				p := b8CLIPlan(t, mode)
				require.NoError(t, json.Unmarshal([]byte(`[{"id":"candidate-a","name":"Writer A"},{"id":"candidate-b","name":"Writer B"}]`), &(*p.Items)[0].TargetChoices))
				f.scriptReplan(applyReply{status: http.StatusOK, body: string(mustJSON(t, p))})
				args := []string{"import", file, "--mode", mode}
				if yes {
					args = append(args, "--yes")
				}
				stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "y\n", args...)
				require.Equal(t, 1, exitCodeOf(t, err))
				require.Contains(t, stdout, "Plan (mode "+mode+"):\n")
				require.Contains(t, stderr, "code target_ambiguous")
				require.Contains(t, stderr, `needs a choice: agent "Writer": "Writer A" (candidate-a), "Writer B" (candidate-b)`)
				require.Contains(t, stderr, "Nothing was imported. Choose the targets for these items on the Import page, or import with --mode new.")
				require.NotContains(t, stdout, "[y/N]")
				b8CLIAssertReplan(t, f, mode)
				require.Empty(t, f.applies, "an affirmative answer or --yes cannot choose an ambiguous target")
				b8CLIAssertCalls(t, f, "POST /api/v1/packages/import", "POST /api/v1/packages/import/"+fixtureStagingID+"/preview")
			})
		}
	}
}

func b8CLICodedReply(t *testing.T, status int, code, message string, details map[string]any) applyReply {
	t.Helper()
	er := gen.ErrorResponse{Code: &code, Error: message}
	if details != nil {
		er.Details = &details
	}
	return applyReply{status: status, body: string(mustJSON(t, er))}
}

func TestB8CLI_AmbiguousReplanRefusalListsRefWithoutApply(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f, file := b8CLIFixture(t, mode)
			ref := "agent:" + fixtureAgentID
			f.scriptReplan(b8CLICodedReply(t, http.StatusUnprocessableEntity, "target_ambiguous", "choose one Writer",
				map[string]any{"ref": ref, "reason": "no_pick"}))
			stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "",
				"import", file, "--mode", mode, "--yes")
			require.Equal(t, 1, exitCodeOf(t, err))
			require.Contains(t, stderr, "error: choose one Writer (code target_ambiguous)")
			require.Contains(t, stderr, "needs a choice: "+ref)
			require.Contains(t, stderr, "Nothing was imported. Choose the targets for these items on the Import page, or import with --mode new.")
			require.NotContains(t, stdout, "[y/N]")
			b8CLIAssertReplan(t, f, mode)
			require.Empty(t, f.applies)
			b8CLIAssertCalls(t, f, "POST /api/v1/packages/import", "POST /api/v1/packages/import/"+fixtureStagingID+"/preview")
		})
	}
}

func TestB8CLI_IncompleteReplanStopsBeforeApply(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, defect := range []string{"missing_items", "missing_digest", "empty_digest"} {
			t.Run(mode+"/"+defect, func(t *testing.T) {
				f, file := b8CLIFixture(t, mode)
				p := b8CLIPlan(t, mode)
				message := "the gateway's " + mode + " plan has no plan_digest; nothing was imported"
				switch defect {
				case "missing_items":
					p.Items = nil
					message = "the gateway's " + mode + " plan lists no items; nothing was imported"
				case "missing_digest":
					p.PlanDigest = nil
				case "empty_digest":
					p.PlanDigest = b8CLIValue("")
				}
				f.scriptReplan(applyReply{status: http.StatusOK, body: string(mustJSON(t, p))})
				stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "y\n",
					"import", file, "--mode", mode, "--yes")
				require.Equal(t, 1, exitCodeOf(t, err))
				require.Equal(t, "error: "+message+"\n", stderr)
				require.NotContains(t, stdout, "[y/N]")
				b8CLIAssertReplan(t, f, mode)
				require.Empty(t, f.applies)
				b8CLIAssertCalls(t, f, "POST /api/v1/packages/import", "POST /api/v1/packages/import/"+fixtureStagingID+"/preview")
			})
		}
	}
}

func TestB8CLI_ReplanAndApplyRefusalsKeepCodeAndNeverRetry(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, phase := range []string{"replan", "apply"} {
			for _, tc := range []struct {
				code   string
				status int
				again  bool
			}{
				{"plan_stale", http.StatusConflict, true},
				{"plan_digest_mismatch", http.StatusConflict, true},
				{"plan_digest_required", http.StatusBadRequest, true},
				{"target_not_allowed", http.StatusUnprocessableEntity, false},
			} {
				t.Run(mode+"/"+phase+"/"+tc.code, func(t *testing.T) {
					f, file := b8CLIFixture(t, mode)
					message := "server refusal at " + phase + ": " + tc.code
					reply := b8CLICodedReply(t, tc.status, tc.code, message, nil)
					if phase == "replan" {
						f.scriptReplan(reply)
					} else {
						f.scriptApply([]applyReply{reply}, false)
					}
					_, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "",
						"import", file, "--mode", mode, "--yes")
					require.Equal(t, 1, exitCodeOf(t, err))
					wantError := fmt.Sprintf("error: %s (code %s)\n", message, tc.code)
					if tc.again {
						wantError += "Run the import again to get a new plan.\n"
					}
					require.Equal(t, wantError, stderr, "the original code/message survive; plan refusal guidance is exact")
					b8CLIAssertReplan(t, f, mode)
					wantCalls := []string{"POST /api/v1/packages/import", "POST /api/v1/packages/import/" + fixtureStagingID + "/preview"}
					if phase == "apply" {
						require.Len(t, f.applies, 1)
						require.JSONEq(t, fmt.Sprintf(`{"mode":%q,"decisions":[],"plan_digest":%q}`, mode, b8CLIPlanDigest), string(f.last(f.applies).body))
						wantCalls = append(wantCalls, "POST /api/v1/packages/import/"+fixtureStagingID+"/apply")
					} else {
						require.Empty(t, f.applies)
					}
					b8CLIAssertCalls(t, f, wantCalls...)
				})
			}
		}
	}
}

// Harness control, not a product PASS: prove a replan cannot consume an Apply
// reply, and an unexpected reauth call cannot escape the request inventory.
func TestB8CLI_FakeSeparatesReplanApplyAndUnexpectedCalls(t *testing.T) {
	f := newFakeGateway(t).
		scriptReplan(b8CLICodedReply(t, http.StatusConflict, "plan_stale", "replan-only", nil)).
		scriptApply([]applyReply{b8CLICodedReply(t, http.StatusBadRequest, "plan_digest_required", "apply-only", nil)}, false)
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/api/v1/packages/import/" + fixtureStagingID + "/preview", `{"mode":"replace","decisions":[]}`, http.StatusConflict},
		{"/api/v1/packages/import/" + fixtureStagingID + "/apply", `{"mode":"replace"}`, http.StatusBadRequest},
		{"/api/v1/auth/reauth", `{}`, http.StatusInternalServerError},
	} {
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		require.Equal(t, tc.status, w.Code, "instrument path %s", tc.path)
	}
	require.Len(t, f.replans, 1)
	require.Len(t, f.applies, 1)
	require.Len(t, f.unexpected, 1)
	require.Equal(t, "/api/v1/auth/reauth", f.last(f.unexpected).path)
	require.JSONEq(t, `{"mode":"replace","decisions":[]}`, string(f.last(f.replans).body))
	require.JSONEq(t, `{"mode":"replace"}`, string(f.last(f.applies).body))
	calls := f.requests()
	require.Len(t, calls, 3)
	require.Equal(t, []string{f.last(f.replans).path, f.last(f.applies).path, f.last(f.unexpected).path},
		[]string{calls[0].path, calls[1].path, calls[2].path})
}
