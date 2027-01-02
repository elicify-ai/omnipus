// Omnipus — reading links and tags out of note text: inline-code masking
// around blank lines, escaped wikilink markers, and wikilinks whose display
// bar is escaped for a table cell.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package propindex

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
)

type linkShape struct {
	Elem    int
	Target  string
	Heading string
	Display string
	Embed   bool
}

func shapesOf(links []LinkRow) []linkShape {
	out := make([]linkShape, 0, len(links))
	for _, l := range links {
		out = append(out, linkShape{
			Elem:    l.Elem,
			Target:  l.Target,
			Heading: l.Heading,
			Display: l.Display,
			Embed:   l.Embed,
		})
	}
	return out
}

func assertLinkShapes(t *testing.T, label string, got []LinkRow, want []linkShape) {
	t.Helper()
	g := shapesOf(got)
	if len(g) != len(want) {
		t.Fatalf("%s: got %d links %+v, want exactly %d %+v", label, len(g), g, len(want), want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Fatalf("%s: link %d = %+v, want %+v (all got %+v)", label, i, g[i], want[i], g)
		}
	}
}

func assertTagsExact(t *testing.T, label string, src string, want []TagRow) {
	t.Helper()
	rec := records.ParseRecord("note.md", []byte(src))
	got := ExtractTags(rec, []byte(src))
	if len(got) != len(want) {
		t.Fatalf("%s: got %d tags %+v, want exactly %d %+v", label, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: tag %d = %+v, want %+v (all got %+v)", label, i, got[i], want[i], got)
		}
	}
}

// TestInlineCodeEndsAtBlankLineSoLinkAndTagAreFound: a lone backtick starts an
// inline code span, but that span ends at the first blank line at the latest.
// A blank line holds nothing but spaces, tabs or a carriage return.
func TestInlineCodeEndsAtBlankLineSoLinkAndTagAreFound(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "LF blank line",
			src:  "`stray\n\n[[Lantern]] #green\n` tail\n",
		},
		{
			name: "blank line of spaces and tabs",
			src:  "`stray\n \t \n[[Lantern]] #green\n` tail\n",
		},
		{
			name: "CRLF blank line",
			src:  "`stray\r\n\r\n[[Lantern]] #green\r\n` tail\r\n",
		},
		{
			name: "CRLF blank line of spaces, tabs and carriage return",
			src:  "`stray\r\n \t \r\n[[Lantern]] #green\r\n` tail\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("link", func(t *testing.T) {
				links := ExtractLinks([]byte(tc.src))
				assertLinkShapes(t, tc.name, links, []linkShape{
					{Elem: 0, Target: "Lantern", Heading: "", Display: "", Embed: false},
				})
			})
			t.Run("tag", func(t *testing.T) {
				assertTagsExact(t, tc.name, tc.src, []TagRow{
					{Elem: 0, Tag: "green"},
				})
			})
		})
	}
}

// TestInlineCodeAcrossTwoLinesWithoutBlankLineStillHides: a real inline code
// span over two lines with no blank line between still hides the link and the
// tag it contains.
func TestInlineCodeAcrossTwoLinesWithoutBlankLineStillHides(t *testing.T) {
	src := "`code line\n[[Hidden]] #hidden`\n\n[[Visible]] #visible\n"
	links := ExtractLinks([]byte(src))
	assertLinkShapes(t, "two-line inline code", links, []linkShape{
		{Elem: 0, Target: "Visible", Heading: "", Display: "", Embed: false},
	})
	assertTagsExact(t, "two-line inline code", src, []TagRow{
		{Elem: 0, Tag: "visible"},
	})
}

