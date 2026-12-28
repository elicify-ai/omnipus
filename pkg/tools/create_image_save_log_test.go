package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/stretchr/testify/require"
)

// FR-29–30: a failed registration is not a failed save, and its diagnostic
// must not reveal the description through the name of the saved file.
func TestCreateImageRegistrationFailureKeepsTheDescriptionOutOfTheLog(t *testing.T) {
	const description = "Ultramarine Quokka Xylophone"
	const derivedName = "ultramarine-quokka-xylophone.png"
	for _, tc := range []struct{ label, suppliedName, savedName string }{
		{"description-derived name", "", derivedName},
		{"separately chosen name", "chosen-filename.png", "chosen-filename.png"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a := a1NewRig(t)
			a.ctx = WithToolContext(a.ctx, "webchat", "a1-chat")
			pathErr := &os.PathError{Op: "register", Path: filepath.Join(a.outputDir(), tc.savedName), Err: os.ErrPermission}
			store := &a1FailMedia{FileMediaStore: media.NewFileMediaStore(), err: pathErr}
			t.Cleanup(store.Stop)
			a.deps.MediaStore = store
			logPath := a1Log(t)
			args := map[string]any{"prompt": description}
			if tc.suppliedName != "" {
				args["name"] = tc.suppliedName
			}

			res := a.run(args)
			saved := "images/" + tc.savedName
			a.success(res, saved, "", "Saved as "+saved+".\nlink: omnipus://file/alpha/"+saved)
			a.record(a.usage)
			require.Empty(t, res.Media, "registration failed; the saved file is not sent inline")
			require.Equal(t, 1, store.stores, "exactly one registration was attempted")

			log, err := os.ReadFile(logPath)
			require.NoError(t, err)
			var warnings []map[string]any
			for line := range strings.SplitSeq(strings.TrimSpace(string(log)), "\n") {
				var lineFields map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &lineFields))
				if lineFields["message"] == "the saved picture can't be shown" {
					warnings = append(warnings, lineFields)
				}
			}
			require.Len(t, warnings, 1)
			warning := warnings[0]
			require.Equal(t, "warn", warning["level"])
			require.Equal(t, a1CallID, warning["call_id"])
			if tc.suppliedName == "" {
				require.Equal(t, "no permission", warning["cause"], "the derived-name warning records only the category of the error")
				require.NotContains(t, warning, "error", "do not print the path-bearing diagnostic")
			} else {
				require.Equal(t, "failed to register media: "+pathErr.Error(), warning["error"])
			}
			lower := strings.ToLower(string(log))
			for _, word := range strings.Fields(strings.ToLower(description)) {
				require.NotContains(t, lower, word, "no log line may contain a description word")
			}
			require.NotContains(t, lower, derivedName)
		})
	}
}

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
