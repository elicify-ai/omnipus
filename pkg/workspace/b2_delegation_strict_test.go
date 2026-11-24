package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// B2-S-137 reader part first, then 076 (DB2-29). The spec names a new free
// function, workspace.ReadDelegationStrict(home, ws), and says what it returns
// (each element as raw JSON and parsed edge, plus complete) but not the Go
// types. The call therefore goes through the port below: on the unchanged
// release the port is nil and every row fails loudly with "BLOCKED"; once the
// function exists, test-side reconciliation (the same author) assigns the port
// in an init() of a bind file, adapting the implementer's signature
// (test-disputes.md D31). The rows themselves are complete. Never substitute the
// filtering LoadDelegation for this function.

// b2StrictElement is one element of the record as DB2-29 describes it.
type b2StrictElement struct {
	Raw  []byte         // the element's raw JSON, as it stands in the file
	Edge DelegationEdge // the element parsed
}

// b2ReadStrict reads workspace ws's delegation record read-only. Any read or
// parse failure is reported as complete == false; the spec folds them into that
// flag and defines no separate error result.
var b2ReadStrict func(home, ws string) (elements []b2StrictElement, complete bool)

func b2IntPtr(v int) *int { return &v }

type b2StrictRow struct {
	name string
	// raw is the file content written as is; empty with a nil setup means no file.
	raw string
	// kind selects the fixture: "none", "folder_only", "last_row_removed",
	// "directory", "saved", or "raw" (write raw).
	kind     string
	complete bool
	// violates names the single DB2-29 condition the row breaks ("" when the
	// record is complete). It is checked against the bytes by the fixture control.
	violates string
	// edges are the parsed elements a complete record must return, in file order.
	edges []DelegationEdge
}

var b2StrictRows = []b2StrictRow{
	{name: "never_existed", kind: "none", complete: true},
	{name: "folder_without_file", kind: "folder_only", complete: true},
	{name: "last_row_removed", kind: "last_row_removed", complete: true},
	{name: "existing_non_file", kind: "directory", complete: false, violates: "unreadable"},
	{name: "malformed", kind: "raw", raw: "{", complete: false, violates: "unparsable"},
	{
		name: "valid_foreign", kind: "raw", complete: true,
		raw:   `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y","modes":["direct"],"depth":5}]}`,
		edges: []DelegationEdge{{FromAgent: "x", ToAgent: "y", Modes: []DelegationMode{"direct"}, Depth: b2IntPtr(5)}},
	},
	{
		// A record written by the real SaveDelegation is indented JSON; the spec
		// compares the COMPACTED raw element with the re-encoding of its parsed edge.
		name: "saved_by_SaveDelegation", kind: "saved", complete: true,
		edges: []DelegationEdge{
			{FromAgent: "x", ToAgent: "y", Modes: []DelegationMode{"direct"}, Depth: b2IntPtr(5)},
			{FromAgent: "y", ToAgent: "z", Modes: []DelegationMode{"task"}},
		},
	},
	{
		name: "wrong_workspace", kind: "raw", complete: false, violates: "workspace_id",
		raw: `{"workspace_id":"b2-other","delegation":[]}`,
	},
	{
		name: "invalid_among_valid", kind: "raw", complete: false, violates: "invalid_element",
		raw: `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y"},{"from_agent":"","to_agent":"b2-agent"}]}`,
	},
	{
		name: "duplicate_pair", kind: "raw", complete: false, violates: "duplicate_pair",
		raw: `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y"},{"from_agent":"x","to_agent":"y"}]}`,
	},
	{
		name: "unknown_extra_field", kind: "raw", complete: false, violates: "round_trip",
		raw: `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y","future_permission":"keep me"}]}`,
	},
}

// b2BuildStrictFixture creates the row's on-disk state under a fresh home and
// returns the home and the record path (the file may not exist).
func b2BuildStrictFixture(t *testing.T, row b2StrictRow) (home, path string) {
	t.Helper()
	home = t.TempDir()
	path, err := DelegationStorePath(home, "b2-w")
	require.NoError(t, err)
	switch row.kind {
	case "none":
	case "folder_only":
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	case "last_row_removed":
		unlock := LockID("b2-w")
		require.NoError(t, SaveDelegation(home, "b2-w", []DelegationEdge{{FromAgent: "x", ToAgent: "y"}}))
		require.FileExists(t, path, "positive control: a real row persisted")
		require.NoError(t, SaveDelegation(home, "b2-w", nil))
		unlock()
		require.NoFileExists(t, path, "the normal empty-graph representation: no file")
	case "directory":
		require.NoError(t, os.MkdirAll(path, 0o700))
	case "saved":
		unlock := LockID("b2-w")
		require.NoError(t, SaveDelegation(home, "b2-w", row.edges))
		unlock()
		require.FileExists(t, path)
	case "raw":
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(row.raw), 0o600))
	default:
		t.Fatalf("test bug: fixture kind %q", row.kind)
	}
	return home, path
}

// b2RecordFacts are the DB2-29 conditions, computed from the bytes with the
// package's own edge type and validator (both exist on the release).
type b2RecordFacts struct {
	parsable         bool
	workspaceMatches bool
	allShapesValid   bool
	noDuplicatePair  bool
	roundTrips       bool
	rawElements      [][]byte // compacted, in file order
	edges            []DelegationEdge
	indentedElements int // elements whose raw text spans several lines
}

