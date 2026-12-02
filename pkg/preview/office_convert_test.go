//go:build darwin || linux

package preview

// Epic #2034 landing 1 — Service.ConvertOffice, the thin wrapper over the
// EXISTING conversion path (spec §10 T-3, T-4, T-5; §4.2; FR-006, FR-009,
// FR-010, FR-011, FR-013; S-1, S-5, S-8, S-9, S-11, S-18, datasets D-18/D-24).
//
// RED reason (whole file): Service.ConvertOffice does not exist — the compile
// error names exactly the spec-named symbol (§4.2), the accepted RED form for
// a missing spec-named Go symbol. The Convert* enum constants it asserts are
// likewise named by §4.2 ("a small ConvertOutcome enum — ConvertNotSetUp /
// ConvertTimedOut / ConvertCancelled / ConvertFailed — plus a SafeMessage …
// and a Detail").
//
// ASSUMED WRAPPER SHAPE, stated for GREEN reconciliation (§4.2 leaves the
// container's name "to the implementer within this shape"): the tests assume
//
//	res, err := svc.ConvertOffice(ctx, adm, data, ext)
//
// with res.Outcome (the Convert* enum), res.PDF ([]byte), res.SafeMessage
// (string) and res.Detail (string). `adm` is passed nil: §4.2 puts
// Admit(ctx, true) INSIDE the wrapper after the cache lookup ("a hit never
// queues behind a LibreOffice run"), and Admission.Release is
// nil-receiver-safe by design. If the implementation lands with a different
// container or signature, reconciling these tests is test-side work owned by
// this author (one author per feature; CHECK is a separate instance).
//
// Every expected value derives from the spec: the fixed sentences are §3.2's
// catalogue, the classification rows are §4.2's outcome list, the component
// sentence rule is FR-006, no-path/no-reason rules are FR-005. The conversion
// itself is the unchanged pkg/preview path (FR-013): the fake converter is the
// package's own process-edge pattern — real launcher, real confinement, real
// scratch lifecycle — with only the converter binary substituted (this test
// binary at --headless, dispatched by programs_test.go's init).

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// §3.2 catalogue oracles. The generic failure sentence is the spec's verbatim
// catalogue entry; the register substring and the stated limit are the spec's
// message RULES (§3.2: wording may move under omnipus-voice, the rules may
// not).
const (
	officeConvertSentenceGeneric  = "LibreOffice could not convert this file into a PDF."
	officeConvertSentenceRegister = "omnipus office register <folder>"
	officeConvertSentenceTimeout  = "120"
)

