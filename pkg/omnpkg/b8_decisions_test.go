package omnpkg

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// B8T-01 / S-10 / D8-3 / CA147. Expectations were fixed before this API
// existed: the request checker is real; no gateway or candidate-kind stub.
func TestB8CheckDecisions_ModeMatrix(t *testing.T) {
	cases := []struct {
		mode, action string
		allowed      bool
	}{
		{"new", "add", true}, {"new", "replace", false}, {"new", "merge", false},
		{"replace", "add", true}, {"replace", "replace", true}, {"replace", "merge", false},
		{"merge", "add", true}, {"merge", "replace", false}, {"merge", "merge", true},
	}
	for _, tc := range cases {
		t.Run(tc.mode+"_"+tc.action, func(t *testing.T) {
			els := []ManifestElement{{Ref: "agent:writer", Type: "agent", SourceID: "writer"}}
			decisions := []Decision{{Ref: "agent:writer", Action: tc.action}}
			before := append([]Decision(nil), decisions...)
			got, err := CheckDecisions(tc.mode, els, decisions)
			if tc.allowed {
				require.NoError(t, err)
				require.Equal(t, map[string]Decision{"agent:writer": {Ref: "agent:writer", Action: tc.action}}, got, "exact accepted decision, keyed by ref")
			} else {
				b8DecisionError(t, err, "agent:writer", "action_not_in_mode", "")
			}
			require.Equal(t, before, decisions, "request order and values are not rewritten")
		})
	}
}

func b8DecisionError(t *testing.T, err error, ref, reason, target string) {
	t.Helper()
	var pe *PackageError
	require.ErrorAs(t, err, &pe, "specific request refusal, not an arbitrary failure")
	require.Equal(t, "target_not_allowed", pe.Code)
	require.Equal(t, reason, pe.Detail["reason"])
	require.Equal(t, ref, pe.Detail["ref"])
	if target != "" {
		require.Equal(t, target, pe.Detail["target_id"])
	}
	require.ErrorContains(t, err, "target_not_allowed")
	require.ErrorContains(t, err, reason)
}

func TestB8CheckDecisions_RefAndTargetRefusals(t *testing.T) {
	els := []ManifestElement{
		{Ref: "agent:writer", Type: "agent", SourceID: "writer"},
		{Ref: "note:writer/n1.md", Type: "memory", Owner: "agent:writer"},
	}
	cases := []struct {
		name, reason, ref, target string
		decisions                 []Decision
	}{
		{name: "unknown_ref", reason: "unknown_ref", ref: "agent:missing", decisions: []Decision{{Ref: "agent:missing", Action: "add"}}},
		{name: "owned_ref", reason: "owned_ref", ref: "note:writer/n1.md", decisions: []Decision{{Ref: "note:writer/n1.md", Action: "add"}}},
		{name: "duplicate_ref", reason: "duplicate_ref", ref: "agent:writer", decisions: []Decision{{Ref: "agent:writer", Action: "add"}, {Ref: "agent:writer", Action: "replace", TargetID: "w1"}}},
		{name: "add_with_target", reason: "not_a_candidate", ref: "agent:writer", target: "w1", decisions: []Decision{{Ref: "agent:writer", Action: "add", TargetID: "w1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := append([]Decision(nil), tc.decisions...)
			_, err := CheckDecisions("replace", els, tc.decisions)
			b8DecisionError(t, err, tc.ref, tc.reason, tc.target)
			require.Equal(t, before, tc.decisions, "negative check cannot mutate the request")
		})
	}
}

func TestB8CheckDecisions_RequestErrorsUseRefOrder(t *testing.T) {
	els := []ManifestElement{
		{Ref: "b:owned", Owner: "agent:writer"}, {Ref: "c:mode"},
		{Ref: "d:duplicate"}, {Ref: "e:add_target"},
	}
	cases := []struct {
		name, ref, reason string
		decisions         []Decision
	}{
		{name: "unknown_before_owned", ref: "a:unknown", reason: "unknown_ref", decisions: []Decision{{Ref: "b:owned", Action: "add"}, {Ref: "a:unknown", Action: "add"}}},
		{name: "owned_before_mode", ref: "b:owned", reason: "owned_ref", decisions: []Decision{{Ref: "c:mode", Action: "merge"}, {Ref: "b:owned", Action: "add"}}},
		{name: "mode_before_duplicate", ref: "c:mode", reason: "action_not_in_mode", decisions: []Decision{{Ref: "d:duplicate", Action: "add"}, {Ref: "d:duplicate", Action: "add"}, {Ref: "c:mode", Action: "merge"}}},
		{name: "duplicate_before_add_target", ref: "d:duplicate", reason: "duplicate_ref", decisions: []Decision{{Ref: "e:add_target", Action: "add", TargetID: "w1"}, {Ref: "d:duplicate", Action: "add"}, {Ref: "d:duplicate", Action: "add"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, reversed := range []bool{false, true} {
				input := append([]Decision(nil), tc.decisions...)
				if reversed {
					for left, right := 0, len(input)-1; left < right; left, right = left+1, right-1 {
						input[left], input[right] = input[right], input[left]
					}
				}
				before := append([]Decision(nil), input...)
				_, err := CheckDecisions("replace", els, input)
				b8DecisionError(t, err, tc.ref, tc.reason, "")
				require.Equal(t, before, input, "sorting must not reorder the caller's slice")
			}
		})
	}
}

func TestB8CheckDecisions_ValidMapAndEmptyRequest(t *testing.T) {
	els := []ManifestElement{{Ref: "agent:z"}, {Ref: "agent:a"}, {Ref: "note:z/n1.md", Owner: "agent:z"}}
	input := []Decision{{Ref: "agent:z", Action: "replace", TargetID: "w1"}, {Ref: "agent:a", Action: "add"}}
	before := append([]Decision(nil), input...)
	got, err := CheckDecisions("replace", els, input)
	require.NoError(t, err)
	require.Equal(t, map[string]Decision{
		"agent:z": {Ref: "agent:z", Action: "replace", TargetID: "w1"},
		"agent:a": {Ref: "agent:a", Action: "add"},
	}, got, "only selected root decisions, no invented owned decision or dropped target")
	require.Equal(t, before, input)
	empty, err := CheckDecisions("new", els, nil)
	require.NoError(t, err)
	require.Empty(t, empty, "zero decisions is legal; kinds apply the mode defaults")
}
