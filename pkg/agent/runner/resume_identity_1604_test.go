//go:build !windows

package runner

// resume_identity_1604_test.go — #1604. A resume with no conversation id to
// continue is refused with the error identity ErrNoNativeConversation, in each
// of the three CLI drivers. The dispatch selects its refusal by that identity
// (errors.Is), never by text, so a driver that only repeats the words loses the
// refusal. Spec: session-core-spec.md FR-043 and BDD-05.6 (a resume without a
// native conversation id fails visibly; no fresh conversation is started);
// notifications-spec.md §13.8.2 row B16 (refusal classes are selected by error
// identity).
//
// Both ways in are driven: ResumeCurrent (what the dispatch calls) and the
// driver's own Resume.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestResumeWithoutAConversationIDReturnsItsSentinel(t *testing.T) {
	ways := []struct {
		name   string
		resume func(ctx context.Context, d ExternalAgentRunner) (<-chan RunEvent, error)
	}{
		{"ResumeCurrent", func(ctx context.Context, d ExternalAgentRunner) (<-chan RunEvent, error) {
			return ResumeCurrent(ctx, d, RunOptions{RunID: "run-resume", Input: "second", MaxTurns: resumeTestCap})
		}},
		{"Resume", func(ctx context.Context, d ExternalAgentRunner) (<-chan RunEvent, error) {
			return d.Resume(ctx, "run-resume")
		}},
	}
	for _, tc := range u5bCases() {
		for _, way := range ways {
			t.Run(tc.name+"/"+way.name, func(t *testing.T) {
				argsLog := filepath.Join(t.TempDir(), "args.log")
				// No conversation id is ever announced by this stub.
				stub := u5bStubScript(t, argsLog, "", tc.doneLine)
				orig := *tc.binVar
				*tc.binVar = stub
				t.Cleanup(func() { *tc.binVar = orig })

				d := tc.newD()
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()

				ch, err := d.Run(ctx, RunOptions{Input: "first", MaxTurns: resumeTestCap})
				if err != nil {
					t.Fatalf("instrument: Run() error = %v (stub CLI should complete)", err)
				}
				drain(t, ch)
				reporter, ok := d.(NativeConversationReporter)
				if !ok || reporter.HasNativeConversation() {
					t.Fatalf("instrument: the stub announced no conversation id, yet the driver reports one")
				}

				ch2, err := way.resume(ctx, d)
				if err == nil {
					drain(t, ch2)
					t.Fatalf("FR-043: %s resumed with no conversation id to continue", tc.name)
				}
				if !errors.Is(err, ErrNoNativeConversation) {
					t.Errorf("%s resume refusal = %v; want errors.Is(err, ErrNoNativeConversation)", tc.name, err)
				}
				if runs := u5bRunInvocations(t, argsLog, tc.runMarker); len(runs) != 1 {
					t.Errorf("FR-043: %d run invocations, want only the first run (no fresh conversation): %q",
						len(runs), runs)
				}
			})
		}
	}
}
