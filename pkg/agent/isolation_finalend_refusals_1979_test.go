// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979: "a final end is final". Oracles are the texts of spec
// "delegation-isolated-workspace-spec.md", section "Continuation and revival
// refusals (C-1…C-3, S-1)": one row per revival path, a control row per path
// with a copy that was kept (not a final end), and the waiting redirect's
// report with and without its closing advice.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	fe1979Instruction = "finalend1979 canary instruction"
	fe1979Corr        = "finalend1979-question"
	fe1979Advice      = "Re-issue delegate redirect, or use delegate resume."
	fe1979Reason      = "session %s finished done with no changes, so its isolated copy was removed at that final end. A final end is final"

	fe1979AgainTail = " — delegate the work again (with isolation, if you want a new copy)."
	fe1979SteerTail = " — steer a working helper instead, or delegate new work (with isolation, if you want a new copy)."

	fe1979PersonC3 = "I can't wake this helper: it finished done with no changes, so its isolated copy was removed " +
		"at that final end. A final end is final — delegate new work instead (with isolation, if you want a new copy)."

	fe1979S1Tool = "delegate: %s: session %s keeps only part of its isolated copy (folder %s), so there is nothing " +
		"to continue in. Remove that folder when you no longer need it; a new delegation starts a fresh copy."
	fe1979S1Person = "I can't wake this helper: only part of its isolated copy is left (folder %s), so there is nothing " +
		"to continue in. Remove that folder when you no longer need it; a new delegation starts a fresh copy."
)

// fe1979Tool runs the delegate tool as the helper's parent.
func fe1979Tool(t *testing.T, r *efRun, args map[string]any) *tools.ToolResult {
	t.Helper()
	inst, ok := r.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("PRECONDITION: the test agent is not registered")
	}
	tool, ok := inst.Tools.Get("delegate")
	if !ok {
		t.Fatal("PRECONDITION: the delegate tool is not registered")
	}
	// The gateway installs the launcher at boot.
	delegate, ok := tool.(*tools.DelegateTool)
	if !ok {
		t.Fatalf("PRECONDITION: delegate tool type = %T", tool)
	}
	delegate.SetSessionLauncher(r.f.l)
	ctx := tools.WithTranscriptSessionID(context.Background(), r.f.steerer)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithWorkspaceID(ctx, geRow17WSID)
	res := tool.Execute(ctx, args)
	if res == nil {
		t.Fatal("the delegate tool returned no result")
	}
	return res
}

// fe1979Ask records an open question of the helper in the parent's inbox.
func fe1979Ask(t *testing.T, r *efRun) {
	t.Helper()
	msg := bootQuestion(t, r.childID, r.f.steerer, "finalend1979-q-"+r.childID)
	q, err := msg.AsSessionMessageQuestion()
	if err != nil {
		t.Fatal(err)
	}
	q.CorrelationId = fe1979Corr
	if encodeErr := msg.FromSessionMessageQuestion(q); encodeErr != nil {
		t.Fatal(encodeErr)
	}
	res, err := r.al.GetMessageInboxStore().Append(r.f.steerer, msg)
	if err != nil || !res.Accepted {
		t.Fatalf("PRECONDITION: question append = %+v, %v", res, err)
	}
}

func fe1979Args(t *testing.T, r *efRun, action string) map[string]any {
	t.Helper()
	args := map[string]any{"action": action, "session_id": r.childID, "text": fe1979Instruction}
	if action == "respond" {
		fe1979Ask(t, r)
		args["correlation_id"] = fe1979Corr
	}
	return args
}

// fe1979Person is a person's direct message to the helper's conversation.
func fe1979Person(t *testing.T, r *efRun) (bool, error) {
	t.Helper()
	msg := bus.InboundMessage{
		Channel: "webchat", ChatID: r.childID, SessionID: r.childID,
		Content: fe1979Instruction, UserInitiated: true, GatewayUserID: "finalend1979-owner",
		Sender:   bus.SenderInfo{CanonicalID: "finalend1979-owner"},
		Metadata: map[string]string{"agent_id": testDefaultAgentID, "workspace_id": geRow17WSID},
	}
	route, _, err := r.al.resolveMessageRoute(msg)
	if err != nil {
		t.Fatalf("PRECONDITION: route: %v", err)
	}
	return r.al.reviveInactiveInbound(route, msg)
}

