package pkgcmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// maxUploadBytes is the upload route's body limit (FR-045: 64 MiB); a larger
// file is refused before it is read into memory.
const maxUploadBytes = 64 << 20

// lossWarning is printed on stderr before apply when an import adds more than
// one agent, with and without --yes (slice B2, B2A-20; the spec's
// user-facing texts table, exact).
const lossWarning = "If this import fails partway, Omnipus removes every agent it already added, " +
	"together with chats, task assignments and delegation lines made with them in the meantime. " +
	"Files you put in an agent's folder are kept."

// importFlags are the parsed `omnipus import` flags.
type importFlags struct {
	workspace string
	yes       bool
	mode      string
}

// Import modes the CLI accepts (B8R-29, CA ruling 69): replace and merge
// only when named with --mode, never inferred from the package.
const (
	modeNew     = "new"
	modeReplace = "replace"
	modeMerge   = "merge"
)

// NewImportCommand returns `omnipus import` (FR-051, B8R-29):
// import <file> [--workspace <id|name>] [--yes] [--mode new|replace|merge].
func NewImportCommand(opts Options) *cobra.Command {
	var fl importFlags
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Import a .omnpkg package as a new agent (preview, confirm, apply)",
		Args:  exactlyOneFile,
		RunE:  func(c *cobra.Command, args []string) error { return runImport(c, opts, args[0], fl) },
	}
	cmd.Flags().StringVar(&fl.workspace, "workspace", "", "Target workspace ID or unique name (default: the default workspace)")
	cmd.Flags().BoolVar(&fl.yes, "yes", false, "Skip the confirmation prompt")
	cmd.Flags().StringVar(&fl.mode, "mode", modeNew, "Import mode: new (default), replace or merge")
	setUsageRules(cmd)
	return cmd
}

func runImport(cmd *cobra.Command, opts Options, path string, fl importFlags) error {
	switch fl.mode {
	case modeNew, modeReplace, modeMerge:
	default:
		return fail(cmd, exitUsage, "--mode must be new, replace or merge, not %q (see `%s --help`)", fl.mode, cmd.CommandPath())
	}
	data, err := readUpload(cmd, path)
	if err != nil {
		return err
	}
	client, err := newGatewayClient(opts)
	if err != nil {
		return failErr(cmd, err)
	}
	var ws *gen.Workspace
	if fl.workspace != "" {
		if ws, err = resolveWorkspace(cmd, client, fl.workspace); err != nil {
			return err
		}
	}

	stdout := cmd.OutOrStdout()
	fmt.Fprintf(stdout, "Uploading %s…\n", path)
	var preview gen.PackageImportPreview
	resp, err := client.send(cmd.Context(), http.MethodPost, "/api/v1/packages/import", "application/octet-stream", data)
	if err == nil {
		err = decodeAnswer(resp, http.StatusCreated, &preview)
	}
	if err != nil {
		return failErr(cmd, err)
	}
	printPreview(cmd, &preview)
	if len(preview.WillAdd) > 1 {
		fmt.Fprintln(cmd.ErrOrStderr(), lossWarning)
	}

	var digest *string
	if fl.mode != modeNew {
		if digest, err = planMode(cmd, client, preview.StagingId, fl.mode); err != nil {
			return err
		}
	}

	if !fl.yes && !confirm(cmd, len(preview.WillAdd), fl.mode) {
		fmt.Fprintln(stdout, "Import cancelled.")
		return &exitError{code: exitFailed, msg: "import cancelled"}
	}

	applyReq := gen.PackageImportApplyRequest{Mode: gen.PackageImportApplyRequestMode(fl.mode), PlanDigest: digest}
	if ws != nil {
		applyReq.WorkspaceId = &ws.Id
	}
	body, err := json.Marshal(applyReq)
	if err != nil {
		return failErr(cmd, err)
	}
	applyPath := "/api/v1/packages/import/" + url.PathEscape(preview.StagingId) + "/apply"
	resp, err = client.send(cmd.Context(), http.MethodPost, applyPath, "application/json", body)
	if err != nil {
		if errors.Is(err, errUnreachable) {
			return failErr(cmd, err)
		}
		return applyAmbiguous(cmd, &preview)
	}
	var result gen.PackageImportResult
	if err = decodeAnswer(resp, http.StatusOK, &result); err != nil {
		var ae *apiError
		if !errors.As(err, &ae) {
			// The answer was cut off or unreadable (FR-051): the gateway may
			// have committed the import, so neither success nor rollback.
			return applyAmbiguous(cmd, &preview)
		}
		return applyFailure(cmd, err, preview.StagingId)
	}
	printResult(cmd, client, ws, data, &result)
	return nil
}

