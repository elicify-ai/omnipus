// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledge_test

// property_byte_order_mark_test.go — changing, setting and removing a header
// property of a note that starts with the invisible UTF-8 byte order mark
// (order of the Chief Architect, 2 Jan 2027 13:56Z). Afterwards there is
// exactly one header, the mark is still the first three bytes, and search
// through the real properties index still finds the older properties. The
// same operation on a note without the mark gives what it gave before, and
// the marked note gives exactly that with the mark in front.
//
// The tests call the exported note edits and index their output the way the
// sync feeds the index (records.ParseRecord + propindex.BuildNoteRows).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

const byteOrderMark = "\xEF\xBB\xBF"

type noWordSearch struct{}

func (noWordSearch) Search(context.Context, string, int) ([]knowledgefind.TextHit, error) {
	return nil, nil
}

func (noWordSearch) NearestTerms(context.Context, string, int) ([]generated.VaultTermCount, error) {
	return nil, nil
}

func (noWordSearch) SourceHash(context.Context, string) (string, bool, error) { return "", false, nil }

func (noWordSearch) Populated(context.Context) (bool, error) { return true, nil }

// foundBySearch indexes the note and asks the properties search for records
// of type "log" whose property has the value.
func foundBySearch(t *testing.T, src []byte, property, value string) bool {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(records.SchemaDir(root), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(records.SchemaDir(root), "log.yaml"), []byte(
		"schema_version: 1\ntype: log\nlabel: Log\nproperties:\n  status: { type: text }\n"+
			"  owner: { type: text }\n  labels: { type: text, many: true }\n"), 0o600))
	set, report, err := records.LoadSchemas(root)
	require.NoError(t, err)
	require.True(t, report.OK(), "schema rejected: %v", report.Rejections)

	ctx := context.Background()
	store, err := propindex.Open(ctx, filepath.Join(root, "properties.db"), propindex.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })
	rec := records.ParseRecord("note.md", src)
	schema, _ := set.Get(rec.TypeName())
	require.NoError(t, store.UpsertNote(ctx,
		propindex.BuildNoteRows(rec, schema, src, propindex.SourceHash(src))))

	typ, op := "log", generated.VaultFilterNodeOpEqual
	resp, err := knowledgefind.Find(ctx,
		knowledgefind.Deps{Schemas: set, Store: store, Text: noWordSearch{}},
		generated.VaultFindRequest{Type: &typ, Filter: &generated.VaultFilterNode{
			Property: &property, Op: &op, Value: &value,
		}})
	require.NoError(t, err)
	require.False(t, resp.Refused, "search refused: %v", resp.Problems)
	return len(resp.Rows) == 1
}

// applyBoth runs the edits on the note without and with the mark. It checks
// what holds for every case and returns both results.
func applyBoth(t *testing.T, src string, edits ...knowledge.NoteEdit) (plain, marked string) {
	t.Helper()
	run := func(in string) string {
		out := []byte(in)
		for _, edit := range edits {
			next, err := edit(out)
			require.NoError(t, err)
			out = next
		}
		return string(out)
	}
	return run(src), run(byteOrderMark + src)
}

func assertMarkedLikePlain(t *testing.T, plain, marked string) {
	t.Helper()
	assert.Equal(t, byteOrderMark+plain, marked, "the marked note is the plain one with the mark in front")
	assert.Equal(t, 1, strings.Count(marked, byteOrderMark), "one mark, at the start")
	fences := 0
	for _, line := range strings.Split(strings.TrimPrefix(marked, byteOrderMark), "\n") {
		if strings.TrimRight(line, "\r") == "---" {
			fences++
		}
	}
	assert.Equal(t, 2, fences, "exactly one header: %q", marked)
}

const withHeader = "---\ntype: log\nstatus: open\nowner: Ada\n---\n\nBody line.\n"

func TestChangePropertyOnANoteWithAByteOrderMark(t *testing.T) {
	plain, marked := applyBoth(t, withHeader, knowledge.SetProperty("status", "done"))
	assert.Equal(t, "---\ntype: log\nstatus: done\nowner: Ada\n---\n\nBody line.\n", plain)
	assertMarkedLikePlain(t, plain, marked)
	assert.True(t, foundBySearch(t, []byte(marked), "owner", "Ada"), "older property found")
	assert.True(t, foundBySearch(t, []byte(marked), "status", "done"), "new value found")
	assert.False(t, foundBySearch(t, []byte(marked), "status", "open"), "old value gone")
}

func TestSetPropertyOnANoteWithAByteOrderMarkAndNoHeader(t *testing.T) {
	const body = "Body line.\n\n- item\t\nlast line without a line ending"
	plain, marked := applyBoth(t, body,
		knowledge.SetProperty("type", "log"), knowledge.SetProperty("status", "done"))
	assert.Equal(t, "---\ntype: log\nstatus: done\n---\n\n"+body, plain)
	assertMarkedLikePlain(t, plain, marked)
	assert.True(t, foundBySearch(t, []byte(marked), "status", "done"))
}

