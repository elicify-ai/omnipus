//go:build goolm && stdjson

// RED tests for the B2 import command line (epic #1094, slice B2), the CLI
// half of B2-S-142 (CHECK finding F9).
//
// Oracle: export-import-b2-spec.md revision 7 only: B2-S-142 ("the CLI prints
// the same text on stderr before sending apply; for 1 agent neither shows
// it"), the CLI table row 7b of D10 ("`omnipus import` of more than one
// agent, before apply: the loss warning text on stderr (also with `--yes`)"),
// US-3 acceptance 7 ("before they start it, they see") and the "user-facing
// texts" table (the loss warning, exact). Every expected string below is
// quoted from those rows, never read off the command's output.
//
// The gateway is the package's httptest fake (fixtures_test.go::fakeGateway);
// a thin handler in front of it records what the command had printed at the
// moment each apply request arrived, which is what "before sending apply"
// means. The B2 CLI rows 130 to 135 (repeatable --agent, outcome lines,
// --status) belong to a later work package and are not in this file yet.

package pkgcmd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b2LossWarning is the r7 loss warning, character for character, from the
// "user-facing texts" table of the spec (loss warning, Confirm step and CLI,
// more than one agent).
const b2LossWarning = "If this import fails partway, Omnipus removes every agent it already added, " +
	"together with chats, task assignments and delegation lines made with them in the meantime. " +
	"Files you put in an agent's folder are kept."

// b2LossWarningLead is the start of the warning alone. A one-agent run must not
// print the warning in any shortened form either.
const b2LossWarningLead = "If this import fails partway"

// b2PlanDigest is a plan_digest of the wire shape the spec fixes (64 lowercase
// hex, "Contract changes"). The CLI echoes it; nothing here depends on its value.
const b2PlanDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// b2LockedBuffer is a write-safe buffer: the command writes it on the test
// goroutine while the fake gateway's handler goroutine reads it. The buffers
// of fixtures_test.go::runCommand cannot be read while the command runs.
type b2LockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *b2LockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *b2LockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// b2AnswerReader stands in for the person typing at the prompt. The command
// treats a reader that is not a file as the typed answer (importcmd.go::confirm
// documents it). It records what the command had printed when it first asked
// for the answer.
type b2AnswerReader struct {
	mu             sync.Mutex
	text           *strings.Reader
	stdout, stderr *b2LockedBuffer
	reads          int
	stdoutAtRead   string
	stderrAtRead   string
}

func (r *b2AnswerReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	if r.reads == 0 {
		r.stdoutAtRead, r.stderrAtRead = r.stdout.String(), r.stderr.String()
	}
	r.reads++
	r.mu.Unlock()
	return r.text.Read(p)
}

// b2ApplyProbe records the command's output at the moment each apply request
// reaches the gateway.
type b2ApplyProbe struct {
	mu             sync.Mutex
	stdout, stderr *b2LockedBuffer
	stdoutAtApply  []string
	stderrAtApply  []string
}

func (p *b2ApplyProbe) arrived() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stdoutAtApply = append(p.stdoutAtApply, p.stdout.String())
	p.stderrAtApply = append(p.stderrAtApply, p.stderr.String())
}

// b2ImportRun is everything one `omnipus import` run produced.
type b2ImportRun struct {
	stdout, stderr string
	err            error

	stdoutAtApply, stderrAtApply []string // one entry per apply request received

	answerReads                    int // times the command asked for the typed answer
	stdoutAtAnswer, stderrAtAnswer string
}

// b2RunImport runs `omnipus import <args>` against the fake gateway with the
// given typed answer (empty for a run that never prompts), recording the
// output at each apply request and at the first read of the answer.
func b2RunImport(t *testing.T, f *fakeGateway, typed string, args ...string) b2ImportRun {
	t.Helper()
	stdout, stderr := &b2LockedBuffer{}, &b2LockedBuffer{}
	probe := &b2ApplyProbe{stdout: stdout, stderr: stderr}

	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/apply") {
			probe.arrived()
		}
		f.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	answer := &b2AnswerReader{text: strings.NewReader(typed), stdout: stdout, stderr: stderr}
	cmd := testRoot(f, Options{Token: "tok", GatewayURL: front.URL})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetIn(answer)
	cmd.SetArgs(args)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	err := cmd.ExecuteContext(ctx)

	probe.mu.Lock()
	defer probe.mu.Unlock()
	answer.mu.Lock()
	defer answer.mu.Unlock()
	return b2ImportRun{
		stdout: stdout.String(), stderr: stderr.String(), err: err,
		stdoutAtApply: probe.stdoutAtApply, stderrAtApply: probe.stderrAtApply,
		answerReads: answer.reads, stdoutAtAnswer: answer.stdoutAtRead, stderrAtAnswer: answer.stderrAtRead,
	}
}

// b2SourceID is the n-th source agent ID of a scripted preview; the first is
// the ID inside the fixture package, so the base command's own lookups of that
// package stay quiet for it.
func b2SourceID(i int) string {
	if i == 0 {
		return fixtureAgentID
	}
	return fmt.Sprintf("11111111-2222-3333-4444-%012d", i)
}