// officeConvertService builds a real Service whose office component resolves
// to the test binary registered as the converter — the gatefix fixture (an
// own-folder-safe root plus a directly written manifest), reused from
// gatefix_office_selection_test.go.
func officeConvertService(t *testing.T) *Service {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	home := t.TempDir()
	const exeName = "office-convert-fixture"
	root := gatefixInstallOffice(t, exeName)
	gatefixRegisterOffice(t, home, root, exeName)
	svc, err := New(Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
	require.NoError(t, err)
	require.Equal(t, "ready", svc.ComponentStatus().Office,
		"instrument: the fixture registration must resolve so the conversion path is really attempted")
	return svc
}

// officeConvertServiceWithoutComponent builds a real Service over an empty
// component home: no office component resolves there.
func officeConvertServiceWithoutComponent(t *testing.T) *Service {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	home := t.TempDir()
	svc, err := New(Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
	require.NoError(t, err)
	require.NotEqual(t, "ready", svc.ComponentStatus().Office,
		"instrument: no component is registered in this home")
	return svc
}

// officeHookBehavior arms testHookConverterStart to write the behavior file
// into the converter's work folder JUST IN TIME — the hook runs synchronously
// before the program runs (confine.go's observedBy contract), and a
// Service-level call creates its scratch folder inside the wrapper, where the
// test cannot pre-write it. Returns the real converter-start counter.
// Behaviors rotate over successive starts; the last one repeats.
func officeHookBehavior(t *testing.T, behaviors ...string) *atomic.Int64 {
	t.Helper()
	require.NotEmpty(t, behaviors)
	starts := &atomic.Int64{}
	previous := testHookConverterStart
	testHookConverterStart = func(cs converterStart) {
		n := starts.Add(1)
		idx := int(n) - 1
		if idx >= len(behaviors) {
			idx = len(behaviors) - 1
		}
		work := officeHookWorkDir(t, cs.args)
		require.NoError(t, os.WriteFile(filepath.Join(work, "behavior"), []byte(behaviors[idx]), 0o600),
			"instrument: the behavior file must reach the converter's work folder before it reads it")
	}
	t.Cleanup(func() { testHookConverterStart = previous })
	return starts
}

// officeHookWorkDir derives the converter's working folder from the captured
// command line: --outdir is <work>/out (programs.go builds the args).
func officeHookWorkDir(t *testing.T, args []string) string {
	t.Helper()
	for i, arg := range args {
		if arg == "--outdir" && i+1 < len(args) {
			return filepath.Dir(args[i+1])
		}
	}
	require.Fail(t, "instrument: the captured start carries no --outdir", "args: %v", args)
	return ""
}

func TestServiceConvertOffice_SuccessUsesExistingConversionPath(t *testing.T) {
	// The hook seam fires only on a confined start (confine.go::observedBy
	// returns early when no policy is active), so the test must run confined:
	// on Linux inside the freshly primed child, on darwin in-process.
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	starts := officeHookBehavior(t, "valid")

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	res, err := svc.ConvertOffice(ctx, nil, []byte("authorized harmless input"), ".docx")
	require.NoError(t, err)
	require.Equal(t, []byte("%PDF-fixture"), res.PDF,
		"the wrapper returns the conversion's PDF bytes unchanged (§4.2 step 6)")
	require.Equal(t, int64(1), starts.Load(),
		"the conversion ran through the EXISTING path — one real confined converter start (FR-013)")
}

func TestServiceConvertOffice_Classification(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	t.Run("component problem is not set up, names the fix, leaks nothing", func(t *testing.T) {
		svc := officeConvertServiceWithoutComponent(t)
		starts := officeHookBehavior(t, "valid") // must never fire

		ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
		defer cancel()
		res, err := svc.ConvertOffice(ctx, nil, []byte("source bytes"), ".docx")
		require.NoError(t, err)
		require.Equal(t, ConvertNotSetUp, res.Outcome, "a component problem classifies not set up (§4.2 step 1)")
		require.Contains(t, res.SafeMessage, officeConvertSentenceRegister,
			"the fixed sentence names the fix (FR-006)")
		require.NotEqual(t, "", res.Detail,
			"the specific problem is carried for the server log (§3.2/§4.4: Detail never reaches the wire)")
		require.NotContains(t, res.SafeMessage, res.Detail,
			"the component reason must never reach the wire (FR-005/FR-006)")
		require.Equal(t, int64(0), starts.Load(), "no converter start happens for a component problem")
	})

	t.Run("deadline classifies timed out with the limit stated, and releases the slot", func(t *testing.T) {
		svc := officeConvertService(t)
		officeHookBehavior(t, "officecache_stall")

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		res, err := svc.ConvertOffice(ctx, nil, []byte("source bytes"), ".docx")
		require.NoError(t, err)
		require.Equal(t, ConvertTimedOut, res.Outcome, "an exceeded deadline classifies timed out (§4.2)")
		require.Contains(t, res.SafeMessage, officeConvertSentenceTimeout,
			"the fixed sentence states the time limit (§3.2)")
		require.NotContains(t, res.SafeMessage, "scratch", "no internal path or reason talk (FR-005)")

		// S-8's second half: the office slot is released afterwards — a
		// following conversion succeeds through the same single slot.
		follow := officeHookBehavior(t, "valid")
		ctx2, cancel2 := context.WithTimeout(context.Background(), CallTimeout)
		defer cancel2()
		res2, err2 := svc.ConvertOffice(ctx2, nil, []byte("other source bytes"), ".docx")
		require.NoError(t, err2)
		require.Equal(t, int64(1), follow.Load(), "the follow-up conversion really ran (slot was released)")
		require.Equal(t, []byte("%PDF-fixture"), res2.PDF)
	})

	t.Run("client cancel classifies cancelled and releases the slot", func(t *testing.T) {
		svc := officeConvertService(t)
		starts := officeHookBehavior(t, "officecache_stall")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			// Cancel once the start is observed, so the classification must be
			// cancelled (not timed out — no deadline is armed on this ctx).
			deadline := time.Now().Add(10 * time.Second)
			for starts.Load() == 0 {
				if time.Now().After(deadline) {
					t.Error("instrument: the converter start was never observed")
					cancel()
					return
				}
				time.Sleep(2 * time.Millisecond)
			}
			cancel()
		}()
		res, err := svc.ConvertOffice(ctx, nil, []byte("source bytes"), ".docx")
		require.NoError(t, err)
		require.Equal(t, ConvertCancelled, res.Outcome,
			"a cancelled client context classifies cancelled (§4.2: failStopped otherwise)")

		// S-18: the slot is released — a following conversion succeeds.
		follow := officeHookBehavior(t, "valid")
		ctx2, cancel2 := context.WithTimeout(context.Background(), CallTimeout)
		defer cancel2()
		res2, err2 := svc.ConvertOffice(ctx2, nil, []byte("other source bytes"), ".docx")
		require.NoError(t, err2)
		require.Equal(t, int64(1), follow.Load(), "the follow-up conversion really ran (slot was released)")
		require.Equal(t, []byte("%PDF-fixture"), res2.PDF)
	})

	t.Run("conversion failure classifies failed with the fixed generic sentence", func(t *testing.T) {
		svc := officeConvertService(t)
		starts := officeHookBehavior(t, "junk_zero") // writes non-PDF output, exits 0

		ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
		defer cancel()
		res, err := svc.ConvertOffice(ctx, nil, []byte("source bytes"), ".docx")
		require.NoError(t, err)
		require.Equal(t, ConvertFailed, res.Outcome, "any other conversion failure classifies failed (§4.2)")
		require.Equal(t, officeConvertSentenceGeneric, res.SafeMessage,
			"the failed message is the fixed catalogue sentence (§3.2's verbatim entry)")
		require.NotContains(t, res.SafeMessage, "no readable PDF",
			"the raw conversion message is never sent (FR-010 — it belongs to the Detail)")
		require.NotContains(t, res.SafeMessage, t.TempDir(), "no absolute path may leak (FR-005)")
		require.NotEqual(t, "", res.Detail, "the classified detail goes to the server log (§4.4)")
		require.Greater(t, starts.Load(), int64(0), "a conversion failure happens after a real start")
	})

	t.Run("a document-kind failure is impossible from conversion (structural pin)", func(t *testing.T) {
		// §4.2: "A failDocument escaping conversion itself is a defect …
		// conversion only produces failProgram/failStopped — every failure
		// site in programs.go's conversion run is programFailure or
		// stopFailure." Pinned on the conversion path's failure-producing
		// functions only: officeStartHooks, officeConversion.run and
		// officeConversion.startOnce are the three functions whose *failure
		// ConvertOffice can observe (run calls the other two, programs.go
		// officeStartHooks calls at run's two start sites). The PDF renderer's
		// classifyProgramError legitimately builds document-kind failures for
		// its own flow (a password-protected or damaged document) and is
		// never called on the office route (FR-027), so it stays outside this
		// pin — FR-013 makes its code not this landing's to change.
		conversionFns := []struct{ recv, name string }{
			{"officeConversion", "run"},
			{"officeConversion", "startOnce"},
			{"", "officeStartHooks"},
		}
		src, err := os.ReadFile("programs.go")
		require.NoError(t, err)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "programs.go", src, parser.SkipObjectResolution)
		require.NoError(t, err)
		bodies := map[string]string{}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			recvName := ""
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				recvType := fd.Recv.List[0].Type
				if star, isStar := recvType.(*ast.StarExpr); isStar {
					recvType = star.X
				}
				if ident, isIdent := recvType.(*ast.Ident); isIdent {
					recvName = ident.Name
				}
			}
			for _, want := range conversionFns {
				if fd.Name.Name == want.name && recvName == want.recv {
					bodies[want.name] = string(src[fset.Position(fd.Pos()).Offset:fset.Position(fd.End()).Offset])
				}
			}
		}
		for _, want := range conversionFns {
			require.Contains(t, bodies, want.name,
				"instrument: %s must be found in programs.go for the pin to cover it", want.name)
			require.NotContains(t, bodies[want.name], "docFailure(",
				"the conversion path (%s) must not produce document-kind failures (§4.2's failDocument defect clause)", want.name)
		}
	})
}