// planMode re-plans the staged upload for an explicit replace or merge
// (POST /packages/import/{staging_id}/preview with {mode, decisions: []};
// B8R-29), prints the mode and every row with its target and overwrites
// (also with --yes, CA ruling 69) and returns the plan_digest the apply must
// carry. The CLI sends no per-item decisions: a plan that leaves a choice
// open stops here, even with --yes, and points to the Import page. A plan
// without a digest is refused; nothing is applied without one.
func planMode(cmd *cobra.Command, client *gatewayClient, stagingID, mode string) (*string, error) {
	decisions := []gen.PackageImportDecision{}
	body, err := json.Marshal(gen.PackageImportPlanRequest{Mode: gen.PackageImportPlanRequestMode(mode), Decisions: &decisions})
	if err != nil {
		return nil, failErr(cmd, err)
	}
	var plan gen.PackageImportPreview
	resp, err := client.send(cmd.Context(), http.MethodPost,
		"/api/v1/packages/import/"+url.PathEscape(stagingID)+"/preview", "application/json", body)
	if err == nil {
		err = decodeAnswer(resp, http.StatusOK, &plan)
	}
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code() == omnpkg.CodeTargetAmbiguous {
			fmt.Fprintf(cmd.ErrOrStderr(), "  %s needs a choice of the existing item (%s).\n", ae.detail("ref"), ae.detail("reason"))
			return nil, failLine(cmd, choiceNeededLine)
		}
		return nil, failErr(cmd, err)
	}
	printPlan(cmd, mode, &plan)
	if err := choicesOpen(cmd, &plan); err != nil {
		return nil, err
	}
	if plan.PlanDigest == nil || *plan.PlanDigest == "" {
		return nil, fail(cmd, exitFailed, "the gateway's plan carries no plan_digest; nothing was imported")
	}
	return plan.PlanDigest, nil
}

// choiceNeededLine ends a plan that needs a per-item choice.
const choiceNeededLine = "This import needs a choice for some items, and the command line makes no choices. " +
	"Use the Import page to choose, then import there. Nothing was imported."

// printPlan prints the mode and one line per item: the kind, the name, the
// action and, for replace and merge, the existing item it acts on and the
// files it writes over (the first ones, then "and N more"), then the
// server's detail lines.
func printPlan(cmd *cobra.Command, mode string, p *gen.PackageImportPreview) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Mode: %s\n", mode)
	if p.Items == nil {
		return
	}
	for _, r := range *p.Items {
		line := fmt.Sprintf("  %s %q: ", r.KindLabel, r.Name)
		switch {
		case r.Action == gen.PackageItemRowActionAdd:
			line += "add as new"
		case r.TargetName != nil && *r.TargetName != "":
			line += fmt.Sprintf("%s %q", r.Action, *r.TargetName)
		default:
			line += string(r.Action)
		}
		line += overwritesSuffix(r.Overwrites, r.OverwriteCount)
		fmt.Fprintln(out, line)
		if r.Details != nil {
			for _, d := range *r.Details {
				fmt.Fprintf(out, "    %s\n", d)
			}
		}
	}
}

// overwritesSuffix is "; overwrites a, b and N more" (ruling 66: the list
// holds at most 50, the count is the full number).
func overwritesSuffix(list *[]string, count *int) string {
	if list == nil || len(*list) == 0 {
		return ""
	}
	s := "; overwrites " + strings.Join(*list, ", ")
	if count != nil && *count > len(*list) {
		s += fmt.Sprintf(" and %d more", *count-len(*list))
	}
	return s
}