// fe1979Redirect runs the waiting redirect's step for a helper that has
// already reached its end when the stop is looked at again.
func fe1979Redirect(t *testing.T, ctx context.Context, r *efRun) {
	t.Helper()
	by := steer.Principal{Kind: steer.PrincipalKindAgent, ID: r.f.steerer}
	r.al.awaitStoppedAndRevive(ctx, r.record(t), by, fe1979Instruction)
}

// fe1979Reports returns the "not applied" reports written to the parent's
// conversation.
func fe1979Reports(t *testing.T, r *efRun) []string {
	t.Helper()
	entries, err := r.al.ResolveSessionStore(r.f.steerer).ReadTranscript(r.f.steerer)
	if err != nil {
		t.Fatalf("ReadTranscript(parent): %v", err)
	}
	var out []string
	for _, e := range entries {
		if m := e.SubagentMessage; m != nil && m.Text != nil &&
			strings.HasPrefix(*m.Text, "Redirect for session "+r.childID+" was not applied: ") {
			out = append(out, *m.Text)
		}
	}
	return out
}

// fe1979Removed returns a helper whose unchanged copy was removed at a done
// final end.
func fe1979Removed(t *testing.T) *efRun {
	t.Helper()
	r := efStart(t, geRow17Loop(t), "")
	r.finish(t)
	efWait(t, "PRECONDITION: the removal marker", 20*time.Second, func() bool {
		return r.record(t).IsolationCopyRemoved != nil
	})
	if _, err := os.Lstat(r.copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PRECONDITION: the copy folder is still there (%v)", err)
	}
	return r
}

// fe1979Kept returns a finished helper whose changed copy was kept.
func fe1979Kept(t *testing.T) *efRun {
	t.Helper()
	r := efStart(t, geRow17Loop(t), "")
	efCommitInCopy(t, r.copyDir)
	r.finish(t)
	efWait(t, "PRECONDITION: the run-end result", 20*time.Second, func() bool {
		c := r.record(t).Isolation
		return c != nil && c.Changed != nil && !c.EndUnsettled()
	})
	return r
}

