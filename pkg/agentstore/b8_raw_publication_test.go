package agentstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// B8T-04 / DB8-5 / CA145. Reflection is only an adapter to the exact exported
// API while its declarations are absent at the RED base. The Store, files,
// revision check and publication are real; the guard test is external. No test-side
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

func b8RequireMethod(t *testing.T, s *Store, name string) reflect.Value {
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

func b8ReadRaw(t *testing.T, s *Store) (b8RawImage, reflect.Value) {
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

func b8Restore(t *testing.T, s *Store, revision string, img reflect.Value, guard func(string, b8RawImage) error) (MutationResult, error) {
	t.Helper()
	m := b8RequireMethod(t, s, "RestoreExact")
	mt := m.Type()
	require.Equal(t, 4, mt.NumIn(), "CA145 fourth argument is the locked beforeWrite callback")
	require.Equal(t, reflect.TypeOf(""), mt.In(0))
	require.Equal(t, reflect.TypeOf(""), mt.In(1))
	require.Equal(t, img.Type(), mt.In(2))
	require.Equal(t, 2, mt.NumOut())
	require.Equal(t, reflect.TypeOf(MutationResult{}), mt.Out(0))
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
	result, ok := out[0].Interface().(MutationResult)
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
		filepath.Join(RecordsDir(home), "w1.json"),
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

func b8RawStore(t *testing.T, methods ...string) (*Store, string) {
	t.Helper()
	// Fail on absent API before touching fixtures. The successful future path
	// preserves its synthetic fixture (no cleanup/deletion in this test).
	for _, name := range methods {
		b8RequireMethod(t, &Store{}, name)
	}
	home, err := os.MkdirTemp("", "1094-b8-raw-")
	require.NoError(t, err)
	t.Logf("synthetic raw fixture: %s", home)
	s := New(home)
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

func b8String(s string) *string { return &s }

func b8AddAssignments(t *testing.T, s *Store, revision string, skills map[string]string, mcp []string) (MutationResult, error) {
	t.Helper()
	m := b8RequireMethod(t, s, "AddAssignments")
	require.Equal(t, reflect.TypeOf(func(string, string, map[string]string, []string) (MutationResult, error) {
		return MutationResult{}, nil
	}), m.Type(), "CA145 exact signature")
	out := m.Call([]reflect.Value{reflect.ValueOf("w1"), reflect.ValueOf(revision), reflect.ValueOf(skills), reflect.ValueOf(mcp)})
	result, ok := out[0].Interface().(MutationResult)
	require.True(t, ok, "CA145 method result has exact MutationResult type")
	if !out[1].IsNil() {
		callErr, isError := out[1].Interface().(error)
		require.True(t, isError, "CA145 method error result implements error")
		return result, callErr
	}
	return result, nil
}

func TestB8RestoreExact_PartialFailureNamesSavedFiles(t *testing.T) {
	s, home := b8RawStore(t, "ReadRaw", "RestoreExact")
	b8WriteFixture(t, home, b8OldEntity, "before soul\n", b8String("before AGENT\n"))
	before, image := b8ReadRaw(t, s)
	b8WriteFixture(t, home, b8NewEntity, "imported soul\n", b8String("imported AGENT\n"))
	live, _ := b8ReadRaw(t, s)
	replace := s.replaceFile
	stop := errors.New("test: SOUL publication failed")
	s.replaceFile = func(from, to string) error {
		if to == b8Paths(home)[1] {
			return stop
		}
		return replace(from, to)
	}
	result, err := b8Restore(t, s, live.Revision, image, nil)
	require.ErrorIs(t, err, stop)
	require.Equal(t, PersistencePartial, result.PersistenceStatus)
	require.Equal(t, []string{"entity"}, result.ChangedFields)
	require.Equal(t, []string{"soul", "agent_md"}, result.NotSaved)
	want := live
	want.Entity = before.Entity
	b8AssertFiles(t, home, want)
}

func TestB8AgentMerge_NoOpAndStaleAssignmentsNeverPublish(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "no_op"
		if stale {
			name = "stale_revision"
		}
		t.Run(name, func(t *testing.T) {
			s, home := b8RawStore(t, "ReadRaw", "AddAssignments")
			b8WriteFixture(t, home, b8OldEntity, "unchanged soul\n", b8String("unchanged AGENT\n"))
			before, _ := b8ReadRaw(t, s)
			calls := 0
			s.stageFile = func(string, []byte, os.FileMode) (string, error) {
				calls++
				return "", errors.New("test: unexpected stage")
			}
			s.replaceFile = func(string, string) error { calls++; return errors.New("test: unexpected publication") }
			s.removeFile = func(string) error { calls++; return errors.New("test: unexpected removal") }
			revision := before.Revision
			add := map[string]string{"old": strings.Repeat("a", 64)}
			if stale {
				revision = strings.Repeat("0", 64)
				add["new"] = strings.Repeat("a", 64)
			}
			result, err := b8AddAssignments(t, s, revision, add, []string{"retained"})
			if stale {
				require.ErrorIs(t, err, ErrRevisionConflict)
				require.ErrorContains(t, err, "revision conflict")
				require.Equal(t, PersistenceNone, result.PersistenceStatus)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 0, calls, "no writer/rebind on no-op; revision refusal is pre-write")
			require.Empty(t, result.ChangedFields)
			b8AssertFiles(t, home, before)
		})
	}
}
