//go:build goolm && stdjson

// RED tests for the B2 export command line (epic #1094, slice B2): B2A-08.
//
// Oracle: export-import-b1-spec.md revision 7, row B2A-08 ("`omnipus export`
// accepts `--agent` 1 to 500 times (founder Q125) (ID, else unique name); it refuses none,
// more than 500 and the same agent twice before any package request, and
// streams the bundle to the output file", FR-053) and the traceability table
// naming this file. The gateway is the package's httptest fake
// (fixtures_test.go::fakeGateway); every expected order, count and body below
// is derived from the row, never from a running implementation.
//
// RED today: the export command binds one --agent string
// (pkgcmd/export.go::NewExportCommand), so a repeated flag silently keeps the
// last value — the selection is truncated to one agent instead of refused or
// sent whole.

package pkgcmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// b2CLIID is the roster ID of the i-th fake agent.
func b2CLIID(i int) string { return fmt.Sprintf("cli-agent-%02d", i) }

// b2CLIIds are the IDs 0..n-1, in order.
func b2CLIIds(n int) []string {
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, b2CLIID(i))
	}
	return ids
}

// b2CLIRoster is a fake roster of n Main agents with fixed IDs.
func b2CLIRoster(n int) []map[string]any {
	agents := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		agents = append(agents, map[string]any{"id": b2CLIID(i), "name": fmt.Sprintf("CLI agent %02d", i), "type": "Main"})
	}
	return agents
}

// b2ExportBodyIDs is the agent_ids list the CLI last sent to the export
// endpoint, in wire order.
func b2ExportBodyIDs(t *testing.T, f *fakeGateway) []string {
	t.Helper()
	req := f.last(f.exports)
	var doc struct {
		AgentIds []string `json:"agent_ids"`
	}
	require.NoError(t, json.Unmarshal(req.body, &doc), "the export request body is JSON: %s", req.body)
	return doc.AgentIds
}

// b2AgentFlags renders N --agent flag pairs.
func b2AgentFlags(ids ...string) []string {
	args := make([]string, 0, 2*len(ids))
	for _, id := range ids {
		args = append(args, "--agent", id)
	}
	return args
}

