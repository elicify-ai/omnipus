//go:build s1seams

package tools

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var installPictureNewFileFailure func(func(operation string) error) (restore func())

func TestCreateImageReportsWriteAndCleanupFailureKindsWithoutFileDetails(t *testing.T) {
	a := a1NewRig(t)
	logPath := a1Log(t)
	const description = "Copper Cedar Lantern"
	const filename = "copper-cedar-lantern.png"
	filePath := filepath.Join(a.outputDir(), filename)
	var attempts []string
	if installPictureNewFileFailure == nil {
		t.Fatal("BLOCKED: new-file write and cleanup failure fixture not implemented — required by #2310 N4")
	}
	t.Cleanup(installPictureNewFileFailure(func(operation string) error {
		attempts = append(attempts, operation)
		switch operation {
		case "write":
			return &os.PathError{Op: "write", Path: filePath, Err: fs.ErrNotExist}
		case "cleanup":
			return &os.PathError{Op: "remove", Path: filePath, Err: fs.ErrPermission}
		default:
			t.Errorf("unexpected new-file operation: %q", operation)
			return nil
		}
	}))

	a1Failure(t, a.run(map[string]any{"prompt": description}), "other", a1NotSaved, a1After)
	a.record(a.usage)
	require.Equal(t, []string{"write", "cleanup"}, attempts, "cleanup follows the failed write")
	require.FileExists(t, filePath, "the failure to remove leaves the unfinished file in place")

	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	for _, forbidden := range []string{description, "copper-cedar-lantern", a.workDir(), a.outputDir()} {
		require.False(t, strings.Contains(string(log), forbidden), "save diagnostics must not disclose file details")
	}
	var kinds []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(log)), "\n") {
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &fields))
		if fields["call_id"] != a1CallID {
			continue
		}
		for _, key := range []string{"cause", "cleanup_cause"} {
			if kind, ok := fields[key].(string); ok {
				kinds = append(kinds, kind)
			}
		}
	}
	require.ElementsMatch(t, []string{"missing", "no permission"}, kinds,
		"the save diagnostic identifies the write and cleanup failures separately")
}
