package agentstore_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// B8T-04 / DB8-5 / CA145. Reflection is only an adapter to the exact exported
// API while its declarations are absent at the RED base. The agentstore.Store, files,
// revision check, publication and (below) CheckUndoParts are real. No test-side
// implementation substitutes for ReadRaw, RestoreExact or AddAssignments.
type b8RawFile struct {
	Present bool
	Bytes   []byte
}

type b8RawImage struct {
	Entity, Soul, AgentMD b8RawFile
	Revision              string
}

const b8OldEntity = "{ \"name\" : \"Writer\", \"id\" : \"w1\", \"type\" : \"custom\", \"description\" : \"before\", \"skills\" : [\"old\",\"missing\"], \"skill_grants\" : {\"old\":\"stale-generation\"}, \"tools\" : {\"mcp\":{\"servers\":[{\"id\":\"retained\"}]}} }\n"
const b8NewEntity = "{\"id\":\"w1\",\"name\":\"Writer\",\"type\":\"custom\",\"description\":\"after\",\"skills\":[\"old\",\"missing\"],\"skill_grants\":{\"old\":\"stale-generation\"},\"tools\":{\"mcp\":{\"servers\":[{\"id\":\"retained\"}]}}}\n"

func b8RequireMethod(t *testing.T, s *agentstore.Store, name string) reflect.Value {
	t.Helper()
	m := reflect.ValueOf(s).MethodByName(name)
	if !m.IsValid() {
		switch name {
		case "ReadRaw":
			t.Fatal("BLOCKED: ReadRaw / RawState / RawFile not implemented - required by B8T-04 / DB8-5 / CA145")
		case "RestoreExact":
			t.Fatal("BLOCKED: RestoreExact not implemented - required by B8T-04 / B8R-12a / CA145")
		case "AddAssignments":
			t.Fatal("BLOCKED: AddAssignments not implemented - required by B8T-03 / B8R-08c / CA145")
		default:
			t.Fatalf("unexpected test adapter method %q", name)
		}
	}
	return m
}

func b8DecodeRaw(t *testing.T, v reflect.Value) b8RawImage {
	t.Helper()
	require.Equal(t, reflect.Struct, v.Kind(), "CA145 RawState is a value struct")
	require.Equal(t, "RawState", v.Type().Name())
	require.Equal(t, "github.com/elicify-ai/omnipus/pkg/agentstore", v.Type().PkgPath())
	read := func(name string) b8RawFile {
		f := v.FieldByName(name)
		require.True(t, f.IsValid(), "RawState.%s exists", name)
		require.Equal(t, reflect.Struct, f.Kind())
		require.Equal(t, "RawFile", f.Type().Name())
		p, b := f.FieldByName("Present"), f.FieldByName("Bytes")
		require.True(t, p.IsValid(), "%s.Present exists", name)
		require.True(t, b.IsValid(), "%s.Bytes exists", name)
		require.Equal(t, reflect.TypeOf(false), p.Type())
		require.Equal(t, reflect.TypeOf([]byte(nil)), b.Type())
		return b8RawFile{Present: p.Bool(), Bytes: append([]byte(nil), b.Bytes()...)}
	}
	r := v.FieldByName("Revision")
	require.True(t, r.IsValid(), "RawState.Revision exists")
	require.Equal(t, reflect.String, r.Kind())
	return b8RawImage{Entity: read("Entity"), Soul: read("Soul"), AgentMD: read("AgentMD"), Revision: r.String()}
}

func b8ReadRaw(t *testing.T, s *agentstore.Store) (b8RawImage, reflect.Value) {
	t.Helper()
	m := b8RequireMethod(t, s, "ReadRaw")
	require.Equal(t, 1, m.Type().NumIn())
	require.Equal(t, reflect.TypeOf(""), m.Type().In(0))
	require.Equal(t, 2, m.Type().NumOut())
	require.Equal(t, reflect.TypeOf((*error)(nil)).Elem(), m.Type().Out(1))
	out := m.Call([]reflect.Value{reflect.ValueOf("w1")})
	require.True(t, out[1].IsNil(), "ReadRaw failed: %v", out[1].Interface())
	return b8DecodeRaw(t, out[0]), out[0]
}

