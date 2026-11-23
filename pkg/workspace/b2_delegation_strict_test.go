package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// B2-S-137 reader part first, then 076. The spec names a new free function
// but not its return carrier. Do not substitute the filtering LoadDelegation
// and call that a test of ReadDelegationStrict. Bind this same author's cases
// to the real API when it exists; all current receipts are dependency RED.
func TestB2ReadDelegationStrict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		raw      string
		complete bool
		rows     int
	}{
		{"never_existed", "", true, 0},
		{"last_row_removed", "", true, 0},
		{"existing_non_file", "", false, 0},
		{"malformed", "{", false, 0},
		{"valid_foreign", `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y","modes":["direct"],"depth":5}]}`, true, 1},
		{"wrong_workspace", `{"workspace_id":"b2-other","delegation":[]}`, false, 0},
		{"invalid_among_valid", `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y"},{"from_agent":"","to_agent":"b2-agent"}]}`, false, 2},
		{"duplicate_pair", `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y"},{"from_agent":"x","to_agent":"y"}]}`, false, 2},
		{"unknown_extra_field", `{"workspace_id":"b2-w","delegation":[{"from_agent":"x","to_agent":"y","future_permission":"keep me"}]}`, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path, err := DelegationStorePath(home, "b2-w")
			require.NoError(t, err)
			if tc.name == "last_row_removed" {
				unlock := LockID("b2-w")
				require.NoError(t, SaveDelegation(home, "b2-w", []DelegationEdge{{FromAgent: "x", ToAgent: "y"}}))
				require.FileExists(t, path, "positive control: real row persisted")
				require.NoError(t, SaveDelegation(home, "b2-w", nil))
				unlock()
				require.NoFileExists(t, path, "normal empty-graph representation")
			} else if tc.name == "existing_non_file" {
				require.NoError(t, os.MkdirAll(path, 0o700))
			} else if tc.raw != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte(tc.raw), 0o600))
				if tc.name != "malformed" {
					require.True(t, json.Valid([]byte(tc.raw)), "test fixture is valid JSON")
				}
			}
			t.Fatalf("BLOCKED: workspace.ReadDelegationStrict(home, ws) not implemented — required by B2-S-137/076 DB2-29; case %s expects complete=%t rows=%d, exact raw elements preserved and no writes", tc.name, tc.complete, tc.rows)
		})
	}
}
