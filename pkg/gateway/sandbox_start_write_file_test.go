//go:build linux

// Issue #2357: write_file into a connected project works after the start
// step.
//
// The connected project is a folder outside every start rule (never in the
// data folder, /tmp, the temp dir, or the allowed paths). The write is made
// by the real write_file tool of the program, executed in-process — the
// gateway's own writes, which come from the same pool of threads as
// everything else the gateway does. A write on a thread carrying the start
// rules is refused by the kernel because the rules do not cover the
// project; unlike a shell command, an in-process write does not retire the
// thread, so it can keep hitting restricted threads.
//
// The fixed-order leg performs the write on the thread the start step ran
// on — the deterministic worst case of the thread lottery. On the unfixed
// code that write is refused, and the test fails before the loop runs. The
// start thread is then unlocked back to the pool on purpose, and the loop
// leg writes from ordinary pool threads and counts refusals (a CI-sized
// loop; a larger count belongs to a load run, not to a unit test) while a
// 16-thread census samples the pool — so a change that hands the restricted
// thread back for ordinary work is caught by ordinary work too. A zero
// refusal count is logged with the census so it is interpretable.
//
// Expected values: the issue (the gateway's own writes come from the same
// pool of threads, and a refusal on such a thread can repeat until the
// scheduler moves the work elsewhere). The tool is the real one; nothing
// about it was mocked.

package gateway

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	omni2357WriteFileChildEnv = "OMNIPUS_2357_WRITE_FILE_CHILD"
	omni2357WriteLoopCount    = 40
)

// TestGatewaySandboxStartWriteFileIntoConnectedProjectWorks runs the real
// start step in a child process and then writes into the connected project
// with the real write_file tool — once on the thread the start ran on
// (fixed order), then in a loop from ordinary threads: the writes work
// after the start step. On the unfixed code the fixed-order write is
// refused and this test fails.
func TestGatewaySandboxStartWriteFileIntoConnectedProjectWorks(t *testing.T) {
	if os.Getenv(omni2357WriteFileChildEnv) == "1" {
		runStartWriteFileChild()
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357WriteFileChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

// omni2357WriteOnce performs one real write_file call into the project and
// reports the tool's error text, if any.
func omni2357WriteOnce(project string, name string) string {
	ctx := tools.WithTurnID(
		tools.WithTranscriptSessionID(
			tools.WithAgentID(context.Background(), "agent-2357"), "session-2357"),
		"turn-2357")
	writer := tools.NewWriteFileTool(project, false)
	target := filepath.Join(project, name)
	result := writer.Execute(ctx, map[string]any{"path": target, "content": "omnipus-2357-probe"})
	if !result.IsError {
		data, readErr := os.ReadFile(target)
		if readErr != nil {
			return fmt.Sprintf("tool reported success but the file is unreadable: %v", readErr)
		}
		if string(data) != "omnipus-2357-probe" {
			return fmt.Sprintf("tool reported success but the file content is %q", string(data))
		}
		return ""
	}
	return result.ForLLM
}

func runStartWriteFileChild() {
	omni2357RequireLandlock()
	home, project, outside := omni2357ChildDirsFromEnv()

	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()

		if restricted, perr := omni2357ProbeThreadRestricted(outside); perr != nil || restricted {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN before the start: restricted=%v err=%v\n", restricted, perr)
			done <- omni2357ExitInstrument
			return
		}
		if err := omni2357ApplySandbox("enforce", home); err != nil {
			fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
			done <- omni2357ExitViolation
			return
		}

		// Fixed-order leg: the write runs on the thread the start step ran
		// on. The refusal must show here as this test's failure. On the
		// unfixed code this leg is where the test fails — the loop below
		// never runs there because the child exits here.
		if errText := omni2357WriteOnce(project, "fixed-order.txt"); errText != "" {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: write_file into the connected project refused after the start step: %s\n", errText)
			done <- omni2357ExitViolation
			return
		}

		// The start thread goes back to the pool on purpose before the loop
		// leg: on the unfixed code nothing reaches this point, and on a
		// fixed start the loop and the census must sample the whole pool —
		// the thread the start used included — so a change that hands the
		// restricted thread back for ordinary work is caught by ordinary
		// work, not only by the fixed order.
		runtime.UnlockOSThread()

		// Loop leg: writes from ordinary pool threads.
		var refused atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < omni2357WriteLoopCount; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				if errText := omni2357WriteOnce(project, fmt.Sprintf("loop-%d.txt", n)); errText != "" {
					refused.Add(1)
					fmt.Fprintf(os.Stderr, "LOOP REFUSAL %d: %s\n", n, errText)
				}
			}(i)
		}
		wg.Wait()

		// Thread census, so a refusal count is interpretable: how many of
		// the pool's threads carry the start rules right now. Counters are
		// atomic — the census goroutines run in parallel.
		var restrictedThreads atomic.Int64
		var instrumentBroken atomic.Bool
		var census sync.WaitGroup
		for i := 0; i < 16; i++ {
			census.Add(1)
			go func() {
				defer census.Done()
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				r, e := omni2357ProbeThreadRestricted(outside)
				if e != nil {
					instrumentBroken.Store(true)
					return
				}
				if r {
					restrictedThreads.Add(1)
				}
			}()
		}
		census.Wait()

		if refused.Load() > 0 {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %d of %d loop writes into the connected project were refused (census: %d of 16 sampled threads carry the start rules)\n",
				refused.Load(), omni2357WriteLoopCount, restrictedThreads.Load())
			done <- 3 // loop-leg violation; still fails the test
			return
		}
		if instrumentBroken.Load() {
			fmt.Fprintln(os.Stderr, "INSTRUMENT BROKEN during the thread census")
			done <- omni2357ExitInstrument
			return
		}
		fmt.Fprintf(os.Stderr, "%d writes into the connected project succeeded after the start step (census: %d of 16 sampled threads carry the start rules)\n",
			omni2357WriteLoopCount, restrictedThreads.Load())
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}
