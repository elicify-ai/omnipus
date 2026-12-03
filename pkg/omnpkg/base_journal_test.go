package omnpkg_test

// BASE-T07 — the typed journal (spec-base.md r3 BASE-09, S8, DBASE-3).
// Oracles: S8's exact JournalItem and JournalFile extensions — including the
// r3 I3 fields Identity, WrittenFingerprint, TargetRevision and Added, where
// Fingerprint is ONLY the pre-minted fingerprint of the content the import
// will write — item-only journals valid, a version-2 journal never recovered
// through the legacy single-agent path even with one agent (r3 J4), and
// byte-compat: a B2 journal (Version 0) writes no version key.
//
// r3 J4 keeps the recoverLegacy HELPER optional, so these tests never call a
// Legacy()/recoverLegacy symbol; the legacy-vs-v2 line is asserted through
// the journal shape (Version, agent list) and the recovery behaviour lives
// in the gateway recovery tests (J4).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseV2Journal is a version-2 journal with agents and items (DBASE-3 row 4).
func baseV2Journal() omnpkg.JournalFile {
	return omnpkg.JournalFile{
		State:       omnpkg.JournalStarted,
		Version:     2,
		Mode:        "new",
		StagingID:   "stg-1",
		WorkspaceID: "ws-1",
		AgentIDs:    []string{"new-a"},
		Items: []omnpkg.JournalItem{{
			Ref:         "gizmo:g1",
			Kind:        "gizmo",
			Target:      "g1-imported",
			Action:      "add",
			Identity:    "gen-g1", // r3 I3: the O1 marker
			Fingerprint: "fp-g1",  // r3 I3: pre-minted content fingerprint only
			State:       "planned",
		}},
	}
}

func TestBaseTypedJournalShape(t *testing.T) {
	t.Run("v2_fields_round_trip", func(t *testing.T) {
		dir := t.TempDir()
		j := baseV2Journal()
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		got, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, omnpkg.JournalStarted, got.State)
		require.Equal(t, 2, got.Version, "S8: version 2")
		require.Equal(t, "new", got.Mode, "S8: the mode echo")
		require.Equal(t, []string{"new-a"}, got.IDs())
		require.Len(t, got.Items, 1)
		it := got.Items[0]
		require.Equal(t, "gizmo:g1", it.Ref, "S8: ref is <type>:<source_id>")
		require.Equal(t, "gizmo", it.Kind)
		require.Equal(t, "g1-imported", it.Target, "S8: the final name here")
		require.Equal(t, "add", it.Action, "S8: add | replace | merge")
		require.Equal(t, "gen-g1", it.Identity, "r3 I3: the O1 ownership marker round-trips")
		require.Equal(t, "fp-g1", it.Fingerprint, "r3 I3: the pre-minted content fingerprint")
		require.Equal(t, "planned", it.State, "S8: planned | written | published | undone")
	})

	t.Run("on_disk_json_carries_the_frozen_names", func(t *testing.T) {
		// The journal is persisted JSON the recovery and the owner read: its
		// member names are frozen (S8's json tags, r3 I3 included).
		dir := t.TempDir()
		j := baseV2Journal()
		j.Items[0].Before = "before-img"
		j.Items[0].WrittenFingerprint = "written-fp-g1"
		j.Items[0].TargetRevision = "rev-7"
		j.Items[0].Added = []string{"omnipus/merged/a.txt", "omnipus/merged/b.txt"}
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		raw, err := os.ReadFile(filepath.Join(dir, omnpkg.JournalName))
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(raw, &doc))
		require.Equal(t, float64(2), doc["version"], "S8: the version key is 2")
		require.Equal(t, "new", doc["mode"])
		items, ok := doc["items"].([]any)
		require.True(t, ok, "S8: the items array")
		require.Len(t, items, 1)
		row := mustMap(t, items[0], "items[0]")
		for _, key := range []string{"ref", "kind", "target", "action", "fingerprint", "state"} {
			require.Contains(t, row, key, "S8: the journal item carries %s", key)
		}
		require.Equal(t, "before-img", row["before"], "S8: the before-image file name")
		require.Equal(t, "gen-g1", row["identity"], "r3 I3: the identity member name")
		require.Equal(t, "written-fp-g1", row["written_fingerprint"], "r3 I3: written_fingerprint")
		require.Equal(t, "rev-7", row["target_revision"], "r3 I3: target_revision")
		require.Equal(t, []any{"omnipus/merged/a.txt", "omnipus/merged/b.txt"}, row["added"], "r3 I3: added")
		require.Contains(t, doc, "new_agent_ids", "S8: agents stay in new_agent_ids")
	})

	t.Run("i3_fields_are_omitempty", func(t *testing.T) {
		// r3 I3's json tags are omitempty: an item with none of the new
		// values (an add with no marker and no revision) must not grow the
		// keys — B2 readers keep reading the file.
		dir := t.TempDir()
		j := baseV2Journal()
		j.Items[0].Identity = ""
		j.Items[0].WrittenFingerprint = ""
		j.Items[0].TargetRevision = ""
		j.Items[0].Added = nil
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		raw, err := os.ReadFile(filepath.Join(dir, omnpkg.JournalName))
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(raw, &doc))
		row := mustMap(t, doc["items"].([]any)[0], "items[0]")
		for _, key := range []string{"identity", "written_fingerprint", "target_revision", "added"} {
			require.NotContains(t, row, key, "r3 I3: %s is omitempty", key)
		}
	})

	t.Run("b2_journal_writes_no_version_key", func(t *testing.T) {
		// S8: B2 journals recover as today — a journal without the new fields
		// must not grow a version key (byte-compat with the landed reader).
		dir := t.TempDir()
		j := omnpkg.NewImportJournal(omnpkg.JournalStarted, "stg-2", "ws-2", []string{"a", "b"})
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		raw, err := os.ReadFile(filepath.Join(dir, omnpkg.JournalName))
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(raw, &doc))
		require.NotContains(t, doc, "version", "a B2 journal carries no version key (omitempty)")
		require.NotContains(t, doc, "items", "a B2 journal carries no items key")
		got, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, 0, got.Version, "a B2 journal reads as version 0")
		require.Empty(t, got.Items)
	})

	t.Run("item_states_round_trip", func(t *testing.T) {
		// S8: planned | written | published | undone all round-trip.
		dir := t.TempDir()
		j := baseV2Journal()
		j.Items = append(j.Items,
			omnpkg.JournalItem{Ref: "gizmo:g2", Kind: "gizmo", Target: "g2-imported", Action: "add", State: "written"},
			omnpkg.JournalItem{Ref: "gizmo:g3", Kind: "gizmo", Target: "g3-imported", Action: "add", State: "published"},
			omnpkg.JournalItem{Ref: "gizmo:g4", Kind: "gizmo", Target: "g4-imported", Action: "add", State: "undone"},
		)
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		got, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Len(t, got.Items, 4)
		require.Equal(t, "planned", got.Items[0].State)
		require.Equal(t, "written", got.Items[1].State)
		require.Equal(t, "published", got.Items[2].State)
		require.Equal(t, "undone", got.Items[3].State)
	})
}

