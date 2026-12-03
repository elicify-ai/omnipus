package agent

// S1 #1960 goal-path program origin (investigator report
// /workspace/logs/1960/goal-prov/report.md, S1 cd5092541), RED pack.
//
// Two gaps lose a helper goal's web/connector origin so connected programs
// are withheld from the goal's own machinery:
//
// F1 — goal machine check: goal_triggers.go::runGoalAdjudicationOutcome calls
// JudgeCriteria without any turn origin, and judge.go::runMachineCheck runs
// the assignee's bash from that bare judge context. programsForTurn (via
// tools.ToolTurnProvenance) sees unresolved, the token is withheld, and the
// check fails on the withheld notice ("could not be confirmed") — the ruled
// fix is JudgeCriteriaInput.CheckProvenance = goalWakeProvenance(sessionID,
// rec.GoalID) attached as the check's turn origin; a missing value stays
// unresolved.
//
// F2 — verdict-woken helper: the goal loop re-injects its continuation as a
// steered system wake stamped sender system:goal_loop (goalLoopFollowUpSenderID)
// and provenance goalWakeProvenance (goal_triggers.go::dispatchSteeredGoalFollowUp),
// but loop_inbound.go::processSteeredSystemWake adopts msg.Provenance only for
// a secret resume or the async:message_parent: prefix, so the woken helper
// turn runs unresolved. The ruled fix adds the goal-loop sender to that
// adoption condition.
//
// Oracle (behaviour, from the report — never from running the code): a
// web-origin helper goal whose [check:] runs a program command gets the token
// (the check writes 16, its evidence carries no "could not be confirmed", the
// verdict is met), and the helper turn woken by the verdict wake runs its
// command with the token (16, no notice). An empty lineage stays unresolved
// (notice, 0 — fail closed). A connector-origin helper keeps its connection
// notice (programs are off for telegram), never widening to the web rule. An
// idle parent woken by the goal verdict still gets the helper lineage (the
// landed 4A fix — a guard that must keep passing).
//
// Every row drives the real chain: real SteerLauncher launch with the goal
// authored through the production delegated-goal shape (LaunchRequest.Goal —
// create_task's validated criterion form; the launch creates, activates and
// GoalRef-stamps the record) and the saved lineage, the real idle-keeper wake
// (goalQuietWindowSettle → dispatchSteeredGoalFollowUp), the real steered-wake
// reconstruction, a real claim → deferred adjudication
// (redriveGoalAdjudication) → JudgeCriteria → runMachineCheck through the
// agent's real bash tool with the real connected token, and the real verdict
// wakes. Only the model edge is scripted (wu5ScriptedProvider; the judge's
// prose rung by capturingJudgeProvider, scripted per criterion from the
// record's own ids). The deferred-adjudication goroutine is joined through
// the existing goalDeferredAdjudicationDoneFn test seam.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goalCheckWithheldMarker is the stable fragment of programs'
// MsgWithheldUnresolved the report names ("could not be confirmed"); the
// goalCheckTelegramMarker fragment names the connection-specific notice the
// connector rows must keep.
const (
	goalCheckWithheldMarker = "could not be confirmed"
	goalCheckTelegramMarker = "programs are off for work that came from telegram"
)

