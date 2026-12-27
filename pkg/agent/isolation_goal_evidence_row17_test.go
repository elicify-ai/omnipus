// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 spec row 17 (TestGoalEvidenceReadsIsolatedCopy): for a goal-bearing
// isolated child the machine acceptance criteria and the verifier's diff
// evidence resolve against the child's copy at the saved base — never the
// shared folder — while a non-isolated goal is judged against the shared
// folder exactly as today.
//
// Oracles (spec "delegation-isolated-workspace-spec.md"):
//   - FR-032; scenario "Goal evidence reads the isolated copy" (the shared
//     folder holds a different file at the same relative path; the
//     evidence, the machine checks and the verifier read the copy at the
//     saved base).
//   - Test Implementation Order row 17: "Criteria, machine check and
//     verifier resolve the copy at the saved base; conflicting
//     shared-folder artifact cannot pass".
//
// Deliberate gap (recorded, not hidden): the prose verifier's model call
// (runVerifierAdjudication) is out of scope here — these rows drive the
// model-free seams the adjudication is built from: the machine-check rung
// (real bash machinery, no LLM) and the verifier's diff-evidence feed.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const geRow17WSID = "01JXGOALROW17WS00000000001"

// geRow17Git is this file's own git runner (real git, isolated config).
func geRow17Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func geRow17WriteTeam(t *testing.T, home string, members ...string) {
	t.Helper()
	quoted := make([]string, 0, len(members))
	for _, m := range members {
		quoted = append(quoted, `"`+m+`"`)
	}
	body := `{"id":"` + geRow17WSID + `","is_default":true,"core_team":[` + strings.Join(quoted, ",") + `]}`
	if err := os.WriteFile(filepath.Join(home, "workspaces", geRow17WSID+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// geRow17Provider is the native provider stub for the child's one turn.
type geRow17Provider struct {
	// script, when set, answers a call; a nil answer falls through to the stub.
	script func([]providers.Message, []providers.ToolDefinition) *providers.LLMResponse
}

func (p *geRow17Provider) Chat(
	_ context.Context, msgs []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	if p.script != nil {
		if res := p.script(msgs, defs); res != nil {
			return res, nil
		}
	}
	return &providers.LLMResponse{Content: "ge17 stub"}, nil
}

func (p *geRow17Provider) GetDefaultModel() string { return "ge17-stub-model" }

type geRow17Fixture struct {
	al      *AgentLoop
	l       *SteerLauncher
	home    string
	work    string
	proj    string
	head    string
	steerer string
	prov    *geRow17Provider
}

// geRow17Loop builds one real loop over a fresh OMNIPUS_HOME: workspace with
// the test agent as its only member, an Omnipus-managed evidence repo in
// work/ carrying a tracked report.txt, and the project repository under
// work/proj whose HEAD is the saved base.
func geRow17Loop(t *testing.T) *geRow17Fixture {
	t.Helper()
	return geRow17LoopWith(t)
}

// geRow17LoopWith is geRow17Loop with further configured agents.
func geRow17LoopWith(t *testing.T, more ...config.AgentConfig) *geRow17Fixture {
	t.Helper()
	home := seedWorkspaceGraph(t, geRow17WSID, true, []graphEdge{
		edge(testDefaultAgentID, testDefaultAgentID, nil, nil),
	})
	geRow17WriteTeam(t, home, testDefaultAgentID)

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              home,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: append([]config.AgentConfig{{ID: testDefaultAgentID, Home: home}}, more...),
		},
	}
	prov := &geRow17Provider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), prov)
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	inbox := session.NewMessageInboxStore(filepath.Join(home, "session_messages"))
	al.SetSessionMessagingStores(inbox, lifecycle)
	epochDir := filepath.Join(home, "boot_epoch")
	if err := os.MkdirAll(epochDir, 0o700); err != nil {
		t.Fatalf("create boot epoch dir: %v", err)
	}
	boot := session.NewBootEpochStore(epochDir)
	if _, err := boot.Mint(); err != nil {
		t.Fatalf("mint boot epoch: %v", err)
	}
	al.SetBootEpochStore(boot)
	t.Cleanup(func() { al.Close() })

	mia, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}
	allowBashPolicy(mia)

	work, err := workspace.EnsureWorkDir(home, geRow17WSID)
	if err != nil {
		t.Fatalf("EnsureWorkDir: %v", err)
	}
	// The evidence repo tracks report.txt so the shared folder can carry a
	// CONFLICTING uncommitted change later (the scenario's discriminating
	// artifact).
	if err := os.WriteFile(filepath.Join(work, "report.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, work, "add", "-A")
	geRow17Git(t, work, "commit", "-q", "-m", "report")

	proj := filepath.Join(work, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, proj, "init", "-q", "-b", "main")
	geRow17Git(t, proj, "config", "user.name", "t")
	geRow17Git(t, proj, "config", "user.email", "t@example.invalid")
	if err := os.WriteFile(filepath.Join(proj, "readme.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, proj, "add", "-A")
	geRow17Git(t, proj, "commit", "-q", "-m", "readme")
	head := geRow17Git(t, proj, "rev-parse", "HEAD")

	return &geRow17Fixture{
		al: al, l: NewSteerLauncher(al), home: home, work: work, proj: proj, head: head, prov: prov,
		steerer: newTestSteeringSessionOwnedBy(t, al, geRow17WSID, testDefaultAgentID),
	}
}

// admitIsolatedChild delegates work/proj with isolation through the real
// launch/admission path, waits the first turn out, and returns the child's
// session id and copy folder.
func (f *geRow17Fixture) admitIsolatedChild(t *testing.T) (string, string) {
	t.Helper()
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              "produce the artifact in your copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-ge17"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	rec, err := f.al.GetSessionLifecycleStore().Load(res.SessionID)
	if err != nil {
		t.Fatalf("Load(%s): %v", res.SessionID, err)
	}
	if rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.BaseCommit != f.head {
		t.Fatalf("bound isolation = %+v, want path/branch bound at base %s", rec.Isolation, f.head)
	}
	return res.SessionID, rec.Isolation.Path
}

// geRow17GoalInput is the goal-scope adjudication input for the child.
func geRow17GoalInput(sessionID string) JudgeCriteriaInput {
	return JudgeCriteriaInput{
		Scope:           task.VerdictScopeGoal,
		GoalSessionID:   sessionID,
		WorkspaceID:     geRow17WSID,
		AssigneeAgentID: testDefaultAgentID,
		Criteria: []task.AcceptanceCriterion{
			machineCriterion("ge17-copy-artifact", "grep -qx from-copy report.txt", 0),
		},
		Attempt: 1,
	}
}

// TestGoalEvidenceReadsIsolatedCopy (spec row 17): the machine acceptance
// criterion passes by reading the COPY at the saved base; the conflicting
// shared-folder artifact at the same relative path cannot pass or fail it.
func TestGoalEvidenceReadsIsolatedCopy(t *testing.T) {
	f := geRow17Loop(t)
	childID, copyDir := f.admitIsolatedChild(t)

	// The child's work: its artifact exists only inside its copy.
	if err := os.WriteFile(filepath.Join(copyDir, "report.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, copyDir, "add", "-A")
	geRow17Git(t, copyDir, "commit", "-q", "-m", "artifact")

	// The shared folder holds a DIFFERENT file at the same relative path.
	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-shared"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := f.al.JudgeCriteria(context.Background(), geRow17GoalInput(childID))
	if result.Unavailable {
		t.Fatalf("adjudication unavailable (%s): the machine-check rung must run without a model (FR-032)", result.Reason)
	}
	if result.Verdict == nil {
		t.Fatal("JudgeCriteria returned no verdict")
	}
	if !result.Verdict.Met {
		t.Fatalf("goal machine check met = false, per-criterion = %+v; FR-032: the criteria must resolve the "+
			"child's copy at the saved base (report.txt=from-copy), never the shared folder's conflicting from-shared file", result.Verdict.PerCriterion)
	}
	if len(result.Verdict.PerCriterion) != 1 || result.Verdict.PerCriterion[0].CriterionID != "ge17-copy-artifact" {
		t.Fatalf("per-criterion verdicts = %+v, want exactly the requested ge17-copy-artifact verdict", result.Verdict.PerCriterion)
	}
	if v := result.Verdict.PerCriterion[0]; !v.Met {
		t.Fatalf("criterion %s met = false (%s); the check must read the copy's from-copy artifact, not the shared folder", v.CriterionID, v.Reason)
	}
}

// TestGoalEvidenceReadsIsolatedCopy_SharedArtifactCannotPass is the negative
// half of row 17: a passing artifact in the shared folder cannot satisfy a
// criterion that fails inside the child's copy.
func TestGoalEvidenceReadsIsolatedCopy_SharedArtifactCannotPass(t *testing.T) {
	f := geRow17Loop(t)
	childID, copyDir := f.admitIsolatedChild(t)
	if err := os.WriteFile(filepath.Join(copyDir, "report.txt"), []byte("unfinished-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := f.al.JudgeCriteria(context.Background(), geRow17GoalInput(childID))
	if result.Unavailable || result.Verdict == nil {
		t.Fatalf("machine check returned no usable verdict: %+v", result)
	}
	if result.Verdict.Met {
		t.Fatalf("goal passed using the shared folder's artifact while the child's copy contains unfinished-copy; row 17 forbids a shared artifact from satisfying an isolated goal")
	}
	if len(result.Verdict.PerCriterion) != 1 || result.Verdict.PerCriterion[0].CriterionID != "ge17-copy-artifact" || result.Verdict.PerCriterion[0].Met {
		t.Fatalf("per-criterion verdicts = %+v, want exactly ge17-copy-artifact with met=false", result.Verdict.PerCriterion)
	}
}

// TestGoalEvidenceReadsIsolatedCopy_VerifierDiffEvidence proves the
// verifier's diff evidence feed resolves the copy at the saved base: the
// rendered evidence carries the copy's change and never the shared folder's
// conflicting change.
func TestGoalEvidenceReadsIsolatedCopy_VerifierDiffEvidence(t *testing.T) {
	f := geRow17Loop(t)
	childID, copyDir := f.admitIsolatedChild(t)

	if err := os.WriteFile(filepath.Join(copyDir, "report.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, copyDir, "add", "-A")
	geRow17Git(t, copyDir, "commit", "-q", "-m", "artifact")

	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-shared"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(childID))
	if !strings.Contains(diffText, "from-copy") {
		t.Fatalf("verifier diff evidence does not carry the copy's change (FR-032: the evidence reads the child's copy at the saved base); rendered=%q", diffText)
	}
	if strings.Contains(diffText, "from-shared") {
		t.Fatalf("verifier diff evidence carries the shared folder's conflicting change; a conflicting shared-folder artifact cannot be the evidence; rendered=%q", diffText)
	}
}

// TestGoalEvidenceReadsIsolatedCopy_NonIsolatedJudgedAgainstSharedFolder is
// the FR-032 control: an equivalent goal WITHOUT isolation is judged
// against the shared folder exactly as today — this row is green before and
// after the copy-aware change, and any change to it is a regression.
func TestGoalEvidenceReadsIsolatedCopy_NonIsolatedJudgedAgainstSharedFolder(t *testing.T) {
	f := geRow17Loop(t)
	// The non-isolated child's work lands in the shared folder.
	if err := os.WriteFile(filepath.Join(f.work, "report.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := f.al.JudgeCriteria(context.Background(), geRow17GoalInput(f.steerer))
	if result.Unavailable {
		t.Fatalf("adjudication unavailable (%s): the machine-check rung must run without a model", result.Reason)
	}
	if result.Verdict == nil {
		t.Fatal("non-isolated goal returned no verdict")
	}
	if !result.Verdict.Met {
		t.Fatalf("non-isolated goal machine check met = %+v, per-criterion = %+v; a non-isolated goal must be judged against the shared folder exactly as today", result.Verdict, result.Verdict.PerCriterion)
	}
	diffText, _ := f.al.resolveVerifierDiffText(geRow17GoalInput(f.steerer))
	if !strings.Contains(diffText, "from-copy") {
		t.Fatalf("non-isolated verifier diff evidence lost the shared folder's change (rendered=%q); today's resolution must be unchanged", diffText)
	}
}
