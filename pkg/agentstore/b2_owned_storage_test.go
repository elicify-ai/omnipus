package agentstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// Only the argument shapes are prescribed by r6. Reflection lets the real Store
// method be called without inventing its new return carrier or a production shim.
// Missing methods are dependency failures, never behavioural RED proof.
func b2StoreCall(t *testing.T, s *Store, name string, args ...any) ([]reflect.Value, error) {
	t.Helper()
	method := reflect.ValueOf(s).MethodByName(name)
	if !method.IsValid() {
		t.Fatalf("BLOCKED: agentstore.Store.%s not implemented — required by B2 WP2 / DB2-25/34", name)
	}
	require.Equal(t, len(args), method.Type().NumIn(), "spec-named call shape %s", name)
	in := make([]reflect.Value, len(args))
	for i, arg := range args {
		value := reflect.ValueOf(arg)
		if value.Type().AssignableTo(method.Type().In(i)) {
			in[i] = value
			continue
		}
		// `owned` is the spec's {soul_sha256, agent_md_sha256}, decoded into
		// the actual implementation's parameter, not a parallel wire type.
		raw, err := json.Marshal(arg)
		require.NoError(t, err)
		p := reflect.New(method.Type().In(i))
		require.NoError(t, json.Unmarshal(raw, p.Interface()))
		in[i] = p.Elem()
	}
	out := method.Call(in)
	errorType := reflect.TypeFor[error]()
	for _, v := range out {
		if v.Type().Implements(errorType) && !v.IsNil() {
			return out, v.Interface().(error)
		}
	}
	return out, nil
}

func b2OwnedHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func b2OwnedPending(t *testing.T) (*Store, string, string, string) {
	t.Helper()
	home, id := t.TempDir(), "b2-owned-agent"
	s := New(home)
	res, err := s.CreatePendingState(id, pendingTestAgent(id), "owned soul", "owned instructions")
	require.NoError(t, err)
	require.Equal(t, PersistenceComplete, res.PersistenceStatus, "real pending fixture")
	return s, home, id, res.Revision
}

func b2OwnedFiles() map[string]string {
	return map[string]string{"soul_sha256": b2OwnedHash("owned soul"), "agent_md_sha256": b2OwnedHash("owned instructions")}
}

func b2StorageBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

func TestB2WithdrawPublished(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed_%t", changed), func(t *testing.T) {
			s, home, id, revision := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			published := filepath.Join(RecordsDir(home), id+".json")
			if changed {
				require.NoError(t, os.WriteFile(filepath.Join(pendingAgentDir(home, id), "AGENT.md"), []byte("person edited instructions"), 0o600))
			}
			before := b2StorageBytes(t, published)
			_, err := b2StoreCall(t, s, "WithdrawPublished", id, revision)
			if changed {
				require.Error(t, err, "DB2-7: stale revision must refuse withdrawal")
				require.Equal(t, before, b2StorageBytes(t, published))
				require.NoFileExists(t, pendingRecordPath(home, id))
				return
			}
			require.NoError(t, err)
			require.NoFileExists(t, published)
			require.Equal(t, before, b2StorageBytes(t, pendingRecordPath(home, id)), "withdraw is a byte-preserving rename")
			require.Equal(t, []byte("owned soul"), b2StorageBytes(t, filepath.Join(pendingAgentDir(home, id), "SOUL.md")))
		})
	}
}