func b8Restore(t *testing.T, s *agentstore.Store, revision string, img reflect.Value, guard func(string, b8RawImage) error) (agentstore.MutationResult, error) {
	t.Helper()
	m := b8RequireMethod(t, s, "RestoreExact")
	mt := m.Type()
	require.Equal(t, 4, mt.NumIn(), "CA145 fourth argument is the locked beforeWrite callback")
	require.Equal(t, reflect.TypeOf(""), mt.In(0))
	require.Equal(t, reflect.TypeOf(""), mt.In(1))
	require.Equal(t, img.Type(), mt.In(2))
	require.Equal(t, 2, mt.NumOut())
	require.Equal(t, reflect.TypeOf(agentstore.MutationResult{}), mt.Out(0))
	errType := reflect.TypeOf((*error)(nil)).Elem()
	require.Equal(t, errType, mt.Out(1))
	gt := mt.In(3)
	require.Equal(t, reflect.Func, gt.Kind())
	require.Equal(t, 2, gt.NumIn())
	require.Equal(t, reflect.TypeOf(""), gt.In(0))
	require.Equal(t, img.Type(), gt.In(1))
	require.Equal(t, 1, gt.NumOut())
	require.Equal(t, errType, gt.Out(0))
	callback := reflect.Zero(gt)
	if guard != nil {
		callback = reflect.MakeFunc(gt, func(args []reflect.Value) []reflect.Value {
			err := guard(args[0].String(), b8DecodeRaw(t, args[1]))
			if err != nil {
				return []reflect.Value{reflect.ValueOf(err)}
			}
			return []reflect.Value{reflect.Zero(errType)}
		})
	}
	out := m.Call([]reflect.Value{reflect.ValueOf("w1"), reflect.ValueOf(revision), img, callback})
	result, ok := out[0].Interface().(agentstore.MutationResult)
	require.True(t, ok, "CA145 method result has exact MutationResult type")
	if !out[1].IsNil() {
		callErr, isError := out[1].Interface().(error)
		require.True(t, isError, "CA145 method error result implements error")
		return result, callErr
	}
	return result, nil
}

func b8Paths(home string) []string {
	return []string{
		filepath.Join(agentstore.RecordsDir(home), "w1.json"),
		filepath.Join(home, "agents", "w1", "SOUL.md"),
		filepath.Join(home, "agents", "w1", "AGENT.md"),
	}
}

func b8WriteFixture(t *testing.T, home, entity, soul string, agentMD *string) {
	t.Helper()
	paths := b8Paths(home)
	for _, p := range paths {
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	}
	require.NoError(t, os.WriteFile(paths[0], []byte(entity), 0o600))
	require.NoError(t, os.WriteFile(paths[1], []byte(soul), 0o600))
	if agentMD != nil {
		require.NoError(t, os.WriteFile(paths[2], []byte(*agentMD), 0o600))
	}
}

func b8RawStore(t *testing.T, methods ...string) (*agentstore.Store, string) {
	t.Helper()
	// Fail on absent API before touching fixtures. The successful future path
	// preserves its synthetic fixture (no cleanup/deletion in this test).
	for _, name := range methods {
		b8RequireMethod(t, &agentstore.Store{}, name)
	}
	home, err := os.MkdirTemp("", "1094-b8-raw-")
	require.NoError(t, err)
	t.Logf("synthetic raw fixture: %s", home)
	s := agentstore.New(home)
	return s, home
}

