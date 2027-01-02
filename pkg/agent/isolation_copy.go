// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// isolation_copy.go carries an isolated delegated child's copy through launch
// and admission (#1979): the pre-launch checks R1-R7 and R9 (FR-004), the
// three admission cases and their deferred outcomes D-A1..D-A4 (FR-009,
// FR-030, FR-037), and the turn root every steered turn of a copy-bearing
// session takes (FR-010, S8 inheritance). The run end step and the Stop
// texts live elsewhere.
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// isolationCopiesFolder is the folder under a workspace that holds every
// isolated copy (FR-007): workspaces/<workspace-id>/children/.
const isolationCopiesFolder = "children"

// Test seams (#1979). Production uses the gitevidence engine unchanged and
// no record-write fault. isolationCreateCopy is the copy creation admission
// calls; isolationSettleCopy is the narrow-rule clean-up of this admission's
// own copy; isolationRecordWriteFault, when set, fails the named admission
// record write ("base" before the copy exists, "bind" after it) without
// writing.
var (
	isolationCreateCopy       = gitevidence.CreateChildCopy
	isolationSettleCopy       = gitevidence.SettleAdmissionCopy
	isolationRecordWriteFault func(stage string) error
)

// isolationAncestorLimit bounds the walk up the delegation tree when a
// session looks for the copy it inherits (S8).
const isolationAncestorLimit = 64

func isolationCopyDir(home, workspaceID, childSessionID string) string {
	return filepath.Join(workspace.WorkspaceDir(home, workspaceID), isolationCopiesFolder, childSessionID)
}

// isolationCheckFailure is one failed isolation check: refusal is the exact
// pre-launch text (R1-R7, R9) and reason the short phrase the D-A1 outcome
// names when the same check fails later, at admission.
type isolationCheckFailure struct {
	refusal string
	reason  string
	// retry marks a failure a later attempt can get past by itself (a check
	// that could not run); every other rule needs a fix first.
	retry bool
}

// isolationCheckInput is what the shared checks need. callerCopy is the copy
// the delegating session works in ("" when none); checkBranch applies R6,
// which only a first creation does (FR-009).
type isolationCheckInput struct {
	home        string
	workspaceID string
	given       string
	branch      string
	helper      string
	callerCopy  string
	checkBranch bool
}

// isolationSource is the resolved repository a copy is made from.
type isolationSource struct {
	topLevel string
	base     string
}

// runIsolationChecks applies the pre-launch checks in their fixed order R1,
// R2, R10, R11, R3, R9, R4, R5, R6, R7 (FR-004); the first failure is
// returned.
func runIsolationChecks(in isolationCheckInput) (isolationSource, *isolationCheckFailure) {
	repo := filepath.ToSlash(filepath.Clean(in.given))
	resolved, fail := resolveIsolationPath(in.home, in.workspaceID, in.given)
	if fail != nil {
		return isolationSource{}, fail
	}
	id, err := gitevidence.InspectRepository(resolved)
	if err != nil {
		return isolationSource{}, isolationR2(repo)
	}
	// R10, right after R2: the repository's git folder and its common
	// folder must lie inside this same workspace (#1979), checked before
	// anything reads them. A workspace folder that cannot be resolved is R1.
	if boundErr := id.GitDataWithin(workspace.WorkspaceDir(in.home, in.workspaceID)); boundErr != nil {
		if !errors.Is(boundErr, gitevidence.ErrGitDataOutside) {
			return isolationSource{}, isolationR1(in.given)
		}
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q keeps its git data outside this workspace, so an isolated copy cannot be made from it safely. Clone the project into the workspace, or delegate without isolation.", repo),
			reason:  "its git data is outside this workspace",
		}
	}
	// R11, right after R10 and before R3: a git storage option isolated
	// copies do not support (#1979). The guard in CreateChildCopy stays.
	option, optErr := gitevidence.UnsupportedStorageOption(id)
	if optErr != nil {
		return isolationSource{}, isolationR2(repo)
	}
	if option != "" {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q uses a git storage option (%s) that isolated copies do not support yet. Delegate without isolation.", repo, option),
			reason:  fmt.Sprintf("it uses a git storage option (%s) that isolated copies do not support yet", option),
		}
	}
	base, err := gitevidence.ResolveCopyBase(id.TopLevel)
	if errors.Is(err, gitevidence.ErrNoCommits) {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.", repo),
			reason:  "it has no commits yet",
		}
	}
	if err != nil {
		return isolationSource{}, isolationR2(repo)
	}
	// R9 by file identity against <workspace>/work and its .git; a check that
	// could not run refuses rather than passing.
	isRecord, rerr := gitevidence.SameRepositoryAt(id, workspace.WorkDir(in.home, in.workspaceID))
	if rerr != nil {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q could not be checked against Omnipus's own record-keeping area (%s). Nothing was delegated; delegate again.", repo, gitOutput(rerr)),
			reason:  "it could not be checked against Omnipus's own record-keeping area",
			retry:   true,
		}
	}
	if isRecord {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q is Omnipus's own record-keeping area, not a project repository. Name a project folder you keep yourself.", repo),
			reason:  "it is Omnipus's own record-keeping area",
		}
	}
	if !gitevidence.GitAvailable() {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("%s was not started: an isolated copy needs git, which is not installed here.", in.helper),
			reason:  "git is not installed here",
		}
	}
	if in.callerCopy != "" {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — this session already works in its own isolated copy (%s). Its helpers share that copy; ask for isolation only from a session that has none.", in.callerCopy),
			reason:  "the delegating session works in an isolated copy",
		}
	}
	if in.checkBranch {
		exists, berr := gitevidence.BranchExists(id.TopLevel, in.branch)
		if berr != nil {
			return isolationSource{}, isolationR2(repo)
		}
		if exists {
			return isolationSource{}, &isolationCheckFailure{
				refusal: fmt.Sprintf("delegate: refused — %s already has a branch named %s, so a new copy cannot use it. Rename or remove that branch first.", repo, in.branch),
				reason:  "the branch " + in.branch + " already exists",
			}
		}
	}
	if within(resolvedOrLexical(filepath.Join(workspace.WorkspaceDir(in.home, in.workspaceID), isolationCopiesFolder)), resolved) {
		return isolationSource{}, &isolationCheckFailure{
			refusal: fmt.Sprintf("delegate: refused — %q is inside the folder Omnipus keeps isolated copies in. Name a repository you keep yourself.", repo),
			reason:  "it is inside the isolated-copies folder",
		}
	}
	return isolationSource{topLevel: id.TopLevel, base: base}, nil
}

