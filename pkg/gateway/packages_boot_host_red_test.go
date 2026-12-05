package gateway

// #1094 worker21 boot integration, not an engine test with a fake Host.
// Traces to: /workspace/logs/1094/spec-base.md line 516 (J3), lines 1140–1148
// (BASE-S-44 receipt log and BASE-S-40 before-image reopened at recovery);
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// ruling 102 (lines 366–368) and ruling 103 (lines 373–379).
//
// Registration is isolated in a child of the already-built test binary so a
// probe kind never leaks into other tests' global kind registry. No compiler,
// build tool, network listener or model call is started by the child.

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const worker21BootChildEnv = "OMNIPUS_WORKER21_BOOT_CHILD"

func worker21InBootChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(worker21BootChildEnv) == t.Name() {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.v")
	cmd.Env = append(os.Environ(), worker21BootChildEnv+"="+t.Name())
	raw, err := cmd.CombinedOutput()
	t.Logf("isolated production-boot test:\n%s", raw)
	// Traces to: base J3 line 516; CA102: the real boot path must undo items,
	// not merely pass an engine fixture supplied with a fake Host.
	require.NoError(t, err, "isolated boot assertions failed: %s", raw)
	return false
}

// Only Undo is the probe. The embedded existing test kind supplies the rest
// of ItemKind, which this rolling-back journal must never need to call.
// The observable effect is a real write outside staging: a removed journal
// alone is not evidence that the kind's inverse actually ran.
type worker21BootKind struct {
	*gwLoopKind
	undo func(omnpkg.Host, omnpkg.JournalItem) error
}

func (k *worker21BootKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	return k.undo(h, it)
}

func worker21BootPrivateFile(t *testing.T, private *omnpkg.DirStore, name, content string) {
	t.Helper()
	w, err := private.Create(name)
	// Traces to: base BASE-S-40/44 lines 1140–1148: real persisted recovery inputs.
	require.NoError(t, err)
	n, writeErr := io.WriteString(w, content)
	closeErr := w.Close()
	// Traces to: base BASE-S-40/44 lines 1140–1148: before-image/receipt bytes must really be saved.
	require.NoError(t, writeErr)
	// Traces to: base BASE-S-40/44 lines 1140–1148: no partial fixture write.
	require.Equal(t, len(content), n)
	// Traces to: base BASE-S-40/44 lines 1140–1148: close syncs the private file.
	require.NoError(t, closeErr)
}