// programsGoalPathFixture is the delegated-helper programs fixture (the
// parent-wake fixture's shape: chat steering parent, dev→dev delegation edge,
// telegram programs off, the connected github token) plus what the goal path
// needs: the Judge system agent (every row's launch goal carries a prose
// criterion, so the adjudication's prose rung runs and is where a machine
// check's evidence is rendered), a capturing judge provider, and the
// deferred-adjudication join seam. It is a separate function because
// programsParentWakeFixture's fixture config does not carry the judge agent
// and this RED pack must not edit existing test files.
func programsGoalPathFixture(t *testing.T) (*wu5Fixture, string, string, *capturingJudgeProvider, <-chan string) {
	t.Helper()
	stubMemory(t, false, true) // Control only the host-memory signal, not admission.
	judgeHome := t.TempDir()
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delegate"] = "allow"
		cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
		cfg.Performance = config.DefaultConfig().Performance
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
			ID:   string(coreagent.IDJudge),
			Name: "Judge",
			Type: config.AgentTypeSystem,
			Home: judgeHome,
		})
	})
	programsWireMessaging(t, f)
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al))
	require.NoError(t, workspace.SaveRecord(f.home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"dev", "mia"}}))
	require.NoError(t, workspace.SaveDelegation(f.home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "dev"}}))
	meta, err := f.al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "dev")
	require.NoError(t, err)
	sales := "sales"
	require.NoError(t, f.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &sales}))
	parent := meta.ID
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	inst, ok := f.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	inst.Provider = &programsHelperProvider{wu5ScriptedProvider: f.provider, parent: parent, work: work}

	// The goal trigger state is package-global (the standing keeper maps);
	// every row resets it like the goal-fixture tests do.
	resetGoalTriggerStateForTest()
	t.Cleanup(resetGoalTriggerStateForTest)

	// The judge's prose rung is scripted per row by programsGoalPathLaunch
	// (met for every prose criterion on that row's own goal record, keyed by
	// the record's criterion ids), so the row's machine check alone decides
	// the overall verdict.
	judge, ok := f.al.GetRegistry().GetAgent(string(coreagent.IDJudge))
	require.True(t, ok, "instrument: the fixture config carries the Judge system agent")
	capture := &capturingJudgeProvider{}
	judge.Provider = capture

	// Join the deferred-adjudication goroutine through its own test seam (the
	// dispatch is deliberately fire-and-forget; joining a proxy signal would
	// race the verdict's writes).
	adjudicated := make(chan string, 8)
	prevDone := goalDeferredAdjudicationDoneFn
	goalDeferredAdjudicationDoneFn = func(sessionID string) {
		adjudicated <- sessionID
	}
	t.Cleanup(func() { goalDeferredAdjudicationDoneFn = prevDone })

	return f, parent, work, capture, adjudicated
}

// programsGoalPathLaunch launches a real delegated helper whose saved lineage
// is `lineage` (a bare turn origin for the empty-lineage control) and whose
// goal is authored through the production delegated-goal shape —
// LaunchRequest.Goal, the create_task-validated criterion form
// (steer_launcher.go::createLaunchGoal creates, activates and GoalRef-stamps
// the record before the first turn runs). GoalRef is what routes a
// goal-bearing child's completion through the claim/Judge pipeline
// (disposeSteeredTurnResult's GoalRef route → finishSteeredGoalTurn): a
// goal-bearing steered child's completion is deferred while its goal is live
// (completeSteeredTurnDurably's active-goal gate), so the record stays
// non-terminal and the goal loop's own re-injected wake — the only input that
// may advance the goal (checkGoalLoopAfterTurn's origin gate) — is admitted.
// The launch turn counts the program token: the row's positive control that
// this helper's own (non-check) turn really receives what its lineage allows.
func programsGoalPathLaunch(t *testing.T, f *wu5Fixture, judge *capturingJudgeProvider, parent, work, label string, lineage bus.Provenance, goal *steer.GoalSpec) string {
	t.Helper()
	origin := tools.NewTurnOrigin()
	if len(lineage.Origins()) > 0 {
		origin.AddProvenance(lineage)
	}
	child, err := NewSteerLauncher(f.al).Launch(tools.WithTurnOrigin(context.Background(), origin), steer.LaunchRequest{
		SteeringSessionID: parent, TargetAgentID: "dev",
		Task: "hold the goal for the sales handover", Label: label,
		Goal:   goal,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: label + "-launch"},
	})
	require.NoError(t, err)
	if goal != nil {
		grec, gerr := activeGoalForSession(child.SessionID)
		require.NoError(t, gerr)
		require.NotNil(t, grec, "instrument: the launch goal is active on the helper session")
		require.Equal(t, child.SessionID, grec.ActiveSessionID, "instrument: the goal is bound to the helper session")
		// The judge's prose rung is scored per criterion id from the record
		// (the judge the goal loop drives is given these ids); script it met
		// for every prose criterion so the machine check alone decides.
		programsGoalPathScriptJudgeMet(t, judge, child.SessionID)
	}
	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'GOAL_HELPER_RAN'", filepath.Join(work, label+"-count-1"))
	f.provider.setScript(child.SessionID, []providers.LLMResponse{
		wu5BashCall(label+"-count-1", command),
		wu5Stop("helper standing by"),
	})
	dispatch, err := NewSteerLauncher(f.al).Dispatch(context.Background(), child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatch.State, "instrument: the helper's launch turn is admitted and running")
	f.waitForCalls(child.SessionID, 2, "the helper's launch run counted the token")
	joinGoalFixtureRuns(t, f.al)
	rec, err := f.al.GetSessionLifecycleStore().Load(child.SessionID)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleRunning, rec.State,
		"instrument: the active goal defers the goal-bearing launch turn's completion, so the helper stays wakeable")
	if goal != nil {
		require.NotEmpty(t, rec.GoalRef, "instrument: the launch stamped the goal onto the helper's record — the GoalRef route is what carries a claim to the Judge")
	}
	return child.SessionID
}

