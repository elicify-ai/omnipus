package officepreview

// slow.go — the TEST-ONLY bounded-slow converter for the office-PDF route's
// gate-fix round (epic #2034; spec docs/internal/specs/
// office-library-pdf-route-spec.md; the same PM ruling as stall.go: a
// test-only fixture, no production change just to make a test possible).
//
// Two jobs the existing fixtures cannot do:
//
//   - Delivery rows (gate fix, silent-failure finding 1): the conversion must
//     STALL past a shortened server WriteTimeout and THEN SUCCEED, so the row
//     can assert the response (200 + %PDF-) is actually delivered. stall.go's
//     script sleeps until its process group is killed, so it can never
//     succeed after stalling.
//   - The zero-start detector rows (test-analysis finding 2): the converter
//     must hold its scratch call folder for the FULL stall on ANY input, so an
//     attempt can never hide between two polls of the watcher. stall.go's
//     script stalls only on its marker; the malformed inputs (renamed text,
//     encrypted OLE, empty) must never carry it. An EMPTY marker here means
//     "stall on every input".
//
// The success arm emits the same minimal fake PDF stall.go does, so the
// acceptance rule (programs.go readConvertedPDF: regular, non-empty, %PDF-
// prefix) accepts it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// slowOfficeProgram is the converter the fixture registers: pure POSIX sh plus
// grep and sleep, the same spirit as the stall fixture's script — no Omnipus
// code, no network, no shipped-install modification. An empty marker stalls
// unconditionally.
func slowOfficeProgram(marker string, stall time.Duration) []byte {
	seconds := int(stall.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	script := fmt.Sprintf(`#!/bin/sh
# Test-only slow converter (tests/officepreview/slow.go) — never shipped.
# Empty marker: stall on EVERY input (the zero-start detector rows — an
# attempt must hold its call folder for the full stall, never hide between
# two polls). Otherwise: stall only on the marker input.
if [ -z %q ] || grep -q %q in/document.docx 2>/dev/null; then
  sleep %d
fi
printf '%%s\n' '%%PDF-1.4' 'test-only slow fixture' > out/document.pdf
`, marker, marker, seconds)
	return []byte(script)
}

// SlowOffice stages the TrustedOffice recipe with the slow converter: the
// executable is fingerprinted into an operator-registered manifest inside
// root, and the positive control proves the fixture genuinely resolves
// "ready" — the conversion step is really reached, never short-circuited.
// Returns the unhashed resource path, as TrustedOffice and StallOffice do.
// The `root` folder must be a fresh per-test folder (OwnRoot's style);
// everything in it is removed at cleanup. An empty marker stalls on every
// input; otherwise only inputs carrying the marker stall.
func SlowOffice(t *testing.T, home, root, marker string, stall time.Duration) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0700))
	resolvedRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	program := slowOfficeProgram(marker, stall)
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
	require.Nil(t, problem, "positive control: the slow fixture must pass actual component fingerprint verification")
	require.Equal(t, resolvedRoot, resolved.Root)
	return dependency
}