func TestServiceConvertOffice_CacheHitSkipsAdmissionAndStart(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	// Start 1 converts the cached source (drift: its output bytes differ per
	// run, so byte-equality below proves a HIT, not a re-conversion). Start 2
	// is a long stall holding the single office slot while the cached request
	// must be served WITHOUT taking it (FR-011: a hit skips admission).
	starts := officeHookBehavior(t, "officecache_drift", "officecache_stall")

	source := []byte("cache-hit source bytes")

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	first, err := svc.ConvertOffice(ctx, nil, source, ".docx")
	require.NoError(t, err)
	firstPDF := first.PDF
	require.Equal(t, int64(1), starts.Load(), "instrument: the first call converted")

	// Hold the office slot with a long conversion and wait until it is really
	// running (its start is observed — the hook fires after admission).
	holdCtx, holdCancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer holdCancel()
	held := make(chan error, 1)
	go func() {
		_, holdErr := svc.ConvertOffice(holdCtx, nil, []byte("long running source bytes"), ".docx")
		held <- holdErr
	}()
	waitForConverterStarts(t, starts, 2, 15*time.Second)

	// The cached open must be served from the cache without the busy office
	// slot. The 8 s budget bounds the assertion: a queued (non-skipping) hit
	// would expire into ConvertTimedOut and fail here instead of hanging.
	hitCtx, hitCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer hitCancel()
	second, err := svc.ConvertOffice(hitCtx, nil, source, ".docx")
	require.NoError(t, err)
	require.Equal(t, firstPDF, second.PDF,
		"the second open returns the FIRST conversion's cached bytes, not a new conversion (FR-011/FR-012)")
	require.Equal(t, int64(2), starts.Load(), "a cache hit must not start a new conversion (FR-011)")

	holdCancel()
	require.NoError(t, <-held, "instrument: the holding call ends when its context is cancelled")
}