// programsGoalPathLaunchCount reads the launch control's count and result and
// requires that this exact command ran (a tool denial proves nothing about
// programs).
func programsGoalPathLaunchCount(t *testing.T, f *wu5Fixture, helper, work, label string) (string, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(work, label+"-count-1"))
	require.NoError(t, err)
	result := f.provider.resultForCall(helper, label+"-count-1")
	require.Contains(t, result, "GOAL_HELPER_RAN", "instrument: the helper's real launch command ran")
	return strings.TrimSpace(string(raw)), result
}

// programsGoalPathF1Goal authors the F1 rows' launch goal: the row's own
// machine-check command (byte-exact; programsGoalPathRequireCheck validates
// the persisted record against it) plus one prose criterion. The prose
// criterion is what makes the adjudication's prose rung run — and the prose
// rung is where a machine check's evidence (its withheld notice, if any) is
// rendered into the judge prompt, the only place a goal check's notice is
// observable (FR-036).
func programsGoalPathF1Goal(command string, wantExit int) *steer.GoalSpec {
	return &steer.GoalSpec{
		Criteria: []steer.Criterion{
			{Kind: steer.CriterionKindProse, Text: "the token count is recorded for the sales handover"},
			{Kind: steer.CriterionKindCheck, Text: "the machine check command exits with the expected code", Check: &steer.CriterionCheck{Command: command, ExpectedExitCode: wantExit}},
		},
		// A goal always carries a Definition of Done distinct from its
		// criteria (founder decision, ADR-091 wp-tooldesc) — Launch refuses a
		// goal missing either half before any write.
		DoD: []steer.Criterion{
			{Kind: steer.CriterionKindProse, Text: "the claim states what was verified", Provenance: "stated"},
		},
	}
}

// programsGoalPathF2Goal is the F2 rows' launch goal: a machine check that is
// unmet on BOTH sides of the fix (exit 3 against the expected 0), so the
// unmet verdict — and therefore the verdict's goal-loop re-dispatch wake —
// exists today and after the fix alike, and the row judges only the woken
// turn. The prose criterion keeps the prose rung (and the rendered check
// evidence) running for symmetry with the F1 rows.
func programsGoalPathF2Goal() *steer.GoalSpec {
	return &steer.GoalSpec{
		Criteria: []steer.Criterion{
			{Kind: steer.CriterionKindProse, Text: "the report draft is progressing toward the sales handover"},
			{Kind: steer.CriterionKindCheck, Text: "the continuation check passes", Check: &steer.CriterionCheck{Command: "exit 3", ExpectedExitCode: 0}},
		},
		// A goal always carries a Definition of Done distinct from its
		// criteria (founder decision, ADR-091 wp-tooldesc) — Launch refuses a
		// goal missing either half before any write.
		DoD: []steer.Criterion{
			{Kind: steer.CriterionKindProse, Text: "the claim states what was verified", Provenance: "stated"},
		},
	}
}

// programsGoalPathScriptJudgeMet scripts the judge's prose rung honestly per
// criterion: one met verdict for every prose criterion on the helper's active
// goal, keyed by the record's own criterion ids (the shape
// goal_followup_round2_984_test.go scripts — the judge the goal loop drives
// is given these ids). The machine-check criteria are deliberately NOT the
// judge's to score — the deterministic rung decides them — so the overall
// verdict stays the machine rung's. This is the fixture's own oracle input,
// never a reading of the implementation's output.
func programsGoalPathScriptJudgeMet(t *testing.T, judge *capturingJudgeProvider, helper string) {
	t.Helper()
	rec, err := activeGoalForSession(helper)
	require.NoError(t, err)
	require.NotNil(t, rec, "instrument: the goal is active on the helper session")
	type judgedCriterion struct {
		ID     string `json:"id"`
		Met    bool   `json:"met"`
		Reason string `json:"reason"`
	}
	verdicts := make([]judgedCriterion, 0, len(rec.Criteria)+len(rec.DoD))
	for _, c := range append(append([]task.AcceptanceCriterion{}, rec.Criteria...), rec.DoD...) {
		if c.Kind == task.KindCheck {
			continue
		}
		verdicts = append(verdicts, judgedCriterion{ID: c.ID, Met: true, Reason: "stated in the claim"})
	}
	require.NotEmpty(t, verdicts, "instrument: the goal carries a prose criterion, so the prose rung (and its rendered check evidence) runs")
	body, err := json.Marshal(map[string]any{"met": true, "criteria": verdicts})
	require.NoError(t, err)
	judge.response = &providers.LLMResponse{Content: string(body)}
}

