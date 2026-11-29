package upgradefix

import (
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/nativebinding"
)

// Inventory carries the fields of the spec type config.SkillInventory (C-19
// step B): the installed skills, the project skills by workspace, whether the
// list is complete and, when it is not, the words for the log. The real type
// does not exist before the backend work lands, so the tests describe the
// inventory with this plain struct and ConvertConfigJSON copies it into the
// real type by field name.
type Inventory struct {
	Installed          []string
	ProjectByWorkspace map[string][]string
	Complete           bool
	Incomplete         string
}

// ConfigResult carries the three results of config.ConvertConfigJSON: the
// document, and the fields of the spec type config.ConfigConversion.
type ConfigResult struct {
	Out                []byte
	Changed            bool
	Deferred           bool
	TrustFrom, TrustTo string
	KeptKeys           []string
}

// ConvertConfigFunc is the pure config entry as the tests call it.
type ConvertConfigFunc func(raw []byte, inv Inventory) (ConfigResult, error)

// ConvertConfigJSON returns the bound pure config entry or fails BLOCKED. The
// bound function is checked to have the spec's shape; the spec types are
// filled and read by field name, so a missing or retyped field fails with the
// field's name instead of a compile error.
func ConvertConfigJSON(t testing.TB) ConvertConfigFunc {
	t.Helper()
	nativebinding.Require(t, "pkg/config", ConvertConfigJSONOf,
		"C-19 step B: the pure entry config.ConvertConfigJSON(raw, inv) (out, ConfigConversion, err) (test table row 69)")
	fn := reflect.ValueOf(ConvertConfigJSONOf)
	ft := fn.Type()
	byteSlice := reflect.TypeOf([]byte(nil))
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if ft.NumIn() != 2 || ft.In(0) != byteSlice || ft.In(1).Kind() != reflect.Struct ||
		ft.NumOut() != 3 || ft.Out(0) != byteSlice || ft.Out(1).Kind() != reflect.Struct || ft.Out(2) != errType {
		t.Fatalf("BLOCKED: config.ConvertConfigJSON is bound with type %s, want func([]byte, config.SkillInventory) ([]byte, config.ConfigConversion, error) — required by C-19 step B (test table row 69)", ft)
	}
	return func(raw []byte, inv Inventory) (ConfigResult, error) {
		t.Helper()
		in := reflect.New(ft.In(1)).Elem()
		setSpecField(t, in, "Installed", inv.Installed)
		setSpecField(t, in, "ProjectByWorkspace", inv.ProjectByWorkspace)
		setSpecField(t, in, "Complete", inv.Complete)
		setSpecField(t, in, "Incomplete", inv.Incomplete)
		results := fn.Call([]reflect.Value{reflect.ValueOf(raw), in})
		var out ConfigResult
		out.Out, _ = results[0].Interface().([]byte)
		conv := results[1]
		out.Changed = specField[bool](t, conv, "Changed")
		out.Deferred = specField[bool](t, conv, "Deferred")
		out.TrustFrom = specField[string](t, conv, "TrustFrom")
		out.TrustTo = specField[string](t, conv, "TrustTo")
		out.KeptKeys = specField[[]string](t, conv, "KeptKeys")
		var err error
		if !results[2].IsNil() {
			err, _ = results[2].Interface().(error)
		}
		return out, err
	}
}

// setSpecField sets the named field of a spec struct, failing with the name
// and type the spec gives when the field is missing or has another type.
func setSpecField(t testing.TB, target reflect.Value, name string, value any) {
	t.Helper()
	field := target.FieldByName(name)
	if !field.IsValid() || !field.CanSet() {
		t.Fatalf("spec mismatch: %s has no settable field %s — C-19 step B names it (test table row 69)", target.Type(), name)
	}
	given := reflect.ValueOf(value)
	if !given.IsValid() || !given.Type().AssignableTo(field.Type()) {
		t.Fatalf("spec mismatch: %s.%s has type %s, the spec gives %T (C-19 step B, test table row 69)", target.Type(), name, field.Type(), value)
	}
	field.Set(given)
}

// specField reads the named field of a spec struct as type T.
func specField[T any](t testing.TB, source reflect.Value, name string) T {
	t.Helper()
	field := source.FieldByName(name)
	var zero T
	if !field.IsValid() {
		t.Fatalf("spec mismatch: %s has no field %s — C-19 step B names it (test table row 69)", source.Type(), name)
	}
	value, ok := field.Interface().(T)
	if !ok {
		t.Fatalf("spec mismatch: %s.%s has type %s, the spec gives %T (C-19 step B, test table row 69)", source.Type(), name, field.Type(), zero)
	}
	return value
}

// ConvertAgentRecordJSON returns the bound pure agent-record entry or fails
// BLOCKED. Its signature uses only built-in types, so it is asserted directly.
func ConvertAgentRecordJSON(t testing.TB) func(raw []byte, projectSkills []string, inventoryComplete bool) ([]byte, bool, error) {
	t.Helper()
	nativebinding.Require(t, "pkg/config", ConvertAgentRecordJSONOf,
		"C-19 step A: the pure entry config.ConvertAgentRecordJSON(raw, projectSkills, inventoryComplete) (out, changed, err) (test table row 69)")
	fn, ok := ConvertAgentRecordJSONOf.(func([]byte, []string, bool) ([]byte, bool, error))
	if !ok {
		t.Fatalf("BLOCKED: config.ConvertAgentRecordJSON is bound with type %T, want func([]byte, []string, bool) ([]byte, bool, error) — required by C-19 step A (test table row 69)", ConvertAgentRecordJSONOf)
	}
	return fn
}

// RecordWrites installs the write seam for one test of this process and
// returns a function that lists every atomic write seen so far, in order, with
// paths relative to home in slash form. Every write is allowed to go through.
// It fails BLOCKED while the seam is not wired.
func RecordWrites(t testing.TB, home string) func() []WriteRecord {
	t.Helper()
	set := SetWriteFault(t)
	var mu sync.Mutex
	var writes []WriteRecord
	restore := set(func(path string, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		rel, err := filepath.Rel(home, path)
		if err != nil {
			rel = path
		}
		writes = append(writes, WriteRecord{
			N:       len(writes) + 1,
			Path:    filepath.ToSlash(rel),
			Len:     len(data),
			Payload: append([]byte(nil), data...),
		})
		return nil
	})
	t.Cleanup(restore)
	return func() []WriteRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]WriteRecord(nil), writes...)
	}
}