// Traces to: /workspace/logs/1094/spec-base.md line 516 and lines 1140–1148;
// CA102 and CA103 points 3/5. Given an unfinished item-only journal, When the
// REAL pre-roster startup runs, Then its kind gets the one real packageHost,
// its before-image and receipt, and an open vault before an agent loop exists.
func Test1094BootHost_ProductionRecoveryBeforeRoster(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalStarted, omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		t.Run(string(state), func(t *testing.T) {
			if !worker21InBootChild(t) {
				return
			}
			home := b2BootHome(t, nil)
			const stagingID = "21212121-2121-4121-8121-212121212121"
			dir := filepath.Join(home, "backups", ".staging", stagingID)
			private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
			// Traces to: base BASE-S-40/44 lines 1140–1148: recovery reopens this actual store.
			require.NoError(t, err)
			worker21BootPrivateFile(t, private, "before", "worker21-before-image")
			item := omnpkg.JournalItem{Kind: "w21_boot_host", Ref: "w21_boot_host:item",
				Target: "worker21-target", Action: omnpkg.ItemActionMerge,
				State: omnpkg.ItemStateWritten, Phase: 10, Before: "before", Receipts: "w21-receipts"}
			writtenRun := &omnpkg.RunContext{Private: private}
			receipts := writtenRun.Receipts(&item)
			// Traces to: base BASE-S-44 line 1141: plan and two real done chunks, not a surrogate file.
			require.NoError(t, receipts.Plan([]string{"candidate-a", "candidate-b", "not-completed"}))
			// Traces to: base BASE-S-44 line 1141: only completed work is in done chunks.
			require.NoError(t, receipts.Done([]string{"candidate-a"}))
			// Traces to: base BASE-S-44 line 1141: a second chunk is written without a checkpoint.
			require.NoError(t, receipts.Done([]string{"candidate-b"}))
			// Traces to: base BASE-S-44 line 1140: the writer has closed the store before restart.
			require.NoError(t, private.Close())
			j := omnpkg.NewImportJournal(state, stagingID, "", nil)
			j.Version, j.UndoPolicy, j.Items = omnpkg.JournalVersionItems, omnpkg.UndoAutomatic, []omnpkg.JournalItem{item}
			// Traces to: base J3 line 516: seed the exact unfinished state startup must recover.
			require.NoError(t, omnpkg.WriteJournal(dir, j))
			effectPath := filepath.Join(home, "worker21-undo-effect.txt")
			// Traces to: CA102: a positive side-effect baseline prevents fake recovery success.
			require.NoError(t, os.WriteFile(effectPath, []byte("not-undone"), 0o600))

			ctx, cancel := context.WithCancel(context.Background())
			cancel() // same pre-roster boot fixture as b2Boot; no listener or provisioning.
			rc := &runContextWithOptions{ctx: ctx, homePath: home,
				configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
			calls := 0
			kind := &worker21BootKind{gwLoopKind: &gwLoopKind{info: omnpkg.KindInfo{
				Type: item.Kind, Order: 80, WritePhase: 10, PublishPhase: 10,
			}}}
			kind.undo = func(h omnpkg.Host, it omnpkg.JournalItem) error {
				calls++
				// Traces to: CA103 point 3: one production Host type, not a second boot implementation.
				require.IsType(t, (*packageHost)(nil), h)
				// Traces to: CA103 point 3: deps retain the actual home and boot config object.
				require.Equal(t, home, h.Home())
				// Traces to: CA103 point 3 and B4 line 263: the exact object later passed to roster/loop.
				require.Same(t, rc.cfg, h.RunningConfig())
				// Traces to: CA103 point 3: this is boot, before the loop exists.
				require.Nil(t, rc.agentLoop)
				// Traces to: CA103 point 5: recovery already has the open credential store.
				require.NotNil(t, rc.credStore)
				// Traces to: CA103 point 5: a failed unlock must not reach recovery.
				require.False(t, rc.credStore.IsLocked())
				// Traces to: base J3 line 516: forward recovery uses automatic undo.
				require.Equal(t, omnpkg.UndoAutomatic, h.Run().UndoPolicy)
				// Traces to: base J3 line 516: kind is actually running recovery, not preview/apply.
				require.Equal(t, omnpkg.RunOpRecover, h.Run().Op)
				// Traces to: base BASE-S-40/44 lines 1140–1148: the boot Host reopened the private store.
				require.NotNil(t, h.Run().Private)
				for name, want := range map[string]string{it.Before: "worker21-before-image"} {
					r, openErr := h.Run().Private.Open(name)
					// Traces to: base BASE-S-40/44 lines 1140–1148: reopen the original file by its name.
					require.NoError(t, openErr)
					body, readErr := io.ReadAll(r)
					closeErr := r.Close()
					// Traces to: base BASE-S-40/44 lines 1140–1148: actual persisted content, not presence only.
					require.NoError(t, readErr)
					// Traces to: base BASE-S-40/44 lines 1140–1148: read errors cannot be swallowed.
					require.NoError(t, closeErr)
					// Traces to: base BASE-S-40/44 lines 1140–1148: exact original bytes survive reopening.
					require.Equal(t, want, string(body))
				}
				log := h.Run().Receipts(&it)
				planned, planErr := log.Planned()
				// Traces to: base BASE-S-44 line 1143: Planned returns exactly the written candidates.
				require.NoError(t, planErr)
				// Traces to: base BASE-S-44 line 1143: no candidate is silently dropped or fabricated.
				require.Equal(t, []string{"candidate-a", "candidate-b", "not-completed"}, planned)
				completed, completedErr := log.Completed()
				// Traces to: base BASE-S-44 line 1143: List discovers both chunks without a checkpoint.
				require.NoError(t, completedErr)
				// Traces to: base BASE-S-44 line 1143: only completed entries, in chunk order.
				require.Equal(t, []string{"candidate-a", "candidate-b"}, completed)
				return os.WriteFile(effectPath, []byte("undone:"+it.Target), 0o600)
			}
			omnpkg.RegisterKind(kind)
			bootErr, stop := rc.loadConfigAndProvider()
			if rc.credStore != nil {
				t.Cleanup(rc.credStore.Close)
			}
			// Traces to: base J3 line 516: recovery runs inside startup before the first roster load returns.
			require.NoError(t, bootErr)
			// Traces to: CA102: boot recovery is real work, not a startup stop.
			require.False(t, stop)
			// Traces to: CA102: every registered boot-capable kind receives a boot Host.
			require.Equal(t, 1, calls, "RED at 3bc5a1f53: packageRecoveryOps carries no Host, so the real boot never calls this inverse")
			// Traces to: CA102: real inverse side effects must be visible before roster/listener startup.
			require.Equal(t, "undone:"+item.Target, string(worker21HostFile(t, effectPath)))
			// Traces to: base J3 line 516: a successfully undone item is not left rollback_incomplete.
			require.NoFileExists(t, filepath.Join(dir, omnpkg.JournalName))
			// Traces to: base J3 line 516: roster was loaded only after this recovery point.
			require.NotEmpty(t, rc.cfg.Agents.List)
			// Traces to: CA103 point 3: agent loop construction has not been used to fake a boot Host.
			require.Nil(t, rc.agentLoop)
		})
	}
}

