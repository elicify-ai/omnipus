package task

// #1979 (spec FR-022): moving a run's open record to its retry's session.

import (
	"errors"
	"reflect"
	"testing"
)

func TestRebindOpenRun1979(t *testing.T) {
	setup := func(t *testing.T) (*Store, string, *TaskRun) {
		t.Helper()
		s := New(t.TempDir())
		tk := &Task{Title: "rebind1979", Prompt: "x", Action: ActionLLM, WorkspaceID: "ws-1", AgentID: "worker", Status: StatusNext}
		if err := s.Create(tk); err != nil {
			t.Fatalf("Create: %v", err)
		}
		run, _, err := s.OpenRun(tk.ID, nil, RunKindManual, "session_rebind1979_from", []string{"session_rebind1979_main"})
		if err != nil {
			t.Fatalf("OpenRun: %v", err)
		}
		return s, tk.ID, run
	}

	t.Run("only the session changes", func(t *testing.T) {
		s, taskID, run := setup(t)
		got, err := s.RebindOpenRun(taskID, run.SessionID, "session_rebind1979_to")
		if err != nil {
			t.Fatalf("RebindOpenRun: %v", err)
		}
		want := *run
		want.SessionID = "session_rebind1979_to"
		if got == nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("returned run = %+v, want %+v", got, want)
		}
		stored, err := s.OpenRunForSession(taskID, want.SessionID)
		if err != nil || !reflect.DeepEqual(*stored, want) {
			t.Errorf("run under the new session = %+v, %v; want %+v", stored, err, want)
		}
		if _, err := s.OpenRunForSession(taskID, run.SessionID); !errors.Is(err, ErrRunNotFound) {
			t.Errorf("run under the old session: %v, want ErrRunNotFound", err)
		}
		if runs, err := s.ListRuns(taskID); err != nil || len(runs) != 1 {
			t.Errorf("runs = %+v, %v; want the one moved run", runs, err)
		}
	})

	t.Run("a closed run is refused", func(t *testing.T) {
		s, taskID, run := setup(t)
		if err := s.CloseRun(taskID, run.RunID, StatusDone, "finished"); err != nil {
			t.Fatalf("CloseRun: %v", err)
		}
		if _, err := s.RebindOpenRun(taskID, run.SessionID, "session_rebind1979_to"); !errors.Is(err, ErrRunAlreadyClosed) {
			t.Errorf("RebindOpenRun of a closed run: %v, want ErrRunAlreadyClosed", err)
		}
		runs, err := s.ListRuns(taskID)
		if err != nil || len(runs) != 1 || runs[0].SessionID != run.SessionID {
			t.Errorf("runs = %+v, %v; want the closed run unchanged", runs, err)
		}
	})

	t.Run("no run bound to the session", func(t *testing.T) {
		s, taskID, _ := setup(t)
		if _, err := s.RebindOpenRun(taskID, "session_rebind1979_none", "session_rebind1979_to"); !errors.Is(err, ErrRunNotFound) {
			t.Errorf("RebindOpenRun from a session without a run: %v, want ErrRunNotFound", err)
		}
	})
}
