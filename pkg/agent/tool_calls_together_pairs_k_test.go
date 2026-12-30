package agent

// B11 (#2486): knowledge_edit together cases.
//
// Spec tool table: knowledge_edit is K only for append_section and
// replace_body on different notes; O otherwise, keeping the existing
// note/version lock. The gate sits in the existing audit sink (called at the
// end of EditNote, after the note write and lock release), so two different
// notes must meet inside their real EditNote bodies.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// togetherGatedEditTool returns a real knowledge_edit tool whose audit sink
// holds any applied write to one of the gated paths, so the existing
// end-of-EditNote dependency is where the two bodies meet.
func togetherGatedEditTool(home string, gate *togetherGate, paths ...string) *knowledge.EditTool {
	wanted := make(map[string]bool, len(paths))
	for _, p := range paths {
		wanted[p] = true
	}
	audit := knowledge.AuthorAuditFunc(func(rec knowledge.AuthorAuditRecord) {
		if rec.Outcome != knowledge.AuthorOutcomeApplied {
			return
		}
		for _, p := range rec.Paths {
			if wanted[p] {
				togetherHoldInGate(gate, context.Background(), p)
			}
		}
	})
	return knowledge.NewEditTool(knowledge.AuthoringDeps{
		Home:  home,
		Audit: audit,
		Now:   time.Now,
	})
}

func togetherPairOverlapKnowledgeEditAppend(t *testing.T) {
	provider := testutil.NewScenario()
	al, home := togetherHomeLoop(t, provider)
	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb",
		knowledge.Marker{DisplayName: "TogetherKB"})
	require.NoError(t, err, "SETUP: create the test knowledge base")

	const (
		alphaPath = "notes/alpha-note-2486.md"
		betaPath  = "notes/beta-note-2486.md"
	)
	versionA := togetherSeedNote(t, col, alphaPath, "Alpha Note 2486", "# Alpha Note 2486\n\nalpha-start-2486\n")
	versionB := togetherSeedNote(t, col, betaPath, "Beta Note 2486", "# Beta Note 2486\n\nbeta-start-2486\n")

	gate := newTogetherGate(alphaPath, betaPath)
	t.Cleanup(gate.releaseAll)
	al.RegisterTool(togetherGatedEditTool(home, gate, alphaPath, betaPath))
	provider.WithToolCalls([]providers.ToolCall{
		autoToolCall("kedit-append-alpha", "knowledge_edit", fmt.Sprintf(
			`{"op":"append_section","collection":"TogetherKB","path":%q,"expect_version":%q,"heading":"Alpha Heading 2486","body":"alpha-appended-2486"}`,
			alphaPath, versionA)),
		autoToolCall("kedit-append-beta", "knowledge_edit", fmt.Sprintf(
			`{"op":"append_section","collection":"TogetherKB","path":%q,"expect_version":%q,"heading":"Beta Heading 2486","body":"beta-appended-2486"}`,
			betaPath, versionB)),
	}).WithText("done-kedit-append")
	allowToolsForAllAgents(t, al, "knowledge_edit")

	togetherRunGatedPair(t, al, provider, gate, []string{alphaPath, betaPath},
		"knowledge_edit append_section on different notes",
		"kedit-append-alpha", "kedit-append-beta",
		`APPEND_SECTION "Alpha Heading 2486" (appended)`,
		`APPEND_SECTION "Beta Heading 2486" (appended)`)

	alpha, err := os.ReadFile(filepath.Join(col.Root(), "notes", "alpha-note-2486.md"))
	require.NoError(t, err, "read the alpha note")
	beta, err := os.ReadFile(filepath.Join(col.Root(), "notes", "beta-note-2486.md"))
	require.NoError(t, err, "read the beta note")
	if !strings.Contains(string(alpha), "alpha-appended-2486") ||
		!strings.Contains(string(alpha), "Alpha Heading 2486") ||
		strings.Contains(string(alpha), "beta-appended-2486") ||
		strings.Contains(string(alpha), "Beta Heading 2486") {
		t.Fatalf("alpha note must get its own appended section only; disk: %q", string(alpha))
	}
	if !strings.Contains(string(beta), "beta-appended-2486") ||
		!strings.Contains(string(beta), "Beta Heading 2486") ||
		strings.Contains(string(beta), "alpha-appended-2486") ||
		strings.Contains(string(beta), "Alpha Heading 2486") {
		t.Fatalf("beta note must get its own appended section only; disk: %q", string(beta))
	}
}

