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

// NewImportCommand returns `omnipus import` (FR-051, B8R-29):
// import <file> [--workspace <id|name>] [--yes] [--mode new|replace|merge].
func NewImportCommand(opts Options) *cobra.Command {
	var fl importFlags
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Import a .omnpkg package (preview, confirm, apply)",
		Args:  exactlyOneFile,
		RunE:  func(c *cobra.Command, args []string) error { return runImport(c, opts, args[0], fl) },
	}
	cmd.Flags().StringVar(&fl.workspace, "workspace", "", "Target workspace ID or unique name (default: the default workspace)")
	cmd.Flags().BoolVar(&fl.yes, "yes", false, "Skip the confirmation prompt (the plan is still printed)")
	cmd.Flags().StringVar(&fl.mode, "mode", string(gen.PackageImportApplyRequestModeNew),
		"Import mode: \"new\" adds everything as new; \"replace\" or \"merge\" act on matching items on this install")
	setUsageRules(cmd)
	return cmd
}

// planned reports whether mode is replace or merge: the modes that replan the
// staged upload and apply with its plan_digest (B8R-29). New keeps the
// upload preview and applies without a digest.
func planned(mode gen.PackageImportApplyRequestMode) bool {
	return mode == gen.PackageImportApplyRequestModeReplace || mode == gen.PackageImportApplyRequestModeMerge
}

func runImport(cmd *cobra.Command, opts Options, path string, fl importFlags) error {
	mode := gen.PackageImportApplyRequestMode(fl.mode)
	if !mode.Valid() {
		return fail(cmd, exitUsage, "--mode %q is not a mode; use new, replace or merge", fl.mode)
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

	applyReq := gen.PackageImportApplyRequest{Mode: mode}
	if planned(mode) {
		digest, replanErr := replan(cmd, client, &preview, mode)
		if replanErr != nil {
			return replanErr
		}
		applyReq.PlanDigest = &digest
		applyReq.Decisions = &[]gen.PackageImportDecision{}
	}

	if !fl.yes && !confirm(cmd, len(preview.WillAdd), fl.mode) {
		fmt.Fprintln(stdout, "Import cancelled.")
		return &exitError{code: exitFailed, msg: "import cancelled"}
	}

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
	return planFailure(cmd, err)
}

// runAgainLine follows a refusal that means the plan the CLI holds is no
// longer the server's (B8R-29: plan_stale, plan_digest_mismatch,
// plan_digest_required).
const runAgainLine = "Run the import again to get a new plan."

// planFailure is failErr plus runAgainLine for the plan refusals.
func planFailure(cmd *cobra.Command, err error) error {
	ferr := failErr(cmd, err)
	var ae *apiError
	if errors.As(err, &ae) {
		switch ae.code() {
		case omnpkg.CodePlanStale, omnpkg.CodePlanDigestMismatch, omnpkg.CodePlanDigestRequired:
			fmt.Fprintln(cmd.ErrOrStderr(), runAgainLine)
		}
	}
	return ferr
}

// choiceLine points to the screen that can make the per-item choices the
// command line cannot (B8R-29, ruling 71: stops even with --yes).
const choiceLine = "Nothing was imported. Choose the targets for these items on the Import page, or import with --mode new."

// replan plans the staged upload in mode with no per-item decisions
// (POST …/import/{staging_id}/preview, body {mode, decisions: []}), prints
// the plan rows and the mode, and returns the plan_digest the apply sends
// back. A plan that needs a per-item choice (a row with target_choices, or a
// 422 target_ambiguous answer) stops before the apply with exit 1. The
// replan writes nothing on the server, so any failure here leaves nothing
// applied.
func replan(cmd *cobra.Command, client *gatewayClient, preview *gen.PackageImportPreview, mode gen.PackageImportApplyRequestMode) (string, error) {
	stagingID := preview.StagingId
	body, err := json.Marshal(gen.PackageImportPlanRequest{
		Mode:      gen.PackageImportPlanRequestMode(mode),
		Decisions: &[]gen.PackageImportDecision{},
	})
	if err != nil {
		return "", failErr(cmd, err)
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
			ferr := failErr(cmd, err)
			fmt.Fprintf(cmd.ErrOrStderr(), "  needs a choice: %s\n", ae.detail("ref"))
			fmt.Fprintln(cmd.ErrOrStderr(), choiceLine)
			return "", ferr
		}
		return "", planFailure(cmd, err)
	}
	if plan.Items == nil {
		return "", fail(cmd, exitFailed, "the gateway's %s plan lists no items; nothing was imported", mode)
	}
	if plan.PlanDigest == nil || *plan.PlanDigest == "" {
		return "", fail(cmd, exitFailed, "the gateway's %s plan has no plan_digest; nothing was imported", mode)
	}
	printPlan(cmd, mode, *plan.Items)
	printPlanWarnings(cmd, preview, &plan)

	var choose []gen.PackageItemRow
	for _, r := range *plan.Items {
		if r.TargetChoices != nil && len(*r.TargetChoices) > 0 {
			choose = append(choose, r)
		}
	}
	if len(choose) > 0 {
		out := cmd.ErrOrStderr()
		fmt.Fprintf(out, "error: %d item(s) match several items on this install and need a choice (code %s)\n",
			len(choose), omnpkg.CodeTargetAmbiguous)
		for _, r := range choose {
			names := make([]string, len(*r.TargetChoices))
			for i, c := range *r.TargetChoices {
				names[i] = fmt.Sprintf("%q (%s)", c.Name, c.Id)
			}
			fmt.Fprintf(out, "  needs a choice: %s %q: %s\n", r.Kind, r.Name, strings.Join(names, ", "))
		}
		return "", failLine(cmd, choiceLine)
	}
	return *plan.PlanDigest, nil
}