// programsGoalPathRequireCheck asserts the activated record's machine check
// command byte-exactly (the criterion the adjudication will run).
func programsGoalPathRequireCheck(t *testing.T, f *wu5Fixture, helper, wantCommand string, wantExit int) task.AcceptanceCriterion {
	t.Helper()
	rec, err := activeGoalForSession(helper)
	require.NoError(t, err)
	require.NotNil(t, rec)
	for _, c := range rec.Criteria {
		if c.Kind != task.KindCheck || c.Check == nil {
			continue
		}
		require.Equal(t, wantCommand, c.Check.Command, "instrument: the record's check command is the row's own")
		require.Equal(t, wantExit, c.Check.ExpectedExitCode, "instrument: the record's expected exit is the row's own")
		return c
	}
	t.Fatal("BLOCKED: the active goal record carries no check criterion — required by the /goal [check:] marker compile (goal_compile.go)")
	return task.AcceptanceCriterion{}
}

// programsGoalPathRequireF2Goal returns the id of the goal active on the
// helper session — the id the verdict wake's goal_id metadata must carry.
func programsGoalPathRequireF2Goal(t *testing.T, helper string) string {
	t.Helper()
	rec, err := activeGoalForSession(helper)
	require.NoError(t, err)
	require.NotNil(t, rec, "instrument: the goal is still active on the helper session")
	return rec.GoalID
}

