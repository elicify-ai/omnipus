package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreateImageSaveFailureKeepsTheDescriptionOutOfTheLog(t *testing.T) {
	const description = "Ultramarine Quokka Xylophone"
	const automaticName = "ultramarine-quokka-xylophone.png"
	for _, tc := range []struct{ label, name string }{
		{"name made from description", ""},
		{"name supplied separately", "chosen-filename.png"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a := a1NewRig(t)
			path := a1Log(t)
			args := map[string]any{"prompt": description}
			if tc.name != "" {
				args["name"] = tc.name
			}
			folder := a.outputDir()
			parked := filepath.Join(a.workDir(), "parked-picture-folder")
			a.onRecord = func(_ context.Context, _ ImageCall) error {
				// Preflight has passed. Preserve the directory, and leave an
				// ordinary file at its old path so the save itself fails.
				require.NoError(t, os.Rename(folder, parked))
				a1Write(t, folder, []byte("fixture obstruction"))
				return nil
			}
			a1Failure(t, a.run(args), "other", a1NotSaved, a1After)
			a.record(a.usage)
			a1File(t, folder, []byte("fixture obstruction"))
			a1Entries(t, parked)
			log, err := os.ReadFile(path)
			require.NoError(t, err)
			lower := strings.ToLower(string(log))
			for _, word := range strings.Fields(strings.ToLower(description)) {
				require.NotContains(t, lower, word, "no log line may contain a description word")
			}
			require.NotContains(t, lower, automaticName)
			var warnings []map[string]any
			for line := range strings.SplitSeq(strings.TrimSpace(string(log)), "\n") {
				var fields map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &fields))
				if fields["message"] == "the picture was not saved" {
					warnings = append(warnings, fields)
				}
			}
			require.Len(t, warnings, 1)
			require.Equal(t, a1CallID, warnings[0]["call_id"])
			if tc.name == "" {
				cause, ok := warnings[0]["cause"].(string)
				require.True(t, ok, "a save failure still records a safe cause")
				require.NotEmpty(t, cause)
				require.NotContains(t, warnings[0], "error", "do not log a path-bearing error for a name made from the description")
			} else {
				text, ok := warnings[0]["error"].(string)
				require.True(t, ok, "a separately supplied name preserves the actual diagnostic")
				require.Contains(t, text, "failed to open the folder")
			}
		})
	}
}