// fe1979Survivor returns a finished helper whose clean copy could only be
// partly removed.
func fe1979Survivor(t *testing.T) *efRun {
	t.Helper()
	f := geRow17Loop(t)
	if err := os.WriteFile(filepath.Join(f.proj, ".gitignore"), []byte("stuck-finalend1979/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, f.proj, "add", "-A")
	geRow17Git(t, f.proj, "commit", "-q", "-m", "ignore")
	f.head = geRow17Git(t, f.proj, "rev-parse", "HEAD")
	r := efStart(t, f, "")
	stuck := filepath.Join(r.copyDir, "stuck-finalend1979")
	if err := os.MkdirAll(stuck, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "inner.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o755) })
	if probe := os.WriteFile(filepath.Join(stuck, "probe"), nil, 0o644); probe == nil {
		t.Fatal("PRECONDITION: this user can write into a read-only folder, so the removal cannot be made to fail")
	}
	r.finish(t)
	efWait(t, "PRECONDITION: the survivor record", 20*time.Second, func() bool {
		c := r.record(t).Isolation
		return c != nil && !c.EndUnsettled() && c.Survivor()
	})
	return r
}

// fe1979FailingHelper fails every model call of the helper's run.
type fe1979FailingHelper struct{ providers.LLMProvider }

func (p fe1979FailingHelper) Chat(
	ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any,
) (*providers.LLMResponse, error) {
	for _, msg := range msgs {
		if strings.Contains(msg.Content, efRunTask) {
			return nil, errors.New("fixture: the helper's model fails")
		}
	}
	return p.LLMProvider.Chat(ctx, msgs, defs, model, opts)
}

// fe1979RemovedAfterFailure returns a helper that ended "failed" and whose
// unchanged copy was removed at that end.
func fe1979RemovedAfterFailure(t *testing.T) *efRun {
	t.Helper()
	f := geRow17Loop(t)
	wireSteerCompletionDeps(t, f.al)
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("PRECONDITION: the test agent is not registered")
	}
	inst.Provider = fe1979FailingHelper{inst.Provider}
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer, TargetAgentID: testDefaultAgentID, Task: efRunTask,
		Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-finalend1979-failed"},
		Isolation: &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	r := &efRun{f: f, al: f.al, childID: res.SessionID}
	efWait(t, "PRECONDITION: the removal marker of the failed helper", 40*time.Second, func() bool {
		return r.record(t).IsolationCopyRemoved != nil
	})
	if rec := r.record(t); rec.State != session.LifecycleFailed {
		t.Fatalf("PRECONDITION: the helper ended %s, want failed", rec.State)
	}
	r.copyDir = isolationCopyDir(f.home, geRow17WSID, r.childID)
	if _, err := os.Lstat(r.copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PRECONDITION: the copy folder is still there (%v)", err)
	}
	return r
}

func TestIsolationFinalEnd1979_FailedEndResumeIsRefused(t *testing.T) {
	r := fe1979RemovedAfterFailure(t)
	before := r.record(t)
	res := fe1979Tool(t, r, fe1979Args(t, r, "resume"))
	want := "delegate: resume: " +
		strings.Replace(fmt.Sprintf(fe1979Reason, r.childID), "finished done ", "finished failed ", 1) + fe1979AgainTail
	if res.ForLLM != want {
		t.Errorf("delegate resume of a failed, cleanly removed helper answered\n%q\nwant\n%q", res.ForLLM, want)
	}
	if !res.IsError {
		t.Error("delegate resume of a failed, cleanly removed helper is not an error result")
	}
	fe1979NothingStarted(t, r, before)
}

// fe1979NothingStarted checks that a refused revival changed nothing and that
// the instruction was never stored for the helper.
func fe1979NothingStarted(t *testing.T, r *efRun, before *session.LifecycleRecord) {
	t.Helper()
	time.Sleep(500 * time.Millisecond)
	after := r.record(t)
	if after.Generation != before.Generation || after.State != before.State {
		t.Errorf("record moved from generation %d %s to generation %d %s, want no new execution",
			before.Generation, before.State, after.Generation, after.State)
	}
	entries, err := r.al.ResolveSessionStore(r.childID).ReadTranscript(r.childID)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Content, fe1979Instruction) {
			t.Errorf("the refused instruction was stored in the helper's conversation: %q", e.Content)
		}
	}
}

func fe1979NextRound(t *testing.T, r *efRun, gen int) {
	t.Helper()
	efWait(t, "the next round's end", 30*time.Second, func() bool {
		rec := r.record(t)
		return rec.Generation > gen && rec.Terminal() && (rec.Isolation == nil || !rec.Isolation.EndUnsettled())
	})
}

func TestIsolationFinalEnd1979_ToolRevivalIsRefused(t *testing.T) {
	cases := []struct{ action, prefix, tail string }{
		{"resume", "delegate: resume: ", fe1979AgainTail},
		{"steer", "delegate: steer: ", fe1979SteerTail},
		{"respond", "delegate: respond: ", fe1979SteerTail},
		{"redirect", "delegate: redirect: ", fe1979AgainTail},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			r := fe1979Removed(t)
			before := r.record(t)
			res := fe1979Tool(t, r, fe1979Args(t, r, tc.action))
			want := tc.prefix + fmt.Sprintf(fe1979Reason, r.childID) + tc.tail
			if res.ForLLM != want {
				t.Errorf("delegate %s of a cleanly finished helper answered\n%q\nwant\n%q", tc.action, res.ForLLM, want)
			}
			if !res.IsError {
				t.Errorf("delegate %s of a cleanly finished helper is not an error result", tc.action)
			}
			fe1979NothingStarted(t, r, before)
		})
	}
}