// TestFencedCodeBlocksWithBlankLinesStayHidden: fenced code blocks, with
// backticks or tildes, keep everything inside them hidden even across blank
// lines.
func TestFencedCodeBlocksWithBlankLinesStayHidden(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "backtick fence",
			src:  "```\n[[Hidden A]] #hiddenA\n\n[[Hidden B]] #hiddenB\n```\n\n[[Visible]] #visible\n",
		},
		{
			name: "tilde fence",
			src:  "~~~\n[[Hidden C]] #hiddenC\n\n[[Hidden D]] #hiddenD\n~~~\n\n[[Visible]] #visible\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			links := ExtractLinks([]byte(tc.src))
			assertLinkShapes(t, tc.name, links, []linkShape{
				{Elem: 0, Target: "Visible", Heading: "", Display: "", Embed: false},
			})
			assertTagsExact(t, tc.name, tc.src, []TagRow{
				{Elem: 0, Tag: "visible"},
			})
		})
	}
}

// TestDoubleBacktickDelimiterAndUnclosedRunUnchanged: a run of two backticks
// pairs with a run of two backticks, an inner single backtick does not close
// it, and an unclosed run opens no span at all.
func TestDoubleBacktickDelimiterAndUnclosedRunUnchanged(t *testing.T) {
	t.Run("double backtick span over two lines hides its contents", func(t *testing.T) {
		src := "``code ` inner\n[[Hidden]] #hidden``\n\n[[Visible]] #visible\n"
		links := ExtractLinks([]byte(src))
		assertLinkShapes(t, "double backtick span", links, []linkShape{
			{Elem: 0, Target: "Visible", Heading: "", Display: "", Embed: false},
		})
		assertTagsExact(t, "double backtick span", src, []TagRow{
			{Elem: 0, Tag: "visible"},
		})
	})

	t.Run("unclosed double backtick is not a span", func(t *testing.T) {
		src := "``stray\n[[Visible]] #visible\n"
		links := ExtractLinks([]byte(src))
		assertLinkShapes(t, "unclosed double backtick", links, []linkShape{
			{Elem: 0, Target: "Visible", Heading: "", Display: "", Embed: false},
		})
		assertTagsExact(t, "unclosed double backtick", src, []TagRow{
			{Elem: 0, Tag: "visible"},
		})
	})

	t.Run("unclosed single backtick is not a span", func(t *testing.T) {
		src := "`stray\n[[Visible]] #visible\n"
		links := ExtractLinks([]byte(src))
		assertLinkShapes(t, "unclosed single backtick", links, []linkShape{
			{Elem: 0, Target: "Visible", Heading: "", Display: "", Embed: false},
		})
		assertTagsExact(t, "unclosed single backtick", src, []TagRow{
			{Elem: 0, Tag: "visible"},
		})
	})
}

// TestMaskingPreservesOrderingAndTaskLineNumbers: masking replaces bytes and
// never deletes them, so link and tag positions keep their reading order and a
// checkbox later in the note keeps its source line number.
func TestMaskingPreservesOrderingAndTaskLineNumbers(t *testing.T) {
	src := "[[First]] #one `code\ncontinued` [[Second]] #two\n- [ ] finish\n"
	links := ExtractLinks([]byte(src))
	assertLinkShapes(t, "links around an inline span", links, []linkShape{
		{Elem: 0, Target: "First", Heading: "", Display: "", Embed: false},
		{Elem: 1, Target: "Second", Heading: "", Display: "", Embed: false},
	})
	assertTagsExact(t, "tags around an inline span", src, []TagRow{
		{Elem: 0, Tag: "one"},
		{Elem: 1, Tag: "two"},
	})
	tasks := ExtractTasks([]byte(src))
	if len(tasks) != 1 {
		t.Fatalf("got %d tasks %+v, want exactly 1 task", len(tasks), tasks)
	}
	if tasks[0].Line != 3 || tasks[0].Status != TaskOpen || tasks[0].Text != "finish" {
		t.Fatalf("task = %+v, want line 3, status %q, text %q", tasks[0], TaskOpen, "finish")
	}
}