// programsGoalPathTakeGoalLoopWake takes the next goal-loop wake addressed to
// the helper (a bounded typed steered system wake: sender system:goal_loop,
// the goal's wake provenance, the helper's current generation).
func programsGoalPathTakeGoalLoopWake(t *testing.T, f *wu5Fixture, helper string) bus.InboundMessage {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case msg := <-f.bus.InboundChan():
			if msg.Channel == "system" && msg.AsyncTranscriptSessionID == helper &&
				msg.Sender.CanonicalID == goalLoopFollowUpSenderID && inboundMetadata(msg, "steer_message_id") != "" {
				return msg
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("BLOCKED: no goal-loop follow-up wake was published for helper %s — required by the goal loop's re-inject (dispatchSteeredGoalFollowUp)", helper)
	return bus.InboundMessage{}
}

// programsGoalPathClaimTurn fires the idle keeper's quiet window (the
// production driver of a helper's goal continuation) and processes the
// keeper's wake through the real steered-wake path, scripting the woken turn
// to claim completion with evidence — the claim that starts the deferred
// adjudication.
func programsGoalPathClaimTurn(t *testing.T, f *wu5Fixture, helper, evidence string) {
	t.Helper()
	quiet := time.Duration(f.al.GetConfig().Planning.EffectiveGoalReminderQuietSeconds()) * time.Second
	f.al.goalQuietWindowSettle(time.Now().Add(quiet + time.Second))
	f.provider.setScript(helper, []providers.LLMResponse{
		wu5Stop("[goal:evidence] " + evidence + "\nGOAL_STATUS: met"),
	})
	wake := programsGoalPathTakeGoalLoopWake(t, f, helper)
	_, err := f.al.processSystemMessage(context.Background(), wake)
	require.NoError(t, err, "instrument: the keeper wake ran the helper's real woken turn")
	f.waitForCalls(helper, 1, "the goal-loop woken turn claimed completion")
	joinGoalFixtureRuns(t, f.al)
}

// programsGoalPathAwaitAdjudication joins the deferred adjudication goroutine
// on the helper session (the seam fires on every exit path after the
// verdict's writes have landed).
func programsGoalPathAwaitAdjudication(t *testing.T, adjudicated <-chan string, helper string) {
	t.Helper()
	select {
	case sid := <-adjudicated:
		require.Equal(t, helper, sid, "instrument: the adjudication that finished is the helper goal's")
	case <-time.After(30 * time.Second):
		t.Fatal("BLOCKED: the deferred goal adjudication never finished — required by the claim path (dispatchDeferredGoalAdjudication)")
	}
}

// programsGoalPathVerdict reads the goal's judge verdict from the helper's
// own transcript (the durable judge_verdict entry the verdict path writes).
func programsGoalPathVerdict(t *testing.T, f *wu5Fixture, helper string) task.JudgeVerdict {
	t.Helper()
	entries, err := f.al.ResolveSessionStore(helper).ReadTranscript(helper)
	require.NoError(t, err)
	var latest *task.JudgeVerdict
	for _, e := range entries {
		if e.Type != session.EntryTypeJudgeVerdict {
			continue
		}
		var v task.JudgeVerdict
		require.NoError(t, json.Unmarshal([]byte(e.Content), &v), "instrument: the judge_verdict entry carries the verdict JSON")
		if latest == nil || v.Round > latest.Round {
			latest = &v
		}
	}
	require.NotNil(t, latest, "BLOCKED: no judge verdict was recorded — required by the goal adjudication (writeGoalVerdictTranscript)")
	return *latest
}

// programsGoalPathVerdictTurn consumes the post-verdict goal-loop wake (the
// unmet verdict's steer re-dispatch) through the real steered-wake path,
// scripting the woken turn to run one program command — the F2 subject: the
// turn woken by the verdict from sender system:goal_loop. Returns the count
// the command wrote and the tool result, requiring the command really ran.
func programsGoalPathVerdictTurn(t *testing.T, f *wu5Fixture, helper, work, label string) (string, string) {
	t.Helper()
	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'GOAL_VERDICT_TURN_RAN'", filepath.Join(work, label+"-count-2"))
	f.provider.setScript(helper, []providers.LLMResponse{
		wu5BashCall(label+"-count-2", command),
		wu5Stop("continuing the goal's work"),
	})
	wake := programsGoalPathTakeGoalLoopWake(t, f, helper)
	_, err := f.al.processSystemMessage(context.Background(), wake)
	require.NoError(t, err, "instrument: the verdict wake ran the helper's real woken turn")
	f.waitForCalls(helper, 2, "the verdict-woken turn counted the token")
	joinGoalFixtureRuns(t, f.al)
	raw, err := os.ReadFile(filepath.Join(work, label+"-count-2"))
	require.NoError(t, err)
	result := f.provider.resultForCall(helper, label+"-count-2")
	require.Contains(t, result, "GOAL_VERDICT_TURN_RAN", "instrument: the woken turn's real command ran; a denial proves nothing about programs")
	return strings.TrimSpace(string(raw)), result
}

// programsGoalPathCheckArtifacts reads the machine check's own marker and
// count files (written by the check command through the agent's real bash).
func programsGoalPathCheckArtifacts(t *testing.T, work, label string) (string, string) {
	t.Helper()
	marker, err := os.ReadFile(filepath.Join(work, label+"-check-ran"))
	require.NoError(t, err, "instrument: the machine check command really ran (its marker file exists)")
	count, err := os.ReadFile(filepath.Join(work, label+"-check-count"))
	require.NoError(t, err, "instrument: the machine check command really wrote its count")
	return strings.TrimSpace(string(marker)), strings.TrimSpace(string(count))
}

// programsGoalPathTakeParentStatusWake takes the goal verdict's upward wake
// to the idle parent: the async:message_parent:goal_status wake the 4A fix
// stamps with the reporting helper's saved origin.
func programsGoalPathTakeParentStatusWake(t *testing.T, f *wu5Fixture, parent string) bus.InboundMessage {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case msg := <-f.bus.InboundChan():
			if msg.Channel == "system" && msg.AsyncTranscriptSessionID == parent &&
				strings.HasPrefix(msg.Sender.CanonicalID, parentWakeSenderPrefix) &&
				strings.HasSuffix(msg.Sender.CanonicalID, "goal_status") {
				return msg
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("BLOCKED: no goal-verdict wake was published for parent %s — required by the upward goal-status delivery (deliverGoalVerdictUpward)", parent)
	return bus.InboundMessage{}
}

// ---------------------------------------------------------------------------
// F1 — the goal machine check's own command receives the helper's lineage.
// ---------------------------------------------------------------------------

// Row F1-web: a web-origin helper's goal carries a [check:] whose command
// counts the token. The check runs through the assignee's real bash under the
// adjudication's origin: it must see the token (16), its evidence must carry
// no withheld notice, and the goal must be met.
//
// Fails today for the ruled reason: JudgeCriteria runs the check from a bare
// judge context with no turn origin, programsForTurn sees unresolved, the
// token is withheld (count 0), the evidence renders the unresolved notice,
// and the verdict is not_met.
func TestProgramsGoalCheckProvenance_WebHelperCheckGetsToken(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f1-web"
	checkCount := filepath.Join(work, label+"-check-count")
	checkMarker := filepath.Join(work, label+"-check-ran")
	command := fmt.Sprintf("printf 'GOAL_CHECK_RAN' > %q; printenv GH_TOKEN | wc -c > %q; grep -qx 16 %q", checkMarker, checkCount, checkCount)

	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.OriginWeb),
		programsGoalPathF1Goal(command, 0))
	programsGoalPathRequireCheck(t, f, helper, command, 0)

	count, result := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "16", count, "instrument: the web-lineage helper's own launch run receives the token (positive control)")
	require.NotContains(t, result, "Connected programs were not used", "instrument: the launch control is cleanly connected")

	programsGoalPathClaimTurn(t, f, helper, "The token count is recorded for the sales handover.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	marker, checkOut := programsGoalPathCheckArtifacts(t, work, label)
	assert.Equal(t, "GOAL_CHECK_RAN", marker, "the goal's machine check command really ran")
	assert.Equal(t, "16", checkOut, "F1: the goal machine check of a web-origin helper receives the program token (goalWakeProvenance attached as the check's turn origin)")
	assert.NotContains(t, judge.capturedContent(), goalCheckWithheldMarker,
		"F1: the check's evidence carries no unresolved notice — the adjudication knew where the work came from")
	verdict := programsGoalPathVerdict(t, f, helper)
	assert.True(t, verdict.Met, "F1: the goal is met on a check that really received the token, not failed as unconfirmable")
}

