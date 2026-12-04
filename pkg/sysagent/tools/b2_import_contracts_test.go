package systools_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	workspacepkg "github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Spec revision 7, DB2-28 / DB2-32 / DB2-34 and B2-S-075, B2-S-138, B2-S-139.
//
// The two entry points below do not exist on the unchanged release, and Go
// cannot call a package function that does not exist without breaking the build
// of every other test in the package, so the calls go through the two ports
// that follow. On the unchanged release both are nil and every production row
// fails loudly with "BLOCKED". Once the functions exist, test-side
// reconciliation (the same author) assigns the ports in an init() of a bind file
// and adapts whatever signatures the implementer chose (test-disputes.md D31).
// The rows are complete: nothing else changes at that point.
//
// Until a bind file exists these rows are dependency RED, not semantic RED. The
// fixture controls (TestB2ImportMembershipFixtures) pass on the unchanged
// release and prove the fixtures agree with the spec's arithmetic; they say
// nothing about production.
const (
	b2Ws = "b2-workspace"
	b2ID = "b2-agent"
)

// b2Live is the pair of live settings (the self-edge exclusion set and the
// delegation depth ceiling) that the production code reads through its
// membership options at the moment it runs. The ownership rule must ignore
// them after prepare: changing them must change nothing about what is owned.
type b2Live struct {
	Excluded map[string]bool
	Ceiling  int
}

// b2LeaveOutcome is the test's view of what LeaveImportedTeamEntry reports
// (DB2-32 (3)): what it removed, what it deliberately left in place, and what it
// failed to remove. The vocabulary is the spec's: Removed and Failed hold
// "team_entry" and "self_row"; LeftInPlace holds "delegation_lines" and
// "delegation_not_edited". The bind file maps the implementer's carrier onto it.
type b2LeaveOutcome struct {
	Removed     []string
	LeftInPlace []string
	Failed      []string
}

// Ports. ImportJoinAndPublish(ws, id, recordedSelfRow, publish) and
// LeaveImportedTeamEntry(ws, id, recordedSelfRow) with the live settings made
// explicit. recorded is the T1 record (nil means "no row"). seam is "" (no
// fault), or one of the two removal fault seams the spec names for test and UAT
// builds: "leave_delegation_save" (the save of the delegation record without the
// self-row fails, after the core_team removal succeeded) or "leave_workspace_write"
// (the write of the workspace record without the core_team entry fails). A bind
// file that cannot inject a seam must fail the test with a "BLOCKED" message.
var (
	b2ImportJoinAndPublish   func(t *testing.T, home, ws, id string, recorded *workspacepkg.DelegationEdge, live b2Live, publish func() error) error
	b2LeaveImportedTeamEntry func(t *testing.T, home, ws, id string, recorded *workspacepkg.DelegationEdge, live b2Live, seam string) b2LeaveOutcome
)

func b2Has(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func b2SeedRow(t *testing.T, id string, excluded map[string]bool, ceiling int) workspacepkg.DelegationEdge {
	t.Helper()
	row, ok := workspacepkg.SelfEdgeSeedRow(id, excluded, ceiling)
	require.True(t, ok, "the fixture agent is not excluded")
	return row
}

func b2Marshal(t *testing.T, edge workspacepkg.DelegationEdge) string {
	t.Helper()
	raw, err := json.Marshal(edge)
	require.NoError(t, err)
	return string(raw)
}

func b2Foreign() workspacepkg.DelegationEdge {
	return workspacepkg.DelegationEdge{FromAgent: "x", ToAgent: "y"}
}

func b2SaveDelegation(t *testing.T, home, ws string, edges []workspacepkg.DelegationEdge) {
	t.Helper()
	unlock := workspacepkg.LockID(ws)
	defer unlock()
	require.NoError(t, workspacepkg.SaveDelegation(home, ws, edges))
}

func b2DelegationPath(t *testing.T, home, ws string) string {
	t.Helper()
	path, err := workspacepkg.DelegationStorePath(home, ws)
	require.NoError(t, err)
	return path
}

// b2DelegationBytes returns the record's raw bytes, or nil when there is no file.
func b2DelegationBytes(t *testing.T, home, ws string) []byte {
	t.Helper()
	raw, err := os.ReadFile(b2DelegationPath(t, home, ws))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	return raw
}

// b2DelegationElements returns each element of the record's "delegation" array as
// compacted JSON, the form the spec compares ("byte-identical (compacted)").
func b2DelegationElements(t *testing.T, home, ws string) []string {
	t.Helper()
	raw := b2DelegationBytes(t, home, ws)
	if raw == nil {
		return nil
	}
	var record struct {
		Delegation []json.RawMessage `json:"delegation"`
	}
	require.NoError(t, json.Unmarshal(raw, &record))
	var out []string
	for _, element := range record.Delegation {
		var compact bytes.Buffer
		require.NoError(t, json.Compact(&compact, element))
		out = append(out, compact.String())
	}
	return out
}

// b2FailSync makes the strict SyncDir of want fail until the returned restore
// runs, and counts how often it was reached so a test can prove the fault was seen.
func b2FailSync(want string, fired *atomic.Int32) (restore func()) {
	return fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if filepath.Clean(dir) != filepath.Clean(want) {
			return nil
		}
		fired.Add(1)
		return errors.New("injected directory sync failure")
	})
}