// DB2-25; unit part of 074/139. Foreign data is never recursively deleted.
func TestB2DiscardImportOwned(t *testing.T) {
	for _, kind := range []string{"empty_after_owned_removed", "foreign_file", "changed_soul", "changed_instructions", "published_refused"} {
		t.Run(kind, func(t *testing.T) {
			s, home, id, _ := b2OwnedPending(t)
			folder := pendingAgentDir(home, id)
			kept := map[string]string{}
			switch kind {
			case "foreign_file":
				kept["notes.txt"] = "user data"
			case "changed_soul":
				kept["SOUL.md"] = "person changed soul"
			case "changed_instructions":
				kept["AGENT.md"] = "person changed instructions"
			case "published_refused":
				require.NoError(t, s.PublishPending(id))
			}
			for name, body := range kept {
				require.NoError(t, os.WriteFile(filepath.Join(folder, name), []byte(body), 0o600))
			}
			_, err := b2StoreCall(t, s, "DiscardImportOwned", id, b2OwnedFiles())
			if kind == "published_refused" {
				require.Error(t, err, "DB2-25: never discard a published record")
				require.Equal(t, []byte("owned soul"), b2StorageBytes(t, filepath.Join(folder, "SOUL.md")))
				require.FileExists(t, filepath.Join(RecordsDir(home), id+".json"))
				return
			}
			require.NoError(t, err)
			require.NoFileExists(t, pendingRecordPath(home, id))
			for _, name := range []string{"SOUL.md", "AGENT.md"} {
				if _, foreign := kept[name]; !foreign {
					require.NoFileExists(t, filepath.Join(folder, name))
				}
			}
			for name, body := range kept {
				require.Equal(t, []byte(body), b2StorageBytes(t, filepath.Join(folder, name)))
			}
			if len(kept) == 0 {
				require.NoDirExists(t, folder, "empty owned folder is removed non-recursively")
			} else {
				require.DirExists(t, folder, "foreign entries keep their folder")
			}
			_, err = b2StoreCall(t, s, "DiscardImportOwned", id, b2OwnedFiles())
			require.NoError(t, err, "idempotent second removal")
		})
	}
}

// B2-S-139 unit boundary: fault the real strict directory-sync primitive.
func TestB2OwnedRemovalSyncFailures(t *testing.T) {
	for _, kind := range []string{"withdraw_record_dir", "discard_record_dir", "discard_home_dir", "discard_home_parent"} {
		t.Run(kind, func(t *testing.T) {
			s, home, id, rev := b2OwnedPending(t)
			method := "DiscardImportOwned"
			args := []any{id, b2OwnedFiles()}
			dir := RecordsDir(home)
			if kind == "withdraw_record_dir" {
				require.NoError(t, s.PublishPending(id))
				method, args = "WithdrawPublished", []any{id, rev}
			} else if kind == "discard_home_dir" {
				dir = pendingAgentDir(home, id)
			} else if kind == "discard_home_parent" {
				dir = filepath.Join(home, "agents")
			}
			fault, calls := errors.New("B2 strict sync fault"), 0
			restore := fileutil.SetDirSyncFaultForTest(func(got string) error {
				if filepath.Clean(got) == filepath.Clean(dir) {
					calls++
					return fault
				}
				return nil
			})
			t.Cleanup(restore)
			_, err := b2StoreCall(t, s, method, args...)
			require.Positive(t, calls, "DB2-34: sync exact mutated directory %s", dir)
			require.ErrorIs(t, err, fault, "sync failure is never a warn-only removal")
		})
	}
}

func TestB2CaptureForExportRejectsUnsafeSource(t *testing.T) {
	for _, kind := range []string{"soul_symlink", "instructions_symlink", "record_over_1MiB"} {
		t.Run(kind, func(t *testing.T) {
			s, home, id, _ := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			if kind == "record_over_1MiB" {
				path := filepath.Join(RecordsDir(home), id+".json")
				raw := b2StorageBytes(t, path)
				raw = append(raw, []byte(strings.Repeat(" ", (1<<20)+1-len(raw)))...)
				require.NoError(t, os.WriteFile(path, raw, 0o600))
			} else {
				file := "SOUL.md"
				if kind == "instructions_symlink" {
					file = "AGENT.md"
				}
				path := filepath.Join(pendingAgentDir(home, id), file)
				require.NoError(t, os.Remove(path))
				outside := filepath.Join(t.TempDir(), "outside")
				require.NoError(t, os.WriteFile(outside, []byte("not exportable"), 0o600))
				require.NoError(t, os.Symlink(outside, path))
			}
			_, err := b2StoreCall(t, s, "CaptureForExport", id)
			require.Error(t, err, "FR-008 capture refuses links and oversized record")
		})
	}
}
