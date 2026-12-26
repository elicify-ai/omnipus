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
// The row has three legs and every one of them always runs, counts and
// reports on its own; the verdict comes at the end and lists every reason
// together, so no leg can hide another. The fixed-order leg performs the
// write on the thread the start step ran on — the deterministic worst case
// of the thread lottery. The start thread is then unlocked back to the
// pool on purpose, and the loop leg writes from ordinary pool threads and
// counts tried and refused (a CI-sized loop; a larger count belongs to a
// load run, not to a unit test) while a 16-thread census samples the pool
// — so a change that hands a restricted thread back for ordinary work is
// caught by ordinary work too. The census count is a verdict of its own:
// any sampled thread still carrying the start rules fails the test even
// when every write happened to succeed.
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
// reports a refusal reason, if any. The tool's error flag is judged
// directly: an error result is a refusal even when the tool gave it an
// empty text, which must never read as success.
func omni2357WriteOnce(project string, name string) string {
	ctx := tools.WithTurnID(
		tools.WithTranscriptSessionID(
			tools.WithAgentID(context.Background(), "agent-2357"), "session-2357"),
		"turn-2357")
	writer := tools.NewWriteFileTool(project, false)
	target := filepath.Join(project, name)
	result := writer.Execute(ctx, map[string]any{"path": target, "content": "omnipus-2357-probe"})
	if result.IsError {
		return fmt.Sprintf("write_file reported an error: %s", result.ForLLM)
	}
	data, readErr := os.ReadFile(target)
	if readErr != nil {
		return fmt.Sprintf("tool reported success but the file is unreadable: %v", readErr)
	}
	if string(data) != "omnipus-2357-probe" {
		return fmt.Sprintf("tool reported success but the file content is %q", string(data))
	}
	return ""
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
		// on — the deterministic worst case of the thread lottery. The leg
		// reports its own count and never ends the run: the loop and the
		// census below run whatever this leg shows, and the verdict at the
		// end lists every reason together.
		fixedReason := omni2357WriteOnce(project, "fixed-order.txt")
		if fixedReason == "" {
			fmt.Fprintln(os.Stderr, "LEG fixed-order: tried=1 refused=0")
		} else {
			fmt.Fprintf(os.Stderr, "LEG fixed-order: tried=1 refused=1 (%s)\n", fixedReason)
		}

		// The start thread goes back to the pool on purpose before the loop
		// leg: the loop and the census must sample the whole pool — the
		// thread the start used included — so a change that hands a
		// restricted thread back for ordinary work is caught by ordinary
		// work, not only by the fixed order.
		runtime.UnlockOSThread()

		// Loop leg: writes from ordinary pool threads. On the unfixed code
		// this leg was refused too — 392 of 800 writes over twenty runs,
		// between 14 and 25 per run — because the restricted start thread
		// goes back into this very pool and ordinary writes keep hitting
		// it.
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
		fmt.Fprintf(os.Stderr, "LEG loop: tried=%d refused=%d\n", omni2357WriteLoopCount, refused.Load())

		// Thread census, so a refusal count is interpretable: how many of
		// the pool's threads carry the start rules right now. Counters are
		// atomic — the census goroutines run in parallel. On the unfixed
		// code the census found restricted threads in 14 of 20 runs (from
		// 1 to 10 of the 16 samples) and none in the other 6 — sixteen
		// samples can miss, which is why the census is one reason of
		// three, not the only one.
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
		fmt.Fprintf(os.Stderr, "LEG census: %d of 16 sampled working threads carry the start rules\n", restrictedThreads.Load())

		if instrumentBroken.Load() {
			fmt.Fprintln(os.Stderr, "INSTRUMENT BROKEN during the thread census")
			done <- omni2357ExitInstrument
			return
		}

		// The verdict comes at the end, with every leg's reason together:
		// no leg ends the run, so a refusal in one can never hide the
		// others. Each reason keeps its own message — the fixed-order
		// refusal, the loop refusals and the census count are three
		// different findings.
		var reasons []string
		if fixedReason != "" {
			reasons = append(reasons, "the fixed-order write into the connected project was refused: "+fixedReason)
		}
		if n := refused.Load(); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d of %d loop writes into the connected project were refused", n, omni2357WriteLoopCount))
		}
		if n := restrictedThreads.Load(); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d of 16 sampled working threads carry the start rules — no working thread may; the pool serves the gateway's own writes", n))
		}
		if len(reasons) > 0 {
			for _, r := range reasons {
				fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", r)
			}
			done <- omni2357ExitViolation
			return
		}
		fmt.Fprintf(os.Stderr, "all legs clean after the start step: the fixed-order write worked, %d loop writes worked (0 refused), 0 of 16 sampled threads carry the start rules\n",
			omni2357WriteLoopCount)
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}