// choicesOpen stops when a row offers several existing items to act on
// (target_choices): the CLI never picks one.
func choicesOpen(cmd *cobra.Command, p *gen.PackageImportPreview) error {
	if p.Items == nil {
		return nil
	}
	open := false
	for _, r := range *p.Items {
		if r.TargetChoices == nil || len(*r.TargetChoices) == 0 {
			continue
		}
		open = true
		names := make([]string, len(*r.TargetChoices))
		for i, c := range *r.TargetChoices {
			names[i] = fmt.Sprintf("%q (%s)", c.Name, c.Id)
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "  %s %q: choose one of %s\n", r.KindLabel, r.Name, strings.Join(names, ", "))
	}
	if open {
		return failLine(cmd, choiceNeededLine)
	}
	return nil
}

// readUpload reads the package file; a missing, unreadable or folder input
// is a usage error (FR-053), an over-limit file is refused.
func readUpload(cmd *cobra.Command, path string) ([]byte, error) {
	f, err := openPackageFile(cmd, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxUploadBytes+1))
	if err != nil {
		return nil, fail(cmd, exitUsage, "cannot read %s: %v", path, err)
	}
	if len(data) > maxUploadBytes {
		return nil, fail(cmd, exitFailed, "%s is larger than the 64 MiB upload limit (package_too_large)", path)
	}
	return data, nil
}

// resolveWorkspace resolves --workspace by exact ID, then by unique name
// (letter case ignored) before anything is uploaded (FR-051).
func resolveWorkspace(cmd *cobra.Command, client *gatewayClient, ref string) (*gen.Workspace, error) {
	var list []gen.Workspace
	if err := client.getJSON(cmd.Context(), "/api/v1/workspaces", &list); err != nil {
		return nil, failErr(cmd, err)
	}
	for i := range list {
		if list[i].Id == ref {
			return &list[i], nil
		}
	}
	var matches []*gen.Workspace
	for i := range list {
		if strings.EqualFold(list[i].Name, ref) {
			matches = append(matches, &list[i])
		}
	}
	switch len(matches) {
	case 0:
		return nil, fail(cmd, exitFailed, "no workspace with ID or name %q (workspace_not_found)", ref)
	case 1:
		return matches[0], nil
	}
	ids := make([]string, len(matches))
	for i, w := range matches {
		ids[i] = w.Id
	}
	return nil, fail(cmd, exitFailed, "%d workspaces are named %q; use the ID instead: %s",
		len(matches), ref, strings.Join(ids, ", "))
}

// printPreview prints the provisional preview before the prompt (FR-021,
// FR-044: warnings such as unfinished_import_found are shown in full).
func printPreview(cmd *cobra.Command, p *gen.PackageImportPreview) {
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Preview (provisional; checked again when applied):")
	for _, w := range p.WillAdd {
		if w.Renamed {
			fmt.Fprintf(out, "  %s will be added: %q (renamed from %q, name already in use)\n", w.Type, w.ProposedName, w.SourceName)
		} else {
			fmt.Fprintf(out, "  %s will be added: %q\n", w.Type, w.ProposedName)
		}
	}
	for _, s := range p.SkippedElements {
		fmt.Fprintf(out, "  %s %s will be skipped\n", s.Type, s.SourceId)
	}
	for _, w := range p.Warnings {
		fmt.Fprintf(out, "  warning %s: %s%s\n", w.Code, w.Message, itemsSuffix(w.Items))
	}
	for _, s := range p.NeedsSecrets {
		fmt.Fprintf(out, "  secret to enter again: %s (%s, used by %s)\n", s.Name, s.Kind, s.UsedBy)
	}
}

func itemsSuffix(items *[]string) string {
	if items == nil || len(*items) == 0 {
		return ""
	}
	return " [" + strings.Join(*items, ", ") + "]"
}

// maxAnswerBytes bounds the confirmation answer that is read; any longer
// line cannot be "y" or "yes" and cancels.
const maxAnswerBytes = 1024

