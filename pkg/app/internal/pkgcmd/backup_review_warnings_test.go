//go:build goolm && stdjson

package pkgcmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-21: the merge plan is the one the operator acts on, even with --yes.
func TestImportMergePrintsPlanWarningsBeforeApply(t *testing.T) {
	const trust = "1 note is added to Mia's memory. Import only files you trust."
	const omission = "Memory of Jim is left out because Jim isn't on this install."
	for _, tc := range []struct {
		name string
		yes  bool
	}{
		{"interactive", false},
		{"yes", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, file := b8CLIFixture(t, "merge")
			p := b8CLIPlan(t, "merge")
			// These warnings arrive on the authoritative merge plan only, not upload or result.
			warnings := []map[string]string{
				{"code": "builtin_memory_added", "ref": "agent_memory:agent:mia", "message": trust},
				{"code": "builtin_memory_agent_missing", "ref": "agent_memory:agent:jim", "message": omission},
			}
			require.NoError(t, json.Unmarshal(mustJSON(t, warnings), &p.Warnings))
			f.scriptReplan(applyReply{status: http.StatusOK, body: string(mustJSON(t, p))})
			args := []string{"import", file, "--workspace", "Research", "--mode", "merge"}
			answer := "y\n"
			if tc.yes {
				args = append(args, "--yes")
				answer = ""
			}

			run := b2RunImport(t, f, answer, args...)
			require.Equal(t, 0, exitCodeOf(t, run.err), "stderr=%s", run.stderr)
			b8CLIAssertReplan(t, f, "merge")
			require.Len(t, f.applies, 1)
			require.JSONEq(t, fmt.Sprintf(`{"mode":"merge","decisions":[],"plan_digest":%q,"workspace_id":%q}`,
				b8CLIPlanDigest, fixtureResearchWorkspaceID), string(f.last(f.applies).body))
			require.Len(t, run.stdoutAtApply, 1)
			require.Len(t, run.stderrAtApply, 1)
			beforeApply := run.stdoutAtApply[0] + "\n" + run.stderrAtApply[0]
			if tc.yes {
				require.Zero(t, run.answerReads)
			} else {
				require.Positive(t, run.answerReads)
				beforeConfirm := run.stdoutAtAnswer + "\n" + run.stderrAtAnswer
				require.Contains(t, beforeConfirm, trust)
				require.Contains(t, beforeConfirm, omission)
			}
			require.Contains(t, beforeApply, trust)
			require.Contains(t, beforeApply, omission)
		})
	}
}
