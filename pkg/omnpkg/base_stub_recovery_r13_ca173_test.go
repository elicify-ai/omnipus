package omnpkg_test

// CA173, including its C3 correction: an unprovable committing import is
// reversed in this pass; committed is kept. Only external store faults are
// planted here. GREEN and production mutation probes belong to separate CHECK.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const r13CA173KindType = "r13_ca173_leaf"

type r13CA173Kind struct {
	*r13GapRecoveryKind
	presentErr   error
	presentCalls []string
}

func (k *r13CA173Kind) Info() omnpkg.KindInfo {
	info := k.r13GapRecoveryKind.Info()
	info.Type, info.Prefix = r13CA173KindType, "omnipus/r13-ca173/"
	return info
}

func (k *r13CA173Kind) Present(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	k.presentCalls = append(k.presentCalls, it.Target)
	if k.presentErr != nil {
		return false, k.presentErr
	}
	return k.r13GapRecoveryKind.Present(ctx, h, it)
}

func r13CA173Fixture(t *testing.T, state omnpkg.JournalState, agents int) (*r13RecoveryOps, *r13CA173Kind, string, omnpkg.JournalFile) {
	t.Helper()
	registered := append([]omnpkg.ItemKind{}, omnpkg.Kinds()...)
	o, disk, base, j := r13GapFixture(t, state, agents, "one")
	kind := &r13CA173Kind{r13GapRecoveryKind: disk}
	omnpkg.BaseStubKindsForTest(t, append(registered, kind)...)
	j.Items[0].Kind, j.Items[0].Ref = r13CA173KindType, r13CA173KindType+":one"
	r13SaveJournal(t, o.dir, j)
	return o, kind, base, j
}

// A membership-store fault only. Recovery policy and disk journal writes are
// still RecoverImports' work. The attempted Join arguments are retained even
// when the store refuses it; membership changes only on actual success.
type r13CA173JoinOps struct {
	*r13RecoveryOps
	joinErr  error
	attempts [][2]string
}

func (o *r13CA173JoinOps) Join(ws, id string) error {
	require.Equal(o.t, o.ws, ws)
	require.Equal(o.t, o.ids[0], id)
	o.attempts = append(o.attempts, [2]string{ws, id})
	if o.joinErr != nil {
		o.events = append(o.events, "join:"+id)
		return o.joinErr
	}
	return o.r13RecoveryOps.Join(ws, id)
}

// CA173 addendum 03:49Z, items 1/2, and CA119 addendum A: preserve the
// outcome, name the failed operations and their error kind, never raw errors.
// The ruling fixes no complete sentence; operation names are case-insensitive.
func r13CA173RequireCauseAudit(t *testing.T, o *r13RecoveryOps, j omnpkg.JournalFile, state omnpkg.JournalState, prefix string, operations []string, faults ...error) r13RecoveryAudit {
	t.Helper()
	require.Len(t, o.audits, 1, "one audit for the touched journal, not a second cause-only entry")
	audit := o.audits[0]
	require.Equal(t, string(state), audit.state)
	require.Equal(t, strings.Join(o.ids, ","), audit.agents)
	require.Equal(t, j.StagingID, audit.staging)
	require.Nil(t, audit.leftovers)
	require.True(t, strings.HasPrefix(audit.message, prefix), "preserve the outcome wording %q in %q", prefix, audit.message)
	for _, operation := range operations {
		require.Contains(t, strings.ToLower(audit.message), operation, "CA173: audit names this cause or failed reverse step")
	}
	// Existing recoveryFailedMessage vocabulary for these ordinary store
	// errors, not ErrNeedsRunningGateway; derived before the RED run.
	require.Contains(t, audit.message, "a step failed", "audit names the error kind, not only the rollback outcome")
	for _, fault := range faults {
		require.NotContains(t, audit.message, fault.Error(), "CA119: no raw store error text")
	}
	for _, private := range append([]string{o.dir, o.Home(), j.Items[0].Ref}, o.ids...) {
		require.NotContains(t, audit.message, private, "CA119: state and error kind only, no paths or record values")
	}
	return audit
}

