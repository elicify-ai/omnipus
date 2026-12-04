package agentstore

import (
	"bytes"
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

const b2MiB = 1 << 20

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

func b2SoulPath(home, id string) string { return filepath.Join(pendingAgentDir(home, id), "SOUL.md") }
func b2AgentMDPath(home, id string) string {
	return filepath.Join(pendingAgentDir(home, id), "AGENT.md")
}
func b2PublishedPath(home, id string) string {
	return filepath.Join(RecordsDir(home), id+".json")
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

// b2DiscardOutcome is this pack's port to the return carrier of
// agentstore.Store.DiscardImportOwned. The spec says only that the method
// "returns what it removed and what it left" and that a sync error "is returned
// as a failure of that artifact" (DB2-25, DB2-34); it names no Go type. The port
// maps the real results of the reflective call to this pack's file-level
// vocabulary:
//
//	removed  the artifacts removed: "pending" (the <id>.pending record), "SOUL.md",
//	         "AGENT.md" and "folder" (the emptied agent folder)
//	left     the names of the folder entries kept (a foreign file, a changed
//	         SOUL.md or AGENT.md); never the folder itself
//	failed   the artifacts whose removal or directory sync failed, with the
//	         names used for removed
//
// It is nil until the method exists and test-side reconciliation (the same
// author) assigns it in a bind file (test-disputes.md D31). While it is nil, any
// row that reads the carrier fails loudly with "BLOCKED".
var b2DiscardOutcome func(out []reflect.Value) (removed, left, failed []string)

func b2DiscardCarrier(t *testing.T, out []reflect.Value, row string) (removed, left, failed []string) {
	t.Helper()
	if b2DiscardOutcome == nil {
		t.Fatalf("BLOCKED: the return carrier of agentstore.Store.DiscardImportOwned is not bound — the spec says it \"returns what it removed and what it left\" (DB2-25) and names no Go type; assign port b2DiscardOutcome (test-disputes.md D31); row %s", row)
	}
	return b2DiscardOutcome(out)
}

// b2DiscardRow is the DB2-25 fixture table: what the agent folder holds when
// DiscardImportOwned runs, and what the spec says is removed and left.
type b2DiscardRow struct {
	kind string
	// foreign are the entries a person put in the folder after the import
	// (or the changed content of a file the import wrote).
	foreign map[string]string
	removed []string
	left    []string
	refused bool // a published record exists: the discard never runs
}

var b2DiscardRows = []b2DiscardRow{
	{kind: "empty_after_owned_removed", removed: []string{"pending", "SOUL.md", "AGENT.md", "folder"}},
	{kind: "foreign_file", foreign: map[string]string{"notes.txt": "user data"}, removed: []string{"pending", "SOUL.md", "AGENT.md"}, left: []string{"notes.txt"}},
	{kind: "changed_soul", foreign: map[string]string{"SOUL.md": "person changed soul"}, removed: []string{"pending", "AGENT.md"}, left: []string{"SOUL.md"}},
	{kind: "changed_instructions", foreign: map[string]string{"AGENT.md": "person changed instructions"}, removed: []string{"pending", "SOUL.md"}, left: []string{"AGENT.md"}},
	{kind: "published_refused", refused: true},
}

func b2BuildDiscard(t *testing.T, row b2DiscardRow) (*Store, string, string) {
	t.Helper()
	s, home, id, _ := b2OwnedPending(t)
	if row.refused {
		require.NoError(t, s.PublishPending(id))
	}
	for name, body := range row.foreign {
		require.NoError(t, os.WriteFile(filepath.Join(pendingAgentDir(home, id), name), []byte(body), 0o600))
	}
	return s, home, id
}

// DB2-25; unit part of 074/139. Foreign data is never recursively deleted.
func TestB2DiscardImportOwned(t *testing.T) {
	for _, row := range b2DiscardRows {
		t.Run(row.kind, func(t *testing.T) {
			s, home, id := b2BuildDiscard(t, row)
			folder := pendingAgentDir(home, id)
			out, err := b2StoreCall(t, s, "DiscardImportOwned", id, b2OwnedFiles())
			if row.refused {
				require.Error(t, err, "DB2-25: never discard a published record")
				require.Equal(t, []byte("owned soul"), b2StorageBytes(t, filepath.Join(folder, "SOUL.md")))
				require.FileExists(t, filepath.Join(RecordsDir(home), id+".json"))
				return
			}
			require.NoError(t, err)
			require.NoFileExists(t, pendingRecordPath(home, id))
			for _, name := range []string{"SOUL.md", "AGENT.md"} {
				if _, foreign := row.foreign[name]; !foreign {
					require.NoFileExists(t, filepath.Join(folder, name))
				}
			}
			for name, body := range row.foreign {
				require.Equal(t, []byte(body), b2StorageBytes(t, filepath.Join(folder, name)))
			}
			if len(row.foreign) == 0 {
				require.NoDirExists(t, folder, "empty owned folder is removed non-recursively")
			} else {
				require.DirExists(t, folder, "foreign entries keep their folder")
			}

			// The carrier: what it removed and what it left (DB2-25).
			removed, left, failed := b2DiscardCarrier(t, out, row.kind)
			require.ElementsMatch(t, row.removed, removed, "what the call reports it removed")
			require.ElementsMatch(t, row.left, left, "what the call reports it left")
			require.Empty(t, failed, "nothing failed on a clean run")

			// Idempotent: the second call removes nothing and leaves the same entries.
			again, err := b2StoreCall(t, s, "DiscardImportOwned", id, b2OwnedFiles())
			require.NoError(t, err, "idempotent second removal")
			removed, left, failed = b2DiscardCarrier(t, again, row.kind+" (second call)")
			require.Empty(t, removed, "the second call has nothing left to remove")
			require.ElementsMatch(t, row.left, left, "the second call leaves the same entries")
			require.Empty(t, failed)
		})
	}
}

// B2-S-139 unit boundary: fault the real strict directory-sync primitive.
func TestB2OwnedRemovalSyncFailures(t *testing.T) {
	// The artifacts whose removal each directory's sync covers (DB2-34): the
	// pending record is removed from the records directory, SOUL.md and AGENT.md
	// from the agent's own folder, and the emptied folder from its parent.
	covered := map[string][]string{
		"discard_record_dir":  {"pending"},
		"discard_home_dir":    {"SOUL.md", "AGENT.md"},
		"discard_home_parent": {"folder"},
	}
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
			out, err := b2StoreCall(t, s, method, args...)
			require.Positive(t, calls, "DB2-34: sync exact mutated directory %s", dir)
			require.ErrorIs(t, err, fault, "sync failure is never a warn-only removal")

			if method == "DiscardImportOwned" {
				// "A sync error is returned as a failure of that artifact" (DB2-34):
				// the carrier names a failed artifact, and only one whose directory
				// is the one that failed to sync.
				_, _, failed := b2DiscardCarrier(t, out, kind)
				require.NotEmpty(t, failed, "the failed sync is attributed to an artifact")
				require.Subset(t, covered[kind], failed, "only artifacts covered by the failed directory are reported failed")
			}
		})
	}
}

