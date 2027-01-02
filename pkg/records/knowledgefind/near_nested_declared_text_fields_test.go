// Omnipus — near/hops does not follow links inside nested groups of fields
// defined by the record type, including a declared text field and a declared
// list field. Expected values come from the guide's sentence about fields
// defined by the record type, not from the code's current answers.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// TestNear_NestedDeclaredTextAndListFieldsStayInvalid: a declared text field
// and a declared list field whose value is a nested group remain invalid
// values as they are today. The nested link adds no near edge, is not a
// header link, relation or body link, and its tag spelling is not a note tag.
func TestNear_NestedDeclaredTextAndListFieldsStayInvalid(t *testing.T) {
	const (
		textPath = "Declared Text.md"
		textSrc  = "---\ntype: htext\nid: \"HX-0001\"\nname: Harbour Text\nsummary:\n  note: \"[[Harbour Partner One]] #nestedtag\"\n---\n\nplain body.\n"
		listPath = "Declared List.md"
		listSrc  = "---\ntype: htext\nid: \"HX-0002\"\nname: Harbour List\nlabels:\n  - note: \"[[Harbour Partner One]] #nestedtag\"\n---\n\nplain body.\n"
	)
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "the partner note.\n")
	b.write(textPath, textSrc)
	b.write(listPath, listSrc)
	env := b.finish()

	for _, tc := range []struct {
		name string
		path string
	}{
		{"declared text field", textPath},
		{"declared list field", listPath},
	} {
		t.Run(tc.name+": near does not follow the nested invalid value", func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest(tc.path[:len(tc.path)-len(".md")], 1))
			assertExactRows(t, "near "+tc.path+" hops=1", resp, []string{tc.path})
		})
	}

	t.Run("near the linked note adds no reverse edge", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Harbour Partner One", 1))
		assertExactRows(t, "near Harbour Partner One hops=1", resp, []string{"Harbour Partner One.md"})
	})

	t.Run("no header-link, body-link or relation row from the nested value", func(t *testing.T) {
		for _, path := range []string{textPath, listPath} {
			assertStringSet(t, "HeaderLinks "+path, headerLinkTargets(t, env, path), nil)
			assertStringSet(t, "Links "+path, bodyLinkTargets(t, env, path), nil)
			assertStringSet(t, "Relations "+path, relationTargets(t, env, path), nil)
		}
	})

	t.Run("nested tag spelling is not a note tag", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			src  string
		}{
			{textPath, textSrc},
			{listPath, listSrc},
		} {
			rec := records.ParseRecord(tc.path, []byte(tc.src))
			if tags := propindex.ExtractTags(rec, []byte(tc.src)); len(tags) != 0 {
				t.Errorf("%s: got tags %+v, want none (nested declared field text is not a tag)", tc.path, tags)
			}
		}
	})
}