// b2OwnershipCase is one B2-S-075 variant. recorded is the self-row recorded at
// prepare (T1, ceiling 10); stored is the self-row found in the workspace's
// delegation record when the code runs; live is the settings in force then.
type b2OwnershipCase struct {
	kind      string
	recorded  *workspacepkg.DelegationEdge
	stored    *workspacepkg.DelegationEdge
	live      b2Live
	wantOwned bool
}

func b2OwnershipCases(t *testing.T) []b2OwnershipCase {
	t.Helper()
	at10 := b2SeedRow(t, b2ID, nil, 10) // what prepare records: ceiling 10 (B2-S-075)
	at5 := b2SeedRow(t, b2ID, nil, 5)   // what a ceiling of 5 produces, or a person's edit to depth 5
	excluded := map[string]bool{b2ID: true}
	return []b2OwnershipCase{
		// (a) the ceiling is lowered to 5 only: the untouched depth-10 row is still owned.
		{"historical_ceiling_lowered", &at10, &at10, b2Live{Ceiling: 5}, true},
		// (b) a person edits the row to depth 5 and the ceiling drops to 5: the edited row
		// equals the NEW computed seed but is not what the import recorded, so it is not owned.
		{"edited_row_equals_new_seed", &at10, &at5, b2Live{Ceiling: 5}, false},
		// (c) the agent is added to the exclusions only: the untouched row is still owned.
		{"exclusion_after_prepare", &at10, &at10, b2Live{Excluded: excluded, Ceiling: 10}, true},
		// (d) excluded at prepare (recorded null), then a person draws a self-row: not owned.
		{"null_seed_then_foreign_row", nil, &at5, b2Live{Excluded: excluded, Ceiling: 10}, false},
		// (e) the exclusion is added between prepare and publication: publication adds no row.
		{"exclusion_before_publish", &at10, nil, b2Live{Excluded: excluded, Ceiling: 10}, false},
	}
}

// b2HistoricalOwned is the spec's rule (DB2-28): the stored row is import-owned
// only when it is byte-identical to the row recorded at T1.
func b2HistoricalOwned(t *testing.T, c b2OwnershipCase) bool {
	t.Helper()
	return c.recorded != nil && c.stored != nil && b2Marshal(t, *c.recorded) == b2Marshal(t, *c.stored)
}

// b2RecomputeOwned is the rule the spec forbids: comparing against a seed
// recomputed from the live settings.
func b2RecomputeOwned(t *testing.T, c b2OwnershipCase) bool {
	t.Helper()
	seed, ok := workspacepkg.SelfEdgeSeedRow(b2ID, c.live.Excluded, c.live.Ceiling)
	return ok && c.stored != nil && b2Marshal(t, seed) == b2Marshal(t, *c.stored)
}

// b2OwnershipFixture writes W's workspace record and delegation record for one
// variant: the cleanup variants start with the agent published (on core_team,
// self-row stored); the publication variant starts before the first publication.
func b2OwnershipFixture(t *testing.T, c b2OwnershipCase) string {
	t.Helper()
	home := t.TempDir()
	team := []string{"foreign", b2ID}
	if c.kind == "exclusion_before_publish" {
		team = []string{"foreign"}
	}
	redSeedWorkspace(t, home, b2Ws, workspacepkg.Workspace{ID: b2Ws, CoreTeam: team})
	var edges []workspacepkg.DelegationEdge
	if c.stored != nil {
		edges = append(edges, *c.stored)
	}
	b2SaveDelegation(t, home, b2Ws, append(edges, b2Foreign()))
	return home
}