// Traces to: CA103 point 3 (line 375). The exact constructor and dependency
// type are absent at the pinned base. No guessed field names, AST-only shape
// surrogate, or second production Host type is introduced to satisfy the row.
func Test1094BootHost_ConstructorAndSharedPersistence(t *testing.T) {
	// Traces to: CA103 points 3–4 (lines 375–376): one constructor, one config-write body.
	t.Fatal("BLOCKED: newPackageHost(packageHostDeps, actor, run) and packageHostDeps do not exist at 3bc5a1f53 — required by CA ruling 103 points 3–4; assert boot/request dependency injection and one shared write body against the actual declarations when BE1 supplies them")
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 263;
// CA103 points 3–4 (lines 375–376): mutate the SAME rc.cfg later passed on.
func Test1094BootHost_UpdateConfigBeforeRoster(t *testing.T) {
	// Traces to: B4 R3 line 263 and CA103 point 3: boot deps must carry rc.cfg plus its writer.
	t.Fatal("BLOCKED: the boot dependency constructor/config writer is absent at 3bc5a1f53 — required by /workspace/logs/1094/spec-b4-connectors.md line 263 and CA ruling 103 points 3–4; write two different boot config changes, assert config.json read-back and the exact rc.cfg object before roster/loop construction")
}

// Traces to: CA102 line 368; /workspace/logs/1094/spec-base.md line 516.
// A real ErrNeedsRunningGateway from one kind must not prevent a different,
// boot-capable kind from finishing. Use the actual sentinel already declared
// in omnpkg/host.go; never substitute an unrelated errors.New.
func Test1094BootHost_NeedsRunningGatewayDeferredPerKind(t *testing.T) {
	if !worker21InBootChild(t) {
		return
	}
	home := b2BootHome(t, nil)
	const id = "21212121-2121-4121-8121-212121212122"
	dir := filepath.Join(home, "backups", ".staging", id)
	const readyType, liveType = "w21_boot_ready", "w21_boot_needs_live"
	readyCalls, liveCalls := 0, 0
	effect := filepath.Join(home, "worker21-ready-effect.txt")
	// Traces to: CA102 line 368: prove the boot-capable inverse actually changes state.
	require.NoError(t, os.WriteFile(effect, []byte("not-undone"), 0o600))
	ready := &worker21BootKind{gwLoopKind: &gwLoopKind{info: omnpkg.KindInfo{Type: readyType, Order: 80, WritePhase: 10}}}
	ready.undo = func(_ omnpkg.Host, _ omnpkg.JournalItem) error {
		readyCalls++
		return os.WriteFile(effect, []byte("boot-capable-kind-undone"), 0o600)
	}
	live := &worker21BootKind{gwLoopKind: &gwLoopKind{info: omnpkg.KindInfo{Type: liveType, Order: 81, WritePhase: 10}}}
	live.undo = func(_ omnpkg.Host, _ omnpkg.JournalItem) error {
		liveCalls++
		return omnpkg.ErrNeedsRunningGateway
	}
	omnpkg.RegisterKind(ready)
	omnpkg.RegisterKind(live)
	j := omnpkg.NewImportJournal(omnpkg.JournalRollingBack, id, "", nil)
	j.Version, j.UndoPolicy = omnpkg.JournalVersionItems, omnpkg.UndoAutomatic
	j.Items = []omnpkg.JournalItem{
		{Kind: readyType, Ref: readyType + ":ready", Target: "ready", State: omnpkg.ItemStateWritten, Action: omnpkg.ItemActionAdd, Phase: 10},
		{Kind: liveType, Ref: liveType + ":waiting", Target: "waiting", State: omnpkg.ItemStateWritten, Action: omnpkg.ItemActionAdd, Phase: 10},
	}
	// Traces to: base J3 line 516: seed real backwards recovery, with the live-dependent kind first in reverse order.
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	rc := b2Boot(t, home)
	// Traces to: CA102 line 368: gateway-dependent work is deferred, never a fatal boot error.
	require.NotNil(t, rc.cfg)
	// Traces to: CA102 line 368: only the live-dependent kind waits; other kinds still execute.
	require.Equal(t, 1, readyCalls)
	// Traces to: CA102 line 368: the real live-dependent inverse was attempted, not globally bypassed.
	require.Equal(t, 1, liveCalls)
	// Traces to: CA102 line 368: the unrelated kind has a durable inverse side effect.
	require.Equal(t, "boot-capable-kind-undone", string(worker21HostFile(t, effect)))
	after, err := omnpkg.ReadJournal(dir)
	// Traces to: CA102 line 368: the deferred item retains the journal for a later pass.
	require.NoError(t, err)
	// Traces to: CA102 line 368: pending work is rollback_incomplete, not a false successful rollback.
	require.Equal(t, omnpkg.JournalRollbackIncomplete, after.State)
	// Traces to: CA102 line 368: checkpoint completed kinds so pass 2 does not repeat them.
	require.Equal(t, omnpkg.ItemStateUndone, after.Items[0].State)
	// Traces to: CA102 line 368: only this specifically named kind still owes work.
	require.Equal(t, liveType+":waiting", after.Items[1].Ref)
	// Traces to: CA102 line 368: a deferred inverse must not be marked undone.
	require.Equal(t, omnpkg.ItemStateWritten, after.Items[1].State)
}

// A test-only composition of the REAL store edge and REAL request Host.
// This supplies no config/credential implementation, and is used only to
// observe the public engine report. It is NOT proof that boot wires its Host;
// ProductionRecoveryBeforeRoster and NeedsRunningGatewayDeferredPerKind
// exercise that separate integration through the real startup path.
type worker21RecoveryWithRealHost struct {
	*packageRecoveryOps
	*packageHost
}

// Traces to: CA102 line 368: deferred is distinct from failed. The public
// RecoveryReport.Failed already exists, so classification can be asserted
// without inventing a Deferred field or a new production result type.
func Test1094BootHost_DeferredNotFailedClassification(t *testing.T) {
	if !worker21InBootChild(t) {
		return
	}
	home := t.TempDir()
	const id, typ = "21212121-2121-4121-8121-212121212123", "w21_deferred_classification"
	dir := filepath.Join(home, "backups", ".staging", id)
	calls := 0
	kind := &worker21BootKind{gwLoopKind: &gwLoopKind{info: omnpkg.KindInfo{Type: typ, Order: 82, WritePhase: 10}}}
	kind.undo = func(_ omnpkg.Host, _ omnpkg.JournalItem) error {
		calls++
		return omnpkg.ErrNeedsRunningGateway
	}
	omnpkg.RegisterKind(kind)
	j := omnpkg.NewImportJournal(omnpkg.JournalRollingBack, id, "", nil)
	j.Version, j.UndoPolicy = omnpkg.JournalVersionItems, omnpkg.UndoAutomatic
	j.Items = []omnpkg.JournalItem{{Kind: typ, Ref: typ + ":waiting", Target: "waiting",
		State: omnpkg.ItemStateWritten, Action: omnpkg.ItemActionAdd, Phase: 10}}
	// Traces to: CA102 line 368: defer a real journaled live-dependent inverse.
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	api := &restAPI{homePath: home}
	ops := &worker21RecoveryWithRealHost{packageRecoveryOps: &packageRecoveryOps{home: home},
		packageHost: worker21RequestHost(t, api)}
	rep := omnpkg.RecoverImports(context.Background(), filepath.Join(home, "backups", ".staging"), ops)
	// Traces to: CA102 line 368: the actual sentinel was produced by the inverse, not inferred from a missing Host.
	require.Equal(t, 1, calls)
	after, err := omnpkg.ReadJournal(dir)
	// Traces to: CA102 line 368: deferred work remains durable for the next recovery pass.
	require.NoError(t, err)
	// Traces to: CA102 line 368: the import remains incomplete, not falsely rolled back.
	require.Equal(t, omnpkg.JournalRollbackIncomplete, after.State)
	// Traces to: CA102 line 368: deferral is named per kind and never marked undone.
	require.Equal(t, typ+":waiting", after.Items[0].Ref)
	// Traces to: CA102 line 368: this unfinished step still owes its inverse.
	require.Equal(t, omnpkg.ItemStateWritten, after.Items[0].State)
	// Traces to: CA102 line 368: ErrNeedsRunningGateway is deferred, not failed.
	require.Empty(t, rep.Failed, "a pending gateway dependency must not be classified as a failed recovery")
}

// Traces to: /workspace/logs/1094/spec-b6-workspace.md line 166 (RQ2),
// /workspace/logs/1094/spec-base.md line 516; CA102 line 368. RQ2 explicitly
// requires one more recovery pass inside startup before prepareListener.
// No post-services recovery hook exists at the pinned base; a second direct
// engine call supplied with a fake Host would not prove gateway wiring.
func Test1094BootHost_DeferredPassTwoAfterBoot(t *testing.T) {
	// Traces to: B6 RQ2 line 166; base J3 line 516: retry deferred work before HTTP accepts requests.
	t.Fatal("BLOCKED: production post-services retry wiring is absent at 3bc5a1f53 — required by /workspace/logs/1094/spec-b6-workspace.md line 166 and /workspace/logs/1094/spec-base.md line 516; ErrNeedsRunningGateway exists; after services become available the deferred kind must complete before prepareListener, with no repeat of already-undone kinds")
}
