package omnpkg_test

// CA173 addendum 3: P2 covers automatic and person undo. The real engine must
// not dispatch an applying in-place merge's inverse, even with a before-image.
// This store edge deliberately has no second P2 check that could hide a fault
// in undoOne. Its written-item controls prove that dispatch restores real bytes.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const r13CA173MergeType = "r13_ca173_in_place"

type r13CA173MergeStore struct {
	*r13RecoveryKind
	inverseItems []omnpkg.JournalItem
}

func (k *r13CA173MergeStore) Info() omnpkg.KindInfo {
	info := k.r13RecoveryKind.Info()
	info.Type, info.Prefix = r13CA173MergeType, "omnipus/r13-ca173-in-place/"
	return info
}

func (k *r13CA173MergeStore) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	k.inverseItems = append(k.inverseItems, it)
	before, err := baseRecoveryReadPrivate(h, it.Before)
	if err != nil {
		return err
	}
	if guard := h.Run().Guard; guard != nil {
		raw, readErr := os.ReadFile(baseRecoveryPath(h, it.Target))
		if readErr != nil {
			return readErr
		}
		part := baseRecoveryPart(it.Target)
		if err := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, omnpkg.UndoParts{part: baseRecoveryHash(raw)}, []string{part}); err != nil {
			return err
		}
		if err := guard.Mark(map[string]string{part: baseRecoveryHash(before)}); err != nil {
			return err
		}
	}
	return os.WriteFile(baseRecoveryPath(h, it.Target), before, 0o600)
}

func r13CA173MergeFixture(t *testing.T, state string) (*r13RecoveryOps, *r13CA173MergeStore, string, omnpkg.JournalFile) {
	t.Helper()
	registered := append([]omnpkg.ItemKind{}, omnpkg.Kinds()...)
	o, leaf, base, j := r13RecoveryFixture(t, omnpkg.JournalCommitting, 2, "one")
	kind := &r13CA173MergeStore{r13RecoveryKind: leaf}
	omnpkg.BaseStubKindsForTest(t, append(registered, kind)...)
	j.Mode = "merge"
	it := &j.Items[0]
	it.Kind, it.Ref = r13CA173MergeType, r13CA173MergeType+":one"
	it.Action, it.State = omnpkg.ItemActionMerge, state
	// No atomic marker. W3's actual before-image is already one.before.
	it.WrittenFingerprint = baseRecoveryHash([]byte("imported:one"))
	r13SaveJournal(t, o.dir, j)
	before, err := os.ReadFile(filepath.Join(o.dir, "private", it.Before))
	require.NoError(t, err)
	require.Equal(t, []byte("before:one"), before, "instrument: a real, different before-image exists")
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	return o, kind, base, j
}

// Run the actual decide pass, persist its decisions and person rollback intent,
// then let the caller drive UndoPerson. No recovery or undo policy is simulated.
func r13CA173StartPersonUndo(t *testing.T, o *r13RecoveryOps, kind *r13CA173MergeStore, j *omnpkg.JournalFile) *omnpkg.ImportLoop {
	t.Helper()
	private, err := omnpkg.OpenDirStore(filepath.Join(o.dir, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, private.Close()) })
	o.Run().Private, o.Run().UndoPolicy = private, omnpkg.UndoPerson
	loop := omnpkg.NewImportLoop(o, []omnpkg.ItemKind{kind}, nil, j.Items, func(items []omnpkg.JournalItem) error {
		j.Items = items
		return omnpkg.WriteJournal(o.dir, *j)
	})
	require.Empty(t, loop.DecidePerson(context.Background()))
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].Approved = omnpkg.UndoParts{baseRecoveryPart("one"): baseRecoveryHash([]byte("imported:one"))}
	require.Equal(t, want, loop.Items(), "instrument: unchanged footprint is approved; no unrelated keep hides P2")
	require.Equal(t, 1, kind.probe.checks, "instrument: the real decide pass asked the store")
	j.Items, j.State, j.UndoPolicy = loop.Items(), omnpkg.JournalRollingBack, omnpkg.UndoPerson
	r13SaveJournal(t, o.dir, *j)
	loop.SetUndoMarks(nil, func(marks omnpkg.UndoMarks) error {
		j.UndoMarks = marks
		return omnpkg.WriteJournal(o.dir, *j)
	})
	return loop
}

func TestR13Recovery_CA173AutomaticApplyingInPlaceMergeKeptWithoutInverse(t *testing.T) {
	o, kind, base, j := r13CA173MergeFixture(t, omnpkg.ItemStateApplying)
	report := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report, "CA169/173: unproven committing import is undone now")
	require.Empty(t, kind.inverseItems, "P2: inverse MUST NOT be called for applying in-place merge")
	require.Equal(t, []string{"published:r13-agent-two", "published:r13-agent-one"}, o.events)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].State, want[0].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
	files := map[string]string{"one": "imported:one"}
	r13RequireItemProgress(t, o, want, files)
	baseRecoveryAssertFiles(t, o, files)
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, []string{"unverified_item:" + j.Items[0].Ref}}}, o.audits,
		"P2/CA169 item 5: exact kept ref in the single rollback audit")
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Empty(t, kind.inverseItems)
	require.Len(t, o.audits, 1)
}