// b2PreviewBody is a B2 PackageImportPreview for n agents: n will_add rows in
// manifest order and a plan_digest ("Contract changes": PackageImportPreview).
func b2PreviewBody(t *testing.T, n int) string {
	t.Helper()
	rows := make([]map[string]any, n)
	for i := range rows {
		name := fmt.Sprintf("Agent %d", i+1)
		rows[i] = map[string]any{
			"type": "agent", "source_id": b2SourceID(i),
			"source_name": name, "proposed_name": name, "renamed": false,
		}
	}
	return string(mustJSON(t, map[string]any{
		"staging_id": fixtureStagingID,
		"expires_at": "2026-11-19T00:30:00Z",
		"manifest": map[string]any{
			"format": "omnpkg", "format_version": 2, "scope": "custom", "source_build": "v0.1.1-test",
		},
		"will_add":         rows,
		"skipped_elements": []any{},
		"warnings":         []any{},
		"needs_secrets":    []any{},
		"plan_digest":      b2PlanDigest,
	}))
}

// b2ResultBody is the B2 PackageImportResult for n added agents: import_id,
// one created row per agent in order, each with its agent_kind ("Contract
// changes": PackageImportResult).
func b2ResultBody(t *testing.T, n int, workspaceID string) string {
	t.Helper()
	rows := make([]map[string]any, n)
	for i := range rows {
		rows[i] = map[string]any{
			"type": "agent", "source_id": b2SourceID(i),
			"new_id": fmt.Sprintf("99999999-8888-7777-6666-%012d", i+1),
			"name":   fmt.Sprintf("Agent %d", i+1), "workspace_id": workspaceID, "agent_kind": "main",
		}
	}
	return string(mustJSON(t, map[string]any{
		"mode": "new", "import_id": "3f2a9c1e-5b7d-4e8f-9a0b-1c2d3e4f5a6b",
		"created": rows, "warnings": []any{}, "needs_secrets": []any{},
		"activation": "active", "activation_message": "the live agent list confirmed the import",
	}))
}

// b2ImportGateway scripts the fake gateway for an import of n agents that
// succeeds, with the Research workspace the existing import tests use.
func b2ImportGateway(t *testing.T, n int) *fakeGateway {
	t.Helper()
	return newFakeGateway(t).
		withWorkspaces(map[string]any{"id": fixtureResearchWorkspaceID, "name": "Research", "status": "active"}).
		servePreview(b2PreviewBody(t, n)).
		scriptApply([]applyReply{{status: http.StatusOK, body: b2ResultBody(t, n, fixtureResearchWorkspaceID)}}, false)
}

// TestB2CLILossWarning is B2-S-142's command-line half: for an import of more
// than one agent the command prints the loss warning on stderr before it sends
// apply, with and without --yes; for one agent it prints nothing of the sort.
//
// Boundary rows: 1 agent is the largest import without the warning, 2 is the
// smallest with it (the spec's own example), 3 is the next size (B2-S-050's
// bundle). Every row must reach apply once and exit 0, so the absence in the
// one-agent rows is not a run that stopped early.
func TestB2CLILossWarning(t *testing.T) {
	dir := t.TempDir()

	for _, n := range []int{1, 2, 3} {
		for _, mode := range []string{"yes_flag", "answered_y"} {
			t.Run(fmt.Sprintf("%d_agents_%s", n, mode), func(t *testing.T) {
				f := b2ImportGateway(t, n)
				file := defaultImportSetup(t, dir)

				args := []string{"import", file, "--workspace", "Research"}
				typed := ""
				if mode == "yes_flag" {
					args = append(args, "--yes")
				} else {
					typed = "y\n"
				}
				run := b2RunImport(t, f, typed, args...)

				// The run itself: it got as far as the one apply and finished.
				require.Equal(t, 0, exitCodeOf(t, run.err), "the import must run to its end; stderr:\n%s", run.stderr)
				require.Equal(t, 1, f.counts().applies, "exactly one apply request is sent")
				require.Len(t, run.stderrAtApply, 1, "the probe saw the one apply request")

				// Instrument control: the probe sees what was printed before apply,
				// not the final output. The preview names the first agent before
				// apply (FR-021: the preview comes first); the outcome is printed
				// after it, so the snapshot is a proper prefix of the final output.
				require.Contains(t, run.stdoutAtApply[0], "Agent 1", "the probe's snapshot holds the preview printed before apply")
				require.True(t, strings.HasPrefix(run.stdout, run.stdoutAtApply[0]) && len(run.stdout) > len(run.stdoutAtApply[0]),
					"the snapshot is a proper prefix of the final stdout: it was taken when the apply request arrived")
				require.True(t, strings.HasPrefix(run.stderr, run.stderrAtApply[0]), "the stderr snapshot is a prefix of the final stderr")
				if mode == "answered_y" {
					require.GreaterOrEqual(t, run.answerReads, 1, "the command asked for the typed answer")
					require.Contains(t, run.stdoutAtAnswer, "Agent 1", "the answer was asked for after the preview was printed")
				}

				if n == 1 {
					// B2-S-142: for 1 agent the CLI does not show the warning.
					assert.NotContains(t, run.stderr, b2LossWarningLead, "one agent: no loss warning on stderr")
					assert.NotContains(t, run.stdout, b2LossWarningLead, "one agent: no loss warning on stdout either")
					return
				}

				// B2-S-142 and D10 row 7b: the same text, on stderr, before apply,
				// also with --yes.
				assert.Contains(t, run.stderr, b2LossWarning, "more than one agent: the loss warning is on stderr")
				assert.Contains(t, run.stderrAtApply[0], b2LossWarning,
					"the loss warning had already been printed when the apply request arrived")
				if mode == "answered_y" {
					// US-3 acceptance 7: "before they start it, they see". At the
					// prompt the person starts the import by answering, so the
					// warning is on stderr by the time the command asks for the answer.
					assert.Contains(t, run.stderrAtAnswer, b2LossWarning,
						"the loss warning had already been printed when the command asked for the answer")
				}
			})
		}
	}
}
