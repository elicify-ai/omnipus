package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// Instrument tests for the observation helpers of the write-ahead and durability
// tests (CHECK F7 and F8; spec B2-S-058, B2-S-139). They run against the helpers
// alone, with no import, so they pass on the base: their job is to show that each
// observation can fail, and fails for the right reason. A "nothing was written" or
// "every directory was synced" reading is only worth something if an unreadable
// directory, an unreadable record, a sync that has not returned, a sync that failed
// or a retained folder the pass skipped can each change it.

// F7: an observation that could not be made is an error, never an empty reading.
func TestPackagesB2ObservationHelpersReportReadErrors(t *testing.T) {
	root := t.TempDir()
	plain := filepath.Join(root, "plain-file")
	require.NoError(t, os.WriteFile(plain, []byte("not a directory"), 0o600))
	empty := filepath.Join(root, "empty")
	require.NoError(t, os.Mkdir(empty, 0o700))
	full := filepath.Join(root, "full")
	require.NoError(t, os.Mkdir(full, 0o700))
	for _, name := range []string{"b.json", "a.pending"} {
		require.NoError(t, os.WriteFile(filepath.Join(full, name), []byte("{}"), 0o600))
	}

	t.Run("b2ListDir_lists_and_treats_only_absence_as_empty", func(t *testing.T) {
		got, err := b2ListDir(full)
		require.NoError(t, err)
		require.Equal(t, []string{"a.pending", "b.json"}, got, "control: a directory is listed, sorted")
		got, err = b2ListDir(empty)
		require.NoError(t, err)
		require.Equal(t, []string{}, got, "an existing empty directory is empty")
		got, err = b2ListDir(filepath.Join(root, "missing"))
		require.NoError(t, err)
		require.Equal(t, []string{}, got, "a directory that does not exist is empty: nothing was written there")
	})

	t.Run("b2ListDir_reports_every_other_problem", func(t *testing.T) {
		for name, dir := range map[string]string{
			"a regular file where the directory should be": plain,
			"a path below a regular file":                  filepath.Join(plain, "child"),
		} {
			got, err := b2ListDir(dir)
			require.Error(t, err, "%s must not read as an empty directory", name)
			require.Nil(t, got, "%s: no listing is returned with the error", name)
			require.ErrorContains(t, err, dir, "%s: the error names what could not be read", name)
		}
	})

	t.Run("b2ReadJSONIfPresent_distinguishes_absent_from_unreadable", func(t *testing.T) {
		doc, present, err := b2ReadJSONIfPresent(filepath.Join(root, "missing.json"))
		require.NoError(t, err)
		require.False(t, present, "a record that does not exist yet is absent")
		require.Nil(t, doc)

		good := filepath.Join(root, "good.json")
		require.NoError(t, os.WriteFile(good, []byte(`{"state":"applying"}`), 0o600))
		doc, present, err = b2ReadJSONIfPresent(good)
		require.NoError(t, err)
		require.True(t, present, "control: a valid record is present")
		require.Equal(t, map[string]any{"state": "applying"}, doc)

		garbled := filepath.Join(root, "garbled.json")
		require.NoError(t, os.WriteFile(garbled, []byte(`{"state": "undo`), 0o600))
		blank := filepath.Join(root, "blank.json")
		require.NoError(t, os.WriteFile(blank, nil, 0o600))
		for name, path := range map[string]string{
			"a truncated record":          garbled,
			"an empty file":               blank,
			"a folder in place of a file": empty,
			"a path below a regular file": filepath.Join(plain, "child.json"),
		} {
			doc, present, err = b2ReadJSONIfPresent(path)
			require.Error(t, err, "%s exists or cannot be reached: it is never 'absent'", name)
			require.False(t, present, name)
			require.Nil(t, doc, name)
		}
		_, _, err = b2ReadJSONIfPresent(garbled)
		require.ErrorContains(t, err, "decode", "a record that exists but is not valid JSON is a decode error")
	})

	t.Run("b2Observer_keeps_every_error_and_ignores_nil", func(t *testing.T) {
		var o b2Observer
		require.NoError(t, o.err(), "nothing was noted")
		o.note(nil)
		require.NoError(t, o.err(), "a nil error is not an observation failure")
		first, second := errors.New("first read failed"), errors.New("second read failed")
		o.note(first)
		o.note(second)
		require.ErrorIs(t, o.err(), first)
		require.ErrorIs(t, o.err(), second)
	})
}