func togetherPairOverlapKnowledgeEditReplace(t *testing.T) {
	provider := testutil.NewScenario()
	al, home := togetherHomeLoop(t, provider)
	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb",
		knowledge.Marker{DisplayName: "TogetherKB"})
	require.NoError(t, err, "SETUP: create the test knowledge base")

	const (
		alphaPath = "notes/alpha-note-2486.md"
		betaPath  = "notes/beta-note-2486.md"
	)
	versionA := togetherSeedNote(t, col, alphaPath, "Alpha Note 2486", "# Alpha Note 2486\n\nalpha-old-2486\n")
	versionB := togetherSeedNote(t, col, betaPath, "Beta Note 2486", "# Beta Note 2486\n\nbeta-old-2486\n")

	gate := newTogetherGate(alphaPath, betaPath)
	t.Cleanup(gate.releaseAll)
	al.RegisterTool(togetherGatedEditTool(home, gate, alphaPath, betaPath))
	provider.WithToolCalls([]providers.ToolCall{
		autoToolCall("kedit-replace-alpha", "knowledge_edit", fmt.Sprintf(
			`{"op":"replace_body","collection":"TogetherKB","path":%q,"expect_version":%q,"anchor":"alpha-old-2486","body":"alpha-new-2486"}`,
			alphaPath, versionA)),
		autoToolCall("kedit-replace-beta", "knowledge_edit", fmt.Sprintf(
			`{"op":"replace_body","collection":"TogetherKB","path":%q,"expect_version":%q,"anchor":"beta-old-2486","body":"beta-new-2486"}`,
			betaPath, versionB)),
	}).WithText("done-kedit-replace")
	allowToolsForAllAgents(t, al, "knowledge_edit")

	togetherRunGatedPair(t, al, provider, gate, []string{alphaPath, betaPath},
		"knowledge_edit replace_body on different notes",
		"kedit-replace-alpha", "kedit-replace-beta",
		"notes/alpha-note-2486.md — version",
		"notes/beta-note-2486.md — version")

	gotA := toolResultText(t, provider, "kedit-replace-alpha")
	gotB := toolResultText(t, provider, "kedit-replace-beta")
	if !strings.Contains(gotA, "REPLACE_BODY (changed)") {
		t.Fatalf("alpha replace must report a change; got: %s", gotA)
	}
	if !strings.Contains(gotB, "REPLACE_BODY (changed)") {
		t.Fatalf("beta replace must report a change; got: %s", gotB)
	}

	alpha, err := os.ReadFile(filepath.Join(col.Root(), "notes", "alpha-note-2486.md"))
	require.NoError(t, err, "read the alpha note")
	beta, err := os.ReadFile(filepath.Join(col.Root(), "notes", "beta-note-2486.md"))
	require.NoError(t, err, "read the beta note")
	if !strings.Contains(string(alpha), "alpha-new-2486") || strings.Contains(string(alpha), "alpha-old-2486") ||
		strings.Contains(string(alpha), "beta-new-2486") || strings.Contains(string(alpha), "beta-old-2486") {
		t.Fatalf("alpha note must hold its own replaced text only; disk: %q", string(alpha))
	}
	if !strings.Contains(string(beta), "beta-new-2486") || strings.Contains(string(beta), "beta-old-2486") ||
		strings.Contains(string(beta), "alpha-new-2486") || strings.Contains(string(beta), "alpha-old-2486") {
		t.Fatalf("beta note must hold its own replaced text only; disk: %q", string(beta))
	}
}
