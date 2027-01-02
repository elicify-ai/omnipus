// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// library_rename_response_fields_test.go — writeLibraryKnowledgeRename copies
// the fields of a Library entry into the rename answer by hand. Every JSON
// field the entry carries must exist on the answer, or a new entry field is
// silently dropped when a Library rename responds. The field names come from
// the generated types by reflection, never from a copied list.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// TestLibraryRenameResponseCoversEveryLibraryEntryJSONField fails as soon as
// LibraryEntry gets a JSON field that LibraryRenameResponse does not have.
func TestLibraryRenameResponseCoversEveryLibraryEntryJSONField(t *testing.T) {
	entryFields := libraryRenameWireFields(reflect.TypeOf(gen.LibraryEntry{}))
	answerFields := libraryRenameWireFields(reflect.TypeOf(gen.LibraryRenameResponse{}))
	if len(entryFields) == 0 || len(answerFields) == 0 {
		t.Fatalf("reflection found no JSON fields (entry=%d, answer=%d); the check cannot see a missing field",
			len(entryFields), len(answerFields))
	}

	names := make([]string, 0, len(entryFields))
	for name := range entryFields {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := answerFields[name]; !ok {
			t.Errorf("LibraryEntry field %s (json %q) has no JSON field on LibraryRenameResponse; "+
				"writeLibraryKnowledgeRename would drop it from the rename answer",
				entryFields[name], name)
		}
	}
}

// libraryRenameWireFields maps each JSON field name of a struct type to its Go field
// path. Anonymous struct fields are descended into as encoding/json promotes
// them; fields without a json tag or tagged "-" are not on the wire.
func libraryRenameWireFields(typ reflect.Type) map[string]string {
	out := map[string]string{}
	var walk func(reflect.Type, string)
	walk = func(tp reflect.Type, prefix string) {
		for tp.Kind() == reflect.Pointer {
			tp = tp.Elem()
		}
		if tp.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < tp.NumField(); i++ {
			f := tp.Field(i)
			if !f.IsExported() {
				continue
			}
			path := f.Name
			if prefix != "" {
				path = prefix + "." + f.Name
			}
			if f.Anonymous {
				ft := f.Type
				for ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft, path)
					continue
				}
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			out[name] = path
		}
	}
	walk(typ, "")
	return out
}

// TestWriteLibraryKnowledgeRenameCopiesEveryEntryField fills every field of a
// Library entry, writes the rename answer and compares each field by its JSON
// name, so a field that the answer type has but the copy forgets is seen too.
func TestWriteLibraryKnowledgeRenameCopiesEveryEntryField(t *testing.T) {
	var entry gen.LibraryEntry
	setEveryField(t, reflect.ValueOf(&entry).Elem(), "LibraryEntry")
	notes := []string{"notes/check.md"}

	rec := httptest.NewRecorder()
	writeLibraryKnowledgeRename(rec, entry, notes)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	var want, got map[string]any
	require.NoError(t, json.Unmarshal(raw, &want))
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, want, len(libraryRenameWireFields(reflect.TypeOf(entry))),
		"every field of the entry must be filled, or an unfilled one is not compared")

	for name, value := range want {
		assert.Equal(t, value, got[name], "field %q of the entry in the rename answer", name)
	}
	assert.Equal(t, []any{"notes/check.md"}, got["notes_with_uncertain_links"])
}

// setEveryField gives v, and everything inside it, a value that is not the
// zero value. A kind it does not know fails the test instead of staying empty.
func setEveryField(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	if v.Type() == reflect.TypeOf(time.Time{}) {
		v.Set(reflect.ValueOf(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString("value of " + path)
	case reflect.Int, reflect.Int32, reflect.Int64:
		v.SetInt(4711)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		setEveryField(t, v.Elem(), path)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			require.True(t, v.Type().Field(i).IsExported(), "%s has a field this test cannot fill", path)
			setEveryField(t, v.Field(i), path+"."+v.Type().Field(i).Name)
		}
	default:
		t.Fatalf("%s: this test cannot fill a %s", path, v.Kind())
	}
}
