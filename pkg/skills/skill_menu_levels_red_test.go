// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skills

// Skills & Tools redesign (#1963, epic #1519 page F), order 11, spec row 11
// (TestSkillsSummary_Levels): the per-turn skill menu follows the skill's
// stored level and its outcome for the agent (E2 of C-11: a skill is listed at
// its level only when its outcome is not deny).
//
// Oracle: the level table of C-1 and scenario S-43. For a skill the table says
// "Listed in the skill menu with name and description (today's behaviour)" at
// name_and_description, "Listed in the skill menu by name alone" at name_only,
// and not listed at hidden. Under the table: "An effective Deny for an agent
// overrides every level for that agent: the item is not listed, not found and
// not callable". S-43 gives the same three rows for one skill: listed with its
// description, listed without its description, not listed.
//
// History: both tests were written RED, against a menu builder that took only
// an allow predicate, with a test-local seam that stayed nil, so they failed
// loudly as BLOCKED (run U105, before this reconciliation: exit 1, two FAIL
// lines, both BLOCKED; log ta/u-test-U105-menu-asis.log). The backend then added
// SkillMenuEntry (the one function that renders a menu line at a level) and
// BuildSkillsMenu (the real builder, which asks the level authority through a
// function). This reconciliation binds the tests to those two named
// production functions; the seam is gone. No expected value changed: every
// one is the spec's. The earlier header of this file quoted the C-1 table cells
// in lower case, not word for word; this header quotes word for word. C-15 holds
// a second source for the Deny row: "For skills, a Deny removes the skill from
// the menu, from search and from the loadable folders (C-11) from the next
// turn."
//
// Not covered here, on purpose: the rebuild half of S-43 (the menu-freeze
// generation key gains a hash of the agent's skill outcomes and levels) is
// session-cache machinery in pkg/agent, observed in the real loop by
// TestVisibilityTransitions row 6. Whether a Full skill whose instructions are
// injected is also listed in the menu is not stated by the table, so no row
// asserts it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/nativebinding"
	"github.com/stretchr/testify/require"
)

// TestSkillsSummary_Levels drives the one function that renders a menu line,
// per level (S-43, C-1) and with the Deny override (C-1, C-11 E2).
// Traces to: BDD S-43; spec C-1 (skill column), C-11 E2.
func TestSkillsSummary_Levels(t *testing.T) {
	nativebinding.Require(t, "pkg/skills", SkillMenuEntry,
		"C-1/C-11/S-43: the menu line renderer is the named production function SkillMenuEntry")
	skill := SkillInfo{
		ID:          "deep-research",
		Name:        "deep-research",
		Description: "Multi-step web research with cited sources.",
		Source:      "builtin",
	}

	t.Run("S-43 name_and_description lists name and description", func(t *testing.T) {
		got := SkillMenuEntry(skill, "name_and_description", false)
		require.Contains(t, got, skill.ID, "the entry carries the name (C-1)")
		require.Contains(t, got, skill.Description, "the entry carries the description (C-1)")
	})

	t.Run("S-43 name_only lists the name alone", func(t *testing.T) {
		got := SkillMenuEntry(skill, "name_only", false)
		require.Contains(t, got, skill.ID, "the entry carries the name (C-1)")
		require.NotContains(t, got, skill.Description, "name_only carries no description (C-1, S-43)")
		require.NotContains(t, got, "<description", "name_only carries no description element either (C-1, S-43)")
	})

	t.Run("S-43 hidden is not listed", func(t *testing.T) {
		require.Empty(t, SkillMenuEntry(skill, "hidden", false), "a hidden skill is not listed (C-1)")
	})

	t.Run("C-1 an effective Deny overrides every level", func(t *testing.T) {
		for _, level := range []string{"full", "name_and_description", "name_only", "hidden"} {
			require.Empty(t, SkillMenuEntry(skill, level, true), "a denied skill is not listed, at level %s", level)
		}
	})
}

// menuSkill is one skill of the menu fixtures: where it lives, what it says
// about itself, the stored level and outcome the menu is asked to follow, and
// what the spec says the menu then shows. The shown/not shown columns are
// written out by hand from the C-1 table, never computed from the level, so the
// rows cannot mirror the implementation.
type menuSkill struct {
	slug        string
	description string
	project     bool
	level       string
	denied      bool
	listed      bool
	withDesc    bool
}

