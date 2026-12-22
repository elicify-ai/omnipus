package officepreview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/tests/officepreview/ownfolderlock"
	"github.com/stretchr/testify/require"
)

// OwnRoot returns a fresh folder strictly inside Omnipus's Linux own folder
// for the running test executable (component.OwnFolder of the resolved test
// binary, simulated GOOS "linux"), so a registered fixture passes the §3.9
// own-folder rule on hosted Linux (spec "Existing tests affected"). On every
// other system the rule does not apply and a plain per-test temp folder is
// returned. The folder is removed at cleanup; distinct calls get distinct
// folders, so sibling-name rows create their siblings inside one OwnRoot.
func OwnRoot(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(self)
	require.NoError(t, err)
	own := component.OwnFolder(resolved, "linux")
	if own == "" {
		return t.TempDir()
	}
	ownfolderlock.LockOwnFolder(t)
	// The own folder of a test binary does not exist yet — the packaged
	// layout below share/omnipus ships with the product, not with a test
	// run. Create it (inside the test's own build/scratch tree, including
	// AtPackagedExecutable's isolated <iso>/Application/Contents tree, whose
	// own share/omnipus is exactly this calculation), then make per-call
	// folders inside it.
	require.NoError(t, os.MkdirAll(own, 0700))
	root, err := os.MkdirTemp(own, "trusted-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

// WriterRoots invokes the REAL enumeration on both commissioned versions:
// 3ecdd3a3e has (home,cfg), 264bd7bc7 adds the grants argument. The type
// switch is solely a signature bridge for identical red/green assertions.
// It does not calculate, filter, or supply the implementation's answer.
func WriterRoots(home string, cfg *config.Config) []component.WriteRoot {
	switch fn := any(preview.ConfiguredWriteRoots).(type) {
	case func(string, *config.Config) []component.WriteRoot:
		return fn(home, cfg)
	case func(string, *config.Config, []fspolicy.PathGrant) []component.WriteRoot:
		return fn(home, cfg, nil)
	default:
		panic("officepreview: unsupported ConfiguredWriteRoots signature")
	}
}

// TrustedRenderer registers a process-edge renderer fixture, NOT a real PDF
// renderer, as an operator-registered component under root, and returns the
// path of a harmless resource next to it that is deliberately not fingerprinted
// (AD-4 protects the renderer's libraries through global writer exclusion).
// The positive control resolves the component first, so a refusal later is the
// writer rule and not a broken fixture. root must lie in the own folder
// (OwnRoot) on Linux.
func TrustedRenderer(t *testing.T, home, root string) string {
	t.Helper()
	RegisteredRendererFixture(t, home, root, true)
	dependency := filepath.Join(root, "unhashed-resource.txt")
	require.NoError(t, os.WriteFile(dependency, []byte("original resource"), 0600))
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	resolved, problem := resolver.Resolve(component.KindPDFRenderer)
	require.Nil(t, problem, "positive control: fixture must pass actual component fingerprint verification")
	realRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	require.Equal(t, realRoot, resolved.Root)
	return dependency
}

// RequireWriterRefusal checks the public per-call path, not just a root-list
// string. The renderer fixture is never a runnable program, so a start that
// wrongly happened would fail loudly; the refusal itself is what is asserted:
// the component reports the writer-exclusion reason for every caller, and a
// PDF preview carries no renderer pictures. No shipped installation is modified.
func RequireWriterRefusal(t *testing.T, svc *preview.Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status := svc.ComponentStatus().Renderer
	require.NotEqual(t, "ready", status, "global status must disable it for every caller")
	require.Contains(t, strings.ToLower(status), "agent can write", "must refuse for writer exclusion, not an unrelated damage: %s", status)
	adm, err := svc.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()
	res, err := svc.Preview(ctx, adm, preview.Request{Name: "harmless.pdf", Ext: ".pdf", Data: PDF(1), Default: true, First: 1, Last: 1})
	if err != nil {
		require.Contains(t, strings.ToLower(err.Error()), "agent can write", "must refuse for writer exclusion, not an unrelated spawn/input error: %v", err)
		return
	}
	require.Empty(t, res.Pages, "AD-4: an agent-writable renderer component must not produce pictures")
	// No error and no pages is also what any unrelated renderer failure looks
	// like, so refusal is only proven when the reason is the writer exclusion.
	require.Equal(t, "renderer_damaged", res.RenderReason, "no pages without an error must be the renderer refusal, not another failure")
	require.Contains(t, strings.ToLower(res.RenderDetail), "agent can write", "refusal must name the writer exclusion: %q", res.RenderDetail)
}
