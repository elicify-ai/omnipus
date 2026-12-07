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

// RequireWriterRefusal checks the public per-call path, not just a root-list
// string. The harmless fixture returns 73 if wrongly executed; a converter
// error does NOT satisfy this assertion. No shipped installation is modified.
func RequireWriterRefusal(t *testing.T, svc *preview.Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	adm, err := svc.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()
	_, err = svc.Preview(ctx, adm, preview.Request{Name: "harmless.docx", Ext: ".docx", Data: []byte("authorized fixture input"), Default: true})
	require.Error(t, err, "AD-4: an agent-writable renderer component must not run")
	message := strings.ToLower(err.Error())
	require.True(t, strings.Contains(message, "agent can write") || strings.Contains(message, "unsafe location"), "must refuse for writer exclusion, not an unrelated spawn/input error: %s", message)
	require.NotEqual(t, "ready", svc.ComponentStatus().Renderer, "global status must disable it for every caller")
}