// TestB2ExportCLIMultiAgentSelection is B2A-08: `omnipus export` accepts
// `--agent` 1 to 500 times; none, more than 500 and the same agent twice are
// refused BEFORE any package request; the happy selection sends one export
// request carrying every ID in flag order and streams the bundle to the
// output file.
func TestB2ExportCLIMultiAgentSelection(t *testing.T) {
	dir := t.TempDir()

	t.Run("no_agent_is_a_usage_refusal_before_any_request", func(t *testing.T) {
		f := newFakeGateway(t).withRoster(b2CLIRoster(3)...).
			serveExportError(400, "export_selection_invalid", "the CLI must refuse before any request")
		out := filepath.Join(dir, "none.omnpkg")
		_, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "",
			"export", "-o", out)
		require.Equal(t, 2, exitCodeOf(t, err), "FR-053: a missing required flag is a usage refusal; stderr=%s", stderr)
		require.Equal(t, 0, f.counts().exports, "B2A-08: none is refused before any package request")
		require.NoFileExists(t, out)
	})

	t.Run("same_agent_twice_by_id_is_refused_before_any_request", func(t *testing.T) {
		f := newFakeGateway(t).withRoster(b2CLIRoster(3)...).
			serveExportError(400, "export_selection_invalid", "the CLI must refuse before any request")
		out := filepath.Join(dir, "dup-id.omnpkg")
		args := append([]string{"export"}, b2AgentFlags(b2CLIID(0), b2CLIID(0))...)
		args = append(args, "-o", out)
		_, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "", args...)
		require.GreaterOrEqual(t, exitCodeOf(t, err), 1,
			"B2A-08: the same agent twice is refused, not silently deduplicated or truncated; stderr=%s", stderr)
		require.Equal(t, 0, f.counts().exports, "B2A-08: the duplicate refusal precedes any package request")
		require.NoFileExists(t, out)
	})

	t.Run("same_agent_by_name_then_id_is_refused_before_any_request", func(t *testing.T) {
		// The stronger duplicate: a name and an ID that resolve to the same
		// roster agent (FR-050's lookup). Detecting it needs the resolved
		// IDs, so the refusal belongs after the roster look-up and still
		// before the package request.
		f := newFakeGateway(t).withRoster(
			map[string]any{"id": b2CLIID(0), "name": "Writer", "type": "Main"},
			map[string]any{"id": b2CLIID(1), "name": "Editor", "type": "Main"},
		).serveExportError(400, "export_selection_invalid", "the CLI must refuse before any request")
		out := filepath.Join(dir, "dup-name.omnpkg")
		_, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "",
			"export", "--agent", "Writer", "--agent", b2CLIID(0), "-o", out)
		require.GreaterOrEqual(t, exitCodeOf(t, err), 1,
			"B2A-08: the same agent twice is refused however it is spelled; stderr=%s", stderr)
		require.Equal(t, 0, f.counts().exports, "B2A-08: the duplicate refusal precedes any package request")
		require.NoFileExists(t, out)
	})

	t.Run("five_hundred_and_one_agents_are_refused_before_any_request", func(t *testing.T) {
		f := newFakeGateway(t).withRoster(b2CLIRoster(501)...).
			serveExportError(400, "export_selection_invalid", "the CLI must refuse before any request")
		out := filepath.Join(dir, "over.omnpkg")
		args := append([]string{"export"}, b2AgentFlags(b2CLIIds(501)...)...)
		args = append(args, "-o", out)
		_, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "", args...)
		require.GreaterOrEqual(t, exitCodeOf(t, err), 1,
			"B2A-08: more than 500 --agent flags are refused; stderr=%s", stderr)
		require.Equal(t, 0, f.counts().exports, "B2A-08: the limit refusal precedes any package request")
		require.NoFileExists(t, out)
	})

	t.Run("three_agents_sent_as_one_request_in_flag_order", func(t *testing.T) {
		pkg := buildPackage(t, pkgFixture{})
		f := newFakeGateway(t).withRoster(
			map[string]any{"id": b2CLIID(0), "name": "Writer", "type": "Main"},
			map[string]any{"id": b2CLIID(1), "name": "Editor", "type": "Main"},
			map[string]any{"id": b2CLIID(2), "name": "Reviewer", "type": "Main"},
		).serveExportPackage(pkg)
		out := filepath.Join(dir, "bundle.omnpkg")
		stdout, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "",
			"export", "--agent", b2CLIID(0), "--agent", "Editor", "--agent", b2CLIID(2), "-o", out)
		require.Equal(t, 0, exitCodeOf(t, err), "B2A-08: three agents export; stderr=%s", stderr)
		require.Equal(t, 1, f.counts().exports,
			"B2A-08: one bundle means one package request, not one per agent")
		// ID, then unique name, then ID — exactly the flag order.
		require.Equal(t, []string{b2CLIID(0), b2CLIID(1), b2CLIID(2)}, b2ExportBodyIDs(t, f),
			"B2A-08: every --agent is sent, in flag order, resolved through the roster")
		written, readErr := os.ReadFile(out)
		require.NoError(t, readErr, "the bundle reached the output file")
		require.Equal(t, pkg, written, "the output file holds the gateway's bytes")
		require.Contains(t, stdout, "Writer", "the command names what it exported")
	})

	t.Run("five_hundred_agents_the_upper_boundary_sent_as_one_request", func(t *testing.T) {
		pkg := buildPackage(t, pkgFixture{})
		f := newFakeGateway(t).withRoster(b2CLIRoster(500)...).serveExportPackage(pkg)
		out := filepath.Join(dir, "five-hundred.omnpkg")
		args := append([]string{"export"}, b2AgentFlags(b2CLIIds(500)...)...)
		args = append(args, "-o", out)
		_, stderr, err := runCommand(t, exportCmd(f, Options{Token: "tok"}), "", args...)
		require.Equal(t, 0, exitCodeOf(t, err), "B2A-08: 500 agents, the upper boundary, export; stderr=%s", stderr)
		require.Equal(t, 1, f.counts().exports, "still one package request")
		require.Equal(t, b2CLIIds(500), b2ExportBodyIDs(t, f), "all five hundred IDs, in flag order")
		written, readErr := os.ReadFile(out)
		require.NoError(t, readErr)
		require.Equal(t, pkg, written, "the output file holds the gateway's bytes")
	})
}