// F7: the recording seam notes an operation record it cannot read instead of
// recording a record write with an empty state.
func TestPackagesB2SyncSeamNotesUnreadableRecord(t *testing.T) {
	home := t.TempDir()
	opPath := b2OperationPath(home, b2ApplyID)
	opDir := filepath.Dir(opPath)
	require.NoError(t, os.MkdirAll(opDir, 0o700))
	log, _ := b2InstallSyncSeam(t, home, b2ApplyID, nil, false)

	require.NoError(t, fileutil.SyncDir(opDir))
	require.NoError(t, log.obs.err(), "control: a record that does not exist yet is not an observation failure")

	require.NoError(t, os.WriteFile(opPath, []byte(`{"state": "undo`), 0o600))
	require.NoError(t, fileutil.SyncDir(opDir))
	require.ErrorContains(t, log.obs.err(), "decode", "a record that exists and cannot be decoded is noted by the seam")
}

// b2DurabilityRig is a recorder driven by real strict syncs (fileutil.SyncDir) and
// real record writes (fileutil.WriteFileAtomicSyncDir) over three directories: a
// and b stand for directories the pass must sync, folder for an agent folder kept
// for a person's file.
//
// not-wire-format: test bookkeeping.
type b2DurabilityRig struct {
	log          *b2SyncLog
	home         string
	a, b, folder string
	writeRecord  func(state string)
}

// newB2DurabilityRig installs the recorder. failFirstSyncOf names the directory
// ("a", "b" or "folder") whose first strict sync the seam fails, once; "" fails
// none.
func newB2DurabilityRig(t *testing.T, failFirstSyncOf string) *b2DurabilityRig {
	t.Helper()
	home := t.TempDir()
	r := &b2DurabilityRig{home: home, a: filepath.Join(home, "a"), b: filepath.Join(home, "b"),
		folder: filepath.Join(home, "agents", "kept")}
	for _, dir := range []string{r.a, r.b, r.folder} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	var probe func(dir string) bool
	if failFirstSyncOf != "" {
		want := map[string]string{"a": r.a, "b": r.b, "folder": r.folder}[failFirstSyncOf]
		require.NotEmpty(t, want, "fixture: %q names a directory of the rig", failFirstSyncOf)
		probe = func(dir string) bool { return dir == want }
	}
	r.log, _ = b2InstallSyncSeam(t, home, b2ApplyID, probe, failFirstSyncOf != "")
	opPath := b2OperationPath(home, b2ApplyID)
	r.writeRecord = func(state string) {
		require.NoError(t, fileutil.WriteFileAtomicSyncDir(opPath, []byte(`{"state":"`+state+`"}`), 0o600))
	}
	return r
}

// sync makes a real strict sync of each directory and requires it to succeed.
func (r *b2DurabilityRig) sync(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		require.NoError(t, fileutil.SyncDir(dir))
	}
}

// check is the durability check over what the recorder has seen so far.
func (r *b2DurabilityRig) check(state string, dirs ...string) error {
	return b2CheckDirsSyncedBeforeRecord(r.log.snapshot(), state, dirs)
}