// Fixture controls: they pass on the unchanged release because they exercise the
// fixtures against the spec's own arithmetic, never production code under test.
// Without them a variant that does not discriminate the historical rule from the
// forbidden recompute rule would make the production rows meaningless.
func TestB2ImportMembershipFixtures(t *testing.T) {
	cases := b2OwnershipCases(t)
	require.Len(t, cases, 5, "B2-S-075 (a) to (e)")
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			if c.recorded != nil {
				require.NoError(t, c.recorded.ValidateShape())
				require.Equal(t, 10, *c.recorded.Depth, "prepare's ceiling is 10 (B2-S-075)")
			}
			if c.stored != nil {
				require.NoError(t, c.stored.ValidateShape())
			}
			switch c.kind {
			case "historical_ceiling_lowered", "exclusion_after_prepare":
				require.True(t, b2HistoricalOwned(t, c), "spec: the untouched depth-10 row is recognised as owned")
				require.False(t, b2RecomputeOwned(t, c), "a recompute from the live settings would wrongly call the untouched row foreign")
			case "edited_row_equals_new_seed":
				require.Equal(t, 5, *c.stored.Depth, "the person's edit is depth 5")
				require.False(t, b2HistoricalOwned(t, c), "spec: the edited row is not what the import recorded")
				require.True(t, b2RecomputeOwned(t, c), "a recompute from the live settings would wrongly call the edited row owned")
			case "null_seed_then_foreign_row":
				require.Nil(t, c.recorded, "the agent was excluded at prepare")
				require.NotNil(t, c.stored, "a person drew a self-row afterwards")
				require.False(t, b2HistoricalOwned(t, c), "with null recorded any self-row present is someone else's")
				// A self-row names the agent on both sides: the one row the removal rule the
				// spec forbids (every edge naming the agent, as the existing leave does) would take.
				require.Equal(t, b2ID, c.stored.FromAgent)
				require.Equal(t, b2ID, c.stored.ToAgent)
			case "exclusion_before_publish":
				_, ok := workspacepkg.SelfEdgeSeedRow(b2ID, c.live.Excluded, c.live.Ceiling)
				require.False(t, ok, "the live settings no longer produce a row at publication")
				require.Nil(t, c.stored, "nothing is stored before the first publication")
			}

			home := b2OwnershipFixture(t, c)
			want := []string{b2Marshal(t, b2Foreign())}
			if c.stored != nil {
				want = []string{b2Marshal(t, *c.stored), b2Marshal(t, b2Foreign())}
			}
			require.Equal(t, want, b2DelegationElements(t, home, b2Ws), "fixture: the stored record holds exactly the intended elements, comparable in compacted form")
			team := redLoadWorkspace(t, home, b2Ws).CoreTeam
			require.True(t, b2Has(team, "foreign"), "a foreign member stays on the team in every variant")
			require.Equal(t, c.kind != "exclusion_before_publish", b2Has(team, b2ID), "the agent is on the team only once published")
		})
	}
}

// B2-S-075 (a) to (e): ownership of the self-row is decided by the row recorded
// at T1, never by a seed recomputed from today's settings; publication adds the
// row only while the live settings still produce it byte for byte.
func TestB2ImportMembershipRequired(t *testing.T) {
	for _, c := range b2OwnershipCases(t) {
		t.Run(c.kind, func(t *testing.T) {
			home := b2OwnershipFixture(t, c)
			if b2ImportJoinAndPublish == nil || b2LeaveImportedTeamEntry == nil {
				t.Fatalf("BLOCKED: ImportJoinAndPublish(ws, id, recordedSelfRow, publish) / LeaveImportedTeamEntry(ws, id, recordedSelfRow) not implemented (or their ports b2ImportJoinAndPublish / b2LeaveImportedTeamEntry are not bound) — required by B2-S-075 DB2-28/32; %s must compare the T1 row, never a recomputed seed", c.kind)
			}
			beforeBytes := b2DelegationBytes(t, home, b2Ws)
			beforeElements := b2DelegationElements(t, home, b2Ws)

			if c.kind == "exclusion_before_publish" {
				published := 0
				err := b2ImportJoinAndPublish(t, home, b2Ws, b2ID, c.recorded, c.live, func() error { published++; return nil })
				require.NoError(t, err, "(e) the import ends done: publication still succeeds")
				require.Equal(t, 1, published, "publish runs once, after the join")
				require.ElementsMatch(t, []string{"foreign", b2ID}, redLoadWorkspace(t, home, b2Ws).CoreTeam, "the join adds the core_team entry")
				require.Equal(t, beforeElements, b2DelegationElements(t, home, b2Ws), "(e) no self-row is added and every other element is unchanged")
			}

			out := b2LeaveImportedTeamEntry(t, home, b2Ws, b2ID, c.recorded, c.live, "")
			require.Empty(t, out.Failed, "nothing owned failed to be removed")
			require.True(t, b2Has(out.Removed, "team_entry"), "the fresh agent's core_team entry is removed in every variant")
			require.Equal(t, []string{"foreign"}, redLoadWorkspace(t, home, b2Ws).CoreTeam, "only the import's own entry leaves the team")
			if c.wantOwned {
				require.True(t, b2Has(out.Removed, "self_row"), "the untouched recorded row is recognised as owned and removed")
				require.Equal(t, []string{b2Marshal(t, b2Foreign())}, b2DelegationElements(t, home, b2Ws), "every other element is unchanged")
				return
			}
			require.False(t, b2Has(out.Removed, "self_row"), "a row that is not the recorded one is never removed")
			require.Equal(t, beforeElements, b2DelegationElements(t, home, b2Ws), "no element changes")
			if c.kind != "exclusion_before_publish" {
				require.True(t, b2Has(out.LeftInPlace, "delegation_lines"), "the person's row is reported as left in place (delegation_lines)")
				require.Equal(t, beforeBytes, b2DelegationBytes(t, home, b2Ws), "nothing is written to the delegation record")
			}
		})
	}
}

