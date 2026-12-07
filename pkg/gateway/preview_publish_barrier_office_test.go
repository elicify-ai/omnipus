//go:build darwin || linux

package gateway

// T-88 / §3.2 point 5 (FR-049, B-62, R4 closure): a refusal never depends on
// whether a preview runs. While a REAL preview.Service conversion is live,
// three overlapping write accesses are attempted at three deterministic
// barriers — after the component check (child parked before its first
// instruction; the owner record's "running" state is published before the
// go-byte, AD-8 step 3), after the first start ended 81 (the second start is
// parked at entry until released), and while the second target is
// demonstrably working — and each attempt must be refused with the §3.2
// sentence. The conversion itself must complete: the target runs, the PDF
// bytes reach the result, nothing is killed.
//
// Only the external converter is fake: it is this test binary at --headless
// (tests/officepreview's init already hosts launcher.ModeArg and
// extracttext.ModeArg here). The launcher, retry decision, scratch record,
// profile reseed, PDF reader, extract-text and the component check all run
// for real. Barrier timing is file-driven: every wait polls a file the child
// or the parent owns, with deadlines, never a fixed sleep against the parent.
//
// RED at a0ad39455: the conversion completes, and every refusal assertion
// fails — the approval is offered and the command runs, the mount is created,
// the config save succeeds — exactly the §3.2 defect this row exists to
// prevent. ("before the go-byte" is approximated by the earliest externally
// observable point of the live call: no production seam exists between the
// check and the go-byte, and adding one is production code, not a test.)

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/officepreview"
)

const (
	publishPlanFile  = "publish-plan.json"
	publishReleaseA  = "release-a"
	publishReleaseC  = "release-c"
	publishReleaseB  = "release-b"
	publishStart1    = "start-1"
	publishExiting81 = "exiting-81"
	publishStart2    = "start-2"
	publishWorking   = "working"
	publishDone      = "start-2-done"
)

// publishPDF is the fixture package's independently specified one-page PDF —
// the info stage really parses it, and the result must be exactly these bytes.
var publishPDF = officepreview.PDF(1)

// publishCoord is the test-owned coordination directory: all choreography
// markers and releases live there, NEVER in the production call dir — the
// gateway removes the call dir (AD-8) the moment Preview returns, before the
// test goroutine observes the result. Only out/document.pdf stays
// CWD-relative, because producing it is the converter's real contract.
var publishCoord = ""

func officePublishPath(name string) string { return filepath.Join(publishCoord, name) }

// The child polls for its plan: the parent writes it after the call dir
// exists, which can be before or after this process was spawned.
func officePublishChildProcess() int {
	deadline := time.Now().Add(30 * time.Second)
	for {
		raw, err := os.ReadFile(publishPlanFile)
		if err == nil {
			var plan struct {
				Coord string `json:"coord"`
			}
			if json.Unmarshal(raw, &plan) != nil || plan.Coord == "" {
				return 76
			}
			publishCoord = plan.Coord
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return 70
		}
		if time.Now().After(deadline) {
			return 71
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(officePublishPath(publishStart1)); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return 72
		}
		if os.WriteFile(officePublishPath(publishStart1), []byte("first start"), 0600) != nil {
			return 73
		}
		if officePublishWaitFor(publishReleaseA) != nil {
			officePublishTrace("start 1: release-a wait failed")
			return 74
		}
		if os.WriteFile(officePublishPath(publishExiting81), []byte("restart requested"), 0600) != nil {
			return 75
		}
		return 81
	}
	if os.WriteFile(officePublishPath(publishStart2), []byte("exit-81 retry start"), 0600) != nil {
		return 77
	}
	// Parked at entry until the parent's barrier-(c) attempts are done: the
	// second start cannot begin any work before release-c exists.
	if officePublishWaitFor(publishReleaseC) != nil {
		officePublishTrace("start 2: release-c wait failed")
		return 78
	}
	if os.WriteFile(officePublishPath(publishWorking), []byte("target is running"), 0600) != nil {
		return 79
	}
	if officePublishWaitFor(publishReleaseB) != nil {
		officePublishTrace("start 2: release-b wait failed")
		return 80
	}
	officePublishTrace("start 2: released, producing the PDF")
	if os.WriteFile(filepath.Join("out", "document.pdf"), publishPDF, 0600) != nil {
		officePublishTrace("write document.pdf failed")
		return 81
	}
	if os.WriteFile(officePublishPath(publishDone), []byte("target finished"), 0600) != nil {
		officePublishTrace("write start-2-done failed")
		return 82
	}
	return 0
}

// officePublishTrace appends the child's step progress to a file in the
// coordination directory so a parent-side wait timeout can show exactly how
// far the converter got. Diagnostic only; never asserted on.
func officePublishTrace(step string) {
	f, err := os.OpenFile(officePublishPath("publish-child-trace"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(step + "\n")
}

func officePublishWaitFor(name string) error {
	deadline := time.Now().Add(30 * time.Second)
	path := officePublishPath(name)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if time.Now().After(deadline) {
			return os.ErrDeadlineExceeded
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func init() {
	if len(os.Args) >= 2 && os.Args[1] == "--headless" {
		os.Exit(officePublishChildProcess())
	}
}

// publishShellMode resolves Auto for every call — the T-88 shell attempt must
// reach the D7 pre-flight exactly as an agent's Auto-mode call would.
type publishShellMode struct{}

func (publishShellMode) ResolveShellMode(context.Context, string, string) tools.ShellMode {
	return tools.ShellModeAuto
}

// publishApprover counts every consultation: the §3.2 rule is that an
// overlapping write is NEVER offered for approval, with either answer.
type publishApprover struct {
	calls int
}

func (a *publishApprover) RequestShellApproval(_ context.Context, _, _, _, _, _ string, _ map[string]any) (bool, string, time.Duration) {
	a.calls++
	return true, "", 0 // scripted "Allow"; zero duration = approve once (loop_policy requestApprovalFor)
}