func TestIsolationFinalEnd1979_PersonMessageIsRefused(t *testing.T) {
	r := fe1979Removed(t)
	before := r.record(t)
	handled, err := fe1979Person(t, r)
	if err == nil {
		t.Errorf("a person's message was accepted (handled=%v), want the refusal %q", handled, fe1979PersonC3)
	} else if got := userVisibleTurnError(err); got != fe1979PersonC3 {
		t.Errorf("the person reads\n%q\nwant\n%q", got, fe1979PersonC3)
	}
	fe1979NothingStarted(t, r, before)
}

func TestIsolationFinalEnd1979_WaitingRedirectReportHasNoAdvice(t *testing.T) {
	r := fe1979Removed(t)
	before := r.record(t)
	fe1979Redirect(t, context.Background(), r)
	efWait(t, "the redirect report", 10*time.Second, func() bool { return len(fe1979Reports(t, r)) > 0 })
	got := fe1979Reports(t, r)[0]
	if reason := fmt.Sprintf(fe1979Reason, r.childID); !strings.Contains(got, reason) {
		t.Errorf("report %q does not carry the final-end reason %q", got, reason)
	}
	if strings.Contains(got, fe1979Advice) || !strings.HasSuffix(got, "(with isolation, if you want a new copy).") {
		t.Errorf("report %q must end after the final-end reason, without the advice", got)
	}
	fe1979NothingStarted(t, r, before)
}

