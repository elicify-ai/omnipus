package officepreview

// stall.go — the TEST-ONLY stall converter for the office-PDF route's 504
// rows (epic #2034 landing 1, fix round 2; spec docs/internal/specs/
// office-library-pdf-route-spec.md S-8/S-24, datasets D-11/D-24).
//
// Why this exists: the route's deadline is the fixed preview.CallTimeout
// (§4.4 forbids a new setting) and no real LibreOffice stall can be produced
// in bounded time on any runner, so the 504 row could only fatal BLOCKED
// (CHECK finding 2). The PM ruling for these rows: a TEST-ONLY stall fixture,
// no production change just to make a test possible. This file is the
// fixture: the same registered, fingerprinted, "ready"-resolving component
// recipe TrustedOffice stages, with a converter script that STALLS while the
// input document carries a marker and otherwise writes a minimal fake PDF,
// so a conversion after a released slot can succeed (S-24's "the slot is
// released afterwards — a following conversion succeeds").
//
// The stalled start is killed by the caller's own deadline, exactly as a real
// LibreOffice start would be (pkg/preview programs.go::startOnce kills the
// process group on ctx.Done and returns stopFailure(ctx)); the marker input
// and the short clock both come from the test, never from production code.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// OfficeStallMarker is the input marker the stall fixture's script greps for.
// The test plants it inside word/document.xml of a STORE-method (uncompressed)
// zip — officePdfData's deflated package would hide the bytes from grep.
const OfficeStallMarker = "omnipus-office-stall-marker"

// stallOfficeProgram is the converter the fixture registers. Pure POSIX sh
// plus grep and sleep, in the same spirit as TrustedOffice's exit-73 script:
// no Omnipus code, no network, no shipped-install modification. The stalled
// arm sleeps until the caller's deadline kills this process group; the
// success arm emits a readable-by-acceptance fake PDF immediately (programs.go
// readConvertedPDF: regular, non-empty, %PDF- prefix) so "a following
// conversion succeeds" is observable after a released slot.
func stallOfficeProgram(marker string) []byte {
	script := fmt.Sprintf(`#!/bin/sh
# Test-only stall converter (tests/officepreview/stall.go) — never shipped.
# Marker input: stall until the caller's deadline kills this process group.
# Otherwise: a minimal fake PDF, so a post-release conversion can succeed.
if grep -q %[1]q in/document.docx 2>/dev/null; then
  sleep 300
fi
printf '%%s\n' '%%PDF-1.4' 'test-only stall fixture' > out/document.pdf
`, marker)
	return []byte(script)
}

// StallOffice stages the TrustedOffice recipe with the stall converter: the
// executable is fingerprinted into an operator-registered manifest inside
// root, and the positive control proves the fixture genuinely resolves
// "ready" — the conversion step is really reached, never short-circuited.
// Returns the unhashed resource path, as TrustedOffice does. The `root`
// folder must be a fresh per-test folder (OwnRoot's style); everything in it
// is removed at cleanup.
func StallOffice(t *testing.T, home, root, marker string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0700))
	resolvedRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	program := stallOfficeProgram(marker)
	require.NoError(t, os.WriteFile(filepath.Join(root, "soffice"), program, 0700))
	digest := sha256.Sum256(program)
	hexDigest := hex.EncodeToString(digest[:])
	listDigest := sha256.Sum256([]byte("soffice " + hexDigest + "\n"))
	manifest := component.Manifest{
		Schema: 1, Component: component.KindOffice, Version: "26.8.1",
		Platform: runtime.GOOS + "-" + runtime.GOARCH, Executable: "soffice",
		Files: map[string]string{"soffice": hexDigest}, FileListSHA256: hex.EncodeToString(listDigest[:]),
		Trust: component.TrustOperatorRegistered, Root: resolvedRoot,
		RegisteredBy: "test-operator", RegisteredAt: "2026-10-31T00:00:00Z",
	}
	dir := component.RegisteredDir(home, component.KindOffice)
	require.NoError(t, os.MkdirAll(dir, 0700))
	data, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0600))
	dependency := filepath.Join(root, "unhashed-resource.txt")
	require.NoError(t, os.WriteFile(dependency, []byte("original resource"), 0600))
	resolver, err := component.NewResolver(home)
	require.NoError(t, err)
	resolved, problem := resolver.Resolve(component.KindOffice)
	require.Nil(t, problem, "positive control: the stall fixture must pass actual component fingerprint verification")
	require.Equal(t, resolvedRoot, resolved.Root)
	return dependency
}