// Control row F1-empty: a helper launched with NO lineage keeps its goal
// check unresolved — count 0, the unresolved notice, verdict not_met. Passes
// today and must keep passing: the fix's "missing stays unresolved" is the
// fail-closed half of F1.
func TestProgramsGoalCheckProvenance_EmptyLineageCheckStaysUnresolved(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f1-empty"
	checkCount := filepath.Join(work, label+"-check-count")
	checkMarker := filepath.Join(work, label+"-check-ran")
	command := fmt.Sprintf("printf 'GOAL_CHECK_RAN' > %q; printenv GH_TOKEN | wc -c > %q; grep -qx 16 %q", checkMarker, checkCount, checkCount)

	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.Provenance{},
		programsGoalPathF1Goal(command, 0))

	rec, err := f.al.GetSessionLifecycleStore().Load(helper)
	require.NoError(t, err)
	require.Empty(t, rec.Provenance, "instrument: the launch stored no origin (an unresolved launching turn)")

	count, _ := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "0", count, "instrument: the empty-lineage helper's own run gets no token")

	programsGoalPathRequireCheck(t, f, helper, command, 0)
	programsGoalPathClaimTurn(t, f, helper, "The token count is recorded for the sales handover.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	_, checkOut := programsGoalPathCheckArtifacts(t, work, label)
	assert.Equal(t, "0", checkOut, "fail closed: a goal with no confirmable origin gets no token in its machine check")
	assert.Contains(t, judge.capturedContent(), goalCheckWithheldMarker,
		"fail closed: the check's evidence states the origin could not be confirmed")
	verdict := programsGoalPathVerdict(t, f, helper)
	assert.False(t, verdict.Met, "fail closed: an unconfirmable check does not pass the goal")
}

// Row F1-connector: a connector-origin (telegram, programs off there)
// helper's goal check stays withheld WITH THE CONNECTION'S OWN NOTICE — the
// origin must reach the check so the person reads why, and the web rule must
// not widen to it (web programs are ON in this fixture, so a widened check
// would pass).
//
// Fails today for the ruled reason: the check runs unresolved, so the
// evidence renders "could not be confirmed" instead of the telegram notice.
func TestProgramsGoalCheckProvenance_ConnectorGoalCheckKeepsConnectionNotice(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f1-tg"
	checkCount := filepath.Join(work, label+"-check-count")
	checkMarker := filepath.Join(work, label+"-check-ran")
	command := fmt.Sprintf("printf 'GOAL_CHECK_RAN' > %q; printenv GH_TOKEN | wc -c > %q; grep -qx 16 %q", checkMarker, checkCount, checkCount)

	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.ConnectorOrigin("telegram")),
		programsGoalPathF1Goal(command, 0))

	count, launchResult := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "0", count, "instrument: the telegram-lineage helper's own run is withheld")
	require.Contains(t, launchResult, goalCheckTelegramMarker, "instrument: withheld with the connection's own notice")

	programsGoalPathRequireCheck(t, f, helper, command, 0)
	programsGoalPathClaimTurn(t, f, helper, "The token count is recorded for the sales handover.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	_, checkOut := programsGoalPathCheckArtifacts(t, work, label)
	assert.Equal(t, "0", checkOut, "no widening: the connection's own off setting still withholds the token from the check")
	assert.Contains(t, judge.capturedContent(), goalCheckTelegramMarker,
		"F1: the check's evidence keeps the connection's own notice (the connector origin reached the check)")
	assert.NotContains(t, judge.capturedContent(), goalCheckWithheldMarker,
		"F1: the check's evidence is not the unresolved notice — the origin was not lost")
	verdict := programsGoalPathVerdict(t, f, helper)
	assert.False(t, verdict.Met, "no widening: a connector-origin check never passes on the web rule")
}