// Control: every other cause keeps the report's advice.
func TestIsolationFinalEnd1979_WaitingRedirectOtherCauseKeepsAdvice(t *testing.T) {
	r := fe1979Kept(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fe1979Redirect(t, ctx, r)
	efWait(t, "the redirect report", 10*time.Second, func() bool { return len(fe1979Reports(t, r)) > 0 })
	got := fe1979Reports(t, r)[0]
	want := fmt.Sprintf("Redirect for session %s was not applied: the agent shut down before the stop landed: %v. %s",
		r.childID, context.Canceled, fe1979Advice)
	if got != want {
		t.Errorf("report\n%q\nwant\n%q", got, want)
	}
}

// Control: a finished helper whose copy still exists is revived as before, on
// the same copy.
func TestIsolationFinalEnd1979_KeptCopyStillRevives(t *testing.T) {
	sameCopy := func(t *testing.T, r *efRun, gen int) {
		t.Helper()
		fe1979NextRound(t, r, gen)
		if c := r.record(t).Isolation; c == nil || c.Path != r.copyDir {
			t.Errorf("isolation after the next round = %+v, want the same copy %s", c, r.copyDir)
		}
	}
	for _, action := range []string{"resume", "steer", "respond"} {
		t.Run(action, func(t *testing.T) {
			r := fe1979Kept(t)
			gen := r.record(t).Generation
			if res := fe1979Tool(t, r, fe1979Args(t, r, action)); res.IsError {
				t.Fatalf("delegate %s of a helper with a kept copy = %q, want it accepted", action, res.ForLLM)
			}
			sameCopy(t, r, gen)
		})
	}
	t.Run("redirect keeps today's text", func(t *testing.T) {
		r := fe1979Kept(t)
		res := fe1979Tool(t, r, fe1979Args(t, r, "redirect"))
		want := fmt.Sprintf(`Session %s has already finished (completed) — nothing was replaced. Use action="resume" to start its next round.`, r.childID)
		if res.ForLLM != want {
			t.Errorf("redirect = %q, want %q", res.ForLLM, want)
		}
	})
	t.Run("person message", func(t *testing.T) {
		r := fe1979Kept(t)
		gen := r.record(t).Generation
		if handled, err := fe1979Person(t, r); err != nil || !handled {
			t.Fatalf("person message = handled %v, %v; want the helper revived", handled, err)
		}
		sameCopy(t, r, gen)
	})
	t.Run("waiting redirect", func(t *testing.T) {
		r := fe1979Kept(t)
		gen := r.record(t).Generation
		fe1979Redirect(t, context.Background(), r)
		sameCopy(t, r, gen)
		if got := fe1979Reports(t, r); len(got) != 0 {
			t.Errorf("an applied redirect was reported as not applied: %q", got)
		}
	})
}

// Control: a finished helper that never had a copy is revived as before, and
// its redirect keeps today's non-error text.
func TestIsolationFinalEnd1979_NonIsolatedStillRevives(t *testing.T) {
	f := geRow17Loop(t)
	wireSteerCompletionDeps(t, f.al)
	f.prov.script = func([]providers.Message, []providers.ToolDefinition) *providers.LLMResponse {
		return &providers.LLMResponse{Content: efRunAnswer}
	}
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer, TargetAgentID: testDefaultAgentID, Task: "no copy",
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-finalend1979"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	r := &efRun{f: f, al: f.al, childID: res.SessionID}
	efWait(t, "PRECONDITION: the helper's end", 30*time.Second, func() bool { return r.record(t).Terminal() })
	gen := r.record(t).Generation
	redirect := fe1979Tool(t, r, fe1979Args(t, r, "redirect"))
	want := fmt.Sprintf(`Session %s has already finished (completed) — nothing was replaced. Use action="resume" to start its next round.`, r.childID)
	if redirect.ForLLM != want || redirect.IsError {
		t.Errorf("redirect = %q (error %v), want the non-error %q", redirect.ForLLM, redirect.IsError, want)
	}
	if got := fe1979Tool(t, r, fe1979Args(t, r, "resume")); got.IsError {
		t.Fatalf("resume of a helper without a copy = %q, want it accepted", got.ForLLM)
	}
	fe1979NextRound(t, r, gen)
}

// S-1: a copy recorded as only partly removed cannot be continued in.
func TestIsolationFinalEnd1979_SurvivorIsRefused(t *testing.T) {
	for _, action := range []string{"resume", "steer", "respond", "redirect"} {
		t.Run(action, func(t *testing.T) {
			r := fe1979Survivor(t)
			before := r.record(t)
			res := fe1979Tool(t, r, fe1979Args(t, r, action))
			want := fmt.Sprintf(fe1979S1Tool, action, r.childID, r.copyDir)
			if res.ForLLM != want {
				t.Errorf("delegate %s of a partly removed copy answered\n%q\nwant\n%q", action, res.ForLLM, want)
			}
			if !res.IsError {
				t.Errorf("delegate %s of a partly removed copy is not an error result", action)
			}
			fe1979NothingStarted(t, r, before)
		})
	}
	t.Run("person message", func(t *testing.T) {
		r := fe1979Survivor(t)
		before := r.record(t)
		handled, err := fe1979Person(t, r)
		want := fmt.Sprintf(fe1979S1Person, r.copyDir)
		if err == nil {
			t.Errorf("person message was accepted (handled=%v), want the refusal %q", handled, want)
		} else if got := userVisibleTurnError(err); got != want {
			t.Errorf("the person reads\n%q\nwant\n%q", got, want)
		}
		fe1979NothingStarted(t, r, before)
	})
	t.Run("waiting redirect", func(t *testing.T) {
		r := fe1979Survivor(t)
		before := r.record(t)
		fe1979Redirect(t, context.Background(), r)
		fe1979NothingStarted(t, r, before)
		reports := fe1979Reports(t, r)
		if len(reports) == 0 {
			t.Fatal("the parent was not told that the redirect was not applied")
		}
		got := reports[0]
		copyLeft := "only part of its isolated copy (folder " + r.copyDir + ")"
		personLeft := "only part of its isolated copy is left (folder " + r.copyDir + ")"
		if !strings.Contains(got, copyLeft) && !strings.Contains(got, personLeft) {
			t.Errorf("report %q does not carry the partly-removed reason", got)
		}
		if strings.Contains(got, fe1979Advice) || !strings.HasSuffix(got, "a new delegation starts a fresh copy.") {
			t.Errorf("report %q must end after that reason, without the advice", got)
		}
	})
}
