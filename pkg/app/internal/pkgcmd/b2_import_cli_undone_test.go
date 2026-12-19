//go:build goolm && stdjson

// The CLI half of B2A-21/B2A-19 (epic #1094, slice B2; report-backend item o):
// an apply that fails and is undone names, on stderr, each agent the undo
// removed after it had been added, with the cascade's own counts, and ends in
// one of the undone outcome lines. Oracle: docs/using-omnipus-cli.md, "A
// package of several agents" (the exact example line and the three outcome
// forms) and the spec addition B2A-21 ("the undone forms and the CLI name each
// agent removed with its work and the cascade's counts") and B2A-19 (the
// incomplete form names details.staging_id and details.leftovers). Every
// expected string below is quoted from those rows, never read off the
// command's output. The gateway is the package's httptest fake
// (fixtures_test.go::fakeGateway); the apply answers are scripted.

package pkgcmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b2RemovedLine is the per-agent removed line for the given counts, built the
// docs' example spells it ("A package of several agents"): singular for 1,
// plural otherwise, for every one of the five counters.
func b2RemovedLine(name, id string, chats, shared, tasks, workspaces, lines int) string {
	return fmt.Sprintf("Removed %q (%s) with its work: %s deleted, %s kept because shared, %s unassigned, %s updated, %s removed.",
		name, id, b2CountOf(chats, "chat"), b2CountOf(shared, "chat"), b2CountOf(tasks, "task"),
		b2CountOf(workspaces, "workspace"), b2CountOf(lines, "delegation line"))
}

// b2CountOf renders "1 chat" / "0 chats" / "2 chats" — the docs' plural rule.
func b2CountOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// b2UndoneApplyBody is a 500 answer of the given code with the given details.
func b2UndoneApplyBody(t *testing.T, code string, details map[string]any) string {
	t.Helper()
	return string(mustJSON(t, map[string]any{"code": code, "error": "the gateway stopped the import: publication of agent 3 failed", "details": details}))
}

// b2RemovedRow is one removed_with_work row on the wire (B2A-21: the name,
// the new ID and the five cascade counters).
func b2RemovedRow(name, id string, chats, shared, tasks, workspaces, lines int) map[string]any {
	return map[string]any{
		"name": name, "new_id": id,
		"sessions_deleted": chats, "sessions_kept_shared": shared, "tasks_unassigned": tasks,
		"workspaces_updated": workspaces, "delegation_lines_removed": lines,
	}
}