// confirm asks "Import <n> agent(s) as <mode>? [y/N]". Only y or yes (any
// letter case) confirms; Enter, anything else, end of input, a cancelled
// command context and a standard input file that is not a real terminal
// (a pipe, a regular file, /dev/null, /dev/zero) cancel. An injected
// non-file reader is read as the typed answer.
func confirm(cmd *cobra.Command, n int, mode string) bool {
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && !term.IsTerminal(int(f.Fd())) {
		fmt.Fprintln(cmd.ErrOrStderr(), "No terminal to confirm on; pass --yes to import without the prompt.")
		return false
	}
	noun := "agents"
	if n == 1 {
		noun = "agent"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Import %d %s as %s? [y/N] ", n, noun, mode)

	// The read runs aside so a cancelled command context ends the prompt; a
	// blocked terminal read is abandoned and ends with the process.
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(in, maxAnswerBytes)).ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-cmd.Context().Done():
		fmt.Fprintln(cmd.OutOrStdout())
		return false
	case a := <-got:
		if a.err != nil && a.line == "" {
			fmt.Fprintln(cmd.OutOrStdout())
			return false
		}
		reply := strings.ToLower(strings.TrimSpace(a.line))
		return reply == "y" || reply == "yes"
	}
}

func previewName(p *gen.PackageImportPreview) string {
	if len(p.WillAdd) == 0 {
		return ""
	}
	return p.WillAdd[0].ProposedName
}

// applyAmbiguous is the FR-051 line when the apply's outcome is unknown: the
// connection was lost, or a 200 answer was cut off or not readable.
func applyAmbiguous(cmd *cobra.Command, p *gen.PackageImportPreview) error {
	return failLine(cmd, fmt.Sprintf("The import may or may not have completed (staging %s). "+
		"Check the agent list for %q before importing again. "+
		"If the gateway stopped, it finishes or rolls back the import when it starts.",
		p.StagingId, previewName(p)))
}

// applyFailure prints the apply refusal: the rollback texts of the CLI rows
// for import_rolled_back and import_rollback_incomplete (FR-037), the
// error line otherwise. An undone import of several agents also names each
// agent it had already added and removed again, with the work removed with it
// (B2A-21).
func applyFailure(cmd *cobra.Command, err error, stagingID string) error {
	var ae *apiError
	if !errors.As(err, &ae) {
		return failErr(cmd, err)
	}
	switch ae.code() {
	case omnpkg.CodeImportRolledBack:
		removed := printRemovedWithWork(cmd, ae)
		reason := ae.body.Error
		if reason == "" {
			reason = ae.code()
		}
		if removed > 0 {
			return failLine(cmd, fmt.Sprintf("Import failed and was undone; no agent from the package is left: %s.", reason))
		}
		return failLine(cmd, fmt.Sprintf("Import failed; nothing was imported: %s.", reason))
	case omnpkg.CodeImportRollbackIncomplete:
		removed := printRemovedWithWork(cmd, ae)
		staging := ae.detail("staging_id")
		if staging == "" {
			staging = stagingID
		}
		if removed == 0 && ae.detail("agent_id") != "" {
			return failLine(cmd, fmt.Sprintf("Import failed and could not be fully undone. The agent was never visible. "+
				"Agent %s, staging %s. Restart the gateway to finish the clean-up; "+
				"see 'Recover from a failed import' in the CLI guide.", ae.detail("agent_id"), staging))
		}
		return failLine(cmd, fmt.Sprintf("Import failed and could not be fully undone (staging %s%s). "+
			"Restart the gateway to finish the clean-up; "+
			"see 'Recover from a failed import' in the CLI guide.", staging, leftoversSuffix(ae)))
	}
	return failErr(cmd, err)
}

// undoneDetails decodes the details of an undone import's 500 answer into the
// generated PackageImportUndoneDetails. A body that does not decode is
// reported as a warning line and treated as naming no removed agent.
func undoneDetails(cmd *cobra.Command, ae *apiError) gen.PackageImportUndoneDetails {
	var d gen.PackageImportUndoneDetails
	if ae.body.Details == nil {
		return d
	}
	raw, err := json.Marshal(*ae.body.Details)
	if err == nil {
		err = json.Unmarshal(raw, &d)
	}
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: the gateway's details of the undone import could not be read: %v\n", err)
		return gen.PackageImportUndoneDetails{}
	}
	return d
}