// B2-S-138 / B2-S-139 (DB2-32 (3), DB2-34): a proven own self-row, or core_team
// entry, whose removal fails is a failure of that artifact (retryable), never
// informational left_in_place; the retry removes only what the import owns.
func TestB2OwnedSelfRowFailureRequired(t *testing.T) {
	for _, fault := range []string{"leave_delegation_save", "delegation_sync", "workspace_write", "workspace_sync"} {
		t.Run(fault, func(t *testing.T) {
			home := t.TempDir()
			row := b2SeedRow(t, b2ID, nil, 10)
			foreign := workspacepkg.DelegationEdge{FromAgent: "foreign-x", ToAgent: "foreign-y"}
			redSeedWorkspace(t, home, b2Ws, workspacepkg.Workspace{ID: b2Ws, CoreTeam: []string{b2ID}})
			b2SaveDelegation(t, home, b2Ws, []workspacepkg.DelegationEdge{row, foreign})
			beforeElements := b2DelegationElements(t, home, b2Ws)
			require.Equal(t, []string{b2Marshal(t, row), b2Marshal(t, foreign)}, beforeElements, "fixture: a complete record holding the recorded row byte for byte plus a foreign row")
			if b2LeaveImportedTeamEntry == nil {
				t.Fatalf("BLOCKED: LeaveImportedTeamEntry(ws, id, recordedSelfRow) and its removal fault seams not implemented (or its port b2LeaveImportedTeamEntry is not bound) — required by B2-S-138/139 DB2-32/34; %s must return failed self_row or team_entry, never informational left_in_place; retry must remove only owned bytes", fault)
			}

			var fired atomic.Int32
			restore := func() {}
			seam := ""
			switch fault {
			case "leave_delegation_save", "workspace_write":
				seam = fault
			case "delegation_sync":
				restore = b2FailSync(filepath.Dir(b2DelegationPath(t, home, b2Ws)), &fired)
			case "workspace_sync":
				restore = b2FailSync(filepath.Join(home, "workspaces"), &fired)
			}
			t.Cleanup(func() { restore() })

			live := b2Live{Ceiling: 10}
			out := b2LeaveImportedTeamEntry(t, home, b2Ws, b2ID, &row, live, seam)
			if fault == "delegation_sync" || fault == "workspace_sync" {
				require.Positive(t, int(fired.Load()), "the strict directory sync the spec requires (DB2-34) was never reached, so the fault was never seen")
			}
			team := redLoadWorkspace(t, home, b2Ws).CoreTeam
			switch fault {
			case "leave_delegation_save":
				require.True(t, b2Has(out.Failed, "self_row"), "a proven own self-row whose save failed is a failed self_row")
				require.NotContains(t, team, b2ID, "the core_team removal had already succeeded")
				require.Equal(t, beforeElements, b2DelegationElements(t, home, b2Ws), "the failed save left the record as it was")
			case "delegation_sync":
				require.True(t, b2Has(out.Failed, "self_row"), "a failed strict sync of the delegation folder is a failed self_row")
				require.NotContains(t, team, b2ID, "the core_team removal had already succeeded")
			case "workspace_write":
				require.True(t, b2Has(out.Failed, "team_entry"), "a failed workspace write is a failed team_entry")
				require.Contains(t, team, b2ID, "the failed write left the record as it was")
			case "workspace_sync":
				require.True(t, b2Has(out.Failed, "team_entry"), "a failed strict sync of workspaces/ is a failed team_entry")
			}
			require.False(t, b2Has(out.LeftInPlace, "delegation_lines") || b2Has(out.LeftInPlace, "delegation_not_edited"), "a proven own artifact that could not be removed is never reported as informational left_in_place")

			restore() // the retry runs with no fault
			retry := b2LeaveImportedTeamEntry(t, home, b2Ws, b2ID, &row, live, "")
			require.Empty(t, retry.Failed, "the retry succeeds once the fault is gone")
			require.NotContains(t, redLoadWorkspace(t, home, b2Ws).CoreTeam, b2ID, "the retry removes the team entry")
			require.Equal(t, []string{b2Marshal(t, foreign)}, b2DelegationElements(t, home, b2Ws), "the retry removes only the owned self-row; the foreign row is byte-identical")
		})
	}
}