// isolationR1 is the R1 refusal: the given path, or the repository's git
// data, is not inside the workspace.
func isolationR1(given string) *isolationCheckFailure {
	return &isolationCheckFailure{
		refusal: fmt.Sprintf("delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. %q does not.", given),
		reason:  "the path does not name a folder inside the workspace",
	}
}

func isolationR2(repo string) *isolationCheckFailure {
	return &isolationCheckFailure{
		refusal: fmt.Sprintf("delegate: refused — %q is not a git repository, so there are no commits to base a copy on. Initialise or clone the project there first, or delegate without isolation.", repo),
		reason:  "it is not a git repository",
	}
}

// resolveIsolationPath applies R1: the given path must be relative, carry no
// ".." segment, and resolve (symlinks followed) inside the workspace. A
// missing folder resolves lexically and is left to R2.
func resolveIsolationPath(home, workspaceID, given string) (string, *isolationCheckFailure) {
	r1 := isolationR1(given)
	if filepath.IsAbs(given) || strings.HasPrefix(given, "/") || strings.HasPrefix(given, `\`) {
		return "", r1
	}
	// A line break in the path is refused: the copy's alternates file holds
	// the project's objects folder as one line (FR-008).
	if strings.ContainsAny(given, "\r\n") {
		return "", r1
	}
	for _, seg := range strings.FieldsFunc(given, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", r1
		}
	}
	root, err := filepath.EvalSymlinks(workspace.WorkspaceDir(home, workspaceID))
	if err != nil {
		return "", r1
	}
	joined := filepath.Join(root, given)
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", r1
		}
		resolved = joined
	}
	if !within(root, resolved) || strings.ContainsAny(resolved, "\r\n") {
		return "", r1
	}
	return resolved, nil
}

// within reports whether path is dir or inside it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolvedOrLexical(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// isolationHelperName is <helper> in the S5 text: the agent's display name
// for a native child, its program name for a third-party worker.
func (al *AgentLoop) isolationHelperName(agentID string, is3P bool) string {
	inst, ok := al.GetRegistry().GetAgent(agentID)
	if !ok {
		return agentID
	}
	if is3P {
		if executor := executorConfigOf(inst); executor != nil && strings.TrimSpace(executor.CLI) != "" {
			return executor.CLI
		}
	}
	if name := strings.TrimSpace(inst.Name); name != "" {
		return name
	}
	return agentID
}

// nearestIsolationRecord returns the record of the closest session at or
// above sessionID that carries a copy request or a copy-removed marker
// (S8: helpers without their own isolation inherit their parent's copy).
// found false means no copy applies anywhere on the path (FR-035).
func (al *AgentLoop) nearestIsolationRecord(sessionID string) (rec *session.LifecycleRecord, found bool, err error) {
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil || strings.TrimSpace(sessionID) == "" {
		return nil, false, nil
	}
	id := sessionID
	for range isolationAncestorLimit {
		cur, loadErr := lifecycle.Load(id)
		if errors.Is(loadErr, session.ErrLifecycleNotFound) {
			return nil, false, nil
		}
		if loadErr != nil {
			return nil, false, fmt.Errorf("isolated copy: read session %s: %w", id, loadErr)
		}
		if cur.Isolation != nil || cur.IsolationCopyRemoved != nil {
			return cur, true, nil
		}
		parent := cur.SteeringSessionID()
		if parent == "" || parent == id {
			return nil, false, nil
		}
		id = parent
	}
	return nil, false, fmt.Errorf("isolated copy: delegation chain above %s is deeper than %d", sessionID, isolationAncestorLimit)
}

// errIsolationCopyUnusable refuses a turn whose session has a copy that
// cannot serve it: never a silent fall-back to the shared folder.
var errIsolationCopyUnusable = errors.New("isolated copy unusable")

// isolationTurnRoot is the folder a steered session's turns root in under
// isolation: its own bound copy, or the nearest ancestor's (S8). "" means
// no copy applies and the turn keeps the existing resolution (FR-035). A
// copy that applies but is not an intact bound checkout refuses the turn.
func (al *AgentLoop) isolationTurnRoot(sessionID string) (root, sourceRepo string, err error) {
	rec, found, err := al.nearestIsolationRecord(sessionID)
	if err != nil || !found {
		return "", "", err
	}
	c := rec.Isolation
	switch {
	case c == nil:
		return "", "", fmt.Errorf("%w: the isolated copy of session %s was removed at its final end", errIsolationCopyUnusable, rec.SessionID)
	case !c.Bound():
		return "", "", fmt.Errorf("%w: the isolated copy of session %s has not been created", errIsolationCopyUnusable, rec.SessionID)
	case c.Survivor():
		return "", "", fmt.Errorf("%w: only part of the isolated copy of session %s is left", errIsolationCopyUnusable, rec.SessionID)
	}
	return c.Path, c.SourceRepo, nil
}

// withIsolationTurnRoot puts the copy a steered turn roots in onto its ctx
// (FR-010) through the resolver's copy override. Every steered turn body
// passes here (steer_turn_body.go::runSteeredTurnBodyInner).
func (al *AgentLoop) withIsolationTurnRoot(ctx context.Context, rec *session.LifecycleRecord) (context.Context, error) {
	if rec == nil {
		return ctx, nil
	}
	return al.withIsolationTurnRootFor(ctx, rec.SessionID)
}

// withIsolationTurnRootFor is withIsolationTurnRoot for the session with
// this id: only the id is needed to find and check its copy.
func (al *AgentLoop) withIsolationTurnRootFor(ctx context.Context, sessionID string) (context.Context, error) {
	root, sourceRepo, err := al.isolationTurnRoot(sessionID)
	if err != nil {
		return ctx, err
	}
	if root == "" {
		return ctx, nil
	}
	// FR-029: a turn never runs in a copy whose .git stopped being a plain
	// folder of its own, nor in one that could not be checked. Only the turn
	// is refused: the copy, its branch and its record stay as they are. The
	// end-of-copy check before the source fetches runs in addition.
	if _, statErr := os.Lstat(root); errors.Is(statErr, os.ErrNotExist) {
		return ctx, &isolationTurnRefusalError{text: fmt.Sprintf("%s: its isolated copy at %s is missing. Delegate new work instead.", isolationTurnRefusedOpening, root), cause: statErr}
	}
	projectObjects, verr := gitevidence.VerifiedProjectObjectsDir(root, sourceRepo)
	if verr != nil {
		return ctx, &isolationTurnRefusalError{text: isolationUnsafeCopyText(isolationTurnRefusedOpening, root, verr), cause: verr}
	}
	// The project objects folder the check just compared is the one folder
	// of the project the turn's children may read (FR-008); it is set only
	// here, after the check passed, with the value the check used.
	linkRoot, lerr := gitevidence.ProjectLinkRoot(sourceRepo, projectObjects)
	if lerr != nil {
		return ctx, &isolationTurnRefusalError{text: isolationUnsafeCopyText(isolationTurnRefusedOpening, root, lerr), cause: lerr}
	}
	ctx = withIsolationCopySource(ctx, sourceRepo)
	ctx = tools.WithIsolationProjectObjectsDir(ctx, projectObjects, linkRoot)
	return WithIsolationCopyWorkDirOverride(ctx, root), nil
}

// goalCopyContext puts the isolated copy a goal is judged in onto ctx
// (#1979 FR-032): for a goal-scope adjudication, the copy of the goal's
// session, its own or the nearest ancestor's, with the same checks a turn
// gets (withIsolationTurnRoot). A goal without a copy keeps ctx as it is.
// An error means the copy applies but cannot be used: the goal's evidence
// is in it, so nothing may be judged elsewhere.
func (al *AgentLoop) goalCopyContext(ctx context.Context, in JudgeCriteriaInput) (context.Context, error) {
	sessionID := strings.TrimSpace(in.GoalSessionID)
	if in.Scope != task.VerdictScopeGoal || sessionID == "" {
		return ctx, nil
	}
	copyCtx, err := al.withIsolationTurnRootFor(ctx, sessionID)
	if err != nil {
		return ctx, fmt.Errorf("the helper's isolated copy could not be used to check the goal: %w", err)
	}
	return copyCtx, nil
}

// The two openings of the unsafe-copy refusal (spec FR-029, D-A5): at
// admission, and before any later turn (an outside program's first or
// resumed start included).
const (
	isolationAdmissionRefusedOpening = "The helper could not start"
	isolationTurnRefusedOpening      = "The helper's turn was refused"
)

// isolationUnsafeCopyText is the exact unsafe-copy refusal (spec FR-029,
// D-A5): the copy at path failed the check, or the check could not decide;
// the reason is only the observed cause.
func isolationUnsafeCopyText(opening, path string, verr error) string {
	return fmt.Sprintf("%s: its isolated copy at %s could not be checked safely (%s). The copy stays at %s. Delegate new work instead.",
		opening, path, gitevidence.PlainCopyProblem(verr), path)
}

// isolationTurnRefusalError is a refused turn whose text is the exact sentence the
// person sees; it is an errIsolationCopyUnusable. Its text is Omnipus-authored,
// so it also unwraps to a curatedTurnError: the parent's hand-back shows the
// sentence as written instead of the generic turn-failure text.
type isolationTurnRefusalError struct {
	text  string
	cause error
}

func (e *isolationTurnRefusalError) Error() string { return e.text }

func (e *isolationTurnRefusalError) Is(target error) bool { return target == errIsolationCopyUnusable }

func (e *isolationTurnRefusalError) Unwrap() []error {
	curated := &curatedTurnError{text: e.text}
	if e.cause == nil {
		return []error{curated}
	}
	return []error{e.cause, curated}
}

// callerIsolationCopy is the copy the delegating session works in, for R5:
// its own or an inherited one. A recorded but unusable copy still counts.
func (al *AgentLoop) callerIsolationCopy(steeringSessionID string) (string, error) {
	rec, found, err := al.nearestIsolationRecord(steeringSessionID)
	if err != nil || !found || rec.Isolation == nil {
		return "", err
	}
	if path := rec.Isolation.Path; path != "" {
		return path, nil
	}
	return isolationCopyDir(omnipusHome(), rec.WorkspaceID, rec.SessionID), nil
}

// checkIsolationPreLaunch runs R1-R7 and R9 for a steered delegate launch
// before any record exists (FR-004). The refusal is the exact text, with no
// child session left behind.
func (l *SteerLauncher) checkIsolationPreLaunch(req steer.LaunchRequest, childID, workspaceID string, is3P bool) error {
	if req.Isolation == nil {
		return nil
	}
	if req.Origin.Kind != steer.OriginKindDelegate {
		return fmt.Errorf("steer: launch: %w: isolation is accepted on a delegate run only", steer.ErrInvalidEdge)
	}
	callerCopy, err := l.al.callerIsolationCopy(req.SteeringSessionID)
	if err != nil {
		return fmt.Errorf("steer: launch: %w: %w", steer.ErrStoreWrite, err)
	}
	_, fail := runIsolationChecks(isolationCheckInput{
		home: omnipusHome(), workspaceID: workspaceID, given: req.Isolation.Repo,
		branch: gitevidence.ChildCopyBranch(childID), helper: l.al.isolationHelperName(req.TargetAgentID, is3P),
		callerCopy: callerCopy, checkBranch: true,
	})
	if fail != nil {
		return &tools.DelegateIsolationRefusalError{Text: fail.refusal}
	}
	return nil
}

// isolationAdmissionOutcome is the result of an isolated admission. The
// zero value means admitted; a non-empty text is a deferred outcome
// (D-A1..D-A4): the session ends stopped with that text. cause is the
// underlying failure, when there was one, carried to the caller's error.
type isolationAdmissionOutcome struct {
	text  string
	cause error
}

func (o isolationAdmissionOutcome) stopped() bool { return o.text != "" }

// withCause attaches the underlying failure so the caller's error carries it.
func (o isolationAdmissionOutcome) withCause(err error) isolationAdmissionOutcome {
	o.cause = err
	return o
}

// Endings of a D-A1 outcome (spec D-A1 reason list): a reason that does
// not go away by itself asks for a fix (or a delegation without isolation);
// every other reason, where a retry can help, says "delegate again".
const (
	isolationEndingFix   = "Nothing was delegated. Fix this first, or delegate without isolation."
	isolationEndingRetry = "Nothing was delegated; delegate again."
)

// admissionRulesOutcome is the D-A1 outcome for a reason that asks for a
// fix first.
func admissionRulesOutcome(repo, reason string) isolationAdmissionOutcome {
	return isolationAdmissionOutcome{text: fmt.Sprintf(
		"The helper could not start: %s no longer meets the isolation rules (%s). %s", repo, reason, isolationEndingFix)}
}

// admissionRetryOutcome is the D-A1 outcome for a reason where delegating
// again can help.
func admissionRetryOutcome(repo, reason string) isolationAdmissionOutcome {
	return isolationAdmissionOutcome{text: fmt.Sprintf(
		"The helper could not start: %s no longer meets the isolation rules (%s). %s", repo, reason, isolationEndingRetry)}
}

// admissionCheckOutcome is the D-A1 outcome of a failed shared check.
func admissionCheckOutcome(repo string, fail *isolationCheckFailure) isolationAdmissionOutcome {
	if fail.retry {
		return admissionRetryOutcome(repo, fail.reason)
	}
	return admissionRulesOutcome(repo, fail.reason)
}

// admitIsolationCopy settles an isolated child's copy at admission, after
// the session won its slot and before its first turn (FR-009). It returns a
// deferred outcome when admission must stop the session, or an error when
// the record could not be read or written before any copy existed.
func (al *AgentLoop) admitIsolationCopy(ctx context.Context, rec *session.LifecycleRecord, claim executionClaim) (isolationAdmissionOutcome, error) {
	c := rec.Isolation
	home := omnipusHome()
	repo := filepath.ToSlash(filepath.Clean(c.Repo))
	if !isolationAgentStillMember(home, rec.AgentID, rec.WorkspaceID) {
		// FR-037: authority is re-checked at the actual start.
		return admissionRulesOutcome(repo, "the helper's agent is no longer a member of this workspace"), nil
	}
	callerCopy, err := al.callerIsolationCopy(rec.SteeringSessionID())
	if err != nil {
		return isolationAdmissionOutcome{}, err
	}
	copyDir := isolationCopyDir(home, rec.WorkspaceID, rec.SessionID)
	branch := gitevidence.ChildCopyBranch(rec.SessionID)
	in := isolationCheckInput{
		home: home, workspaceID: rec.WorkspaceID, given: c.Repo, branch: branch,
		helper: al.isolationHelperName(rec.AgentID, rec.Is3P), callerCopy: callerCopy,
	}
	if c.Bound() {
		return al.continueIsolationBinding(rec, in, repo, claim)
	}
	src, fail := runIsolationChecks(in)
	if fail != nil {
		return admissionCheckOutcome(repo, fail), nil
	}
	if c.SourceRepo != "" && resolvedOrLexical(c.SourceRepo) != resolvedOrLexical(src.topLevel) {
		return admissionRetryOutcome(repo, "it is no longer the repository recorded for this helper"), nil
	}
	_, statErr := os.Lstat(copyDir)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return admissionRetryOutcome(repo, "its earlier isolated copy at "+copyDir+" could not be checked").withCause(statErr), nil
	}
	if statErr == nil {
		// A copy of its own at this session's copy place that fails the
		// unsafe-copy check is kept untouched (D-A5), never taken over.
		if unsafe, refused := isolationUnsafeRecovery(rec, src.topLevel, copyDir); refused {
			return unsafe, nil
		}
		ok, verifyErr := gitevidence.VerifyRecoveryCandidate(copyDir, src.topLevel, branch)
		if verifyErr != nil {
			return admissionRetryOutcome(repo, "its earlier isolated copy at "+copyDir+" could not be checked").withCause(verifyErr), nil
		}
		if ok {
			return al.adoptIsolationLeftover(rec, src, copyDir, branch, claim)
		}
		// Not this session's own leftover: it is never removed or reused.
		return admissionRulesOutcome(repo, "a folder it cannot take over as its isolated copy is already at "+copyDir), nil
	}
	// First creation: the branch-collision rule applies (FR-009, FR-037).
	in.checkBranch = true
	if _, fail := runIsolationChecks(in); fail != nil {
		return admissionCheckOutcome(repo, fail), nil
	}
	return al.createIsolationCopy(ctx, rec, src, repo, copyDir, branch, claim)
}

func (al *AgentLoop) continueIsolationBinding(rec *session.LifecycleRecord, in isolationCheckInput, repo string, claim executionClaim) (isolationAdmissionOutcome, error) {
	c := rec.Isolation
	if c.Survivor() {
		return admissionRetryOutcome(repo, "only part of its isolated copy is left"), nil
	}
	src, fail := runIsolationChecks(in)
	if fail != nil {
		return admissionCheckOutcome(repo, fail), nil
	}
	if resolvedOrLexical(c.SourceRepo) != resolvedOrLexical(src.topLevel) {
		return admissionRetryOutcome(repo, "it is no longer the repository this helper's copy was made from"), nil
	}
	// A copy folder that is gone is D-A1, not the unsafe-copy refusal: no
	// copy stays to name.
	if _, statErr := os.Lstat(c.Path); errors.Is(statErr, os.ErrNotExist) {
		return admissionRetryOutcome(repo, "its isolated copy at "+c.Path+" is missing or no longer a checkout of it").withCause(statErr), nil
	}
	// The copy must still be a folder with a plain .git of its own; it is
	// read from the file system only, never with git.
	if unsafe, ok := isolationUnsafeAtAdmission(rec, src.topLevel, c.Path); !ok {
		return unsafe, nil
	}
	return isolationAdmissionOutcome{}, al.mutateIsolationAdmission(rec, claim, "continue", func(cur *session.IsolationCopy) { cur.AdmissionOutcome = "" })
}

// isolationUnsafeRecovery applies D-A5 to a recovery copy: a real folder
// at the session's own copy place, with a .git entry of its own, that the
// unsafe-copy check finds unsafe or cannot decide on. Anything else is left
// to the recovery-candidate rules (VerifyRecoveryCandidate): a folder that
// is no copy (no .git, or a link in its place) cannot be taken over.
func isolationUnsafeRecovery(rec *session.LifecycleRecord, sourceRepo, copyDir string) (isolationAdmissionOutcome, bool) {
	info, err := os.Lstat(copyDir)
	if err != nil || !info.IsDir() {
		return isolationAdmissionOutcome{}, false
	}
	if _, err = os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
		return isolationAdmissionOutcome{}, false
	}
	unsafe, ok := isolationUnsafeAtAdmission(rec, sourceRepo, copyDir)
	return unsafe, !ok
}

// isolationUnsafeAtAdmission is the unsafe-copy check of an admission
// (FR-029): ok when copyDir is a folder with a plain .git of its own, read
// from the file system only, never with git. Otherwise the outcome refuses
// with the copy kept untouched: D-A5 for a native helper, and the turn
// text for an outside program, whose first or resumed start is its turn.
func isolationUnsafeAtAdmission(rec *session.LifecycleRecord, sourceRepo, copyDir string) (isolationAdmissionOutcome, bool) {
	verifyErr := gitevidence.VerifyCopyGitDir(copyDir, sourceRepo)
	if verifyErr == nil {
		return isolationAdmissionOutcome{}, true
	}
	opening := isolationAdmissionRefusedOpening
	if rec.Is3P {
		opening = isolationTurnRefusedOpening
	}
	return isolationAdmissionOutcome{text: isolationUnsafeCopyText(opening, copyDir, verifyErr), cause: verifyErr}, false
}
func (al *AgentLoop) adoptIsolationLeftover(rec *session.LifecycleRecord, src isolationSource, copyDir, branch string, claim executionClaim) (isolationAdmissionOutcome, error) {
	if !isFullCommitIDString(rec.Isolation.BaseCommit) {
		return isolationAdmissionOutcome{text: fmt.Sprintf(
			"The helper could not start: its earlier isolated copy has no recorded starting point, so it cannot be taken over safely. The copy stays at %s; merge or remove it by hand.", copyDir)}, nil
	}
	if err := al.bindIsolationCopy(rec, src, copyDir, branch, claim); err != nil {
		// The adopted leftover is not this admission's own creation: the
		// narrow rule never removes it (FR-030).
		return isolationAdmissionOutcome{text: fmt.Sprintf(
			"The helper's isolated copy could not be recorded; it stays at %s. Remove it by hand when you no longer need it.", copyDir)}.withCause(err), nil
	}
	return isolationAdmissionOutcome{}, nil
}

func (al *AgentLoop) createIsolationCopy(ctx context.Context, rec *session.LifecycleRecord, src isolationSource, repo, copyDir, branch string, claim executionClaim) (isolationAdmissionOutcome, error) {
	base := rec.Isolation.BaseCommit
	if base == "" {
		base = src.base
	}
	// FR-037: the base is on the record before any copy exists.
	if err := al.mutateIsolationAdmission(rec, claim, "base", func(cur *session.IsolationCopy) {
		if cur.BaseCommit == "" {
			cur.BaseCommit = base
		}
		if cur.SourceRepo == "" {
			cur.SourceRepo = src.topLevel
		}
	}); err != nil {
		return isolationAdmissionOutcome{}, err
	}
	if createErr := isolationCreateCopy(ctx, src.topLevel, copyDir, branch, base); createErr != nil {
		if errors.Is(createErr, gitevidence.ErrCopyFolderExists) {
			// The folder is not this admission's creation: it is never removed.
			return admissionRulesOutcome(repo, "a folder it cannot take over as its isolated copy is already at "+copyDir).withCause(createErr), nil
		}
		if ctx.Err() != nil {
			// A Stop cancelled the creation: its owner lands the Stop; this
			// admission's own partial copy is removed.
			left, settleErr := isolationSettleCopy(copyDir)
			return isolationAdmissionOutcome{}, al.stoppedDuringCreation(rec, left, errors.Join(createErr, settleErr))
		}
		text := fmt.Sprintf("The isolated copy of %s could not be created: %q. The helper stopped before starting; nothing was delegated.", repo, gitOutput(createErr))
		left, settleErr := isolationSettleCopy(copyDir)
		if !left.Empty() {
			text += fmt.Sprintf(" Some partial files remain at %s; remove them by hand when you no longer need them.", left.Folder)
		}
		return isolationAdmissionOutcome{text: text, cause: errors.Join(createErr, settleErr)}, nil
	}
	// As with a recovery candidate, refuse an unsafe checkout before binding
	// it. End-of-run settlement only processes bound copies; a later check
	// must not remove or hand over a copy refused here (D-A5).
	if unsafe, ok := isolationUnsafeAtAdmission(rec, src.topLevel, copyDir); !ok {
		return unsafe, nil
	}
	bindErr := al.bindIsolationCopy(rec, src, copyDir, branch, claim)
	if bindErr == nil {
		return isolationAdmissionOutcome{}, nil
	}
	left, settleErr := isolationSettleCopy(copyDir)
	if errors.Is(bindErr, errIsolationStopDuringCreation) {
		return isolationAdmissionOutcome{}, al.stoppedDuringCreation(rec, left, settleErr)
	}
	cause := errors.Join(bindErr, settleErr)
	if !left.Empty() {
		return isolationAdmissionOutcome{cause: cause, text: fmt.Sprintf(
			"The helper's isolated copy could not be recorded; it stays at %s. Remove it by hand when you no longer need it.", copyDir)}, nil
	}
	return isolationAdmissionOutcome{cause: cause, text: "The helper's isolated copy could not be recorded, so it was removed and the helper stopped; delegate again."}, nil
}

var errIsolationStopDuringCreation = errors.New("isolated copy: a Stop landed during creation")

// stoppedDuringCreation records what is left after a Stop that arrived while
// the copy was being created (FR-030) and returns the settled-dispatch
// error. The Stop itself owns the landing; cause carries any clean-up or
// creation failure.
func (al *AgentLoop) stoppedDuringCreation(rec *session.LifecycleRecord, left gitevidence.AdmissionLeftover, cause error) error {
	text := "The helper was stopped while its isolated copy was being created; the copy was removed."
	if !left.Empty() {
		text = fmt.Sprintf("The helper was stopped while its isolated copy was being created; part of the copy remains at %s.", left.Folder)
	}
	recordErr := al.mutateIsolationOutcome(rec.SessionID, rec.Generation, text)
	if joined := errors.Join(cause, recordErr); joined != nil {
		return fmt.Errorf("%w: %s: %w", steer.ErrDispatchCancelled, text, joined)
	}
	return fmt.Errorf("%w: %s", steer.ErrDispatchCancelled, text)
}

var errIsolationAdmissionSuperseded = errors.New("isolated copy: admission no longer owns the session")

// mutateIsolationAdmission changes the record's copy bookkeeping only while
// this admission still owns the session.
func (al *AgentLoop) mutateIsolationAdmission(rec *session.LifecycleRecord, claim executionClaim, stage string, change func(*session.IsolationCopy)) error {
	return al.GetSessionLifecycleStore().Mutate(rec.SessionID, func(cur *session.LifecycleRecord) error {
		if cur == nil || cur.Generation != rec.Generation || !claim.matches(cur) || cur.Isolation == nil {
			return errIsolationAdmissionSuperseded
		}
		if isolationRecordWriteFault != nil {
			if err := isolationRecordWriteFault(stage); err != nil {
				return err
			}
		}
		change(cur.Isolation)
		return nil
	})
}

// bindIsolationCopy records the binding. A Stop fence on the current
// generation means the Stop landed during creation: no binding is written.
func (al *AgentLoop) bindIsolationCopy(rec *session.LifecycleRecord, src isolationSource, copyDir, branch string, claim executionClaim) error {
	now := time.Now().UTC()
	return al.GetSessionLifecycleStore().Mutate(rec.SessionID, func(cur *session.LifecycleRecord) error {
		if cur == nil || cur.Generation != rec.Generation || !claim.matches(cur) || cur.Isolation == nil {
			return errIsolationAdmissionSuperseded
		}
		if (cur.Stop != nil && cur.Stop.Generation == cur.Generation) || cur.State == session.LifecycleStopped {
			return errIsolationStopDuringCreation
		}
		if isolationRecordWriteFault != nil {
			if err := isolationRecordWriteFault("bind"); err != nil {
				return err
			}
		}
		if cur.Isolation.SourceRepo == "" {
			cur.Isolation.SourceRepo = src.topLevel
		}
		cur.Isolation.Path, cur.Isolation.Branch, cur.Isolation.BoundAt = copyDir, branch, &now
		cur.Isolation.AdmissionOutcome = ""
		return nil
	})
}

// mutateIsolationOutcome records the deferred outcome text on the record so
// status repeats it.
func (al *AgentLoop) mutateIsolationOutcome(sessionID string, generation int, text string) error {
	return al.GetSessionLifecycleStore().Mutate(sessionID, func(cur *session.LifecycleRecord) error {
		if cur == nil || cur.Generation != generation || cur.Isolation == nil {
			return errIsolationAdmissionSuperseded
		}
		cur.Isolation.AdmissionOutcome = text
		return nil
	})
}

// stopForIsolationAdmission ends the session stopped with the deferred
// outcome (FR-030): the text goes on the record for status, the stop lands
// through the same fence-less landing a never-ran Stop uses, and the caller
// receives the outcome. The caller has already released the slot.
func (al *AgentLoop) stopForIsolationAdmission(rec *session.LifecycleRecord, outcome isolationAdmissionOutcome) error {
	var errs []error
	if outcome.cause != nil {
		errs = append(errs, outcome.cause)
	}
	if err := al.mutateIsolationOutcome(rec.SessionID, rec.Generation, outcome.text); err != nil {
		errs = append(errs, err)
	}
	// A Stop accepted meanwhile is landed by its own owner (the execution
	// disposition); this landing only ends a session nobody stopped.
	cur, loadErr := al.GetSessionLifecycleStore().Load(rec.SessionID)
	switch {
	case loadErr != nil:
		errs = append(errs, loadErr)
	case cur.Generation != rec.Generation, cur.State == session.LifecycleStopped,
		cur.Stop != nil && cur.Stop.Generation == cur.Generation:
	default:
		if err := al.landSteeredStopReport(context.Background(), rec.SessionID, rec.Generation, ""); err != nil {
			errs = append(errs, err)
		}
	}
	stopped := &tools.DelegateAdmissionStoppedError{Text: outcome.text}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w: %w", steer.ErrDispatchCancelled, stopped, errors.Join(errs...))
	}
	return fmt.Errorf("%w: %w", steer.ErrDispatchCancelled, stopped)
}

// isolationAgentStillMember re-checks, at the actual start, that the child's
// agent still belongs to the workspace its copy is in (FR-037).
func isolationAgentStillMember(home, agentID, workspaceID string) bool {
	if strings.TrimSpace(workspaceID) == "" {
		return false
	}
	resolved, ok := workspace.FindForAgentPreferring(home, agentID, workspaceID)
	return ok && resolved == workspaceID
}

// gitOutput is git's own output from a failed engine command, or the plain
// error text when git gave none. The SHA-256 guard in CreateChildCopy, which
// R11 normally answers first, gets the R11 reason.
func gitOutput(err error) string {
	if errors.Is(err, gitevidence.ErrSHA256Repository) {
		return "the project uses a git storage option (objectformat) that isolated copies do not support yet"
	}
	return gitevidence.PlainReason(err)
}

func isFullCommitIDString(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// isolationStopNoticeLine is the stop notice sentence naming a kept copy
// (FR-015): every Stop keeps a bound copy, so every stop notice of a session
// with an intact binding names it. Before the end-of-run fetch the branch
// exists only in the copy, so only the folder is named; after an earlier
// successful fetch the folder and the branch, and nothing about that
// earlier round's work (the hand-back said it); after a failed fetch the
// folder and the reason. "" for a session without an intact binding.
func isolationStopNoticeLine(rec *session.LifecycleRecord) string {
	if rec == nil || !rec.Isolation.Bound() || rec.Isolation.Survivor() {
		return ""
	}
	c := rec.Isolation
	switch {
	case c.EndUnsettled():
		// A run end marked the copy and no result followed: only the folder.
		return fmt.Sprintf(" Its isolated copy is kept for when it resumes: folder %s. Nothing was merged.", c.Path)
	case c.BranchFetched:
		return fmt.Sprintf(" Its isolated copy is kept for when it resumes: folder %s, branch %s in %s. Nothing was merged.",
			c.Path, c.Branch, c.Repo)
	case c.FetchFailure != "":
		return fmt.Sprintf(" Its isolated copy is kept for when it resumes: folder %s. Its work could not be brought into the project: %s. Nothing was merged.",
			c.Path, c.FetchFailure)
	default:
		return fmt.Sprintf(" Its isolated copy is kept for when it resumes: folder %s. Nothing was merged.", c.Path)
	}
}

// isolationCopyContext is the context the copy step runs under: a claimed
// Stop (graceful interrupt) or a hard abort of the registered turn cancels
// it. release ends the watcher.
func isolationCopyContext(ts *turnState) (ctx context.Context, release func()) {
	ctx, cancel := context.WithCancel(context.Background())
	ts.setTurnCancel(cancel) // runTurn installs its own later
	wake := ts.cancelWake()
	go func() {
		select {
		case <-wake:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// firstUnboundIsolationAdmission distinguishes a new checkout from revival.
// A Stopped helper can be revived with the same generation and a cleared
// execution ID, even if its first copy never bound. The existing Stop ledger
// remembers both a landed Stop and an in-flight Stop superseded by revival.
func firstUnboundIsolationAdmission(lifecycle *session.LifecycleStore, rec *session.LifecycleRecord, reserved bool) (bool, error) {
	if rec.Isolation == nil || rec.Isolation.Bound() || rec.ResumedFrom != "" || (!reserved && rec.ExecutionID != nil) {
		return false, nil
	}
	stops, err := lifecycle.ListStoppedTransitions(rec.SessionID)
	if err != nil || len(stops) != 0 {
		return false, err
	}
	effects, err := lifecycle.AcceptedStopEffects(rec.SessionID)
	return err == nil && len(effects) == 0, err
}

// firstIsolationDispatchError carries the exact D-A1–D-A5 text separately
// from errors that belong in diagnostics, not the parent's final message.
type firstIsolationDispatchError struct {
	outcome isolationAdmissionOutcome
}

func (r *firstIsolationDispatchError) Error() string { return r.outcome.text }
func (r *firstIsolationDispatchError) Unwrap() error { return r.outcome.cause }

func (al *AgentLoop) saveFirstIsolationRefusal(claim executionClaim, text string) error {
	return al.GetSessionLifecycleStore().Mutate(claim.SessionID, func(cur *session.LifecycleRecord) error {
		if !claim.matches(cur) || cur.Terminal() || cur.Stopped() {
			return errIsolationAdmissionSuperseded
		}
		if cur.Isolation == nil {
			return fmt.Errorf("isolated copy: cannot record the admission outcome without an isolation record")
		}
		cur.Isolation.AdmissionOutcome = text
		return nil
	})
}

// admitIsolationAfterRegistration runs before the running write. The registered
// turn lets Stop cancel the copy step, and the disposition releases the slot
// and lands any accepted Stop if admission cannot start the turn.
func (al *AgentLoop) admitIsolationAfterRegistration(rec *session.LifecycleRecord, claim executionClaim, ts *turnState, firstCopy bool) error {
	ctx, release := isolationCopyContext(ts)
	outcome, err := al.admitIsolationCopy(ctx, rec, claim)
	release()
	if err == nil && !outcome.stopped() {
		return nil
	}
	al.finishRefusedSteeredTurnBody(ts)
	finishErr := al.finishExecutionDisposition(ts.opts.executionDisposition)
	if err != nil {
		return errors.Join(fmt.Errorf("steer: dispatch: isolated copy: %w", err), finishErr)
	}
	if firstCopy {
		return errors.Join(&firstIsolationDispatchError{outcome: outcome}, finishErr)
	}
	return errors.Join(al.stopForIsolationAdmission(rec, outcome), finishErr)
}