// printPlan prints the mode and every plan row (B8R-29, ruling 69: also with
// --yes): the action, the existing item a replace or merge acts on, and the
// server's detail lines, which name what is overwritten, added and kept.
// Owned rows are indented under their owner.
func printPlan(cmd *cobra.Command, mode gen.PackageImportApplyRequestMode, rows []gen.PackageItemRow) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Plan (mode %s):\n", mode)
	for _, r := range rows {
		indent := "  "
		if r.Owner != nil && *r.Owner != "" {
			indent = "    "
		}
		fmt.Fprintf(out, "%s%s %q: %s\n", indent, r.Kind, r.Name, planAction(&r))
		if r.Details != nil {
			for _, d := range *r.Details {
				fmt.Fprintf(out, "%s    %s\n", indent, d)
			}
		}
	}
}

// printPlanWarnings prints the plan's warnings below its rows: what this mode
// adds to a built-in agent, what it leaves out and why. A warning the preview
// already printed word for word is not printed a second time.
func printPlanWarnings(cmd *cobra.Command, preview, plan *gen.PackageImportPreview) {
	line := func(code, message string, items *[]string) string {
		return fmt.Sprintf("  warning %s: %s%s", code, message, itemsSuffix(items))
	}
	shown := make(map[string]bool, len(preview.Warnings))
	for _, w := range preview.Warnings {
		shown[line(w.Code, w.Message, w.Items)] = true
	}
	out := cmd.OutOrStdout()
	for _, w := range plan.Warnings {
		l := line(w.Code, w.Message, w.Items)
		if shown[l] {
			continue
		}
		shown[l] = true
		fmt.Fprintln(out, l)
	}
}

// planAction renders a row's action with its target ("replace \"Old\"
// (id)") or the name it is added as.
func planAction(r *gen.PackageItemRow) string {
	switch r.Action {
	case gen.PackageItemRowActionReplace, gen.PackageItemRowActionMerge:
		target := ""
		if r.TargetName != nil {
			target = fmt.Sprintf(" %q", *r.TargetName)
		}
		if r.TargetId != nil {
			target += " (" + *r.TargetId + ")"
		}
		return string(r.Action) + target
	case gen.PackageItemRowActionAdd:
		if r.ProposedName != nil && *r.ProposedName != r.Name {
			return fmt.Sprintf("add as new, named %q", *r.ProposedName)
		}
		return "add as new"
	}
	return string(r.Action)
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