func TestSetListPropertyOnANoteWithAByteOrderMark(t *testing.T) {
	list := knowledge.SetPropertyList("labels", []string{"green", "teal"})
	labels := func(t *testing.T, note string) []string {
		t.Helper()
		fm, err := records.ParseFrontmatter([]byte(note))
		require.NoError(t, err)
		node, ok := fm.Get("labels")
		require.True(t, ok, "no labels in %q", note)
		out := make([]string, 0, len(node.Items))
		for _, item := range node.Items {
			out = append(out, item.Text)
		}
		return out
	}
	t.Run("into an existing header", func(t *testing.T) {
		plain, marked := applyBoth(t, withHeader, list)
		assert.True(t, strings.HasPrefix(plain, "---\ntype: log\nstatus: open\nowner: Ada\nlabels:\n"), "%q", plain)
		assert.True(t, strings.HasSuffix(plain, "---\n\nBody line.\n"), "%q", plain)
		assertMarkedLikePlain(t, plain, marked)
		assert.Equal(t, []string{"green", "teal"}, labels(t, marked))
		assert.True(t, foundBySearch(t, []byte(marked), "owner", "Ada"), "older property found")
	})
	t.Run("replacing a list", func(t *testing.T) {
		src := "---\ntype: log\nlabels:\n  - red\nowner: Ada\n---\n\nBody line.\n"
		plain, marked := applyBoth(t, src, list)
		assertMarkedLikePlain(t, plain, marked)
		assert.Equal(t, []string{"green", "teal"}, labels(t, marked))
		assert.True(t, foundBySearch(t, []byte(marked), "owner", "Ada"), "older property found")
	})
	t.Run("without a header", func(t *testing.T) {
		plain, marked := applyBoth(t, "Body line.\n", list)
		assert.True(t, strings.HasSuffix(plain, "---\n\nBody line.\n"), "%q", plain)
		assertMarkedLikePlain(t, plain, marked)
		assert.Equal(t, []string{"green", "teal"}, labels(t, marked))
	})
}

// TestSetPropertyOnANoteThatHoldsOnlyAByteOrderMark: the result is the mark
// and one header, with no blank line behind it.
func TestSetPropertyOnANoteThatHoldsOnlyAByteOrderMark(t *testing.T) {
	cases := []struct {
		name string
		edit knowledge.NoteEdit
		want string
	}{
		{"single value", knowledge.SetProperty("status", "open"), "---\nstatus: open\n---\n"},
		{
			"list", knowledge.SetPropertyList("labels", []string{"green", "teal"}),
			"---\nlabels:\n  - green\n  - teal\n---\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.edit([]byte(byteOrderMark))
			require.NoError(t, err)
			assert.Equal(t, byteOrderMark+tc.want, string(got))
		})
	}
}

func TestRemovePropertyFromANoteWithAByteOrderMark(t *testing.T) {
	plain, marked := applyBoth(t, withHeader, knowledge.RemoveProperty("status"))
	assert.Equal(t, "---\ntype: log\nowner: Ada\n---\n\nBody line.\n", plain)
	assertMarkedLikePlain(t, plain, marked)
	assert.True(t, foundBySearch(t, []byte(marked), "owner", "Ada"), "the others stay")
	assert.False(t, foundBySearch(t, []byte(marked), "status", "open"), "removed")
}

// TestChangePropertyOnAMarkedNoteWithAnUnclosedHeaderIsRefused: an opening
// "---" that is never closed is refused after the mark exactly as without it,
// and the file stays as it was.
func TestChangePropertyOnAMarkedNoteWithAnUnclosedHeaderIsRefused(t *testing.T) {
	const src = "---\ntype: log\nstatus: open\n\nBody line.\n"
	edits := map[string]knowledge.NoteEdit{
		"single value": knowledge.SetProperty("status", "done"),
		"list":         knowledge.SetPropertyList("labels", []string{"green", "teal"}),
	}
	editFile := func(t *testing.T, content string, edit knowledge.NoteEdit) (after string, err error) {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "note.md")
		require.NoError(t, os.Mkdir(filepath.Join(dir, ".omnipus-vault"), 0o700)) // makes the folder a knowledge base
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		c, cerr := knowledge.OpenCollection(dir)
		require.NoError(t, cerr)
		_, err = knowledge.EditNote(knowledge.OSLinkFS(), c, knowledge.EditNoteRequest{
			RelPath:       "note.md",
			Edits:         []knowledge.NoteEdit{edit},
			ExpectVersion: knowledge.NoteContentVersion([]byte(content)),
		})
		got, rerr := os.ReadFile(path)
		require.NoError(t, rerr)
		return string(got), err
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			_, plainErr := editFile(t, src, edit)
			require.ErrorIs(t, plainErr, knowledge.ErrFrontmatterUnterminated, "without the mark")

			after, err := editFile(t, byteOrderMark+src, edit)
			require.ErrorIs(t, err, knowledge.ErrFrontmatterUnterminated, "note afterwards: %q", after)
			assert.Equal(t, plainErr.Error(), err.Error())
			assert.Equal(t, byteOrderMark+src, after)
		})
	}
}