// TestEscapedWikilinkMarkersAreNotLinks: a backslash before the opening
// brackets switches the link off, also when an embed marker precedes it; an
// escaped backslash before the link leaves it a link.
func TestEscapedWikilinkMarkersAreNotLinks(t *testing.T) {
	src := "off \\[[Off]]\n" +
		"embed off !\\[[Off Embed]]\n" +
		"escaped backslash \\\\[[On]]\n"
	links := ExtractLinks([]byte(src))
	assertLinkShapes(t, "escaped wikilink markers", links, []linkShape{
		{Elem: 0, Target: "On", Heading: "", Display: "", Embed: false},
	})
}

// TestWikilinkTableEscapedPipe gives Target and Display around an escaped bar,
// for a bare name, a folder path and a heading, and keeps the written spelling
// as Raw.
func TestWikilinkTableEscapedPipe(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		target  string
		heading string
		display string
	}{
		{
			name:    "name",
			input:   "[[Lantern\\|shown]]",
			target:  "Lantern",
			heading: "",
			display: "shown",
		},
		{
			name:    "folder path",
			input:   "[[garden/beds/Lantern\\|shown]]",
			target:  "garden/beds/Lantern",
			heading: "",
			display: "shown",
		},
		{
			name:    "name and heading",
			input:   "[[Lantern#Part\\|shown]]",
			target:  "Lantern",
			heading: "Part",
			display: "shown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "| " + tc.input + " |\n"
			links := ExtractLinks([]byte(src))
			assertLinkShapes(t, tc.name, links, []linkShape{
				{Elem: 0, Target: tc.target, Heading: tc.heading, Display: tc.display, Embed: false},
			})
			if links[0].Raw != tc.input {
				t.Errorf("Raw = %q, want %q (the spelling as written)", links[0].Raw, tc.input)
			}
		})
	}
}

// TestNestedHeaderValuesOfDeclaredFieldsStayInvalid: a declared relation or
// person field whose value is a nested group stays invalid as it is today. Its
// nested text is not stored as a value row, and a #tag spelling inside that
// nested text is not picked up as a note tag.
func TestNestedHeaderValuesOfDeclaredFieldsStayInvalid(t *testing.T) {
	const schemaYAML = `
schema_version: 1
type: plant
label: Plant
properties:
  species: { type: text, required: true }
  bed:     { type: relation, to: bed }
  keeper:  { type: person }
`
	schema, rej := records.ParseSchema("plant.yaml", []byte(schemaYAML))
	if rej != nil {
		t.Fatalf("schema does not parse: %s", rej.String())
	}
	src := "---\n" +
		"type: plant\n" +
		"id: PL-0100\n" +
		"species: Monstera\n" +
		"bed:\n" +
		"  - - \"[[Greenhouse]]\"\n" +
		"keeper:\n" +
		"  - - \"[[Rosa]] #nestedtag\"\n" +
		"---\n\n" +
		"plain body with no links and no tags.\n"
	rec := records.ParseRecord("garden/plant-nested.md", []byte(src))
	rows := BuildNoteRows(rec, schema, []byte(src), SourceHash([]byte(src)))

	if len(rows.Relations) != 0 {
		t.Errorf("nested declared relation/person fields produced relation rows %+v, want none", rows.Relations)
	}
	for _, prop := range []string{"bed", "keeper"} {
		var stateRows, valueRows []PropRow
		for _, p := range rows.Props {
			if p.Prop != prop {
				continue
			}
			if p.Elem == StateRowElem {
				stateRows = append(stateRows, p)
			} else {
				valueRows = append(valueRows, p)
			}
		}
		if len(stateRows) != 1 {
			t.Errorf("property %q: got %d state rows %+v, want exactly 1", prop, len(stateRows), stateRows)
		} else if stateRows[0].State != records.StateNonConforming {
			t.Errorf("property %q state = %s, want %s", prop, stateRows[0].State, records.StateNonConforming)
		}
		if len(valueRows) != 0 {
			t.Errorf("property %q stored nested text as value rows %+v, want none", prop, valueRows)
		}
	}
	if tags := ExtractTags(rec, []byte(src)); len(tags) != 0 {
		t.Errorf("got tags %+v, want none (nested header text must not become tags)", tags)
	}
}