func b8AssertFiles(t *testing.T, home string, want b8RawImage) {
	t.Helper()
	for i, f := range []b8RawFile{want.Entity, want.Soul, want.AgentMD} {
		b, err := os.ReadFile(b8Paths(home)[i])
		if !f.Present {
			require.ErrorIs(t, err, os.ErrNotExist, "file %d must be absent, not present-empty", i)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, string(f.Bytes), string(b), "raw bytes of file %d", i)
	}
}

func TestB8ReadRaw_ExactBytesAndPresence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		agentMD *string
	}{
		{"absent", nil}, {"present_empty", new(string)}, {"present_bytes", b8String("local agent instructions\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := b8RawStore(t, "ReadRaw")
			b8WriteFixture(t, home, b8OldEntity, "local soul\n", tc.agentMD)
			raw, _ := b8ReadRaw(t, s)
			want := b8RawImage{Entity: b8RawFile{true, []byte(b8OldEntity)}, Soul: b8RawFile{true, []byte("local soul\n")}, Revision: raw.Revision}
			if tc.agentMD != nil {
				want.AgentMD = b8RawFile{Present: true, Bytes: []byte(*tc.agentMD)}
			}
			// Bytes are compared as strings separately: nil and []byte{} have
			// identical bytes, but Present MUST distinguish absent from empty.
			require.Equal(t, want.Entity, raw.Entity)
			require.Equal(t, want.Soul, raw.Soul)
			require.Equal(t, want.AgentMD.Present, raw.AgentMD.Present)
			require.Equal(t, string(want.AgentMD.Bytes), string(raw.AgentMD.Bytes))
			require.Regexp(t, `^[a-f0-9]{64}$`, raw.Revision)
			state, err := s.ReadState("w1")
			require.NoError(t, err)
			require.Equal(t, state.Revision, raw.Revision, "same real store revision, raw presence is additional information")
			b8AssertFiles(t, home, want)
		})
	}
}

func b8String(s string) *string { return &s }

func TestB8RestoreExact_AutomaticRestoresRawAndAbsence(t *testing.T) {
	s, home := b8RawStore(t, "ReadRaw", "RestoreExact")
	b8WriteFixture(t, home, b8OldEntity, "before soul\n", nil)
	before, image := b8ReadRaw(t, s)
	b8WriteFixture(t, home, b8NewEntity, "imported soul\n", b8String("imported AGENT\n"))
	current, _ := b8ReadRaw(t, s)
	require.NotEqual(t, before.Revision, current.Revision, "control: all three files differ")
	result, err := b8Restore(t, s, current.Revision, image, nil)
	require.NoError(t, err)
	require.Equal(t, agentstore.PersistenceComplete, result.PersistenceStatus)
	b8AssertFiles(t, home, before)
	after, _ := b8ReadRaw(t, s)
	require.Equal(t, before, after, "exact raw JSON, stale grants and absent AGENT.md restored; no bindingMutate")
}

func TestB8RestoreExact_RejectsStaleRevisionNoWrites(t *testing.T) {
	s, home := b8RawStore(t, "ReadRaw", "RestoreExact")
	b8WriteFixture(t, home, b8OldEntity, "before soul\n", nil)
	before, image := b8ReadRaw(t, s)
	b8WriteFixture(t, home, b8NewEntity, "outside soul\n", b8String("outside AGENT\n"))
	live, _ := b8ReadRaw(t, s)
	calls := 0
	result, err := b8Restore(t, s, before.Revision, image, func(string, b8RawImage) error { calls++; return nil })
	require.ErrorIs(t, err, agentstore.ErrRevisionConflict)
	require.ErrorContains(t, err, "revision conflict")
	require.Equal(t, agentstore.PersistenceNone, result.PersistenceStatus)
	require.Empty(t, result.ChangedFields)
	require.Equal(t, 0, calls, "revision refusal precedes guard and all publication")
	b8AssertFiles(t, home, live)
}

