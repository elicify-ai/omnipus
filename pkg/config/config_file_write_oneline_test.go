package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The config.json writer's error is logged by every caller; a CR or LF in a
// path or in a value a change step returns must not start a new log line
// (#1963, go/log-injection). The text stays useful: the escapes are shown.

var errOneLineSentinel = errors.New("sentinel")

func assertOneLine(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	msg := err.Error()
	if strings.ContainsAny(msg, "\r\n") {
		t.Fatalf("error text spans more than one line: %q", msg)
	}
}

func TestUpdateConfigFileErrorIsOneLine_ChangeValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := UpdateConfigFile(path, func(map[string]any) error {
		return errors.Join(errOneLineSentinel, errors.New("bad value \"x\nFAKE level=ERROR msg=forged\r\"\""))
	})
	assertOneLine(t, err)
	if !strings.Contains(err.Error(), `x\nFAKE level=ERROR msg=forged\r`) {
		t.Fatalf("error text lost the value (escaped CR/LF expected): %q", err.Error())
	}
	if !errors.Is(err, errOneLineSentinel) {
		t.Fatalf("errors.Is must still find the cause: %v", err)
	}
}

func TestUpdateConfigFileErrorIsOneLine_Path(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bad\nname\rdir")
	// config.json is a directory, so reading it fails with an error that
	// names the full path, CR and LF included.
	if err := os.MkdirAll(filepath.Join(dir, "config.json"), 0o700); err != nil {
		t.Skipf("file system refused a name with CR/LF: %v", err)
	}
	_, err := UpdateConfigFile(filepath.Join(dir, "config.json"), nil)
	assertOneLine(t, err)
	if !strings.Contains(err.Error(), `bad\nname\rdir`) {
		t.Fatalf("error text lost the path (escaped CR/LF expected): %q", err.Error())
	}
}

func TestUpdateConfigFileErrorIsOneLine_PlainErrorUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	_, err := UpdateConfigFile(path, func(map[string]any) error { return errOneLineSentinel })
	if err != errOneLineSentinel { //nolint:errorlint // identity is the point: a one-line error is not wrapped
		t.Fatalf("a one-line error must be returned as it is, got %#v", err)
	}
}
