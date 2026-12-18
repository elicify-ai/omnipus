package documentruntime

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// RULING-arch-h1.md decision 1/tests, amended by founder Q28 A (2026-12-06
// 10:28Z). Keep this independent oracle in one constant, never from ProbeArgv.
const p8H1ExpectedProbeCommand = "python -P -s -m omnipus_document_probe --format all"

func TestP8ProbeArgvHasNoProtectedPathAndDisablesShadowing(t *testing.T) {
	layout, err := ResolveLayout(t.TempDir(), ManifestRevision, "mia")
	if err != nil {
		t.Fatal(err)
	}
	argv := ProbeArgv(layout)
	t.Run("exact-published-command", func(t *testing.T) {
		want := strings.Fields(p8H1ExpectedProbeCommand)
		if !slices.Equal(want, argv) {
			t.Errorf("Q28 A published argv: want %q, got %q", want, argv)
		}
	})
	t.Run("no-protected-path-operands", func(t *testing.T) {
		for i, arg := range argv {
			if filepath.IsAbs(arg) {
				t.Errorf("H1: argv[%d]=%q is an absolute path; the published probe must not expose a protected manifest operand", i, arg)
			}
			if strings.Contains(arg, layout.Prefix) {
				t.Errorf("H1: argv[%d]=%q contains layout.Prefix=%q", i, arg, layout.Prefix)
			}
			if arg == "--manifest" {
				t.Errorf("H1: argv must not accept an agent-selected manifest: %q", argv)
			}
		}
	})
	t.Run("isolation-flags-before-module", func(t *testing.T) {
		module := slices.Index(argv, "-m")
		if module < 0 {
			t.Fatalf("Q28 A requires module execution: %q", argv)
		}
		for _, flag := range []string{"-P", "-s"} {
			position := slices.Index(argv, flag)
			if position < 0 || position >= module {
				t.Errorf("Q28 A requires %s before -m; flag index=%d, module index=%d, argv=%q", flag, position, module, argv)
			}
		}
	})
}