func TestB8RestoreExact_GuardRefusalWritesNothing(t *testing.T) {
	s, home := b8RawStore(t, "ReadRaw", "RestoreExact")
	b8WriteFixture(t, home, b8OldEntity, "before soul\n", nil)
	_, image := b8ReadRaw(t, s)
	b8WriteFixture(t, home, b8NewEntity, "imported soul\n", b8String("imported AGENT\n"))
	live, _ := b8ReadRaw(t, s)
	stop := errors.New("test: guard refuses entity")
	var calls []string
	result, err := b8Restore(t, s, live.Revision, image, func(file string, got b8RawImage) error {
		calls = append(calls, file)
		require.Equal(t, live, got, "guard receives current raw state under lock")
		return stop
	})
	require.ErrorIs(t, err, stop)
	require.ErrorContains(t, err, "guard refuses entity")
	require.Equal(t, []string{"entity"}, calls)
	require.Equal(t, agentstore.PersistenceNone, result.PersistenceStatus)
	require.Empty(t, result.ChangedFields)
	b8AssertFiles(t, home, live)
}

func b8Parts(img b8RawImage) omnpkg.UndoParts {
	parts := omnpkg.UndoParts{}
	for name, f := range map[string]b8RawFile{"entity": img.Entity, "soul": img.Soul, "agent_md": img.AgentMD} {
		if f.Present {
			sum := sha256.Sum256(f.Bytes)
			parts["agent:w1/"+name] = hex.EncodeToString(sum[:])
		}
	}
	return parts
}

// S-22h store boundary: real guard/marks, partial publication, reopen agentstore.Store.
// This does NOT claim gateway kept_items rendering or owner containment.
func TestB8RestoreExact_RestartAcceptsOwnProgressAndKeepsOutsideEdit(t *testing.T) {
	for _, outsideEdit := range []bool{false, true} {
		name := "own_progress_finishes"
		if outsideEdit {
			name = "unmarked_soul_edit_survives"
		}
		t.Run(name, func(t *testing.T) {
			s, home := b8RawStore(t, "ReadRaw", "RestoreExact")
			b8WriteFixture(t, home, b8OldEntity, "before soul\n", b8String("before AGENT\n"))
			before, image := b8ReadRaw(t, s)
			b8WriteFixture(t, home, b8NewEntity, "imported soul\n", b8String("imported AGENT\n"))
			approved, _ := b8ReadRaw(t, s)
			guard := omnpkg.UndoGuard{Approved: b8Parts(approved), Marks: omnpkg.UndoMarks{}}
			ledgerPath := filepath.Join(home, "guard-evidence.json")
			guard.Mark = func(ends map[string]string) error {
				for part, sum := range ends {
					guard.Marks[part] = append(guard.Marks[part], sum)
				}
				b, err := json.Marshal(guard.Marks)
				if err != nil {
					return err
				}
				return os.WriteFile(ledgerPath, b, 0o600)
			}
			stop := errors.New("test: crash before soul mark")
			var firstCalls []string
			result, err := b8Restore(t, s, approved.Revision, image, func(file string, live b8RawImage) error {
				firstCalls = append(firstCalls, file)
				if err := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, b8Parts(live), nil); err != nil {
					return err
				}
				if file == "soul" {
					return stop
				}
				return guard.Mark(map[string]string{"agent:w1/" + file: b8Parts(before)["agent:w1/"+file]})
			})
			require.ErrorIs(t, err, stop)
			require.Equal(t, []string{"entity", "soul"}, firstCalls)
			require.Equal(t, agentstore.PersistencePartial, result.PersistenceStatus)
			require.Equal(t, []string{"entity"}, result.ChangedFields)
			partly := approved
			partly.Entity = before.Entity
			b8AssertFiles(t, home, partly)
			// Reopen only after verifying the first inverse's exact progress.
			storedMarks, err := os.ReadFile(ledgerPath)
			require.NoError(t, err)
			guard.Marks = nil
			require.NoError(t, json.Unmarshal(storedMarks, &guard.Marks))
			require.Equal(t, omnpkg.UndoMarks{"agent:w1/entity": {b8Parts(before)["agent:w1/entity"]}}, guard.Marks)
			if outsideEdit {
				require.NoError(t, os.WriteFile(b8Paths(home)[1], []byte("person's later soul\n"), 0o600))
			}
			s = agentstore.New(home)
			live, _ := b8ReadRaw(t, s)
			var kept []string
			result, err = b8Restore(t, s, live.Revision, image, func(file string, current b8RawImage) error {
				if checkErr := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, b8Parts(current), nil); checkErr != nil {
					var changed *omnpkg.PartChangedError
					if errors.As(checkErr, &changed) {
						kept = append(kept, changed.Part)
					}
					return checkErr
				}
				return guard.Mark(map[string]string{"agent:w1/" + file: b8Parts(before)["agent:w1/"+file]})
			})
			if outsideEdit {
				require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
				var changed *omnpkg.PartChangedError
				require.ErrorAs(t, err, &changed)
				require.Equal(t, "agent:w1/soul", changed.Part)
				require.Equal(t, []string{"agent:w1/soul"}, kept, "specific unmarked edit is identified to caller, not overwritten")
				b8AssertFiles(t, home, live)
			} else {
				require.NoError(t, err)
				require.Equal(t, agentstore.PersistenceComplete, result.PersistenceStatus)
				require.Empty(t, kept, "own marked first-file progress is not an outside edit")
				b8AssertFiles(t, home, before)
			}
		})
	}
}

