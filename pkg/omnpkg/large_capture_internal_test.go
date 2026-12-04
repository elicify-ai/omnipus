package omnpkg

// LJT-05 (capture retry part), DLJ-3: ReadStable may call the consumer a
// second time after a change; the capture then keeps only the second copy.
// A spilled first copy is removed and an in-memory first copy gives its
// budget back. A failed capture leaves no private file and no budget use.

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"testing"
)

func ljInternalRun(t *testing.T) (*captureRun, *DirStore) {
	t.Helper()
	s, err := OpenDirStore(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return newCaptureRun(s), s
}

func TestLJCaptureRetryKeepsOnlySecondCopy(t *testing.T) {
	run, store := ljInternalRun(t)
	first := bytes.Repeat([]byte("1"), CaptureMemoryFileMax+5)
	second := bytes.Repeat([]byte("2"), CaptureMemoryFileMax+7)
	f, err := run.capture("omnipus/x/big", 0o644, func(consume func(io.Reader) error) error {
		if err := consume(bytes.NewReader(first)); err != nil {
			return err
		}
		return consume(bytes.NewReader(second))
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	names, _ := store.List("")
	if len(names) != 1 {
		t.Fatalf("store holds %v after a retry, want only the second copy", names)
	}
	rc, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, second) || f.Size != int64(len(second)) {
		t.Fatalf("capture holds %d bytes, want the second copy (%d)", len(got), len(second))
	}

	// In memory: the first copy's budget is given back.
	_, err = run.capture("omnipus/x/small", 0o644, func(consume func(io.Reader) error) error {
		if cerr := consume(bytes.NewReader(make([]byte, 1000))); cerr != nil {
			return cerr
		}
		return consume(bytes.NewReader(make([]byte, 300)))
	})
	if err != nil {
		t.Fatal(err)
	}
	if used := run.memUsed(); used != 300 {
		t.Fatalf("memory budget used = %d after a retried small capture, want 300", used)
	}
}

func TestLJCaptureFailureLeavesNothing(t *testing.T) {
	run, store := ljInternalRun(t)
	boom := errors.New("refused by the reader")
	_, err := run.capture("omnipus/x/big", 0o644, func(consume func(io.Reader) error) error {
		if err := consume(bytes.NewReader(make([]byte, CaptureMemoryFileMax+1))); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err=%v, want the fill error", err)
	}
	if names, _ := store.List(""); len(names) != 0 {
		t.Fatalf("a failed capture left %v", names)
	}
	_, err = run.capture("omnipus/x/small", 0o644, func(consume func(io.Reader) error) error {
		if cerr := consume(bytes.NewReader(make([]byte, 400))); cerr != nil {
			return cerr
		}
		return boom
	})
	if !errors.Is(err, boom) || run.memUsed() != 0 {
		t.Fatalf("err=%v used=%d, want the fill error and no budget use", err, run.memUsed())
	}
	// A fill that never calls consume is an error, never an empty capture.
	if _, err := run.capture("omnipus/x/none", 0o644, func(func(io.Reader) error) error { return nil }); err == nil {
		t.Fatal("a capture with no content succeeded")
	}
}