// b2CaptureRow is one CaptureForExport fixture. accept rows must return the
// agent's bytes and revision; every other row must be refused. The accept rows
// are the valid-source controls the CHECK asked for: an implementation that
// always returns an error satisfies every refusal row and fails every accept
// row. claim is the fixture control: it proves the row's files really are what
// the row says.
type b2CaptureRow struct {
	name   string
	accept bool
	setup  func(t *testing.T, home, id string)
	claim  func(t *testing.T, home, id string)
}

func b2CaptureRows() []b2CaptureRow {
	size := func(path func(home, id string) string, want int64) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			info, err := os.Lstat(path(home, id))
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular(), "the row's file is a regular file")
			require.Equal(t, want, info.Size(), "the row's file has the size the row names")
		}
	}
	kind := func(path func(home, id string) string, want string) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			info, err := os.Lstat(path(home, id))
			switch want {
			case "symlink":
				require.NoError(t, err)
				require.NotZero(t, info.Mode()&os.ModeSymlink, "the row's file is a link")
			case "directory":
				require.NoError(t, err)
				require.True(t, info.IsDir(), "the row's file is a directory")
			case "absent":
				require.ErrorIs(t, err, os.ErrNotExist, "the row's file is absent")
			default:
				t.Fatalf("test bug: claim kind %q", want)
			}
		}
	}
	fill := func(path func(home, id string) string, n int, char string) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			require.NoError(t, os.WriteFile(path(home, id), []byte(strings.Repeat(char, n)), 0o600))
		}
	}
	padRecord := func(n int) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			path := b2PublishedPath(home, id)
			raw := b2StorageBytes(t, path)
			require.LessOrEqual(t, len(raw), n)
			require.NoError(t, os.WriteFile(path, append(raw, []byte(strings.Repeat(" ", n-len(raw)))...), 0o600))
		}
	}
	linkOver := func(path func(home, id string) string) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			target := path(home, id)
			require.NoError(t, os.Remove(target))
			outside := filepath.Join(t.TempDir(), "outside")
			require.NoError(t, os.WriteFile(outside, []byte("not exportable"), 0o600))
			require.NoError(t, os.Symlink(outside, target))
		}
	}
	dirOver := func(path func(home, id string) string) func(*testing.T, string, string) {
		return func(t *testing.T, home, id string) {
			t.Helper()
			require.NoError(t, os.Remove(path(home, id)))
			require.NoError(t, os.Mkdir(path(home, id), 0o700))
		}
	}
	nothing := func(*testing.T, string, string) {}
	return []b2CaptureRow{
		{name: "valid_source", accept: true, setup: nothing, claim: func(t *testing.T, home, id string) {
			for _, path := range []string{b2PublishedPath(home, id), b2SoulPath(home, id), b2AgentMDPath(home, id)} {
				info, err := os.Lstat(path)
				require.NoError(t, err)
				require.True(t, info.Mode().IsRegular())
				require.Less(t, info.Size(), int64(b2MiB), "a valid source is well under the limit")
			}
		}},
		{name: "without_instructions", accept: true, setup: func(t *testing.T, home, id string) {
			require.NoError(t, os.Remove(b2AgentMDPath(home, id)))
		}, claim: kind(b2AgentMDPath, "absent")},
		{name: "record_exactly_1MiB", accept: true, setup: padRecord(b2MiB), claim: size(b2PublishedPath, b2MiB)},
		{name: "soul_exactly_1MiB", accept: true, setup: fill(b2SoulPath, b2MiB, "s"), claim: size(b2SoulPath, b2MiB)},
		{name: "instructions_exactly_1MiB", accept: true, setup: fill(b2AgentMDPath, b2MiB, "i"), claim: size(b2AgentMDPath, b2MiB)},
		{name: "soul_symlink", setup: linkOver(b2SoulPath), claim: kind(b2SoulPath, "symlink")},
		{name: "instructions_symlink", setup: linkOver(b2AgentMDPath), claim: kind(b2AgentMDPath, "symlink")},
		{name: "soul_is_directory", setup: dirOver(b2SoulPath), claim: kind(b2SoulPath, "directory")},
		{name: "record_over_1MiB", setup: padRecord(b2MiB + 1), claim: size(b2PublishedPath, b2MiB+1)},
		{name: "soul_over_1MiB", setup: fill(b2SoulPath, b2MiB+1, "s"), claim: size(b2SoulPath, b2MiB+1)},
		{name: "instructions_over_1MiB", setup: fill(b2AgentMDPath, b2MiB+1, "i"), claim: size(b2AgentMDPath, b2MiB+1)},
	}
}

