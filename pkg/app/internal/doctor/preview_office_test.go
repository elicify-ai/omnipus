package doctor

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// Explicit oracle change, not adaptation to observed code.
// 2026-11-01 Part 3 made a missing component silent. Spec
// office-preview-agent-setup-spec.md section 4 item 3 (epic #2035) reverses
// that: doctor carries a not-installed notice for LibreOffice and for the
// PDF renderer. Damage and unsafe access stay warnings of their own.
func TestOfficePreview_DoctorMissingOptionalComponentsIsSilent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	for _, kind := range []component.Kind{component.KindOffice, component.KindPDFRenderer} {
		_, problem := resolver.Resolve(kind)
		require.NotNil(t, problem, "fixture must not accidentally see an installed component")
		require.Equal(t, component.StatusMissing, problem.Status)
	}
	warnings := checkConfig(&config.Config{})
	office := officeDoctorWarnings(warnings, "WARN-PREVIEW-002")
	require.Equal(t, []string{
		`Office preview is not installed. Re-run the Omnipus installer (without --without-office), or register LibreOffice with "omnipus office register <folder>". PDF preview works without it.`,
	}, office, "a missing LibreOffice is the spec item 3 notice, not silence")
	renderer := officeDoctorWarnings(warnings, "WARN-PREVIEW-001")
	require.Len(t, renderer, 1, "a missing PDF renderer is one not-installed notice")
	require.Contains(t, renderer[0], "not installed")
	require.Contains(t, renderer[0], "Re-run the Omnipus installer")
	require.Contains(t, renderer[0], "omnipus pdf-renderer register <folder>")
	// Round 3 (review F2, mirrored): the renderer notice opens with its own
	// component and carries the renderer's own installer flag, never the
	// Office one — the spec item-3 shape's per-component pieces.
	require.True(t, strings.HasPrefix(renderer[0], "PDF renderer is not installed"),
		"the renderer's not-installed notice must open with its own component, mirroring the Office notice's opening (spec §4 item 3, F2):\n%s", renderer[0])
	require.Contains(t, renderer[0], "(without --without-pdf-renderer)",
		"the renderer's installer advice must carry the renderer's own opt-out flag (spec §4 item 3 shape, F2):\n%s", renderer[0])
	require.NotContains(t, renderer[0], "--without-office",
		"the renderer's notice must not carry the Office flag — wrong-component advice leaves the renderer opt-out in place (F2)")
	// Round 4 (CHECK F1, mirrored): the renderer notice stays FR-002-clean —
	// appended setup advice must fail here too (the Office notice above is
	// exact-equality-guarded; the renderer's shape assertions are not).
	requireNoticePromisesNoSetup(t, renderer[0])
}

func TestOfficePreview_DoctorDamagedComponentsStillWarn(t *testing.T) {
	for _, tc := range []struct {
		kind component.Kind
		code string
		name string
	}{{component.KindPDFRenderer, "WARN-PREVIEW-001", "PDF renderer"}, {component.KindOffice, "WARN-PREVIEW-002", "LibreOffice"}} {
		t.Run(string(tc.kind), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			_, dependency := officeDoctorComponent(t, home, tc.kind)
			require.NoError(t, os.WriteFile(dependency, []byte("tampered bytes"), 0600))
			resolver, err := component.NewResolver(home)
			require.NoError(t, err)
			_, problem := resolver.Resolve(tc.kind)
			require.NotNil(t, problem)
			require.Equal(t, component.StatusDamaged, problem.Status, "instrument: actual fingerprint failure")
			warnings := checkConfig(&config.Config{})
			officeDoctorRequireProblem(t, warnings, tc.code, tc.name, "damaged")
			matched := officeDoctorWarnings(warnings, tc.code)
			require.Contains(t, strings.ToLower(matched[0]), "reinstall", "damage needs an actionable remedy")
		})
	}
}

func TestOfficePreview_DoctorAgentWritableComponentsStillWarn(t *testing.T) {
	for _, tc := range []struct {
		kind component.Kind
		code string
		name string
	}{{component.KindPDFRenderer, "WARN-PREVIEW-001", "PDF renderer"}, {component.KindOffice, "WARN-PREVIEW-002", "LibreOffice"}} {
		t.Run(string(tc.kind), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			root, _ := officeDoctorComponent(t, home, tc.kind)
			pattern := "^" + regexp.QuoteMeta(root+string(filepath.Separator))
			cfg := &config.Config{}
			cfg.Tools.AllowWritePaths = []string{pattern}
			work := t.TempDir()
			probe := filepath.Join(root, "actual-agent-write.txt")
			args := map[string]any{"path": probe, "content": "actual authority", "overwrite": true}
			denied := tools.NewWriteFileTool(work, true).Execute(context.Background(), args)
			require.True(t, denied.IsError, "control: unrelated workspace alone cannot write the component")
			allowed := tools.NewWriteFileTool(work, true, []*regexp.Regexp{regexp.MustCompile(pattern)}).Execute(context.Background(), args)
			require.False(t, allowed.IsError, "actual writer control: %s", allowed.ForLLM)
			got, err := os.ReadFile(probe)
			require.NoError(t, err)
			require.Equal(t, "actual authority", string(got))
			warnings := checkConfig(cfg)
			officeDoctorRequireProblem(t, warnings, tc.code, tc.name, "is in a folder an agent can write")
			matched := officeDoctorWarnings(warnings, tc.code)
			require.Contains(t, matched[0], "until that access is removed", "unsafe access needs an actionable remedy")
		})
	}
}