// menuSkillsFirstBuild is the fixture's first build: every level of the table,
// a Deny over a level that would list the skill, and the same two outcomes for
// project-shelf skills.
func menuSkillsFirstBuild() []menuSkill {
	return []menuSkill{
		{slug: "alpha-both", description: "Compares two documents line by line.", level: "name_and_description", listed: true, withDesc: true},
		{slug: "bravo-name", description: "Summarises a long thread into five points.", level: "name_only", listed: true},
		{slug: "charlie-hidden", description: "Draws a chart from a table of numbers.", level: "hidden"},
		{slug: "delta-denied", description: "Translates a page into another language.", level: "name_and_description", denied: true},
		{slug: "foxtrot-project", description: "Lists the open items of a project board.", project: true, level: "name_only", listed: true},
		{slug: "golf-project-denied", description: "Archives the finished items of a project board.", project: true, level: "name_and_description", denied: true},
	}
}

// menuSkillsSecondBuild is the same skills after their levels and outcomes
// changed: one gains its description, one becomes listed by name, one Deny is
// lifted, one project skill becomes hidden, two are unchanged.
func menuSkillsSecondBuild() []menuSkill {
	return []menuSkill{
		{slug: "alpha-both", description: "Compares two documents line by line.", level: "name_and_description", listed: true, withDesc: true},
		{slug: "bravo-name", description: "Summarises a long thread into five points.", level: "name_and_description", listed: true, withDesc: true},
		{slug: "charlie-hidden", description: "Draws a chart from a table of numbers.", level: "name_only", listed: true},
		{slug: "delta-denied", description: "Translates a page into another language.", level: "name_and_description", listed: true, withDesc: true},
		{slug: "foxtrot-project", description: "Lists the open items of a project board.", project: true, level: "hidden"},
		{slug: "golf-project-denied", description: "Archives the finished items of a project board.", project: true, level: "name_and_description", denied: true},
	}
}

// menuSkillsUnset is the same skills with no stored level or outcome: today's
// menu lists every eligible skill with name and description (C-1).
func menuSkillsUnset() []menuSkill {
	rows := menuSkillsFirstBuild()
	for i := range rows {
		rows[i].level, rows[i].denied = "name_and_description", false
		rows[i].listed, rows[i].withDesc = true, true
	}
	return rows
}

// newMenuSkillsLoader writes the fixture to disk: the non-project skills as
// built-in skills, the project ones under a mount's recognised skills folder.
func newMenuSkillsLoader(t *testing.T, rows []menuSkill) (*SkillsLoader, ProjectShelf) {
	t.Helper()
	tmp := t.TempDir()
	builtin := filepath.Join(tmp, "builtin")
	mountRoot := t.TempDir()
	for _, r := range rows {
		if !r.project {
			createSkillDir(t, builtin, r.slug, r.slug, r.description)
			continue
		}
		dir := filepath.Join(mountRoot, ".claude", "skills", r.slug)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		content := "---\nname: " + r.slug + "\ndescription: " + r.description + "\n---\n\n# " + r.slug
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644))
	}
	shelf, collisions := MergeProjectSkills([]ProjectMount{{Name: "mount-a", Root: mountRoot}})
	require.Empty(t, collisions, "premise: the two project skills do not collide")
	return NewSkillsLoader(tmp, "", builtin), shelf
}

// menuSkillInfos returns the real SkillInfo of every fixture skill, as the
// loader and the shelf report it.
func menuSkillInfos(t *testing.T, sl *SkillsLoader, shelf ProjectShelf, rows []menuSkill) map[string]SkillInfo {
	t.Helper()
	infos := map[string]SkillInfo{}
	for _, s := range sl.ListSkills() {
		infos[s.ID] = s
	}
	for _, ps := range shelf {
		infos[ps.ID] = ps.SkillInfo
	}
	for _, r := range rows {
		require.Contains(t, infos, r.slug, "premise: the loader or the shelf found %s", r.slug)
	}
	return infos
}

// menuAuthority stands in for the visibility authority the real menu asks: it
// answers each skill's stored level and outcome, and records which skills the
// builder said were project skills.
type menuAuthority struct {
	rows  map[string]menuSkill
	asked map[string]bool
}