func TestR13Recovery_C1PresentErrorUndoesCommittingInSamePass(t *testing.T) {
	o, kind, base, j := r13CA173Fixture(t, omnpkg.JournalCommitting, 2)
	presentFault := errors.New("CA173 C1: store cannot read Present")
	kind.presentErr = presentFault
	report := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{"item:one", "published:r13-agent-two", "published:r13-agent-one"}, o.events,
		"CA173 C1: a Present error must start the inverse NOW, not defer the intact import")
	require.Equal(t, []string{"one"}, kind.presentCalls, "instrument: the planted Present error was reached")
	require.Equal(t, []string{j.StagingID}, report.RolledBack)
	require.Empty(t, report.Finished)
	require.Empty(t, report.Failed)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].State = omnpkg.ItemStateUndone
	files := map[string]string{"one": "before:one"}
	r13RequireItemProgress(t, o, want, files)
	baseRecoveryAssertFiles(t, o, files)
	r13RequireNoAgents(t, o)
	r13CA173RequireCauseAudit(t, o, j, omnpkg.JournalRolledBack, omnpkg.RecoveryRolledBackMessage, []string{"present"}, presentFault)
	require.Contains(t, strings.ToLower(o.audits[0].message), "present check", "CA173 addendum 3: name the full cause step")
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Len(t, o.audits, 1)
}

func TestR13Recovery_C2PresentErrorAttemptsUndoAndRetriesFailedInverse(t *testing.T) {
	o, kind, base, j := r13CA173Fixture(t, omnpkg.JournalCommitting, 2)
	presentFault := errors.New("CA173 C2: store cannot read Present")
	undoFault := errors.New("CA173 C2: store refuses the inverse")
	kind.presentErr, kind.undoErr = presentFault, undoFault
	first := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{"item:one"}, o.events, "CA173 C2: even a FAILED inverse must be attempted in this pass")
	require.Equal(t, []string{"one"}, kind.presentCalls)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.ErrorIs(t, errors.Join(first.Errors...), undoFault, "failure must include the actual reverse-step fault, not only Present")
	require.ErrorIs(t, errors.Join(first.Errors...), presentFault, "CA173 addendum item 2: failed undo preserves the cause that started it")
	want := j
	want.State = omnpkg.JournalRollbackIncomplete
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.Empty(t, o.observations)
	for _, id := range o.ids {
		require.True(t, o.published[id])
		require.True(t, o.alive[id])
		require.True(t, o.members[id])
		require.False(t, o.pending[id])
	}
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	firstAudit := r13CA173RequireCauseAudit(t, o, j, omnpkg.JournalRollbackIncomplete, omnpkg.RecoveryFailedMessage, []string{"present", "undo"}, presentFault, undoFault)
	require.Contains(t, strings.ToLower(firstAudit.message), "present check", "CA173 addendum 3: name the full cause step")

	// Release ONLY the inverse fault: no journal repair and Present still
	// errors. J3 must resume reverse rather than try completing the import.
	kind.undoErr = nil
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, second)
	require.Equal(t, []string{"one"}, kind.presentCalls, "retry of rollback_incomplete never rechecks forward completeness")
	require.Equal(t, []string{"item:one", "item:one", "published:r13-agent-two", "published:r13-agent-one"}, o.events)
	items := append([]omnpkg.JournalItem(nil), j.Items...)
	items[0].State = omnpkg.ItemStateUndone
	r13RequireItemProgress(t, o, items, map[string]string{"one": "before:one"})
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{
		firstAudit, // The first pass's validated cause/undo audit must not change on retry.
		{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil},
	}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
}