// b2Blobs flattens every string and byte slice reachable from the non-error
// results of a reflective call. The spec says CaptureForExport "returns bytes
// and the revision" without naming a carrier, so the assertions look for the
// exact expected bytes anywhere in what came back, never for a field name.
func b2Blobs(out []reflect.Value) [][]byte {
	var blobs [][]byte
	errorType := reflect.TypeFor[error]()
	var walk func(v reflect.Value, depth int)
	walk = func(v reflect.Value, depth int) {
		if depth > 6 {
			return
		}
		switch v.Kind() {
		case reflect.String:
			blobs = append(blobs, []byte(v.String()))
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				blobs = append(blobs, append([]byte(nil), v.Bytes()...))
				return
			}
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i), depth+1)
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i), depth+1)
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i), depth+1)
				}
			}
		case reflect.Map:
			for _, key := range v.MapKeys() {
				walk(v.MapIndex(key), depth+1)
			}
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), depth+1)
			}
		}
	}
	for _, v := range out {
		if v.Type().Implements(errorType) {
			continue
		}
		walk(v, 0)
	}
	return blobs
}

// b2HasBlob reports whether some returned blob holds want. A blob that holds
// the bytes among others (one bundle for all three files) counts, so the check
// does not depend on how the implementation groups what it returns.
func b2HasBlob(blobs [][]byte, want []byte) bool {
	if len(want) == 0 {
		return false
	}
	for _, blob := range blobs {
		if bytes.Contains(blob, want) {
			return true
		}
	}
	return false
}