func newMenuAuthority(rows []menuSkill) *menuAuthority {
	a := &menuAuthority{rows: map[string]menuSkill{}, asked: map[string]bool{}}
	for _, r := range rows {
		a.rows[r.slug] = r
	}
	return a
}

func (a *menuAuthority) levelOf(s SkillInfo, project bool) (string, bool) {
	a.asked[s.ID] = project
	r := a.rows[s.ID]
	return r.level, r.denied
}

// requireMenuFollows reads a built menu against the rows' expectations: a
// skill the spec says is not listed is absent with its description, a listed
// skill is present with or without its description as the level says, the menu
// holds exactly the listed skills' lines, and each of those lines is what
// SkillMenuEntry renders for that skill, so a line some other function drew
// turns it red.
func requireMenuFollows(t *testing.T, menu string, rows []menuSkill, infos map[string]SkillInfo) {
	t.Helper()
	listed := 0
	for _, r := range rows {
		name := "<name>" + r.slug + "</name>"
		if !r.listed {
			require.NotContains(t, menu, name, "%s is not listed (C-1 hidden, Deny override)", r.slug)
			require.NotContains(t, menu, r.description, "%s is not listed, so its description is not either", r.slug)
			continue
		}
		listed++
		require.Contains(t, menu, name, "%s is listed", r.slug)
		if r.withDesc {
			require.Contains(t, menu, r.description, "%s is listed with its description", r.slug)
		} else {
			require.NotContains(t, menu, r.description, "%s is listed by name alone", r.slug)
		}
		require.Contains(t, menu, SkillMenuEntry(infos[r.slug], r.level, false),
			"%s: the builder renders its line through SkillMenuEntry", r.slug)
	}
	require.Equal(t, listed, strings.Count(menu, "<skill>"), "the menu holds the listed skills' lines and no other")
}

// TestSkillsSummary_Levels_RealMenuBuilderReadsTheLineAuthority is the
// native-path binding obligation for the line function (CHECK round 4,
// false-green table row 17). TestSkillsSummary_Levels reads one function; it
// cannot tell whether the real menu builder renders every line through it or
// omits a skill whose outcome is deny, so a line function only that test calls
// would pass it. Here the real builder, BuildSkillsMenu on a real loader and a
// real project shelf, is asked per level (C-1, S-43), with the Deny override
// (C-11 E2), after a change of level or outcome, and with no authority at all.
// CHECK mutates SkillMenuEntry and the builder's use of it and requires a row
// here to fail. Traces to: C-1, C-11 E2, S-43; FR-070 for the part the builder
// owns (it keeps no copy of a level between builds).
func TestSkillsSummary_Levels_RealMenuBuilderReadsTheLineAuthority(t *testing.T) {
	nativebinding.Require(t, "pkg/skills", (*SkillsLoader).BuildSkillsMenu,
		"C-1/C-11/S-43: the real menu builder is the named production method BuildSkillsMenu")
	first := menuSkillsFirstBuild()
	sl, shelf := newMenuSkillsLoader(t, first)
	infos := menuSkillInfos(t, sl, shelf, first)

	t.Run("each skill is listed at its stored level or not at all", func(t *testing.T) {
		authority := newMenuAuthority(first)
		menu := sl.BuildSkillsMenu(nil, shelf, authority.levelOf)
		requireMenuFollows(t, menu, first, infos)

		wantProject := map[string]bool{}
		for _, r := range first {
			wantProject[r.slug] = r.project
		}
		require.Equal(t, wantProject, authority.asked,
			"the builder asks the authority about every candidate and tells it which are project skills")
	})

	t.Run("the next build follows a changed level or outcome", func(t *testing.T) {
		second := menuSkillsSecondBuild()
		menu := sl.BuildSkillsMenu(nil, shelf, newMenuAuthority(second).levelOf)
		requireMenuFollows(t, menu, second, infos)
	})

	t.Run("with no authority every eligible skill is listed with name and description", func(t *testing.T) {
		menu := sl.BuildSkillsSummaryFuncWithProject(nil, shelf)
		requireMenuFollows(t, menu, menuSkillsUnset(), infos)
	})
}