func TestR13Recovery_C3CommittedKeepsWithoutAskingErroringPresent(t *testing.T) {
	o, kind, base, j := r13CA173Fixture(t, omnpkg.JournalCommitted, 2)
	presentFault := errors.New("CA173 C3: Present would fail if called")
	kind.presentErr = presentFault
	// Calibrate the fault instrument before the recovery run; reset only its
	// observation counter. The committed control must not ask this method.
	present, err := kind.Present(context.Background(), o, j.Items[0])
	require.False(t, present)
	require.ErrorIs(t, err, presentFault)
	require.Equal(t, []string{"one"}, kind.presentCalls)
	kind.presentCalls = nil
	report := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{Finished: []string{j.StagingID}}, report)
	require.Empty(t, kind.presentCalls, "CA173 correction: committed is kept without Present, NOT retried through Present")
	require.Empty(t, o.events)
	require.Empty(t, o.observations)
	require.Empty(t, kind.probe.calls)
	want := j
	want.State = omnpkg.JournalDone
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, want, got)
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	for _, id := range o.ids {
		require.True(t, o.published[id])
		require.True(t, o.alive[id])
		require.True(t, o.members[id])
		require.False(t, o.pending[id])
	}
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalDone), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryClosedMessage, nil}}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Empty(t, kind.presentCalls)
	require.Len(t, o.audits, 1)
}

// CA173 addendum item 3/J3: a missing Host must not turn a committing
// journal into a partially reversed import; only the next start has that edge.
func TestR13Recovery_C4CommittingWithoutHostKeepsAllUntilNextStart(t *testing.T) {
	o, kind, base, j := r13CA173Fixture(t, omnpkg.JournalCommitting, 2)
	ops := r13NoHostRecoveryOps{o, o, o}
	_, carriesHost := any(ops).(omnpkg.Host)
	_, carriesHosts := any(ops).(omnpkg.RecoveryHosts)
	require.False(t, carriesHost, "instrument: interface projection must not promote the embedded store's Host")
	require.False(t, carriesHosts, "instrument: no alternate HostFor route")
	require.Equal(t, omnpkg.ItemStateWritten, j.Items[0].State, "instrument: complete-state committing item must ask Present")

	first := omnpkg.RecoverImports(context.Background(), base, ops)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.Len(t, first.Errors, 1)
	require.Contains(t, first.Errors[0].Error(), "carry no Host", "dependency failure must identify the missing Host")
	require.Empty(t, kind.presentCalls, "Present cannot be dispatched without its Host")
	require.Empty(t, o.events, "CA173 C4: neither item nor agent inverse may run without the Host")
	require.Empty(t, kind.probe.calls)
	require.Empty(t, o.observations)
	require.Empty(t, o.queries)
	want := j
	want.State = omnpkg.JournalRollbackIncomplete
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, want, got, "J3: retryable state, every original item field retained")
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	for _, id := range o.ids {
		require.True(t, o.published[id])
		require.True(t, o.alive[id])
		require.True(t, o.members[id])
		require.False(t, o.pending[id])
	}
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRollbackIncomplete), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)

	// Restore only the dependency: identical journal, kinds, files and stores.
	// rollback_incomplete resumes the inverse, never forward completeness.
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, second)
	require.Empty(t, kind.presentCalls, "J3: dependency return must not retry forward completion")
	events := []string{"item:one", "published:r13-agent-two", "published:r13-agent-one"}
	require.Equal(t, events, o.events)
	items := append([]omnpkg.JournalItem(nil), j.Items...)
	items[0].State = omnpkg.ItemStateUndone
	files := map[string]string{"one": "before:one"}
	r13RequireItemProgress(t, o, items, files)
	baseRecoveryAssertFiles(t, o, files)
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{
		{string(omnpkg.JournalRollbackIncomplete), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryFailedMessage, nil},
		{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil},
	}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Equal(t, events, o.events, "settled undo is not run twice")
	require.Len(t, o.audits, 2, "one entry per touched start, none for the no-op start")
}