// printRemovedWithWork prints one line per agent the undo removed after it
// had been added, with the cascade's counts (B2A-21), and returns how many.
func printRemovedWithWork(cmd *cobra.Command, ae *apiError) int {
	d := undoneDetails(cmd, ae)
	if d.RemovedWithWork == nil {
		return 0
	}
	out := cmd.ErrOrStderr()
	for _, r := range *d.RemovedWithWork {
		fmt.Fprintf(out, "Removed %q (%s) with its work: %s deleted, %s kept because shared, %s unassigned, "+
			"%s updated, %s removed.\n", r.Name, r.NewId,
			plural(r.SessionsDeleted, "chat"), plural(r.SessionsKeptShared, "chat"),
			plural(r.TasksUnassigned, "task"), plural(r.WorkspacesUpdated, "workspace"),
			plural(r.DelegationLinesRemoved, "delegation line"))
	}
	return len(*d.RemovedWithWork)
}

// leftoversSuffix names what an incomplete undo left behind (names only).
func leftoversSuffix(ae *apiError) string {
	if ae.body.Details == nil {
		return ""
	}
	items, ok := (*ae.body.Details)["leftovers"].([]any)
	if !ok || len(items) == 0 {
		return ""
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			names = append(names, s)
		}
	}
	return "; left: " + strings.Join(names, ", ")
}

// plural renders "1 chat" or "3 chats".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// printResult prints the outcome lines of a committed import: the result
// line (or the activation-pending guidance, FR-036), the delegation line for
// a worker (FR-036b) and any warnings. Exit 0 in every case.
func printResult(cmd *cobra.Command, client *gatewayClient, ws *gen.Workspace, pkg []byte, r *gen.PackageImportResult) {
	out := cmd.OutOrStdout()
	for _, c := range r.Created {
		if r.Activation == gen.PackageImportResultActivationPending {
			fmt.Fprintf(out, "Imported %q as %s, but the gateway did not confirm that it is live yet. "+
				"Restart the gateway, or wait and check the agent list, before chatting with it.\n", c.Name, c.NewId)
		} else {
			fmt.Fprintf(out, "Imported %q as %s into workspace %q\n", c.Name, c.NewId, workspaceName(cmd, client, ws, c.WorkspaceId))
		}
		if isWorker(cmd, pkg, c.SourceId) {
			fmt.Fprintf(out, "%q is a worker: it is reached by delegation. Draw a delegation line to it from a Main agent in the Team graph.\n", c.Name)
		}
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(out, "warning %s: %s%s\n", w.Code, w.Message, itemsSuffix(w.Items))
	}
	for _, s := range r.NeedsSecrets {
		fmt.Fprintf(out, "secret to enter again: %s (%s, used by %s)\n", s.Name, s.Kind, s.UsedBy)
	}
}

// workspaceName names the joined workspace: the resolved --workspace, else a
// lookup of the ID the gateway chose (the default workspace). A failed lookup
// is reported and the ID is shown instead.
func workspaceName(cmd *cobra.Command, client *gatewayClient, ws *gen.Workspace, id string) string {
	if ws != nil && ws.Id == id {
		return ws.Name
	}
	var list []gen.Workspace
	if err := client.getJSON(cmd.Context(), "/api/v1/workspaces", &list); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: could not look up the name of workspace %s: %v\n", id, err)
		return id
	}
	for _, w := range list {
		if w.Id == id {
			return w.Name
		}
	}
	return id
}

// isWorker reports whether the package's record for sourceID is a worker
// (not a chat target). The result's created[].type is the element type, so
// the agent type comes from the uploaded package itself. A package that
// cannot be read here (the gateway accepted it) is reported, not fatal: the
// import has already succeeded.
func isWorker(cmd *cobra.Command, pkg []byte, sourceID string) bool {
	_, payload, err := omnpkg.ReadPackage(bytes.NewReader(pkg))
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: could not read the agent type from the package: %s\n", describePackageError(err))
		return false
	}
	var rec struct { // not-wire-format: reads only the type of the package's own agent.json record
		Type config.AgentType `json:"type"`
	}
	if err = json.Unmarshal(payload[omnpkg.AgentsPrefix+sourceID+"/"+omnpkg.AgentRecordName], &rec); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: could not read the agent type from the package: %v\n", err)
		return false
	}
	return config.AgentConfig{Type: rec.Type}.IsWorker()
}