func b8AddAssignments(t *testing.T, s *agentstore.Store, revision string, skills map[string]string, mcp []string) (agentstore.MutationResult, error) {
	t.Helper()
	m := b8RequireMethod(t, s, "AddAssignments")
	require.Equal(t, reflect.TypeOf(func(string, string, map[string]string, []string) (agentstore.MutationResult, error) {
		return agentstore.MutationResult{}, nil
	}), m.Type(), "CA145 exact signature")
	out := m.Call([]reflect.Value{reflect.ValueOf("w1"), reflect.ValueOf(revision), reflect.ValueOf(skills), reflect.ValueOf(mcp)})
	result, ok := out[0].Interface().(agentstore.MutationResult)
	require.True(t, ok, "CA145 method result has exact MutationResult type")
	if !out[1].IsNil() {
		callErr, isError := out[1].Interface().(error)
		require.True(t, isError, "CA145 method error result implements error")
		return result, callErr
	}
	return result, nil
}

func TestB8AgentMerge_AddAssignmentsPreservesRetainedGrants(t *testing.T) {
	s, home := b8RawStore(t, "ReadRaw", "AddAssignments")
	b8WriteFixture(t, home, b8OldEntity, "unchanged soul\n", b8String("unchanged AGENT\n"))
	before, _ := b8ReadRaw(t, s)
	generation := strings.Repeat("a", 64)
	result, err := b8AddAssignments(t, s, before.Revision, map[string]string{"old": strings.Repeat("b", 64), "new": generation}, []string{"retained", "added"})
	require.NoError(t, err)
	require.Equal(t, agentstore.PersistenceComplete, result.PersistenceStatus)
	after, _ := b8ReadRaw(t, s)
	var got map[string]any
	require.NoError(t, json.Unmarshal(after.Entity.Bytes, &got))
	var want map[string]any
	// Literal semantic before-image plus only the specified additions.
	require.NoError(t, json.Unmarshal([]byte(b8OldEntity), &want))
	want["skills"] = []any{"old", "missing", "new"}
	want["skill_grants"] = map[string]any{"old": "stale-generation", "new": generation}
	want["tools"] = map[string]any{"mcp": map[string]any{"servers": []any{map[string]any{"id": "retained"}, map[string]any{"id": "added"}}}}
	require.Equal(t, want, got, "only new skill gets a grant; retained stale and missing grants stay exactly as stored")
	require.Equal(t, before.Soul, after.Soul)
	require.Equal(t, before.AgentMD, after.AgentMD)
}