// ---------------------------------------------------------------------------
// F2 — the helper turn woken by the goal verdict runs under the lineage.
// ---------------------------------------------------------------------------

// Row F2-web: a web-origin helper's unmet verdict re-dispatch wakes the
// helper (sender system:goal_loop); that woken turn runs one program command
// and must receive the token with no notice.
//
// Fails today for the ruled reason: processSteeredSystemWake adopts the wake's
// provenance only for a secret resume or the async:message_parent: prefix, so
// the goal-loop wake's origin is dropped and the woken turn runs unresolved
// (count 0, the unresolved notice).
func TestProgramsGoalVerdictWake_WebHelperFollowUpGetsToken(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f2-web"
	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.OriginWeb), programsGoalPathF2Goal())
	programsGoalPathRequireCheck(t, f, helper, "exit 3", 0)

	count, _ := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "16", count, "instrument: the web-lineage helper's own launch run receives the token (positive control)")

	programsGoalPathClaimTurn(t, f, helper, "The report draft is progressing.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	followUpCount, result := programsGoalPathVerdictTurn(t, f, helper, work, label)
	assert.Equal(t, "16", followUpCount, "F2: the helper turn woken by the verdict from sender system:goal_loop receives the program token")
	assert.Contains(t, result, "GOAL_VERDICT_TURN_RAN", "the woken turn's real command ran")
	assert.NotContains(t, result, "Connected programs were not used",
		"F2: the woken turn carries the wake's provenance — no withheld notice")
}

// Control row F2-empty: over an empty helper lineage the verdict-woken turn
// stays unresolved — count 0 and the unresolved notice. Passes today and must
// keep passing (fail closed).
func TestProgramsGoalVerdictWake_EmptyLineageStaysUnresolved(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f2-empty"
	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.Provenance{}, programsGoalPathF2Goal())
	programsGoalPathRequireCheck(t, f, helper, "exit 3", 0)

	rec, err := f.al.GetSessionLifecycleStore().Load(helper)
	require.NoError(t, err)
	require.Empty(t, rec.Provenance, "instrument: the launch stored no origin")

	count, _ := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "0", count, "instrument: the empty-lineage helper's own run gets no token")

	programsGoalPathClaimTurn(t, f, helper, "The report draft is progressing.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	followUpCount, result := programsGoalPathVerdictTurn(t, f, helper, work, label)
	assert.Equal(t, "0", followUpCount, "fail closed: no saved origin, no program in the woken turn")
	assert.Contains(t, result, goalCheckWithheldMarker, "fail closed: the woken turn states the origin could not be confirmed")
}

// Row F2-connector: a connector-origin helper's verdict-woken turn keeps the
// connection's own notice — the wake must carry the connector origin, never
// widen to the web rule (web programs are ON in this fixture, so a widened
// woken turn would pass).
//
// Fails today for the ruled reason: the wake's origin is dropped, so the
// woken turn renders the unresolved notice instead of the telegram notice.
func TestProgramsGoalVerdictWake_ConnectorHelperKeepsConnectionNotice(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f2-tg"
	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.ConnectorOrigin("telegram")), programsGoalPathF2Goal())
	programsGoalPathRequireCheck(t, f, helper, "exit 3", 0)

	count, launchResult := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "0", count, "instrument: the telegram-lineage helper's own run is withheld")
	require.Contains(t, launchResult, goalCheckTelegramMarker, "instrument: withheld with the connection's own notice")

	programsGoalPathClaimTurn(t, f, helper, "The report draft is progressing.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	followUpCount, result := programsGoalPathVerdictTurn(t, f, helper, work, label)
	assert.Equal(t, "0", followUpCount, "no widening: steering the helper within its own connection never grants the web rule")
	assert.Contains(t, result, goalCheckTelegramMarker, "F2: the woken turn keeps the connection's own notice (the connector origin reached the wake)")
	assert.NotContains(t, result, goalCheckWithheldMarker, "F2: the woken turn is not withheld as unconfirmed — the origin was not lost")
}