// F8: the durability check accepts the run that does the pass right and refuses
// each way of breaking it.
func TestPackagesB2DurabilityCheckInstrument(t *testing.T) {
	t.Run("accepts_every_directory_synced_and_returned_before_the_record", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a, r.b, r.folder)
		r.writeRecord("undone")
		require.NoError(t, r.check("undone", r.a, r.b, r.folder))
		require.NoError(t, r.log.obs.err(), "the recorder observed every event")
	})

	t.Run("refuses_a_directory_that_was_never_synced", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a)
		r.writeRecord("undone")
		err := r.check("undone", r.a, r.b)
		require.ErrorContains(t, err, r.b)
		require.ErrorContains(t, err, "was not synced before the undone record")
	})

	t.Run("refuses_a_retained_agent_folder_the_pass_skipped", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a, r.b) // a retry that syncs only what it removed leaves the retained folder out
		r.writeRecord("undone")
		err := r.check("undone", r.a, r.b, r.folder)
		require.ErrorContains(t, err, r.folder, "the retained folder still exists, so the pass must have synced it")
		require.ErrorContains(t, err, "was not synced before the undone record")
	})

	t.Run("refuses_a_sync_made_after_the_record", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a)
		r.writeRecord("undone")
		r.sync(t, r.b)
		require.ErrorContains(t, r.check("undone", r.a, r.b), "was not synced before the undone record")
	})

	t.Run("refuses_a_run_that_wrote_no_terminal_record", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a, r.b)
		r.writeRecord("applying")
		require.ErrorContains(t, r.check("undone", r.a, r.b), "wrote no undone record")
	})

	t.Run("refuses_the_only_sync_of_a_directory_when_it_failed", func(t *testing.T) {
		r := newB2DurabilityRig(t, "a")
		require.Error(t, fileutil.SyncDir(r.a), "the injected fault fails the first sync of a")
		r.sync(t, r.b)
		r.writeRecord("undone")
		require.Equal(t, 1, r.log.failures(), "the recorder counts the failed return")
		require.ErrorContains(t, r.check("undone", r.a, r.b), "the only sync of "+r.a+" failed")
	})

	t.Run("accepts_a_directory_whose_failed_sync_was_retried_successfully_before_the_record", func(t *testing.T) {
		r := newB2DurabilityRig(t, "a")
		require.Error(t, fileutil.SyncDir(r.a), "the injected fault fails the first sync of a")
		r.sync(t, r.a, r.b) // the retry: the fault was once only
		r.writeRecord("undone")
		require.NoError(t, r.check("undone", r.a, r.b))
	})

	t.Run("records_failed_and_successful_returns", func(t *testing.T) {
		r := newB2DurabilityRig(t, "a")
		require.Error(t, fileutil.SyncDir(r.a))
		r.sync(t, r.b)
		events := r.log.snapshot()
		require.Len(t, events, 2)
		require.True(t, events[0].failed, "the injected failure is recorded as a failed return")
		require.Equal(t, events[0].seq, events[0].returned, "a failed sync returns at once")
		require.False(t, events[1].failed, "the sync that was not faulted is not recorded as failed")
		require.GreaterOrEqual(t, events[1].returned, 0, "its goroutine has left SyncDir: the return was seen")
		require.Greater(t, events[1].returned, events[1].seq, "the return is after the entry")
	})

	t.Run("refuses_a_sync_still_running_when_the_record_is_written", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		entered, release := make(chan struct{}), make(chan struct{})
		r.log.setHold(func(dir string) {
			if dir == r.a {
				close(entered)
				<-release
			}
		})
		done := make(chan error, 1)
		go func() { done <- fileutil.SyncDir(r.a) }()
		<-entered // the sync of a is entered and recorded, and has not returned
		r.sync(t, r.b)
		r.writeRecord("undone")
		err := r.check("undone", r.a, r.b)
		require.ErrorContains(t, err, "was still running on another goroutine", "a terminal write that races a sync in progress is refused")
		require.ErrorContains(t, err, r.a)

		close(release)
		require.NoError(t, <-done)
		late := r.log.snapshot()
		record := b2FirstRecord(late, "undone")
		require.GreaterOrEqual(t, record, 0)
		var syncA b2SyncEvent
		for _, e := range late {
			if e.dir == r.a {
				syncA = e
			}
		}
		require.Equal(t, r.a, syncA.dir, "the sync of a is in the log")
		require.Greater(t, syncA.returned, late[record].seq, "it returned only after the terminal record was written")
	})

	t.Run("refuses_a_sync_that_was_not_seen_to_return", func(t *testing.T) {
		dir := t.TempDir()
		events := []b2SyncEvent{{seq: 0, dir: dir, returned: -1}, {seq: 1, state: "undone", returned: -1}}
		require.ErrorContains(t, b2CheckDirsSyncedBeforeRecord(events, "undone", []string{dir}), "had not been seen to return")
	})

	t.Run("a_directory_that_does_not_exist_needs_no_sync", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a, r.b)
		r.writeRecord("undone")
		require.NoError(t, r.check("undone", r.a, r.b, filepath.Join(r.folder, "removed-by-the-run")))
	})

	t.Run("a_directory_whose_existence_cannot_be_told_is_an_error_not_a_skip", func(t *testing.T) {
		r := newB2DurabilityRig(t, "")
		r.sync(t, r.a, r.b)
		r.writeRecord("undone")
		plain := filepath.Join(r.home, "plain-file")
		require.NoError(t, os.WriteFile(plain, []byte("x"), 0o600))
		err := r.check("undone", r.a, r.b, filepath.Join(plain, "child"))
		require.ErrorContains(t, err, "cannot tell whether the required directory", "an unreadable observation is not a clean one")
	})

	t.Run("the_goroutine_id_is_read_from_the_stack", func(t *testing.T) {
		id, err := b2GoroutineID()
		require.NoError(t, err)
		require.Positive(t, id)
	})
}