// TestB2CLIUndoneOutput covers the CLI's undone output: an apply answered
// 500 import_rolled_back prints one line per removed agent with its cascade
// counts and the "was undone" outcome line; a rollback with nothing removed
// says nothing was imported; import_rollback_incomplete names the staging and
// what is left (or, for an agent that was never visible, says so).
//
// Count boundaries in the two rows: 1 (singular) and 0/2/3 (plural) for every
// counter, so a swapped or mis-pluralised counter dies. Every run reaches
// exactly one apply request, so an absent line is the command's wording and
// not a run that stopped early.
func TestB2CLIUndoneOutput(t *testing.T) {
	dir := t.TempDir()
	const (
		idA = "99999999-8888-7777-6666-000000000001"
		idB = "99999999-8888-7777-6666-000000000002"
		// A staging ID the 500 details name: different from the preview's, so
		// the line provably quotes the answer's details.staging_id (B2A-19).
		answerStaging = "staging-from-the-500-details"
	)
	reason := "the gateway stopped the import: publication of agent 3 failed"

	t.Run("undone_names_each_removed_agent_with_its_work", func(t *testing.T) {
		f := newFakeGateway(t).
			withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
			servePreview(b2PreviewBody(t, 2)).
			scriptApply([]applyReply{{status: http.StatusInternalServerError, body: b2UndoneApplyBody(t, "import_rolled_back", map[string]any{
				"staging_id": fixtureStagingID,
				"removed_with_work": []any{
					b2RemovedRow("Writer", idA, 1, 0, 2, 1, 1), // the docs' example counts
					b2RemovedRow("Editor", idB, 2, 3, 0, 2, 0), // the plural and zero forms
				},
			})}}, false)
		file := defaultImportSetup(t, dir)
		run := b2RunImport(t, f, "", "import", file, "--workspace", "Research", "--yes")

		require.Equal(t, 1, f.counts().applies, "the run reached the one apply request")
		require.Equal(t, 1, exitCodeOf(t, run.err), "an undone import is a failed command")
		// One line per removed agent, with the cascade's counts (B2A-21), on
		// stderr, before the outcome line.
		wantA := b2RemovedLine("Writer", idA, 1, 0, 2, 1, 1)
		wantB := b2RemovedLine("Editor", idB, 2, 3, 0, 2, 0)
		assert.Contains(t, run.stderr, wantA, "the first agent's removed line, the docs' example counts")
		assert.Contains(t, run.stderr, wantB, "the second agent's removed line, plural and zero forms")
		assert.Contains(t, run.stderr, "Import failed and was undone; no agent from the package is left: "+reason+".",
			"the undone outcome line names the gateway's reason")
		assert.Greater(t, strings.Index(run.stderr, wantA), -1, "sanity: the first removed line is present")
		assert.Less(t, strings.Index(run.stderr, wantA), strings.Index(run.stderr, "Import failed and was undone"),
			"each removed line comes before the failure line (the docs: \"prints a line before the failure line\")")
		assert.NotContains(t, run.stderr, "could not be fully undone", "a complete undo does not use the incomplete wording")
		assert.NotContains(t, run.stderr, "Import failed; nothing was imported", "agents were removed, so the nothing-imported line is wrong here")
	})

	t.Run("undone_with_nothing_removed_says_nothing_was_imported", func(t *testing.T) {
		f := newFakeGateway(t).
			withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
			servePreview(b2PreviewBody(t, 2)).
			scriptApply([]applyReply{{status: http.StatusInternalServerError, body: b2UndoneApplyBody(t, "import_rolled_back", map[string]any{
				"staging_id": fixtureStagingID, // no removed_with_work: the failure left nothing to remove
			})}}, false)
		file := defaultImportSetup(t, dir)
		run := b2RunImport(t, f, "", "import", file, "--workspace", "Research", "--yes")

		require.Equal(t, 1, f.counts().applies, "the run reached the one apply request")
		require.Equal(t, 1, exitCodeOf(t, run.err), "an undone import is a failed command")
		assert.NotContains(t, run.stderr, "with its work", "no agent was ever visible: no removed line")
		assert.Contains(t, run.stderr, "Import failed; nothing was imported: "+reason+".",
			"the nothing-imported outcome line names the gateway's reason")
	})

	t.Run("incomplete_names_staging_and_what_is_left", func(t *testing.T) {
		f := newFakeGateway(t).
			withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
			servePreview(b2PreviewBody(t, 2)).
			scriptApply([]applyReply{{status: http.StatusInternalServerError, body: b2UndoneApplyBody(t, "import_rollback_incomplete", map[string]any{
				"staging_id":        answerStaging,
				"removed_with_work": []any{b2RemovedRow("Writer", idA, 1, 0, 2, 1, 1)},
				"leftovers":         []any{idB},
			})}}, false)
		file := defaultImportSetup(t, dir)
		run := b2RunImport(t, f, "", "import", file, "--workspace", "Research", "--yes")

		require.Equal(t, 1, f.counts().applies, "the run reached the one apply request")
		require.Equal(t, 1, exitCodeOf(t, run.err), "an incomplete undo is a failed command")
		assert.Contains(t, run.stderr, b2RemovedLine("Writer", idA, 1, 0, 2, 1, 1),
			"the agent the undo did remove is still named with its counts")
		assert.Contains(t, run.stderr, "Import failed and could not be fully undone (staging "+answerStaging+"; left: "+idB+"). "+
			"Restart the gateway to finish the clean-up; see 'Recover from a failed import' in the CLI guide.",
			"the incomplete outcome line names the answer's staging and the leftover agent")
	})

	t.Run("incomplete_with_an_agent_that_was_never_visible_says_so", func(t *testing.T) {
		f := newFakeGateway(t).
			withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
			servePreview(b2PreviewBody(t, 2)).
			scriptApply([]applyReply{{status: http.StatusInternalServerError, body: b2UndoneApplyBody(t, "import_rollback_incomplete", map[string]any{
				"staging_id": answerStaging,
				"agent_id":   idA, // a pending agent the clean-up could not discard
			})}}, false)
		file := defaultImportSetup(t, dir)
		run := b2RunImport(t, f, "", "import", file, "--workspace", "Research", "--yes")

		require.Equal(t, 1, f.counts().applies, "the run reached the one apply request")
		require.Equal(t, 1, exitCodeOf(t, run.err), "an incomplete undo is a failed command")
		assert.NotContains(t, run.stderr, "with its work", "a never-visible agent is not a removed_with_work row")
		assert.Contains(t, run.stderr, "Import failed and could not be fully undone. The agent was never visible. "+
			"Agent "+idA+", staging "+answerStaging+". Restart the gateway to finish the clean-up; "+
			"see 'Recover from a failed import' in the CLI guide.",
			"the never-visible outcome line names the agent and the staging")
	})
}
