package agent

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// step52CodeLetters is the code of the rows that look for it in every saved file
// (S-052.1, .17 and .19). Six digits can stand there by chance, in a number of a file
// or a time; with these letters a hit is a leak. The page /code takes it too.
const step52CodeLetters = "4U15L6"

// step52KeepWhenRed keeps what a red row has searched: the installation's files, the
// program log, the requests to the model and the audit log. The test's own folders
// are gone after it. The log of the run says where the copy is and what stands around
// every hit, for a machine that is gone after the run too.
func step52KeepWhenRed(t *testing.T, e *step52World, code string) {
	t.Helper()
	home := os.Getenv("HOME")
	require.NotEmpty(t, home)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		kept, err := os.MkdirTemp("", "s052-kept-")
		if err != nil {
			t.Logf("the files of this red run could not be kept: %v", err)
			return
		}
		t.Logf("the files of this red run are kept in %s", kept)
		keep := func(name string, content []byte) {
			to := filepath.Join(kept, name)
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				t.Logf("not kept: %v", err)
			} else if err := os.WriteFile(to, content, 0o600); err != nil {
				t.Logf("not kept: %v", err)
			}
			for from := 0; ; {
				at := bytes.Index(content[from:], []byte(code))
				if at < 0 {
					return
				}
				at += from
				from = at + len(code)
				t.Logf("HIT %s at %d of %d: %q", name, at, len(content), content[max(0, at-60):min(len(content), from+60)])
			}
		}
		keep("program.log", []byte(e.logBuf.String()))
		keep("model-requests.json", []byte(e.w.provider.promptsJSON()))
		audit, err := json.Marshal(e.readAudit())
		if err != nil {
			t.Logf("the audit log is not kept: %v", err)
		}
		keep("audit.json", audit)
		err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil //nolint:nilerr // The program still works here; what is left is kept.
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Logf("not kept: %v", err)
				return nil
			}
			name, err := filepath.Rel(home, path)
			if err != nil {
				return err
			}
			keep(filepath.Join("home", name), content)
			return nil
		})
		if err != nil {
			t.Logf("not all files are kept: %v", err)
		}
	})
}