// Fixture controls for the capture tests. They pass on the base: they prove each
// row's files really are the size and type the row names, and that the store's
// own reader accepts every accept row, so a refusal can only come from the new
// method's rules.
func TestB2CaptureForExportFixtures(t *testing.T) {
	for _, row := range b2CaptureRows() {
		t.Run(row.name, func(t *testing.T) {
			s, home, id, created := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			row.setup(t, home, id)
			row.claim(t, home, id)
			if !row.accept {
				return
			}
			revision, err := s.PeekRevision(id)
			require.NoError(t, err, "the store's own reader accepts an accept row")
			require.NotEmpty(t, revision)
			if row.name == "valid_source" {
				require.Equal(t, created, revision, "an untouched source has the revision the import recorded")
			} else {
				require.NotEqual(t, created, revision, "a modified source has a different revision")
			}
		})
	}
}

// FR-008: CaptureForExport(id) reads the record, SOUL.md and AGENT.md with
// readSourceFile's rules (no links, regular files, readable, at most 1 MiB, the
// record too) and returns their bytes and the revision. Valid sources, including
// the exact 1 MiB boundary and an agent without instructions, are captured.
func TestB2CaptureForExportReturnsBytesAndRevision(t *testing.T) {
	for _, row := range b2CaptureRows() {
		if !row.accept {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			s, home, id, _ := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			row.setup(t, home, id)
			out, err := b2StoreCall(t, s, "CaptureForExport", id)
			require.NoError(t, err, "FR-008: a valid source is captured (%s)", row.name)
			blobs := b2Blobs(out)
			for _, file := range []struct{ name, path string }{
				{"record", b2PublishedPath(home, id)},
				{"SOUL.md", b2SoulPath(home, id)},
				{"AGENT.md", b2AgentMDPath(home, id)},
			} {
				raw, readErr := os.ReadFile(file.path)
				if file.name == "AGENT.md" && errors.Is(readErr, os.ErrNotExist) {
					continue // an agent without instructions has no AGENT.md to return
				}
				require.NoError(t, readErr)
				require.True(t, b2HasBlob(blobs, raw), "the %s bytes (%d) are returned", file.name, len(raw))
			}
			revision, peekErr := s.PeekRevision(id)
			require.NoError(t, peekErr)
			require.True(t, b2HasBlob(blobs, []byte(revision)), "the revision the store reports for this state is returned")
		})
	}
}

func TestB2CaptureForExportRejectsUnsafeSource(t *testing.T) {
	for _, row := range b2CaptureRows() {
		if row.accept {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			s, home, id, _ := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			row.setup(t, home, id)
			out, err := b2StoreCall(t, s, "CaptureForExport", id)
			require.Error(t, err, "FR-008 capture refuses %s", row.name)
			require.False(t, b2HasBlob(b2Blobs(out), []byte("not exportable")), "a refused link must not leak what it points at")
		})
	}
}

// b2ReferenceDiscard applies DB2-25 to an agent folder as it stands: the pending
// record goes, SOUL.md and AGENT.md go only when their SHA-256 equals the owned
// hash, and the folder goes only when nothing is left in it. It is the fixture
// control's independent reading of the rule, never a stand-in for the method.
func b2ReferenceDiscard(t *testing.T, home, id string) (removed, left []string) {
	t.Helper()
	if _, err := os.Stat(pendingRecordPath(home, id)); err == nil {
		removed = append(removed, "pending")
	}
	folder := pendingAgentDir(home, id)
	entries, err := os.ReadDir(folder)
	require.NoError(t, err)
	owned := b2OwnedFiles()
	ownedHash := map[string]string{"SOUL.md": owned["soul_sha256"], "AGENT.md": owned["agent_md_sha256"]}
	for _, entry := range entries {
		name := entry.Name()
		if want, isOwnedName := ownedHash[name]; isOwnedName && b2OwnedHash(string(b2StorageBytes(t, filepath.Join(folder, name)))) == want {
			removed = append(removed, name)
			continue
		}
		left = append(left, name)
	}
	if len(left) == 0 {
		removed = append(removed, "folder")
	}
	return removed, left
}