func TestBaseJournalLegacyRule(t *testing.T) {
	// r3 J4 keeps the recoverLegacy helper OPTIONAL — these tests assert the
	// journal SHAPES that decide the legacy-vs-version-2 line, never a
	// Legacy() method. The recovery outcomes (an S1a journal rejoins or
	// undoes; a version-2 journal with one agent keeps B2's single-agent
	// outcome) are the gateway recovery tests' subject (J4).

	t.Run("s1a_shape_is_agent_field_without_a_list", func(t *testing.T) {
		// DBASE-3 row 1: the S1a journal (one new_agent_id, no list).
		j := omnpkg.JournalFile{State: omnpkg.JournalStarted, AgentID: "old-a"}
		require.Nil(t, j.IDs(), "the S1a shape has no new_agent_ids list")
		require.Zero(t, j.Version, "the S1a shape has no version")
		require.Empty(t, j.Items, "the S1a shape has no items")
	})

	t.Run("b2_and_v2_journals_list_their_agents", func(t *testing.T) {
		// DBASE-3 rows 2-4: B2 journals (version 0) and version-2 journals
		// both carry the agent list — neither is the S1a shape.
		for _, ids := range [][]string{{"a"}, {"a", "b", "c"}} {
			j := omnpkg.NewImportJournal(omnpkg.JournalStarted, "stg", "ws", ids)
			require.Equal(t, ids, j.IDs(), "a B2 journal lists its agents")
			require.Zero(t, j.Version)
		}
		v2 := baseV2Journal()
		v2.AgentIDs = []string{"only-a"}
		require.Equal(t, []string{"only-a"}, v2.IDs(),
			"r3 J4: a version-2 journal with one agent still carries the list — the S1a shape is new_agent_id alone")
	})

	t.Run("items_only_journal_is_valid", func(t *testing.T) {
		// S8 / DBASE-3 row 4: a version-2 journal with zero agents and at
		// least one item is a valid journal document (today recoverOne
		// refuses "journal names no agent": changed).
		j := omnpkg.JournalFile{State: omnpkg.JournalStarted, Version: 2, Items: []omnpkg.JournalItem{{
			Ref: "gizmo:g1", Kind: "gizmo", Target: "g1-imported", Action: "add", State: "planned",
		}}}
		require.Nil(t, j.IDs(), "no agent names in an items-only journal")
		dir := t.TempDir()
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		got, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err, "an items-only journal is a valid journal document")
		require.Len(t, got.Items, 1)
		require.Nil(t, got.IDs())
	})

	t.Run("agents_and_items_together_round_trip", func(t *testing.T) {
		// DBASE-3 row 4: version 2 with agents and items.
		j := baseV2Journal()
		dir := t.TempDir()
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		got, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, []string{"new-a"}, got.IDs())
		require.Len(t, got.Items, 1)
	})
}

func TestBaseJournalCorruptIsLandedHandling(t *testing.T) {
	// DBASE-3 row 8: a corrupt journal keeps the landed handling — ReadJournal
	// errors instead of silently producing an empty journal.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, omnpkg.JournalName), []byte("{not json"), 0o600))
	_, err := omnpkg.ReadJournal(dir)
	require.Error(t, err, "a corrupt journal is an error, never an empty journal")
}
