//go:build goolm && stdjson

package pkgcmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-6, row 14: a successful omnipus export writes the bundle and reports
// the memory exclusion on exactly one line. The spec fixes meaning, not wording.
func TestExportMemoryCLI_ReportsMemoryOmittedOnOneLine(t *testing.T) {
	bundle := buildPackage(t, pkgFixture{})
	gateway := newFakeGateway(t).withRoster(rosterWriter()...).serveExportPackage(bundle)
	out := filepath.Join(t.TempDir(), "writer.omnpkg")
	stdout, stderr, err := runCommand(t, exportCmd(gateway, Options{Token: "fixture-token"}), "",
		"export", "--agent", "Writer", "-o", out)
	require.Equal(t, 0, exitCodeOf(t, err), "the real CLI command must complete its export")
	require.Equal(t, 1, gateway.counts().exports, "one request reached the HTTP edge")
	written, readErr := os.ReadFile(out)
	require.NoError(t, readErr)
	require.Equal(t, bundle, written, "the output file must be the gateway's archive, not just a printed success")

	exclusion := regexp.MustCompile(`(?i)\bno (?:agent )?memory\b|\bmemory\b.*\b(not included|isn't included|not exported|isn't exported|excluded|omitted|left out|does not travel|doesn't travel|not in (?:the |this )?(?:bundle|file|export))\b`)
	var lines []string
	for _, line := range strings.Split(stdout+"\n"+stderr, "\n") {
		if exclusion.MatchString(strings.ReplaceAll(line, "’", "'")) {
			lines = append(lines, line)
		}
	}
	require.Len(t, lines, 1, "exactly one CLI line must tell the user that memory is not included; stdout=%q stderr=%q", stdout, stderr)
}