// Fixture controls for the discard, withdraw and sync tests. They pass on the
// base. They prove each row's folder really holds what the row claims, that the
// table's removed/left columns are what DB2-25 gives for that folder, that the
// three directories the sync tests fault are the three the spec names and are
// distinct, that a stale-revision row really is stale, and that the fault hook
// fires on the exact directory it names.
func TestB2OwnedStorageFixtures(t *testing.T) {
	for _, row := range b2DiscardRows {
		t.Run("discard_"+row.kind, func(t *testing.T) {
			_, home, id := b2BuildDiscard(t, row)
			if row.refused {
				require.FileExists(t, b2PublishedPath(home, id))
				require.NoFileExists(t, pendingRecordPath(home, id))
				return
			}
			require.FileExists(t, pendingRecordPath(home, id))
			require.NoFileExists(t, b2PublishedPath(home, id))
			removed, left := b2ReferenceDiscard(t, home, id)
			require.ElementsMatch(t, row.removed, removed, "the table's removed column is what DB2-25 gives for this folder")
			require.ElementsMatch(t, row.left, left, "the table's left column is what DB2-25 gives for this folder")
			ownedSoul := b2OwnedHash(string(b2StorageBytes(t, b2SoulPath(home, id)))) == b2OwnedFiles()["soul_sha256"]
			ownedAgentMD := b2OwnedHash(string(b2StorageBytes(t, b2AgentMDPath(home, id)))) == b2OwnedFiles()["agent_md_sha256"]
			require.Equal(t, row.kind != "changed_soul", ownedSoul, "SOUL.md is the import's own bytes unless the row changed it")
			require.Equal(t, row.kind != "changed_instructions", ownedAgentMD, "AGENT.md is the import's own bytes unless the row changed it")
		})
	}

	t.Run("sync_directories_are_the_three_the_spec_names", func(t *testing.T) {
		s, home, id, _ := b2OwnedPending(t)
		record, folder, parent := RecordsDir(home), pendingAgentDir(home, id), filepath.Join(home, "agents")
		for _, dir := range []string{record, folder, parent} {
			require.DirExists(t, dir)
		}
		require.NotEqual(t, record, folder)
		require.NotEqual(t, record, parent)
		require.NotEqual(t, folder, parent)
		require.Equal(t, record, filepath.Dir(pendingRecordPath(home, id)), "the pending record is removed from the records directory")
		require.Equal(t, folder, filepath.Dir(b2SoulPath(home, id)), "SOUL.md is removed from the agent's own folder")
		require.Equal(t, parent, filepath.Dir(folder), "the folder is removed from its parent")
		require.NoError(t, s.PublishPending(id))
		require.Equal(t, record, filepath.Dir(b2PublishedPath(home, id)), "withdraw renames within the records directory")
	})

	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("withdraw_revision_changed_%t", changed), func(t *testing.T) {
			s, home, id, revision := b2OwnedPending(t)
			require.NoError(t, s.PublishPending(id))
			if changed {
				require.NoError(t, os.WriteFile(b2AgentMDPath(home, id), []byte("person edited instructions"), 0o600))
			}
			current, err := s.PeekRevision(id)
			require.NoError(t, err)
			require.Equal(t, !changed, current == revision, "the recorded revision is stale exactly when AGENT.md was edited")
		})
	}

	t.Run("dir_sync_hook_fires_on_the_exact_directory", func(t *testing.T) {
		_, home, id, _ := b2OwnedPending(t)
		fault, target := errors.New("B2 hook control"), pendingAgentDir(home, id)
		restore := fileutil.SetDirSyncFaultForTest(func(got string) error {
			if filepath.Clean(got) == filepath.Clean(target) {
				return fault
			}
			return nil
		})
		t.Cleanup(restore)
		require.ErrorIs(t, fileutil.SyncDir(target), fault)
		require.NoError(t, fileutil.SyncDir(RecordsDir(home)), "the hook faults only the directory it names")
	})
}