// Gate fix round — silent-failure finding 2 (epic #2034): a request that
// missed the cache and QUEUED for the single office slot must take the PDF
// the first call cached, not convert again. Spec §4.2 (the cache lookup is
// the wrapper's own step 2; the admission its step 3), US-3/H-6 (two tabs,
// both render, neither errors), FR-009 (the 120 s budget covers the queue
// wait — a waiter that converts again spends its remaining budget on a
// redundant run and times out while the answer is already in memory).
//
// Expected values are derived, not observed: exactly ONE converter start
// (the first call's), the second call's outcome ConvertOK, and the second
// call's bytes EQUAL the first call's — load-bearing because the
// officecache_slow fixture's output drifts per run, so equal bytes can only
// be the cached ones. RED today (reason named in the assertions): the cache
// is consulted only before Admit (pkg/preview/office_convert.go
// ::ConvertOffice), so the waiter starts its own slow conversion after the
// slot frees, and its 4 s budget — shorter than its own fresh conversion
// would be, long enough for the cache hit once the first finishes — expires
// into ConvertTimedOut with two starts recorded.
func TestServiceConvertOffice_WaiterTakesCachedPDFNotASecondConversion(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	// Start 1: a bounded 2.5 s stall, then a drifting conversion (succeeds and
	// caches). Start 2 must never happen; if it does (the bug), the stall
	// fixture parks until the waiter's own deadline kills it, which is what
	// turns the missing re-check into the observable ConvertTimedOut.
	starts := officeHookBehavior(t, "officecache_slow2500", "officecache_stall")

	source := officeCacheSource("queued waiter")

	// First call: takes the slot, stalls 2.5 s, succeeds, caches. Its 10 s
	// budget comfortably covers the fixture stall.
	firstCtx, firstCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer firstCancel()
	type officeCallResult struct {
		res *ConvertResult
		err error
	}
	firstCh := make(chan officeCallResult, 1)
	go func() {
		res, err := svc.ConvertOffice(firstCtx, nil, source, ".docx")
		firstCh <- officeCallResult{res, err}
	}()
	// The hook fires after admission, so one observed start means the first
	// call HOLDS the slot: the second call launched now can only queue.
	waitForConverterStarts(t, starts, 1, 15*time.Second)

	// Second call, SAME bytes: budget 4 s — shorter than its own fresh
	// conversion (the slot frees at ~2.5 s, leaving under the fixture's 2.5 s
	// stall), long enough for the cache hit the moment the first finishes.
	secondCtx, secondCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer secondCancel()
	secondCh := make(chan officeCallResult, 1)
	go func() {
		res, err := svc.ConvertOffice(secondCtx, nil, source, ".docx")
		secondCh <- officeCallResult{res, err}
	}()

	first := <-firstCh
	require.NoError(t, first.err)
	require.NotNil(t, first.res)
	require.Equal(t, ConvertOK, first.res.Outcome,
		"instrument: the slow first call really converted and cached through the unchanged path (FR-013)")

	second := <-secondCh
	require.NoError(t, second.err)
	require.NotNil(t, second.res)
	require.Equal(t, ConvertOK, second.res.Outcome,
		"RED reason (silent-failure finding 2): the waiter re-checked the cache only before Admit, so after the slot freed it started its own conversion and its budget expired — the answer was already in memory. Expected the cached ConvertOK (spec §4.2/US-3)")
	require.Equal(t, first.res.PDF, second.res.PDF,
		"the waiter returns the FIRST conversion's cached bytes; the fixture output drifts per run, so equal bytes cannot be a second conversion (spec §4.3, addendum point 4)")
	require.Equal(t, int64(1), starts.Load(),
		"exactly one converter start: the queued call must not start LibreOffice again after the slot freed (silent-failure finding 2, US-3/H-6)")
}

func waitForConverterStarts(t *testing.T, starts *atomic.Int64, want int64, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for starts.Load() < want {
		if time.Now().After(deadline) {
			require.Fail(t, "instrument: the converter start never happened",
				"want %d starts, saw %d", want, starts.Load())
		}
		time.Sleep(2 * time.Millisecond)
	}
}
