//go:build goolm && stdjson

package pkgcmd

// Report8 task7 / D10 refusal pin / B8R-29, FR-051. This refusal row is
// deliberately separate from the successful Replace/Merge flow rows.
// Real command, file and JSON; external HTTP double, not a live gateway.

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB8R8CLI_ModeNotAvailableKeepsCodeAndNeverRewritesMode(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, phase := range []string{"replan", "apply"} {
			t.Run(mode+"/"+phase, func(t *testing.T) {
				f, file := b8CLIFixture(t, mode)
				message := "This server does not offer " + mode + " at " + phase + "."
				refusal := b8CLICodedReply(t, http.StatusUnprocessableEntity,
					"import_mode_not_available", message, nil)
				if phase == "replan" {
					f.scriptReplan(refusal)
				} else {
					f.scriptApply([]applyReply{refusal}, false)
				}
				stdout, stderr, err := runCommand(t, importCmd(f, Options{Token: "tok"}), "",
					"import", file, "--mode", mode, "--yes")
				require.Equal(t, 1, exitCodeOf(t, err), "CLI refused mode is failure, not success or a New-mode retry")
				require.Equal(t, "error: "+message+" (code import_mode_not_available)\n", stderr,
					"CLI refused mode: retain the exact server code and message")
				b8CLIAssertReplan(t, f, mode) // exact requested mode, never rewritten to new
				wantCalls := []string{"POST /api/v1/packages/import",
					"POST /api/v1/packages/import/" + fixtureStagingID + "/preview"}
				if phase == "apply" {
					require.Len(t, f.applies, 1, "CLI refused mode: no second Apply or silent fallback")
					require.JSONEq(t, fmt.Sprintf(`{"mode":%q,"decisions":[],"plan_digest":%q}`,
						mode, b8CLIPlanDigest), string(f.last(f.applies).body))
					wantCalls = append(wantCalls, "POST /api/v1/packages/import/"+fixtureStagingID+"/apply")
					require.Contains(t, stdout, "Plan (mode "+mode+"):\n")
				} else {
					require.Empty(t, f.applies, "CLI refused mode: a refused replan never applies")
					require.NotContains(t, stdout, "Plan (mode ")
				}
				b8CLIAssertCalls(t, f, wantCalls...)
				require.NotContains(t, stdout, "Imported ", "CLI refused mode must not print success")
				require.NotContains(t, stdout, "[y/N]")
			})
		}
	}
}