// Guard row F2-sentinel: the verdict wake the fix keys on really is stamped
// with the goalLoopFollowUpSenderID sentinel, the goal's id, and the goal's
// wake provenance — so a rename of the sender or a dropped stamp breaks this
// test instead of silently undoing fix F2. Passes today (the publisher
// already stamps it) and must keep passing.
func TestProgramsGoalVerdictWake_SenderIsGoalLoopSentinel(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f2-sentinel"
	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.OriginWeb), programsGoalPathF2Goal())
	programsGoalPathRequireCheck(t, f, helper, "exit 3", 0)
	programsGoalPathLaunchCount(t, f, helper, work, label)

	goalID := programsGoalPathRequireF2Goal(t, helper)
	programsGoalPathClaimTurn(t, f, helper, "The report draft is progressing.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	wake := programsGoalPathTakeGoalLoopWake(t, f, helper)
	assert.Equal(t, goalLoopFollowUpSenderID, wake.Sender.CanonicalID,
		"the verdict wake's sender is the system:goal_loop sentinel the fix adopts provenance by")
	assert.Equal(t, goalID, inboundMetadata(wake, "goal_id"), "the wake names the goal it continues")
	require.NotEmpty(t, inboundMetadata(wake, "steer_message_id"), "the wake is a steered system wake with its own message id")
	assert.Equal(t, bus.NewProvenance(bus.OriginWeb), wake.Provenance,
		"the goal-loop wake carries the goal's wake provenance (I-2/S-109) — the value the fix adopts into the woken turn")
}

// Guard row F2-4A: an idle parent woken by the goal verdict still gets the
// helper's lineage — the landed 4A fix (async:message_parent:goal_status
// stamped with the reporting helper's saved origin, adopted by
// processSteeredSystemWake's parentWakeSenderPrefix branch). The row guards
// the parent side on the goal path: the woken turn itself runs under the
// helper's lineage, and the follow-up steer it sends does not wipe the
// helper's stored origin. The helper here is a LIVE goal-bearing session (its
// unmet goal defers completion), so the steer joins its steering queue for
// the helper's next live turn — that queue-drain mechanic is outside this
// ruling and the row does not depend on it.
//
// Must pass today and keep passing: the goal-path work must not regress the
// parent handback.
func TestProgramsGoalVerdictWake_ParentIdleGetsHelperLineage(t *testing.T) {
	f, parent, work, judge, adjudicated := programsGoalPathFixture(t)
	label := "s1f2-parent"
	helper := programsGoalPathLaunch(t, f, judge, parent, work, label, bus.NewProvenance(bus.OriginWeb), programsGoalPathF2Goal())
	programsGoalPathRequireCheck(t, f, helper, "exit 3", 0)
	recorder := programsRecordOrigins(t, f, "dev")

	count, _ := programsGoalPathLaunchCount(t, f, helper, work, label)
	require.Equal(t, "16", count, "instrument: the web-lineage helper's own launch run receives the token (positive control)")

	programsGoalPathClaimTurn(t, f, helper, "The report draft is progressing.")
	programsGoalPathAwaitAdjudication(t, adjudicated, helper)

	wake := programsGoalPathTakeParentStatusWake(t, f, parent)
	require.Equal(t, bus.NewProvenance(bus.OriginWeb), wake.Provenance,
		"4A: the goal verdict's upward wake carries the reporting helper's saved origin")

	f.provider.setScript(parent, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: label + "-steer", Type: "function", Name: "delegate",
			Arguments: map[string]any{"action": "steer", "session_id": helper, "text": "continue the report draft"}}}},
		wu5Stop("parent wake handled"),
	})
	before := len(recorder.observed(parent))
	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "instrument: the parent's verdict-woken turn ran")
	f.waitForCalls(parent, 2, "the parent's woken turn sent its follow-up steer")
	joinGoalFixtureRuns(t, f.al)
	turn := recorder.observed(parent)[before:]
	require.GreaterOrEqual(t, len(turn), 1, "instrument: the woken parent turn requested a model decision")
	require.Equal(t, []string{"web"}, provenanceOrigins(turn[0]),
		"4A: the parent's verdict-woken turn runs under the helper's saved lineage, not unresolved")

	after, err := f.al.GetSessionLifecycleStore().Load(helper)
	require.NoError(t, err)
	assert.Equal(t, []string{"web"}, after.Provenance,
		"4A: the follow-up steer keeps the helper's stored origin (the woken parent turn is not unresolved)")
}
