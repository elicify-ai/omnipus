package pkgcmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// freeTextNotice is printed on every export (Security and User Promises; L6).
const freeTextNotice = "SOUL.md and AGENT.md are copied as they are; check them for pasted secrets before sharing."

// memoryNotice is printed on every export: this command never asks for the
// memory option, so an agent's saved notes stay behind.
const memoryNotice = "Memory is not included; to take an agent's memory along, export the agent in the web app."

// NewExportCommand returns `omnipus export` (FR-050, slice B2 B2A-08):
// export --agent <id|name> [--agent <id|name> ...] -o <file> [--force].
// --agent is given 1 to 500 times (founder Q125); every agent goes into one bundle.
func NewExportCommand(opts Options) *cobra.Command {
	var agents []string
	var out string
	var force bool
	cmd := &cobra.Command{
		Use:   "export --agent <id|name> [--agent <id|name> ...] -o <file>",
		Short: "Export 1 to 500 custom agents to one .omnpkg package file",
		Args: func(c *cobra.Command, args []string) error {
			if len(args) != 0 {
				return fail(c, exitUsage, "unexpected argument %q (usage: %s)", args[0], c.UseLine())
			}
			return nil
		},
		RunE: func(c *cobra.Command, _ []string) error {
			if len(agents) == 0 {
				return fail(c, exitUsage, "missing --agent <id|name>")
			}
			if out == "" {
				return fail(c, exitUsage, "missing -o <file>")
			}
			// B2A-08: the limit and a repeated reference are refused before
			// any request; a name and an ID of the same agent are caught
			// after the roster look-up, still before the package request.
			if len(agents) > omnpkg.MaxBundleAgents {
				return fail(c, exitFailed, "%d agents given; export at most %d agents at a time",
					len(agents), omnpkg.MaxBundleAgents)
			}
			seen := make(map[string]bool, len(agents))
			for _, ref := range agents {
				if seen[ref] {
					return fail(c, exitFailed, "--agent %q is given twice; name each agent once", ref)
				}
				seen[ref] = true
			}
			return runExport(c, opts, agents, out, force)
		},
	}
	cmd.Flags().StringArrayVar(&agents, "agent", nil,
		"Agent ID or name to export (required; repeat for several agents, at most 500)")
	cmd.Flags().StringVarP(&out, "out", "o", "", "Output package file path (required)")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite an existing output file")
	setUsageRules(cmd)
	return cmd
}