func TestR13Recovery_CA173PersonApplyingInPlaceMergeKeptWithoutInverse(t *testing.T) {
	o, kind, _, j := r13CA173MergeFixture(t, omnpkg.ItemStateApplying)
	loop := r13CA173StartPersonUndo(t, o, kind, &j)
	want := loop.Items()
	want[0].State, want[0].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
	require.Empty(t, loop.UndoPerson(context.Background()))
	// Independent assertions retain all three witnesses on the intentionally
	// RED base: dispatch, restored bytes and wrong kept/state evidence.
	assert.Empty(t, kind.inverseItems, "P2/CA173 addendum 3: person undo MUST NOT call this inverse")
	raw, err := os.ReadFile(baseRecoveryPath(o, "one"))
	require.NoError(t, err)
	assert.Equal(t, []byte("imported:one"), raw, "P2: person undo keeps applying merge bytes identical, never restores before:one")
	assert.Equal(t, want, loop.Items(), "P2 applies to person undo too: kept/unverified_item, not undone")
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	assert.Equal(t, want, got.Items, "P2 keep is durable in the real person-undo journal")
	assert.Equal(t, []string{"unverified_item:" + j.Items[0].Ref}, omnpkg.RecoveryLeftovers(got.Items))
	assert.Empty(t, loop.UndoMarks(), "unowned item has no destructive call and no undo marks")
}

func TestR13Recovery_CA173InPlaceInverseInstrumentRestoresWrittenControls(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			o, kind, base, j := r13CA173MergeFixture(t, omnpkg.ItemStateWritten)
			inverseItem := j.Items[0]
			if policy == omnpkg.UndoPerson {
				loop := r13CA173StartPersonUndo(t, o, kind, &j)
				inverseItem = loop.Items()[0]
				require.Empty(t, loop.UndoPerson(context.Background()))
				require.Equal(t, omnpkg.ItemStateUndone, loop.Items()[0].State)
				require.Equal(t, omnpkg.UndoMarks{baseRecoveryPart("one"): []string{baseRecoveryHash([]byte("before:one"))}}, loop.UndoMarks())
			} else {
				j.State = omnpkg.JournalRollingBack
				r13SaveJournal(t, o.dir, j)
				report := omnpkg.RecoverImports(context.Background(), base, o)
				require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report)
			}
			require.Equal(t, []omnpkg.JournalItem{inverseItem}, kind.inverseItems, "instrument: written-item dispatch records the exact store call")
			baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one"})
		})
	}
}

func TestR13Recovery_CA173WrappedGatewayCauseAndFailedUndoKeepAuditKind(t *testing.T) {
	o, kind, base, j := r13CA173Fixture(t, omnpkg.JournalCommitting, 2)
	// A path and value are planted at the store boundary, never in the oracle.
	presentFault := fmt.Errorf("read /outside/CA173-private-note token=do-not-log: %w", omnpkg.ErrNeedsRunningGateway)
	undoFault := errors.New("restore /outside/CA173-private-before value=do-not-log")
	kind.presentErr, kind.undoErr = presentFault, undoFault
	require.ErrorIs(t, presentFault, omnpkg.ErrNeedsRunningGateway, "instrument: classifier must follow a wrapper, not equality")
	first := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.ErrorIs(t, errors.Join(first.Errors...), omnpkg.ErrNeedsRunningGateway)
	require.ErrorIs(t, errors.Join(first.Errors...), undoFault)
	require.Equal(t, []string{"one"}, kind.presentCalls)
	require.Equal(t, []string{"item:one"}, o.events, "CA173: failed inverse really attempted in this pass")
	want := j
	want.State = omnpkg.JournalRollbackIncomplete
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.Len(t, o.audits, 1)
	audit := o.audits[0]
	require.Equal(t, string(omnpkg.JournalRollbackIncomplete), audit.state)
	require.Equal(t, strings.Join(o.ids, ","), audit.agents)
	require.Equal(t, j.StagingID, audit.staging)
	require.Nil(t, audit.leftovers)
	// Vocabulary from recoveryFailedMessage; composition/content from CA119
	// addendum A and CA173 addendum item 2, not a run or an invented sentence.
	const gatewayKind = "import not settled at start-up: a step needs the running gateway; tried again"
	require.True(t, strings.HasPrefix(audit.message, gatewayKind), "CA119: preserve the wrapped gateway-required kind in %q", audit.message)
	require.Contains(t, strings.ToLower(audit.message), "present check")
	require.Contains(t, strings.ToLower(audit.message), "undo failed")
	for _, private := range []string{presentFault.Error(), undoFault.Error(), "/outside/CA173-private-note", "/outside/CA173-private-before", "do-not-log", j.Items[0].Ref, o.dir} {
		require.NotContains(t, audit.message, private, "CA119: audit contains only state/step/error kind, never raw values")
	}
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})

	kind.undoErr = nil // Release only the inverse fault; Present still errors.
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, second)
	require.Equal(t, []string{"one"}, kind.presentCalls, "J3: retry continues backwards without Present")
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{audit, {string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Len(t, o.audits, 2)
}
