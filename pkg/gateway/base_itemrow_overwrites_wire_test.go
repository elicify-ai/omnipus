package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// TestPackageItemRowWireOverwritesPreservesCapAndFullCount is ONE mapper row.
// Independent oracle: CA66 (rulings file line190) and CA107 (lines400-402) in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md;
// contracts/components/schemas/PackageItemRow.yaml:146-168, cap50 at148.
// spec-b6-workspace.md B6R04/05:259-260 do not state this later cap; the CA66
// ruling and committed contract, not those older lines, supply this oracle.
//
// Reflection on the two CA107-named engine fields is declared in the plan:
// /workspace/logs/1094/b5-tests-fix/itemrow-overwrites-plan.md. It keeps this
// row compilable before the fields exist, without adding a fake wire carrier.
// Missing fields are a loud BLOCKED failure, never a skip or a passing fallback.
func TestPackageItemRowWireOverwritesPreservesCapAndFullCount(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; RED base=3bc5a1f53448b030948005235808872848622c1e; CA66/107", os.Getenv("HEAVY_SLOT"))
	row := omnpkg.ItemRow{
		Ref: "work_files:project/work", Kind: "work_files", KindLabel: "Work files",
		SourceID: "project/work", Name: "Project files", Action: "replace",
		Owner: "workspace:project", TargetID: "workspace-target", TargetName: "Existing workspace",
	}
	const emptyWire = `{"ref":"work_files:project/work","kind":"work_files","kind_label":"Work files","source_id":"project/work","name":"Project files","action":"replace","owner":"workspace:project","target_id":"workspace-target","target_name":"Existing workspace"}`

	// CA107 + optional fields in schema146-168: none omits BOTH keys. Exact
	// whole-row equality also proves the real mapper/serializer saw this row.
	raw, err := json.Marshal(packageItemRowWire(row))
	require.NoError(t, err, "serialize the actual generated empty-disclosure row")
	require.JSONEq(t, emptyWire, string(raw), "CA66/107: an empty disclosure must omit overwrites and overwrite_count, not emit null, [] or zero")
	t.Logf("instrument control: real empty-disclosure wire row=%s", raw)

	value := reflect.ValueOf(&row).Elem()
	overwrites := value.FieldByName("Overwrites")
	count := value.FieldByName("OverwriteCount")
	var missing []string
	if !overwrites.IsValid() {
		missing = append(missing, "Overwrites []string")
	}
	if !count.IsValid() {
		missing = append(missing, "OverwriteCount int")
	}
	// CA107 explicitly specifies both engine fields. Without them the kind's
	// planned names cannot reach the real mapper; do not mock that missing seam.
	if len(missing) != 0 {
		t.Fatalf("BLOCKED: omnpkg.ItemRow fields %v not implemented — required by CA107 lines400-402, CA66 line190 and PackageItemRow.yaml:146-168; want 50 overwrite paths on the wire and overwrite_count=60", missing)
	}
	require.Equal(t, reflect.TypeOf([]string(nil)), overwrites.Type(), "CA107: the engine overwrite list is []string")
	require.Equal(t, reflect.TypeOf(int(0)), count.Type(), "CA107: the engine full overwrite count is int")
	require.True(t, overwrites.CanSet() && count.CanSet(), "CA107: both planned fields must be settable on the engine row")

	// CA66/schema148: a producer bounds the disclosure to50 names, retaining
	// the FULL number60. This mapper test consumes that valid bounded engine
	// row, not a test-owned capper standing in for production enumeration.
	const fullCount, listedCap = 60, 50
	all := make([]string, fullCount)
	for i := range all {
		all[i] = fmt.Sprintf("docs/file-%03d.txt", i+1) // Sorted, relative, names only (CA66).
	}
	listed := append([]string(nil), all[:listedCap]...)
	overwrites.Set(reflect.ValueOf(listed))
	count.SetInt(fullCount)
	raw, err = json.Marshal(packageItemRowWire(row))
	require.NoError(t, err, "serialize the actual generated Replace row with an overwrite disclosure")
	wantNames, err := json.Marshal(all[:listedCap])
	require.NoError(t, err)
	// CA66/schema148,165-168: all50 exact paths survive; the full count MUST
	// remain60, never silently replaced by len(overwrites)=50. No extra keys.
	want := emptyWire[:len(emptyWire)-1] + `,"overwrites":` + string(wantNames) + `,"overwrite_count":60}`
	require.JSONEq(t, want, string(raw), "CA66/107: Replace wire row must preserve the capped50 sorted names and the full overwrite_count60")

	// CA107/optional schema146-168: a non-nil but empty list also means none.
	// Reuse the populated row to catch stale disclosure values, not just zeros.
	overwrites.Set(reflect.ValueOf([]string{}))
	count.SetInt(0)
	raw, err = json.Marshal(packageItemRowWire(row))
	require.NoError(t, err)
	require.JSONEq(t, emptyWire, string(raw), "CA66/107: clearing the disclosure must omit BOTH optional fields")
}