func runExport(cmd *cobra.Command, opts Options, agentRefs []string, out string, force bool) error {
	if !force {
		if _, err := os.Lstat(out); err == nil {
			return fail(cmd, exitFailed, "%s already exists; use --force to replace it", out)
		}
	}
	client, err := newGatewayClient(opts)
	if err != nil {
		return failErr(cmd, err)
	}
	var roster []gen.Agent
	if err = client.getJSON(cmd.Context(), "/api/v1/agents", &roster); err != nil {
		return failErr(cmd, err)
	}
	ids := make([]string, 0, len(agentRefs))
	names := make([]string, 0, len(agentRefs))
	refOf := make(map[string]string, len(agentRefs))
	for _, ref := range agentRefs {
		target, resolveErr := resolveAgent(roster, ref)
		if resolveErr != nil {
			return fail(cmd, exitFailed, "%v", resolveErr)
		}
		if first, dup := refOf[target.Id]; dup {
			return fail(cmd, exitFailed, "--agent %q and --agent %q are the same agent (%s); name each agent once",
				first, ref, target.Id)
		}
		refOf[target.Id] = ref
		ids = append(ids, target.Id)
		names = append(names, target.Name)
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Exporting %s…\n", strings.Join(names, ", "))
	reqBody, err := json.Marshal(gen.PackageExportRequest{AgentIds: ids})
	if err != nil {
		return failErr(cmd, err)
	}
	resp, err := client.send(cmd.Context(), http.MethodPost, "/api/v1/packages/export", "application/json", reqBody)
	if err != nil {
		return failErr(cmd, err)
	}
	if resp.StatusCode != http.StatusOK {
		return failErr(cmd, decodeAnswer(resp, http.StatusOK, nil))
	}
	// B2A-08: the bundle streams to a temporary file beside the output and is
	// checked there before the rename; it is never held in memory whole.
	var m *omnpkg.Manifest
	size, err := writeAtomic(out, resp.Body, func(f *os.File) error {
		var readErr error
		m, readErr = omnpkg.ReadManifest(f)
		return readErr
	})
	resp.Body.Close()
	var unreadable *unreadablePackageError
	switch {
	case errors.As(err, &unreadable):
		return fail(cmd, exitFailed, "the gateway sent an unreadable package: %s", describePackageError(unreadable.err))
	case errors.Is(err, errReadingBody):
		return fail(cmd, exitFailed, "%v", err) // already reads "reading the package from the gateway: …"
	case err != nil:
		return fail(cmd, exitFailed, "writing %s: %v", out, err)
	}

	stdout := cmd.OutOrStdout()
	fmt.Fprintf(stdout, "Exported %s (%s, %d files, %s) to %s\n",
		quotedNames(names), countAgents(m.Counts[omnpkg.ElementTypeAgent]), len(m.Files), humanSize(size), out)
	fmt.Fprintln(stdout, freeTextNotice)
	fmt.Fprintln(stdout, memoryNotice)
	return nil
}

// quotedNames renders the exported agents' names, each quoted, in flag order.
func quotedNames(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}

// resolveAgent picks the export target: exact ID first, then the name with
// letter case ignored; unknown and ambiguous references are refused, the
// latter listing the matching IDs (FR-050).
func resolveAgent(roster []gen.Agent, ref string) (gen.Agent, error) {
	for _, a := range roster {
		if a.Id == ref {
			return a, nil
		}
	}
	var matches []gen.Agent
	for _, a := range roster {
		if strings.EqualFold(a.Name, ref) {
			matches = append(matches, a)
		}
	}
	switch len(matches) {
	case 0:
		return gen.Agent{}, fmt.Errorf("no agent with ID or name %q (agent_not_found)", ref)
	case 1:
		return matches[0], nil
	}
	ids := make([]string, len(matches))
	for i, a := range matches {
		ids[i] = a.Id
	}
	return gen.Agent{}, fmt.Errorf("%d agents are named %q; export by ID instead: %s", len(matches), ref, strings.Join(ids, ", "))
}

// errReadingBody marks a failure to read the package from the gateway (a
// short or broken body), as opposed to a failure to write the output.
var errReadingBody = errors.New("reading the package from the gateway")

// writeError marks a failure to write the temporary file during the copy.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }
func (e *writeError) Unwrap() error { return e.err }

// taggedWriter wraps every write failure as a *writeError, so a copy failure
// tells the reading side from the writing side.
type taggedWriter struct{ w io.Writer }

func (t taggedWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	if err != nil {
		return n, &writeError{err: err}
	}
	return n, nil
}

// unreadablePackageError is the check's refusal of a fully received package.
type unreadablePackageError struct{ err error }

func (e *unreadablePackageError) Error() string { return e.err.Error() }
func (e *unreadablePackageError) Unwrap() error { return e.err }

// writeAtomic streams src to a temporary file beside path, syncs it, runs
// check on the temporary file (read from its start) and only then renames it
// into place, so path is either untouched or complete (FR-017, FR-050,
// B2A-08). On any failure the temporary file is removed. It returns the
// number of bytes written.
func writeAtomic(path string, src io.Reader, check func(*os.File) error) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	n, err := io.Copy(taggedWriter{tmp}, src)
	if err != nil {
		var werr *writeError
		if !errors.As(err, &werr) {
			err = fmt.Errorf("%w: %w", errReadingBody, err)
		}
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err == nil && check != nil {
		if _, err = tmp.Seek(0, io.SeekStart); err == nil {
			if checkErr := check(tmp); checkErr != nil {
				err = &unreadablePackageError{err: checkErr}
			}
		}
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, path)
	}
	if err != nil {
		if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("removing the temporary file %s: %w", tmpName, rmErr))
		}
	}
	return n, err
}

func countAgents(n int) string {
	if n == 1 {
		return "1 agent"
	}
	return fmt.Sprintf("%d agents", n)
}

// humanSize renders a byte count as B, KB or MB (1 KB = 1024 bytes).
func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}