func TestR13Recovery_D1FailedRejoinUndoesCommittingInSamePass(t *testing.T) {
	o, _, base, j := r13GapFixture(t, omnpkg.JournalCommitting, 1, "one")
	o.members[o.ids[0]] = false
	joinFault := errors.New("CA173 D1: membership store refuses rejoin")
	ops := &r13CA173JoinOps{r13RecoveryOps: o, joinErr: joinFault}
	report := omnpkg.RecoverImports(context.Background(), base, ops)
	require.Equal(t, []string{"join:r13-agent-one", "item:one", "published:r13-agent-one"}, o.events,
		"CA173 D1/J4: failed rejoin must reverse items AND the published agent in this pass")
	require.Equal(t, [][2]string{{o.ws, o.ids[0]}}, ops.attempts)
	require.Equal(t, []string{j.StagingID}, report.RolledBack)
	require.Empty(t, report.Failed)
	require.Empty(t, report.Finished)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].State = omnpkg.ItemStateUndone
	r13RequireItemProgress(t, o, want, map[string]string{"one": "before:one"})
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	r13CA173RequireCauseAudit(t, o, j, omnpkg.JournalRolledBack, omnpkg.RecoveryRolledBackMessage, []string{"re-join"}, joinFault)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, ops))
	require.Len(t, ops.attempts, 1)
}

func TestR13Recovery_D2FailedCommittedRejoinKeepsAndRetriesNextStart(t *testing.T) {
	o, kind, base, j := r13GapFixture(t, omnpkg.JournalCommitted, 1, "one")
	o.members[o.ids[0]] = false
	joinFault := errors.New("CA173 D2: membership store refuses first rejoin")
	ops := &r13CA173JoinOps{r13RecoveryOps: o, joinErr: joinFault}
	first := omnpkg.RecoverImports(context.Background(), base, ops)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.Len(t, first.Errors, 1)
	require.ErrorIs(t, first.Errors[0], joinFault)
	require.Equal(t, []string{"join:r13-agent-one"}, o.events)
	require.Equal(t, [][2]string{{o.ws, o.ids[0]}}, ops.attempts)
	require.Empty(t, o.observations)
	require.Empty(t, kind.probe.calls)
	require.Empty(t, kind.presentTargets)
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, j, got, "CA173 D2: failed closing step leaves the exact committed journal, never rollback_incomplete")
	require.True(t, o.published[o.ids[0]])
	require.True(t, o.alive[o.ids[0]])
	require.False(t, o.members[o.ids[0]], "a refused join cannot manufacture membership")
	require.False(t, o.pending[o.ids[0]])
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalCommitted), o.ids[0], j.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)

	ops.joinErr = nil // Release only the external store fault; no journal repair.
	second := omnpkg.RecoverImports(context.Background(), base, ops)
	require.Equal(t, omnpkg.RecoveryReport{Finished: []string{j.StagingID}}, second)
	require.Equal(t, [][2]string{{o.ws, o.ids[0]}, {o.ws, o.ids[0]}}, ops.attempts, "second startup actually re-drives the failed join")
	require.Equal(t, []string{"join:r13-agent-one", "join:r13-agent-one"}, o.events)
	require.True(t, o.published[o.ids[0]])
	require.True(t, o.alive[o.ids[0]])
	require.True(t, o.members[o.ids[0]])
	want := j
	want.State = omnpkg.JournalDone
	got, err = omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, want, got)
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	require.Empty(t, kind.probe.calls)
	require.Empty(t, o.observations)
	require.Equal(t, []r13RecoveryAudit{
		{string(omnpkg.JournalCommitted), o.ids[0], j.StagingID, omnpkg.RecoveryFailedMessage, nil},
		{string(omnpkg.JournalDone), o.ids[0], j.StagingID, omnpkg.RecoveryFinishedMessage, nil},
	}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, ops))
	require.Len(t, ops.attempts, 2, "done is not rejoined a third time")
	require.Len(t, o.audits, 2)
}