func b2FactsOf(raw []byte, wsID string) b2RecordFacts {
	f := b2RecordFacts{allShapesValid: true, noDuplicatePair: true, roundTrips: true}
	var doc struct {
		WorkspaceID string            `json:"workspace_id"`
		Delegation  []json.RawMessage `json:"delegation"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return f
	}
	f.parsable = true
	f.workspaceMatches = doc.WorkspaceID == wsID
	seen := map[[2]string]bool{}
	for _, element := range doc.Delegation {
		if bytes.Contains(element, []byte("\n")) {
			f.indentedElements++
		}
		var edge DelegationEdge
		if err := json.Unmarshal(element, &edge); err != nil {
			f.parsable = false
			return f
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, element); err != nil {
			f.parsable = false
			return f
		}
		f.rawElements = append(f.rawElements, compact.Bytes())
		f.edges = append(f.edges, edge)
		if edge.ValidateShape() != nil {
			f.allShapesValid = false
		}
		pair := [2]string{edge.FromAgent, edge.ToAgent}
		if seen[pair] {
			f.noDuplicatePair = false
		}
		seen[pair] = true
		again, err := json.Marshal(edge)
		if err != nil || !bytes.Equal(again, compact.Bytes()) {
			f.roundTrips = false
		}
	}
	return f
}

// b2TreeSnapshot lists every path under root with its type, mode and content
// hash, so a read-only call can be shown to have created, removed or changed
// nothing.
func b2TreeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[rel] = fmt.Sprintf("dir:%o", info.Mode().Perm())
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[rel] = fmt.Sprintf("file:%o:%s", info.Mode().Perm(), hex.EncodeToString(sum[:]))
		return nil
	}))
	return out
}

// Fixture controls. They pass on the base: they prove each row really contains
// the one condition it names, taken straight from DB2-29, so a row cannot fail
// (or pass) for a second, unintended reason.
func TestB2ReadDelegationStrictFixtures(t *testing.T) {
	for _, row := range b2StrictRows {
		t.Run(row.name, func(t *testing.T) {
			_, path := b2BuildStrictFixture(t, row)
			info, err := os.Stat(path)
			switch row.kind {
			case "none", "folder_only", "last_row_removed":
				require.ErrorIs(t, err, os.ErrNotExist, "no file: the empty-graph representation")
				require.True(t, row.complete)
				return
			case "directory":
				require.NoError(t, err)
				require.True(t, info.IsDir(), "an existing path that is not a readable file")
				require.False(t, row.complete)
				return
			}
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular())
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			facts := b2FactsOf(data, "b2-w")

			complete := facts.parsable && facts.workspaceMatches && facts.allShapesValid && facts.noDuplicatePair && facts.roundTrips
			require.Equal(t, row.complete, complete, "the spec's conditions give this row's expected result")

			broken := map[string]bool{
				"unparsable":      !facts.parsable,
				"workspace_id":    facts.parsable && !facts.workspaceMatches,
				"invalid_element": facts.parsable && !facts.allShapesValid,
				"duplicate_pair":  facts.parsable && !facts.noDuplicatePair,
				"round_trip":      facts.parsable && !facts.roundTrips,
			}
			for name, isBroken := range broken {
				require.Equal(t, name == row.violates, isBroken, "the row breaks exactly one condition (%s) and no other (checked %s)", row.violates, name)
			}
			if row.complete {
				require.Equal(t, row.edges, facts.edges, "the expected parsed edges follow from the bytes")
			}
			if row.kind == "saved" {
				require.Equal(t, len(row.edges), facts.indentedElements, "the real saved file is indented, so reading it needs the compaction DB2-29 names")
			}
		})
	}
}

func TestB2ReadDelegationStrict(t *testing.T) {
	for _, row := range b2StrictRows {
		t.Run(row.name, func(t *testing.T) {
			home, path := b2BuildStrictFixture(t, row)
			var wantRaw [][]byte
			if row.complete && row.edges != nil {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				wantRaw = b2FactsOf(data, "b2-w").rawElements
				require.Len(t, wantRaw, len(row.edges), "fixture sanity")
			}
			before := b2TreeSnapshot(t, home)

			if b2ReadStrict == nil {
				t.Fatalf("BLOCKED: workspace.ReadDelegationStrict(home, ws) not implemented (or its port b2ReadStrict is not bound) — required by B2-S-137/076 DB2-29; case %s expects complete=%t, the raw and parsed elements preserved exactly, and no writes", row.name, row.complete)
			}
			elements, complete := b2ReadStrict(home, "b2-w")

			require.Equal(t, row.complete, complete, "DB2-29: complete for %s", row.name)
			if row.complete {
				require.Len(t, elements, len(row.edges), "every element of a complete record is returned")
				for i := range row.edges {
					require.Equal(t, row.edges[i], elements[i].Edge, "element %d parsed", i)
					var got bytes.Buffer
					require.NoError(t, json.Compact(&got, elements[i].Raw), "element %d raw JSON is valid", i)
					require.Equal(t, string(wantRaw[i]), got.String(), "element %d raw JSON preserved (compacted)", i)
				}
			}
			require.Equal(t, before, b2TreeSnapshot(t, home), "the read creates, removes and changes nothing (DB2-29 read-only; no placeholder file)")
		})
	}
}
