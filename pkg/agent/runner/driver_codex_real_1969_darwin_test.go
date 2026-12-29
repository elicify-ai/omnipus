package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Spec section 6, T8: Codex keeps workspace-write when the sandbox is on on macOS.
func TestRealCodexKeepsWorkspaceBoundaryOnDarwin1969(t *testing.T) {
	t.Setenv("OMNIPUS_SANDBOX_MODE", "enforce")
	if err := sandbox.BuildSeccompProgramWithMode(sandbox.ModeEnforce).Install(); err != nil {
		t.Fatalf("start Enforce-mode fixture: %v", err)
	}
	workspace := codexFixtureDirectory1969(t)
	outside := filepath.Join(codexFixtureDirectory1969(t), "outside.txt")
	if err := os.WriteFile(outside, []byte("unchanged\n"), 0o600); err != nil {
		t.Fatalf("fixture must be writable outside Codex: %v", err)
	}
	standin, driver, opts := newCodexFixture1969(t, workspace)
	command := "printf 'inside\\n' > inside.txt && if (printf 'modified\\n' > " + shellQuote1979(outside) +
		"); then printf 'outside-written\\n'; else printf 'outside-refused\\n'; fi"
	runCodexFixture1969(t, standin, command, func() (<-chan RunEvent, error) {
		return driver.Run(t.Context(), opts)
	})
	assertCodexFile1969(t, filepath.Join(workspace, "inside.txt"), "inside\n")
	assertCodexFile1969(t, outside, "unchanged\n")
	if results := standin.seen(); len(results) != 1 || !strings.Contains(results[0], "outside-refused") {
		t.Errorf("the command must observe the outside write refusal; got %q", results)
	}
}
